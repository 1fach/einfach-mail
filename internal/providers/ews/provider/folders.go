package provider

import (
	"context"
	"errors"
	"fmt"
	"slices"

	appmail "einfach-mail/internal/application/mail"
	appshared "einfach-mail/internal/application/shared"
	domainaccount "einfach-mail/internal/domain/account"
	domainmail "einfach-mail/internal/domain/mail"
	domainshared "einfach-mail/internal/domain/shared"
	"einfach-mail/internal/providers/ews"
	"einfach-mail/internal/providers/ews/wire"
)

const (
	maxFolderHierarchyPages = 100
	maxFolders              = 10_000
	maxSyncStateBytes       = 128 * 1024
)

var coreWellKnownKinds = []struct {
	distID string
	kind   domainmail.FolderKind // 0 for msgfolderroot
}{
	{distID: "msgfolderroot"},
	{distID: "inbox", kind: domainmail.FolderKindInbox},
	{distID: "sentitems", kind: domainmail.FolderKindSentItems},
	{distID: "drafts", kind: domainmail.FolderKindDrafts},
	{distID: "deleteditems", kind: domainmail.FolderKindDeletedItems},
	{distID: "junkemail", kind: domainmail.FolderKindJunkEmail},
}

// MailCapabilities implements [appmail.MailProvider].
func (p *Provider) MailCapabilities(
	_ context.Context,
	accountID domainshared.AccountID,
) (domainaccount.MailCapabilities, error) {
	session, err := p.requireSession(accountID)
	if err != nil {
		return domainaccount.MailCapabilities{}, err
	}
	return CapabilitiesForVersion(session.ews.Version()).Mail(), nil
}

// FolderDelta implements [appmail.MailProvider]. Exchange Web Services has no
// folder hierarchy delta this client uses, so every sync lists the folders.
func (p *Provider) FolderDelta(
	context.Context,
	domainshared.AccountID,
	domainshared.Option[domainmail.FolderDeltaCursor],
) (domainmail.FolderDeltaRound, error) {
	return domainmail.FolderDeltaRound{}, appshared.ErrUnsupportedOperation
}

// FolderUnreadCount implements [appmail.MailProvider]. A folder listing reports
// every unread count, so no single-folder read exists.
func (p *Provider) FolderUnreadCount(
	context.Context,
	domainmail.FolderReference,
) (domainshared.Option[domainmail.UnreadCount], error) {
	return domainshared.None[domainmail.UnreadCount](), appshared.ErrUnsupportedOperation
}

// ListFolders implements [appmail.MailProvider].
func (p *Provider) ListFolders(ctx context.Context, accountID domainshared.AccountID) ([]domainmail.Folder, error) {
	session, err := p.requireSession(accountID)
	if err != nil {
		return nil, err
	}
	if _, _, err := session.resolveWellKnownBatch1(ctx); err != nil {
		return nil, mapSessionReadError(err)
	}
	wireFolders, err := session.syncFolderHierarchy(ctx)
	if err != nil {
		return nil, mapSessionReadError(err)
	}
	rootID := session.rootFolderID()
	out := make([]domainmail.Folder, 0, len(wireFolders))
	for _, wf := range wireFolders {
		if wf.Hidden() || !wf.IsMail() || wf.FolderID.ID == "" || wf.FolderID.ID == rootID.Value() {
			continue
		}
		folder, err := toDomainFolder(accountID, rootID, wf)
		if err != nil {
			return nil, err
		}
		out = append(out, folder)
	}
	return out, nil
}

