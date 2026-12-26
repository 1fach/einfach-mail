package account_test

import (
	"context"
	"errors"
	"sync"
	"testing"
	"time"

	appaccount "einfach-mail/internal/application/account"
	"einfach-mail/internal/application/applicationtest"
	appcalendar "einfach-mail/internal/application/calendar"
	appmail "einfach-mail/internal/application/mail"
	appshared "einfach-mail/internal/application/shared"
	domainaccount "einfach-mail/internal/domain/account"
	domainmail "einfach-mail/internal/domain/mail"
	domainshared "einfach-mail/internal/domain/shared"
	persistaccount "einfach-mail/internal/persistence/account"
	"einfach-mail/internal/persistence/crypto"
	"einfach-mail/internal/persistence/store"
)

type testSessionProvider struct {
	*applicationtest.MailProvider
	*applicationtest.CalendarProvider
}

type fakeAccountProvider struct {
	account   appaccount.ConnectedAccount
	signedOut bool
}

func (p *fakeAccountProvider) RestoreAccount(context.Context) (appaccount.ConnectedAccount, bool, error) {
	if p.signedOut {
		return appaccount.ConnectedAccount{}, false, nil
	}
	return p.account, true, nil
}

func (p *fakeAccountProvider) SavedCredentialAccountID(context.Context) (domainshared.AccountID, bool, error) {
	if p.signedOut {
		return domainshared.AccountID{}, false, nil
	}
	return p.account.Profile.ID(), true, nil
}

func (p *fakeAccountProvider) ConnectAccount(
	context.Context,
	appaccount.ConnectionRequest,
	*appaccount.OperationCancellation,
) (appaccount.ConnectedAccount, error) {
	return p.account, nil
}

func (p *fakeAccountProvider) DiscoverExchangeEwsEndpoint(
	context.Context,
	appaccount.ExchangeEwsDiscoveryRequest,
) (appaccount.ExchangeEwsDiscoveryResult, error) {
	return appaccount.ExchangeEwsDiscoveryResult{}, appshared.ErrUnsupportedOperation
}

func (p *fakeAccountProvider) ReauthorizeAccount(
	context.Context,
	domainshared.AccountID,
	appaccount.PermissionRequest,
	*appaccount.OperationCancellation,
) (appaccount.ConnectedAccount, error) {
	return p.account, nil
}

func (p *fakeAccountProvider) SignOut(context.Context) error {
	p.signedOut = true
	return nil
}

