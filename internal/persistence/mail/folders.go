package mail

import (
	"context"
	"database/sql"
	"fmt"
	"math"

	appshared "einfach-mail/internal/application/shared"
	domainmail "einfach-mail/internal/domain/mail"
	domainshared "einfach-mail/internal/domain/shared"
)

const ordinaryFolderKind = "other"

const cachedUnreadSubquery = `(
	SELECT COUNT(*) FROM mail_messages m
	WHERE m.account_id = f.account_id AND m.folder_id = f.folder_id AND m.is_read = 0
)`

const readFoldersSQL = `SELECT f.folder_id, f.parent_folder_id, f.display_name, f.kind,
	f.unread_uncached + ` + cachedUnreadSubquery + ` AS unread_count
FROM mail_folders f
WHERE f.account_id = ?1
ORDER BY f.display_name, f.folder_id`

// rebaselineUnreadSQL derives the uncached unread count from the provider's
// report only while that report is fresh, so a folder the current sync never
// refreshed keeps the count it had. Either way the report is spent: the next
// derivation needs a new report.
const rebaselineUnreadSQL = `UPDATE mail_folders AS f
SET unread_uncached = CASE WHEN f.unread_reported_fresh = 1
		THEN MAX(0, f.unread_reported - ` + cachedUnreadSubquery + `)
		ELSE f.unread_uncached END,
	unread_reported_fresh = 0
WHERE f.account_id = ?1 AND f.folder_id = ?2`

// ReplaceFolders replaces the visible folder tree and preserves stored folder kinds.
//
// Every row's unread report becomes fresh, and a saved folder delta cursor is
// dropped because the snapshot did not come from that delta.
func (c *Cache) ReplaceFolders(
	ctx context.Context,
	accountID domainshared.AccountID,
	folders []domainmail.Folder,
) error {
	if err := c.checkAccount(accountID); err != nil {
		return err
	}
	if err := validateFolderSnapshot(accountID, folders); err != nil {
		return err
	}

	return c.withTx(ctx, func(tx *sql.Tx) error {
		if err := replaceFolderRows(ctx, tx, accountID, folders); err != nil {
			return err
		}
		return deleteFolderDeltaCursor(ctx, tx, accountID)
	})
}

// ReplaceFoldersWithCursor replaces the visible folder tree as ReplaceFolders
// does and saves cursor in the same transaction, so the tree and the position
// that continues it never disagree.
func (c *Cache) ReplaceFoldersWithCursor(
	ctx context.Context,
	accountID domainshared.AccountID,
	folders []domainmail.Folder,
	cursor domainmail.FolderDeltaCursor,
) error {
	if err := c.checkAccount(accountID); err != nil {
		return err
	}
	if err := validateFolderSnapshot(accountID, folders); err != nil {
		return err
	}

	return c.withTx(ctx, func(tx *sql.Tx) error {
		if err := replaceFolderRows(ctx, tx, accountID, folders); err != nil {
			return err
		}
		return saveFolderDeltaCursor(ctx, tx, accountID, cursor)
	})
}

func replaceFolderRows(
	ctx context.Context,
	tx *sql.Tx,
	accountID domainshared.AccountID,
	folders []domainmail.Folder,
) error {
	if err := resetSeenFoldersTable(ctx, tx); err != nil {
		return err
	}
	for _, folder := range folders {
		if err := upsertFolderRow(ctx, tx, accountID.Value(), folder, true); err != nil {
			return err
		}
		if _, err := tx.ExecContext(
			ctx,
			`INSERT INTO seen_mail_folders (folder_id) VALUES (?1)`,
			folder.Reference().FolderID().Value(),
		); err != nil {
			return mapStorageError("record seen mail folder", err)
		}
	}
	if _, err := tx.ExecContext(
		ctx,
		`DELETE FROM mail_folders
		 WHERE account_id = ?1
		   AND folder_id NOT IN (SELECT folder_id FROM seen_mail_folders)`,
		accountID.Value(),
	); err != nil {
		return mapStorageError("prune removed mail folders", err)
	}
	if _, err := tx.ExecContext(ctx, `DELETE FROM seen_mail_folders`); err != nil {
		return mapStorageError("clear temp folder table", err)
	}
	return nil
}

