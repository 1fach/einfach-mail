package provider

import (
	"context"
	"errors"

	appmail "einfach-mail/internal/application/mail"
	appshared "einfach-mail/internal/application/shared"
	domainaccount "einfach-mail/internal/domain/account"
	domainmail "einfach-mail/internal/domain/mail"
	"einfach-mail/internal/domain/shared"
	"einfach-mail/internal/providers/msgraph/auth"
	"einfach-mail/internal/providers/msgraph/transport"
	"einfach-mail/internal/providers/msgraph/wire"
	"einfach-mail/internal/providers/runtime"
)

// MailCapabilities returns the mail actions supported by the Microsoft Graph provider.
func (p *Provider) MailCapabilities(
	context.Context,
	shared.AccountID,
) (domainaccount.MailCapabilities, error) {
	return domainaccount.NewMailCapabilities(wire.GraphMailActions()...), nil
}

// ListFolders lists visible mail folders for accountID.
func (p *Provider) ListFolders(
	ctx context.Context,
	accountID shared.AccountID,
) ([]domainmail.Folder, error) {
	return runMailOp(ctx, p, accountID, func(opCtx context.Context, token *auth.AccessToken) ([]domainmail.Folder, error) {
		return p.api.ListFolders(opCtx, accountID, token)
	})
}

// FolderDelta reads one complete folder hierarchy delta round for accountID.
// A saved cursor Graph no longer accepts returns appshared.ErrDeltaCursorRejected.
func (p *Provider) FolderDelta(
	ctx context.Context,
	accountID shared.AccountID,
	continuation shared.Option[domainmail.FolderDeltaCursor],
) (domainmail.FolderDeltaRound, error) {
	return runMailOp(ctx, p, accountID, func(opCtx context.Context, token *auth.AccessToken) (domainmail.FolderDeltaRound, error) {
		return p.api.FolderDelta(opCtx, continuation, token)
	})
}

// FolderUnreadCount reads one folder's current unread count.
func (p *Provider) FolderUnreadCount(
	ctx context.Context,
	folder domainmail.FolderReference,
) (shared.Option[domainmail.UnreadCount], error) {
	return runMailOp(ctx, p, folder.AccountID(), func(opCtx context.Context, token *auth.AccessToken) (shared.Option[domainmail.UnreadCount], error) {
		return p.api.FolderUnreadCount(opCtx, folder, token)
	})
}

// FreshFolderHierarchy reads and validates the complete folder hierarchy for accountID.
func (p *Provider) FreshFolderHierarchy(
	ctx context.Context,
	accountID shared.AccountID,
) (appmail.FolderHierarchySnapshot, error) {
	return runMailOp(ctx, p, accountID, func(opCtx context.Context, token *auth.AccessToken) (appmail.FolderHierarchySnapshot, error) {
		snap, err := p.api.FreshFolderHierarchy(opCtx, accountID, token)
		if err != nil {
			return appmail.FolderHierarchySnapshot{}, err
		}
		return convertFolderHierarchy(snap)
	})
}

// CreateFolder creates a root or child mail folder and confirms its identity.
func (p *Provider) CreateFolder(
	ctx context.Context,
	accountID shared.AccountID,
	request appmail.FolderCreateRequest,
) (domainmail.FolderReference, error) {
	if parent, ok := request.Parent.Get(); ok && parent.AccountID() != accountID {
		return domainmail.FolderReference{}, appshared.ErrAccountMismatch
	}
	return p.runFolderWriteOp(ctx, accountID, func(opCtx context.Context, token *auth.AccessToken) (wire.FolderWriteResult, error) {
		return p.api.CreateFolder(opCtx, accountID, wire.FolderCreateRequest{
			Parent:      request.Parent,
			DisplayName: request.DisplayName,
		}, token)
	})
}

// RenameFolder renames a mail folder when MailActionRenameFolder is supported.
func (p *Provider) RenameFolder(
	ctx context.Context,
	accountID shared.AccountID,
	request appmail.FolderRenameRequest,
	expectedParent domainmail.FolderReference,
) (domainmail.FolderReference, error) {
	if request.Folder.AccountID() != accountID || expectedParent.AccountID() != accountID {
		return domainmail.FolderReference{}, appshared.ErrAccountMismatch
	}
	return p.runFolderWriteOp(ctx, accountID, func(opCtx context.Context, token *auth.AccessToken) (wire.FolderWriteResult, error) {
		return p.api.RenameFolder(opCtx, accountID, wire.FolderRenameRequest{
			Folder:         request.Folder,
			DisplayName:    request.DisplayName,
			ExpectedParent: expectedParent,
		}, token)
	})
}

