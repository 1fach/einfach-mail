package mail

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"math"
	"time"

	appmail "einfach-mail/internal/application/mail"
	appshared "einfach-mail/internal/application/shared"
	domainmail "einfach-mail/internal/domain/mail"
	domainshared "einfach-mail/internal/domain/shared"
	"einfach-mail/internal/persistence/store"
)

var storeMessageMetadataSQL = fmt.Sprintf(
	`INSERT INTO mail_messages (
		account_id, folder_id, message_id, %s, full_sync_generation
	) VALUES (
		?1, ?2, ?3, ?4, ?5, ?6, ?7, ?8, ?9, ?10, ?11, ?12, ?13, ?14, ?15, ?16, ?17, ?18, ?19
	)
	ON CONFLICT (account_id, folder_id, message_id) DO UPDATE SET
		%s,
		full_sync_generation = excluded.full_sync_generation,
		body_type = NULL,
		body_content = NULL,
		recipients_json = NULL`,
	allMessageColumns,
	messageColumnsSQL(func(name string) string {
		return fmt.Sprintf("%s = excluded.%s", name, name)
	}),
)

// EnsureAccountSyncScope stores the account's initial 90-day cutoff once.
func (c *Cache) EnsureAccountSyncScope(
	ctx context.Context,
	accountID domainshared.AccountID,
	initialCutoff time.Time,
) error {
	if err := c.checkAccount(accountID); err != nil {
		return err
	}
	cutoffSec, cutoffNano := store.TimeToParts(initialCutoff)
	return c.withTx(ctx, func(tx *sql.Tx) error {
		return ensureAccountScopeRow(ctx, tx, accountID.Value(), cutoffSec, cutoffNano)
	})
}

// EnsureFolderSyncState returns the folder's checkpoint, creating it from the account cutoff if absent.
func (c *Cache) EnsureFolderSyncState(
	ctx context.Context,
	folder domainmail.FolderReference,
	initialCutoff time.Time,
) (appmail.SyncState, error) {
	if err := c.checkFolder(folder); err != nil {
		return appmail.SyncState{}, err
	}
	cutoffSec, cutoffNano := store.TimeToParts(initialCutoff)

	var state appmail.SyncState
	err := c.withTx(ctx, func(tx *sql.Tx) error {
		exists, err := folderExists(ctx, tx, folder)
		if err != nil {
			return err
		}
		if !exists {
			return appshared.ErrCacheInvalidData
		}
		if err := ensureAccountScopeRow(ctx, tx, folder.AccountID().Value(), cutoffSec, cutoffNano); err != nil {
			return err
		}
		if _, err := tx.ExecContext(
			ctx,
			`INSERT OR IGNORE INTO mail_sync_state (account_id, folder_id) VALUES (?1, ?2)`,
			folder.AccountID().Value(),
			folder.FolderID().Value(),
		); err != nil {
			return mapStorageError("insert folder sync state", err)
		}
		loaded, found, err := readSyncState(ctx, tx, folder)
		if err != nil {
			return err
		}
		if !found {
			return appshared.ErrCacheInvalidData
		}
		state = loaded
		return nil
	})
	if err != nil {
		return appmail.SyncState{}, err
	}
	return state, nil
}

func (c *Cache) LoadFolderSyncState(
	ctx context.Context,
	folder domainmail.FolderReference,
) (appmail.SyncState, bool, error) {
	if err := c.checkFolder(folder); err != nil {
		return appmail.SyncState{}, false, err
	}
	db, err := c.db()
	if err != nil {
		return appmail.SyncState{}, false, err
	}
	return readSyncState(ctx, db, folder)
}