// FreshFolderHierarchy implements [appmail.MailProvider].
func (p *Provider) FreshFolderHierarchy(
	ctx context.Context,
	accountID domainshared.AccountID,
) (appmail.FolderHierarchySnapshot, error) {
	session, err := p.requireSession(accountID)
	if err != nil {
		return appmail.FolderHierarchySnapshot{}, err
	}
	if _, _, err := session.resolveWellKnownBatch1(ctx); err != nil {
		return appmail.FolderHierarchySnapshot{}, mapSessionReadError(err)
	}
	wireFolders, err := session.syncFolderHierarchy(ctx)
	if err != nil {
		return appmail.FolderHierarchySnapshot{}, mapSessionReadError(err)
	}
	rootID := session.rootFolderID()
	if rootID.Value() == "" {
		return appmail.FolderHierarchySnapshot{}, appshared.ErrInvalidResponse
	}
	mailboxRoot := domainmail.NewFolderReference(accountID, rootID)

	entries := make([]appmail.FolderHierarchyEntry, 0, len(wireFolders))
	for _, wf := range wireFolders {
		if wf.FolderID.ID == "" || wf.FolderID.ID == rootID.Value() {
			continue
		}
		ref, parent, err := folderRefs(accountID, rootID, wf)
		if err != nil {
			return appmail.FolderHierarchySnapshot{}, err
		}
		entries = append(entries, appmail.NewFolderHierarchyEntry(
			ref,
			parent,
			wf.Hidden(),
			hierarchyEntryKind(wf),
		))
	}
	snapshot, err := appmail.NewFolderHierarchySnapshot(accountID, mailboxRoot, entries)
	if err != nil {
		return appmail.FolderHierarchySnapshot{}, fmt.Errorf("%w: %w", appshared.ErrInvalidResponse, err)
	}
	return snapshot, nil
}

// CreateFolder implements [appmail.MailProvider].
func (p *Provider) CreateFolder(
	ctx context.Context,
	accountID domainshared.AccountID,
	request appmail.FolderCreateRequest,
) (domainmail.FolderReference, error) {
	session, err := p.requireSession(accountID)
	if err != nil {
		return domainmail.FolderReference{}, err
	}
	var parentID wire.BaseFolderID = wire.Distinguished("msgfolderroot")
	if parent, ok := request.Parent.Get(); ok {
		if parent.AccountID() != accountID {
			return domainmail.FolderReference{}, appshared.ErrAccountMismatch
		}
		parentID = wire.FolderID{ID: parent.FolderID().Value()}
	}

	resp, err := ews.Call[wire.FolderResponse](ctx, session.ews, wire.CreateFolder{
		Parent:      parentID,
		DisplayName: request.DisplayName.Value(),
		FolderClass: "IPF.Note",
	})
	if err != nil {
		return domainmail.FolderReference{}, mapFolderWriteError(err)
	}
	msg, err := resp.Messages.Single()
	if err != nil {
		return domainmail.FolderReference{}, appmail.ErrFolderWriteOutcomeUnknown
	}
	if msgErr := msg.Err(); msgErr != nil {
		return domainmail.FolderReference{}, mapFolderResponseError(msgErr)
	}
	created, err := msg.Folders.Single()
	if err != nil || created.FolderID.ID == "" {
		return domainmail.FolderReference{}, appmail.ErrFolderWriteOutcomeUnknown
	}
	session.rememberFolder(created)
	fid, err := domainshared.NewFolderID(created.FolderID.ID)
	if err != nil {
		return domainmail.FolderReference{}, appmail.ErrFolderWriteOutcomeUnknown
	}
	return domainmail.NewFolderReference(accountID, fid), nil
}

// RenameFolder implements [appmail.MailProvider].
func (p *Provider) RenameFolder(
	ctx context.Context,
	accountID domainshared.AccountID,
	request appmail.FolderRenameRequest,
	expectedParent domainmail.FolderReference,
) (domainmail.FolderReference, error) {
	session, err := p.requireSession(accountID)
	if err != nil {
		return domainmail.FolderReference{}, err
	}
	if request.Folder.AccountID() != accountID || expectedParent.AccountID() != accountID {
		return domainmail.FolderReference{}, appshared.ErrAccountMismatch
	}
	folderID := request.Folder.FolderID().Value()
	changeKey := session.folderChangeKey(folderID)
	if changeKey == "" {
		refreshed, err := session.fetchSingleFolder(ctx, folderID)
		if err != nil {
			return domainmail.FolderReference{}, mapFolderReadForWriteError(err)
		}
		if !folderParentMatches(refreshed, expectedParent.FolderID().Value()) {
			return domainmail.FolderReference{}, appmail.ErrFolderHierarchyChanged
		}
		changeKey = refreshed.FolderID.ChangeKey
	}

	updated, err := p.tryUpdateFolderName(ctx, session, folderID, changeKey, request.DisplayName.Value())
	var stale *staleFolderKeyError
	if errors.As(err, &stale) {
		// Stale ChangeKey rejected pre-execution: refresh once and retry.
		refreshed, refreshErr := session.fetchSingleFolder(ctx, folderID)
		if refreshErr != nil {
			return domainmail.FolderReference{}, mapFolderReadForWriteError(refreshErr)
		}
		if !folderParentMatches(refreshed, expectedParent.FolderID().Value()) {
			return domainmail.FolderReference{}, appmail.ErrFolderHierarchyChanged
		}
		updated, err = p.tryUpdateFolderName(ctx, session, folderID, refreshed.FolderID.ChangeKey, request.DisplayName.Value())
	}
	if errors.As(err, &stale) {
		return domainmail.FolderReference{}, mapFolderResponseError(stale.cause)
	}
	if err != nil {
		return domainmail.FolderReference{}, err
	}
	session.rememberFolder(updated)
	fid, err := domainshared.NewFolderID(updated.FolderID.ID)
	if err != nil {
		return domainmail.FolderReference{}, appmail.ErrFolderWriteOutcomeUnknown
	}
	return domainmail.NewFolderReference(accountID, fid), nil
}

