package workspace

import (
	"context"
	"errors"
	"sync"
	"sync/atomic"
	"testing"

	"github.com/egoist/mygo/ui"

	appaccount "einfach-mail/internal/application/account"
	appshared "einfach-mail/internal/application/shared"
	domainaccount "einfach-mail/internal/domain/account"
	domainshared "einfach-mail/internal/domain/shared"
	uiaccount "einfach-mail/internal/ui/account"
	uisettings "einfach-mail/internal/ui/settings"
)

// leaseCacheFactory opens caches that behave like the encrypted store for
// handle ownership: removing an account through one handle fails with
// ErrCacheInUse while another handle of the account is still open.
type leaseCacheFactory struct {
	mu      sync.Mutex
	handles []*leaseCache
}

func (f *leaseCacheFactory) OpenForAccount(_ context.Context, accountID domainshared.AccountID) (appaccount.SessionCache, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	handle := &leaseCache{parent: f}
	f.handles = append(f.handles, handle)
	return handle, nil
}

func (f *leaseCacheFactory) RemoveForAccount(context.Context, domainshared.AccountID) error {
	return nil
}

// openHandles counts handles that are neither closed nor removed.
func (f *leaseCacheFactory) openHandles() int {
	f.mu.Lock()
	defer f.mu.Unlock()
	open := 0
	for _, handle := range f.handles {
		if !handle.closed {
			open++
		}
	}
	return open
}

// closeCalls returns how many times each opened handle was closed, in open order.
func (f *leaseCacheFactory) closeCalls() []int {
	f.mu.Lock()
	defer f.mu.Unlock()
	calls := make([]int, len(f.handles))
	for i, handle := range f.handles {
		calls[i] = handle.closeCalls
	}
	return calls
}

type leaseCache struct {
	previewSessionCache
	parent     *leaseCacheFactory
	closed     bool
	closeCalls int
}

func (c *leaseCache) Close() error {
	c.parent.mu.Lock()
	defer c.parent.mu.Unlock()
	c.closeCalls++
	c.closed = true
	return nil
}

func (c *leaseCache) RemoveAccount(context.Context, domainshared.AccountID) error {
	c.parent.mu.Lock()
	defer c.parent.mu.Unlock()
	for _, handle := range c.parent.handles {
		if handle != c && !handle.closed {
			return appshared.ErrCacheInUse
		}
	}
	c.closed = true
	return nil
}

// identityProvider fails the saved-identity lookup that starts sign-out.
type identityProvider struct {
	*previewProvider
	failIdentity atomic.Bool
}

func (p *identityProvider) SavedCredentialAccountID(ctx context.Context) (domainshared.AccountID, bool, error) {
	if p.failIdentity.Load() {
		return domainshared.AccountID{}, false, errors.New("synthetic credential store failure")
	}
	return p.previewProvider.SavedCredentialAccountID(ctx)
}

func newLeaseWorkspace(t *testing.T) (*Workspace, *appaccount.AccountSessionFactory, *leaseCacheFactory, *identityProvider) {
	t.Helper()
	account := previewAccount(PreviewFullAccess)
	provider := &identityProvider{previewProvider: &previewProvider{account: account, restores: true}}
	workflow := appaccount.NewAccountWorkflow(provider)
	if _, found, err := workflow.RestoreAccount(context.Background()); err != nil || !found {
		t.Fatalf("restore synthetic account: found=%v err=%v", found, err)
	}
	caches := &leaseCacheFactory{}
	sessions := appaccount.NewAccountSessionFactory(provider, caches)
	w := NewWorkspace(Options{
		Workflow:           workflow,
		SessionFactory:     sessions,
		SettingsStore:      uisettings.NewMemoryStore(uisettings.AppearanceSettings{}),
		SkipInitialRestore: true,
	})
	w.Account().SetConnectedAccountForPreview(account)
	return w, sessions, caches, provider
}

func TestWorkspaceRetryRestoreAfterFailedSignOutThenSignOutRemovesCache(t *testing.T) {
	w, _, caches, provider := newLeaseWorkspace(t)
	tt := ui.NewTester(w.Build, 1280, 800)

	waitWorkspaceUntil(t, tt, func() bool { return w.Session() != nil }, "Settings session open at launch")
	first := w.Session()

	provider.failIdentity.Store(true)
	if err := tt.Click("Sign out"); err != nil {
		t.Fatalf("click Sign out: %v", err)
	}
	waitWorkspaceUntil(t, tt, func() bool { return w.Account().Status().Kind == uiaccount.StatusFailed },
		"sign-out failure at the identity step")
	provider.failIdentity.Store(false)

	if err := tt.Click("Retry account restore"); err != nil {
		t.Fatalf("click Retry account restore: %v", err)
	}
	waitWorkspaceUntil(t, tt, func() bool {
		return w.Account().Status().Kind == uiaccount.StatusConnected && w.Session() != nil && w.Session() != first
	}, "restore reopened a second session")

	if got := caches.openHandles(); got != 1 {
		t.Fatalf("open cache handles after retry restore = %d, want 1 (calls per handle %v)", got, caches.closeCalls())
	}

	if err := tt.Click("Sign out"); err != nil {
		t.Fatalf("click Sign out after restore: %v", err)
	}
	waitWorkspaceUntil(t, tt, func() bool {
		return w.Account().Status().Kind == uiaccount.StatusDisconnected || w.Account().CacheRemovalError() != nil
	}, "sign-out outcome")
	if err := w.Account().CacheRemovalError(); err != nil {
		t.Fatalf("sign-out cache removal error = %v, want none", err)
	}
	if w.Session() != nil {
		t.Fatal("session retained after successful sign-out")
	}
}

