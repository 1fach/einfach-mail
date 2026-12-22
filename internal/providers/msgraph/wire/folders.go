package wire

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"math"

	"einfach-mail/internal/domain/mail"
	"einfach-mail/internal/domain/shared"
	"einfach-mail/internal/providers/msgraph/auth"
	"einfach-mail/internal/providers/msgraph/transport"
)

// folderKindPrecedence defines the request and ownership order for well-known folder aliases.
// Archive comes last so an alias pointing to another well-known folder keeps the earlier role.
var folderKindPrecedence = []mail.FolderKind{
	mail.FolderKindInbox,
	mail.FolderKindSentItems,
	mail.FolderKindDrafts,
	mail.FolderKindDeletedItems,
	mail.FolderKindJunkEmail,
	mail.FolderKindArchive,
}

// FolderHierarchyEntryKind classifies a Graph mailFolder entry in a fresh hierarchy snapshot.
type FolderHierarchyEntryKind int

const (
	FolderHierarchyOrdinary FolderHierarchyEntryKind = iota + 1
	FolderHierarchySearch
	FolderHierarchyUnsupported
)

// FolderHierarchyEntry represents one folder in a fresh Graph folder hierarchy snapshot.
type FolderHierarchyEntry struct {
	Reference mail.FolderReference
	Parent    shared.Option[mail.FolderReference]
	IsHidden  bool
	Kind      FolderHierarchyEntryKind
}

// FolderHierarchySnapshot holds the complete mailbox root sentinel and folder hierarchy entries.
type FolderHierarchySnapshot struct {
	AccountID   shared.AccountID
	MailboxRoot mail.FolderReference
	Entries     []FolderHierarchyEntry
}

// FolderCreateRequest specifies a root or child mail folder creation request.
type FolderCreateRequest struct {
	Parent      shared.Option[mail.FolderReference]
	DisplayName mail.FolderDisplayName
}

// FolderRenameRequest specifies a mail folder rename request and expected parent.
type FolderRenameRequest struct {
	Folder         mail.FolderReference
	DisplayName    mail.FolderDisplayName
	ExpectedParent mail.FolderReference
}

// FolderMoveRequest specifies a mail folder move request.
type FolderMoveRequest struct {
	Folder      mail.FolderReference
	Destination mail.FolderReference
}

// FolderWriteResult carries a folder write outcome plus whether the caller must invalidate the access token.
type FolderWriteResult struct {
	Folder                mail.FolderReference
	Err                   error
	InvalidateAccessToken bool
}

// ListFolders traverses visible root and descendant mail folders using BFS and pagination budgets.
func (a *API) ListFolders(
	ctx context.Context,
	accountID shared.AccountID,
	token *auth.AccessToken,
) ([]mail.Folder, error) {
	traversal := newPageTraversal(a, transport.ReadFolders, token)
	rootURL, err := a.authority.RootFoldersURL()
	if err != nil {
		return nil, err
	}
	roots, err := collectPages(ctx, traversal, rootURL, func(wf WireFolder) (shared.Option[mail.Folder], error) {
		return wf.ToDomain(accountID, shared.None[shared.FolderID]())
	})
	if err != nil {
		return nil, err
	}

	tree := folderTree{
		folders: []mail.Folder{},
		pending: []shared.FolderID{},
		seen:    map[string]struct{}{},
	}
	if err := tree.add(roots); err != nil {
		return nil, err
	}
	for len(tree.pending) > 0 {
		parentID := tree.pending[0]
		tree.pending = tree.pending[1:]

		childURL, err := a.authority.ChildFoldersURL(parentID.Value())
		if err != nil {
			return nil, err
		}
		children, err := collectPages(ctx, traversal, childURL, func(wf WireFolder) (shared.Option[mail.Folder], error) {
			return wf.ToDomain(accountID, shared.Some(parentID))
		})
		if err != nil {
			return nil, err
		}
		if err := tree.add(children); err != nil {
			return nil, err
		}
	}
	return tree.folders, nil
}