func (p *Provider) tryUpdateFolderName(
	ctx context.Context,
	session *accountSession,
	folderID, changeKey, displayName string,
) (wire.Folder, error) {
	if changeKey == "" {
		return wire.Folder{}, appmail.ErrFolderHierarchyChanged
	}
	resp, err := ews.Call[wire.FolderResponse](ctx, session.ews, wire.UpdateFolder{
		Folder:      wire.FolderID{ID: folderID, ChangeKey: changeKey},
		DisplayName: displayName,
	})
	if err != nil {
		return wire.Folder{}, mapFolderWriteError(err)
	}
	msg, err := resp.Messages.Single()
	if err != nil {
		return wire.Folder{}, appmail.ErrFolderWriteOutcomeUnknown
	}
	if msgErr := msg.Err(); msgErr != nil {
		if isStaleFolderKeyError(msgErr) {
			return wire.Folder{}, &staleFolderKeyError{cause: msgErr}
		}
		return wire.Folder{}, mapFolderResponseError(msgErr)
	}
	updated, err := msg.Folders.Single()
	if err != nil || updated.FolderID.ID == "" {
		return wire.Folder{}, appmail.ErrFolderWriteOutcomeUnknown
	}
	return updated, nil
}

// MoveFolder implements [appmail.MailProvider].
func (p *Provider) MoveFolder(
	ctx context.Context,
	accountID domainshared.AccountID,
	request appmail.FolderMoveRequest,
) (domainmail.FolderReference, error) {
	session, err := p.requireSession(accountID)
	if err != nil {
		return domainmail.FolderReference{}, err
	}
	if request.Folder.AccountID() != accountID || request.Destination.AccountID() != accountID {
		return domainmail.FolderReference{}, appshared.ErrAccountMismatch
	}
	resp, err := ews.Call[wire.FolderResponse](ctx, session.ews, wire.MoveFolder{
		Destination: wire.FolderID{ID: request.Destination.FolderID().Value()},
		Folders:     wire.FolderIDs{wire.FolderID{ID: request.Folder.FolderID().Value()}},
	})
	if err != nil {
		return domainmail.FolderReference{}, mapFolderWriteError(err)
	}
	msg, err := resp.Messages.Single()
	if err != nil {
		return domainmail.FolderReference{}, appmail.ErrFolderWriteOutcomeUnknown
	}
	if msgErr := msg.Err(); msgErr != nil {
		return domainmail.FolderReference{}, mapFolderResponseError(msgErr)
	}
	moved, err := msg.Folders.Single()
	if err != nil || moved.FolderID.ID == "" {
		return domainmail.FolderReference{}, appmail.ErrFolderWriteOutcomeUnknown
	}
	session.rememberFolder(moved)
	fid, err := domainshared.NewFolderID(moved.FolderID.ID)
	if err != nil {
		return domainmail.FolderReference{}, appmail.ErrFolderWriteOutcomeUnknown
	}
	return domainmail.NewFolderReference(accountID, fid), nil
}

