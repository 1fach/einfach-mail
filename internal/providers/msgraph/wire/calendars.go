package wire

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"sort"
	"strings"

	"einfach-mail/internal/domain/calendar"
	"einfach-mail/internal/domain/shared"
	"einfach-mail/internal/providers/msgraph/auth"
	"einfach-mail/internal/providers/msgraph/transport"
)

// MaxCalendarListPages bounds the pages read for the calendar list. A page
// holds up to transport.CalendarListPageSize calendars and the domain allows
// calendar.MaxCalendars, so a longer chain is a misbehaving server.
const MaxCalendarListPages = 10

// WireCalendar is one entry of GET /v1.0/me/calendars. Every field stays raw so
// one malformed entry is skipped without failing the whole read. The color
// fields are untrusted: ListCalendars maps them to a calendar.CalendarColor
// and never keeps the raw text.
type WireCalendar struct {
	ID                json.RawMessage `json:"id"`
	Name              json.RawMessage `json:"name"`
	Color             json.RawMessage `json:"color"`
	HexColor          json.RawMessage `json:"hexColor"`
	IsDefaultCalendar json.RawMessage `json:"isDefaultCalendar"`
	CanEdit           json.RawMessage `json:"canEdit"`
}

func (WireCalendar) String() string { return "WireCalendar(" + shared.Redacted + ")" }

// GoString prints the redacted form for %#v.
func (w WireCalendar) GoString() string { return w.String() }

// Format prints the redacted form for every verb.
func (w WireCalendar) Format(state fmt.State, _ rune) { shared.WriteFormatted(state, w.String()) }

// ListCalendars reads GET /v1.0/me/calendars.
//
// An entry with no usable id or name, and a repeated id, is skipped. The
// calendar with isDefaultCalendar true is the primary one; a second default
// fails the read with transport.ErrInvalidResponse. The color is the explicit
// preset when it is not auto, otherwise the nearest token of a strict
// #RRGGBB hexColor, otherwise auto. canEdit is true only for the JSON literal
// true. The primary calendar comes first, then the others by name.
//
// It returns transport.ErrPaginationLimitExceeded for more than
// MaxCalendarListPages pages or more than calendar.MaxCalendars calendars, and
// transport.ErrUnsafeLink for a link that repeats or leaves the Graph origin.
func (a *API) ListCalendars(
	ctx context.Context,
	accountID shared.AccountID,
	token *auth.AccessToken,
) ([]calendar.Calendar, error) {
	next, err := a.authority.CalendarsURL()
	if err != nil {
		return nil, err
	}
	traversal := newPageTraversal(a, transport.ReadCalendars, token)
	traversal.budget.maxPages = MaxCalendarListPages
	seenLinks := map[string]struct{}{}
	seenIDs := map[string]struct{}{}
	var primary *calendar.Calendar
	secondary := []calendar.Calendar{}
	for {
		if _, dup := seenLinks[next.Raw()]; dup {
			return nil, transport.ErrUnsafeLink
		}
		seenLinks[next.Raw()] = struct{}{}

		page, err := loadPage[WireCalendar](ctx, traversal, next)
		if err != nil {
			return nil, err
		}
		for _, entry := range page.Value {
			cal, ok := entry.toDomain(accountID)
			if !ok {
				continue
			}
			if _, dup := seenIDs[cal.ID().Value()]; dup {
				continue
			}
			seenIDs[cal.ID().Value()] = struct{}{}
			if cal.IsPrimary() {
				if primary != nil {
					return nil, transport.ErrInvalidResponse
				}
				primary = &cal
				continue
			}
			secondary = append(secondary, cal)
		}
		if len(seenIDs) > calendar.MaxCalendars {
			return nil, transport.ErrPaginationLimitExceeded
		}
		if page.NextLink == nil {
			break
		}
		if next, err = a.authority.OpaqueLink(*page.NextLink); err != nil {
			return nil, err
		}
	}
	return orderCalendars(accountID, primary, secondary)
}

// orderCalendars puts the primary calendar first and the others by name, then
// numbers them so the cache keeps the order.
func orderCalendars(accountID shared.AccountID, primary *calendar.Calendar, secondary []calendar.Calendar) ([]calendar.Calendar, error) {
	sort.SliceStable(secondary, func(i, j int) bool {
		left, right := strings.ToLower(secondary[i].Name()), strings.ToLower(secondary[j].Name())
		if left != right {
			return left < right
		}
		return secondary[i].ID().Value() < secondary[j].ID().Value()
	})
	ordered := make([]calendar.Calendar, 0, len(secondary)+1)
	if primary != nil {
		ordered = append(ordered, *primary)
	}
	for i, cal := range secondary {
		numbered, err := calendar.NewCalendar(calendar.CalendarInput{
			AccountID: accountID, ID: cal.ID(), Name: cal.Name(), Color: cal.Color(),
			IsPrimary: false, CanEdit: cal.CanEdit(), Visible: true, SortOrder: i + 1,
		})
		if err != nil {
			return nil, transport.ErrInvalidResponse
		}
		ordered = append(ordered, numbered)
	}
	if err := calendar.ValidateCalendarList(accountID, ordered); err != nil {
		return nil, transport.ErrInvalidResponse
	}
	return ordered, nil
}

func (w WireCalendar) toDomain(accountID shared.AccountID) (calendar.Calendar, bool) {
	var rawID string
	if json.Unmarshal(w.ID, &rawID) != nil {
		return calendar.Calendar{}, false
	}
	id, err := calendar.NewCalendarID(rawID)
	if err != nil {
		return calendar.Calendar{}, false
	}
	var name string
	if json.Unmarshal(w.Name, &name) != nil {
		return calendar.Calendar{}, false
	}
	cal, err := calendar.NewCalendar(calendar.CalendarInput{
		AccountID: accountID,
		ID:        id,
		Name:      name,
		Color:     w.mapColor(),
		IsPrimary: isJSONTrue(w.IsDefaultCalendar),
		CanEdit:   isJSONTrue(w.CanEdit),
		Visible:   true,
	})
	if err != nil {
		return calendar.Calendar{}, false
	}
	return cal, true
}

// mapColor turns the untrusted color fields into a token. An explicit preset
// other than auto wins, then a strict #RRGGBB hexColor, then auto.
func (w WireCalendar) mapColor() calendar.CalendarColor {
	var preset string
	if json.Unmarshal(w.Color, &preset) == nil {
		if color, ok := calendar.ParseCalendarColor(preset); ok && color != calendar.CalendarColorAuto {
			return color
		}
	}
	var hex string
	if json.Unmarshal(w.HexColor, &hex) == nil {
		if color, ok := calendar.CalendarColorFromHex(hex); ok {
			return color
		}
	}
	return calendar.CalendarColorAuto
}

// isJSONTrue is true only for the JSON literal true: a string, a number, null,
// or an absent field is false.
func isJSONTrue(raw json.RawMessage) bool { return bytes.Equal(bytes.TrimSpace(raw), []byte("true")) }
