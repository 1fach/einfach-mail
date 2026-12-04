// Package mail implements the encrypted SQLite MailCache repository over store.AccountDB.
package mail

import (
	"context"
	"database/sql"
	"errors"
	"fmt"

	appmail "einfach-mail/internal/application/mail"
	appshared "einfach-mail/internal/application/shared"
	domainmail "einfach-mail/internal/domain/mail"
	domainshared "einfach-mail/internal/domain/shared"
	"einfach-mail/internal/persistence/store"
)

var _ appmail.MailCache = (*Cache)(nil)

// Cache implements appmail.MailCache over a single account's encrypted SQLite handle.
type Cache struct {
	accountDB *store.AccountDB
}

// NewCache constructs a MailCache bound to accountDB.
func NewCache(accountDB *store.AccountDB) (*Cache, error) {
	if accountDB == nil {
		return nil, fmt.Errorf("nil account database: %w", appshared.ErrCacheUnavailable)
	}
	return &Cache{accountDB: accountDB}, nil
}

func (c *Cache) checkAccount(accountID domainshared.AccountID) error {
	if err := c.accountDB.CheckAccountScope(accountID.Value()); err != nil {
		return appshared.ErrCacheAccountMismatch
	}
	return nil
}

func (c *Cache) checkFolder(folder domainmail.FolderReference) error {
	return c.checkAccount(folder.AccountID())
}

func (c *Cache) db() (*sql.DB, error) {
	db := c.accountDB.DB()
	if db == nil {
		return nil, appshared.ErrCacheUnavailable
	}
	return db, nil
}

func (c *Cache) withImmediateTx(ctx context.Context, fn func(*sql.Tx) error) error {
	return c.withTxOpts(ctx, &sql.TxOptions{Isolation: sql.LevelSerializable}, fn)
}

func (c *Cache) withTx(ctx context.Context, fn func(*sql.Tx) error) error {
	return c.withTxOpts(ctx, nil, fn)
}

func (c *Cache) withTxOpts(ctx context.Context, opts *sql.TxOptions, fn func(*sql.Tx) error) error {
	db, err := c.db()
	if err != nil {
		return err
	}
	tx, err := db.BeginTx(ctx, opts)
	if err != nil {
		return mapStorageError("begin mail transaction", err)
	}
	defer func() { _ = tx.Rollback() }()

	if err := fn(tx); err != nil {
		return err
	}
	if err := tx.Commit(); err != nil {
		return mapStorageError("commit mail transaction", err)
	}
	return nil
}

type sqlExecutor interface {
	ExecContext(ctx context.Context, query string, args ...any) (sql.Result, error)
	QueryContext(ctx context.Context, query string, args ...any) (*sql.Rows, error)
	QueryRowContext(ctx context.Context, query string, args ...any) *sql.Row
}

func mapStorageError(op string, err error) error {
	if err == nil {
		return nil
	}
	switch {
	case errors.Is(err, appshared.ErrCacheAccountMismatch),
		errors.Is(err, appshared.ErrCacheInvalidData),
		errors.Is(err, appshared.ErrCacheUnavailable),
		errors.Is(err, appmail.ErrMessageNotCached),
		errors.Is(err, appmail.ErrSyncStateChanged),
		errors.Is(err, appmail.ErrSendAlreadyPending),
		errors.Is(err, appmail.ErrPendingSendMismatch),
		errors.Is(err, appmail.ErrPendingSendNotFound):
		return err
	case errors.Is(err, store.ErrAccountMismatch):
		return appshared.ErrCacheAccountMismatch
	case errors.Is(err, store.ErrInvalidData):
		return appshared.ErrCacheInvalidData
	default:
		return fmt.Errorf("%s: %w", op, appshared.ErrCacheUnavailable)
	}
}