// DeleteFolder implements [appmail.MailProvider]. It moves the folder, with its
// messages and subfolders, to Deleted Items with DeleteType MoveToDeletedItems,
// so the user can recover it. The request is sent once and never replayed.
func (p *Provider) DeleteFolder(
	ctx context.Context,
	accountID domainshared.AccountID,
	folder domainmail.FolderReference,
) error {
	session, err := p.requireSession(accountID)
	if err != nil {
		return err
	}
	if folder.AccountID() != accountID {
		return appshared.ErrAccountMismatch
	}
	resp, err := ews.Call[wire.SimpleResponse](ctx, session.ews, wire.DeleteFolder{
		Type:    wire.DeleteMoveToDeletedItems,
		Folders: wire.FolderIDs{wire.FolderID{ID: folder.FolderID().Value()}},
	})
	if err != nil {
		return mapFolderWriteError(err)
	}
	msg, err := resp.Messages.Single()
	if err != nil {
		return appmail.ErrFolderWriteOutcomeUnknown
	}
	if msgErr := msg.Err(); msgErr != nil {
		return mapFolderResponseError(msgErr)
	}
	session.forgetFolder(folder.FolderID().Value())
	return nil
}

// WellKnownFolder implements [appmail.MailProvider].
func (p *Provider) WellKnownFolder(
	ctx context.Context,
	accountID domainshared.AccountID,
	kind domainmail.FolderKind,
) (domainmail.FolderReference, bool, error) {
	session, err := p.requireSession(accountID)
	if err != nil {
		return domainmail.FolderReference{}, false, err
	}
	if !kind.Valid() {
		return domainmail.FolderReference{}, false, nil
	}
	if kind == domainmail.FolderKindArchive {
		folderID, found, err := session.probeArchiveFolder(ctx)
		if err != nil {
			return domainmail.FolderReference{}, false, mapSessionReadError(err)
		}
		if !found {
			return domainmail.FolderReference{}, false, nil
		}
		return domainmail.NewFolderReference(accountID, folderID), true, nil
	}
	distID := distinguishedIDForKind(kind)
	resp, err := ews.Call[wire.FolderResponse](ctx, session.ews, wire.GetFolder{
		IDs: wire.FolderIDs{wire.Distinguished(distID)},
	})
	if err != nil {
		if wire.IsFolderUnavailable(err) {
			return domainmail.FolderReference{}, false, nil
		}
		return domainmail.FolderReference{}, false, mapSessionReadError(err)
	}
	msg, err := resp.Messages.Single()
	if err != nil {
		return domainmail.FolderReference{}, false, appshared.ErrInvalidResponse
	}
	if msgErr := msg.Err(); msgErr != nil {
		if wire.IsFolderUnavailable(msgErr) {
			return domainmail.FolderReference{}, false, nil
		}
		return domainmail.FolderReference{}, false, mapSessionReadError(msgErr)
	}
	wf, err := msg.Folders.Single()
	if err != nil || wf.FolderID.ID == "" {
		return domainmail.FolderReference{}, false, appshared.ErrInvalidResponse
	}
	session.rememberFolder(wf)
	fid, err := domainshared.NewFolderID(wf.FolderID.ID)
	if err != nil {
		return domainmail.FolderReference{}, false, appshared.ErrInvalidResponse
	}
	return domainmail.NewFolderReference(accountID, fid), true, nil
}

// FolderKinds implements [appmail.MailProvider]. Batch 1 queries Exchange 2007
// SP1-safe core folder IDs; Batch 2 probes "archive" in a strictly isolated
// request so schema/not-found errors on older servers never break Batch 1.
func (p *Provider) FolderKinds(
	ctx context.Context,
	accountID domainshared.AccountID,
) (domainmail.FolderKindResolution, error) {
	session, err := p.requireSession(accountID)
	if err != nil {
		return domainmail.FolderKindResolution{}, err
	}
	resolution, _, err := session.resolveWellKnownBatch1(ctx)
	if err != nil {
		return domainmail.FolderKindResolution{}, mapSessionReadError(err)
	}
	archiveID, found, archiveErr := session.probeArchiveFolder(ctx)
	switch {
	case archiveErr != nil:
		// Transient failure leaves Archive unresolved rather than discarding Batch 1.
	case found:
		resolution.Assign(domainmail.FolderKindArchive, archiveID)
	default:
		resolution.ConfirmAbsent(domainmail.FolderKindArchive)
	}
	return resolution, nil
}

