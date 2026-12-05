package account_test

import (
	"context"
	"errors"
	"sync"
	"testing"

	appaccount "einfach-mail/internal/application/account"
	"einfach-mail/internal/application/applicationtest"
	appcalendar "einfach-mail/internal/application/calendar"
	appshared "einfach-mail/internal/application/shared"
	domaincalendar "einfach-mail/internal/domain/calendar"
	domainshared "einfach-mail/internal/domain/shared"
)

// sessionCache is one account's mail and calendar cache with removal.
type sessionCache struct {
	*applicationtest.MailCache
	*applicationtest.CalendarCache

	removeErr error
	removed   bool
	closeErr  error
	closes    int
}

func (c *sessionCache) Close() error {
	c.closes++
	return c.closeErr
}

func (c *sessionCache) RemoveAccount(context.Context, domainshared.AccountID) error {
	if c.removeErr != nil {
		return c.removeErr
	}
	c.removed = true
	return nil
}

type sessionProvider struct {
	*applicationtest.MailProvider
	*applicationtest.CalendarProvider
}

// cacheFactory opens one sessionCache per account.
type cacheFactory struct {
	mu        sync.Mutex
	caches    map[domainshared.AccountID]*sessionCache
	openErr   error
	removeErr error
	removed   []domainshared.AccountID
}

func (f *cacheFactory) OpenForAccount(_ context.Context, id domainshared.AccountID) (appaccount.SessionCache, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	if f.openErr != nil {
		return nil, f.openErr
	}
	cache, found := f.caches[id]
	if !found {
		cache = &sessionCache{MailCache: applicationtest.NewMailCache(id), CalendarCache: applicationtest.NewCalendarCache(id)}
		f.caches[id] = cache
	}
	return cache, nil
}

func (f *cacheFactory) RemoveForAccount(_ context.Context, id domainshared.AccountID) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	if f.removeErr != nil {
		return f.removeErr
	}
	f.removed = append(f.removed, id)
	return nil
}

var (
	_ appaccount.SessionCache        = (*sessionCache)(nil)
	_ appaccount.SessionProvider     = sessionProvider{}
	_ appaccount.AccountCacheFactory = (*cacheFactory)(nil)
	_ appaccount.AccountCacheRemover = (*appaccount.AccountSession)(nil)
	_ appaccount.AccountCacheRemover = (*appaccount.AccountSessionFactory)(nil)
)

func newSessionFactory() (*appaccount.AccountSessionFactory, *cacheFactory, sessionProvider) {
	caches := &cacheFactory{caches: make(map[domainshared.AccountID]*sessionCache)}
	provider := sessionProvider{applicationtest.NewMailProvider(), applicationtest.NewCalendarProvider()}
	return appaccount.NewAccountSessionFactory(provider, caches), caches, provider
}

func TestSessionsOfOneAccountShareRecovery(t *testing.T) {
	t.Parallel()
	factory, _, _ := newSessionFactory()
	id := applicationtest.AccountID("one")
	first, err := factory.OpenSession(context.Background(), id)
	if err != nil {
		t.Fatalf("OpenSession() error = %v", err)
	}
	second, err := factory.OpenSession(context.Background(), id)
	if err != nil {
		t.Fatal(err)
	}
	if first.AccountID() != id || first.Mail().AccountID() != id || first.Calendar().AccountID() != id {
		t.Fatal("session workflows are not bound to the session account")
	}
	view := applicationtest.View(id)
	if _, err := first.Calendar().SyncView(context.Background(), view); err != nil {
		t.Fatalf("SyncView() error = %v", err)
	}
	snapshot, err := second.Calendar().LoadCachedView(context.Background(), view)
	if err != nil || snapshot.WriteReadiness != appshared.CalendarWriteReady {
		t.Fatalf("second session readiness = %v, %v; sessions must share recovery", snapshot.WriteReadiness, err)
	}

	other, err := factory.OpenSession(context.Background(), applicationtest.AccountID("two"))
	if err != nil {
		t.Fatal(err)
	}
	otherView := applicationtest.View(applicationtest.AccountID("two"))
	snapshot, err = other.Calendar().LoadCachedView(context.Background(), otherView)
	if err != nil || snapshot.WriteReadiness == appshared.CalendarWriteReady {
		t.Fatal("another account shares recovery state")
	}
}

func TestOpenSessionPropagatesCacheErrors(t *testing.T) {
	t.Parallel()
	factory, caches, _ := newSessionFactory()
	caches.openErr = appshared.ErrCacheMissingEncryptionKey
	if _, err := factory.OpenSession(context.Background(), applicationtest.AccountID("one")); !errors.Is(err, appshared.ErrCacheMissingEncryptionKey) {
		t.Fatalf("OpenSession() error = %v", err)
	}
}

