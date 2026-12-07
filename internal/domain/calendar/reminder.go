package calendar

import (
	"errors"
	"fmt"
	"math"

	"einfach-mail/internal/domain/shared"
)

// ErrInvalidReminder reports a reminder lead time outside 0 to MaxReminderMinutes.
var ErrInvalidReminder = errors.New("calendar reminder must be between zero and the maximum number of minutes")

// MaxReminderMinutes is the largest reminder lead time Microsoft Graph stores
// in its 32-bit reminderMinutesBeforeStart field.
const MaxReminderMinutes = math.MaxInt32

// Reminder is how many minutes before an event starts its reminder fires.
type Reminder struct{ minutes int }

// NewReminder validates a reminder lead time.
//
// It returns ErrInvalidReminder when minutes is negative or above MaxReminderMinutes.
func NewReminder(minutes int) (Reminder, error) {
	if minutes < 0 || minutes > MaxReminderMinutes {
		return Reminder{}, ErrInvalidReminder
	}
	return Reminder{minutes: minutes}, nil
}

// Minutes returns the lead time in minutes before the event starts.
func (r Reminder) Minutes() int { return r.minutes }

func (Reminder) String() string { return "Reminder(" + shared.Redacted + ")" }

// Format prints the redacted form for every verb.
func (r Reminder) Format(state fmt.State, _ rune) { shared.WriteFormatted(state, r.String()) }

// ReminderSettingKind is what a draft asks of an event's reminder.
type ReminderSettingKind int

const (
	// ReminderUnspecified leaves the reminder out of the request, so a new
	// event takes the server default and an edited event keeps its reminder.
	ReminderUnspecified ReminderSettingKind = iota
	// ReminderOff turns the reminder off.
	ReminderOff
	// ReminderOn turns the reminder on at a lead time.
	ReminderOn
)

func (k ReminderSettingKind) String() string {
	switch k {
	case ReminderUnspecified:
		return "Unspecified"
	case ReminderOff:
		return "Off"
	case ReminderOn:
		return "On"
	default:
		return fmt.Sprintf("ReminderSettingKind(%d)", int(k))
	}
}

// ReminderSetting is the reminder a draft requests. The zero value is
// ReminderUnspecified.
type ReminderSetting struct {
	kind     ReminderSettingKind
	reminder Reminder
}

// ClearReminder requests that the event has no reminder.
func ClearReminder() ReminderSetting { return ReminderSetting{kind: ReminderOff} }

// SetReminder requests that the event has reminder.
func SetReminder(reminder Reminder) ReminderSetting {
	return ReminderSetting{kind: ReminderOn, reminder: reminder}
}

// Kind returns whether the reminder is unspecified, off, or on.
func (s ReminderSetting) Kind() ReminderSettingKind { return s.kind }

// IsSpecified reports whether the setting asks for a reminder write.
func (s ReminderSetting) IsSpecified() bool { return s.kind != ReminderUnspecified }

// Reminder returns the requested reminder, and false unless the setting turns it on.
func (s ReminderSetting) Reminder() (Reminder, bool) {
	return s.reminder, s.kind == ReminderOn
}

// Matches reports whether an event's actual reminder already satisfies the
// setting. An unspecified setting matches any reminder.
func (s ReminderSetting) Matches(actual shared.Option[Reminder]) bool {
	switch s.kind {
	case ReminderOff:
		return !actual.IsSome()
	case ReminderOn:
		return actual == shared.Some(s.reminder)
	default:
		return true
	}
}

func (s ReminderSetting) String() string {
	if s.kind == ReminderOn {
		return "ReminderSetting{On(" + shared.Redacted + ")}"
	}
	return "ReminderSetting{" + s.kind.String() + "}"
}

// Format prints the redacted form for every verb.
func (s ReminderSetting) Format(state fmt.State, _ rune) { shared.WriteFormatted(state, s.String()) }
