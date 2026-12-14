package mail

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"strings"

	appmail "einfach-mail/internal/application/mail"
	appshared "einfach-mail/internal/application/shared"
	domainmail "einfach-mail/internal/domain/mail"
	domainshared "einfach-mail/internal/domain/shared"
	"einfach-mail/internal/persistence/store"
)

type messageColumn struct {
	name     string
	nullable bool
}

var messageColumns = []messageColumn{
	{name: "subject", nullable: true},
	{name: "from_display_name", nullable: true},
	{name: "from_address", nullable: true},
	{name: "sender_display_name", nullable: true},
	{name: "sender_address", nullable: true},
	{name: "received_seconds", nullable: false},
	{name: "received_nanoseconds", nullable: false},
	{name: "is_read", nullable: false},
	{name: "flag_status", nullable: true},
	{name: "preview", nullable: true},
	{name: "has_attachments", nullable: true},
	{name: "importance", nullable: true},
	{name: "inference_classification", nullable: true},
	{name: "categories_json", nullable: true},
	{name: "is_draft", nullable: true},
}

func messageColumnsSQL(render func(string) string) string {
	parts := make([]string, 0, len(messageColumns))
	for _, col := range messageColumns {
		parts = append(parts, render(col.name))
	}
	return strings.Join(parts, ", ")
}

func nullableMessageColumnsSQL(render func(string) string) string {
	parts := make([]string, 0, len(messageColumns))
	for _, col := range messageColumns {
		if col.nullable {
			parts = append(parts, render(col.name))
		}
	}
	return strings.Join(parts, ", ")
}

var (
	allMessageColumns = messageColumnsSQL(func(name string) string { return name })

	readMessageMetadataSQL = fmt.Sprintf(
		`SELECT message_id, %s
		 FROM mail_messages
		 WHERE account_id = ?1 AND folder_id = ?2 AND message_id = ?3`,
		allMessageColumns,
	)

	listMessagesSQL = fmt.Sprintf(
		`SELECT message_id, %s
		 FROM mail_messages
		 WHERE account_id = ?1 AND folder_id = ?2
		 ORDER BY received_seconds DESC, received_nanoseconds DESC, message_id ASC`,
		allMessageColumns,
	)

	readMessageWithBodySQL = fmt.Sprintf(
		`SELECT message_id, %s, body_type, body_content
		 FROM mail_messages
		 WHERE account_id = ?1 AND folder_id = ?2 AND message_id = ?3`,
		allMessageColumns,
	)

	copyOrMergeCachedMessageSQL = fmt.Sprintf(
		`INSERT INTO mail_messages (
			account_id, folder_id, message_id, %s, body_type, body_content
		)
		SELECT account_id, ?4, ?5, %s, body_type, body_content
		FROM mail_messages
		WHERE account_id = ?1 AND folder_id = ?2 AND message_id = ?3
		ON CONFLICT (account_id, folder_id, message_id) DO UPDATE SET
			%s,
			body_type = COALESCE(mail_messages.body_type, excluded.body_type),
			body_content = COALESCE(mail_messages.body_content, excluded.body_content)`,
		allMessageColumns,
		allMessageColumns,
		nullableMessageColumnsSQL(func(name string) string {
			return fmt.Sprintf("%s = COALESCE(mail_messages.%s, excluded.%s)", name, name, name)
		}),
	)
)

// ListMessages returns cached message metadata newest first.
func (c *Cache) ListMessages(ctx context.Context, folder domainmail.FolderReference) ([]domainmail.Message, error) {
	if err := c.checkFolder(folder); err != nil {
		return nil, err
	}
	db, err := c.db()
	if err != nil {
		return nil, err
	}
	exists, err := folderExists(ctx, db, folder)
	if err != nil {
		return nil, err
	}
	if !exists {
		return nil, appshared.ErrCacheInvalidData
	}

	rows, err := db.QueryContext(ctx, listMessagesSQL, folder.AccountID().Value(), folder.FolderID().Value())
	if err != nil {
		return nil, mapStorageError("list cached messages", err)
	}
	defer func() { _ = rows.Close() }()

	messages := []domainmail.Message{}
	for rows.Next() {
		raw, err := scanRawMessage(rows)
		if err != nil {
			return nil, err
		}
		msg, err := decodeMessage(folder, raw)
		if err != nil {
			return nil, err
		}
		messages = append(messages, msg)
	}
	if err := rows.Err(); err != nil {
		return nil, mapStorageError("iterate cached messages", err)
	}
	return messages, nil
}

