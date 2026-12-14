package shared_test

import (
	"context"
	"errors"
	"fmt"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"einfach-mail/internal/application/applicationtest"
	appshared "einfach-mail/internal/application/shared"
	domaincalendar "einfach-mail/internal/domain/calendar"
	domainshared "einfach-mail/internal/domain/shared"
)

func TestAccountReservationExcludesItsFoldersAndViews(t *testing.T) {
	t.Parallel()
	registry := appshared.NewReservationRegistry()
	account := applicationtest.AccountID("a")
	other := applicationtest.AccountID("b")

	held, err := registry.ReserveAccount(account)
	if err != nil {
		t.Fatalf("ReserveAccount() error = %v", err)
	}
	if _, err := registry.ReserveAccount(account); !errors.Is(err, appshared.ErrOperationInProgress) {
		t.Fatalf("second ReserveAccount() error = %v, want ErrOperationInProgress", err)
	}
	if _, err := registry.ReserveFolders(applicationtest.FolderRef(account, "inbox")); !errors.Is(err, appshared.ErrOperationInProgress) {
		t.Fatalf("ReserveFolders() under account error = %v, want ErrOperationInProgress", err)
	}
	if _, err := registry.ReserveCalendarView(applicationtest.View(account)); !errors.Is(err, appshared.ErrOperationInProgress) {
		t.Fatalf("ReserveCalendarView() under account error = %v, want ErrOperationInProgress", err)
	}
	otherHeld, err := registry.ReserveFolders(applicationtest.FolderRef(other, "inbox"))
	if err != nil {
		t.Fatalf("ReserveFolders() for other account error = %v", err)
	}
	otherHeld.Release()

	held.Release()
	held.Release()
	again, err := registry.ReserveAccount(account)
	if err != nil {
		t.Fatalf("ReserveAccount() after release error = %v", err)
	}
	again.Release()
}

func TestFolderAndViewReservationsBlockTheAccount(t *testing.T) {
	t.Parallel()
	registry := appshared.NewReservationRegistry()
	account := applicationtest.AccountID("a")
	inbox := applicationtest.FolderRef(account, "inbox")
	archive := applicationtest.FolderRef(account, "archive")

	folders, err := registry.ReserveFolders(inbox, inbox)
	if err != nil {
		t.Fatalf("ReserveFolders(duplicate) error = %v", err)
	}
	if _, err := registry.ReserveAccount(account); !errors.Is(err, appshared.ErrOperationInProgress) {
		t.Fatalf("ReserveAccount() with folder held error = %v, want ErrOperationInProgress", err)
	}
	if _, err := registry.ReserveFolders(archive, inbox); !errors.Is(err, appshared.ErrOperationInProgress) {
		t.Fatalf("ReserveFolders(overlap) error = %v, want ErrOperationInProgress", err)
	}
	archiveHeld, err := registry.ReserveFolders(archive)
	if err != nil {
		t.Fatalf("ReserveFolders(archive) after failed overlap error = %v; a failed reservation must reserve nothing", err)
	}
	archiveHeld.Release()
	folders.Release()

	view := applicationtest.View(account)
	viewHeld, err := registry.ReserveCalendarView(view)
	if err != nil {
		t.Fatalf("ReserveCalendarView() error = %v", err)
	}
	sameView := domaincalendar.NewViewReference(account, view.Range())
	if _, err := registry.ReserveCalendarView(sameView); !errors.Is(err, appshared.ErrOperationInProgress) {
		t.Fatalf("ReserveCalendarView(equal view) error = %v, want ErrOperationInProgress", err)
	}
	if _, err := registry.ReserveAccount(account); !errors.Is(err, appshared.ErrOperationInProgress) {
		t.Fatalf("ReserveAccount() with view held error = %v, want ErrOperationInProgress", err)
	}
	viewHeld.Release()
	if held, err := registry.ReserveAccount(account); err != nil {
		t.Fatalf("ReserveAccount() after releases error = %v", err)
	} else {
		held.Release()
	}
}

func TestNilReservationReleaseIsSafe(t *testing.T) {
	t.Parallel()
	var reservation *appshared.Reservation
	reservation.Release()
}

func TestConcurrentAccountReservationsAdmitOneHolder(t *testing.T) {
	t.Parallel()
	registry := appshared.NewReservationRegistry()
	account := applicationtest.AccountID("a")
	folder := applicationtest.FolderRef(account, "inbox")
	view := applicationtest.View(account)

	var holders, inside atomic.Int32
	var wg sync.WaitGroup
	for worker := range 64 {
		wg.Go(func() {
			for range 50 {
				var reservation *appshared.Reservation
				var err error
				switch worker % 3 {
				case 0:
					reservation, err = registry.ReserveAccount(account)
				case 1:
					reservation, err = registry.ReserveFolders(folder)
				default:
					reservation, err = registry.ReserveCalendarView(view)
				}
				if errors.Is(err, appshared.ErrOperationInProgress) {
					continue
				}
				if err != nil {
					t.Errorf("reserve error = %v", err)
					return
				}
				if worker%3 == 0 && inside.Load() != 0 {
					t.Error("account reserved while a folder or view was held")
				}
				inside.Add(1)
				holders.Add(1)
				inside.Add(-1)
				reservation.Release()
			}
		})
	}
	wg.Wait()
	if holders.Load() == 0 {
		t.Fatal("no goroutine acquired a reservation")
	}
}