// WellKnownFolder resolves one well-known folder alias, returning None on HTTP 404.
func (a *API) WellKnownFolder(
	ctx context.Context,
	accountID shared.AccountID,
	kind mail.FolderKind,
	token *auth.AccessToken,
) (shared.Option[mail.FolderReference], error) {
	target, err := a.authority.WellKnownFolderURL(kind)
	if err != nil {
		return shared.None[mail.FolderReference](), err
	}
	body, found, err := a.transport.GetFolderAlias(ctx, target, token)
	if err != nil || !found {
		return shared.None[mail.FolderReference](), err
	}
	var wf WireFolder
	if err := json.Unmarshal(body, &wf); err != nil {
		return shared.None[mail.FolderReference](), transport.ErrInvalidResponse
	}
	folderOpt, err := wf.ToDomain(accountID, shared.None[shared.FolderID]())
	if err != nil {
		return shared.None[mail.FolderReference](), err
	}
	folder, ok := folderOpt.Get()
	if !ok {
		return shared.None[mail.FolderReference](), transport.ErrInvalidResponse
	}
	return shared.Some(folder.Reference()), nil
}

// ResolveFolderKinds resolves all well-known folder kinds in precedence order.
func (a *API) ResolveFolderKinds(
	ctx context.Context,
	token *auth.AccessToken,
) (mail.FolderKindResolution, error) {
	var resolution mail.FolderKindResolution
	for _, kind := range folderKindPrecedence {
		status, err := a.resolveSingleFolderKind(ctx, kind, token)
		if err != nil {
			return mail.FolderKindResolution{}, err
		}
		if id, ok := status.Assigned(); ok {
			resolution.Assign(kind, id)
		} else if status.IsAbsent() {
			resolution.ConfirmAbsent(kind)
		}
	}
	return resolution, nil
}

func (a *API) resolveSingleFolderKind(
	ctx context.Context,
	kind mail.FolderKind,
	token *auth.AccessToken,
) (mail.FolderKindStatus, error) {
	target, err := a.authority.FolderKindURL(kind)
	if err != nil {
		return mail.FolderKindStatus{}, err
	}
	body, found, err := a.transport.GetFolderAlias(ctx, target, token)
	if err != nil {
		if isToleratedAliasError(err) {
			return mail.FolderKindStatus{}, nil
		}
		return mail.FolderKindStatus{}, err
	}
	if !found {
		return mail.AbsentFolderKind(), nil
	}
	var wireID struct {
		ID *string `json:"id"`
	}
	if err := json.Unmarshal(body, &wireID); err != nil || wireID.ID == nil {
		return mail.FolderKindStatus{}, nil
	}
	folderID, err := shared.NewFolderID(*wireID.ID)
	if err != nil {
		return mail.FolderKindStatus{}, nil
	}
	return mail.AssignedFolderKind(folderID), nil
}

func isToleratedAliasError(err error) bool {
	return errors.Is(err, transport.ErrTransport) ||
		errors.Is(err, transport.ErrAccessDenied) ||
		errors.Is(err, transport.ErrInvalidResponse) ||
		errors.Is(err, transport.ErrInvalidRecord) ||
		errors.Is(err, transport.ErrResponseTooLarge)
}

// FreshFolderHierarchy fetches all folders (including hidden) and validates tree consistency
// and a single mailbox root sentinel.
func (a *API) FreshFolderHierarchy(
	ctx context.Context,
	accountID shared.AccountID,
	token *auth.AccessToken,
) (FolderHierarchySnapshot, error) {
	traversal := newPageTraversal(a, transport.ReadFolderHierarchy, token)
	rootURL, err := a.authority.FolderHierarchyRootURL()
	if err != nil {
		return FolderHierarchySnapshot{}, err
	}
	roots, err := collectPages(ctx, traversal, rootURL, wireHierarchyFolder.toRawRecord)
	if err != nil {
		return FolderHierarchySnapshot{}, err
	}

	hierarchy := newHierarchyCollector()
	if err := hierarchy.addRoots(roots); err != nil {
		return FolderHierarchySnapshot{}, err
	}
	for len(hierarchy.pending) > 0 {
		parentID := hierarchy.pending[0]
		hierarchy.pending = hierarchy.pending[1:]

		childURL, err := a.authority.FolderHierarchyChildrenURL(parentID.Value())
		if err != nil {
			return FolderHierarchySnapshot{}, err
		}
		children, err := collectPages(ctx, traversal, childURL, wireHierarchyFolder.toRawRecord)
		if err != nil {
			return FolderHierarchySnapshot{}, err
		}
		if err := hierarchy.addChildren(parentID, children); err != nil {
			return FolderHierarchySnapshot{}, err
		}
	}
	return hierarchy.intoSnapshot(accountID)
}