// ReadMessage returns a cached message and its raw body, if stored.
func (c *Cache) ReadMessage(
	ctx context.Context,
	folder domainmail.FolderReference,
	messageID domainshared.MessageID,
) (appmail.CachedMessage, bool, error) {
	if err := c.checkFolder(folder); err != nil {
		return appmail.CachedMessage{}, false, err
	}
	db, err := c.db()
	if err != nil {
		return appmail.CachedMessage{}, false, err
	}

	row := db.QueryRowContext(
		ctx,
		readMessageWithBodySQL,
		folder.AccountID().Value(),
		folder.FolderID().Value(),
		messageID.Value(),
	)
	raw, bodyType, bodyContent, err := scanRawMessageWithBody(row)
	if errors.Is(err, sql.ErrNoRows) {
		return appmail.CachedMessage{}, false, nil
	}
	if err != nil {
		return appmail.CachedMessage{}, false, mapStorageError("read cached message", err)
	}
	msg, err := decodeMessage(folder, raw)
	if err != nil {
		return appmail.CachedMessage{}, false, err
	}
	body, err := decodeMessageBody(bodyType, bodyContent)
	if err != nil {
		return appmail.CachedMessage{}, false, err
	}
	return appmail.CachedMessage{Message: msg, Body: body}, true, nil
}

// MessageReadState returns the cached read state of a message in folder.
func (c *Cache) MessageReadState(
	ctx context.Context,
	folder domainmail.FolderReference,
	messageID domainshared.MessageID,
) (domainmail.ReadState, bool, error) {
	if err := c.checkFolder(folder); err != nil {
		return 0, false, err
	}
	db, err := c.db()
	if err != nil {
		return 0, false, err
	}

	var isRead bool
	err = db.QueryRowContext(
		ctx,
		`SELECT is_read FROM mail_messages
		 WHERE account_id = ?1 AND folder_id = ?2 AND message_id = ?3`,
		folder.AccountID().Value(),
		folder.FolderID().Value(),
		messageID.Value(),
	).Scan(&isRead)
	if errors.Is(err, sql.ErrNoRows) {
		return 0, false, nil
	}
	if err != nil {
		return 0, false, mapStorageError("read message read state", err)
	}
	return readStateFromBool(isRead), true, nil
}

// SetMessageReadState stores a confirmed read state and clears the folder write marker atomically.
func (c *Cache) SetMessageReadState(
	ctx context.Context,
	folder domainmail.FolderReference,
	messageID domainshared.MessageID,
	readState domainmail.ReadState,
) error {
	if err := c.checkFolder(folder); err != nil {
		return err
	}
	isRead, ok := boolFromReadState(readState)
	if !ok {
		return appshared.ErrCacheInvalidData
	}

	return c.withTx(ctx, func(tx *sql.Tx) error {
		res, err := tx.ExecContext(
			ctx,
			`UPDATE mail_messages SET is_read = ?4
			 WHERE account_id = ?1 AND folder_id = ?2 AND message_id = ?3`,
			folder.AccountID().Value(),
			folder.FolderID().Value(),
			messageID.Value(),
			isRead,
		)
		if err != nil {
			return mapStorageError("update message read state", err)
		}
		affected, err := res.RowsAffected()
		if err != nil {
			return mapStorageError("inspect updated read state rows", err)
		}
		if affected == 0 {
			return appmail.ErrMessageNotCached
		}
		return deleteFolderWriteSyncRequirement(ctx, tx, folder)
	})
}

// FolderWriteSyncRequired reports whether folder is blocked until a complete delta round commits.
func (c *Cache) FolderWriteSyncRequired(ctx context.Context, folder domainmail.FolderReference) (bool, error) {
	if err := c.checkFolder(folder); err != nil {
		return false, err
	}
	db, err := c.db()
	if err != nil {
		return false, err
	}
	exists, err := folderExists(ctx, db, folder)
	if err != nil {
		return false, err
	}
	if !exists {
		return false, appshared.ErrCacheInvalidData
	}

	var required bool
	err = db.QueryRowContext(
		ctx,
		`SELECT EXISTS (
			SELECT 1 FROM mail_folder_write_sync_requirement
			WHERE account_id = ?1 AND folder_id = ?2
		)`,
		folder.AccountID().Value(),
		folder.FolderID().Value(),
	).Scan(&required)
	if err != nil {
		return false, mapStorageError("check folder write sync marker", err)
	}
	return required, nil
}