// HasUnresolvedFolderKinds reports whether any cached folder has an unknown kind
// or an account-level folder-kind retry is pending.
func (c *Cache) HasUnresolvedFolderKinds(ctx context.Context, accountID domainshared.AccountID) (bool, error) {
	if err := c.checkAccount(accountID); err != nil {
		return false, err
	}
	db, err := c.db()
	if err != nil {
		return false, err
	}
	var unresolved bool
	err = db.QueryRowContext(
		ctx,
		`SELECT EXISTS (
			SELECT 1 FROM mail_folders WHERE account_id = ?1 AND kind IS NULL
		) OR EXISTS (
			SELECT 1 FROM mail_folder_kind_retries WHERE account_id = ?1
		)`,
		accountID.Value(),
	).Scan(&unresolved)
	if err != nil {
		return false, mapStorageError("check unresolved folder kinds", err)
	}
	return unresolved, nil
}

// StoreFolderKinds stores assigned, absent, and unresolved folder-kind outcomes.
func (c *Cache) StoreFolderKinds(
	ctx context.Context,
	accountID domainshared.AccountID,
	resolution domainmail.FolderKindResolution,
) error {
	if err := c.checkAccount(accountID); err != nil {
		return err
	}

	return c.withTx(ctx, func(tx *sql.Tx) error {
		if resolution.HasUnresolved() {
			if err := storePartialFolderKinds(ctx, tx, accountID.Value(), &resolution); err != nil {
				return err
			}
		} else {
			if err := storeCompleteFolderKinds(ctx, tx, accountID.Value(), &resolution); err != nil {
				return err
			}
		}
		return updateFolderKindRetry(ctx, tx, accountID.Value(), resolution.HasUnresolved())
	})
}

// ListFolders returns visible cached folders with their stored kinds and displayed unread counts.
func (c *Cache) ListFolders(ctx context.Context, accountID domainshared.AccountID) ([]domainmail.Folder, error) {
	if err := c.checkAccount(accountID); err != nil {
		return nil, err
	}
	db, err := c.db()
	if err != nil {
		return nil, err
	}
	rows, err := db.QueryContext(ctx, readFoldersSQL, accountID.Value())
	if err != nil {
		return nil, mapStorageError("list cached mail folders", err)
	}
	defer func() { _ = rows.Close() }()

	folders := []domainmail.Folder{}
	for rows.Next() {
		folder, err := scanFolderRow(rows, accountID)
		if err != nil {
			return nil, err
		}
		folders = append(folders, folder)
	}
	if err := rows.Err(); err != nil {
		return nil, mapStorageError("iterate cached mail folders", err)
	}
	return folders, nil
}

func validateFolderSnapshot(accountID domainshared.AccountID, folders []domainmail.Folder) error {
	seen := make(map[string]struct{}, len(folders))
	for _, folder := range folders {
		ref := folder.Reference()
		if ref.AccountID() != accountID {
			return appshared.ErrCacheAccountMismatch
		}
		id := ref.FolderID().Value()
		if _, dup := seen[id]; dup {
			return appshared.ErrCacheInvalidData
		}
		seen[id] = struct{}{}
	}
	for _, folder := range folders {
		if parent, hasParent := folder.Parent().Get(); hasParent {
			if _, ok := seen[parent.FolderID().Value()]; !ok {
				return appshared.ErrCacheInvalidData
			}
		}
	}
	return nil
}

func resetSeenFoldersTable(ctx context.Context, tx *sql.Tx) error {
	if _, err := tx.ExecContext(
		ctx,
		`CREATE TEMP TABLE IF NOT EXISTS seen_mail_folders (folder_id TEXT PRIMARY KEY)`,
	); err != nil {
		return mapStorageError("create temp folder table", err)
	}
	if _, err := tx.ExecContext(ctx, `DELETE FROM seen_mail_folders`); err != nil {
		return mapStorageError("reset temp folder table", err)
	}
	return nil
}