// CommitMessageDeltaPage applies one delta page atomically when expected matches the stored checkpoint.
func (c *Cache) CommitMessageDeltaPage(
	ctx context.Context,
	folder domainmail.FolderReference,
	expected appmail.SyncState,
	page domainmail.DeltaPage,
	completedAt time.Time,
) (appmail.SyncState, error) {
	if err := c.checkFolder(folder); err != nil {
		return appmail.SyncState{}, err
	}
	completedSec, completedNano := store.TimeToParts(completedAt)

	var updated appmail.SyncState
	err := c.withImmediateTx(ctx, func(tx *sql.Tx) error {
		state, found, err := readSyncState(ctx, tx, folder)
		if err != nil {
			return err
		}
		if !found {
			return appshared.ErrCacheInvalidData
		}
		if !syncStatesEqual(state, expected) {
			return appmail.ErrSyncStateChanged
		}
		fullSyncGen, err := nullableInt64FromOption(state.FullSyncGeneration())
		if err != nil {
			return err
		}
		nextRevision, err := nextCheckpointRevision(state.CheckpointRevision())
		if err != nil {
			return err
		}
		deltaCtx := deltaApplyContext{
			folder:      folder,
			cutoff:      state.Cutoff(),
			fullSyncGen: fullSyncGen,
		}
		for _, change := range page.Changes() {
			if err := applyDeltaChange(ctx, tx, deltaCtx, change); err != nil {
				return err
			}
		}
		if err := updateSyncProgress(ctx, tx, syncProgressUpdate{
			folder:             folder,
			progress:           page.Progress(),
			completedSec:       completedSec,
			completedNano:      completedNano,
			checkpointRevision: nextRevision,
		}); err != nil {
			return err
		}
		reloaded, found, err := readSyncState(ctx, tx, folder)
		if err != nil {
			return err
		}
		if !found {
			return appshared.ErrCacheInvalidData
		}
		updated = reloaded
		return nil
	})
	if err != nil {
		return appmail.SyncState{}, err
	}
	return updated, nil
}

// BeginMessageFullResync initiates a replacement scan while keeping cached messages visible until completion.
func (c *Cache) BeginMessageFullResync(
	ctx context.Context,
	folder domainmail.FolderReference,
	expected appmail.SyncState,
	resetLink domainmail.DeltaLink,
) (appmail.SyncState, error) {
	if err := c.checkFolder(folder); err != nil {
		return appmail.SyncState{}, err
	}

	var updated appmail.SyncState
	err := c.withImmediateTx(ctx, func(tx *sql.Tx) error {
		state, found, err := readSyncState(ctx, tx, folder)
		if err != nil {
			return err
		}
		if !found {
			return appshared.ErrCacheInvalidData
		}
		if !syncStatesEqual(state, expected) {
			return appmail.ErrSyncStateChanged
		}
		curGen, _ := state.FullSyncGeneration().Get()
		if curGen >= math.MaxInt64 {
			return appshared.ErrCacheInvalidData
		}
		nextGen := int64(curGen + 1)
		nextRev, err := nextCheckpointRevision(state.CheckpointRevision())
		if err != nil {
			return err
		}

		res, err := tx.ExecContext(
			ctx,
			`UPDATE mail_sync_state
			 SET full_sync_generation = ?3, full_sync_active = 1, next_link = ?4,
			     checkpoint_revision = ?5
			 WHERE account_id = ?1 AND folder_id = ?2`,
			folder.AccountID().Value(),
			folder.FolderID().Value(),
			nextGen,
			resetLink.Value(),
			nextRev,
		)
		if err != nil {
			return mapStorageError("begin folder full resync", err)
		}
		affected, err := res.RowsAffected()
		if err != nil {
			return mapStorageError("inspect full resync rows", err)
		}
		if affected != 1 {
			return appshared.ErrCacheInvalidData
		}
		reloaded, found, err := readSyncState(ctx, tx, folder)
		if err != nil {
			return err
		}
		if !found {
			return appshared.ErrCacheInvalidData
		}
		updated = reloaded
		return nil
	})
	if err != nil {
		return appmail.SyncState{}, err
	}
	return updated, nil
}