// RequireFolderWriteSync durably commits a folder write recovery marker before dispatch.
func (c *Cache) RequireFolderWriteSync(ctx context.Context, folder domainmail.FolderReference) error {
	if err := c.checkFolder(folder); err != nil {
		return err
	}

	return c.withTx(ctx, func(tx *sql.Tx) error {
		exists, err := folderExists(ctx, tx, folder)
		if err != nil {
			return err
		}
		if !exists {
			return appshared.ErrCacheInvalidData
		}
		if _, err := tx.ExecContext(
			ctx,
			`INSERT OR IGNORE INTO mail_folder_write_sync_requirement (
				account_id, folder_id
			) VALUES (?1, ?2)`,
			folder.AccountID().Value(),
			folder.FolderID().Value(),
		); err != nil {
			return mapStorageError("insert folder write sync marker", err)
		}
		return nil
	})
}

// ClearFolderWriteSyncRequirement removes the folder write recovery marker after a definite outcome.
func (c *Cache) ClearFolderWriteSyncRequirement(ctx context.Context, folder domainmail.FolderReference) error {
	if err := c.checkFolder(folder); err != nil {
		return err
	}
	db, err := c.db()
	if err != nil {
		return err
	}
	return deleteFolderWriteSyncRequirement(ctx, db, folder)
}

// SetMessageFollowUpFlagStatus stores a confirmed follow-up status and clears the folder marker atomically.
func (c *Cache) SetMessageFollowUpFlagStatus(
	ctx context.Context,
	folder domainmail.FolderReference,
	messageID domainshared.MessageID,
	status domainmail.FollowUpFlagStatus,
) error {
	if err := c.checkFolder(folder); err != nil {
		return err
	}
	flagStatus, ok := followUpFlagStatusName(status)
	if !ok {
		return appshared.ErrCacheInvalidData
	}

	return c.withTx(ctx, func(tx *sql.Tx) error {
		res, err := tx.ExecContext(
			ctx,
			`UPDATE mail_messages SET flag_status = ?4
			 WHERE account_id = ?1 AND folder_id = ?2 AND message_id = ?3`,
			folder.AccountID().Value(),
			folder.FolderID().Value(),
			messageID.Value(),
			flagStatus,
		)
		if err != nil {
			return mapStorageError("update message flag status", err)
		}
		affected, err := res.RowsAffected()
		if err != nil {
			return mapStorageError("inspect updated flag rows", err)
		}
		if affected == 0 {
			return appmail.ErrMessageNotCached
		}
		return deleteFolderWriteSyncRequirement(ctx, tx, folder)
	})
}

// SetMessageInferenceClassification stores a confirmed Focused or Other value
// and clears the folder write marker atomically.
func (c *Cache) SetMessageInferenceClassification(
	ctx context.Context,
	folder domainmail.FolderReference,
	messageID domainshared.MessageID,
	classification domainmail.InferenceClassification,
) error {
	if err := c.checkFolder(folder); err != nil {
		return err
	}
	name, ok := inferenceClassificationName(classification)
	if !ok {
		return appshared.ErrCacheInvalidData
	}

	return c.withTx(ctx, func(tx *sql.Tx) error {
		res, err := tx.ExecContext(
			ctx,
			`UPDATE mail_messages SET inference_classification = ?4
			 WHERE account_id = ?1 AND folder_id = ?2 AND message_id = ?3`,
			folder.AccountID().Value(),
			folder.FolderID().Value(),
			messageID.Value(),
			name,
		)
		if err != nil {
			return mapStorageError("update message inference classification", err)
		}
		affected, err := res.RowsAffected()
		if err != nil {
			return mapStorageError("inspect updated classification rows", err)
		}
		if affected == 0 {
			return appmail.ErrMessageNotCached
		}
		return deleteFolderWriteSyncRequirement(ctx, tx, folder)
	})
}

