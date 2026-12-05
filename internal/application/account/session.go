package account

import (
	"context"
	"fmt"
	"sync"

	appcalendar "einfach-mail/internal/application/calendar"
	appmail "einfach-mail/internal/application/mail"
	appshared "einfach-mail/internal/application/shared"
	domainshared "einfach-mail/internal/domain/shared"
)

// AccountCache is the account-wide lifecycle of a cache shared by the mail
// and calendar workflows.
type AccountCache interface {
	// RemoveAccount removes the account's encrypted data and then its local
	// encryption key. An unresolved send is ErrPendingMailSend, an unresolved
	// event creation is ErrPendingCalendarEventCreation, and a held cache lock
	// is appshared.ErrCacheInUse.
	RemoveAccount(ctx context.Context, accountID domainshared.AccountID) error
	// Close releases the open cache handle. It never removes data or keys and
	// is idempotent. Operations still running on the cache fail with
	// appshared.ErrCacheUnavailable.
	Close() error
}

// SessionCache is one open account cache serving mail, calendar, and
// account lifecycle operations.
type SessionCache interface {
	appmail.MailCache
	appcalendar.CalendarCache
	AccountCache
}

// SessionProvider is the provider that serves an account session's mail and
// calendar workflows.
type SessionProvider interface {
	appmail.MailProvider
	appcalendar.CalendarProvider
}

// AccountCacheFactory opens and removes per-account caches.
type AccountCacheFactory interface {
	// OpenForAccount opens the account's cache, creating it when absent. A
	// missing key for an existing cache is appshared.ErrCacheMissingEncryptionKey;
	// a replacement key is never generated.
	OpenForAccount(ctx context.Context, accountID domainshared.AccountID) (SessionCache, error)
	// RemoveForAccount removes the cache of an account without an open session.
	RemoveForAccount(ctx context.Context, accountID domainshared.AccountID) error
}

// AccountSession binds one account for its lifetime and composes its mail
// and calendar workflows over one cache, one provider, and the factory's
// shared reservations and recovery state. It is safe for concurrent use.
type AccountSession struct {
	accountID    domainshared.AccountID
	mail         *appmail.MailWorkflow
	calendar     *appcalendar.CalendarWorkflow
	cache        AccountCache
	reservations *appshared.ReservationRegistry
	recovery     *appshared.AccountRecovery

	closeOnce sync.Once
	closeErr  error
}

// AccountID returns the account the session is bound to.
func (s *AccountSession) AccountID() domainshared.AccountID { return s.accountID }

// Mail returns the session's mail workflow.
func (s *AccountSession) Mail() *appmail.MailWorkflow { return s.mail }

// Calendar returns the session's calendar workflow.
func (s *AccountSession) Calendar() *appcalendar.CalendarWorkflow { return s.calendar }

// Close releases the session's cache handle so a later removal of the
// account's cache is not blocked by it. Whoever drops or replaces a session
// must close it first. Close is idempotent, returns the first call's result
// on every call, and never deletes data or keys.
//
// Mail and calendar operations still running when Close is called fail with
// appshared.ErrCacheUnavailable instead of using a closed cache. A write
// already dispatched keeps its durable recovery marker, which the next session
// of the account reconciles; no write is replayed.
func (s *AccountSession) Close() error {
	s.closeOnce.Do(func() {
		if err := s.cache.Close(); err != nil {
			s.closeErr = fmt.Errorf("close account cache: %w", err)
		}
	})
	return s.closeErr
}

// RemoveAccountCache removes the session account's cache through the open
// handle, holding the account reservation so no mail or calendar operation
// runs meanwhile. Any other account is appshared.ErrAccountMismatch.
func (s *AccountSession) RemoveAccountCache(ctx context.Context, accountID domainshared.AccountID) error {
	if accountID != s.accountID {
		return appshared.ErrAccountMismatch
	}
	reservation, err := s.reservations.ReserveAccount(accountID)
	if err != nil {
		return err
	}
	defer reservation.Release()
	if err := s.cache.RemoveAccount(ctx, accountID); err != nil {
		return fmt.Errorf("remove account cache: %w", err)
	}
	s.recovery.Reset()
	return nil
}

// AccountSessionFactory opens account sessions that share one reservation
// registry and, per account, one recovery state. It is safe for concurrent use.
type AccountSessionFactory struct {
	provider     SessionProvider
	caches       AccountCacheFactory
	reservations *appshared.ReservationRegistry

	mu       sync.Mutex
	recovery map[domainshared.AccountID]*appshared.AccountRecovery
}

// NewAccountSessionFactory returns a factory over one provider and cache factory.
func NewAccountSessionFactory(provider SessionProvider, caches AccountCacheFactory) *AccountSessionFactory {
	return &AccountSessionFactory{
		provider:     provider,
		caches:       caches,
		reservations: appshared.NewReservationRegistry(),
		recovery:     make(map[domainshared.AccountID]*appshared.AccountRecovery),
	}
}

// OpenSession opens the account's cache and returns a session bound to it.
// Sessions of one account share recovery state, so a sync in one allows
// writes in another.
func (f *AccountSessionFactory) OpenSession(
	ctx context.Context,
	accountID domainshared.AccountID,
) (*AccountSession, error) {
	cache, err := f.caches.OpenForAccount(ctx, accountID)
	if err != nil {
		return nil, fmt.Errorf("open account cache: %w", err)
	}
	recovery := f.recoveryFor(accountID)
	return &AccountSession{
		accountID:    accountID,
		mail:         appmail.NewMailWorkflow(accountID, f.provider, cache, f.reservations, recovery),
		calendar:     appcalendar.NewCalendarWorkflow(accountID, f.provider, cache, f.reservations, recovery),
		cache:        cache,
		reservations: f.reservations,
		recovery:     recovery,
	}, nil
}

// RemoveAccountCache removes the cache of an account that has no open
// session, holding the account reservation, and forgets its recovery state.
func (f *AccountSessionFactory) RemoveAccountCache(ctx context.Context, accountID domainshared.AccountID) error {
	reservation, err := f.reservations.ReserveAccount(accountID)
	if err != nil {
		return err
	}
	defer reservation.Release()
	if err := f.caches.RemoveForAccount(ctx, accountID); err != nil {
		return fmt.Errorf("remove account cache: %w", err)
	}
	f.recoveryFor(accountID).Reset()
	return nil
}

func (f *AccountSessionFactory) recoveryFor(accountID domainshared.AccountID) *appshared.AccountRecovery {
	f.mu.Lock()
	defer f.mu.Unlock()
	recovery, found := f.recovery[accountID]
	if !found {
		recovery = appshared.NewAccountRecovery()
		f.recovery[accountID] = recovery
	}
	return recovery
}