func TestWorkspaceReleasesEveryDroppedSessionHandleExactlyOnce(t *testing.T) {
	t.Run("restore", func(t *testing.T) {
		w, _, caches, _ := newLeaseWorkspace(t)
		tt := ui.NewTester(w.Build, 1280, 800)
		waitWorkspaceUntil(t, tt, func() bool { return w.Session() != nil }, "Settings session open at launch")

		w.Account().StartRestore()
		waitWorkspaceUntil(t, tt, func() bool {
			return w.Account().Status().Kind == uiaccount.StatusConnected && len(caches.closeCalls()) == 2
		}, "restore reopened a session")

		if got := caches.closeCalls(); got[0] != 1 || got[1] != 0 {
			t.Fatalf("close calls per handle = %v, want [1 0]", got)
		}
	})

	t.Run("account switch", func(t *testing.T) {
		w, _, caches, _ := newLeaseWorkspace(t)
		tt := ui.NewTester(w.Build, 1280, 800)
		waitWorkspaceUntil(t, tt, func() bool { return w.Session() != nil }, "Settings session open at launch")

		w.Account().SetConnectedAccountForPreview(otherPreviewAccount(t))
		w.NavigateTo(DestinationMail)
		waitWorkspaceUntil(t, tt, func() bool {
			return w.Session() != nil && w.Session().AccountID().Value() == "second-account"
		}, "second account session open")

		if got := caches.closeCalls(); got[0] != 1 || got[1] != 0 {
			t.Fatalf("close calls per handle = %v, want [1 0]", got)
		}
	})

	t.Run("sign-out", func(t *testing.T) {
		w, _, caches, _ := newLeaseWorkspace(t)
		tt := ui.NewTester(w.Build, 1280, 800)
		waitWorkspaceUntil(t, tt, func() bool { return w.Session() != nil }, "Settings session open at launch")

		if err := tt.Click("Sign out"); err != nil {
			t.Fatalf("click Sign out: %v", err)
		}
		waitWorkspaceUntil(t, tt, func() bool { return w.Account().Status().Kind == uiaccount.StatusDisconnected },
			"sign-out completed")

		if got := caches.closeCalls(); len(got) != 1 || got[0] != 1 {
			t.Fatalf("close calls per handle = %v, want [1]", got)
		}
	})

	t.Run("app shutdown", func(t *testing.T) {
		w, _, caches, _ := newLeaseWorkspace(t)
		tt := ui.NewTester(w.Build, 1280, 800)
		waitWorkspaceUntil(t, tt, func() bool { return w.Session() != nil }, "Settings session open at launch")

		w.Close()
		w.Close()

		if w.Session() != nil {
			t.Fatal("session retained after Close")
		}
		if got := caches.closeCalls(); len(got) != 1 || got[0] != 1 {
			t.Fatalf("close calls per handle = %v, want [1]", got)
		}
	})

	t.Run("stale open result", func(t *testing.T) {
		w, sessions, caches, _ := newLeaseWorkspace(t)
		acc, ok := w.Account().ConnectedAccount()
		if !ok {
			t.Fatal("expected a connected account")
		}
		session, err := sessions.OpenSession(context.Background(), acc.Profile.ID())
		if err != nil {
			t.Fatalf("open session: %v", err)
		}

		w.finishOpenContent(w.openGen+1, DestinationMail, acc, session, nil)

		if w.Session() != nil {
			t.Fatal("stale open result became the workspace session")
		}
		if got := caches.closeCalls(); len(got) != 1 || got[0] != 1 {
			t.Fatalf("close calls per handle = %v, want [1]", got)
		}
	})
}

func otherPreviewAccount(t *testing.T) appaccount.ConnectedAccount {
	t.Helper()
	id, err := domainshared.NewAccountID("second-account")
	if err != nil {
		t.Fatalf("account id: %v", err)
	}
	profile, err := domainaccount.NewProfile(id, domainaccount.Identity{
		DisplayName:       "Second Account",
		MailboxAddress:    "second@example.test",
		UserPrincipalName: "second@example.test",
	}, domainaccount.FullAccessCapabilities())
	if err != nil {
		t.Fatalf("profile: %v", err)
	}
	return appaccount.ConnectedAccount{Profile: profile, ProviderKind: appaccount.ProviderMicrosoftGraph}
}