// RemoveCachedMessage deletes a message the provider confirmed deleted
// permanently, with its body, and clears the folder write marker atomically.
func (c *Cache) RemoveCachedMessage(
	ctx context.Context,
	folder domainmail.FolderReference,
	messageID domainshared.MessageID,
) error {
	if err := c.checkFolder(folder); err != nil {
		return err
	}
	return c.withTx(ctx, func(tx *sql.Tx) error {
		res, err := tx.ExecContext(
			ctx,
			`DELETE FROM mail_messages
			 WHERE account_id = ?1 AND folder_id = ?2 AND message_id = ?3`,
			folder.AccountID().Value(),
			folder.FolderID().Value(),
			messageID.Value(),
		)
		if err != nil {
			return mapStorageError("delete permanently deleted message", err)
		}
		affected, err := res.RowsAffected()
		if err != nil {
			return mapStorageError("inspect deleted message rows", err)
		}
		if affected != 1 {
			return appmail.ErrMessageNotCached
		}
		return deleteFolderWriteSyncRequirement(ctx, tx, folder)
	})
}

// RemoveCachedFolderMessages deletes every cached message of folder, bodies
// included, and clears the folder write marker atomically. Deleting zero rows
// is not an error: the server may have held messages the cache never did.
func (c *Cache) RemoveCachedFolderMessages(ctx context.Context, folder domainmail.FolderReference) error {
	if err := c.checkFolder(folder); err != nil {
		return err
	}
	return c.withTx(ctx, func(tx *sql.Tx) error {
		if _, err := tx.ExecContext(
			ctx,
			`DELETE FROM mail_messages WHERE account_id = ?1 AND folder_id = ?2`,
			folder.AccountID().Value(),
			folder.FolderID().Value(),
		); err != nil {
			return mapStorageError("delete emptied folder messages", err)
		}
		return deleteFolderWriteSyncRequirement(ctx, tx, folder)
	})
}

// MoveCachedMessage moves a cached message and its body to destination under destinationID.
func (c *Cache) MoveCachedMessage(
	ctx context.Context,
	source, destination domainmail.FolderReference,
	sourceID, destinationID domainshared.MessageID,
) error {
	if err := c.checkFolder(source); err != nil {
		return err
	}
	if err := c.checkFolder(destination); err != nil {
		return err
	}
	if source == destination {
		return appshared.ErrCacheInvalidData
	}

	return c.withTx(ctx, func(tx *sql.Tx) error {
		transfer := messageTransfer{
			source:        source,
			destination:   destination,
			sourceID:      sourceID,
			destinationID: destinationID,
		}
		if err := transferCachedMessage(ctx, tx, transfer); err != nil {
			return err
		}
		res, err := tx.ExecContext(
			ctx,
			`DELETE FROM mail_messages
			 WHERE account_id = ?1 AND folder_id = ?2 AND message_id = ?3`,
			source.AccountID().Value(),
			source.FolderID().Value(),
			sourceID.Value(),
		)
		if err != nil {
			return mapStorageError("delete moved source message", err)
		}
		affected, err := res.RowsAffected()
		if err != nil {
			return mapStorageError("inspect deleted moved message rows", err)
		}
		if affected != 1 {
			return appmail.ErrMessageNotCached
		}
		return nil
	})
}

// CopyCachedMessage copies a cached message and its body to destination under destinationID.
func (c *Cache) CopyCachedMessage(
	ctx context.Context,
	source, destination domainmail.FolderReference,
	sourceID, destinationID domainshared.MessageID,
) error {
	if err := c.checkFolder(source); err != nil {
		return err
	}
	if err := c.checkFolder(destination); err != nil {
		return err
	}
	if source == destination || sourceID == destinationID {
		return appshared.ErrCacheInvalidData
	}

	return c.withTx(ctx, func(tx *sql.Tx) error {
		return transferCachedMessage(ctx, tx, messageTransfer{
			source:        source,
			destination:   destination,
			sourceID:      sourceID,
			destinationID: destinationID,
		})
	})
}

// StoreMessageBody stores a raw message body while the message remains cached.
func (c *Cache) StoreMessageBody(
	ctx context.Context,
	folder domainmail.FolderReference,
	messageID domainshared.MessageID,
	body domainmail.MessageBody,
) error {
	if err := c.checkFolder(folder); err != nil {
		return err
	}
	bodyType, ok := bodyTypeName(body.ContentType())
	if !ok {
		return appshared.ErrCacheInvalidData
	}
	db, err := c.db()
	if err != nil {
		return err
	}

	res, err := db.ExecContext(
		ctx,
		`UPDATE mail_messages
		 SET body_type = ?4, body_content = ?5
		 WHERE account_id = ?1 AND folder_id = ?2 AND message_id = ?3`,
		folder.AccountID().Value(),
		folder.FolderID().Value(),
		messageID.Value(),
		bodyType,
		body.Content(),
	)
	if err != nil {
		return mapStorageError("store message body", err)
	}
	affected, err := res.RowsAffected()
	if err != nil {
		return mapStorageError("inspect stored body rows", err)
	}
	if affected == 0 {
		return appmail.ErrMessageNotCached
	}
	return nil
}

