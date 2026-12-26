package shared_test

import (
	"errors"
	"testing"

	"einfach-mail/internal/application/applicationtest"
	appshared "einfach-mail/internal/application/shared"
)

func TestRestartReservationExcludesInFlightAndNewOperations(t *testing.T) {
	t.Parallel()
	registry := appshared.NewReservationRegistry()
	account := applicationtest.AccountID("first")
	other := applicationtest.AccountID("second")
	for name, operation := range map[string]func() (*appshared.Reservation, error){
		"account": func() (*appshared.Reservation, error) { return registry.ReserveAccount(account) },
		"folder": func() (*appshared.Reservation, error) {
			return registry.ReserveFolders(applicationtest.FolderRef(other, "inbox"))
		},
		"calendar view": func() (*appshared.Reservation, error) {
			return registry.ReserveCalendarView(applicationtest.View(other))
		},
		"local write": registry.ReserveLocalWrite,
	} {
		t.Run(name, func(t *testing.T) {
			inFlight, err := operation()
			if err != nil {
				t.Fatal(err)
			}
			if _, err := registry.ReserveRestart(); !errors.Is(err, appshared.ErrOperationInProgress) {
				t.Fatalf("restart while operation is in flight returned %v", err)
			}
			inFlight.Release()

			restart, err := registry.ReserveRestart()
			if err != nil {
				t.Fatal(err)
			}
			defer restart.Release()
			newWrite := make(chan error, 1)
			go func() {
				reservation, err := operation()
				reservation.Release()
				newWrite <- err
			}()
			if err := <-newWrite; !errors.Is(err, appshared.ErrOperationInProgress) {
				t.Fatalf("new operation while restart is queued returned %v", err)
			}
			restart.Release()
			reopened, err := operation()
			if err != nil {
				t.Fatal(err)
			}
			reopened.Release()
		})
	}
}