// CreateFolder creates a root or child mail folder and verifies the response identity and parent.
func (a *API) CreateFolder(
	ctx context.Context,
	accountID shared.AccountID,
	req FolderCreateRequest,
	token *auth.AccessToken,
) (FolderWriteResult, error) {
	displayName := req.DisplayName.Value()
	op := transport.PostFolderCreateRoot
	var target transport.URL
	var expectedParentID string
	var hasExpectedParent bool
	var err error

	if parent, ok := req.Parent.Get(); ok {
		op = transport.PostFolderCreateChild
		expectedParentID = parent.FolderID().Value()
		hasExpectedParent = true
		target, err = a.authority.FolderCreateChildURL(expectedParentID)
	} else {
		target, err = a.authority.FolderCreateRootURL()
	}
	if err != nil {
		return FolderWriteResult{}, err
	}

	payload, err := json.Marshal(struct {
		DisplayName string `json:"displayName"`
	}{DisplayName: displayName})
	if err != nil {
		return FolderWriteResult{}, transport.ErrInvalidResponse
	}

	body, err := a.transport.PostJSON(ctx, transport.PostJSONRequest{
		Operation: op,
		URL:       target,
		Body:      payload,
	}, token)
	if err != nil {
		if errors.Is(err, transport.ErrFolderCreateOutcomeUnknownInvalidateAccessToken) {
			return FolderWriteResult{
				Err:                   transport.ErrFolderWriteOutcomeUnknown,
				InvalidateAccessToken: true,
			}, nil
		}
		return FolderWriteResult{Err: err}, nil
	}

	ref, parseErr := parseFolderCreateResponse(folderCreateExpectation{
		accountID:         accountID,
		displayName:       displayName,
		parentID:          expectedParentID,
		hasExpectedParent: hasExpectedParent,
	}, body)
	return FolderWriteResult{Folder: ref, Err: parseErr}, nil
}

// RenameFolder renames a mail folder via PATCH and validates display name and parent folder ID.
func (a *API) RenameFolder(
	ctx context.Context,
	accountID shared.AccountID,
	req FolderRenameRequest,
	token *auth.AccessToken,
) (FolderWriteResult, error) {
	target, err := a.authority.FolderRenameURL(req.Folder.FolderID().Value())
	if err != nil {
		return FolderWriteResult{}, err
	}
	payload, err := json.Marshal(struct {
		DisplayName string `json:"displayName"`
	}{DisplayName: req.DisplayName.Value()})
	if err != nil {
		return FolderWriteResult{}, transport.ErrInvalidResponse
	}

	body, err := a.transport.PatchJSON(ctx, transport.PatchJSONRequest{
		Operation: transport.PatchFolderRename,
		URL:       target,
		Body:      payload,
	}, token)
	if err != nil {
		return classifyFolderWriteAuthError(err), nil
	}
	ref, parseErr := parseFolderRenameResponse(accountID, req.DisplayName.Value(), req.ExpectedParent.FolderID().Value(), body)
	return FolderWriteResult{Folder: ref, Err: parseErr}, nil
}

// MoveFolder moves a mail folder via POST /move and confirms destination parentFolderId.
func (a *API) MoveFolder(
	ctx context.Context,
	accountID shared.AccountID,
	req FolderMoveRequest,
	token *auth.AccessToken,
) (FolderWriteResult, error) {
	target, err := a.authority.FolderMoveURL(req.Folder.FolderID().Value())
	if err != nil {
		return FolderWriteResult{}, err
	}
	destID := req.Destination.FolderID().Value()
	payload, err := json.Marshal(struct {
		DestinationID string `json:"destinationId"`
	}{DestinationID: destID})
	if err != nil {
		return FolderWriteResult{}, transport.ErrInvalidResponse
	}

	body, err := a.transport.PostJSON(ctx, transport.PostJSONRequest{
		Operation: transport.PostFolderMove,
		URL:       target,
		Body:      payload,
	}, token)
	if err != nil {
		return classifyFolderWriteAuthError(err), nil
	}
	ref, parseErr := parseFolderMoveResponse(accountID, destID, body)
	return FolderWriteResult{Folder: ref, Err: parseErr}, nil
}

