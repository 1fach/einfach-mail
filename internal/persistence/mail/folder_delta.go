package mail

import (
	"context"
	"database/sql"
	"errors"

	appshared "einfach-mail/internal/application/shared"
	domainmail "einfach-mail/internal/domain/mail"
	domainshared "einfach-mail/internal/domain/shared"
)

// LoadFolderDeltaCursor returns the saved folder delta cursor, if the cached
// folder tree came from one.
func (c *Cache) LoadFolderDeltaCursor(
	ctx context.Context,
	accountID domainshared.AccountID,
) (domainmail.FolderDeltaCursor, bool, error) {
	if err := c.checkAccount(accountID); err != nil {
		return domainmail.FolderDeltaCursor{}, false, err
	}
	db, err := c.db()
	if err != nil {
		return domainmail.FolderDeltaCursor{}, false, err
	}
	var link, rawRoot string
	err = db.QueryRowContext(
		ctx,
		`SELECT delta_link, mailbox_root_id FROM mail_folder_sync_state WHERE account_id = ?1`,
		accountID.Value(),
	).Scan(&link, &rawRoot)
	if errors.Is(err, sql.ErrNoRows) {
		return domainmail.FolderDeltaCursor{}, false, nil
	}
	if err != nil {
		return domainmail.FolderDeltaCursor{}, false, mapStorageError("load folder delta cursor", err)
	}
	root, err := domainshared.NewFolderID(rawRoot)
	if err != nil || link == "" {
		return domainmail.FolderDeltaCursor{}, false, appshared.ErrCacheInvalidData
	}
	return domainmail.NewFolderDeltaCursor(domainmail.NewDeltaLink(link), root), true, nil
}

// ClearFolderDeltaCursor forgets the saved folder delta cursor, so the next
// sync lists the whole tree again.
func (c *Cache) ClearFolderDeltaCursor(ctx context.Context, accountID domainshared.AccountID) error {
	if err := c.checkAccount(accountID); err != nil {
		return err
	}
	return c.withTx(ctx, func(tx *sql.Tx) error {
		return deleteFolderDeltaCursor(ctx, tx, accountID)
	})
}

// ApplyFolderDelta applies one folder delta round and saves its cursor in one
// transaction.
//
// Upserts keep a folder's stored kind and uncached unread count and may reparent
// it; a folder an upsert carries an unread count for gets a fresh report.
// Upserts run before removals, so a folder moved out of a removed parent is
// reparented before the removal cascades. The round must leave every cached
// folder with a cached parent and no parent cycle, or nothing is applied and
// the call returns appshared.ErrCacheInvalidData.
func (c *Cache) ApplyFolderDelta(
	ctx context.Context,
	accountID domainshared.AccountID,
	upserts []domainmail.Folder,
	removed []domainshared.FolderID,
	cursor domainmail.FolderDeltaCursor,
) error {
	if err := c.checkAccount(accountID); err != nil {
		return err
	}
	if err := validateFolderDelta(accountID, upserts, removed); err != nil {
		return err
	}
	return c.withTx(ctx, func(tx *sql.Tx) error {
		if _, err := tx.ExecContext(
			ctx,
			`UPDATE mail_folders SET unread_reported_fresh = 0 WHERE account_id = ?1`,
			accountID.Value(),
		); err != nil {
			return mapStorageError("expire folder unread reports", err)
		}
		for _, folder := range upserts {
			if err := upsertFolderRow(ctx, tx, accountID.Value(), folder, folder.UnreadCount().IsSome()); err != nil {
				return err
			}
		}
		for _, id := range removed {
			if _, err := tx.ExecContext(
				ctx,
				`DELETE FROM mail_folders WHERE account_id = ?1 AND folder_id = ?2`,
				accountID.Value(),
				id.Value(),
			); err != nil {
				return mapStorageError("remove mail folder", err)
			}
		}
		if err := checkFolderTree(ctx, tx, accountID); err != nil {
			return err
		}
		return saveFolderDeltaCursor(ctx, tx, accountID, cursor)
	})
}