// MoveFolder moves a mail folder when MailActionMoveFolder is supported.
func (p *Provider) MoveFolder(
	ctx context.Context,
	accountID shared.AccountID,
	request appmail.FolderMoveRequest,
) (domainmail.FolderReference, error) {
	if request.Folder.AccountID() != accountID || request.Destination.AccountID() != accountID {
		return domainmail.FolderReference{}, appshared.ErrAccountMismatch
	}
	return p.runFolderWriteOp(ctx, accountID, func(opCtx context.Context, token *auth.AccessToken) (wire.FolderWriteResult, error) {
		return p.api.MoveFolder(opCtx, accountID, wire.FolderMoveRequest{
			Folder:      request.Folder,
			Destination: request.Destination,
		}, token)
	})
}

// DeleteFolder moves a mail folder, with its messages and subfolders, into
// Deleted Items so it stays recoverable. It resolves Deleted Items, then sends
// one POST /move to it; Graph DELETE /mailFolders/{id} is not used because
// Outlook.com removes the folder from the mailbox tree instead of moving it.
// The move is sent once and never retried.
func (p *Provider) DeleteFolder(
	ctx context.Context,
	accountID shared.AccountID,
	folder domainmail.FolderReference,
) error {
	if folder.AccountID() != accountID {
		return appshared.ErrAccountMismatch
	}
	_, err := runtime.Run(ctx, p.coordinator, func(opCtx context.Context) (struct{}, error) {
		token, err := p.ensureAccessToken(opCtx, accountID)
		if err != nil {
			return struct{}{}, mapMailAccessTokenError(err)
		}
		deletedItemsOpt, err := p.api.WellKnownFolder(opCtx, accountID, domainmail.FolderKindDeletedItems, token)
		if err != nil {
			p.invalidateOnRejectedToken(accountID, token, err)
			return struct{}{}, mapMailGraphError(err)
		}
		deletedItems, found := deletedItemsOpt.Get()
		if !found {
			return struct{}{}, &appmail.WellKnownFolderError{
				Kind: domainmail.FolderKindDeletedItems,
				Err:  appmail.ErrWellKnownFolderUnavailable,
			}
		}
		if deletedItems.FolderID() == folder.FolderID() {
			return struct{}{}, appmail.ErrWellKnownFolder
		}
		writeRes, err := p.api.MoveFolder(opCtx, accountID, wire.FolderMoveRequest{
			Folder:      folder,
			Destination: deletedItems,
		}, token)
		if err != nil {
			p.invalidateOnRejectedToken(accountID, token, err)
			return struct{}{}, mapMailGraphError(err)
		}
		_, err = p.finishFolderWriteResult(accountID, token, writeRes)
		return struct{}{}, err
	})
	return mapRuntimeError(err)
}

// MessageDeltaPage loads one page of folder message changes or a validated 410 reset.
func (p *Provider) MessageDeltaPage(
	ctx context.Context,
	folder domainmail.FolderReference,
	continuation shared.Option[domainmail.DeltaLink],
) (appmail.DeltaResponse, error) {
	return runMailOp(ctx, p, folder.AccountID(), func(opCtx context.Context, token *auth.AccessToken) (appmail.DeltaResponse, error) {
		req := wire.InitialMessageDeltaRequest()
		if link, ok := continuation.Get(); ok {
			req = wire.ContinueMessageDeltaRequest(link)
		}
		resp, err := p.api.MessageDeltaPage(opCtx, folder, req, token)
		if err != nil {
			return appmail.DeltaResponse{}, err
		}
		if resp.IsReset {
			return appmail.NewDeltaResetResponse(resp.ResetLink), nil
		}
		return appmail.NewDeltaPageResponse(resp.Page, resp.ResponseBytes), nil
	})
}

// SearchMessages loads one page of the folder message search. Hits are
// labelled by the workflow, which also holds the page to its size and folder.
// The cursor is the validated @odata.nextLink of the previous page and carries
// the query, so it is as private as the query.
func (p *Provider) SearchMessages(
	ctx context.Context,
	folder domainmail.FolderReference,
	query domainmail.SearchQuery,
	cursor shared.Option[appmail.SearchCursor],
) (appmail.SearchPage, error) {
	link := shared.None[string]()
	if c, ok := cursor.Get(); ok {
		link = shared.Some(c.Value())
	}
	return runMailOp(ctx, p, folder.AccountID(), func(opCtx context.Context, token *auth.AccessToken) (appmail.SearchPage, error) {
		page, err := p.api.SearchMessages(opCtx, folder, query, link, token)
		if err != nil {
			// The transport reports an aborted request as a transport failure.
			// A cancelled search is the caller's choice, not an outage.
			if ctxErr := opCtx.Err(); ctxErr != nil {
				return appmail.SearchPage{}, ctxErr
			}
			return appmail.SearchPage{}, err
		}
		hits := make([]appmail.SearchHit, 0, len(page.Hits))
		for _, message := range page.Hits {
			hits = append(hits, appmail.SearchHit{Message: message, Folder: folder})
		}
		next := shared.None[appmail.SearchCursor]()
		if raw, ok := page.Next.Get(); ok {
			next = shared.Some(appmail.NewSearchCursor(raw))
		}
		return appmail.SearchPage{Hits: hits, Next: next}, nil
	})
}

