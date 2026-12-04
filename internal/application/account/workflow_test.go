package account_test

import (
	"context"
	"errors"
	"sync"
	"testing"

	appaccount "einfach-mail/internal/application/account"
	"einfach-mail/internal/application/applicationtest"
	appshared "einfach-mail/internal/application/shared"
	domainaccount "einfach-mail/internal/domain/account"
	domainshared "einfach-mail/internal/domain/shared"
)

var _ appaccount.AccountProvider = (*fakeAccountProvider)(nil)

// fakeAccountProvider is a scriptable AccountProvider. Its function fields
// are set before use; the call log is safe for concurrent use.
type fakeAccountProvider struct {
	applicationtest.CallLog

	saved      domainshared.Option[appaccount.ConnectedAccount]
	savedID    domainshared.Option[domainshared.AccountID]
	connect    func(*appaccount.OperationCancellation) (appaccount.ConnectedAccount, error)
	reauthFor  domainshared.AccountID
	signOutErr error
	savedIDErr error
}

func (p *fakeAccountProvider) RestoreAccount(context.Context) (appaccount.ConnectedAccount, bool, error) {
	p.Record("RestoreAccount")
	account, found := p.saved.Get()
	return account, found, nil
}

func (p *fakeAccountProvider) SavedCredentialAccountID(context.Context) (domainshared.AccountID, bool, error) {
	p.Record("SavedCredentialAccountID")
	if p.savedIDErr != nil {
		return domainshared.AccountID{}, false, p.savedIDErr
	}
	id, found := p.savedID.Get()
	return id, found, nil
}

func (p *fakeAccountProvider) ConnectAccount(
	_ context.Context,
	_ appaccount.ConnectionRequest,
	cancellation *appaccount.OperationCancellation,
) (appaccount.ConnectedAccount, error) {
	p.Record("ConnectAccount")
	return p.connect(cancellation)
}

func (p *fakeAccountProvider) DiscoverExchangeEwsEndpoint(
	context.Context,
	appaccount.ExchangeEwsDiscoveryRequest,
) (appaccount.ExchangeEwsDiscoveryResult, error) {
	p.Record("DiscoverExchangeEwsEndpoint")
	return appaccount.ExchangeEwsDiscoveryResult{Kind: appaccount.DiscoveryEndpoint}, nil
}

func (p *fakeAccountProvider) ReauthorizeAccount(
	_ context.Context,
	_ domainshared.AccountID,
	_ appaccount.PermissionRequest,
	cancellation *appaccount.OperationCancellation,
) (appaccount.ConnectedAccount, error) {
	p.Record("ReauthorizeAccount")
	if err := cancellation.BeginCredentialCommit(); err != nil {
		return appaccount.ConnectedAccount{}, err
	}
	return connected(p.reauthFor), nil
}

func (p *fakeAccountProvider) SignOut(context.Context) error {
	p.Record("SignOut")
	return p.signOutErr
}

func connected(id domainshared.AccountID) appaccount.ConnectedAccount {
	profile := applicationtest.Must(domainaccount.NewProfile(id, domainaccount.Identity{
		DisplayName:       "Synthetic User",
		MailboxAddress:    "user@example.test",
		UserPrincipalName: "user@example.test",
	}, domainaccount.FullAccessCapabilities()))
	return appaccount.ConnectedAccount{Profile: profile, ProviderKind: appaccount.ProviderMicrosoftGraph}
}

func committingConnect(id domainshared.AccountID) func(*appaccount.OperationCancellation) (appaccount.ConnectedAccount, error) {
	return func(cancellation *appaccount.OperationCancellation) (appaccount.ConnectedAccount, error) {
		if err := cancellation.BeginCredentialCommit(); err != nil {
			return appaccount.ConnectedAccount{}, err
		}
		return connected(id), nil
	}
}

