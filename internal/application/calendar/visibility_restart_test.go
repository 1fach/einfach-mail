package calendar_test

import (
	"context"
	"errors"
	"testing"

	"einfach-mail/internal/application/applicationtest"
	appcalendar "einfach-mail/internal/application/calendar"
	appshared "einfach-mail/internal/application/shared"
	domaincalendar "einfach-mail/internal/domain/calendar"
	domainshared "einfach-mail/internal/domain/shared"
)

type blockedVisibilityCache struct {
	appcalendar.CalendarCache
	entered chan struct{}
	proceed chan struct{}
}

func (c blockedVisibilityCache) SetCalendarVisible(ctx context.Context, _ domainshared.AccountID, _ domaincalendar.CalendarID, _ bool) error {
	close(c.entered)
	select {
	case <-c.proceed:
		return nil
	case <-ctx.Done():
		return ctx.Err()
	}
}

func TestRestartAndCalendarVisibilitySaveExcludeEachOther(t *testing.T) {
	t.Parallel()
	for _, restartFirst := range []bool{false, true} {
		name := "visibility save first"
		if restartFirst {
			name = "restart first"
		}
		t.Run(name, func(t *testing.T) {
			registry := appshared.NewReservationRegistry()
			cache := blockedVisibilityCache{entered: make(chan struct{}), proceed: make(chan struct{})}
			workflow := appcalendar.NewCalendarWorkflow(applicationtest.AccountID("calendar"), nil, cache, registry, nil)
			var restart *appshared.Reservation
			if restartFirst {
				var err error
				restart, err = registry.ReserveRestart()
				if err != nil {
					t.Fatal(err)
				}
				defer restart.Release()
			}
			done := make(chan error, 1)
			go func() { done <- workflow.SetCalendarVisible(t.Context(), domaincalendar.CalendarID{}, true) }()
			select {
			case <-cache.entered:
				held, err := registry.ReserveRestart()
				held.Release()
				close(cache.proceed)
				if saveErr := <-done; saveErr != nil {
					t.Fatalf("visibility save returned %v", saveErr)
				}
				if restartFirst || !errors.Is(err, appshared.ErrOperationInProgress) {
					t.Fatalf("visibility save overlapped restart admission, which returned %v", err)
				}
			case saveErr := <-done:
				if !restartFirst || !errors.Is(saveErr, appshared.ErrOperationInProgress) {
					t.Fatalf("visibility save returned %v before reaching the cache", saveErr)
				}
			}
		})
	}
}