func TestAccountRecoveryTracksMailAndViews(t *testing.T) {
	t.Parallel()
	recovery := appshared.NewAccountRecovery()
	view := applicationtest.View(applicationtest.AccountID("a"))

	if recovery.MailSyncReady() {
		t.Fatal("new recovery state allows mail writes")
	}
	if got := recovery.CalendarWriteReadiness(view); got != appshared.CalendarViewSyncRequired {
		t.Fatalf("CalendarWriteReadiness() = %v, want ViewSyncRequired", got)
	}
	recovery.MarkMailSyncReady()
	recovery.MarkCalendarViewSynchronized(view)
	if !recovery.MailSyncReady() || recovery.CalendarWriteReadiness(view) != appshared.CalendarWriteReady {
		t.Fatal("recovery state not ready after syncs")
	}
	recovery.MarkMailSyncRequired()
	if recovery.MailSyncReady() {
		t.Fatal("MarkMailSyncRequired() left mail writes allowed")
	}
	recovery.MarkMailSyncReady()
	recovery.Reset()
	if recovery.MailSyncReady() || recovery.CalendarWriteReadiness(view) != appshared.CalendarViewSyncRequired {
		t.Fatal("Reset() kept completed syncs")
	}
}

func TestMailSyncCutoffIsNinetyDays(t *testing.T) {
	t.Parallel()
	start := time.Date(2030, 4, 1, 12, 0, 0, 0, time.UTC)
	if got, want := appshared.MailSyncCutoff(start), start.AddDate(0, 0, -90); !got.Equal(want) {
		t.Fatalf("MailSyncCutoff() = %v, want %v", got, want)
	}
	if appshared.MaxDeltaPagesPerAttempt != 1_000 || appshared.MaxSyncResponseBytes != 64<<20 {
		t.Fatal("sync budgets changed")
	}
}

func TestSyncAttemptRejectsRepeatedCursors(t *testing.T) {
	t.Parallel()
	attempt := appshared.NewSyncAttempt()
	if err := attempt.StartRequest("", true); err != nil {
		t.Fatalf("StartRequest(initial) error = %v", err)
	}
	if err := attempt.StartRequest("", true); !errors.Is(err, appshared.ErrRepeatedCursor) {
		t.Fatalf("StartRequest(initial again) error = %v, want ErrRepeatedCursor", err)
	}
	if err := attempt.StartRequest("next-1", false); err != nil {
		t.Fatalf("StartRequest(next-1) error = %v", err)
	}
	if err := attempt.AcceptPage(10, "next-1", true); !errors.Is(err, appshared.ErrRepeatedCursor) {
		t.Fatalf("AcceptPage(repeated next) error = %v, want ErrRepeatedCursor", err)
	}
	if err := attempt.AcceptPage(10, "next-1", false); err != nil {
		t.Fatalf("AcceptPage(complete round) error = %v", err)
	}
}

func TestSyncAttemptAllowsOneReset(t *testing.T) {
	t.Parallel()
	attempt := appshared.NewSyncAttempt()
	if err := attempt.StartRequest("cursor", false); err != nil {
		t.Fatal(err)
	}
	if err := attempt.RestartAfterReset(); err != nil {
		t.Fatalf("first RestartAfterReset() error = %v", err)
	}
	if err := attempt.StartRequest("cursor", false); err != nil {
		t.Fatalf("StartRequest() after reset error = %v; reset must forget cursors", err)
	}
	if err := attempt.RestartAfterReset(); !errors.Is(err, appshared.ErrRepeatedDeltaReset) {
		t.Fatalf("second RestartAfterReset() error = %v, want ErrRepeatedDeltaReset", err)
	}
}

