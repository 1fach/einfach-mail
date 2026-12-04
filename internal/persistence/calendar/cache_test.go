package calendar_test

import (
	"context"
	"errors"
	"testing"
	"time"

	"einfach-mail/internal/application/applicationtest"
	appshared "einfach-mail/internal/application/shared"
	domaincalendar "einfach-mail/internal/domain/calendar"
	domainshared "einfach-mail/internal/domain/shared"
	persistcalendar "einfach-mail/internal/persistence/calendar"
	"einfach-mail/internal/persistence/crypto"
	"einfach-mail/internal/persistence/store"
)

type calendarTestEnv struct {
	mgr       *store.Manager
	secrets   *crypto.FakeSecretStore
	accountID domainshared.AccountID
	otherID   domainshared.AccountID
	accountDB *store.AccountDB
	cache     *persistcalendar.Cache
}

func newCalendarTestEnv(t *testing.T) *calendarTestEnv {
	t.Helper()
	secrets := crypto.NewFakeSecretStore()
	mgr, err := store.NewManager(store.Options{
		DataRoot: t.TempDir(),
		Secrets:  secrets,
	})
	if err != nil {
		t.Fatalf("NewManager failed: %v", err)
	}
	accountID := applicationtest.AccountID("cal-primary")
	otherID := applicationtest.AccountID("cal-other")
	db, err := mgr.Open(context.Background(), accountID.Value())
	if err != nil {
		t.Fatalf("Open failed: %v", err)
	}
	cache, err := persistcalendar.NewCache(db)
	if err != nil {
		_ = db.Close()
		t.Fatalf("NewCache failed: %v", err)
	}
	t.Cleanup(func() {
		_ = db.Close()
	})
	return &calendarTestEnv{
		mgr:       mgr,
		secrets:   secrets,
		accountID: accountID,
		otherID:   otherID,
		accountDB: db,
		cache:     cache,
	}
}

func (e *calendarTestEnv) reopen(t *testing.T) *persistcalendar.Cache {
	t.Helper()
	if err := e.accountDB.Close(); err != nil {
		t.Fatalf("Close failed: %v", err)
	}
	db, err := e.mgr.Open(context.Background(), e.accountID.Value())
	if err != nil {
		t.Fatalf("reopen failed: %v", err)
	}
	cache, err := persistcalendar.NewCache(db)
	if err != nil {
		_ = db.Close()
		t.Fatalf("NewCache after reopen failed: %v", err)
	}
	e.accountDB = db
	e.cache = cache
	return cache
}

func TestNewCacheRejectsNilAndClosedHandle(t *testing.T) {
	t.Parallel()

	if _, err := persistcalendar.NewCache(nil); !errors.Is(err, appshared.ErrCacheUnavailable) {
		t.Fatalf("NewCache(nil) error = %v, want ErrCacheUnavailable", err)
	}

	env := newCalendarTestEnv(t)
	if err := env.accountDB.Close(); err != nil {
		t.Fatalf("Close failed: %v", err)
	}

	ctx := context.Background()
	ownView := applicationtest.View(env.accountID)
	foreignView := applicationtest.View(env.otherID)
	if _, err := env.cache.EnsureView(ctx, ownView); !errors.Is(err, appshared.ErrCacheUnavailable) {
		t.Fatalf("EnsureView on closed handle = %v, want ErrCacheUnavailable", err)
	}
	if _, err := env.cache.EnsureView(ctx, foreignView); !errors.Is(err, appshared.ErrCacheAccountMismatch) {
		t.Fatalf("EnsureView foreign account on closed handle = %v, want ErrCacheAccountMismatch", err)
	}
}