func TestConnectAccountAllowsOneActiveAccount(t *testing.T) {
	t.Parallel()
	id := applicationtest.AccountID("one")
	provider := &fakeAccountProvider{connect: committingConnect(id)}
	workflow := appaccount.NewAccountWorkflow(provider)

	if _, err := workflow.ConnectAccount(context.Background(), appaccount.Microsoft365ConnectionRequest(), nil); err != nil {
		t.Fatalf("ConnectAccount() error = %v", err)
	}
	if active, ok := workflow.ActiveAccount(); !ok || active.ID() != id {
		t.Fatal("connected account is not active")
	}
	if _, err := workflow.ConnectAccount(context.Background(), appaccount.Microsoft365ConnectionRequest(), nil); !errors.Is(err, appaccount.ErrAccountAlreadyConnected) {
		t.Fatalf("second ConnectAccount() error = %v, want ErrAccountAlreadyConnected", err)
	}
	if _, err := workflow.DiscoverExchangeEwsEndpoint(context.Background(), appaccount.StartEwsDiscovery("user@example.test")); !errors.Is(err, appaccount.ErrAccountAlreadyConnected) {
		t.Fatalf("DiscoverExchangeEwsEndpoint() while active error = %v", err)
	}
	if provider.Count("ConnectAccount") != 1 || provider.Count("DiscoverExchangeEwsEndpoint") != 0 {
		t.Fatal("refused operations reached the provider")
	}
}

func TestConnectAccountCancellationBeforeCommit(t *testing.T) {
	t.Parallel()
	provider := &fakeAccountProvider{connect: committingConnect(applicationtest.AccountID("one"))}
	workflow := appaccount.NewAccountWorkflow(provider)
	cancellation := appaccount.NewOperationCancellation()
	cancellation.Cancel()

	if _, err := workflow.ConnectAccount(context.Background(), appaccount.Microsoft365ConnectionRequest(), cancellation); !errors.Is(err, appaccount.ErrSignInCancelled) {
		t.Fatalf("ConnectAccount() error = %v, want ErrSignInCancelled", err)
	}
	if _, active := workflow.ActiveAccount(); active {
		t.Fatal("cancelled connection became active")
	}
	select {
	case <-cancellation.Done():
	default:
		t.Fatal("Done() not closed after cancellation")
	}
}

func TestOperationCancellationAfterCommitHasNoEffect(t *testing.T) {
	t.Parallel()
	cancellation := appaccount.NewOperationCancellation()
	if err := cancellation.BeginCredentialCommit(); err != nil {
		t.Fatal(err)
	}
	cancellation.Cancel()
	if err := cancellation.BeginCredentialCommit(); err != nil {
		t.Fatalf("BeginCredentialCommit() after cancel error = %v", err)
	}
	select {
	case <-cancellation.Done():
		t.Fatal("Done() closed after the commit started")
	default:
	}
}

func TestConcurrentAccountOperationIsInProgress(t *testing.T) {
	t.Parallel()
	entered, release := make(chan struct{}), make(chan struct{})
	id := applicationtest.AccountID("one")
	provider := &fakeAccountProvider{connect: func(*appaccount.OperationCancellation) (appaccount.ConnectedAccount, error) {
		close(entered)
		<-release
		return connected(id), nil
	}}
	workflow := appaccount.NewAccountWorkflow(provider)

	var wg sync.WaitGroup
	wg.Go(func() {
		if _, err := workflow.ConnectAccount(context.Background(), appaccount.Microsoft365ConnectionRequest(), nil); err != nil {
			t.Errorf("ConnectAccount() error = %v", err)
		}
	})
	<-entered
	if err := workflow.SignOut(context.Background()); !errors.Is(err, appshared.ErrOperationInProgress) {
		t.Errorf("SignOut() during connect error = %v, want ErrOperationInProgress", err)
	}
	if _, _, err := workflow.RestoreAccount(context.Background()); !errors.Is(err, appshared.ErrOperationInProgress) {
		t.Errorf("RestoreAccount() during connect error = %v, want ErrOperationInProgress", err)
	}
	close(release)
	wg.Wait()
	if provider.Count("SignOut") != 0 {
		t.Fatal("concurrent sign-out reached the provider")
	}
}

func TestRestoreAccount(t *testing.T) {
	t.Parallel()
	id := applicationtest.AccountID("one")
	provider := &fakeAccountProvider{saved: domainshared.Some(connected(id))}
	workflow := appaccount.NewAccountWorkflow(provider)
	if _, found, err := workflow.RestoreAccount(context.Background()); err != nil || !found {
		t.Fatalf("RestoreAccount() = %t, %v", found, err)
	}
	if active, ok := workflow.ActiveAccount(); !ok || active.ID() != id {
		t.Fatal("restored account is not active")
	}

	empty := appaccount.NewAccountWorkflow(&fakeAccountProvider{})
	if _, found, err := empty.RestoreAccount(context.Background()); err != nil || found {
		t.Fatalf("RestoreAccount(no saved) = %t, %v", found, err)
	}
	if _, active := empty.ActiveAccount(); active {
		t.Fatal("no saved account but one is active")
	}
}