func ensureAccountScopeRow(
	ctx context.Context,
	tx *sql.Tx,
	accountID string,
	cutoffSec, cutoffNano int64,
) error {
	if _, err := tx.ExecContext(
		ctx,
		`INSERT OR IGNORE INTO mail_account_sync_scope (
			account_id, query_version, cutoff_seconds, cutoff_nanoseconds
		) VALUES (?1, ?2, ?3, ?4)`,
		accountID,
		store.MessageQueryVersion,
		cutoffSec,
		cutoffNano,
	); err != nil {
		return mapStorageError("insert mail account sync scope", err)
	}
	var queryVersion int
	if err := tx.QueryRowContext(
		ctx,
		`SELECT query_version FROM mail_account_sync_scope WHERE account_id = ?1`,
		accountID,
	).Scan(&queryVersion); err != nil {
		return mapStorageError("read mail account query version", err)
	}
	if queryVersion != store.MessageQueryVersion {
		return appshared.ErrCacheInvalidData
	}
	return nil
}

func readSyncState(
	ctx context.Context,
	exec sqlExecutor,
	folder domainmail.FolderReference,
) (appmail.SyncState, bool, error) {
	var (
		queryVersion       int
		cutoffSec          int64
		cutoffNano         int64
		deltaLink          sql.NullString
		nextLink           sql.NullString
		syncSec            sql.NullInt64
		syncNano           sql.NullInt64
		fullSyncGeneration int64
		fullSyncActive     int64
		checkpointRevision int64
	)

	err := exec.QueryRowContext(
		ctx,
		`SELECT a.query_version, a.cutoff_seconds, a.cutoff_nanoseconds,
		        s.delta_link, s.next_link, s.last_sync_seconds, s.last_sync_nanoseconds,
		        s.full_sync_generation, s.full_sync_active, s.checkpoint_revision
		 FROM mail_sync_state s
		 JOIN mail_account_sync_scope a USING (account_id)
		 WHERE s.account_id = ?1 AND s.folder_id = ?2`,
		folder.AccountID().Value(),
		folder.FolderID().Value(),
	).Scan(
		&queryVersion,
		&cutoffSec,
		&cutoffNano,
		&deltaLink,
		&nextLink,
		&syncSec,
		&syncNano,
		&fullSyncGeneration,
		&fullSyncActive,
		&checkpointRevision,
	)
	if errors.Is(err, sql.ErrNoRows) {
		return appmail.SyncState{}, false, nil
	}
	if err != nil {
		return appmail.SyncState{}, false, mapStorageError("read folder sync state", err)
	}
	if queryVersion != store.MessageQueryVersion || fullSyncGeneration < 0 || checkpointRevision < 0 {
		return appmail.SyncState{}, false, appshared.ErrCacheInvalidData
	}
	cutoff, err := store.TimeFromParts(cutoffSec, cutoffNano)
	if err != nil {
		return appmail.SyncState{}, false, mapStorageError("decode cutoff timestamp", err)
	}
	lastSynced, err := optionalTimeFromParts(syncSec, syncNano)
	if err != nil {
		return appmail.SyncState{}, false, err
	}
	genOpt, err := decodeFullSyncGeneration(fullSyncActive, fullSyncGeneration)
	if err != nil {
		return appmail.SyncState{}, false, err
	}

	checkpoint := appmail.SyncCheckpoint{
		Cutoff:             cutoff,
		DeltaLink:          deltaLinkFromNullString(deltaLink),
		NextLink:           deltaLinkFromNullString(nextLink),
		LastSynchronizedAt: lastSynced,
		FullSyncGeneration: genOpt,
		CheckpointRevision: uint64(checkpointRevision),
	}
	state, err := appmail.RestoreSyncState(checkpoint)
	if err != nil {
		return appmail.SyncState{}, false, appshared.ErrCacheInvalidData
	}
	return state, true, nil
}

type deltaApplyContext struct {
	folder      domainmail.FolderReference
	cutoff      time.Time
	fullSyncGen sql.NullInt64
}

type syncProgressUpdate struct {
	folder             domainmail.FolderReference
	progress           domainmail.DeltaProgress
	completedSec       int64
	completedNano      int64
	checkpointRevision int64
}

