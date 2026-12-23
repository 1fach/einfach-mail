package calendar

import (
	"errors"
	"fmt"
	"hash/fnv"
	"math"
	"strings"
	"unicode"
	"unicode/utf8"

	"einfach-mail/internal/domain/shared"
)

const (
	MaxCalendarNameRunes = 255
	MaxCalendarIDBytes   = 512
	MaxCalendars         = 200
)

var (
	ErrInvalidCalendarID        = errors.New("calendar identifier is invalid")
	ErrInvalidCalendarName      = errors.New("calendar name is invalid")
	ErrInvalidCalendarColor     = errors.New("calendar color is invalid")
	ErrDuplicateCalendarID      = errors.New("calendar identifiers must be unique")
	ErrMultiplePrimaryCalendars = errors.New("an account has at most one primary calendar")

	errNegativeSortOrder       = errors.New("calendar sort order must not be negative")
	errTooManyCalendars        = fmt.Errorf("an account has at most %d calendars", MaxCalendars)
	errCalendarAccountMismatch = errors.New("calendar belongs to another account")
)

// CalendarID is a provider value, stored verbatim and never printed.
type CalendarID struct{ value string }

// NewCalendarID validates value without trimming or normalizing it.
func NewCalendarID(value string) (CalendarID, error) {
	if value == "" || len(value) > MaxCalendarIDBytes {
		return CalendarID{}, ErrInvalidCalendarID
	}
	for _, r := range value {
		if r < 0x20 || r == 0x7f {
			return CalendarID{}, ErrInvalidCalendarID
		}
	}
	return CalendarID{value: value}, nil
}

func (id CalendarID) Value() string { return id.value }

func (CalendarID) String() string { return "CalendarID(" + shared.Redacted + ")" }

func (id CalendarID) GoString() string { return id.String() }

func (id CalendarID) Format(state fmt.State, _ rune) { shared.WriteFormatted(state, id.String()) }

// CalendarColor is the closed set of calendar color tokens. Provider colors are
// untrusted: they are mapped into this set at the wire boundary and never stored
// or rendered raw.
type CalendarColor int

const (
	// CalendarColorAuto leaves the choice to the app.
	CalendarColorAuto CalendarColor = iota
	CalendarColorLightBlue
	CalendarColorLightGreen
	CalendarColorLightOrange
	CalendarColorLightGray
	CalendarColorLightYellow
	CalendarColorLightTeal
	CalendarColorLightPink
	CalendarColorLightBrown
	CalendarColorLightRed
)

var calendarColorNames = [...]string{
	CalendarColorAuto:        "auto",
	CalendarColorLightBlue:   "lightBlue",
	CalendarColorLightGreen:  "lightGreen",
	CalendarColorLightOrange: "lightOrange",
	CalendarColorLightGray:   "lightGray",
	CalendarColorLightYellow: "lightYellow",
	CalendarColorLightTeal:   "lightTeal",
	CalendarColorLightPink:   "lightPink",
	CalendarColorLightBrown:  "lightBrown",
	CalendarColorLightRed:    "lightRed",
}

func (c CalendarColor) Valid() bool {
	return c >= CalendarColorAuto && int(c) < len(calendarColorNames)
}

// String returns the canonical wire and cache name, or "invalid".
func (c CalendarColor) String() string {
	if !c.Valid() {
		return "invalid"
	}
	return calendarColorNames[c]
}

// ThemeIndex returns 0 to 8, or -1 for auto and invalid values.
func (c CalendarColor) ThemeIndex() int {
	if c <= CalendarColorAuto || !c.Valid() {
		return -1
	}
	return int(c) - 1
}

// ParseCalendarColor reads a canonical color name, ignoring case and without
// trimming. "maxColor" and any other name report false.
func ParseCalendarColor(raw string) (CalendarColor, bool) {
	for color, name := range calendarColorNames {
		if strings.EqualFold(raw, name) {
			return CalendarColor(color), true
		}
	}
	return 0, false
}

// CalendarColorFromHex maps a strict #RRGGBB color to the nearest of the nine
// explicit tokens. Any other form, including #RGB, #RRGGBBAA, and padded text,
// reports false. The raw value is not kept.
func CalendarColorFromHex(raw string) (CalendarColor, bool) {
	if len(raw) != 7 || raw[0] != '#' {
		return 0, false
	}
	var channel [3]float64
	for i := range channel {
		hi, okHi := hexDigit(raw[1+2*i])
		lo, okLo := hexDigit(raw[2+2*i])
		if !okHi || !okLo {
			return 0, false
		}
		channel[i] = float64(hi<<4|lo) / 255
	}
	return nearestCalendarColor(channel[0], channel[1], channel[2]), true
}

func hexDigit(b byte) (int, bool) {
	switch {
	case b >= '0' && b <= '9':
		return int(b - '0'), true
	case b >= 'a' && b <= 'f':
		return int(b-'a') + 10, true
	case b >= 'A' && b <= 'F':
		return int(b-'A') + 10, true
	}
	return 0, false
}

const (
	grayMaxSaturation = 0.14
	grayMinLightness  = 0.12
	grayMaxLightness  = 0.92
	brownMaxLightness = 0.40
)

