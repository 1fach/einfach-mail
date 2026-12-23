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

type AccountCache interface {
	// RemoveAccount removes the account's encrypted data and then its local
	// encryption key. An unresolved send is ErrPendingMailSend, an unresolved event
	// creation is ErrPendingCalendarEventCreation, and a held cache lock is
	// appshared.ErrCacheInUse.
	RemoveAccount(ctx context.Context, accountID domainshared.AccountID) error
	// Close is idempotent and never removes data or keys. Operations still running
	// on the cache fail with appshared.ErrCacheUnavailable.
	Close() error
}

type SessionCache interface {
	appmail.MailCache
	appcalendar.CalendarCache
	AccountCache
}

type SessionProvider interface {
	appmail.MailProvider
	appcalendar.CalendarProvider
}

type AccountCacheFactory interface {
	// OpenForAccount creates the cache when absent. A missing key for an existing
	// cache is appshared.ErrCacheMissingEncryptionKey. A replacement key is never
	// generated.
	OpenForAccount(ctx context.Context, accountID domainshared.AccountID) (SessionCache, error)
	// RemoveForAccount removes the cache of an account without an open session.
	RemoveForAccount(ctx context.Context, accountID domainshared.AccountID) error
}

// AccountSession binds one account for its lifetime. It is safe for concurrent
// use.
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

func (s *AccountSession) AccountID() domainshared.AccountID { return s.accountID }

func (s *AccountSession) Mail() *appmail.MailWorkflow { return s.mail }

func (s *AccountSession) Calendar() *appcalendar.CalendarWorkflow { return s.calendar }

// Close releases the session's cache handle so it does not block a later
// removal of the cache. Whoever drops or replaces a session must close it first.
// Close is idempotent, returns the first call's result every time, and never
// deletes data or keys.
//
// Mail and calendar operations still running then fail with
// appshared.ErrCacheUnavailable. A write already dispatched keeps its durable
// recovery marker, which the next session of the account reconciles. No write is
// replayed.
func (s *AccountSession) Close() error {
	s.closeOnce.Do(func() {
		if err := s.cache.Close(); err != nil {
			s.closeErr = fmt.Errorf("close account cache: %w", err)
		}
	})
	return s.closeErr
}

// RemoveAccountCache holds the account reservation so no mail or calendar
// operation runs meanwhile.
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

func NewAccountSessionFactory(provider SessionProvider, caches AccountCacheFactory) *AccountSessionFactory {
	return &AccountSessionFactory{
		provider:     provider,
		caches:       caches,
		reservations: appshared.NewReservationRegistry(),
		recovery:     make(map[domainshared.AccountID]*appshared.AccountRecovery),
	}
}

// OpenSession gives sessions of one account the same recovery state, so a sync
// in one allows writes in another.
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

// RemoveAccountCache is for an account that has no open session.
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