// RebaselineFolderUnread stores a provider-reported unread count for one folder
// and derives its uncached unread count from it now. None leaves the displayed
// count unknown, as a folder list with no count does.
func (c *Cache) RebaselineFolderUnread(
	ctx context.Context,
	folder domainmail.FolderReference,
	unread domainshared.Option[domainmail.UnreadCount],
) error {
	if err := c.checkFolder(folder); err != nil {
		return err
	}
	var reported sql.NullInt64
	if count, ok := unread.Get(); ok {
		reported = sql.NullInt64{Int64: int64(count), Valid: true}
	}
	return c.withTx(ctx, func(tx *sql.Tx) error {
		result, err := tx.ExecContext(
			ctx,
			`UPDATE mail_folders SET unread_reported = ?3, unread_reported_fresh = 1
			 WHERE account_id = ?1 AND folder_id = ?2`,
			folder.AccountID().Value(),
			folder.FolderID().Value(),
			reported,
		)
		if err != nil {
			return mapStorageError("store folder unread report", err)
		}
		if changed, err := result.RowsAffected(); err != nil || changed != 1 {
			return appshared.ErrCacheInvalidData
		}
		return rebaselineUncachedUnread(ctx, tx, folder)
	})
}

func validateFolderDelta(
	accountID domainshared.AccountID,
	upserts []domainmail.Folder,
	removed []domainshared.FolderID,
) error {
	seen := make(map[string]struct{}, len(upserts)+len(removed))
	for _, folder := range upserts {
		ref := folder.Reference()
		if ref.AccountID() != accountID {
			return appshared.ErrCacheAccountMismatch
		}
		if _, dup := seen[ref.FolderID().Value()]; dup {
			return appshared.ErrCacheInvalidData
		}
		seen[ref.FolderID().Value()] = struct{}{}
	}
	for _, id := range removed {
		if _, dup := seen[id.Value()]; dup {
			return appshared.ErrCacheInvalidData
		}
		seen[id.Value()] = struct{}{}
	}
	return nil
}

// checkFolderTree rejects a cached folder set with a missing parent or a
// parent cycle. The foreign key that guards parents is deferred and cannot see
// a cycle, and a missing parent would only surface at commit as a storage error.
func checkFolderTree(ctx context.Context, tx *sql.Tx, accountID domainshared.AccountID) error {
	rows, err := tx.QueryContext(
		ctx,
		`SELECT folder_id, parent_folder_id FROM mail_folders WHERE account_id = ?1`,
		accountID.Value(),
	)
	if err != nil {
		return mapStorageError("read folder tree", err)
	}
	defer func() { _ = rows.Close() }()

	parents := map[string]sql.NullString{}
	for rows.Next() {
		var id string
		var parent sql.NullString
		if err := rows.Scan(&id, &parent); err != nil {
			return mapStorageError("scan folder tree", err)
		}
		parents[id] = parent
	}
	if err := rows.Err(); err != nil {
		return mapStorageError("iterate folder tree", err)
	}

	const (
		walking = iota + 1
		rooted
	)
	state := make(map[string]int, len(parents))
	for start := range parents {
		var path []string
		for id := start; ; {
			if state[id] == rooted {
				break
			}
			if state[id] == walking {
				return appshared.ErrCacheInvalidData
			}
			state[id] = walking
			path = append(path, id)
			parent := parents[id]
			if !parent.Valid {
				break
			}
			if _, ok := parents[parent.String]; !ok {
				return appshared.ErrCacheInvalidData
			}
			id = parent.String
		}
		for _, id := range path {
			state[id] = rooted
		}
	}
	return nil
}

func saveFolderDeltaCursor(
	ctx context.Context,
	tx *sql.Tx,
	accountID domainshared.AccountID,
	cursor domainmail.FolderDeltaCursor,
) error {
	if cursor.DeltaLink().Value() == "" || cursor.MailboxRoot().Value() == "" {
		return appshared.ErrCacheInvalidData
	}
	if _, err := tx.ExecContext(
		ctx,
		`INSERT INTO mail_folder_sync_state (account_id, delta_link, mailbox_root_id)
		 VALUES (?1, ?2, ?3)
		 ON CONFLICT (account_id) DO UPDATE SET
			delta_link = excluded.delta_link,
			mailbox_root_id = excluded.mailbox_root_id`,
		accountID.Value(),
		cursor.DeltaLink().Value(),
		cursor.MailboxRoot().Value(),
	); err != nil {
		return mapStorageError("save folder delta cursor", err)
	}
	return nil
}

func deleteFolderDeltaCursor(ctx context.Context, tx *sql.Tx, accountID domainshared.AccountID) error {
	if _, err := tx.ExecContext(
		ctx,
		`DELETE FROM mail_folder_sync_state WHERE account_id = ?1`,
		accountID.Value(),
	); err != nil {
		return mapStorageError("clear folder delta cursor", err)
	}
	return nil
}
