package mail

import (
	"context"
	"database/sql"
	"errors"

	appmail "einfach-mail/internal/application/mail"
	appshared "einfach-mail/internal/application/shared"
	domainmail "einfach-mail/internal/domain/mail"
	domainshared "einfach-mail/internal/domain/shared"
	"einfach-mail/internal/persistence/store"
)

// LoadPendingDraftCreation returns the account's unresolved, body-free draft
// creation marker.
func (c *Cache) LoadPendingDraftCreation(
	ctx context.Context,
	accountID domainshared.AccountID,
) (domainmail.PendingDraftCreation, bool, error) {
	if err := c.checkAccount(accountID); err != nil {
		return domainmail.PendingDraftCreation{}, false, err
	}
	db, err := c.db()
	if err != nil {
		return domainmail.PendingDraftCreation{}, false, err
	}
	return readPendingDraftCreation(ctx, db, accountID.Value())
}

// StagePendingDraftCreation durably stores a draft creation marker before dispatch.
//
// It returns appmail.ErrDraftCreationAlreadyPending when the account already
// has a marker, and never replaces it.
func (c *Cache) StagePendingDraftCreation(ctx context.Context, pending domainmail.PendingDraftCreation) error {
	if err := c.checkAccount(pending.AccountID()); err != nil {
		return err
	}
	matches, err := c.accountDB.Identity().MatchesPath(c.accountDB.Paths().DatabasePath)
	if err != nil || !matches {
		return appshared.ErrCacheUnavailable
	}
	db, err := c.db()
	if err != nil {
		return err
	}
	createdSec, createdNano := store.TimeToParts(pending.CreatedAt())
	res, err := db.ExecContext(
		ctx,
		`INSERT OR IGNORE INTO mail_pending_draft_creation (
			account_id, operation_id, subject, created_seconds, created_nanoseconds
		) VALUES (?1, ?2, ?3, ?4, ?5)`,
		pending.AccountID().Value(),
		pending.OperationID().UUID().String(),
		nullStringFromOption(pending.Subject()),
		createdSec,
		createdNano,
	)
	if err != nil {
		return mapStorageError("stage pending draft creation", err)
	}
	affected, err := res.RowsAffected()
	if err != nil {
		return mapStorageError("inspect staged pending draft creation rows", err)
	}
	if affected == 0 {
		return appmail.ErrDraftCreationAlreadyPending
	}
	return nil
}

// ClearPendingDraftCreation removes the marker matching operationID.
func (c *Cache) ClearPendingDraftCreation(
	ctx context.Context,
	accountID domainshared.AccountID,
	operationID domainmail.DraftOperationID,
) error {
	if err := c.checkAccount(accountID); err != nil {
		return err
	}
	target := operationID.UUID().String()
	return c.withTx(ctx, func(tx *sql.Tx) error {
		var existing string
		err := tx.QueryRowContext(
			ctx,
			`SELECT operation_id FROM mail_pending_draft_creation WHERE account_id = ?1`,
			accountID.Value(),
		).Scan(&existing)
		if errors.Is(err, sql.ErrNoRows) {
			return appmail.ErrPendingDraftCreationNotFound
		}
		if err != nil {
			return mapStorageError("read pending draft creation operation id", err)
		}
		if existing != target {
			return appmail.ErrPendingDraftCreationMismatch
		}
		if _, err := tx.ExecContext(
			ctx,
			`DELETE FROM mail_pending_draft_creation WHERE account_id = ?1 AND operation_id = ?2`,
			accountID.Value(),
			target,
		); err != nil {
			return mapStorageError("delete pending draft creation", err)
		}
		return nil
	})
}

func readPendingDraftCreation(
	ctx context.Context,
	exec sqlExecutor,
	accountID string,
) (domainmail.PendingDraftCreation, bool, error) {
	var (
		account, operation string
		subject            sql.NullString
		seconds, nanos     int64
	)
	err := exec.QueryRowContext(
		ctx,
		`SELECT account_id, operation_id, subject, created_seconds, created_nanoseconds
		 FROM mail_pending_draft_creation WHERE account_id = ?1`,
		accountID,
	).Scan(&account, &operation, &subject, &seconds, &nanos)
	if errors.Is(err, sql.ErrNoRows) {
		return domainmail.PendingDraftCreation{}, false, nil
	}
	if err != nil {
		return domainmail.PendingDraftCreation{}, false, mapStorageError("read pending draft creation", err)
	}
	id, err := domainshared.NewAccountID(account)
	if err != nil {
		return domainmail.PendingDraftCreation{}, false, appshared.ErrCacheInvalidData
	}
	operationUUID, err := domainshared.ParseUUID(operation)
	if err != nil {
		return domainmail.PendingDraftCreation{}, false, appshared.ErrCacheInvalidData
	}
	createdAt, err := store.TimeFromParts(seconds, nanos)
	if err != nil {
		return domainmail.PendingDraftCreation{}, false, mapStorageError("decode pending draft creation timestamp", err)
	}
	return domainmail.NewPendingDraftCreation(
		id,
		domainmail.DraftOperationIDFromUUID(operationUUID),
		optionFromNullString(subject),
		createdAt,
	), true, nil
}