func TestReauthorizeAccountKeepsIdentity(t *testing.T) {
	t.Parallel()
	id, other := applicationtest.AccountID("one"), applicationtest.AccountID("two")
	provider := &fakeAccountProvider{saved: domainshared.Some(connected(id)), reauthFor: id}
	workflow := appaccount.NewAccountWorkflow(provider)

	if _, err := workflow.ReauthorizeAccount(context.Background(), id, appaccount.PermissionSendMail, nil); !errors.Is(err, appaccount.ErrAccountNotConnected) {
		t.Fatalf("ReauthorizeAccount() without active account error = %v", err)
	}
	if _, _, err := workflow.RestoreAccount(context.Background()); err != nil {
		t.Fatal(err)
	}
	if _, err := workflow.ReauthorizeAccount(context.Background(), other, appaccount.PermissionSendMail, nil); !errors.Is(err, appshared.ErrAccountMismatch) {
		t.Fatalf("ReauthorizeAccount(other) error = %v, want ErrAccountMismatch", err)
	}
	if _, err := workflow.ReauthorizeAccount(context.Background(), id, appaccount.PermissionSendMail, nil); err != nil {
		t.Fatalf("ReauthorizeAccount() error = %v", err)
	}

	provider.reauthFor = other
	if _, err := workflow.ReauthorizeAccount(context.Background(), id, appaccount.PermissionCurrent, nil); !errors.Is(err, appshared.ErrAccountMismatch) {
		t.Fatalf("ReauthorizeAccount() returning another account error = %v", err)
	}
	if active, _ := workflow.ActiveAccount(); active.ID() != id {
		t.Fatal("a mismatched reauthorization replaced the active account")
	}
}

// recordingRemover is an AccountCacheRemover that logs into a shared call log.
type recordingRemover struct {
	log *applicationtest.CallLog
	id  domainshared.AccountID
	err error
}

func (r *recordingRemover) RemoveAccountCache(_ context.Context, id domainshared.AccountID) error {
	r.log.Record("RemoveAccountCache")
	r.id = id
	return r.err
}

func TestRemoveCacheAndSignOutOrder(t *testing.T) {
	t.Parallel()
	id := applicationtest.AccountID("one")
	provider := &fakeAccountProvider{saved: domainshared.Some(connected(id)), savedID: domainshared.Some(id)}
	workflow := appaccount.NewAccountWorkflow(provider)
	if _, _, err := workflow.RestoreAccount(context.Background()); err != nil {
		t.Fatal(err)
	}
	remover := &recordingRemover{log: &provider.CallLog}

	if err := workflow.RemoveCacheAndSignOut(context.Background(), remover); err != nil {
		t.Fatalf("RemoveCacheAndSignOut() error = %v", err)
	}
	want := []string{"RestoreAccount", "SavedCredentialAccountID", "RemoveAccountCache", "SignOut"}
	if got := provider.Calls(); len(got) != len(want) || got[1] != want[1] || got[2] != want[2] || got[3] != want[3] {
		t.Fatalf("calls = %v, want %v", got, want)
	}
	if remover.id != id {
		t.Fatal("removed the cache of another account")
	}
	if _, active := workflow.ActiveAccount(); active {
		t.Fatal("account still active after sign-out")
	}
}

func TestRemoveCacheAndSignOutStopsOnFailure(t *testing.T) {
	t.Parallel()
	id := applicationtest.AccountID("one")
	tests := []struct {
		name     string
		provider *fakeAccountProvider
		remover  error
		want     error
	}{
		{"identity unavailable", &fakeAccountProvider{}, nil, appaccount.ErrSavedAccountIdentityUnavailable},
		{"identity error", &fakeAccountProvider{savedIDErr: appshared.ErrCredentialStoreUnavailable}, nil, appshared.ErrCredentialStoreUnavailable},
		{"pending send", &fakeAccountProvider{savedID: domainshared.Some(id)}, appaccount.ErrPendingMailSend, appaccount.ErrPendingMailSend},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			t.Parallel()
			workflow := appaccount.NewAccountWorkflow(test.provider)
			remover := &recordingRemover{log: &test.provider.CallLog, err: test.remover}
			if err := workflow.RemoveCacheAndSignOut(context.Background(), remover); !errors.Is(err, test.want) {
				t.Fatalf("RemoveCacheAndSignOut() error = %v, want %v", err, test.want)
			}
			if test.provider.Count("SignOut") != 0 {
				t.Fatal("signed out although an earlier step failed")
			}
		})
	}
}