func nearestCalendarColor(r, g, b float64) CalendarColor {
	maxC, minC := math.Max(r, math.Max(g, b)), math.Min(r, math.Min(g, b))
	lightness := (maxC + minC) / 2
	delta := maxC - minC
	if delta == 0 {
		return CalendarColorLightGray
	}
	saturation := delta / (1 - math.Abs(2*lightness-1))
	if saturation < grayMaxSaturation || lightness < grayMinLightness || lightness > grayMaxLightness {
		return CalendarColorLightGray
	}
	var hue float64
	switch maxC {
	case r:
		hue = math.Mod((g-b)/delta, 6)
	case g:
		hue = (b-r)/delta + 2
	default:
		hue = (r-g)/delta + 4
	}
	hue *= 60
	if hue < 0 {
		hue += 360
	}
	switch {
	case hue >= 10 && hue < 45 && lightness < brownMaxLightness:
		return CalendarColorLightBrown
	case hue < 15 || hue >= 345:
		return CalendarColorLightRed
	case hue < 45:
		return CalendarColorLightOrange
	case hue < 70:
		return CalendarColorLightYellow
	case hue < 165:
		return CalendarColorLightGreen
	case hue < 200:
		return CalendarColorLightTeal
	case hue < 265:
		return CalendarColorLightBlue
	default:
		return CalendarColorLightPink
	}
}

// CalendarInput holds a calendar's fields. NewCalendar sanitizes Name.
type CalendarInput struct {
	AccountID shared.AccountID
	ID        CalendarID
	Name      string
	Color     CalendarColor
	IsPrimary bool
	CanEdit   bool
	Visible   bool
	SortOrder int
}

type Calendar struct {
	accountID shared.AccountID
	id        CalendarID
	name      string
	color     CalendarColor
	isPrimary bool
	canEdit   bool
	visible   bool
	sortOrder int
}

// NewCalendar removes invalid UTF-8, controls, and bidirectional marks from the
// name and collapses whitespace. The result must be non-empty and at most
// MaxCalendarNameRunes long.
func NewCalendar(in CalendarInput) (Calendar, error) {
	if in.AccountID == (shared.AccountID{}) {
		return Calendar{}, shared.ErrEmptyIdentifier
	}
	if in.ID == (CalendarID{}) {
		return Calendar{}, ErrInvalidCalendarID
	}
	if !in.Color.Valid() {
		return Calendar{}, ErrInvalidCalendarColor
	}
	if in.SortOrder < 0 {
		return Calendar{}, errNegativeSortOrder
	}
	name := sanitizeCalendarName(in.Name)
	if name == "" || utf8.RuneCountInString(name) > MaxCalendarNameRunes {
		return Calendar{}, ErrInvalidCalendarName
	}
	return Calendar{
		accountID: in.AccountID, id: in.ID, name: name, color: in.Color,
		isPrimary: in.IsPrimary, canEdit: in.CanEdit, visible: in.Visible, sortOrder: in.SortOrder,
	}, nil
}

func sanitizeCalendarName(raw string) string {
	raw = strings.ToValidUTF8(raw, "")
	raw = strings.Map(func(r rune) rune {
		switch {
		case unicode.IsSpace(r):
			return ' '
		case isUnsafeNameRune(r):
			return -1
		default:
			return r
		}
	}, raw)
	return strings.Join(strings.Fields(raw), " ")
}

func (c Calendar) AccountID() shared.AccountID { return c.accountID }

func (c Calendar) ID() CalendarID { return c.id }

func (c Calendar) Name() string { return c.name }

func (c Calendar) Color() CalendarColor { return c.color }

func (c Calendar) IsPrimary() bool { return c.isPrimary }

// CanEdit is false when the provider's edit permission is unknown.
func (c Calendar) CanEdit() bool { return c.canEdit }

func (c Calendar) Visible() bool { return c.visible }

// SortOrder is the provider order among secondary calendars.
func (c Calendar) SortOrder() int { return c.sortOrder }

func (c Calendar) WithVisible(visible bool) Calendar {
	c.visible = visible
	return c
}

// secondaryAutoPalette excludes gray so a calendar never looks disabled.
var secondaryAutoPalette = [...]CalendarColor{
	CalendarColorLightGreen, CalendarColorLightOrange, CalendarColorLightTeal, CalendarColorLightPink,
	CalendarColorLightRed, CalendarColorLightYellow, CalendarColorLightBrown, CalendarColorLightBlue,
}

// EffectiveColor returns the color to draw. An explicit color wins. A primary
// calendar on auto stays auto, which the theme draws with its accent. A
// secondary one hashes its identifier (FNV-1a) into a fixed palette, so its
// color stays distinct and stable across restarts.
func (c Calendar) EffectiveColor() CalendarColor {
	if c.color != CalendarColorAuto {
		return c.color
	}
	if c.isPrimary {
		return CalendarColorAuto
	}
	h := fnv.New32a()
	_, _ = h.Write([]byte(c.id.value))
	return secondaryAutoPalette[h.Sum32()%uint32(len(secondaryAutoPalette))]
}

func (c Calendar) String() string {
	return fmt.Sprintf("Calendar(primary=%t canEdit=%t visible=%t color=%s sortOrder=%d)",
		c.isPrimary, c.canEdit, c.visible, c.color, c.sortOrder)
}

func (c Calendar) GoString() string { return c.String() }

func (c Calendar) Format(state fmt.State, _ rune) { shared.WriteFormatted(state, c.String()) }

func ValidateCalendarList(accountID shared.AccountID, calendars []Calendar) error {
	if len(calendars) > MaxCalendars {
		return errTooManyCalendars
	}
	seen := make(map[string]struct{}, len(calendars))
	primaries := 0
	for _, c := range calendars {
		if c.accountID != accountID {
			return errCalendarAccountMismatch
		}
		if _, dup := seen[c.id.value]; dup {
			return ErrDuplicateCalendarID
		}
		seen[c.id.value] = struct{}{}
		if c.isPrimary {
			primaries++
		}
	}
	if primaries > 1 {
		return ErrMultiplePrimaryCalendars
	}
	return nil
}
