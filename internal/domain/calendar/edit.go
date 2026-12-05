package calendar

import (
	"errors"
	"fmt"
	"strings"
	"time"
	"unicode"

	"einfach-mail/internal/domain/shared"
)

var (
	// ErrInvalidEventVersion reports a missing, oversized, or control-containing provider version.
	ErrInvalidEventVersion = errors.New("calendar event version must be bounded and control-free")
	// ErrInvalidEventUpdateDraft reports an update with an invalid subject or time or date range.
	ErrInvalidEventUpdateDraft = errors.New("calendar event update must contain a title and an ordered UTC or date range")
	// ErrNoEventChanges reports an update whose values equal the captured event.
	ErrNoEventChanges = errors.New("calendar event update must change at least one value")
)

const maxEventVersionBytes = 4096

// EventVersion is the provider version captured when the provider loaded a
// calendar event. It is at most 4,096 UTF-8 bytes and has no control characters.
type EventVersion struct{ value string }

// NewEventVersion validates an opaque provider version without normalizing it.
//
// It returns ErrInvalidEventVersion when value is empty, longer than 4,096
// bytes, or contains a control character.
func NewEventVersion(value string) (EventVersion, error) {
	if value == "" || len(value) > maxEventVersionBytes || strings.ContainsFunc(value, unicode.IsControl) {
		return EventVersion{}, ErrInvalidEventVersion
	}
	return EventVersion{value: value}, nil
}

// Value returns the opaque provider version without normalization.
func (v EventVersion) Value() string { return v.value }

func (EventVersion) String() string { return "EventVersion(" + shared.Redacted + ")" }

// Format prints the redacted form for every verb.
func (v EventVersion) Format(state fmt.State, _ rune) { shared.WriteFormatted(state, v.String()) }

// VersionedEvent is a timed or all-day occurrence paired with the provider
// version captured when it was loaded.
type VersionedEvent struct {
	occurrence Occurrence
	version    EventVersion
}

// NewVersionedEvent pairs an occurrence with its provider version.
func NewVersionedEvent(occurrence Occurrence, version EventVersion) VersionedEvent {
	return VersionedEvent{occurrence: occurrence, version: version}
}

// Occurrence returns the occurrence paired with the provider version.
func (e VersionedEvent) Occurrence() Occurrence { return e.occurrence }

// Version returns the provider version captured with the event values.
func (e VersionedEvent) Version() EventVersion { return e.version }

func (VersionedEvent) String() string { return "VersionedEvent(" + shared.Redacted + ")" }

// Format prints the redacted form for every verb.
func (e VersionedEvent) Format(state fmt.State, _ rune) { shared.WriteFormatted(state, e.String()) }

// EventUpdateDraft is the changed subject and timed or all-day range submitted for an event update.
type EventUpdateDraft struct {
	subject string
	time    OccurrenceTime
}

// NewTimedEventUpdateDraft creates a trimmed non-empty subject and an ordered UTC timed range.
//
// It returns ErrInvalidEventUpdateDraft for a blank subject, control
// characters, an invalid range, or a non-UTC endpoint.
func NewTimedEventUpdateDraft(subject string, start, end time.Time) (EventUpdateDraft, error) {
	normalized, ok := normalizedEventSubject(subject)
	if !ok {
		return EventUpdateDraft{}, ErrInvalidEventUpdateDraft
	}
	occurrenceTime, err := NewTimedOccurrence(start, end)
	if err != nil {
		return EventUpdateDraft{}, ErrInvalidEventUpdateDraft
	}
	return EventUpdateDraft{subject: normalized, time: occurrenceTime}, nil
}

// NewAllDayEventUpdateDraft creates a trimmed non-empty subject and an
// ordered all-day date range from start to endExclusive.
//
// It returns ErrInvalidEventUpdateDraft for a blank subject, control
// characters, or an empty or reversed date range.
func NewAllDayEventUpdateDraft(subject string, start, endExclusive Date) (EventUpdateDraft, error) {
	normalized, ok := normalizedEventSubject(subject)
	if !ok {
		return EventUpdateDraft{}, ErrInvalidEventUpdateDraft
	}
	occurrenceTime, err := NewAllDayOccurrence(start, endExclusive)
	if err != nil {
		return EventUpdateDraft{}, ErrInvalidEventUpdateDraft
	}
	return EventUpdateDraft{subject: normalized, time: occurrenceTime}, nil
}

// Subject returns the requested subject.
func (d EventUpdateDraft) Subject() string { return d.subject }

// Time returns the requested UTC time range or all-day date range.
func (d EventUpdateDraft) Time() OccurrenceTime { return d.time }

// matches reports whether occurrence already has the draft's subject and time.
func (d EventUpdateDraft) matches(occurrence Occurrence) bool {
	return occurrence.subject == shared.Some(d.subject) && occurrence.time.Equal(d.time)
}

func (EventUpdateDraft) String() string { return "EventUpdateDraft(" + shared.Redacted + ")" }

// Format prints the redacted form for every verb.
func (d EventUpdateDraft) Format(state fmt.State, _ rune) { shared.WriteFormatted(state, d.String()) }

// EventUpdate is a requested update based on a provider-versioned event.
type EventUpdate struct {
	source VersionedEvent
	draft  EventUpdateDraft
}

// NewEventUpdate creates an update when the subject, time or dates changed.
//
// It returns ErrNoEventChanges when the requested values equal the captured event.
func NewEventUpdate(source VersionedEvent, draft EventUpdateDraft) (EventUpdate, error) {
	if draft.matches(source.occurrence) {
		return EventUpdate{}, ErrNoEventChanges
	}
	return EventUpdate{source: source, draft: draft}, nil
}

// Source returns the versioned event being changed.
func (u EventUpdate) Source() VersionedEvent { return u.source }

// Draft returns the requested event values.
func (u EventUpdate) Draft() EventUpdateDraft { return u.draft }

// Confirms reports whether event is the captured event, in the same account
// and view, with the requested subject and time.
func (u EventUpdate) Confirms(event Occurrence) bool {
	captured := u.source.occurrence
	return event.reference.Equal(captured.reference) && event.id == captured.id && u.draft.matches(event)
}

func (EventUpdate) String() string { return "EventUpdate(" + shared.Redacted + ")" }

// Format prints the redacted form for every verb.
func (u EventUpdate) Format(state fmt.State, _ rune) { shared.WriteFormatted(state, u.String()) }
