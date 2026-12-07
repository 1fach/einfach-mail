package calendar

import (
	"fmt"
	"strings"
	"testing"

	appcalendar "einfach-mail/internal/application/calendar"
)

func TestCalendarErrorTextExplainsMissingSeriesMaster(t *testing.T) {
	t.Parallel()

	err := fmt.Errorf("commit calendar delta page: %w", appcalendar.ErrSeriesMasterMissing)
	message := calendarErrorMessage(err, true, false, PeriodWeek)

	if !strings.Contains(message, "recurring series") || strings.Contains(message, "Try syncing again") {
		t.Fatalf("message = %q, want an explanation that retrying right away will not help", message)
	}
}
