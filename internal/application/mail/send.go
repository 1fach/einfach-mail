package mail

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"strings"
	"time"

	appshared "einfach-mail/internal/application/shared"
	domainaccount "einfach-mail/internal/domain/account"
	domainmail "einfach-mail/internal/domain/mail"
	domainshared "einfach-mail/internal/domain/shared"
)

// SendOutcomeKind covers the results the provider did not definitively reject.
type SendOutcomeKind int

const (
	SendAccepted SendOutcomeKind = iota + 1
	// SendAcceptedNeedsResolution means the provider accepted the message but its
	// marker could not be cleared, and the user must resolve it.
	SendAcceptedNeedsResolution
	// SendOutcomeUnknown means the message may have been sent. Its marker
	// stays and the send is never retried automatically.
	SendOutcomeUnknown
	// SendDraftNotSent means a reply-all or forward draft was saved but a step
	// before the send stopped, so it was not sent. SendOutcome.Step names the
	// step. Its draft-ready marker stays and nothing is retried.
	SendDraftNotSent
)

// DraftStep names what finishing a created draft was doing when it stopped.
type DraftStep int

const (
	// DraftStepRecipients is confirming the shown reply-all recipients.
	DraftStepRecipients DraftStep = iota + 1
	// DraftStepFiles is uploading the user's files.
	DraftStepFiles
)

// draftStepError tells sendCreatedDraft which step of prepareDraft failed.
type draftStepError struct {
	step DraftStep
	err  error
}

func (e *draftStepError) Error() string { return e.err.Error() }
func (e *draftStepError) Unwrap() error { return e.err }

type SendOutcome struct {
	Kind SendOutcomeKind
	// Pending is the marker that still needs resolution. It is the zero value
	// for SendAccepted.
	Pending domainmail.PendingSend
	// Step is the step that stopped a SendDraftNotSent. It is zero otherwise.
	Step DraftStep
}

func (w *MailWorkflow) LoadPendingSend(ctx context.Context) (domainmail.PendingSend, bool, error) {
	pending, found, err := w.cache.LoadPendingSend(ctx, w.accountID)
	if err != nil {
		return domainmail.PendingSend{}, false, fmt.Errorf("load pending send: %w", err)
	}
	return pending, found, nil
}

// SendMessage commits a body-free marker before the single provider request and
// keeps it until the provider's answer is known.
func (w *MailWorkflow) SendMessage(ctx context.Context, draft domainmail.Draft, createdAt time.Time) (SendOutcome, error) {
	if err := w.checkOutgoingFiles(ctx, draft.Attachments()); err != nil {
		return SendOutcome{}, err
	}
	body, err := w.prepareOutgoingBody(ctx, draft.OutgoingBody())
	if err != nil {
		return SendOutcome{}, err
	}
	draft = draft.WithOutgoingBody(body)
	reservation, err := w.reserveSend(ctx, domainaccount.MailActionSend, draft.From())
	if err != nil {
		return SendOutcome{}, err
	}
	defer reservation.Release()
	pending := draft.PendingSend(w.accountID, newSendAttempt(createdAt))
	if err := w.stageSendMarker(ctx, pending); err != nil {
		return SendOutcome{}, err
	}
	return w.finishSingleRequest(ctx, pending, w.provider.SendMail(ctx, w.accountID, draft))
}

// ReplyToMessage quotes the original below the typed text before it reserves
// anything. An original that cannot be read is ErrReplyQuoteUnavailable and
// leaves no reservation, marker or request.
func (w *MailWorkflow) ReplyToMessage(
	ctx context.Context,
	draft domainmail.ReplyDraft,
	createdAt time.Time,
) (SendOutcome, error) {
	if draft.Source().AccountID() != w.accountID {
		return SendOutcome{}, appshared.ErrAccountMismatch
	}
	if err := w.checkOutgoingFiles(ctx, draft.Attachments()); err != nil {
		return SendOutcome{}, err
	}
	body, err := w.quotedReplyBody(ctx, draft.Source(), draft.OutgoingBody())
	if err != nil {
		return SendOutcome{}, err
	}
	draft = draft.WithOutgoingBody(body)
	reservation, err := w.reserveSend(ctx, domainaccount.MailActionReply, draft.From())
	if err != nil {
		return SendOutcome{}, err
	}
	defer reservation.Release()
	subject, err := w.cachedSourceSubject(ctx, draft.Source())
	if err != nil {
		return SendOutcome{}, err
	}
	pending := draft.PendingSend(newSendAttempt(createdAt), subject)
	if err := w.stageSendMarker(ctx, pending); err != nil {
		return SendOutcome{}, err
	}
	return w.finishSingleRequest(ctx, pending, w.provider.ReplyToMessage(ctx, w.accountID, draft))
}