// DeleteFolder moves a mail folder, with its messages and subfolders, to
// Deleted Items via DELETE. Graph confirms it with 204 and no body; the caller
// has already refused any folder that is not recoverable by this call.
func (a *API) DeleteFolder(
	ctx context.Context,
	folder mail.FolderReference,
	token *auth.AccessToken,
) error {
	target, err := a.authority.FolderDeleteURL(folder.FolderID().Value())
	if err != nil {
		return err
	}
	return a.transport.DeleteFolder(ctx, target, token)
}

func classifyFolderWriteAuthError(err error) FolderWriteResult {
	if errors.Is(err, transport.ErrAccessTokenRejected) || errors.Is(err, transport.ErrAccessDenied) {
		return FolderWriteResult{
			Err:                   transport.ErrFolderWriteOutcomeUnknown,
			InvalidateAccessToken: true,
		}
	}
	return FolderWriteResult{Err: err}
}

type folderCreateExpectation struct {
	accountID         shared.AccountID
	displayName       string
	parentID          string
	hasExpectedParent bool
}

func parseFolderCreateResponse(
	exp folderCreateExpectation,
	body []byte,
) (mail.FolderReference, error) {
	var resp struct {
		ID             *string `json:"id"`
		DisplayName    *string `json:"displayName"`
		ParentFolderID *string `json:"parentFolderId"`
	}
	if err := json.Unmarshal(body, &resp); err != nil || resp.ID == nil || resp.DisplayName == nil {
		return mail.FolderReference{}, transport.ErrFolderWriteOutcomeUnknown
	}
	if *resp.DisplayName != exp.displayName {
		return mail.FolderReference{}, transport.ErrFolderWriteOutcomeUnknown
	}
	if exp.hasExpectedParent && (resp.ParentFolderID == nil || *resp.ParentFolderID != exp.parentID) {
		return mail.FolderReference{}, transport.ErrFolderWriteOutcomeUnknown
	}
	folderID, err := shared.NewFolderID(*resp.ID)
	if err != nil {
		return mail.FolderReference{}, transport.ErrFolderWriteOutcomeUnknown
	}
	return mail.NewFolderReference(exp.accountID, folderID), nil
}

func parseFolderRenameResponse(
	accountID shared.AccountID,
	expectedDisplayName string,
	expectedParentID string,
	body []byte,
) (mail.FolderReference, error) {
	var resp struct {
		ID             *string `json:"id"`
		DisplayName    *string `json:"displayName"`
		ParentFolderID *string `json:"parentFolderId"`
	}
	if err := json.Unmarshal(body, &resp); err != nil || resp.ID == nil || resp.DisplayName == nil || resp.ParentFolderID == nil {
		return mail.FolderReference{}, transport.ErrFolderWriteOutcomeUnknown
	}
	parentID, err := shared.NewFolderID(*resp.ParentFolderID)
	if err != nil || *resp.DisplayName != expectedDisplayName || parentID.Value() != expectedParentID {
		return mail.FolderReference{}, transport.ErrFolderWriteOutcomeUnknown
	}
	folderID, err := shared.NewFolderID(*resp.ID)
	if err != nil {
		return mail.FolderReference{}, transport.ErrFolderWriteOutcomeUnknown
	}
	return mail.NewFolderReference(accountID, folderID), nil
}

func parseFolderMoveResponse(
	accountID shared.AccountID,
	destinationID string,
	body []byte,
) (mail.FolderReference, error) {
	var resp struct {
		ID             *string `json:"id"`
		ParentFolderID *string `json:"parentFolderId"`
	}
	if err := json.Unmarshal(body, &resp); err != nil || resp.ID == nil || resp.ParentFolderID == nil {
		return mail.FolderReference{}, transport.ErrFolderWriteOutcomeUnknown
	}
	parentID, err := shared.NewFolderID(*resp.ParentFolderID)
	if err != nil || parentID.Value() != destinationID {
		return mail.FolderReference{}, transport.ErrFolderWriteOutcomeUnknown
	}
	folderID, err := shared.NewFolderID(*resp.ID)
	if err != nil {
		return mail.FolderReference{}, transport.ErrFolderWriteOutcomeUnknown
	}
	return mail.NewFolderReference(accountID, folderID), nil
}

