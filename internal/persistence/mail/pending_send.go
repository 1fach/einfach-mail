package mail

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"slices"

	appmail "einfach-mail/internal/application/mail"
	appshared "einfach-mail/internal/application/shared"
	domainmail "einfach-mail/internal/domain/mail"
	domainshared "einfach-mail/internal/domain/shared"
	"einfach-mail/internal/persistence/store"
)

type storedPendingSend struct {
	accountID          string
	operationID        string
	targetKind         string
	recipient          sql.NullString
	recipientsJSON     sql.NullString
	subject            sql.NullString
	sourceFolderID     sql.NullString
	sourceMessageID    sql.NullString
	phase              string
	draftID            sql.NullString
	createdSeconds     int64
	createdNanoseconds int64
}

// LoadPendingSend returns the account's unresolved, body-free send marker.
func (c *Cache) LoadPendingSend(
	ctx context.Context,
	accountID domainshared.AccountID,
) (domainmail.PendingSend, bool, error) {
	if err := c.checkAccount(accountID); err != nil {
		return domainmail.PendingSend{}, false, err
	}
	db, err := c.db()
	if err != nil {
		return domainmail.PendingSend{}, false, err
	}
	return readPendingSend(ctx, db, accountID.Value())
}

// StagePendingSend durably stores a send marker before dispatch.
func (c *Cache) StagePendingSend(ctx context.Context, pending domainmail.PendingSend) error {
	if err := c.checkAccount(pending.AccountID()); err != nil {
		return err
	}
	matches, err := c.accountDB.Identity().MatchesPath(c.accountDB.Paths().DatabasePath)
	if err != nil || !matches {
		return appshared.ErrCacheUnavailable
	}
	stored, err := encodePendingSend(pending)
	if err != nil {
		return err
	}
	db, err := c.db()
	if err != nil {
		return err
	}

	res, err := db.ExecContext(
		ctx,
		`INSERT OR IGNORE INTO mail_pending_send (
			account_id, operation_id, target_kind, recipient, recipients_json, subject,
			source_folder_id, source_message_id, phase, draft_id,
			created_seconds, created_nanoseconds
		) VALUES (?1, ?2, ?3, ?4, ?5, ?6, ?7, ?8, ?9, ?10, ?11, ?12)`,
		stored.accountID,
		stored.operationID,
		stored.targetKind,
		stored.recipient,
		stored.recipientsJSON,
		stored.subject,
		stored.sourceFolderID,
		stored.sourceMessageID,
		stored.phase,
		stored.draftID,
		stored.createdSeconds,
		stored.createdNanoseconds,
	)
	if err != nil {
		return mapStorageError("stage pending mail send", err)
	}
	affected, err := res.RowsAffected()
	if err != nil {
		return mapStorageError("inspect staged pending send rows", err)
	}
	if affected == 0 {
		return appmail.ErrSendAlreadyPending
	}
	return nil
}

// AdvancePendingSend atomically transitions a pending send from expected to next.
func (c *Cache) AdvancePendingSend(ctx context.Context, expected, next domainmail.PendingSend) error {
	if err := c.checkAccount(expected.AccountID()); err != nil {
		return err
	}
	if err := c.checkAccount(next.AccountID()); err != nil {
		return err
	}
	tr, err := validatePhaseUpdate(expected, next)
	if err != nil {
		return err
	}

	return c.withTx(ctx, func(tx *sql.Tx) error {
		current, found, err := readPendingSend(ctx, tx, expected.AccountID().Value())
		if err != nil {
			return err
		}
		if !found {
			return appmail.ErrPendingSendNotFound
		}
		if !pendingSendsEqual(current, expected) {
			return appmail.ErrPendingSendMismatch
		}
		res, err := tx.ExecContext(
			ctx,
			`UPDATE mail_pending_send SET phase = ?1, draft_id = ?2
			 WHERE account_id = ?3 AND operation_id = ?4 AND phase = ?5 AND draft_id IS ?6`,
			tr.nextPhase,
			tr.nextDraft,
			expected.AccountID().Value(),
			expected.OperationID().UUID().String(),
			tr.prevPhase,
			tr.prevDraft,
		)
		if err != nil {
			return mapStorageError("advance pending send", err)
		}
		affected, err := res.RowsAffected()
		if err != nil {
			return mapStorageError("inspect advanced pending send rows", err)
		}
		if affected == 0 {
			return appmail.ErrPendingSendMismatch
		}
		return nil
	})
}