func TestEndToEndMailCalendarAndAccountWorkflowsWithEncryptedPersistence(t *testing.T) {
	t.Parallel()

	ctx := context.Background()
	secrets := crypto.NewFakeSecretStore()
	mgr, err := store.NewManager(store.Options{
		DataRoot: t.TempDir(),
		Secrets:  secrets,
	})
	if err != nil {
		t.Fatalf("NewManager failed: %v", err)
	}
	cacheFactory, err := persistaccount.NewFactory(mgr)
	if err != nil {
		t.Fatalf("NewFactory failed: %v", err)
	}

	accountID := applicationtest.AccountID("e2e")
	profile, err := domainaccount.NewProfile(
		accountID,
		domainaccount.Identity{
			DisplayName:    "Ada",
			MailboxAddress: "ada@example.test",
		},
		domainaccount.Capabilities{},
	)
	if err != nil {
		t.Fatalf("NewProfile failed: %v", err)
	}
	accountProvider := &fakeAccountProvider{
		account: appaccount.ConnectedAccount{
			Profile:      profile,
			ProviderKind: appaccount.ProviderMicrosoftGraph,
		},
	}
	accountWorkflow := appaccount.NewAccountWorkflow(accountProvider)
	if _, found, err := accountWorkflow.RestoreAccount(ctx); err != nil || !found {
		t.Fatalf("RestoreAccount = (%v, %v), want found", found, err)
	}

	mailProv := applicationtest.NewMailProvider()
	calProv := applicationtest.NewCalendarProvider()
	inboxRef := applicationtest.FolderRef(accountID, "inbox")
	archiveRef := applicationtest.FolderRef(accountID, "archive")
	msgID := applicationtest.MessageID("m1")
	mailProv.Folders = []domainmail.Folder{
		applicationtest.Folder(inboxRef, domainshared.None[domainmail.FolderKind]()),
		applicationtest.Folder(archiveRef, domainshared.None[domainmail.FolderKind]()),
	}
	mailProv.WellKnown = map[domainmail.FolderKind]domainmail.FolderReference{
		domainmail.FolderKindInbox:   inboxRef,
		domainmail.FolderKindArchive: archiveRef,
	}
	mailProv.Deltas = map[domainmail.FolderReference][]applicationtest.DeltaStep{
		inboxRef: {
			{
				Response: appmail.NewDeltaPageResponse(
					domainmail.NewDeltaPage(
						[]domainmail.DeltaChange{applicationtest.UpsertChange(msgID)},
						domainmail.CompletedDeltaRound(domainmail.NewDeltaLink("https://example.test/delta/inbox")),
					),
					128,
				),
			},
		},
	}

	sessionFactory := appaccount.NewAccountSessionFactory(
		testSessionProvider{MailProvider: mailProv, CalendarProvider: calProv},
		cacheFactory,
	)

	session, err := sessionFactory.OpenSession(ctx, accountID)
	if err != nil {
		t.Fatalf("OpenSession failed: %v", err)
	}

	syncStart := time.Date(2030, 1, 10, 12, 0, 0, 0, time.UTC)
	if _, err := session.Mail().SynchronizeAccount(ctx, syncStart, nil); err != nil {
		t.Fatalf("SynchronizeAccount failed: %v", err)
	}

	opened, err := session.Mail().OpenMessage(ctx, inboxRef, msgID)
	if err != nil || opened.LoadedFromCache() {
		t.Fatalf("first OpenMessage = (fromCache=%v, err=%v), want (false, nil)", opened.LoadedFromCache(), err)
	}
	openedCached, err := session.Mail().OpenMessage(ctx, inboxRef, msgID)
	if err != nil || !openedCached.LoadedFromCache() {
		t.Fatalf("second OpenMessage = (fromCache=%v, err=%v), want (true, nil)", openedCached.LoadedFromCache(), err)
	}

	if _, err := session.Mail().SetMessageReadState(ctx, inboxRef, msgID, domainmail.ReadStateRead); err != nil {
		t.Fatalf("SetMessageReadState failed: %v", err)
	}

	// An uncertain send leaves a durable marker that blocks RemoveCacheAndSignOut.
	mailProv.SendFn = func() error { return appmail.ErrSendOutcomeUnknown }
	recipient, _ := domainmail.ParseRecipient("grace@example.test")
	subject, _ := domainmail.ParseSubject("E2E Synthetic")
	sendOutcome, err := session.Mail().SendMessage(ctx, domainmail.NewDraft(recipient, subject, "Hello"), syncStart)
	if err != nil || sendOutcome.Kind != appmail.SendOutcomeUnknown {
		t.Fatalf("SendMessage = (%v, %v), want SendOutcomeUnknown", sendOutcome.Kind, err)
	}

	view := applicationtest.View(accountID)
	if _, err := session.Calendar().SyncView(ctx, view); err != nil {
		t.Fatalf("Calendar SyncView failed: %v", err)
	}
	creation := applicationtest.Creation(view, "E2E Event")
	createOutcome, err := session.Calendar().CreateEvent(ctx, creation)
	if err != nil || createOutcome.Kind != appcalendar.CreationCached {
		t.Fatalf("Calendar CreateEvent = (%v, %v), want CreationCached", createOutcome.Kind, err)
	}

	if err := accountWorkflow.RemoveCacheAndSignOut(ctx, session); !errors.Is(err, appaccount.ErrPendingMailSend) {
		t.Fatalf("RemoveCacheAndSignOut with pending send = %v, want ErrPendingMailSend", err)
	}
	if accountProvider.signedOut {
		t.Fatal("account signed out despite blocked cache removal")
	}

	if err := session.Mail().ResolvePendingSend(ctx, sendOutcome.Pending.OperationID()); err != nil {
		t.Fatalf("ResolvePendingSend failed: %v", err)
	}
	if err := accountWorkflow.RemoveCacheAndSignOut(ctx, session); err != nil {
		t.Fatalf("RemoveCacheAndSignOut after resolution failed: %v", err)
	}
	if !accountProvider.signedOut {
		t.Fatal("expected account to be signed out")
	}

	paths, err := mgr.PathsForAccount(accountID.Value())
	if err != nil {
		t.Fatalf("PathsForAccount failed: %v", err)
	}
	if exists, err := store.EncryptedDataExists(paths.DatabasePath); err != nil || exists {
		t.Fatalf("EncryptedDataExists after sign-out = (%v, %v), want (false, nil)", exists, err)
	}
}