// LoadReplyContext performs no write.
func (w *MailWorkflow) LoadReplyContext(ctx context.Context, source domainmail.ReplySource) (domainmail.ReplyContext, error) {
	if source.AccountID() != w.accountID {
		return domainmail.ReplyContext{}, appshared.ErrAccountMismatch
	}
	replyContext, err := w.provider.ReadReplyContext(ctx, w.accountID, source)
	if err != nil {
		return domainmail.ReplyContext{}, fmt.Errorf("read reply context: %w", err)
	}
	return replyContext, nil
}

// ReplyAllToMessage quotes the original like ReplyToMessage. It then advances the
// durable marker as it creates the draft, sets and confirms the shown
// recipients, and sends. A draft whose recipients are not confirmed stays in
// Drafts unsent.
func (w *MailWorkflow) ReplyAllToMessage(
	ctx context.Context,
	draft domainmail.ReplyAllDraft,
	createdAt time.Time,
) (SendOutcome, error) {
	if draft.Source().AccountID() != w.accountID {
		return SendOutcome{}, appshared.ErrAccountMismatch
	}
	if err := w.checkOutgoingFiles(ctx, draft.Attachments()); err != nil {
		return SendOutcome{}, err
	}
	body, err := w.quotedReplyBody(ctx, draft.Source(), draft.OutgoingBody())
	if err != nil {
		return SendOutcome{}, err
	}
	draft = draft.WithOutgoingBody(body)
	reservation, err := w.reserveSend(ctx, domainaccount.MailActionReplyAll, draft.From())
	if err != nil {
		return SendOutcome{}, err
	}
	defer reservation.Release()
	subject, err := w.cachedSourceSubject(ctx, draft.Source())
	if err != nil {
		return SendOutcome{}, err
	}
	pending := draft.PendingSend(newSendAttempt(createdAt), subject)
	if err := w.stageSendMarker(ctx, pending); err != nil {
		return SendOutcome{}, err
	}
	draftID, err := w.provider.CreateReplyAllDraft(ctx, w.accountID, draft)
	return w.finishDraftCreation(ctx, pending, draftID, err, func() error {
		if err := w.provider.SetReplyAllDraftRecipients(ctx, w.accountID, draftID, draft.Recipients()); err != nil {
			return &draftStepError{step: DraftStepRecipients, err: err}
		}
		return w.attachFiles(ctx, draftID, draft.Attachments())
	})
}

// ForwardMessage reads the source snapshot before staging any marker. An HTML
// note is sanitized before the reservation, and the composed HTML forward is
// sanitized and bounded again before any marker is staged.
func (w *MailWorkflow) ForwardMessage(
	ctx context.Context,
	draft domainmail.ForwardDraft,
	createdAt time.Time,
) (SendOutcome, error) {
	if draft.Source().AccountID() != w.accountID {
		return SendOutcome{}, appshared.ErrAccountMismatch
	}
	if err := w.checkOutgoingFiles(ctx, draft.Attachments()); err != nil {
		return SendOutcome{}, err
	}
	note, err := w.prepareOutgoingBody(ctx, draft.OutgoingBody())
	if err != nil {
		return SendOutcome{}, err
	}
	draft = draft.WithOutgoingBody(note)
	reservation, err := w.reserveSend(ctx, domainaccount.MailActionForward, draft.From())
	if err != nil {
		return SendOutcome{}, err
	}
	defer reservation.Release()
	subject, err := w.cachedSourceSubject(ctx, draft.Source())
	if err != nil {
		return SendOutcome{}, err
	}
	sourceText, err := w.provider.ReadForwardSourceText(ctx, w.accountID, draft.Source())
	if err != nil {
		return SendOutcome{}, fmt.Errorf("read forward source: %w", err)
	}
	composed := draft.Compose(sourceText)
	composedBody, err := w.prepareOutgoingBody(ctx, composed.OutgoingBody())
	if err != nil {
		return SendOutcome{}, err
	}
	composed = composed.WithOutgoingBody(composedBody)
	pending := draft.PendingSend(newSendAttempt(createdAt), subject)
	if err := w.stageSendMarker(ctx, pending); err != nil {
		return SendOutcome{}, err
	}
	draftID, err := w.provider.CreateForwardDraft(ctx, w.accountID, composed)
	return w.finishDraftCreation(ctx, pending, draftID, err, func() error {
		return w.attachFiles(ctx, draftID, composed.Attachments())
	})
}

// checkOutgoingFiles refuses files that break the attachment limits or an
// account that cannot attach files, before anything is reserved or staged.
func (w *MailWorkflow) checkOutgoingFiles(ctx context.Context, files []domainmail.OutgoingAttachment) error {
	if len(files) == 0 {
		return nil
	}
	if err := domainmail.ValidateOutgoingAttachments(files); err != nil {
		return err
	}
	return w.ensureMailAction(ctx, domainaccount.MailActionSendAttachments)
}