// FetchMessageBody fetches the raw untrusted body of messageID.
func (p *Provider) FetchMessageBody(
	ctx context.Context,
	folder domainmail.FolderReference,
	messageID shared.MessageID,
) (domainmail.MessageBody, error) {
	return runMailOp(ctx, p, folder.AccountID(), func(opCtx context.Context, token *auth.AccessToken) (domainmail.MessageBody, error) {
		return p.api.FetchMessageBody(opCtx, messageID, token)
	})
}

// ListMessageAttachments lists attachment metadata for messageID on demand.
func (p *Provider) ListMessageAttachments(
	ctx context.Context,
	folder domainmail.FolderReference,
	messageID shared.MessageID,
) ([]domainmail.Attachment, error) {
	return runMailOp(ctx, p, folder.AccountID(), func(opCtx context.Context, token *auth.AccessToken) ([]domainmail.Attachment, error) {
		return p.api.ListMessageAttachments(opCtx, messageID, token)
	})
}

// DownloadMessageAttachment downloads raw bytes for one file attachment on demand.
func (p *Provider) DownloadMessageAttachment(
	ctx context.Context,
	folder domainmail.FolderReference,
	messageID shared.MessageID,
	attachmentID domainmail.AttachmentID,
) ([]byte, error) {
	return runMailOp(ctx, p, folder.AccountID(), func(opCtx context.Context, token *auth.AccessToken) ([]byte, error) {
		return p.api.DownloadMessageAttachment(opCtx, messageID, attachmentID, token)
	})
}

// SetMessageReadState updates one message's read state without retrying.
func (p *Provider) SetMessageReadState(
	ctx context.Context,
	folder domainmail.FolderReference,
	messageID shared.MessageID,
	requested domainmail.ReadState,
) (domainmail.ReadState, error) {
	return runMailOp(ctx, p, folder.AccountID(), func(opCtx context.Context, token *auth.AccessToken) (domainmail.ReadState, error) {
		return p.api.SetMessageReadState(opCtx, messageID, requested, token)
	})
}

// SetMessageInferenceClassification moves one message to Focused or Other
// without retrying.
func (p *Provider) SetMessageInferenceClassification(
	ctx context.Context,
	folder domainmail.FolderReference,
	messageID shared.MessageID,
	requested domainmail.InferenceClassification,
) (domainmail.InferenceClassification, error) {
	return runMailOp(ctx, p, folder.AccountID(), func(opCtx context.Context, token *auth.AccessToken) (domainmail.InferenceClassification, error) {
		return p.api.SetMessageInferenceClassification(opCtx, messageID, requested, token)
	})
}

// SetSenderInferenceClassificationOverride saves the rule that sends a sender's
// future messages to Focused or Other, without retrying.
func (p *Provider) SetSenderInferenceClassificationOverride(
	ctx context.Context,
	accountID shared.AccountID,
	override domainmail.SenderClassificationOverride,
) (domainmail.InferenceClassification, error) {
	return runMailOp(ctx, p, accountID, func(opCtx context.Context, token *auth.AccessToken) (domainmail.InferenceClassification, error) {
		return p.api.SetSenderInferenceClassificationOverride(opCtx, override, token)
	})
}

// MarkFolderRead marks every unread message in folder read if no read receipt risk exists.
func (p *Provider) MarkFolderRead(
	ctx context.Context,
	folder domainmail.FolderReference,
) (appmail.MarkFolderReadReport, error) {
	accountID := folder.AccountID()
	res, err := runtime.Run(ctx, p.coordinator, func(opCtx context.Context) (appmail.MarkFolderReadReport, error) {
		token, err := p.ensureAccessToken(opCtx, accountID)
		if err != nil {
			return appmail.MarkFolderReadReport{}, mapMailAccessTokenError(err)
		}
		result, err := p.api.MarkFolderRead(opCtx, folder, token)
		if err != nil {
			p.invalidateOnRejectedToken(accountID, token, err)
			return appmail.MarkFolderReadReport{}, mapMailGraphError(err)
		}
		if result.InvalidateAccessToken {
			p.session.InvalidateAccessTokenIfCurrent(accountID, token)
		}
		if result.NoUnread {
			return appmail.NoUnreadReport(), nil
		}
		counts, err := appmail.NewMarkFolderReadCounts(result.Counts.Total, appmail.MarkFolderReadBreakdown{
			Confirmed:    result.Counts.Confirmed,
			Failed:       result.Counts.Failed,
			Uncertain:    result.Counts.Uncertain,
			NotAttempted: result.Counts.NotAttempted,
		})
		if err != nil {
			return appmail.MarkFolderReadReport{}, appshared.ErrInvalidResponse
		}
		return appmail.ItemsReport(counts), nil
	})
	return res, mapRuntimeError(err)
}