// ClearPendingSend removes the pending send marker matching operationID.
func (c *Cache) ClearPendingSend(
	ctx context.Context,
	accountID domainshared.AccountID,
	operationID domainmail.SendOperationID,
) error {
	if err := c.checkAccount(accountID); err != nil {
		return err
	}
	targetOp := operationID.UUID().String()

	return c.withTx(ctx, func(tx *sql.Tx) error {
		var existingOp string
		err := tx.QueryRowContext(
			ctx,
			`SELECT operation_id FROM mail_pending_send WHERE account_id = ?1`,
			accountID.Value(),
		).Scan(&existingOp)
		if errors.Is(err, sql.ErrNoRows) {
			return appmail.ErrPendingSendNotFound
		}
		if err != nil {
			return mapStorageError("read pending send operation id", err)
		}
		if existingOp != targetOp {
			return appmail.ErrPendingSendMismatch
		}
		if _, err := tx.ExecContext(
			ctx,
			`DELETE FROM mail_pending_send WHERE account_id = ?1 AND operation_id = ?2`,
			accountID.Value(),
			targetOp,
		); err != nil {
			return mapStorageError("delete pending send", err)
		}
		return nil
	})
}

func readPendingSend(
	ctx context.Context,
	exec sqlExecutor,
	accountID string,
) (domainmail.PendingSend, bool, error) {
	var raw storedPendingSend
	err := exec.QueryRowContext(
		ctx,
		`SELECT account_id, operation_id, target_kind, recipient, recipients_json, subject,
		        source_folder_id, source_message_id, phase, draft_id,
		        created_seconds, created_nanoseconds
		 FROM mail_pending_send WHERE account_id = ?1`,
		accountID,
	).Scan(
		&raw.accountID,
		&raw.operationID,
		&raw.targetKind,
		&raw.recipient,
		&raw.recipientsJSON,
		&raw.subject,
		&raw.sourceFolderID,
		&raw.sourceMessageID,
		&raw.phase,
		&raw.draftID,
		&raw.createdSeconds,
		&raw.createdNanoseconds,
	)
	if errors.Is(err, sql.ErrNoRows) {
		return domainmail.PendingSend{}, false, nil
	}
	if err != nil {
		return domainmail.PendingSend{}, false, mapStorageError("read pending send", err)
	}
	pending, err := decodePendingSend(raw)
	if err != nil {
		return domainmail.PendingSend{}, false, err
	}
	return pending, true, nil
}