func TestConcurrentSessionsShareCacheSafelyUnderRaceDetector(t *testing.T) {
	t.Parallel()

	ctx := context.Background()
	factory, _, _ := newAccountTestFactory(t)
	accountID := applicationtest.AccountID("concurrent-sessions")

	mailProv := applicationtest.NewMailProvider()
	calProv := applicationtest.NewCalendarProvider()
	inboxRef := applicationtest.FolderRef(accountID, "inbox")
	mailProv.Folders = []domainmail.Folder{
		applicationtest.Folder(inboxRef, domainshared.None[domainmail.FolderKind]()),
	}

	sessionFactory := appaccount.NewAccountSessionFactory(
		testSessionProvider{MailProvider: mailProv, CalendarProvider: calProv},
		factory,
	)

	s1, err := sessionFactory.OpenSession(ctx, accountID)
	if err != nil {
		t.Fatalf("OpenSession(1) failed: %v", err)
	}
	s2, err := sessionFactory.OpenSession(ctx, accountID)
	if err != nil {
		t.Fatalf("OpenSession(2) failed: %v", err)
	}

	if _, err := s1.Mail().SynchronizeAccount(ctx, time.Date(2030, 1, 7, 12, 0, 0, 0, time.UTC), nil); err != nil {
		t.Fatalf("SynchronizeAccount failed: %v", err)
	}

	var wg sync.WaitGroup
	for i := range 8 {
		wg.Add(1)
		go func(idx int) {
			defer wg.Done()
			session := s1
			if idx%2 == 1 {
				session = s2
			}
			if _, err := session.Mail().ListCachedFolders(ctx); err != nil {
				t.Errorf("concurrent ListCachedFolders failed: %v", err)
			}
			if _, err := session.Calendar().LoadCachedView(ctx, applicationtest.View(accountID)); err != nil {
				t.Errorf("concurrent LoadCachedView failed: %v", err)
			}
		}(i)
	}
	wg.Wait()
}

// A crash ends the session with no clear, so the next session finds the message.
// A sign-out removes the cache, and the message goes with it. A write that comes
// after the session closed fails and leaves nothing behind.
func TestComposerRecoverySurvivesACrashAndGoesWithTheCacheOnSignOut(t *testing.T) {
	t.Parallel()

	ctx := context.Background()
	mgr, err := store.NewManager(store.Options{DataRoot: t.TempDir(), Secrets: crypto.NewFakeSecretStore()})
	if err != nil {
		t.Fatalf("NewManager failed: %v", err)
	}
	cacheFactory, err := persistaccount.NewFactory(mgr)
	if err != nil {
		t.Fatalf("NewFactory failed: %v", err)
	}
	accountID := applicationtest.AccountID("recovery")
	sessions := appaccount.NewAccountSessionFactory(
		testSessionProvider{MailProvider: applicationtest.NewMailProvider(), CalendarProvider: applicationtest.NewCalendarProvider()},
		cacheFactory,
	)
	snapshot := applicationtest.Must(domainmail.NewComposerRecovery(domainmail.ComposerRecoveryInput{
		Kind:    domainmail.RecoveryNewMessage,
		To:      "grace@example.test",
		Subject: "Synthetic crash",
		Body:    "{}",
		Files:   []string{"/tmp/synthetic/report.txt"},
	}))

	first, err := sessions.OpenSession(ctx, accountID)
	if err != nil {
		t.Fatalf("OpenSession failed: %v", err)
	}
	if err := first.Mail().KeepComposerRecovery(ctx, first.Mail().NextComposerRecoveryTicket(), snapshot); err != nil {
		t.Fatalf("KeepComposerRecovery failed: %v", err)
	}
	// The process dies: the cache closes with no clear.
	if err := first.Close(); err != nil {
		t.Fatalf("Close failed: %v", err)
	}
	if err := first.Mail().KeepComposerRecovery(ctx, first.Mail().NextComposerRecoveryTicket(), snapshot); !errors.Is(err, appshared.ErrCacheUnavailable) {
		t.Fatalf("a write after the session closed = %v, want ErrCacheUnavailable", err)
	}

	second, err := sessions.OpenSession(ctx, accountID)
	if err != nil {
		t.Fatalf("OpenSession after the crash failed: %v", err)
	}
	got, found, err := second.Mail().LoadComposerRecovery(ctx)
	if err != nil || !found || got.Input().Subject != "Synthetic crash" || got.Input().Files[0] != "/tmp/synthetic/report.txt" {
		t.Fatalf("LoadComposerRecovery after the crash = (found %v, %v), want the message kept", found, err)
	}
	if _, found, err := second.Mail().LoadPendingSend(ctx); err != nil || found {
		t.Fatalf("a kept message left a send marker: (%v, %v)", found, err)
	}

	if err := second.RemoveAccountCache(ctx, accountID); err != nil {
		t.Fatalf("RemoveAccountCache failed: %v", err)
	}
	_ = second.Close()
	third, err := sessions.OpenSession(ctx, accountID)
	if err != nil {
		t.Fatalf("OpenSession after the sign-out failed: %v", err)
	}
	t.Cleanup(func() { _ = third.Close() })
	if _, found, err := third.Mail().LoadComposerRecovery(ctx); err != nil || found {
		t.Fatalf("LoadComposerRecovery after the sign-out = (found %v, %v), want none", found, err)
	}
}