// SetMessageFollowUpFlagStatus sets one message's follow-up flag status without retrying.
func (p *Provider) SetMessageFollowUpFlagStatus(
	ctx context.Context,
	folder domainmail.FolderReference,
	messageID shared.MessageID,
	status domainmail.FollowUpFlagStatus,
) (domainmail.FollowUpFlagStatus, error) {
	return runMailOp(ctx, p, folder.AccountID(), func(opCtx context.Context, token *auth.AccessToken) (domainmail.FollowUpFlagStatus, error) {
		return p.api.SetMessageFollowUpFlagStatus(opCtx, messageID, status, token)
	})
}

// MoveMessage moves messageID into destination without retrying.
func (p *Provider) MoveMessage(
	ctx context.Context,
	source domainmail.FolderReference,
	messageID shared.MessageID,
	destination domainmail.FolderReference,
) (shared.MessageID, error) {
	if source.AccountID() != destination.AccountID() {
		return shared.MessageID{}, appshared.ErrAccountMismatch
	}
	return runMailOp(ctx, p, source.AccountID(), func(opCtx context.Context, token *auth.AccessToken) (shared.MessageID, error) {
		return p.api.MoveMessage(opCtx, messageID, destination, token)
	})
}

// PermanentDeleteMessage deletes messageID without retrying.
func (p *Provider) PermanentDeleteMessage(
	ctx context.Context,
	folder domainmail.FolderReference,
	messageID shared.MessageID,
) error {
	_, err := runMailOp(ctx, p, folder.AccountID(), func(opCtx context.Context, token *auth.AccessToken) (struct{}, error) {
		return struct{}{}, p.api.PermanentDeleteMessage(opCtx, messageID, token)
	})
	return err
}

// EmptyFolder permanently deletes every message of folder through batched
// permanentDelete requests, none of which is retried.
func (p *Provider) EmptyFolder(
	ctx context.Context,
	folder domainmail.FolderReference,
) (appmail.EmptyFolderReport, error) {
	accountID := folder.AccountID()
	res, err := runtime.Run(ctx, p.coordinator, func(opCtx context.Context) (appmail.EmptyFolderReport, error) {
		token, err := p.ensureAccessToken(opCtx, accountID)
		if err != nil {
			return appmail.EmptyFolderReport{}, mapMailAccessTokenError(err)
		}
		result, err := p.api.EmptyFolder(opCtx, folder, token)
		if err != nil {
			p.invalidateOnRejectedToken(accountID, token, err)
			return appmail.EmptyFolderReport{}, mapMailGraphError(err)
		}
		if result.InvalidateAccessToken {
			p.session.InvalidateAccessTokenIfCurrent(accountID, token)
		}
		return emptyFolderReport(result.Counts)
	})
	return res, mapRuntimeError(err)
}

// EmptyFolderToDeletedItems moves the direct messages of folder to deletedItems
// through batched move requests, none of which is retried.
func (p *Provider) EmptyFolderToDeletedItems(
	ctx context.Context,
	folder domainmail.FolderReference,
	deletedItems domainmail.FolderReference,
) (appmail.EmptyFolderReport, error) {
	accountID := folder.AccountID()
	if deletedItems.AccountID() != accountID {
		return appmail.EmptyFolderReport{}, appshared.ErrAccountMismatch
	}
	res, err := runtime.Run(ctx, p.coordinator, func(opCtx context.Context) (appmail.EmptyFolderReport, error) {
		token, err := p.ensureAccessToken(opCtx, accountID)
		if err != nil {
			return appmail.EmptyFolderReport{}, mapMailAccessTokenError(err)
		}
		result, err := p.api.EmptyFolderToDeletedItems(opCtx, folder, deletedItems, token)
		if err != nil {
			p.invalidateOnRejectedToken(accountID, token, err)
			return appmail.EmptyFolderReport{}, mapMailGraphError(err)
		}
		if result.InvalidateAccessToken {
			p.session.InvalidateAccessTokenIfCurrent(accountID, token)
		}
		return emptyFolderReport(result.Counts)
	})
	return res, mapRuntimeError(err)
}