// upsertFolderRow writes a folder's tree position, name, and provider-reported
// unread count. It keeps the stored kind and uncached unread count. fresh marks
// the report as one the next completed message round may trust.
func upsertFolderRow(ctx context.Context, tx *sql.Tx, accountID string, folder domainmail.Folder, fresh bool) error {
	folderID := folder.Reference().FolderID().Value()
	var parentID sql.NullString
	if parent, hasParent := folder.Parent().Get(); hasParent {
		parentID = sql.NullString{String: parent.FolderID().Value(), Valid: true}
	}
	var unreadReported sql.NullInt64
	if count, hasCount := folder.UnreadCount().Get(); hasCount {
		unreadReported = sql.NullInt64{Int64: int64(count), Valid: true}
	}
	if _, err := tx.ExecContext(
		ctx,
		`INSERT INTO mail_folders (
			account_id, folder_id, parent_folder_id, display_name, unread_reported, unread_reported_fresh
		) VALUES (?1, ?2, ?3, ?4, ?5, ?6)
		ON CONFLICT (account_id, folder_id) DO UPDATE SET
			parent_folder_id = excluded.parent_folder_id,
			display_name = excluded.display_name,
			unread_reported = excluded.unread_reported,
			unread_reported_fresh = excluded.unread_reported_fresh`,
		accountID,
		folderID,
		parentID,
		folder.DisplayName(),
		unreadReported,
		fresh,
	); err != nil {
		return mapStorageError("upsert mail folder", err)
	}
	return nil
}

func storePartialFolderKinds(
	ctx context.Context,
	tx *sql.Tx,
	accountID string,
	resolution *domainmail.FolderKindResolution,
) error {
	for kind, status := range resolution.Outcomes() {
		var storedKind sql.NullString
		if !status.IsUnresolved() {
			storedKind = sql.NullString{String: ordinaryFolderKind, Valid: true}
		}
		if _, err := tx.ExecContext(
			ctx,
			`UPDATE mail_folders SET kind = ?2 WHERE account_id = ?1 AND kind = ?3`,
			accountID,
			storedKind,
			folderKindName(kind),
		); err != nil {
			return mapStorageError("clear partial folder kind", err)
		}
	}
	return assignFolderKinds(ctx, tx, accountID, resolution)
}

func storeCompleteFolderKinds(
	ctx context.Context,
	tx *sql.Tx,
	accountID string,
	resolution *domainmail.FolderKindResolution,
) error {
	if _, err := tx.ExecContext(
		ctx,
		`UPDATE mail_folders SET kind = ?2 WHERE account_id = ?1`,
		accountID,
		ordinaryFolderKind,
	); err != nil {
		return mapStorageError("mark ordinary folders", err)
	}
	return assignFolderKinds(ctx, tx, accountID, resolution)
}

func assignFolderKinds(
	ctx context.Context,
	tx *sql.Tx,
	accountID string,
	resolution *domainmail.FolderKindResolution,
) error {
	for kind, folderID := range resolution.Assignments() {
		if _, err := tx.ExecContext(
			ctx,
			`UPDATE mail_folders SET kind = ?3 WHERE account_id = ?1 AND folder_id = ?2`,
			accountID,
			folderID.Value(),
			folderKindName(kind),
		); err != nil {
			return mapStorageError("assign folder kind", err)
		}
	}
	return nil
}

func updateFolderKindRetry(ctx context.Context, tx *sql.Tx, accountID string, hasUnresolved bool) error {
	if hasUnresolved {
		if _, err := tx.ExecContext(
			ctx,
			`INSERT INTO mail_folder_kind_retries (account_id) VALUES (?1)
			 ON CONFLICT (account_id) DO NOTHING`,
			accountID,
		); err != nil {
			return mapStorageError("schedule folder kind retry", err)
		}
		return nil
	}
	if _, err := tx.ExecContext(
		ctx,
		`DELETE FROM mail_folder_kind_retries WHERE account_id = ?1`,
		accountID,
	); err != nil {
		return mapStorageError("clear folder kind retry", err)
	}
	return nil
}