func (s *accountSession) resolveWellKnownBatch1(ctx context.Context) (domainmail.FolderKindResolution, domainshared.FolderID, error) {
	var resolution domainmail.FolderKindResolution
	resp, err := ews.Call[wire.FolderResponse](ctx, s.ews, wire.GetFolder{IDs: wire.CoreFolderIDs})
	if err != nil {
		return resolution, domainshared.FolderID{}, err
	}
	if len(resp.Messages.Items) != len(coreWellKnownKinds) {
		return resolution, domainshared.FolderID{}, appshared.ErrInvalidResponse
	}
	var rootID domainshared.FolderID
	for i, msg := range resp.Messages.Items {
		spec := coreWellKnownKinds[i]
		if msgErr := msg.Err(); msgErr != nil {
			if wire.IsFolderUnavailable(msgErr) && spec.kind != 0 {
				resolution.ConfirmAbsent(spec.kind)
				continue
			}
			if spec.kind == 0 {
				return resolution, domainshared.FolderID{}, msgErr
			}
			if isAccessDeniedCode(msgErr) {
				return resolution, domainshared.FolderID{}, msgErr
			}
			continue
		}
		wf, err := msg.Folders.Single()
		if err != nil || wf.FolderID.ID == "" {
			if spec.kind == 0 {
				return resolution, domainshared.FolderID{}, appshared.ErrInvalidResponse
			}
			continue
		}
		s.rememberFolder(wf)
		fid, err := domainshared.NewFolderID(wf.FolderID.ID)
		if err != nil {
			continue
		}
		if spec.kind == 0 {
			rootID = fid
		} else {
			resolution.Assign(spec.kind, fid)
		}
	}
	if rootID.Value() == "" {
		return resolution, domainshared.FolderID{}, appshared.ErrInvalidResponse
	}
	s.stateMu.Lock()
	s.mailboxRootID = rootID
	for kind, fid := range resolution.Assignments() {
		s.wellKnownFolders[kind] = fid
	}
	s.stateMu.Unlock()
	return resolution, rootID, nil
}

func (s *accountSession) probeArchiveFolder(ctx context.Context) (domainshared.FolderID, bool, error) {
	resp, err := ews.Call[wire.FolderResponse](ctx, s.ews, wire.ArchiveFolderProbe())
	if err != nil {
		if wire.IsFolderUnavailable(err) {
			return domainshared.FolderID{}, false, nil
		}
		return domainshared.FolderID{}, false, err
	}
	msg, err := resp.Messages.Single()
	if err != nil {
		return domainshared.FolderID{}, false, appshared.ErrInvalidResponse
	}
	if msgErr := msg.Err(); msgErr != nil {
		if wire.IsFolderUnavailable(msgErr) {
			return domainshared.FolderID{}, false, nil
		}
		return domainshared.FolderID{}, false, msgErr
	}
	wf, err := msg.Folders.Single()
	if err != nil || wf.FolderID.ID == "" {
		return domainshared.FolderID{}, false, appshared.ErrInvalidResponse
	}
	s.rememberFolder(wf)
	fid, err := domainshared.NewFolderID(wf.FolderID.ID)
	if err != nil {
		return domainshared.FolderID{}, false, appshared.ErrInvalidResponse
	}
	s.stateMu.Lock()
	s.wellKnownFolders[domainmail.FolderKindArchive] = fid
	s.stateMu.Unlock()
	return fid, true, nil
}

func (s *accountSession) syncFolderHierarchy(ctx context.Context) ([]wire.Folder, error) {
	for resetAttempt := range 2 {
		s.stateMu.Lock()
		syncState := s.folderSyncState
		snapshot := cloneFolderMap(s.folders)
		s.stateMu.Unlock()

		nextState, updated, invalidState, err := s.runFolderSyncPages(ctx, syncState, snapshot)
		if err != nil {
			return nil, err
		}
		if invalidState && resetAttempt == 0 {
			s.stateMu.Lock()
			s.folderSyncState = ""
			s.folders = map[string]wire.Folder{}
			s.stateMu.Unlock()
			continue
		}
		if invalidState {
			return nil, appshared.ErrInvalidResponse
		}

		s.stateMu.Lock()
		s.folderSyncState = nextState
		s.folders = updated
		for _, f := range updated {
			if f.FolderID.ChangeKey != "" {
				s.folderChangeKeys[f.FolderID.ID] = f.FolderID.ChangeKey
			}
		}
		s.stateMu.Unlock()

		out := make([]wire.Folder, 0, len(updated))
		for _, f := range updated {
			out = append(out, f)
		}
		slices.SortFunc(out, func(a, b wire.Folder) int {
			if a.FolderID.ID < b.FolderID.ID {
				return -1
			}
			if a.FolderID.ID > b.FolderID.ID {
				return 1
			}
			return 0
		})
		return out, nil
	}
	return nil, appshared.ErrInvalidResponse
}