// emptyFolderReport converts the counts of one empty-folder run into the
// provider-neutral report.
func emptyFolderReport(c wire.EmptyFolderCounts) (appmail.EmptyFolderReport, error) {
	if c.Total == 0 {
		return appmail.NothingToEmptyReport(), nil
	}
	counts, err := appmail.NewEmptyFolderCounts(c.Deleted, c.Failed, c.Uncertain, c.NotAttempted)
	if err != nil || counts.Total() != c.Total {
		return appmail.EmptyFolderReport{}, appshared.ErrInvalidResponse
	}
	return appmail.EmptyItemsReport(counts), nil
}

// CopyMessage copies messageID into destination without retrying.
func (p *Provider) CopyMessage(
	ctx context.Context,
	source domainmail.FolderReference,
	messageID shared.MessageID,
	destination domainmail.FolderReference,
) (shared.MessageID, error) {
	if source.AccountID() != destination.AccountID() {
		return shared.MessageID{}, appshared.ErrAccountMismatch
	}
	return runMailOp(ctx, p, source.AccountID(), func(opCtx context.Context, token *auth.AccessToken) (shared.MessageID, error) {
		return p.api.CopyMessage(opCtx, messageID, destination, token)
	})
}

// SetJunkStatus moves messageID to the resolved Junk Email or Inbox destination folder.
func (p *Provider) SetJunkStatus(
	ctx context.Context,
	source domainmail.FolderReference,
	messageID shared.MessageID,
	status domainmail.JunkStatus,
	destinationFolderID shared.FolderID,
) (shared.MessageID, error) {
	destination := domainmail.NewFolderReference(source.AccountID(), destinationFolderID)
	return runMailOp(ctx, p, source.AccountID(), func(opCtx context.Context, token *auth.AccessToken) (shared.MessageID, error) {
		return p.api.SetMessageJunkStatus(opCtx, wire.JunkStatusRequest{
			MessageID:   messageID,
			Status:      status,
			Destination: destination,
		}, token)
	})
}

// WellKnownFolder resolves one well-known folder alias for accountID.
func (p *Provider) WellKnownFolder(
	ctx context.Context,
	accountID shared.AccountID,
	kind domainmail.FolderKind,
) (domainmail.FolderReference, bool, error) {
	type wellKnownResult struct {
		ref   domainmail.FolderReference
		found bool
	}
	res, err := runMailOp(ctx, p, accountID, func(opCtx context.Context, token *auth.AccessToken) (wellKnownResult, error) {
		opt, err := p.api.WellKnownFolder(opCtx, accountID, kind, token)
		if err != nil {
			return wellKnownResult{}, err
		}
		ref, found := opt.Get()
		return wellKnownResult{ref: ref, found: found}, nil
	})
	if err != nil {
		return domainmail.FolderReference{}, false, err
	}
	return res.ref, res.found, nil
}

// FolderKinds resolves the mailbox's well-known folder assignments.
func (p *Provider) FolderKinds(
	ctx context.Context,
	accountID shared.AccountID,
) (domainmail.FolderKindResolution, error) {
	return runMailOp(ctx, p, accountID, func(opCtx context.Context, token *auth.AccessToken) (domainmail.FolderKindResolution, error) {
		return p.api.ResolveFolderKinds(opCtx, token)
	})
}

// SendMail submits one plain-text message without retrying.
func (p *Provider) SendMail(
	ctx context.Context,
	accountID shared.AccountID,
	draft domainmail.Draft,
) error {
	_, err := runSendOp(ctx, p, accountID, func(opCtx context.Context, token *auth.AccessToken) (struct{}, error) {
		return struct{}{}, p.api.SendMail(opCtx, draft, token)
	})
	return err
}

// ReplyToMessage submits one plain-text reply without retrying.
func (p *Provider) ReplyToMessage(
	ctx context.Context,
	accountID shared.AccountID,
	draft domainmail.ReplyDraft,
) error {
	if draft.Source().AccountID() != accountID {
		return appshared.ErrAccountMismatch
	}
	_, err := runSendOp(ctx, p, accountID, func(opCtx context.Context, token *auth.AccessToken) (struct{}, error) {
		return struct{}{}, p.api.ReplyToMessage(opCtx, draft, token)
	})
	return err
}

// ReadForwardSourceText fetches a verified plain-text forward source snapshot.
func (p *Provider) ReadForwardSourceText(
	ctx context.Context,
	accountID shared.AccountID,
	source domainmail.ReplySource,
) (domainmail.ForwardSourceText, error) {
	if source.AccountID() != accountID {
		return domainmail.ForwardSourceText{}, appshared.ErrAccountMismatch
	}
	return runMailOp(ctx, p, accountID, func(opCtx context.Context, token *auth.AccessToken) (domainmail.ForwardSourceText, error) {
		return p.api.ReadForwardSourceText(opCtx, source, token)
	})
}