func applyDeltaChange(
	ctx context.Context,
	tx *sql.Tx,
	dc deltaApplyContext,
	change domainmail.DeltaChange,
) error {
	if change.IsRemoved() {
		return removeOrDeferMessage(ctx, tx, dc, change.ID())
	}
	patch, _ := change.Upsert()
	cached, found, err := readCachedMetadata(ctx, tx, dc.folder, change.ID())
	if err != nil {
		return err
	}
	if !found {
		msg, complete := patch.CompleteMessage(dc.folder, change.ID())
		if !complete || msg.Metadata().ReceivedAt().Before(dc.cutoff) {
			return nil
		}
		return storeMessageMetadata(ctx, tx, msg, dc.fullSyncGen)
	}
	cached.ApplyPatch(patch)
	if cached.Metadata().ReceivedAt().Before(dc.cutoff) {
		return removeOrDeferMessage(ctx, tx, dc, change.ID())
	}
	return storeMessageMetadata(ctx, tx, cached, dc.fullSyncGen)
}

func removeOrDeferMessage(
	ctx context.Context,
	tx *sql.Tx,
	dc deltaApplyContext,
	messageID domainshared.MessageID,
) error {
	if dc.fullSyncGen.Valid {
		if _, err := tx.ExecContext(
			ctx,
			`UPDATE mail_messages SET full_sync_generation = NULL
			 WHERE account_id = ?1 AND folder_id = ?2 AND message_id = ?3`,
			dc.folder.AccountID().Value(),
			dc.folder.FolderID().Value(),
			messageID.Value(),
		); err != nil {
			return mapStorageError("defer message removal during resync", err)
		}
		return nil
	}
	if _, err := tx.ExecContext(
		ctx,
		`DELETE FROM mail_messages
		 WHERE account_id = ?1 AND folder_id = ?2 AND message_id = ?3`,
		dc.folder.AccountID().Value(),
		dc.folder.FolderID().Value(),
		messageID.Value(),
	); err != nil {
		return mapStorageError("delete removed message", err)
	}
	return nil
}

func readCachedMetadata(
	ctx context.Context,
	tx *sql.Tx,
	folder domainmail.FolderReference,
	messageID domainshared.MessageID,
) (domainmail.Message, bool, error) {
	row := tx.QueryRowContext(
		ctx,
		readMessageMetadataSQL,
		folder.AccountID().Value(),
		folder.FolderID().Value(),
		messageID.Value(),
	)
	raw, err := scanRawMessage(row)
	if errors.Is(err, sql.ErrNoRows) {
		return domainmail.Message{}, false, nil
	}
	if err != nil {
		return domainmail.Message{}, false, mapStorageError("read cached message metadata", err)
	}
	msg, err := decodeMessage(folder, raw)
	if err != nil {
		return domainmail.Message{}, false, err
	}
	return msg, true, nil
}

func storeMessageMetadata(
	ctx context.Context,
	tx *sql.Tx,
	message domainmail.Message,
	fullSyncGen sql.NullInt64,
) error {
	meta := message.Metadata()
	fromName, fromAddr := mailboxColumns(meta.Origin().From())
	senderName, senderAddr := mailboxColumns(meta.Origin().Sender())
	receivedSec, receivedNano := store.TimeToParts(meta.ReceivedAt())
	isRead, ok := boolFromReadState(meta.ReadState())
	if !ok {
		return appshared.ErrCacheInvalidData
	}

	var flagStatus sql.NullString
	if status, hasFlag := meta.FollowUpFlagStatus().Get(); hasFlag {
		name, valid := followUpFlagStatusName(status)
		if !valid {
			return appshared.ErrCacheInvalidData
		}
		flagStatus = sql.NullString{String: name, Valid: true}
	}

	var previewCol sql.NullString
	if preview, hasPreview := meta.Preview().Get(); hasPreview {
		if normalized, valid := domainmail.PreviewFromUntrusted(preview.Value()); valid {
			previewCol = sql.NullString{String: normalized.Value(), Valid: true}
		}
	}

	var hasAttachmentsCol sql.NullInt64
	if hasAttachments, known := meta.HasAttachments().Get(); known {
		hasAttachmentsCol = sql.NullInt64{Valid: true}
		if hasAttachments {
			hasAttachmentsCol.Int64 = 1
		}
	}

	var importanceCol sql.NullString
	if importance, known := meta.Importance().Get(); known {
		name, valid := importanceName(importance)
		if !valid {
			return appshared.ErrCacheInvalidData
		}
		importanceCol = sql.NullString{String: name, Valid: true}
	}

	var classificationCol sql.NullString
	if classification, known := meta.InferenceClassification().Get(); known {
		name, valid := inferenceClassificationName(classification)
		if !valid {
			return appshared.ErrCacheInvalidData
		}
		classificationCol = sql.NullString{String: name, Valid: true}
	}

	categoriesCol, err := encodeCategories(meta.Categories())
	if err != nil {
		return err
	}

	var isDraftCol sql.NullInt64
	if isDraft, known := meta.IsDraft().Get(); known {
		isDraftCol = sql.NullInt64{Valid: true}
		if isDraft {
			isDraftCol.Int64 = 1
		}
	}

	if _, err := tx.ExecContext(
		ctx,
		storeMessageMetadataSQL,
		message.Folder().AccountID().Value(),
		message.Folder().FolderID().Value(),
		message.ID().Value(),
		nullStringFromOption(meta.Subject()),
		fromName,
		fromAddr,
		senderName,
		senderAddr,
		receivedSec,
		receivedNano,
		isRead,
		flagStatus,
		previewCol,
		hasAttachmentsCol,
		importanceCol,
		classificationCol,
		categoriesCol,
		isDraftCol,
		fullSyncGen,
	); err != nil {
		return mapStorageError("store message metadata", err)
	}
	return nil
}

