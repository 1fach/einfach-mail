package workspace

import (
	"context"
	"errors"
	"testing"
	"time"

	"einfach-mail/internal/application/applicationtest"
	appshared "einfach-mail/internal/application/shared"
	domaincalendar "einfach-mail/internal/domain/calendar"
)

// previewSeed is a Wednesday, the day the preview's current week is built
// around.
var previewSeed = time.Date(2030, time.January, 9, 10, 0, 0, 0, time.UTC)

func previewView(start time.Time, days int) domaincalendar.ViewReference {
	return applicationtest.ViewBetween(applicationtest.AccountID("preview"), start, start.AddDate(0, 0, days))
}

func TestPreviewCalendarShowsAReminderAndAnOnlineMeeting(t *testing.T) {
	t.Parallel()

	view := applicationtest.View(applicationtest.AccountID("preview"))
	var withReminder, withMeeting int
	for _, event := range previewCalendarEventsForView(view, previewSeed) {
		if event.Reminder().IsSome() {
			withReminder++
		}
		if event.IsOnlineMeeting() {
			withMeeting++
			if provider, ok := event.OnlineMeetingProvider().Get(); !ok || provider != domaincalendar.OnlineMeetingProviderTeamsForBusiness {
				t.Errorf("preview meeting provider = (%v, %v), want Teams", provider, ok)
			}
		}
	}
	if withReminder != 2 || withMeeting != 1 {
		t.Fatalf("preview events with a reminder = %d, with a meeting = %d; want 2 and 1", withReminder, withMeeting)
	}
}

func TestPreviewProviderOffersNoOnlineMeetings(t *testing.T) {
	t.Parallel()

	_, err := (&previewProvider{}).CalendarOnlineMeetingSupport(context.Background(), applicationtest.AccountID("preview"))
	if !errors.Is(err, appshared.ErrUnsupportedOperation) {
		t.Fatalf("error = %v, want ErrUnsupportedOperation", err)
	}
}

// Every period the calendar can show gets only the events that overlap it, and
// the day, work week, week and month around the seed each have some.
func TestPreviewCalendarEventsOverlapEveryPeriodTheyAreAskedFor(t *testing.T) {
	t.Parallel()

	at := func(month time.Month, day int) time.Time { return time.Date(2030, month, day, 0, 0, 0, 0, time.UTC) }
	cases := []struct {
		name       string
		view       domaincalendar.ViewReference
		minEvents  int
		sameAsWeek bool
	}{
		{"the seed's day", previewView(at(time.January, 9), 1), 2, false},
		{"the seed's work week", previewView(at(time.January, 7), 5), 8, false},
		{"the seed's week", previewView(at(time.January, 7), 7), 8, true},
		{"the seed's month", previewView(at(time.January, 1), 31), 12, false},
		{"an empty far-away day", previewView(at(time.June, 3), 1), 0, false},
	}
	week := previewCalendarEventsForView(previewView(at(time.January, 7), 7), previewSeed)
	for _, tc := range cases {
		events := previewCalendarEventsForView(tc.view, previewSeed)
		if len(events) < tc.minEvents || (tc.minEvents == 0 && len(events) != 0) {
			t.Errorf("%s: %d events, want at least %d", tc.name, len(events), tc.minEvents)
		}
		for _, event := range events {
			if !event.Time().Overlaps(tc.view.Range()) {
				t.Errorf("%s: event %s lies outside the period", tc.name, event.ID().Value())
			}
			if event.Reference() != tc.view {
				t.Errorf("%s: event %s belongs to another view", tc.name, event.ID().Value())
			}
		}
		if tc.sameAsWeek && len(events) != len(week) {
			t.Errorf("%s: %d events, want the week's %d", tc.name, len(events), len(week))
		}
	}
}

// Walking day by day and month by month never panics or returns an event
// outside the period.
func TestPreviewCalendarEventsSurviveNavigation(t *testing.T) {
	t.Parallel()

	for day := 0; day < 70; day++ {
		start := previewSeed.AddDate(0, 0, day-35).Truncate(24 * time.Hour)
		for _, days := range []int{1, 5, 7, 28, 31} {
			view := previewView(start, days)
			for _, event := range previewCalendarEventsForView(view, previewSeed) {
				if !event.Time().Overlaps(view.Range()) {
					t.Fatalf("%d days from %v: event %s outside the period", days, start, event.ID().Value())
				}
			}
		}
	}
}