type messageTransfer struct {
	source        domainmail.FolderReference
	destination   domainmail.FolderReference
	sourceID      domainshared.MessageID
	destinationID domainshared.MessageID
}

func transferCachedMessage(ctx context.Context, tx *sql.Tx, tr messageTransfer) error {
	destExists, err := folderExists(ctx, tx, tr.destination)
	if err != nil {
		return err
	}
	if !destExists {
		return appshared.ErrCacheInvalidData
	}
	res, err := tx.ExecContext(
		ctx,
		copyOrMergeCachedMessageSQL,
		tr.source.AccountID().Value(),
		tr.source.FolderID().Value(),
		tr.sourceID.Value(),
		tr.destination.FolderID().Value(),
		tr.destinationID.Value(),
	)
	if err != nil {
		return mapStorageError("copy or merge cached message", err)
	}
	affected, err := res.RowsAffected()
	if err != nil {
		return mapStorageError("inspect transferred message rows", err)
	}
	if affected != 1 {
		return appmail.ErrMessageNotCached
	}
	return nil
}

func deleteFolderWriteSyncRequirement(
	ctx context.Context,
	exec sqlExecutor,
	folder domainmail.FolderReference,
) error {
	if _, err := exec.ExecContext(
		ctx,
		`DELETE FROM mail_folder_write_sync_requirement
		 WHERE account_id = ?1 AND folder_id = ?2`,
		folder.AccountID().Value(),
		folder.FolderID().Value(),
	); err != nil {
		return mapStorageError("clear folder write sync marker", err)
	}
	return nil
}

type rawMessage struct {
	messageID           string
	subject             sql.NullString
	fromDisplayName     sql.NullString
	fromAddress         sql.NullString
	senderDisplayName   sql.NullString
	senderAddress       sql.NullString
	receivedSeconds     int64
	receivedNanoseconds int64
	isRead              bool
	flagStatus          sql.NullString
	preview             sql.NullString
	hasAttachments      sql.NullInt64
	importance          sql.NullString

	inferenceClassification sql.NullString
	categoriesJSON          sql.NullString
	isDraft                 sql.NullInt64
}

type rowScanner interface {
	Scan(dest ...any) error
}

func scanRawMessage(scanner rowScanner) (rawMessage, error) {
	var raw rawMessage
	err := scanner.Scan(
		&raw.messageID,
		&raw.subject,
		&raw.fromDisplayName,
		&raw.fromAddress,
		&raw.senderDisplayName,
		&raw.senderAddress,
		&raw.receivedSeconds,
		&raw.receivedNanoseconds,
		&raw.isRead,
		&raw.flagStatus,
		&raw.preview,
		&raw.hasAttachments,
		&raw.importance,
		&raw.inferenceClassification,
		&raw.categoriesJSON,
		&raw.isDraft,
	)
	if err != nil {
		return rawMessage{}, err
	}
	return raw, nil
}

func scanRawMessageWithBody(row *sql.Row) (rawMessage, sql.NullString, sql.NullString, error) {
	var raw rawMessage
	var bodyType sql.NullString
	var bodyContent sql.NullString
	err := row.Scan(
		&raw.messageID,
		&raw.subject,
		&raw.fromDisplayName,
		&raw.fromAddress,
		&raw.senderDisplayName,
		&raw.senderAddress,
		&raw.receivedSeconds,
		&raw.receivedNanoseconds,
		&raw.isRead,
		&raw.flagStatus,
		&raw.preview,
		&raw.hasAttachments,
		&raw.importance,
		&raw.inferenceClassification,
		&raw.categoriesJSON,
		&raw.isDraft,
		&bodyType,
		&bodyContent,
	)
	if err != nil {
		return rawMessage{}, sql.NullString{}, sql.NullString{}, err
	}
	return raw, bodyType, bodyContent, nil
}

