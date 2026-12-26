package mail

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"

	appshared "einfach-mail/internal/application/shared"
	domainmail "einfach-mail/internal/domain/mail"
	domainshared "einfach-mail/internal/domain/shared"
)

var recoveryKindNames = map[domainmail.RecoveryKind]string{
	domainmail.RecoveryNewMessage: "new_message",
	domainmail.RecoveryReply:      "reply",
	domainmail.RecoveryReplyAll:   "reply_all",
	domainmail.RecoveryForward:    "forward",
}

// LoadComposerRecovery returns the account's kept message. The row is untrusted
// cache content: one that no longer parses is ErrCacheInvalidData and never
// reaches the composer.
func (c *Cache) LoadComposerRecovery(
	ctx context.Context,
	accountID domainshared.AccountID,
) (domainmail.ComposerRecovery, bool, error) {
	if err := c.checkAccount(accountID); err != nil {
		return domainmail.ComposerRecovery{}, false, err
	}
	db, err := c.db()
	if err != nil {
		return domainmail.ComposerRecovery{}, false, err
	}
	var (
		kind, filesJSON                    string
		folderID, messageID, sourceSubject sql.NullString
		input                              domainmail.ComposerRecoveryInput
		plainOnly                          int
	)
	err = db.QueryRowContext(ctx,
		`SELECT kind, source_folder_id, source_message_id, source_subject, to_text, cc_text, bcc_text,
			subject, body, plain_only, from_address, files_json
		 FROM mail_composer_recovery WHERE account_id = ?1`,
		accountID.Value(),
	).Scan(&kind, &folderID, &messageID, &sourceSubject, &input.To, &input.Cc, &input.Bcc,
		&input.Subject, &input.Body, &plainOnly, &input.From, &filesJSON)
	if errors.Is(err, sql.ErrNoRows) {
		return domainmail.ComposerRecovery{}, false, nil
	}
	if err != nil {
		return domainmail.ComposerRecovery{}, false, mapStorageError("load composer recovery", err)
	}
	input.PlainOnly = plainOnly == 1
	recovery, err := parseComposerRecoveryRow(accountID, kind, folderID, messageID, sourceSubject, filesJSON, input)
	if err != nil {
		return domainmail.ComposerRecovery{}, false, fmt.Errorf("stored composer recovery is invalid: %w", appshared.ErrCacheInvalidData)
	}
	return recovery, true, nil
}

func parseComposerRecoveryRow(
	accountID domainshared.AccountID,
	kind string,
	folderID, messageID, sourceSubject sql.NullString,
	filesJSON string,
	input domainmail.ComposerRecoveryInput,
) (domainmail.ComposerRecovery, error) {
	for k, name := range recoveryKindNames {
		if name == kind {
			input.Kind = k
		}
	}
	if folderID.Valid && messageID.Valid {
		folder, err := domainshared.NewFolderID(folderID.String)
		if err != nil {
			return domainmail.ComposerRecovery{}, err
		}
		message, err := domainshared.NewMessageID(messageID.String)
		if err != nil {
			return domainmail.ComposerRecovery{}, err
		}
		input.Source = domainshared.Some(domainmail.NewReplySource(domainmail.NewFolderReference(accountID, folder), message))
	}
	if sourceSubject.Valid {
		input.SourceSubject = domainshared.Some(sourceSubject.String)
	}
	if err := json.Unmarshal([]byte(filesJSON), &input.Files); err != nil {
		return domainmail.ComposerRecovery{}, err
	}
	return domainmail.NewComposerRecovery(input)
}

// SaveComposerRecovery replaces the account's kept message.
func (c *Cache) SaveComposerRecovery(
	ctx context.Context,
	accountID domainshared.AccountID,
	recovery domainmail.ComposerRecovery,
) error {
	if err := c.checkAccount(accountID); err != nil {
		return err
	}
	input := recovery.Input()
	if input.Source.IsSome() {
		if source, _ := input.Source.Get(); source.AccountID() != accountID {
			return appshared.ErrCacheAccountMismatch
		}
	}
	files, err := json.Marshal(input.Files)
	if err != nil {
		return fmt.Errorf("encode composer recovery files: %w", appshared.ErrCacheInvalidData)
	}
	var folderID, messageID, sourceSubject sql.NullString
	if subject, ok := input.SourceSubject.Get(); ok {
		sourceSubject = sql.NullString{String: subject, Valid: true}
	}
	if source, ok := input.Source.Get(); ok {
		folderID = sql.NullString{String: source.Folder().FolderID().Value(), Valid: true}
		messageID = sql.NullString{String: source.MessageID().Value(), Valid: true}
	}
	db, err := c.db()
	if err != nil {
		return err
	}
	if _, err := db.ExecContext(ctx,
		`INSERT INTO mail_composer_recovery (
			account_id, kind, source_folder_id, source_message_id, source_subject, to_text, cc_text, bcc_text,
			subject, body, plain_only, from_address, files_json
		) VALUES (?1, ?2, ?3, ?4, ?5, ?6, ?7, ?8, ?9, ?10, ?11, ?12, ?13)
		ON CONFLICT (account_id) DO UPDATE SET
			kind = excluded.kind,
			source_folder_id = excluded.source_folder_id,
			source_message_id = excluded.source_message_id,
			source_subject = excluded.source_subject,
			to_text = excluded.to_text,
			cc_text = excluded.cc_text,
			bcc_text = excluded.bcc_text,
			subject = excluded.subject,
			body = excluded.body,
			plain_only = excluded.plain_only,
			from_address = excluded.from_address,
			files_json = excluded.files_json`,
		accountID.Value(), recoveryKindNames[input.Kind], folderID, messageID, sourceSubject,
		input.To, input.Cc, input.Bcc, input.Subject, input.Body, boolToInt(input.PlainOnly), input.From, string(files),
	); err != nil {
		return mapStorageError("save composer recovery", err)
	}
	return nil
}

// ClearComposerRecovery removes the account's kept message. None is not an
// error.
func (c *Cache) ClearComposerRecovery(ctx context.Context, accountID domainshared.AccountID) error {
	if err := c.checkAccount(accountID); err != nil {
		return err
	}
	db, err := c.db()
	if err != nil {
		return err
	}
	if _, err := db.ExecContext(ctx, `DELETE FROM mail_composer_recovery WHERE account_id = ?1`, accountID.Value()); err != nil {
		return mapStorageError("clear composer recovery", err)
	}
	return nil
}