// WireFolder represents one Graph mailFolder JSON item.
type WireFolder struct {
	ID              *string         `json:"id"`
	DisplayName     *string         `json:"displayName"`
	IsHidden        bool            `json:"isHidden"`
	UnreadItemCount json.RawMessage `json:"unreadItemCount"`
}

// ToDomain maps a Graph mailFolder into a domain mail.Folder, returning None for hidden folders.
func (wf WireFolder) ToDomain(
	accountID shared.AccountID,
	parentID shared.Option[shared.FolderID],
) (shared.Option[mail.Folder], error) {
	if wf.ID == nil || wf.DisplayName == nil {
		return shared.None[mail.Folder](), transport.ErrInvalidResponse
	}
	if wf.IsHidden {
		return shared.None[mail.Folder](), nil
	}
	folderID, err := shared.NewFolderID(*wf.ID)
	if err != nil {
		return shared.None[mail.Folder](), transport.ErrInvalidRecord
	}
	ref := mail.NewFolderReference(accountID, folderID)
	parentRef := shared.None[mail.FolderReference]()
	if pid, ok := parentID.Get(); ok {
		parentRef = shared.Some(mail.NewFolderReference(accountID, pid))
	}
	folder, err := mail.NewFolder(ref, parentRef, *wf.DisplayName)
	if err != nil {
		return shared.None[mail.Folder](), transport.ErrInvalidRecord
	}
	folder = folder.WithUnreadCount(parseUnreadCountOrUnknown(wf.UnreadItemCount))
	return shared.Some(folder), nil
}

// parseUnreadCountOrUnknown treats unreadItemCount as unknown when absent or outside 0..MaxUint32.
func parseUnreadCountOrUnknown(raw json.RawMessage) shared.Option[mail.UnreadCount] {
	if len(raw) == 0 {
		return shared.None[mail.UnreadCount]()
	}
	var count uint64
	if err := json.Unmarshal(raw, &count); err != nil || count > math.MaxUint32 {
		return shared.None[mail.UnreadCount]()
	}
	return shared.Some(mail.UnreadCount(count))
}

type folderTree struct {
	folders []mail.Folder
	pending []shared.FolderID
	seen    map[string]struct{}
}

func (t *folderTree) add(items []shared.Option[mail.Folder]) error {
	for _, item := range items {
		folder, ok := item.Get()
		if !ok {
			continue
		}
		fid := folder.Reference().FolderID()
		if _, dup := t.seen[fid.Value()]; dup {
			return transport.ErrInvalidRecord
		}
		t.seen[fid.Value()] = struct{}{}
		t.pending = append(t.pending, fid)
		t.folders = append(t.folders, folder)
	}
	return nil
}

type wireHierarchyFolder struct {
	ID             *string         `json:"id"`
	ParentFolderID *string         `json:"parentFolderId"`
	IsHidden       *bool           `json:"isHidden"`
	ODataType      json.RawMessage `json:"@odata.type"`
}

type rawHierarchyFolder struct {
	folderID       shared.FolderID
	parentID       shared.FolderID
	isHidden       bool
	typeAnnotation string
	hasType        bool
}

func (w wireHierarchyFolder) toRawRecord() (rawHierarchyFolder, error) {
	if w.ID == nil || w.ParentFolderID == nil || w.IsHidden == nil {
		return rawHierarchyFolder{}, transport.ErrInvalidResponse
	}
	folderID, err := shared.NewFolderID(*w.ID)
	if err != nil {
		return rawHierarchyFolder{}, transport.ErrInvalidResponse
	}
	parentID, err := shared.NewFolderID(*w.ParentFolderID)
	if err != nil {
		return rawHierarchyFolder{}, transport.ErrInvalidResponse
	}
	var typeAnnotation string
	var hasType bool
	if len(w.ODataType) > 0 {
		// Reject explicit JSON null for @odata.type so string fields never decode silently as empty.
		if bytes.Equal(bytes.TrimSpace(w.ODataType), []byte("null")) {
			return rawHierarchyFolder{}, transport.ErrInvalidResponse
		}
		if err := json.Unmarshal(w.ODataType, &typeAnnotation); err != nil {
			return rawHierarchyFolder{}, transport.ErrInvalidResponse
		}
		hasType = true
	}
	return rawHierarchyFolder{
		folderID:       folderID,
		parentID:       parentID,
		isHidden:       *w.IsHidden,
		typeAnnotation: typeAnnotation,
		hasType:        hasType,
	}, nil
}