func decodeMessage(folder domainmail.FolderReference, raw rawMessage) (domainmail.Message, error) {
	msgID, err := domainshared.NewMessageID(raw.messageID)
	if err != nil {
		return domainmail.Message{}, fmt.Errorf("invalid cached message id: %w", appshared.ErrCacheInvalidData)
	}
	receivedAt, err := store.TimeFromParts(raw.receivedSeconds, raw.receivedNanoseconds)
	if err != nil {
		return domainmail.Message{}, mapStorageError("decode message timestamp", err)
	}
	from, err := decodeMailbox(raw.fromDisplayName, raw.fromAddress)
	if err != nil {
		return domainmail.Message{}, err
	}
	sender, err := decodeMailbox(raw.senderDisplayName, raw.senderAddress)
	if err != nil {
		return domainmail.Message{}, err
	}
	flagStatus, err := decodeFollowUpFlagStatus(raw.flagStatus)
	if err != nil {
		return domainmail.Message{}, err
	}

	previewOpt := domainshared.None[domainmail.Preview]()
	if raw.preview.Valid {
		if normalized, ok := domainmail.PreviewFromUntrusted(raw.preview.String); ok {
			previewOpt = domainshared.Some(normalized)
		}
	}

	hasAttachments, err := decodeHasAttachments(raw.hasAttachments)
	if err != nil {
		return domainmail.Message{}, err
	}

	importance, err := decodeImportance(raw.importance)
	if err != nil {
		return domainmail.Message{}, err
	}

	classification, err := decodeInferenceClassification(raw.inferenceClassification)
	if err != nil {
		return domainmail.Message{}, err
	}

	categories, err := decodeCategories(raw.categoriesJSON)
	if err != nil {
		return domainmail.Message{}, err
	}

	isDraft, err := decodeNullableBool(raw.isDraft)
	if err != nil {
		return domainmail.Message{}, err
	}

	metadata := domainmail.NewMessageMetadata(
		domainmail.NewMessageOrigin(from, sender),
		receivedAt,
		readStateFromBool(raw.isRead),
	).
		WithSubject(optionFromNullString(raw.subject)).
		WithFollowUpFlagStatus(flagStatus).
		WithPreview(previewOpt).
		WithHasAttachments(hasAttachments).
		WithImportance(importance).
		WithIsDraft(isDraft).
		WithInferenceClassification(classification).
		WithCategories(categories)

	return domainmail.NewMessage(folder, msgID, metadata), nil
}

// decodeHasAttachments reads the nullable attachment flag. NULL is unknown. The
// column's CHECK allows only 0 and 1, so another value means a damaged cache.
func decodeHasAttachments(col sql.NullInt64) (domainshared.Option[bool], error) {
	return decodeNullableBool(col)
}

// decodeNullableBool reads a nullable 0 or 1 column. NULL is unknown. The
// column's CHECK allows only 0 and 1, so another value means a damaged cache.
func decodeNullableBool(col sql.NullInt64) (domainshared.Option[bool], error) {
	if !col.Valid {
		return domainshared.None[bool](), nil
	}
	switch col.Int64 {
	case 0:
		return domainshared.Some(false), nil
	case 1:
		return domainshared.Some(true), nil
	default:
		return domainshared.None[bool](), appshared.ErrCacheInvalidData
	}
}

// decodeImportance reads the nullable importance. NULL is unknown. The column's
// CHECK allows only the three level names, so another value means a damaged cache.
func decodeImportance(col sql.NullString) (domainshared.Option[domainmail.Importance], error) {
	if !col.Valid {
		return domainshared.None[domainmail.Importance](), nil
	}
	switch col.String {
	case "low":
		return domainshared.Some(domainmail.ImportanceLow), nil
	case "normal":
		return domainshared.Some(domainmail.ImportanceNormal), nil
	case "high":
		return domainshared.Some(domainmail.ImportanceHigh), nil
	default:
		return domainshared.None[domainmail.Importance](), appshared.ErrCacheInvalidData
	}
}

// decodeInferenceClassification reads the nullable Focused or Other value. NULL
// is unknown. The column's CHECK allows only the two names, so another value
// means a damaged cache.
func decodeInferenceClassification(col sql.NullString) (domainshared.Option[domainmail.InferenceClassification], error) {
	if !col.Valid {
		return domainshared.None[domainmail.InferenceClassification](), nil
	}
	switch col.String {
	case "focused":
		return domainshared.Some(domainmail.InferenceClassificationFocused), nil
	case "other":
		return domainshared.Some(domainmail.InferenceClassificationOther), nil
	default:
		return domainshared.None[domainmail.InferenceClassification](), appshared.ErrCacheInvalidData
	}
}