func TestCalendarAccountScopeMismatchRejected(t *testing.T) {
	t.Parallel()

	env := newCalendarTestEnv(t)
	ctx := context.Background()
	ownView := applicationtest.View(env.accountID)
	foreignView := applicationtest.View(env.otherID)
	foreignCreation := applicationtest.Creation(foreignView, "Foreign")
	foreignEvent := applicationtest.CreatedOccurrence(foreignCreation, "ev-1")
	ownEvent := applicationtest.Occurrence(
		ownView,
		"ev-own",
		"Own",
		ownView.Range().Start().Add(time.Hour),
		ownView.Range().Start().Add(2*time.Hour),
	)
	foreignVersioned := applicationtest.Versioned(foreignEvent)
	foreignUpdate := applicationtest.Update(foreignVersioned, "Updated")
	now := time.Date(2030, 1, 7, 12, 0, 0, 0, time.UTC)
	page := domaincalendar.NewDeltaPage(nil, domaincalendar.CompletedDeltaRound(domaincalendar.NewDeltaLink("https://example.test/c")))

	checks := []struct {
		name string
		fn   func() error
	}{
		{"EnsureView", func() error { _, err := env.cache.EnsureView(ctx, foreignView); return err }},
		{"AccountHasActiveReplacement", func() error {
			_, err := env.cache.AccountHasActiveReplacement(ctx, env.otherID)
			return err
		}},
		{"MarkCalendarWriteSyncRequired", func() error {
			return env.cache.MarkCalendarWriteSyncRequired(ctx, foreignView)
		}},
		{"AccountHasCalendarWriteSyncRequired", func() error {
			_, err := env.cache.AccountHasCalendarWriteSyncRequired(ctx, env.otherID)
			return err
		}},
		{"ClearCalendarWriteSyncRequired", func() error {
			return env.cache.ClearCalendarWriteSyncRequired(ctx, env.otherID)
		}},
		{"CommitCalendarDeltaPage", func() error {
			_, err := env.cache.CommitCalendarDeltaPage(ctx, foreignView, page, now)
			return err
		}},
		{"ReplaceCalendarSnapshot", func() error {
			_, err := env.cache.ReplaceCalendarSnapshot(ctx, foreignView, nil, now)
			return err
		}},
		{"ReplaceCalendarSnapshot foreign event", func() error {
			_, err := env.cache.ReplaceCalendarSnapshot(ctx, ownView, []domaincalendar.Occurrence{foreignEvent}, now)
			return err
		}},
		{"BeginCalendarFullResync", func() error {
			_, err := env.cache.BeginCalendarFullResync(ctx, foreignView, domainshared.None[domaincalendar.DeltaLink]())
			return err
		}},
		{"ListEvents", func() error { _, err := env.cache.ListEvents(ctx, foreignView); return err }},
		{"StageEventCreation", func() error { _, err := env.cache.StageEventCreation(ctx, foreignCreation); return err }},
		{"PendingEventCreation", func() error { _, _, err := env.cache.PendingEventCreation(ctx, env.otherID); return err }},
		{"MarkEventCreationRejected", func() error { return env.cache.MarkEventCreationRejected(ctx, foreignCreation) }},
		{"DiscardEventCreation", func() error { return env.cache.DiscardEventCreation(ctx, foreignCreation) }},
		{"CommitEventCreation foreign creation", func() error {
			return env.cache.CommitEventCreation(ctx, foreignCreation, ownEvent)
		}},
		{"CommitEventCreation foreign event", func() error {
			return env.cache.CommitEventCreation(ctx, applicationtest.Creation(ownView, "Own"), foreignEvent)
		}},
		{"CommitEventUpdate", func() error { return env.cache.CommitEventUpdate(ctx, foreignUpdate, foreignEvent) }},
		{"CommitEventDeletion", func() error { return env.cache.CommitEventDeletion(ctx, foreignVersioned) }},
	}

	for _, tc := range checks {
		t.Run(tc.name, func(t *testing.T) {
			if err := tc.fn(); !errors.Is(err, appshared.ErrCacheAccountMismatch) {
				t.Fatalf("%s error = %v, want ErrCacheAccountMismatch", tc.name, err)
			}
		})
	}
}