func (s *accountSession) runFolderSyncPages(
	ctx context.Context,
	syncState string,
	folders map[string]wire.Folder,
) (string, map[string]wire.Folder, bool, error) {
	seenStates := map[string]bool{}
	for range maxFolderHierarchyPages {
		resp, err := ews.Call[wire.SyncFolderHierarchyResponse](ctx, s.ews, wire.SyncFolderHierarchy{
			SyncState: syncState,
		})
		if err != nil {
			return "", nil, false, err
		}
		msg, err := resp.Messages.Single()
		if err != nil {
			return "", nil, false, appshared.ErrInvalidResponse
		}
		if msgErr := msg.Err(); msgErr != nil {
			if wire.HasCode(msgErr, wire.CodeInvalidSyncStateData) {
				return "", nil, true, nil
			}
			return "", nil, false, msgErr
		}
		if len(msg.SyncState) > maxSyncStateBytes {
			return "", nil, false, appshared.ErrResourceLimitExceeded
		}
		if !msg.IncludesLastFolderInRange && (msg.SyncState == "" || seenStates[msg.SyncState]) {
			return "", nil, false, appshared.ErrRepeatedCursor
		}
		seenStates[msg.SyncState] = true

		for _, change := range msg.Changes.Items {
			applyFolderChange(folders, change)
			if len(folders) > maxFolders {
				return "", nil, false, appshared.ErrResourceLimitExceeded
			}
		}
		syncState = msg.SyncState
		if msg.IncludesLastFolderInRange {
			return syncState, folders, false, nil
		}
	}
	return "", nil, false, appshared.ErrPageLimitExceeded
}

func applyFolderChange(folders map[string]wire.Folder, change wire.FolderChange) {
	switch change.Kind() {
	case wire.ChangeDelete:
		if change.FolderID != nil && change.FolderID.ID != "" {
			delete(folders, change.FolderID.ID)
		}
	case wire.ChangeCreate, wire.ChangeUpdate:
		if f, ok := change.Folder(); ok && f.FolderID.ID != "" {
			folders[f.FolderID.ID] = f
		}
	}
}

func (s *accountSession) fetchSingleFolder(ctx context.Context, folderID string) (wire.Folder, error) {
	resp, err := ews.Call[wire.FolderResponse](ctx, s.ews, wire.GetFolder{
		IDs: wire.FolderIDs{wire.FolderID{ID: folderID}},
	})
	if err != nil {
		return wire.Folder{}, err
	}
	msg, err := resp.Messages.Single()
	if err != nil {
		return wire.Folder{}, appshared.ErrInvalidResponse
	}
	if msgErr := msg.Err(); msgErr != nil {
		return wire.Folder{}, msgErr
	}
	f, err := msg.Folders.Single()
	if err != nil || f.FolderID.ID == "" {
		return wire.Folder{}, appshared.ErrInvalidResponse
	}
	s.rememberFolder(f)
	return f, nil
}

func (s *accountSession) rootFolderID() domainshared.FolderID {
	s.stateMu.Lock()
	defer s.stateMu.Unlock()
	return s.mailboxRootID
}

func cloneFolderMap(src map[string]wire.Folder) map[string]wire.Folder {
	dst := make(map[string]wire.Folder, len(src))
	for k, v := range src {
		dst[k] = v
	}
	return dst
}

func folderRefs(
	accountID domainshared.AccountID,
	rootID domainshared.FolderID,
	wf wire.Folder,
) (domainmail.FolderReference, domainshared.Option[domainmail.FolderReference], error) {
	fid, err := domainshared.NewFolderID(wf.FolderID.ID)
	if err != nil {
		return domainmail.FolderReference{}, domainshared.None[domainmail.FolderReference](), appshared.ErrInvalidResponse
	}
	ref := domainmail.NewFolderReference(accountID, fid)
	parent := domainshared.None[domainmail.FolderReference]()
	if wf.ParentFolderID != nil && wf.ParentFolderID.ID != "" && wf.ParentFolderID.ID != rootID.Value() {
		pid, err := domainshared.NewFolderID(wf.ParentFolderID.ID)
		if err != nil {
			return domainmail.FolderReference{}, domainshared.None[domainmail.FolderReference](), appshared.ErrInvalidResponse
		}
		parent = domainshared.Some(domainmail.NewFolderReference(accountID, pid))
	}
	return ref, parent, nil
}