func TestSyncAttemptEnforcesBudgets(t *testing.T) {
	t.Parallel()
	t.Run("pages", func(t *testing.T) {
		t.Parallel()
		attempt := appshared.NewSyncAttempt()
		for page := 1; page < appshared.MaxDeltaPagesPerAttempt; page++ {
			if err := attempt.PageCommitted(false); err != nil {
				t.Fatalf("PageCommitted() page %d error = %v", page, err)
			}
		}
		if err := attempt.PageCommitted(false); !errors.Is(err, appshared.ErrPageLimitExceeded) {
			t.Fatalf("PageCommitted() at limit error = %v, want ErrPageLimitExceeded", err)
		}
		if attempt.Pages() != appshared.MaxDeltaPagesPerAttempt {
			t.Fatalf("Pages() = %d", attempt.Pages())
		}
	})
	t.Run("final page at limit completes", func(t *testing.T) {
		t.Parallel()
		attempt := appshared.NewSyncAttempt()
		for range appshared.MaxDeltaPagesPerAttempt - 1 {
			_ = attempt.PageCommitted(false)
		}
		if err := attempt.PageCommitted(true); err != nil {
			t.Fatalf("PageCommitted(complete) error = %v", err)
		}
	})
	t.Run("bytes", func(t *testing.T) {
		t.Parallel()
		attempt := appshared.NewSyncAttempt()
		if err := attempt.AddResponseBytes(appshared.MaxSyncResponseBytes); err != nil {
			t.Fatalf("AddResponseBytes(limit) error = %v", err)
		}
		if err := attempt.AddResponseBytes(1); !errors.Is(err, appshared.ErrResponseLimitExceeded) {
			t.Fatalf("AddResponseBytes(over) error = %v, want ErrResponseLimitExceeded", err)
		}
		if err := appshared.NewSyncAttempt().AddResponseBytes(-1); !errors.Is(err, appshared.ErrResponseLimitExceeded) {
			t.Fatalf("AddResponseBytes(-1) error = %v, want ErrResponseLimitExceeded", err)
		}
	})
}

func TestRateLimitedErrorMatchesCategory(t *testing.T) {
	t.Parallel()
	err := fmt.Errorf("sync: %w", &appshared.RateLimitedError{RetryAfter: domainshared.Some(30 * time.Second)})
	if !errors.Is(err, appshared.ErrRateLimited) {
		t.Fatal("RateLimitedError does not match ErrRateLimited")
	}
	var limited *appshared.RateLimitedError
	if !errors.As(err, &limited) {
		t.Fatal("errors.As() did not find RateLimitedError")
	}
	if delay, ok := limited.RetryAfter.Get(); !ok || delay != 30*time.Second {
		t.Fatalf("RetryAfter = %v, %t", delay, ok)
	}
}

func TestOutcomeUnknownTreatsCancellationAsUncertain(t *testing.T) {
	t.Parallel()
	unknown := errors.New("synthetic unknown")
	tests := []struct {
		name string
		err  error
		want bool
	}{
		{"provider unknown", fmt.Errorf("write: %w", unknown), true},
		{"cancelled", context.Canceled, true},
		{"deadline", fmt.Errorf("write: %w", context.DeadlineExceeded), true},
		{"definite rejection", appshared.ErrAccessDenied, false},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			t.Parallel()
			if got := appshared.OutcomeUnknown(test.err, unknown); got != test.want {
				t.Fatalf("OutcomeUnknown() = %t, want %t", got, test.want)
			}
		})
	}
}

func TestCalendarViewReservationsAreIndependentPerCalendar(t *testing.T) {
	t.Parallel()
	registry := appshared.NewReservationRegistry()
	account := applicationtest.AccountID("acct-multi")
	primary := applicationtest.View(account)
	one := primary.ForCalendar(applicationtest.Must(domaincalendar.NewCalendarID("one")))
	two := primary.ForCalendar(applicationtest.Must(domaincalendar.NewCalendarID("two")))

	primaryHeld, err := registry.ReserveCalendarView(primary)
	if err != nil {
		t.Fatalf("ReserveCalendarView(primary) error = %v", err)
	}
	oneHeld, err := registry.ReserveCalendarView(one)
	if err != nil {
		t.Fatalf("ReserveCalendarView(one) beside primary error = %v", err)
	}
	twoHeld, err := registry.ReserveCalendarView(two)
	if err != nil {
		t.Fatalf("ReserveCalendarView(two) beside primary and one error = %v", err)
	}
	if _, err := registry.ReserveCalendarView(one); !errors.Is(err, appshared.ErrOperationInProgress) {
		t.Fatalf("ReserveCalendarView(one again) error = %v, want ErrOperationInProgress", err)
	}
	if _, err := registry.ReserveCalendarView(primary); !errors.Is(err, appshared.ErrOperationInProgress) {
		t.Fatalf("ReserveCalendarView(primary again) error = %v, want ErrOperationInProgress", err)
	}
	if _, err := registry.ReserveAccount(account); !errors.Is(err, appshared.ErrOperationInProgress) {
		t.Fatalf("ReserveAccount() with secondary views held error = %v, want ErrOperationInProgress", err)
	}
	primaryHeld.Release()
	twoHeld.Release()
	if _, err := registry.ReserveAccount(account); !errors.Is(err, appshared.ErrOperationInProgress) {
		t.Fatalf("ReserveAccount() with one view still held error = %v, want ErrOperationInProgress", err)
	}
	oneHeld.Release()
	account2, err := registry.ReserveAccount(account)
	if err != nil {
		t.Fatalf("ReserveAccount() after releases error = %v", err)
	}
	if _, err := registry.ReserveCalendarView(two); !errors.Is(err, appshared.ErrOperationInProgress) {
		t.Fatalf("ReserveCalendarView(secondary) under account error = %v, want ErrOperationInProgress", err)
	}
	account2.Release()
}