// ReadReplyContext fetches the source's addressing headers.
func (p *Provider) ReadReplyContext(
	ctx context.Context,
	accountID shared.AccountID,
	source domainmail.ReplySource,
) (domainmail.ReplyContext, error) {
	if source.AccountID() != accountID {
		return domainmail.ReplyContext{}, appshared.ErrAccountMismatch
	}
	return runMailOp(ctx, p, accountID, func(opCtx context.Context, token *auth.AccessToken) (domainmail.ReplyContext, error) {
		return p.api.ReadReplyContext(opCtx, source, token)
	})
}

// SetReplyAllDraftRecipients sets and confirms the draft's recipients without retrying.
func (p *Provider) SetReplyAllDraftRecipients(
	ctx context.Context,
	accountID shared.AccountID,
	draftID shared.MessageID,
	recipients domainmail.ReplyAllRecipients,
) error {
	_, err := runMailOp(ctx, p, accountID, func(opCtx context.Context, token *auth.AccessToken) (struct{}, error) {
		return struct{}{}, p.api.SetReplyAllDraftRecipients(opCtx, draftID, recipients, token)
	})
	return err
}

// CreateReplyAllDraft creates one reply-all draft without retrying.
func (p *Provider) CreateReplyAllDraft(
	ctx context.Context,
	accountID shared.AccountID,
	draft domainmail.ReplyAllDraft,
) (shared.MessageID, error) {
	if draft.Source().AccountID() != accountID {
		return shared.MessageID{}, appshared.ErrAccountMismatch
	}
	return runSendOp(ctx, p, accountID, func(opCtx context.Context, token *auth.AccessToken) (shared.MessageID, error) {
		return p.api.CreateReplyAllDraft(opCtx, draft, token)
	})
}

// CreateForwardDraft creates one forward draft without retrying.
func (p *Provider) CreateForwardDraft(
	ctx context.Context,
	accountID shared.AccountID,
	submission domainmail.ForwardSubmission,
) (shared.MessageID, error) {
	if submission.Source().AccountID() != accountID {
		return shared.MessageID{}, appshared.ErrAccountMismatch
	}
	return runSendOp(ctx, p, accountID, func(opCtx context.Context, token *auth.AccessToken) (shared.MessageID, error) {
		return p.api.CreateForwardDraft(opCtx, submission, token)
	})
}

// SendDraft dispatches a previously created draft without retrying.
func (p *Provider) SendDraft(
	ctx context.Context,
	accountID shared.AccountID,
	draftID shared.MessageID,
) error {
	_, err := runSendOp(ctx, p, accountID, func(opCtx context.Context, token *auth.AccessToken) (struct{}, error) {
		return struct{}{}, p.api.SendDraft(opCtx, draftID, token)
	})
	return err
}

func (p *Provider) runFolderWriteOp(
	ctx context.Context,
	accountID shared.AccountID,
	op func(opCtx context.Context, token *auth.AccessToken) (wire.FolderWriteResult, error),
) (domainmail.FolderReference, error) {
	res, err := runtime.Run(ctx, p.coordinator, func(opCtx context.Context) (domainmail.FolderReference, error) {
		token, err := p.ensureAccessToken(opCtx, accountID)
		if err != nil {
			return domainmail.FolderReference{}, mapMailAccessTokenError(err)
		}
		writeRes, err := op(opCtx, token)
		if err != nil {
			p.invalidateOnRejectedToken(accountID, token, err)
			return domainmail.FolderReference{}, mapMailGraphError(err)
		}
		return p.finishFolderWriteResult(accountID, token, writeRes)
	})
	return res, mapRuntimeError(err)
}

func runMailOp[T any](
	ctx context.Context,
	p *Provider,
	accountID shared.AccountID,
	op func(opCtx context.Context, token *auth.AccessToken) (T, error),
) (T, error) {
	return runTokenOp(ctx, p, accountID, mapMailAccessTokenError, mapMailGraphError, op)
}

func runSendOp[T any](
	ctx context.Context,
	p *Provider,
	accountID shared.AccountID,
	op func(opCtx context.Context, token *auth.AccessToken) (T, error),
) (T, error) {
	return runTokenOp(ctx, p, accountID, mapSendAccessTokenError, mapSendGraphError, op)
}

func (p *Provider) finishFolderWriteResult(
	accountID shared.AccountID,
	token *auth.AccessToken,
	writeRes wire.FolderWriteResult,
) (domainmail.FolderReference, error) {
	if writeRes.InvalidateAccessToken {
		p.session.InvalidateAccessTokenIfCurrent(accountID, token)
	}
	if writeRes.Err != nil {
		p.invalidateOnRejectedToken(accountID, token, writeRes.Err)
		return domainmail.FolderReference{}, mapMailGraphError(writeRes.Err)
	}
	return writeRes.Folder, nil
}