func updateSyncProgress(ctx context.Context, tx *sql.Tx, u syncProgressUpdate) error {
	if !u.progress.IsComplete() {
		if _, err := tx.ExecContext(
			ctx,
			`UPDATE mail_sync_state SET next_link = ?3, checkpoint_revision = ?4
			 WHERE account_id = ?1 AND folder_id = ?2`,
			u.folder.AccountID().Value(),
			u.folder.FolderID().Value(),
			u.progress.Link().Value(),
			u.checkpointRevision,
		); err != nil {
			return mapStorageError("update next delta link", err)
		}
		return nil
	}

	gen, err := activeFullSyncGeneration(ctx, tx, u.folder)
	if err != nil {
		return err
	}
	if gen.Valid {
		if err := reconcileFullSync(ctx, tx, u.folder, gen.Int64); err != nil {
			return err
		}
	}
	if err := rebaselineUncachedUnread(ctx, tx, u.folder); err != nil {
		return err
	}
	if _, err := tx.ExecContext(
		ctx,
		`UPDATE mail_sync_state
		 SET delta_link = ?3, next_link = NULL,
		     last_sync_seconds = ?4, last_sync_nanoseconds = ?5,
		     full_sync_active = 0, checkpoint_revision = ?6
		 WHERE account_id = ?1 AND folder_id = ?2`,
		u.folder.AccountID().Value(),
		u.folder.FolderID().Value(),
		u.progress.Link().Value(),
		u.completedSec,
		u.completedNano,
		u.checkpointRevision,
	); err != nil {
		return mapStorageError("commit completed folder sync state", err)
	}
	return deleteFolderWriteSyncRequirement(ctx, tx, u.folder)
}

func activeFullSyncGeneration(
	ctx context.Context,
	tx *sql.Tx,
	folder domainmail.FolderReference,
) (sql.NullInt64, error) {
	var active, gen int64
	if err := tx.QueryRowContext(
		ctx,
		`SELECT full_sync_active, full_sync_generation FROM mail_sync_state
		 WHERE account_id = ?1 AND folder_id = ?2`,
		folder.AccountID().Value(),
		folder.FolderID().Value(),
	).Scan(&active, &gen); err != nil {
		return sql.NullInt64{}, mapStorageError("read full sync generation", err)
	}
	switch {
	case active == 0 && gen >= 0:
		return sql.NullInt64{}, nil
	case active == 1 && gen > 0:
		return sql.NullInt64{Int64: gen, Valid: true}, nil
	default:
		return sql.NullInt64{}, appshared.ErrCacheInvalidData
	}
}