func (r rawHierarchyFolder) kind() FolderHierarchyEntryKind {
	if !r.hasType || r.typeAnnotation == "#microsoft.graph.mailFolder" {
		return FolderHierarchyOrdinary
	}
	if r.typeAnnotation == "#microsoft.graph.mailSearchFolder" {
		return FolderHierarchySearch
	}
	return FolderHierarchyUnsupported
}

type hierarchyCollector struct {
	rootParentIDs map[string]shared.FolderID
	recordIndices map[string]int
	records       []rawHierarchyFolder
	pending       []shared.FolderID
}

func newHierarchyCollector() *hierarchyCollector {
	return &hierarchyCollector{
		rootParentIDs: map[string]shared.FolderID{},
		recordIndices: map[string]int{},
		records:       []rawHierarchyFolder{},
		pending:       []shared.FolderID{},
	}
}

func (h *hierarchyCollector) addRoots(roots []rawHierarchyFolder) error {
	for _, f := range roots {
		h.rootParentIDs[f.parentID.Value()] = f.parentID
		if err := h.addRecord(f); err != nil {
			return err
		}
	}
	return nil
}

func (h *hierarchyCollector) addChildren(parentID shared.FolderID, children []rawHierarchyFolder) error {
	for _, child := range children {
		if child.parentID.Value() != parentID.Value() {
			return transport.ErrInvalidResponse
		}
		if err := h.addRecord(child); err != nil {
			return err
		}
	}
	return nil
}

func (h *hierarchyCollector) addRecord(f rawHierarchyFolder) error {
	if idx, exists := h.recordIndices[f.folderID.Value()]; exists {
		existing := h.records[idx]
		same := existing.folderID.Value() == f.folderID.Value() &&
			existing.parentID.Value() == f.parentID.Value() &&
			existing.isHidden == f.isHidden &&
			existing.hasType == f.hasType &&
			existing.typeAnnotation == f.typeAnnotation
		if !same {
			return transport.ErrInvalidResponse
		}
		return nil
	}
	h.pending = append(h.pending, f.folderID)
	h.recordIndices[f.folderID.Value()] = len(h.records)
	h.records = append(h.records, f)
	return nil
}

func (h *hierarchyCollector) intoSnapshot(accountID shared.AccountID) (FolderHierarchySnapshot, error) {
	var sentinels []shared.FolderID
	for parentKey, parentID := range h.rootParentIDs {
		if _, inRecords := h.recordIndices[parentKey]; !inRecords {
			sentinels = append(sentinels, parentID)
		}
	}
	if len(sentinels) != 1 {
		return FolderHierarchySnapshot{}, transport.ErrInvalidResponse
	}
	rootSentinel := sentinels[0]

	entries := make([]FolderHierarchyEntry, 0, len(h.records))
	for _, rec := range h.records {
		if rec.parentID.Value() != rootSentinel.Value() {
			if _, ok := h.recordIndices[rec.parentID.Value()]; !ok {
				return FolderHierarchySnapshot{}, transport.ErrInvalidResponse
			}
		}
		parentOpt := shared.None[mail.FolderReference]()
		if rec.parentID.Value() != rootSentinel.Value() {
			parentOpt = shared.Some(mail.NewFolderReference(accountID, rec.parentID))
		}
		entries = append(entries, FolderHierarchyEntry{
			Reference: mail.NewFolderReference(accountID, rec.folderID),
			Parent:    parentOpt,
			IsHidden:  rec.isHidden,
			Kind:      rec.kind(),
		})
	}
	return FolderHierarchySnapshot{
		AccountID:   accountID,
		MailboxRoot: mail.NewFolderReference(accountID, rootSentinel),
		Entries:     entries,
	}, nil
}
