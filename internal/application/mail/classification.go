package mail

import (
	"context"
	"errors"
	"fmt"

	appshared "einfach-mail/internal/application/shared"
	domainaccount "einfach-mail/internal/domain/account"
	domainmail "einfach-mail/internal/domain/mail"
	domainshared "einfach-mail/internal/domain/shared"
)

// InferenceClassificationUpdateOutcome's CacheErr leaves the folder blocked
// until the next sync reconciles it.
type InferenceClassificationUpdateOutcome struct {
	Classification domainmail.InferenceClassification
	CacheErr       error
}

// ReclassifySenderOutcome's MessageUpdated stays false for a message that
// already matched, which is not written. OverrideSaved is true only when the
// provider confirmed the sender rule.
type ReclassifySenderOutcome struct {
	Classification  domainmail.InferenceClassification
	MessageUpdated  bool
	MessageCacheErr error
	OverrideSaved   bool
}

// SetMessageInferenceClassification commits the folder's durable write marker
// before dispatch and sends the request once, never retried. A definite provider
// failure clears the marker. An uncertain outcome keeps the folder blocked until
// a complete delta round reconciles it.
func (w *MailWorkflow) SetMessageInferenceClassification(
	ctx context.Context,
	folder domainmail.FolderReference,
	messageID domainshared.MessageID,
	requested domainmail.InferenceClassification,
) (InferenceClassificationUpdateOutcome, error) {
	if err := w.ensureClassificationRequest(ctx, folder, requested); err != nil {
		return InferenceClassificationUpdateOutcome{}, err
	}
	reservation, err := w.reserveFolderForWrite(ctx, folder)
	if err != nil {
		return InferenceClassificationUpdateOutcome{}, err
	}
	defer reservation.Release()
	if err := w.ensureInbox(ctx, folder, ErrInferenceClassificationScope); err != nil {
		return InferenceClassificationUpdateOutcome{}, err
	}
	if err := w.stageMessageWrite(ctx, folder, messageID); err != nil {
		return InferenceClassificationUpdateOutcome{}, err
	}

	confirmed, err := w.provider.SetMessageInferenceClassification(ctx, folder, messageID, requested)
	if err := w.confirmMessageUpdate(ctx, folder, err, confirmed == requested); err != nil {
		return InferenceClassificationUpdateOutcome{}, err
	}
	return InferenceClassificationUpdateOutcome{
		Classification: confirmed,
		CacheErr:       w.cache.SetMessageInferenceClassification(ctx, folder, messageID, confirmed),
	}, nil
}

// ReclassifySender makes two provider requests, each sent once and never
// retried. The message write runs first, under the folder marker, and the rule
// runs only after it is confirmed. A message that already has the requested
// classification is not written. When the rule fails after the message moved,
// the outcome still reports the moved message beside the error. The rule changes
// future server classification, not a cached folder item, so it holds no folder
// marker.
func (w *MailWorkflow) ReclassifySender(
	ctx context.Context,
	folder domainmail.FolderReference,
	messageID domainshared.MessageID,
	requested domainmail.InferenceClassification,
) (ReclassifySenderOutcome, error) {
	if err := w.ensureClassificationRequest(ctx, folder, requested); err != nil {
		return ReclassifySenderOutcome{}, err
	}
	reservation, err := w.reserveFolderForWrite(ctx, folder)
	if err != nil {
		return ReclassifySenderOutcome{}, err
	}
	defer reservation.Release()
	if err := w.ensureInbox(ctx, folder, ErrInferenceClassificationScope); err != nil {
		return ReclassifySenderOutcome{}, err
	}
	cached, err := w.readCachedMessage(ctx, folder, messageID)
	if err != nil {
		return ReclassifySenderOutcome{}, err
	}
	override, err := classificationOverrideFor(cached.Message, requested)
	if err != nil {
		return ReclassifySenderOutcome{}, err
	}

	outcome := ReclassifySenderOutcome{Classification: requested}
	if current, known := cached.Message.Metadata().InferenceClassification().Get(); !known || current != requested {
		if err := w.cache.RequireFolderWriteSync(ctx, folder); err != nil {
			return ReclassifySenderOutcome{}, fmt.Errorf("commit folder write marker: %w", err)
		}
		confirmed, err := w.provider.SetMessageInferenceClassification(ctx, folder, messageID, requested)
		if err := w.confirmMessageUpdate(ctx, folder, err, confirmed == requested); err != nil {
			return ReclassifySenderOutcome{}, err
		}
		outcome.MessageUpdated = true
		outcome.MessageCacheErr = w.cache.SetMessageInferenceClassification(ctx, folder, messageID, confirmed)
	}

	confirmed, err := w.provider.SetSenderInferenceClassificationOverride(ctx, w.accountID, override)
	switch {
	case err != nil && appshared.OutcomeUnknown(err, ErrSenderClassificationOutcomeUnknown):
		if errors.Is(err, ErrSenderClassificationOutcomeUnknown) {
			return outcome, fmt.Errorf("set sender classification: %w", err)
		}
		return outcome, fmt.Errorf("set sender classification: %w: %w", ErrSenderClassificationOutcomeUnknown, err)
	case err != nil:
		return outcome, fmt.Errorf("set sender classification: %w", err)
	case confirmed != requested:
		return outcome, ErrSenderClassificationOutcomeUnknown
	}
	outcome.OverrideSaved = true
	return outcome, nil
}

func (w *MailWorkflow) ensureClassificationRequest(
	ctx context.Context,
	folder domainmail.FolderReference,
	requested domainmail.InferenceClassification,
) error {
	if err := w.ensureFolderAccount(folder); err != nil {
		return err
	}
	if !requested.Valid() {
		return domainmail.ErrInvalidInferenceClassification
	}
	return w.ensureMailAction(ctx, domainaccount.MailActionSetInferenceClassification)
}

// classificationOverrideFor fails with ErrSenderNotReclassifiable, never with an
// error that carries the address.
func classificationOverrideFor(
	message domainmail.Message,
	classifyAs domainmail.InferenceClassification,
) (domainmail.SenderClassificationOverride, error) {
	mailbox, ok := message.Metadata().Origin().ClassificationSender()
	if !ok {
		return domainmail.SenderClassificationOverride{}, ErrSenderNotReclassifiable
	}
	sender, err := domainmail.ParseRecipient(mailbox.Address())
	if err != nil {
		return domainmail.SenderClassificationOverride{}, ErrSenderNotReclassifiable
	}
	override, err := domainmail.NewSenderClassificationOverride(sender, mailbox.DisplayName(), classifyAs)
	if err != nil {
		return domainmail.SenderClassificationOverride{}, ErrSenderNotReclassifiable
	}
	return override, nil
}

func (w *MailWorkflow) ensureInbox(ctx context.Context, folder domainmail.FolderReference, scopeErr error) error {
	return w.ensureFolderKind(ctx, folder, domainmail.FolderKindInbox, scopeErr)
}