func convertFolderHierarchy(snap wire.FolderHierarchySnapshot) (appmail.FolderHierarchySnapshot, error) {
	entries := make([]appmail.FolderHierarchyEntry, 0, len(snap.Entries))
	for _, entry := range snap.Entries {
		var kind appmail.FolderHierarchyEntryKind
		switch entry.Kind {
		case wire.FolderHierarchyOrdinary:
			kind = appmail.FolderEntryOrdinaryMail
		case wire.FolderHierarchySearch:
			kind = appmail.FolderEntrySearch
		case wire.FolderHierarchyUnsupported:
			kind = appmail.FolderEntryUnsupported
		default:
			return appmail.FolderHierarchySnapshot{}, transport.ErrInvalidResponse
		}
		entries = append(entries, appmail.NewFolderHierarchyEntry(
			entry.Reference,
			entry.Parent,
			entry.IsHidden,
			kind,
		))
	}
	converted, err := appmail.NewFolderHierarchySnapshot(snap.AccountID, snap.MailboxRoot, entries)
	if err != nil {
		return appmail.FolderHierarchySnapshot{}, transport.ErrInvalidResponse
	}
	return converted, nil
}

func mapMailAccessTokenError(err error) error {
	switch {
	case errors.Is(err, auth.ErrSignInRequired),
		errors.Is(err, auth.ErrSignInExpired),
		errors.Is(err, auth.ErrAccessTokenRejected):
		return appshared.ErrSignInRequired
	case errors.Is(err, auth.ErrAccountMismatch):
		return appshared.ErrAccountMismatch
	case errors.Is(err, auth.ErrAccessDenied):
		return appshared.ErrAccessDenied
	case errors.Is(err, auth.ErrCredentialStoreUnavailable):
		return appshared.ErrCredentialStoreUnavailable
	default:
		return appshared.ErrServiceUnavailable
	}
}

func mapSendAccessTokenError(err error) error {
	switch {
	case errors.Is(err, auth.ErrSignInRequired),
		errors.Is(err, auth.ErrSignInExpired),
		errors.Is(err, auth.ErrAccessTokenRejected):
		return appshared.ErrSignInRequired
	case errors.Is(err, auth.ErrAccountMismatch):
		return appshared.ErrAccountMismatch
	case errors.Is(err, auth.ErrAccessDenied):
		return appmail.ErrSendPermissionRequired
	default:
		return appshared.ErrServiceUnavailable
	}
}

func mapMailGraphError(err error) error {
	var rlErr *transport.RateLimitError
	if errors.As(err, &rlErr) {
		return &appshared.RateLimitedError{RetryAfter: rlErr.RetryAfter}
	}
	switch {
	case errors.Is(err, transport.ErrAccessTokenRejected):
		return appshared.ErrSignInRequired
	case errors.Is(err, transport.ErrAccessDenied):
		return appshared.ErrAccessDenied
	case errors.Is(err, transport.ErrSearchRejected):
		return appshared.ErrUnsupportedOperation
	case errors.Is(err, transport.ErrDeltaCursorRejected):
		return appshared.ErrDeltaCursorRejected
	case errors.Is(err, transport.ErrFolderNotFound):
		return appmail.ErrFolderNotFound
	case errors.Is(err, transport.ErrMessageUpdateOutcomeUnknown):
		return appmail.ErrMessageUpdateOutcomeUnknown
	case errors.Is(err, transport.ErrFolderWriteOutcomeUnknown),
		errors.Is(err, transport.ErrFolderCreateOutcomeUnknownInvalidateAccessToken):
		return appmail.ErrFolderWriteOutcomeUnknown
	case errors.Is(err, transport.ErrReadReceiptRisk):
		return appmail.ErrReadReceiptRisk
	case errors.Is(err, transport.ErrResponseTooLarge),
		errors.Is(err, transport.ErrPaginationLimitExceeded):
		return appshared.ErrResourceLimitExceeded
	case errors.Is(err, transport.ErrInvalidResponse),
		errors.Is(err, transport.ErrUnsafeLink),
		errors.Is(err, transport.ErrInvalidRecord):
		return appshared.ErrInvalidResponse
	case errors.Is(err, transport.ErrMessageMoveOutcomeUnknown):
		return appmail.ErrMoveOutcomeUnknown
	case errors.Is(err, transport.ErrMessageCopyOutcomeUnknown):
		return appmail.ErrCopyOutcomeUnknown
	case errors.Is(err, transport.ErrMessagePermanentDeleteOutcomeUnknown):
		return appmail.ErrPermanentDeleteOutcomeUnknown
	case errors.Is(err, transport.ErrSenderClassificationOutcomeUnknown):
		return appmail.ErrSenderClassificationOutcomeUnknown
	case errors.Is(err, wire.ErrEmptyFolderTooLarge):
		return &appmail.EmptyFolderTooLargeError{Limit: wire.EmptyFolderMaxMessages}
	case errors.Is(err, transport.ErrMessageNotFound):
		return appmail.ErrMessageChanged
	case errors.Is(err, transport.ErrAttachmentNotFound):
		return appmail.ErrAttachmentNotFound
	case errors.Is(err, transport.ErrAttachmentTooLarge):
		return appmail.ErrAttachmentTooLarge
	case errors.Is(err, transport.ErrAttachmentUploadFailed):
		return appmail.ErrAttachmentUploadFailed
	case errors.Is(err, transport.ErrAttachmentUploadCanceled):
		return appmail.ErrAttachmentUploadCanceled
	case errors.Is(err, context.Canceled), errors.Is(err, context.DeadlineExceeded):
		return err
	default:
		return appshared.ErrServiceUnavailable
	}
}

