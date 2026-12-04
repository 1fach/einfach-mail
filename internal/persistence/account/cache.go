// Package account implements encrypted AccountCache, AccountCacheFactory,
// AccountCacheRemover, and private XDG Exchange EWS settings persistence.
package account

import (
	"context"
	"errors"
	"fmt"

	appaccount "einfach-mail/internal/application/account"
	appshared "einfach-mail/internal/application/shared"
	domainshared "einfach-mail/internal/domain/shared"
	persistcalendar "einfach-mail/internal/persistence/calendar"
	persistmail "einfach-mail/internal/persistence/mail"
	"einfach-mail/internal/persistence/store"
)

var (
	_ appaccount.AccountCache        = (*Cache)(nil)
	_ appaccount.SessionCache        = (*Cache)(nil)
	_ appaccount.AccountCacheRemover = (*Cache)(nil)
	_ appaccount.AccountCacheFactory = (*Factory)(nil)
	_ appaccount.AccountCacheRemover = (*Factory)(nil)
)

type mailStore struct{ *persistmail.Cache }
type calendarStore struct{ *persistcalendar.Cache }

// Cache composes the per-account mail, calendar, and lifecycle repositories over
// a single open encrypted store.AccountDB handle.
type Cache struct {
	mailStore
	calendarStore

	accountID domainshared.AccountID
	accountDB *store.AccountDB
}

// NewCache wraps accountDB in a combined SessionCache for accountID.
func NewCache(accountID domainshared.AccountID, accountDB *store.AccountDB) (*Cache, error) {
	if accountDB == nil {
		return nil, fmt.Errorf("nil account database: %w", appshared.ErrCacheUnavailable)
	}
	if err := accountDB.CheckAccountScope(accountID.Value()); err != nil {
		return nil, appshared.ErrCacheAccountMismatch
	}
	mailCache, err := persistmail.NewCache(accountDB)
	if err != nil {
		return nil, err
	}
	calendarCache, err := persistcalendar.NewCache(accountDB)
	if err != nil {
		return nil, err
	}
	return &Cache{
		mailStore:     mailStore{Cache: mailCache},
		calendarStore: calendarStore{Cache: calendarCache},
		accountID:     accountID,
		accountDB:     accountDB,
	}, nil
}

// Close closes the underlying encrypted SQLite handle and releases its shared lease.
func (c *Cache) Close() error {
	if err := c.accountDB.Close(); err != nil {
		return mapStoreError("close account cache", err)
	}
	return nil
}

// RemoveAccount removes the account's encrypted cache files and then its key (ADR 0029).
func (c *Cache) RemoveAccount(ctx context.Context, accountID domainshared.AccountID) error {
	if accountID != c.accountID {
		return appshared.ErrCacheAccountMismatch
	}
	if err := c.accountDB.Remove(ctx); err != nil {
		return mapStoreError("remove account cache", err)
	}
	return nil
}

// RemoveAccountCache implements appaccount.AccountCacheRemover.
func (c *Cache) RemoveAccountCache(ctx context.Context, accountID domainshared.AccountID) error {
	return c.RemoveAccount(ctx, accountID)
}

// Factory opens and removes per-account encrypted SQLite caches via store.Manager.
type Factory struct {
	manager *store.Manager
}

// NewFactory constructs an AccountCacheFactory over an existing store.Manager.
func NewFactory(manager *store.Manager) (*Factory, error) {
	if manager == nil {
		return nil, fmt.Errorf("nil store manager: %w", appshared.ErrCacheUnavailable)
	}
	return &Factory{manager: manager}, nil
}

// NewFactoryWithOptions constructs a store.Manager and wraps it in a Factory.
func NewFactoryWithOptions(opts store.Options) (*Factory, error) {
	manager, err := store.NewManager(opts)
	if err != nil {
		return nil, mapStoreError("initialize store manager", err)
	}
	return &Factory{manager: manager}, nil
}

// OpenCache opens or creates accountID's encrypted cache and returns the concrete Cache handle.
func (f *Factory) OpenCache(ctx context.Context, accountID domainshared.AccountID) (*Cache, error) {
	accountDB, err := f.manager.Open(ctx, accountID.Value())
	if err != nil {
		return nil, mapStoreError("open account cache", err)
	}
	cache, err := NewCache(accountID, accountDB)
	if err != nil {
		_ = accountDB.Close()
		return nil, err
	}
	return cache, nil
}

// OpenForAccount implements appaccount.AccountCacheFactory.
func (f *Factory) OpenForAccount(
	ctx context.Context,
	accountID domainshared.AccountID,
) (appaccount.SessionCache, error) {
	return f.OpenCache(ctx, accountID)
}

// RemoveForAccount implements appaccount.AccountCacheFactory.
func (f *Factory) RemoveForAccount(ctx context.Context, accountID domainshared.AccountID) error {
	if err := f.manager.Remove(ctx, accountID.Value()); err != nil {
		return mapStoreError("remove unopened account cache", err)
	}
	return nil
}

// RemoveAccountCache implements appaccount.AccountCacheRemover.
func (f *Factory) RemoveAccountCache(ctx context.Context, accountID domainshared.AccountID) error {
	return f.RemoveForAccount(ctx, accountID)
}

func mapStoreError(op string, err error) error {
	switch {
	case errors.Is(err, store.ErrAccountMismatch):
		return appshared.ErrCacheAccountMismatch
	case errors.Is(err, store.ErrInUse):
		return appshared.ErrCacheInUse
	case errors.Is(err, store.ErrPendingMailSend):
		return appaccount.ErrPendingMailSend
	case errors.Is(err, store.ErrPendingCalendarEventCreation):
		return appaccount.ErrPendingCalendarEventCreation
	case errors.Is(err, store.ErrMissingEncryptionKey):
		return appshared.ErrCacheMissingEncryptionKey
	case errors.Is(err, store.ErrInvalidData):
		return appshared.ErrCacheInvalidData
	default:
		return fmt.Errorf("%s: %w", op, appshared.ErrCacheUnavailable)
	}
}