func scanFolderRow(rows *sql.Rows, accountID domainshared.AccountID) (domainmail.Folder, error) {
	var rawFolderID string
	var rawParentID sql.NullString
	var displayName string
	var rawKind sql.NullString
	var rawUnread sql.NullInt64

	if err := rows.Scan(&rawFolderID, &rawParentID, &displayName, &rawKind, &rawUnread); err != nil {
		return domainmail.Folder{}, mapStorageError("scan mail folder row", err)
	}
	folderID, err := domainshared.NewFolderID(rawFolderID)
	if err != nil {
		return domainmail.Folder{}, fmt.Errorf("invalid cached folder id: %w", appshared.ErrCacheInvalidData)
	}
	ref := domainmail.NewFolderReference(accountID, folderID)

	parentOpt := domainshared.None[domainmail.FolderReference]()
	if rawParentID.Valid {
		parentID, err := domainshared.NewFolderID(rawParentID.String)
		if err != nil {
			return domainmail.Folder{}, fmt.Errorf("invalid cached parent folder id: %w", appshared.ErrCacheInvalidData)
		}
		parentOpt = domainshared.Some(domainmail.NewFolderReference(accountID, parentID))
	}

	kindOpt := domainshared.None[domainmail.FolderKind]()
	if rawKind.Valid {
		parsed, err := folderKindFromName(rawKind.String)
		if err != nil {
			return domainmail.Folder{}, err
		}
		kindOpt = parsed
	}

	unreadOpt := domainshared.None[domainmail.UnreadCount]()
	if rawUnread.Valid {
		if rawUnread.Int64 < 0 || rawUnread.Int64 > math.MaxUint32 {
			return domainmail.Folder{}, fmt.Errorf("unread count out of range: %w", appshared.ErrCacheInvalidData)
		}
		unreadOpt = domainshared.Some(domainmail.UnreadCount(rawUnread.Int64))
	}

	folder, err := domainmail.NewFolder(ref, parentOpt, displayName)
	if err != nil {
		return domainmail.Folder{}, fmt.Errorf("decode cached folder: %w", appshared.ErrCacheInvalidData)
	}
	return folder.WithKind(kindOpt).WithUnreadCount(unreadOpt), nil
}

func rebaselineUncachedUnread(ctx context.Context, tx *sql.Tx, folder domainmail.FolderReference) error {
	if _, err := tx.ExecContext(
		ctx,
		rebaselineUnreadSQL,
		folder.AccountID().Value(),
		folder.FolderID().Value(),
	); err != nil {
		return mapStorageError("rebaseline uncached unread count", err)
	}
	return nil
}

func folderExists(ctx context.Context, exec sqlExecutor, folder domainmail.FolderReference) (bool, error) {
	var exists bool
	err := exec.QueryRowContext(
		ctx,
		`SELECT EXISTS (
			SELECT 1 FROM mail_folders WHERE account_id = ?1 AND folder_id = ?2
		)`,
		folder.AccountID().Value(),
		folder.FolderID().Value(),
	).Scan(&exists)
	if err != nil {
		return false, mapStorageError("check cached folder existence", err)
	}
	return exists, nil
}

func folderKindName(kind domainmail.FolderKind) string {
	switch kind {
	case domainmail.FolderKindInbox:
		return "inbox"
	case domainmail.FolderKindSentItems:
		return "sent_items"
	case domainmail.FolderKindDrafts:
		return "drafts"
	case domainmail.FolderKindArchive:
		return "archive"
	case domainmail.FolderKindDeletedItems:
		return "deleted_items"
	case domainmail.FolderKindJunkEmail:
		return "junk_email"
	default:
		return ordinaryFolderKind
	}
}

func folderKindFromName(name string) (domainshared.Option[domainmail.FolderKind], error) {
	switch name {
	case ordinaryFolderKind:
		return domainshared.None[domainmail.FolderKind](), nil
	case "inbox":
		return domainshared.Some(domainmail.FolderKindInbox), nil
	case "sent_items":
		return domainshared.Some(domainmail.FolderKindSentItems), nil
	case "drafts":
		return domainshared.Some(domainmail.FolderKindDrafts), nil
	case "archive":
		return domainshared.Some(domainmail.FolderKindArchive), nil
	case "deleted_items":
		return domainshared.Some(domainmail.FolderKindDeletedItems), nil
	case "junk_email":
		return domainshared.Some(domainmail.FolderKindJunkEmail), nil
	default:
		return domainshared.None[domainmail.FolderKind](), fmt.Errorf(
			"unknown folder kind: %w",
			appshared.ErrCacheInvalidData,
		)
	}
}