// attachFiles writes the user's files onto a created draft. No files, no request.
func (w *MailWorkflow) attachFiles(
	ctx context.Context,
	draftID domainshared.MessageID,
	files []domainmail.OutgoingAttachment,
) error {
	if len(files) == 0 {
		return nil
	}
	if err := w.provider.AttachFilesToDraft(ctx, w.accountID, draftID, files); err != nil {
		return &draftStepError{step: DraftStepFiles, err: err}
	}
	return nil
}

// ResolvePendingSend clears the account's marker after the user confirmed
// the send's outcome. An absent marker is already resolved. A different
// marker is a *PendingResolutionRequiredError.
func (w *MailWorkflow) ResolvePendingSend(ctx context.Context, operationID domainmail.SendOperationID) error {
	reservation, err := w.reservations.ReserveAccount(w.accountID)
	if err != nil {
		return err
	}
	defer reservation.Release()
	pending, found, err := w.LoadPendingSend(ctx)
	if err != nil || !found {
		return err
	}
	if pending.OperationID() != operationID {
		return &PendingResolutionRequiredError{Pending: pending}
	}
	if err := w.cache.ClearPendingSend(ctx, w.accountID, operationID); err != nil {
		return fmt.Errorf("clear pending send: %w", err)
	}
	return nil
}

// prepareOutgoingBody sanitizes an HTML body again here, so no caller reaches a
// provider with unsanitized markup. It runs before any reservation or marker, so
// a refusal leaves no trace.
func (w *MailWorkflow) prepareOutgoingBody(ctx context.Context, body domainmail.OutgoingBody) (domainmail.OutgoingBody, error) {
	if !body.IsHTML() {
		return body, nil
	}
	if err := w.ensureMailAction(ctx, domainaccount.MailActionSendHTML); err != nil {
		return domainmail.OutgoingBody{}, err
	}
	return SanitizeOutgoingHTML(body.HTML(), body.PlainText())
}

// reserveSend refuses while an earlier send is unresolved. It runs before any
// marker is staged, so a refused sender leaves no trace.
func (w *MailWorkflow) reserveSend(
	ctx context.Context,
	action domainaccount.MailAction,
	from domainshared.Option[domainmail.Recipient],
) (*appshared.Reservation, error) {
	if err := w.ensureMailAction(ctx, action); err != nil {
		return nil, err
	}
	if err := w.ensureVerifiedSender(ctx, from); err != nil {
		return nil, err
	}
	reservation, err := w.reservations.ReserveAccount(w.accountID)
	if err != nil {
		return nil, err
	}
	pending, found, err := w.LoadPendingSend(ctx)
	if err == nil && found {
		err = &PendingResolutionRequiredError{Pending: pending}
	}
	if err != nil {
		reservation.Release()
		return nil, err
	}
	return reservation, nil
}

// ensureVerifiedSender needs no alias capability when no sender is chosen, which
// means the primary address.
func (w *MailWorkflow) ensureVerifiedSender(ctx context.Context, from domainshared.Option[domainmail.Recipient]) error {
	sender, chosen := from.Get()
	if !chosen {
		return nil
	}
	if err := w.ensureMailAction(ctx, domainaccount.MailActionSendFromAlias); err != nil {
		return err
	}
	verified, err := w.provider.VerifiedSenders(ctx, w.accountID)
	if err != nil {
		return fmt.Errorf("read verified senders: %w", err)
	}
	if !slices.ContainsFunc(verified, func(allowed domainmail.Recipient) bool {
		return strings.EqualFold(allowed.Value(), sender.Value())
	}) {
		return ErrSenderNotAllowed
	}
	return nil
}

func (w *MailWorkflow) cachedSourceSubject(
	ctx context.Context,
	source domainmail.ReplySource,
) (domainshared.Option[string], error) {
	cached, err := w.readCachedMessage(ctx, source.Folder(), source.MessageID())
	if errors.Is(err, ErrMessageNotCached) {
		return domainshared.None[string](), ErrReplySourceNotCached
	}
	if err != nil {
		return domainshared.None[string](), err
	}
	return cached.Message.Metadata().Subject(), nil
}

func (w *MailWorkflow) stageSendMarker(ctx context.Context, pending domainmail.PendingSend) error {
	err := w.cache.StagePendingSend(ctx, pending)
	if !errors.Is(err, ErrSendAlreadyPending) {
		if err != nil {
			return fmt.Errorf("stage pending send: %w", err)
		}
		return nil
	}
	existing, found, loadErr := w.LoadPendingSend(ctx)
	if loadErr != nil {
		return loadErr
	}
	if !found {
		return ErrSendAlreadyPending
	}
	return &PendingResolutionRequiredError{Pending: existing}
}