func encodePendingSend(pending domainmail.PendingSend) (storedPendingSend, error) {
	createdSec, createdNano := store.TimeToParts(pending.CreatedAt())
	phase, draftID, err := encodeSendPhase(pending.Phase())
	if err != nil {
		return storedPendingSend{}, err
	}
	stored := storedPendingSend{
		accountID:          pending.AccountID().Value(),
		operationID:        pending.OperationID().UUID().String(),
		phase:              phase,
		draftID:            draftID,
		createdSeconds:     createdSec,
		createdNanoseconds: createdNano,
	}

	target := pending.Target()
	switch target.Kind() {
	case domainmail.SendTargetNewMessage:
		recipient, ok := target.Recipient().Get()
		subject, hasSubj := target.Subject().Get()
		if !ok || !hasSubj {
			return storedPendingSend{}, appshared.ErrCacheInvalidData
		}
		stored.targetKind = "new_message"
		stored.recipient = sql.NullString{String: recipient.Value(), Valid: true}
		stored.subject = sql.NullString{String: subject, Valid: true}
	case domainmail.SendTargetReply:
		source, ok := target.ReplySource().Get()
		if !ok {
			return storedPendingSend{}, appshared.ErrCacheInvalidData
		}
		stored.targetKind = "reply"
		stored.subject = nullStringFromOption(target.Subject())
		stored.sourceFolderID = sql.NullString{String: source.Folder().FolderID().Value(), Valid: true}
		stored.sourceMessageID = sql.NullString{String: source.MessageID().Value(), Valid: true}
	case domainmail.SendTargetReplyAll:
		source, ok := target.ReplySource().Get()
		if !ok {
			return storedPendingSend{}, appshared.ErrCacheInvalidData
		}
		stored.targetKind = "reply_all"
		stored.subject = nullStringFromOption(target.Subject())
		stored.sourceFolderID = sql.NullString{String: source.Folder().FolderID().Value(), Valid: true}
		stored.sourceMessageID = sql.NullString{String: source.MessageID().Value(), Valid: true}
	case domainmail.SendTargetForward:
		source, ok := target.ReplySource().Get()
		recipients := target.Recipients()
		if !ok || len(recipients) == 0 {
			return storedPendingSend{}, appshared.ErrCacheInvalidData
		}
		encoded, err := encodeRecipientsJSON(recipients)
		if err != nil {
			return storedPendingSend{}, err
		}
		stored.targetKind = "forward"
		stored.recipientsJSON = sql.NullString{String: encoded, Valid: true}
		stored.subject = nullStringFromOption(target.Subject())
		stored.sourceFolderID = sql.NullString{String: source.Folder().FolderID().Value(), Valid: true}
		stored.sourceMessageID = sql.NullString{String: source.MessageID().Value(), Valid: true}
	case domainmail.SendTargetSavedDraft:
		recipients := target.Recipients()
		if len(recipients) == 0 {
			return storedPendingSend{}, appshared.ErrCacheInvalidData
		}
		encoded, err := encodeRecipientsJSON(recipients)
		if err != nil {
			return storedPendingSend{}, err
		}
		stored.targetKind = "saved_draft"
		stored.recipientsJSON = sql.NullString{String: encoded, Valid: true}
		stored.subject = nullStringFromOption(target.Subject())
	default:
		return storedPendingSend{}, appshared.ErrCacheInvalidData
	}
	return stored, nil
}

func encodeRecipientsJSON(recipients []domainmail.Recipient) (string, error) {
	values := make([]string, 0, len(recipients))
	for _, r := range recipients {
		values = append(values, r.Value())
	}
	encoded, err := json.Marshal(values)
	if err != nil {
		return "", fmt.Errorf("marshal recipients: %w", appshared.ErrCacheInvalidData)
	}
	return string(encoded), nil
}

func decodePendingSend(raw storedPendingSend) (domainmail.PendingSend, error) {
	accountID, err := domainshared.NewAccountID(raw.accountID)
	if err != nil {
		return domainmail.PendingSend{}, appshared.ErrCacheInvalidData
	}
	opUUID, err := domainshared.ParseUUID(raw.operationID)
	if err != nil {
		return domainmail.PendingSend{}, appshared.ErrCacheInvalidData
	}
	createdAt, err := store.TimeFromParts(raw.createdSeconds, raw.createdNanoseconds)
	if err != nil {
		return domainmail.PendingSend{}, mapStorageError("decode pending send timestamp", err)
	}
	attempt := domainmail.SendAttempt{
		OperationID: domainmail.SendOperationIDFromUUID(opUUID),
		CreatedAt:   createdAt,
	}

	pending, err := decodePendingTarget(raw, accountID, attempt)
	if err != nil {
		return domainmail.PendingSend{}, err
	}
	phase, err := decodeSendPhase(raw.phase, raw.draftID)
	if err != nil {
		return domainmail.PendingSend{}, err
	}
	recovered, err := pending.WithRecoveredPhase(phase)
	if err != nil {
		return domainmail.PendingSend{}, appshared.ErrCacheInvalidData
	}
	return recovered, nil
}

