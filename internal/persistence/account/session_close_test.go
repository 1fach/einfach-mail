package account_test

import (
	"context"
	"errors"
	"sync/atomic"
	"testing"
	"time"

	appaccount "einfach-mail/internal/application/account"
	"einfach-mail/internal/application/applicationtest"
	appmail "einfach-mail/internal/application/mail"
	appshared "einfach-mail/internal/application/shared"
	domainmail "einfach-mail/internal/domain/mail"
	persistaccount "einfach-mail/internal/persistence/account"
	"einfach-mail/internal/persistence/crypto"
	"einfach-mail/internal/persistence/store"
)

func newSessionFactoryOverStore(t *testing.T, provider testSessionProvider) *appaccount.AccountSessionFactory {
	t.Helper()
	mgr, err := store.NewManager(store.Options{DataRoot: t.TempDir(), Secrets: crypto.NewFakeSecretStore()})
	if err != nil {
		t.Fatalf("NewManager failed: %v", err)
	}
	caches, err := persistaccount.NewFactory(mgr)
	if err != nil {
		t.Fatalf("NewFactory failed: %v", err)
	}
	return appaccount.NewAccountSessionFactory(provider, caches)
}

func newTestSessionProvider() testSessionProvider {
	return testSessionProvider{
		MailProvider:     applicationtest.NewMailProvider(),
		CalendarProvider: applicationtest.NewCalendarProvider(),
	}
}

func TestSessionCloseReleasesHandleSoCacheRemovalIsNotInUse(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	accountID := applicationtest.AccountID("close-release")
	factory := newSessionFactoryOverStore(t, newTestSessionProvider())

	abandoned, err := factory.OpenSession(ctx, accountID)
	if err != nil {
		t.Fatalf("OpenSession(first) error = %v", err)
	}
	reopened, err := factory.OpenSession(ctx, accountID)
	if err != nil {
		t.Fatalf("OpenSession(second) error = %v", err)
	}

	if err := reopened.RemoveAccountCache(ctx, accountID); !errors.Is(err, appshared.ErrCacheInUse) {
		t.Fatalf("RemoveAccountCache with another open handle = %v, want ErrCacheInUse", err)
	}
	if err := abandoned.Close(); err != nil {
		t.Fatalf("Close() error = %v", err)
	}
	if err := abandoned.Close(); err != nil {
		t.Fatalf("second Close() error = %v, want idempotent nil", err)
	}
	if err := reopened.RemoveAccountCache(ctx, accountID); err != nil {
		t.Fatalf("RemoveAccountCache after the other handle closed = %v, want nil", err)
	}
	if err := reopened.Close(); err != nil {
		t.Fatalf("Close() after removal error = %v, want nil", err)
	}
}

func TestSessionCloseKeepsCacheAndRecoveryMarkerAndFailsLaterOperationsCleanly(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	accountID := applicationtest.AccountID("close-marker")
	provider := newTestSessionProvider()
	var dispatched atomic.Int32
	provider.MailProvider.SendFn = func() error {
		dispatched.Add(1)
		return appmail.ErrSendOutcomeUnknown
	}
	factory := newSessionFactoryOverStore(t, provider)

	session, err := factory.OpenSession(ctx, accountID)
	if err != nil {
		t.Fatalf("OpenSession() error = %v", err)
	}
	now := time.Date(2030, 1, 10, 12, 0, 0, 0, time.UTC)
	recipient, _ := domainmail.ParseRecipient("grace@example.test")
	subject, _ := domainmail.ParseSubject("Close Synthetic")
	outcome, err := session.Mail().SendMessage(ctx, domainmail.NewDraft(recipient, subject, "Hello"), now)
	if err != nil || outcome.Kind != appmail.SendOutcomeUnknown {
		t.Fatalf("SendMessage = (%v, %v), want SendOutcomeUnknown", outcome.Kind, err)
	}

	if err := session.Close(); err != nil {
		t.Fatalf("Close() error = %v", err)
	}
	if _, err := session.Mail().SynchronizeAccount(ctx, now, nil); !errors.Is(err, appshared.ErrCacheUnavailable) {
		t.Fatalf("SynchronizeAccount after Close = %v, want ErrCacheUnavailable", err)
	}

	reopened, err := factory.OpenSession(ctx, accountID)
	if err != nil {
		t.Fatalf("OpenSession() after Close error = %v, want the cache and its key intact", err)
	}
	if err := reopened.RemoveAccountCache(ctx, accountID); !errors.Is(err, appaccount.ErrPendingMailSend) {
		t.Fatalf("RemoveAccountCache with surviving marker = %v, want ErrPendingMailSend", err)
	}
	if got := dispatched.Load(); got != 1 {
		t.Fatalf("send dispatched %d times, want 1 (no replay)", got)
	}
	if err := reopened.Close(); err != nil {
		t.Fatalf("Close() error = %v", err)
	}
}