func reconcileFullSync(
	ctx context.Context,
	tx *sql.Tx,
	folder domainmail.FolderReference,
	generation int64,
) error {
	accountID := folder.AccountID().Value()
	folderID := folder.FolderID().Value()
	if _, err := tx.ExecContext(
		ctx,
		`DELETE FROM mail_messages
		 WHERE account_id = ?1 AND folder_id = ?2 AND full_sync_generation IS NOT ?3`,
		accountID,
		folderID,
		generation,
	); err != nil {
		return mapStorageError("prune stale resync messages", err)
	}
	if _, err := tx.ExecContext(
		ctx,
		`UPDATE mail_messages SET full_sync_generation = NULL
		 WHERE account_id = ?1 AND folder_id = ?2 AND full_sync_generation = ?3`,
		accountID,
		folderID,
		generation,
	); err != nil {
		return mapStorageError("clear resync generation", err)
	}
	// Invalidate cached bodies and their recipients on replacement scans so
	// reopened messages are re-fetched.
	if _, err := tx.ExecContext(
		ctx,
		`UPDATE mail_messages SET body_type = NULL, body_content = NULL, recipients_json = NULL
		 WHERE account_id = ?1 AND folder_id = ?2`,
		accountID,
		folderID,
	); err != nil {
		return mapStorageError("invalidate message content after replacement scan", err)
	}
	return nil
}

func mailboxColumns(opt domainshared.Option[domainmail.Mailbox]) (sql.NullString, sql.NullString) {
	mailbox, ok := opt.Get()
	if !ok {
		return sql.NullString{}, sql.NullString{}
	}
	return nullStringFromOption(mailbox.DisplayName()), sql.NullString{String: mailbox.Address(), Valid: true}
}

func optionalTimeFromParts(sec, nano sql.NullInt64) (domainshared.Option[time.Time], error) {
	if !sec.Valid && !nano.Valid {
		return domainshared.None[time.Time](), nil
	}
	if !sec.Valid || !nano.Valid {
		return domainshared.None[time.Time](), appshared.ErrCacheInvalidData
	}
	t, err := store.TimeFromParts(sec.Int64, nano.Int64)
	if err != nil {
		return domainshared.None[time.Time](), mapStorageError("decode sync timestamp", err)
	}
	return domainshared.Some(t), nil
}

func decodeFullSyncGeneration(active, generation int64) (domainshared.Option[uint64], error) {
	switch {
	case active == 0:
		return domainshared.None[uint64](), nil
	case active == 1 && generation > 0:
		return domainshared.Some(uint64(generation)), nil
	default:
		return domainshared.None[uint64](), appshared.ErrCacheInvalidData
	}
}

func deltaLinkFromNullString(ns sql.NullString) domainshared.Option[domainmail.DeltaLink] {
	if !ns.Valid {
		return domainshared.None[domainmail.DeltaLink]()
	}
	return domainshared.Some(domainmail.NewDeltaLink(ns.String))
}

func nullableInt64FromOption(opt domainshared.Option[uint64]) (sql.NullInt64, error) {
	val, ok := opt.Get()
	if !ok {
		return sql.NullInt64{}, nil
	}
	if val > math.MaxInt64 {
		return sql.NullInt64{}, appshared.ErrCacheInvalidData
	}
	return sql.NullInt64{Int64: int64(val), Valid: true}, nil
}

func nextCheckpointRevision(current uint64) (int64, error) {
	if current >= math.MaxInt64 {
		return 0, appshared.ErrCacheInvalidData
	}
	return int64(current + 1), nil
}

func syncStatesEqual(a, b appmail.SyncState) bool {
	ca, cb := a.Checkpoint(), b.Checkpoint()
	return ca.Cutoff.Equal(cb.Cutoff) &&
		ca.DeltaLink == cb.DeltaLink &&
		ca.NextLink == cb.NextLink &&
		optionTimeEqual(ca.LastSynchronizedAt, cb.LastSynchronizedAt) &&
		ca.FullSyncGeneration == cb.FullSyncGeneration &&
		ca.CheckpointRevision == cb.CheckpointRevision
}

func optionTimeEqual(a, b domainshared.Option[time.Time]) bool {
	ta, okA := a.Get()
	tb, okB := b.Get()
	if okA != okB {
		return false
	}
	return !okA || ta.Equal(tb)
}