func (w *MailWorkflow) finishSingleRequest(
	ctx context.Context,
	pending domainmail.PendingSend,
	providerErr error,
) (SendOutcome, error) {
	switch {
	case providerErr == nil:
		return w.finishAcceptedSend(ctx, pending), nil
	case appshared.OutcomeUnknown(providerErr, ErrSendOutcomeUnknown):
		return SendOutcome{Kind: SendOutcomeUnknown, Pending: pending}, nil
	default:
		return SendOutcome{}, w.finishRejectedSend(ctx, pending, providerErr)
	}
}

func (w *MailWorkflow) finishDraftCreation(
	ctx context.Context,
	pending domainmail.PendingSend,
	draftID domainshared.MessageID,
	createErr error,
	prepareDraft func() error,
) (SendOutcome, error) {
	switch {
	case createErr == nil:
		return w.sendCreatedDraft(ctx, pending, draftID, prepareDraft)
	case appshared.OutcomeUnknown(createErr, ErrSendOutcomeUnknown):
		return SendOutcome{Kind: SendOutcomeUnknown, Pending: pending}, nil
	default:
		return SendOutcome{}, w.finishRejectedSend(ctx, pending, createErr)
	}
}

// sendCreatedDraft sends the draft once.
//
// prepareDraft edits only the saved draft, so the draft-ready phase already
// covers it. Any failure of it, rejected or uncertain, leaves the draft in
// Drafts unsent and the marker draft-ready: nothing was sent, and the user
// decides what to do with the draft.
func (w *MailWorkflow) sendCreatedDraft(
	ctx context.Context,
	pending domainmail.PendingSend,
	draftID domainshared.MessageID,
	prepareDraft func() error,
) (SendOutcome, error) {
	ready, err := pending.WithCreatedDraft(draftID)
	if err != nil {
		return SendOutcome{}, fmt.Errorf("record created draft: %w", err)
	}
	if err := w.cache.AdvancePendingSend(ctx, pending, ready); err != nil {
		return SendOutcome{}, fmt.Errorf("record created draft: %w", err)
	}
	if prepareDraft != nil {
		if err := prepareDraft(); err != nil {
			outcome := SendOutcome{Kind: SendDraftNotSent, Pending: ready}
			var stepErr *draftStepError
			if errors.As(err, &stepErr) {
				outcome.Step = stepErr.step
			}
			return outcome, nil
		}
	}
	sending, err := ready.BeforeDraftSend()
	if err != nil {
		return SendOutcome{}, fmt.Errorf("record draft send: %w", err)
	}
	if err := w.cache.AdvancePendingSend(ctx, ready, sending); err != nil {
		return SendOutcome{}, fmt.Errorf("record draft send: %w", err)
	}
	sendErr := w.provider.SendDraft(ctx, w.accountID, draftID)
	switch {
	case sendErr == nil:
		return w.finishAcceptedSend(ctx, sending), nil
	case appshared.OutcomeUnknown(sendErr, ErrSendOutcomeUnknown):
		return SendOutcome{Kind: SendOutcomeUnknown, Pending: sending}, nil
	default:
		return SendOutcome{}, w.finishRejectedDraftSend(ctx, sending, sendErr)
	}
}

// finishRejectedDraftSend moves the marker back to draft-ready so the user can
// resolve the existing draft without creating another one.
func (w *MailWorkflow) finishRejectedDraftSend(
	ctx context.Context,
	sending domainmail.PendingSend,
	providerErr error,
) error {
	ready, err := sending.AfterRejectedDraftSend()
	if err == nil {
		err = w.cache.AdvancePendingSend(ctx, sending, ready)
	}
	if err != nil {
		return &RejectedNeedsResolutionError{Pending: sending, Provider: providerErr, Cache: err}
	}
	return fmt.Errorf("send draft: %w", providerErr)
}

func (w *MailWorkflow) finishRejectedSend(
	ctx context.Context,
	pending domainmail.PendingSend,
	providerErr error,
) error {
	if err := w.cache.ClearPendingSend(ctx, w.accountID, pending.OperationID()); err != nil {
		return &RejectedNeedsResolutionError{Pending: pending, Provider: providerErr, Cache: err}
	}
	return fmt.Errorf("send message: %w", providerErr)
}

func (w *MailWorkflow) finishAcceptedSend(ctx context.Context, pending domainmail.PendingSend) SendOutcome {
	if err := w.cache.ClearPendingSend(ctx, w.accountID, pending.OperationID()); err != nil {
		return SendOutcome{Kind: SendAcceptedNeedsResolution, Pending: pending}
	}
	return SendOutcome{Kind: SendAccepted}
}

func newSendAttempt(createdAt time.Time) domainmail.SendAttempt {
	return domainmail.SendAttempt{OperationID: domainmail.NewSendOperationID(), CreatedAt: createdAt.UTC()}
}