func decodePendingTarget(
	raw storedPendingSend,
	accountID domainshared.AccountID,
	attempt domainmail.SendAttempt,
) (domainmail.PendingSend, error) {
	switch raw.targetKind {
	case "new_message":
		if raw.recipientsJSON.Valid || raw.sourceFolderID.Valid || raw.sourceMessageID.Valid ||
			!raw.recipient.Valid || !raw.subject.Valid {
			return domainmail.PendingSend{}, appshared.ErrCacheInvalidData
		}
		recipient, err := domainmail.ParseRecipient(raw.recipient.String)
		if err != nil {
			return domainmail.PendingSend{}, appshared.ErrCacheInvalidData
		}
		subject, err := domainmail.ParseSubject(raw.subject.String)
		if err != nil {
			return domainmail.PendingSend{}, appshared.ErrCacheInvalidData
		}
		return domainmail.NewPendingNewMessage(accountID, attempt, recipient, subject), nil

	case "reply":
		if raw.recipientsJSON.Valid {
			return domainmail.PendingSend{}, appshared.ErrCacheInvalidData
		}
		source, err := decodeReplySource(raw, accountID)
		if err != nil {
			return domainmail.PendingSend{}, err
		}
		return domainmail.NewPendingReply(source, attempt, optionFromNullString(raw.subject)), nil

	case "reply_all":
		if raw.recipientsJSON.Valid {
			return domainmail.PendingSend{}, appshared.ErrCacheInvalidData
		}
		source, err := decodeReplySource(raw, accountID)
		if err != nil {
			return domainmail.PendingSend{}, err
		}
		return domainmail.NewPendingReplyAll(source, attempt, optionFromNullString(raw.subject)), nil

	case "forward":
		recipients, err := decodeForwardRecipients(raw)
		if err != nil {
			return domainmail.PendingSend{}, err
		}
		source, err := decodeReplySource(raw, accountID)
		if err != nil {
			return domainmail.PendingSend{}, err
		}
		return domainmail.NewPendingForward(source, recipients, attempt, optionFromNullString(raw.subject)), nil

	case "saved_draft":
		if raw.recipient.Valid || raw.sourceFolderID.Valid || raw.sourceMessageID.Valid || !raw.draftID.Valid {
			return domainmail.PendingSend{}, appshared.ErrCacheInvalidData
		}
		recipients, err := decodeRecipientList(raw)
		if err != nil {
			return domainmail.PendingSend{}, err
		}
		draftID, err := domainshared.NewMessageID(raw.draftID.String)
		if err != nil {
			return domainmail.PendingSend{}, appshared.ErrCacheInvalidData
		}
		pending, err := domainmail.NewPendingSavedDraft(accountID, draftID, attempt, recipients, optionFromNullString(raw.subject))
		if err != nil {
			return domainmail.PendingSend{}, appshared.ErrCacheInvalidData
		}
		return pending, nil

	default:
		return domainmail.PendingSend{}, appshared.ErrCacheInvalidData
	}
}

func decodeReplySource(raw storedPendingSend, accountID domainshared.AccountID) (domainmail.ReplySource, error) {
	if raw.recipient.Valid || !raw.sourceFolderID.Valid || !raw.sourceMessageID.Valid {
		return domainmail.ReplySource{}, appshared.ErrCacheInvalidData
	}
	folderID, err := domainshared.NewFolderID(raw.sourceFolderID.String)
	if err != nil {
		return domainmail.ReplySource{}, appshared.ErrCacheInvalidData
	}
	msgID, err := domainshared.NewMessageID(raw.sourceMessageID.String)
	if err != nil {
		return domainmail.ReplySource{}, appshared.ErrCacheInvalidData
	}
	return domainmail.NewReplySource(domainmail.NewFolderReference(accountID, folderID), msgID), nil
}

func decodeForwardRecipients(raw storedPendingSend) (domainmail.Recipients, error) {
	parsed, err := decodeRecipientList(raw)
	if err != nil {
		return domainmail.Recipients{}, err
	}
	recipients, err := domainmail.NewRecipients(parsed)
	if err != nil {
		return domainmail.Recipients{}, appshared.ErrCacheInvalidData
	}
	return recipients, nil
}

// decodeRecipientList re-parses the JSON address list of a forward or a saved
// draft. The cache is untrusted, so every address is validated again.
func decodeRecipientList(raw storedPendingSend) ([]domainmail.Recipient, error) {
	if raw.recipient.Valid || !raw.recipientsJSON.Valid {
		return nil, appshared.ErrCacheInvalidData
	}
	var values []string
	if err := json.Unmarshal([]byte(raw.recipientsJSON.String), &values); err != nil {
		return nil, appshared.ErrCacheInvalidData
	}
	parsed := make([]domainmail.Recipient, 0, len(values))
	for _, value := range values {
		recipient, err := domainmail.ParseRecipient(value)
		if err != nil {
			return nil, appshared.ErrCacheInvalidData
		}
		parsed = append(parsed, recipient)
	}
	return parsed, nil
}