func TestSessionRemoveAccountCache(t *testing.T) {
	t.Parallel()
	factory, caches, _ := newSessionFactory()
	id := applicationtest.AccountID("one")
	session, err := factory.OpenSession(context.Background(), id)
	if err != nil {
		t.Fatal(err)
	}
	view := applicationtest.View(id)
	if _, err := session.Calendar().SyncView(context.Background(), view); err != nil {
		t.Fatal(err)
	}

	if err := session.RemoveAccountCache(context.Background(), applicationtest.AccountID("two")); !errors.Is(err, appshared.ErrAccountMismatch) {
		t.Fatalf("RemoveAccountCache(other) error = %v", err)
	}
	caches.caches[id].removeErr = appaccount.ErrPendingCalendarEventCreation
	if err := session.RemoveAccountCache(context.Background(), id); !errors.Is(err, appaccount.ErrPendingCalendarEventCreation) {
		t.Fatalf("RemoveAccountCache(pending) error = %v", err)
	}
	caches.caches[id].removeErr = nil
	if err := session.RemoveAccountCache(context.Background(), id); err != nil {
		t.Fatalf("RemoveAccountCache() error = %v", err)
	}
	if !caches.caches[id].removed {
		t.Fatal("cache not removed")
	}
	snapshot, err := session.Calendar().LoadCachedView(context.Background(), view)
	if err != nil || snapshot.WriteReadiness == appshared.CalendarWriteReady {
		t.Fatal("removal kept the completed view sync")
	}
}

func TestRemoveAccountCacheWaitsForRunningOperations(t *testing.T) {
	t.Parallel()
	factory, caches, provider := newSessionFactory()
	id := applicationtest.AccountID("one")
	session, err := factory.OpenSession(context.Background(), id)
	if err != nil {
		t.Fatal(err)
	}
	entered, release := make(chan struct{}), make(chan struct{})
	provider.CalendarProvider.Strategy = appcalendar.SyncBySnapshot
	provider.CalendarProvider.Snapshot = func(domaincalendar.ViewReference) (appcalendar.SnapshotResponse, error) {
		close(entered)
		<-release
		return appcalendar.SnapshotResponse{ResponseBytes: 1}, nil
	}
	var wg sync.WaitGroup
	wg.Go(func() {
		if _, err := session.Calendar().SyncView(context.Background(), applicationtest.View(id)); err != nil {
			t.Errorf("SyncView() error = %v", err)
		}
	})
	<-entered
	if err := factory.RemoveAccountCache(context.Background(), id); !errors.Is(err, appshared.ErrOperationInProgress) {
		t.Errorf("factory RemoveAccountCache() during sync error = %v, want ErrOperationInProgress", err)
	}
	if err := session.RemoveAccountCache(context.Background(), id); !errors.Is(err, appshared.ErrOperationInProgress) {
		t.Errorf("session RemoveAccountCache() during sync error = %v, want ErrOperationInProgress", err)
	}
	close(release)
	wg.Wait()
	if len(caches.removed) != 0 || caches.caches[id].removed {
		t.Fatal("cache removed while an operation was running")
	}
	if err := factory.RemoveAccountCache(context.Background(), id); err != nil {
		t.Fatalf("RemoveAccountCache() after sync error = %v", err)
	}
	if len(caches.removed) != 1 || caches.removed[0] != id {
		t.Fatalf("removed = %d caches", len(caches.removed))
	}
}

func TestSessionCloseReleasesCacheOnceAndNeverRemoves(t *testing.T) {
	t.Parallel()
	factory, caches, _ := newSessionFactory()
	id := applicationtest.AccountID("one")
	session, err := factory.OpenSession(context.Background(), id)
	if err != nil {
		t.Fatalf("OpenSession() error = %v", err)
	}

	var wg sync.WaitGroup
	for range 4 {
		wg.Go(func() {
			if err := session.Close(); err != nil {
				t.Errorf("Close() error = %v", err)
			}
		})
	}
	wg.Wait()

	cache := caches.caches[id]
	if cache.closes != 1 {
		t.Fatalf("cache closes = %d, want 1", cache.closes)
	}
	if cache.removed || len(caches.removed) != 0 {
		t.Fatal("Close removed the cache or its key")
	}
}

func TestSessionCloseReportsTheCacheErrorOnEveryCall(t *testing.T) {
	t.Parallel()
	factory, caches, _ := newSessionFactory()
	id := applicationtest.AccountID("one")
	session, err := factory.OpenSession(context.Background(), id)
	if err != nil {
		t.Fatalf("OpenSession() error = %v", err)
	}
	closeErr := errors.New("synthetic close failure")
	caches.caches[id].closeErr = closeErr

	for range 2 {
		if err := session.Close(); !errors.Is(err, closeErr) {
			t.Fatalf("Close() error = %v, want %v", err, closeErr)
		}
	}
	if got := caches.caches[id].closes; got != 1 {
		t.Fatalf("cache closes = %d, want 1 despite the error", got)
	}
}
