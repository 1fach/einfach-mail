package calendar

import (
	"errors"
	"fmt"
	"math"

	"einfach-mail/internal/domain/shared"
)

var ErrInvalidReminder = errors.New("calendar reminder must be between zero and the maximum number of minutes")

// MaxReminderMinutes is the limit of Microsoft Graph's 32-bit
// reminderMinutesBeforeStart field.
const MaxReminderMinutes = math.MaxInt32

// Reminder is how many minutes before an event starts its reminder fires.
type Reminder struct{ minutes int }

func NewReminder(minutes int) (Reminder, error) {
	if minutes < 0 || minutes > MaxReminderMinutes {
		return Reminder{}, ErrInvalidReminder
	}
	return Reminder{minutes: minutes}, nil
}

func (r Reminder) Minutes() int { return r.minutes }

func (Reminder) String() string { return "Reminder(" + shared.Redacted + ")" }

func (r Reminder) Format(state fmt.State, _ rune) { shared.WriteFormatted(state, r.String()) }

type ReminderSettingKind int

const (
	// ReminderUnspecified leaves the reminder out of the request, so a new event
	// takes the server default and an edited event keeps its reminder.
	ReminderUnspecified ReminderSettingKind = iota
	ReminderOff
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

func ClearReminder() ReminderSetting { return ReminderSetting{kind: ReminderOff} }

func SetReminder(reminder Reminder) ReminderSetting {
	return ReminderSetting{kind: ReminderOn, reminder: reminder}
}

func (s ReminderSetting) Kind() ReminderSettingKind { return s.kind }

func (s ReminderSetting) IsSpecified() bool { return s.kind != ReminderUnspecified }

func (s ReminderSetting) Reminder() (Reminder, bool) {
	return s.reminder, s.kind == ReminderOn
}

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

func (s ReminderSetting) Format(state fmt.State, _ rune) { shared.WriteFormatted(state, s.String()) }
