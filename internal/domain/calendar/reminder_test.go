package calendar_test

import (
	"errors"
	"math"
	"testing"

	"einfach-mail/internal/domain/calendar"
	"einfach-mail/internal/domain/shared"
	"einfach-mail/internal/domain/shared/redacttest"
)

func reminder(t *testing.T, minutes int) calendar.Reminder {
	t.Helper()
	r, err := calendar.NewReminder(minutes)
	if err != nil {
		t.Fatal(err)
	}
	return r
}

func TestNewReminderBoundsTheLeadTime(t *testing.T) {
	t.Parallel()
	for _, minutes := range []int{0, 15, calendar.MaxReminderMinutes} {
		got, err := calendar.NewReminder(minutes)
		if err != nil || got.Minutes() != minutes {
			t.Errorf("NewReminder(%d) = %v, %v", minutes, got.Minutes(), err)
		}
	}
	for _, minutes := range []int{-1, calendar.MaxReminderMinutes + 1, math.MinInt} {
		if _, err := calendar.NewReminder(minutes); !errors.Is(err, calendar.ErrInvalidReminder) {
			t.Errorf("NewReminder(%d) error = %v", minutes, err)
		}
	}
}

func TestReminderSettingMatchesAnEventsActualReminder(t *testing.T) {
	t.Parallel()
	fifteen, thirty := reminder(t, 15), reminder(t, 30)
	cases := []struct {
		name    string
		setting calendar.ReminderSetting
		actual  shared.Option[calendar.Reminder]
		want    bool
	}{
		{"unspecified matches none", calendar.ReminderSetting{}, shared.None[calendar.Reminder](), true},
		{"unspecified matches some", calendar.ReminderSetting{}, shared.Some(fifteen), true},
		{"off matches none", calendar.ClearReminder(), shared.None[calendar.Reminder](), true},
		{"off rejects some", calendar.ClearReminder(), shared.Some(fifteen), false},
		{"on rejects none", calendar.SetReminder(fifteen), shared.None[calendar.Reminder](), false},
		{"on matches same minutes", calendar.SetReminder(fifteen), shared.Some(fifteen), true},
		{"on rejects other minutes", calendar.SetReminder(fifteen), shared.Some(thirty), false},
		{"on at time of event rejects none", calendar.SetReminder(reminder(t, 0)), shared.None[calendar.Reminder](), false},
	}
	for _, tc := range cases {
		if got := tc.setting.Matches(tc.actual); got != tc.want {
			t.Errorf("%s: Matches() = %v, want %v", tc.name, got, tc.want)
		}
	}
}

func TestReminderSettingKindsAndAccessors(t *testing.T) {
	t.Parallel()
	var unspecified calendar.ReminderSetting
	if unspecified.Kind() != calendar.ReminderUnspecified || unspecified.IsSpecified() {
		t.Errorf("zero value = %v, specified %v", unspecified.Kind(), unspecified.IsSpecified())
	}
	off := calendar.ClearReminder()
	if off.Kind() != calendar.ReminderOff || !off.IsSpecified() {
		t.Errorf("ClearReminder() = %v, specified %v", off.Kind(), off.IsSpecified())
	}
	if _, ok := off.Reminder(); ok {
		t.Error("an off setting reported a reminder")
	}
	on := calendar.SetReminder(reminder(t, 0))
	got, ok := on.Reminder()
	if on.Kind() != calendar.ReminderOn || !on.IsSpecified() || !ok || got.Minutes() != 0 {
		t.Errorf("SetReminder(0) = %v, %v, %v", on.Kind(), got.Minutes(), ok)
	}
}

func TestReminderValuesHideTheirLeadTimeInFormatting(t *testing.T) {
	t.Parallel()
	r := reminder(t, 4242)
	for _, value := range []any{r, calendar.SetReminder(r), calendar.ClearReminder(), calendar.ReminderSetting{}} {
		redacttest.AssertHides(t, value, "4242")
	}
}
