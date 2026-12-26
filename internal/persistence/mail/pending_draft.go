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

// LoadPendingDraftSave returns the account's unresolved, body-free draft save
// marker.
func (c *Cache) LoadPendingDraftSave(
	ctx context.Context,
	accountID domainshared.AccountID,
) (domainmail.PendingDraftSave, bool, error) {
	if err := c.checkAccount(accountID); err != nil {
		return domainmail.PendingDraftSave{}, false, err
	}
	db, err := c.db()
	if err != nil {
		return domainmail.PendingDraftSave{}, false, err
	}
	return readPendingDraftSave(ctx, db, accountID.Value())
}

// StagePendingDraftSave durably stores a draft save marker before the first write.
//
// It returns appmail.ErrDraftSaveAlreadyPending when the account already
// has a marker, and never replaces it.
func (c *Cache) StagePendingDraftSave(ctx context.Context, pending domainmail.PendingDraftSave) error {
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
		`INSERT OR IGNORE INTO mail_pending_draft_save (
			account_id, operation_id, subject, created_seconds, created_nanoseconds,
			phase, draft_id, has_files
		) VALUES (?1, ?2, ?3, ?4, ?5, ?6, ?7, ?8)`,
		pending.AccountID().Value(),
		pending.OperationID().UUID().String(),
		nullStringFromOption(pending.Subject()),
		createdSec,
		createdNano,
		pending.Phase().String(),
		nullStringFromMessageID(pending.DraftID()),
		boolToInt(pending.HasFiles()),
	)
	if err != nil {
		return mapStorageError("stage pending draft save", err)
	}
	affected, err := res.RowsAffected()
	if err != nil {
		return mapStorageError("inspect staged pending draft save rows", err)
	}
	if affected == 0 {
		return appmail.ErrDraftSaveAlreadyPending
	}
	return nil
}

// AdvancePendingDraftSave replaces the phase, draft and file flag of the stored
// marker with the same operation ID. The subject and the creation time stay.
func (c *Cache) AdvancePendingDraftSave(ctx context.Context, pending domainmail.PendingDraftSave) error {
	if err := c.checkAccount(pending.AccountID()); err != nil {
		return err
	}
	target := pending.OperationID().UUID().String()
	return c.withTx(ctx, func(tx *sql.Tx) error {
		var existing string
		err := tx.QueryRowContext(
			ctx,
			`SELECT operation_id FROM mail_pending_draft_save WHERE account_id = ?1`,
			pending.AccountID().Value(),
		).Scan(&existing)
		if errors.Is(err, sql.ErrNoRows) {
			return appmail.ErrPendingDraftSaveNotFound
		}
		if err != nil {
			return mapStorageError("read pending draft save operation id", err)
		}
		if existing != target {
			return appmail.ErrPendingDraftSaveMismatch
		}
		if _, err := tx.ExecContext(
			ctx,
			`UPDATE mail_pending_draft_save SET phase = ?3, draft_id = ?4, has_files = ?5
			 WHERE account_id = ?1 AND operation_id = ?2`,
			pending.AccountID().Value(),
			target,
			pending.Phase().String(),
			nullStringFromMessageID(pending.DraftID()),
			boolToInt(pending.HasFiles()),
		); err != nil {
			return mapStorageError("advance pending draft save", err)
		}
		return nil
	})
}

func (c *Cache) ClearPendingDraftSave(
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
			`SELECT operation_id FROM mail_pending_draft_save WHERE account_id = ?1`,
			accountID.Value(),
		).Scan(&existing)
		if errors.Is(err, sql.ErrNoRows) {
			return appmail.ErrPendingDraftSaveNotFound
		}
		if err != nil {
			return mapStorageError("read pending draft save operation id", err)
		}
		if existing != target {
			return appmail.ErrPendingDraftSaveMismatch
		}
		if _, err := tx.ExecContext(
			ctx,
			`DELETE FROM mail_pending_draft_save WHERE account_id = ?1 AND operation_id = ?2`,
			accountID.Value(),
			target,
		); err != nil {
			return mapStorageError("delete pending draft save", err)
		}
		return nil
	})
}

func readPendingDraftSave(
	ctx context.Context,
	exec sqlExecutor,
	accountID string,
) (domainmail.PendingDraftSave, bool, error) {
	var (
		account, operation, phase string
		subject, draft            sql.NullString
		hasFiles                  int
		seconds, nanos            int64
	)
	err := exec.QueryRowContext(
		ctx,
		`SELECT account_id, operation_id, subject, created_seconds, created_nanoseconds,
			phase, draft_id, has_files
		 FROM mail_pending_draft_save WHERE account_id = ?1`,
		accountID,
	).Scan(&account, &operation, &subject, &seconds, &nanos, &phase, &draft, &hasFiles)
	if errors.Is(err, sql.ErrNoRows) {
		return domainmail.PendingDraftSave{}, false, nil
	}
	if err != nil {
		return domainmail.PendingDraftSave{}, false, mapStorageError("read pending draft save", err)
	}
	id, err := domainshared.NewAccountID(account)
	if err != nil {
		return domainmail.PendingDraftSave{}, false, appshared.ErrCacheInvalidData
	}
	operationUUID, err := domainshared.ParseUUID(operation)
	if err != nil {
		return domainmail.PendingDraftSave{}, false, appshared.ErrCacheInvalidData
	}
	createdAt, err := store.TimeFromParts(seconds, nanos)
	if err != nil {
		return domainmail.PendingDraftSave{}, false, mapStorageError("decode pending draft save timestamp", err)
	}
	draftID := domainshared.None[domainshared.MessageID]()
	if draft.Valid {
		messageID, err := domainshared.NewMessageID(draft.String)
		if err != nil {
			return domainmail.PendingDraftSave{}, false, appshared.ErrCacheInvalidData
		}
		draftID = domainshared.Some(messageID)
	}
	savePhase, ok := draftSavePhaseOf(phase)
	if !ok || (hasFiles != 0 && hasFiles != 1) {
		return domainmail.PendingDraftSave{}, false, appshared.ErrCacheInvalidData
	}
	pending, err := domainmail.RestorePendingDraftSave(
		id,
		domainmail.DraftOperationIDFromUUID(operationUUID),
		optionFromNullString(subject),
		createdAt,
		savePhase,
		draftID,
		hasFiles == 1,
	)
	if err != nil {
		return domainmail.PendingDraftSave{}, false, appshared.ErrCacheInvalidData
	}
	return pending, true, nil
}

func draftSavePhaseOf(stored string) (domainmail.DraftSavePhase, bool) {
	for _, phase := range []domainmail.DraftSavePhase{
		domainmail.DraftSaveCreateUncertain,
		domainmail.DraftSaveStepUncertain,
		domainmail.DraftSaveIncomplete,
	} {
		if phase.String() == stored {
			return phase, true
		}
	}
	return 0, false
}

func nullStringFromMessageID(id domainshared.Option[domainshared.MessageID]) sql.NullString {
	if value, ok := id.Get(); ok {
		return sql.NullString{String: value.Value(), Valid: true}
	}
	return sql.NullString{}
}

func boolToInt(value bool) int {
	if value {
		return 1
	}
	return 0
}
