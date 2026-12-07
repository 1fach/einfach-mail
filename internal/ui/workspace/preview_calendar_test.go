package workspace

import (
	"context"
	"errors"
	"testing"

	"einfach-mail/internal/application/applicationtest"
	appshared "einfach-mail/internal/application/shared"
	domaincalendar "einfach-mail/internal/domain/calendar"
)

func TestPreviewCalendarShowsAReminderAndAnOnlineMeeting(t *testing.T) {
	t.Parallel()

	view := applicationtest.View(applicationtest.AccountID("preview"))
	var withReminder, withMeeting int
	for _, event := range previewCalendarEventsForView(view) {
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