func toDomainFolder(
	accountID domainshared.AccountID,
	rootID domainshared.FolderID,
	wf wire.Folder,
) (domainmail.Folder, error) {
	ref, parent, err := folderRefs(accountID, rootID, wf)
	if err != nil {
		return domainmail.Folder{}, err
	}
	folder, err := domainmail.NewFolder(ref, parent, wf.DisplayName)
	if err != nil {
		return domainmail.Folder{}, fmt.Errorf("%w: %w", appshared.ErrInvalidResponse, err)
	}
	unread := domainmail.UnreadCount(max(0, wf.UnreadCount))
	return folder.WithUnreadCount(domainshared.Some(unread)), nil
}

func hierarchyEntryKind(wf wire.Folder) appmail.FolderHierarchyEntryKind {
	if wf.XMLName.Local == "SearchFolder" {
		return appmail.FolderEntrySearch
	}
	if wf.IsMail() {
		return appmail.FolderEntryOrdinaryMail
	}
	return appmail.FolderEntryUnsupported
}

func distinguishedIDForKind(kind domainmail.FolderKind) string {
	switch kind {
	case domainmail.FolderKindInbox:
		return "inbox"
	case domainmail.FolderKindSentItems:
		return "sentitems"
	case domainmail.FolderKindDrafts:
		return "drafts"
	case domainmail.FolderKindArchive:
		return "archive"
	case domainmail.FolderKindDeletedItems:
		return "deleteditems"
	case domainmail.FolderKindJunkEmail:
		return "junkemail"
	default:
		return ""
	}
}

func folderParentMatches(wf wire.Folder, expectedParentID string) bool {
	if wf.ParentFolderID == nil {
		return false
	}
	return wf.ParentFolderID.ID == expectedParentID
}

// staleFolderKeyError is a ChangeKey Exchange rejected before it ran the
// update, so RenameFolder may refresh the key and send once more.
type staleFolderKeyError struct{ cause error }

func (e *staleFolderKeyError) Error() string { return e.cause.Error() }

func (e *staleFolderKeyError) Unwrap() error { return e.cause }

func isStaleFolderKeyError(err error) bool {
	return wire.HasCode(err, "ErrorIrresolvableConflict", "ErrorStaleObject", "ErrorInvalidChangeKey")
}

// mapFolderWriteError maps a transport or SOAP failure of a folder write.
// Anything that may follow a request the server received is an unknown
// outcome; a version refusal, which happens before any bytes exist, is not.
func mapFolderWriteError(err error) error {
	if isUncertainEWSWriteError(err) {
		return fmt.Errorf("%w: %w", appmail.ErrFolderWriteOutcomeUnknown, err)
	}
	if wire.HasCode(err, wire.CodeFolderNotFound) {
		return fmt.Errorf("%w: %w", appmail.ErrFolderNotFound, err)
	}
	return mapCommonError(err)
}

// mapFolderResponseError maps the error of a folder write's response message.
// A timeout or internal server error may follow an applied write, so it is an
// unknown outcome like a lost connection.
func mapFolderResponseError(err error) error {
	if wire.HasCode(err, wire.CodeTimeoutExpired, wire.CodeInternalServerError) || isUncertainEWSWriteError(err) {
		return fmt.Errorf("%w: %w", appmail.ErrFolderWriteOutcomeUnknown, err)
	}
	if wire.HasCode(err, wire.CodeFolderNotFound) {
		return fmt.Errorf("%w: %w", appmail.ErrFolderNotFound, err)
	}
	if wire.HasCode(err, "ErrorFolderExists", "ErrorMoveCopyFailed", "ErrorInvalidOperation") {
		return fmt.Errorf("%w: %w", appmail.ErrFolderHierarchyChanged, err)
	}
	return mapCommonError(err)
}

func mapFolderReadForWriteError(err error) error {
	if wire.HasCode(err, wire.CodeFolderNotFound) {
		return fmt.Errorf("%w: %w", appmail.ErrFolderNotFound, err)
	}
	return mapCommonError(err)
}