func inferenceClassificationName(classification domainmail.InferenceClassification) (string, bool) {
	switch classification {
	case domainmail.InferenceClassificationFocused:
		return "focused", true
	case domainmail.InferenceClassificationOther:
		return "other", true
	default:
		return "", false
	}
}

func importanceName(importance domainmail.Importance) (string, bool) {
	switch importance {
	case domainmail.ImportanceLow:
		return "low", true
	case domainmail.ImportanceNormal:
		return "normal", true
	case domainmail.ImportanceHigh:
		return "high", true
	default:
		return "", false
	}
}

func decodeMailbox(displayName, address sql.NullString) (domainshared.Option[domainmail.Mailbox], error) {
	if !address.Valid {
		if displayName.Valid {
			return domainshared.None[domainmail.Mailbox](), appshared.ErrCacheInvalidData
		}
		return domainshared.None[domainmail.Mailbox](), nil
	}
	mailbox, err := domainmail.NewMailbox(address.String, optionFromNullString(displayName))
	if err != nil {
		return domainshared.None[domainmail.Mailbox](), appshared.ErrCacheInvalidData
	}
	return domainshared.Some(mailbox), nil
}

func decodeFollowUpFlagStatus(raw sql.NullString) (domainshared.Option[domainmail.FollowUpFlagStatus], error) {
	if !raw.Valid {
		return domainshared.None[domainmail.FollowUpFlagStatus](), nil
	}
	switch raw.String {
	case "not_flagged":
		return domainshared.Some(domainmail.FollowUpNotFlagged), nil
	case "flagged":
		return domainshared.Some(domainmail.FollowUpFlagged), nil
	case "complete":
		return domainshared.Some(domainmail.FollowUpComplete), nil
	default:
		return domainshared.None[domainmail.FollowUpFlagStatus](), appshared.ErrCacheInvalidData
	}
}

func decodeMessageBody(bodyType, bodyContent sql.NullString) (domainshared.Option[domainmail.MessageBody], error) {
	if !bodyType.Valid && !bodyContent.Valid {
		return domainshared.None[domainmail.MessageBody](), nil
	}
	if !bodyType.Valid || !bodyContent.Valid {
		return domainshared.None[domainmail.MessageBody](), appshared.ErrCacheInvalidData
	}
	switch bodyType.String {
	case "html":
		return domainshared.Some(domainmail.NewMessageBody(domainmail.BodyTypeHTML, bodyContent.String)), nil
	case "text":
		return domainshared.Some(domainmail.NewMessageBody(domainmail.BodyTypeText, bodyContent.String)), nil
	default:
		return domainshared.None[domainmail.MessageBody](), appshared.ErrCacheInvalidData
	}
}

func optionFromNullString(ns sql.NullString) domainshared.Option[string] {
	if !ns.Valid {
		return domainshared.None[string]()
	}
	return domainshared.Some(ns.String)
}

func nullStringFromOption(opt domainshared.Option[string]) sql.NullString {
	if val, ok := opt.Get(); ok {
		return sql.NullString{String: val, Valid: true}
	}
	return sql.NullString{}
}

func readStateFromBool(isRead bool) domainmail.ReadState {
	if isRead {
		return domainmail.ReadStateRead
	}
	return domainmail.ReadStateUnread
}

func boolFromReadState(state domainmail.ReadState) (bool, bool) {
	switch state {
	case domainmail.ReadStateRead:
		return true, true
	case domainmail.ReadStateUnread:
		return false, true
	default:
		return false, false
	}
}

func followUpFlagStatusName(status domainmail.FollowUpFlagStatus) (string, bool) {
	switch status {
	case domainmail.FollowUpNotFlagged:
		return "not_flagged", true
	case domainmail.FollowUpFlagged:
		return "flagged", true
	case domainmail.FollowUpComplete:
		return "complete", true
	default:
		return "", false
	}
}

func bodyTypeName(bodyType domainmail.BodyType) (string, bool) {
	switch bodyType {
	case domainmail.BodyTypeHTML:
		return "html", true
	case domainmail.BodyTypeText:
		return "text", true
	default:
		return "", false
	}
}