func mapSendGraphError(err error) error {
	var rlErr *transport.RateLimitError
	if errors.As(err, &rlErr) {
		return &appshared.RateLimitedError{RetryAfter: rlErr.RetryAfter}
	}
	switch {
	case errors.Is(err, transport.ErrAccessTokenRejected):
		return appshared.ErrSignInRequired
	case errors.Is(err, transport.ErrAccessDenied):
		return appmail.ErrSendPermissionRequired
	case errors.Is(err, transport.ErrSenderRejected):
		return appmail.ErrSenderRejected
	case errors.Is(err, transport.ErrSendRejected):
		return appmail.ErrSendRejected
	case errors.Is(err, transport.ErrSendOutcomeUnknown):
		return appmail.ErrSendOutcomeUnknown
	case errors.Is(err, transport.ErrAttachmentNotFound):
		return appmail.ErrAttachmentNotFound
	case errors.Is(err, transport.ErrAttachmentTooLarge):
		return appmail.ErrAttachmentTooLarge
	case errors.Is(err, transport.ErrAttachmentUploadFailed):
		return appmail.ErrAttachmentUploadFailed
	case errors.Is(err, transport.ErrAttachmentUploadCanceled):
		return appmail.ErrAttachmentUploadCanceled
	case errors.Is(err, context.Canceled), errors.Is(err, context.DeadlineExceeded):
		return err
	default:
		return appshared.ErrServiceUnavailable
	}
}

// VerifiedSenders reads the signed-in user's profile and returns the addresses
// the account may send from, its mailbox first. It reads Graph on every call, so
// an alias the tenant removed after sign-in is neither offered nor accepted. It
// is a read, so the transport may retry a rate limit.
func (p *Provider) VerifiedSenders(ctx context.Context, accountID shared.AccountID) ([]domainmail.Recipient, error) {
	return runMailOp(ctx, p, accountID, func(opCtx context.Context, token *auth.AccessToken) ([]domainmail.Recipient, error) {
		profile, err := p.api.LoadProfile(opCtx, p.endpoints.GraphMe, token)
		if err != nil {
			return nil, err
		}
		if profile.ID() != accountID {
			return nil, transport.ErrInvalidRecord
		}
		return profile.VerifiedSenders(), nil
	})
}

// ListMasterCategories reads the mailbox category catalog from the v1.0
// endpoint. It is a read, so a rate limit may be retried by the transport.
func (p *Provider) ListMasterCategories(
	ctx context.Context,
	accountID shared.AccountID,
) ([]domainmail.MasterCategory, error) {
	return runMailOp(ctx, p, accountID, func(opCtx context.Context, token *auth.AccessToken) ([]domainmail.MasterCategory, error) {
		return p.api.ListMasterCategories(opCtx, token)
	})
}

// ListContacts reads the mailbox contacts from the v1.0 endpoint. It is a
// read, so a rate limit may be retried by the transport.
func (p *Provider) ListContacts(ctx context.Context, accountID shared.AccountID) ([]domainmail.Contact, error) {
	return runMailOp(ctx, p, accountID, func(opCtx context.Context, token *auth.AccessToken) ([]domainmail.Contact, error) {
		return p.api.ListContacts(opCtx, token)
	})
}

// SetMessageCategories replaces one message's categories without retrying and
// returns the list the server echoed back.
func (p *Provider) SetMessageCategories(
	ctx context.Context,
	folder domainmail.FolderReference,
	messageID shared.MessageID,
	categories []domainmail.CategoryName,
) ([]domainmail.CategoryName, error) {
	return runMailOp(ctx, p, folder.AccountID(), func(opCtx context.Context, token *auth.AccessToken) ([]domainmail.CategoryName, error) {
		return p.api.SetMessageCategories(opCtx, messageID, categories, token)
	})
}
