package provider

import (
	"context"
	"errors"

	appmail "einfach-mail/internal/application/mail"
	appshared "einfach-mail/internal/application/shared"
	domainmail "einfach-mail/internal/domain/mail"
	"einfach-mail/internal/domain/shared"
	"einfach-mail/internal/providers/msgraph/auth"
	"einfach-mail/internal/providers/msgraph/transport"
)

// LoadServerDraft reads one draft for editing. It is a read, so the transport may retry a
// rate limit.
func (p *Provider) LoadServerDraft(
	ctx context.Context,
	accountID shared.AccountID,
	messageID shared.MessageID,
) (domainmail.VersionedServerDraft, error) {
	return runDraftOp(ctx, p, accountID, func(opCtx context.Context, token *auth.AccessToken) (domainmail.VersionedServerDraft, error) {
		return p.api.LoadServerDraft(opCtx, accountID, messageID, token)
	})
}

// CreateServerDraft creates one draft tagged with operationID without retrying.
func (p *Provider) CreateServerDraft(
	ctx context.Context,
	accountID shared.AccountID,
	operationID domainmail.DraftOperationID,
	content domainmail.DraftContent,
) (domainmail.VersionedServerDraft, error) {
	return runDraftOp(ctx, p, accountID, func(opCtx context.Context, token *auth.AccessToken) (domainmail.VersionedServerDraft, error) {
		return p.api.CreateServerDraft(opCtx, accountID, operationID, content, token)
	})
}

// RecoverServerDraftCreation looks for the draft tagged with operationID. It is a read.
func (p *Provider) RecoverServerDraftCreation(
	ctx context.Context,
	accountID shared.AccountID,
	operationID domainmail.DraftOperationID,
) (domainmail.VersionedServerDraft, error) {
	return runDraftOp(ctx, p, accountID, func(opCtx context.Context, token *auth.AccessToken) (domainmail.VersionedServerDraft, error) {
		return p.api.RecoverServerDraftCreation(opCtx, accountID, operationID, token)
	})
}

// UpdateServerDraft replaces the draft's changed fields without retrying.
func (p *Provider) UpdateServerDraft(
	ctx context.Context,
	accountID shared.AccountID,
	update domainmail.DraftUpdate,
) (domainmail.VersionedServerDraft, error) {
	if update.Source().AccountID() != accountID {
		return domainmail.VersionedServerDraft{}, appshared.ErrAccountMismatch
	}
	return runDraftOp(ctx, p, accountID, func(opCtx context.Context, token *auth.AccessToken) (domainmail.VersionedServerDraft, error) {
		return p.api.UpdateServerDraft(opCtx, accountID, update, token)
	})
}

// DiscardServerDraft deletes the draft without retrying.
func (p *Provider) DiscardServerDraft(
	ctx context.Context,
	accountID shared.AccountID,
	messageID shared.MessageID,
	version domainmail.DraftVersion,
) error {
	_, err := runDraftOp(ctx, p, accountID, func(opCtx context.Context, token *auth.AccessToken) (struct{}, error) {
		return struct{}{}, p.api.DiscardServerDraft(opCtx, accountID, messageID, version, token)
	})
	return err
}

// SendSavedDraft sends the saved draft without retrying.
func (p *Provider) SendSavedDraft(
	ctx context.Context,
	accountID shared.AccountID,
	draft domainmail.VersionedServerDraft,
) error {
	if draft.AccountID() != accountID {
		return appshared.ErrAccountMismatch
	}
	_, err := runTokenOp(ctx, p, accountID, mapSendAccessTokenError, mapSavedDraftSendError,
		func(opCtx context.Context, token *auth.AccessToken) (struct{}, error) {
			return struct{}{}, p.api.SendSavedDraft(opCtx, accountID, draft, token)
		})
	return err
}

func runDraftOp[T any](
	ctx context.Context,
	p *Provider,
	accountID shared.AccountID,
	op func(opCtx context.Context, token *auth.AccessToken) (T, error),
) (T, error) {
	return runTokenOp(ctx, p, accountID, mapMailAccessTokenError, mapDraftGraphError, op)
}

// mapDraftGraphError maps the draft outcomes and leaves every other error to the mail mapping.
func mapDraftGraphError(err error) error {
	var rateLimit *transport.RateLimitError
	if errors.As(err, &rateLimit) {
		return mapMailGraphError(err)
	}
	switch {
	case errors.Is(err, transport.ErrSenderRejected):
		return appmail.ErrSenderRejected
	case errors.Is(err, transport.ErrDraftSaveRejected):
		return appmail.ErrDraftSaveRejected
	case errors.Is(err, transport.ErrDraftSaveOutcomeUnknown):
		return appmail.ErrDraftSaveOutcomeUnknown
	case errors.Is(err, transport.ErrDraftDiscardRejected):
		return appmail.ErrDraftDiscardRejected
	case errors.Is(err, transport.ErrDraftDiscardOutcomeUnknown):
		return appmail.ErrDraftDiscardOutcomeUnknown
	case errors.Is(err, transport.ErrDraftChanged):
		return appmail.ErrDraftChanged
	case errors.Is(err, transport.ErrDraftNotEditable):
		return appmail.ErrDraftNotEditable
	case errors.Is(err, transport.ErrDraftNotFound):
		return appmail.ErrDraftCreationNotFound
	default:
		return mapMailGraphError(err)
	}
}

// mapSavedDraftSendError maps the preflight refusals of a saved-draft send and leaves every
// other error to the send mapping.
func mapSavedDraftSendError(err error) error {
	switch {
	case errors.Is(err, transport.ErrDraftChanged):
		return appmail.ErrDraftChanged
	case errors.Is(err, transport.ErrDraftNotEditable):
		return appmail.ErrDraftNotEditable
	default:
		return mapSendGraphError(err)
	}
}