func encodeSendPhase(phase domainmail.SendPhase) (string, sql.NullString, error) {
	switch phase.Kind() {
	case domainmail.PhaseSingleRequestMayHaveDispatched:
		return "single_request_may_have_dispatched", sql.NullString{}, nil
	case domainmail.PhaseCreateMayHaveDispatched:
		return "create_may_have_dispatched", sql.NullString{}, nil
	case domainmail.PhaseDraftReady:
		draftID, ok := phase.DraftID().Get()
		if !ok {
			return "", sql.NullString{}, appshared.ErrCacheInvalidData
		}
		return "draft_ready", sql.NullString{String: draftID.Value(), Valid: true}, nil
	case domainmail.PhaseSendMayHaveDispatched:
		draftID, ok := phase.DraftID().Get()
		if !ok {
			return "", sql.NullString{}, appshared.ErrCacheInvalidData
		}
		return "send_may_have_dispatched", sql.NullString{String: draftID.Value(), Valid: true}, nil
	default:
		return "", sql.NullString{}, appshared.ErrCacheInvalidData
	}
}

func decodeSendPhase(phase string, draftID sql.NullString) (domainmail.SendPhase, error) {
	switch {
	case phase == "single_request_may_have_dispatched" && !draftID.Valid:
		return domainmail.SingleRequestMayHaveDispatched(), nil
	case phase == "create_may_have_dispatched" && !draftID.Valid:
		return domainmail.CreateMayHaveDispatched(), nil
	case phase == "draft_ready" && draftID.Valid:
		id, err := domainshared.NewMessageID(draftID.String)
		if err != nil {
			return domainmail.SendPhase{}, appshared.ErrCacheInvalidData
		}
		return domainmail.DraftReady(id), nil
	case phase == "send_may_have_dispatched" && draftID.Valid:
		id, err := domainshared.NewMessageID(draftID.String)
		if err != nil {
			return domainmail.SendPhase{}, appshared.ErrCacheInvalidData
		}
		return domainmail.SendMayHaveDispatched(id), nil
	default:
		return domainmail.SendPhase{}, appshared.ErrCacheInvalidData
	}
}

type phaseTransition struct {
	prevPhase string
	prevDraft sql.NullString
	nextPhase string
	nextDraft sql.NullString
}

func validatePhaseUpdate(expected, next domainmail.PendingSend) (phaseTransition, error) {
	if expected.AccountID() != next.AccountID() ||
		expected.OperationID() != next.OperationID() ||
		!sendTargetsEqual(expected.Target(), next.Target()) ||
		!expected.CreatedAt().Equal(next.CreatedAt()) ||
		!validPhaseTransition(expected.Phase(), next.Phase()) {
		return phaseTransition{}, appshared.ErrCacheInvalidData
	}
	prevPhase, prevDraft, err := encodeSendPhase(expected.Phase())
	if err != nil {
		return phaseTransition{}, err
	}
	nextPhase, nextDraft, err := encodeSendPhase(next.Phase())
	if err != nil {
		return phaseTransition{}, err
	}
	return phaseTransition{
		prevPhase: prevPhase,
		prevDraft: prevDraft,
		nextPhase: nextPhase,
		nextDraft: nextDraft,
	}, nil
}

func validPhaseTransition(previous, next domainmail.SendPhase) bool {
	switch previous.Kind() {
	case domainmail.PhaseCreateMayHaveDispatched:
		return next.Kind() == domainmail.PhaseDraftReady
	case domainmail.PhaseDraftReady:
		return next.Kind() == domainmail.PhaseSendMayHaveDispatched && previous.DraftID() == next.DraftID()
	case domainmail.PhaseSendMayHaveDispatched:
		return next.Kind() == domainmail.PhaseDraftReady && previous.DraftID() == next.DraftID()
	default:
		return false
	}
}

func pendingSendsEqual(a, b domainmail.PendingSend) bool {
	return a.AccountID() == b.AccountID() &&
		a.OperationID() == b.OperationID() &&
		sendTargetsEqual(a.Target(), b.Target()) &&
		a.Phase() == b.Phase() &&
		a.CreatedAt().Equal(b.CreatedAt())
}

func sendTargetsEqual(a, b domainmail.SendTarget) bool {
	return a.Kind() == b.Kind() &&
		a.Subject() == b.Subject() &&
		a.ReplySource() == b.ReplySource() &&
		slices.Equal(a.Recipients(), b.Recipients())
}
