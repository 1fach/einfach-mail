package applicationtest

import (
	"context"
	"slices"
	"strings"
	"sync"
	"time"

	appmail "einfach-mail/internal/application/mail"
	appshared "einfach-mail/internal/application/shared"
	domainaccount "einfach-mail/internal/domain/account"
	domainmail "einfach-mail/internal/domain/mail"
	domainshared "einfach-mail/internal/domain/shared"
)

type cachedEntry struct {
	message domainmail.Message
	body    domainshared.Option[domainmail.MessageBody]
}

// MailCache is an in-memory appmail.MailCache for one account.
//
// Failures maps a method name to the error that method returns.
type MailCache struct {
	CallLog

	mu              sync.Mutex
	account         domainshared.AccountID
	folders         []domainmail.Folder
	deltaCursor     domainshared.Option[domainmail.FolderDeltaCursor]
	messages        map[domainmail.FolderReference][]cachedEntry
	states          map[domainmail.FolderReference]appmail.SyncState
	writeMarkers    map[domainmail.FolderReference]bool
	pending         domainshared.Option[domainmail.PendingSend]
	pendingDraft    domainshared.Option[domainmail.PendingDraftCreation]
	signature       domainmail.Signature
	masterCats      []domainmail.MasterCategory
	contacts        []domainmail.Contact
	cutoff          domainshared.Option[time.Time]
	unresolvedKinds bool
	failures        map[string]error
	folderFailures  map[folderFailure]error
}

// NewMailCache returns an empty cache owned by account.
func NewMailCache(account domainshared.AccountID) *MailCache {
	return &MailCache{
		account:         account,
		messages:        make(map[domainmail.FolderReference][]cachedEntry),
		states:          make(map[domainmail.FolderReference]appmail.SyncState),
		writeMarkers:    make(map[domainmail.FolderReference]bool),
		unresolvedKinds: true,
		failures:        make(map[string]error),
		folderFailures:  make(map[folderFailure]error),
	}
}

// Fail makes method return err until cleared with a nil err.
func (c *MailCache) Fail(method string, err error) {
	c.mu.Lock()
	defer c.mu.Unlock()
	if err == nil {
		delete(c.failures, method)
		return
	}
	c.failures[method] = err
}

type folderFailure struct {
	method string
	folder domainmail.FolderReference
}

// FailFolder makes method return err for folder only, until cleared with a nil
// err. It applies to the write marker and cached message removal methods.
func (c *MailCache) FailFolder(method string, folder domainmail.FolderReference, err error) {
	c.mu.Lock()
	defer c.mu.Unlock()
	if err == nil {
		delete(c.folderFailures, folderFailure{method, folder})
		return
	}
	c.folderFailures[folderFailure{method, folder}] = err
}

func (c *MailCache) beginFolder(method string, folder domainmail.FolderReference) error {
	if err := c.begin(method, folder.AccountID()); err != nil {
		return err
	}
	return c.folderFailures[folderFailure{method, folder}]
}

// SeedFolders stores folders as if a sync had replaced them.
func (c *MailCache) SeedFolders(folders ...domainmail.Folder) {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.folders = slices.Clone(folders)
}

// SeedMessage stores a message with an optional body.
func (c *MailCache) SeedMessage(message domainmail.Message, body domainshared.Option[domainmail.MessageBody]) {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.messages[message.Folder()] = append(c.messages[message.Folder()], cachedEntry{message: message, body: body})
}

// SeedPendingSend stores an unresolved send marker.
func (c *MailCache) SeedPendingSend(pending domainmail.PendingSend) {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.pending = domainshared.Some(pending)
}

// SeedPendingDraftCreation stores an unresolved draft creation marker.
func (c *MailCache) SeedPendingDraftCreation(pending domainmail.PendingDraftCreation) {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.pendingDraft = domainshared.Some(pending)
}

// PendingDraft returns the stored draft creation marker.
func (c *MailCache) PendingDraft() (domainmail.PendingDraftCreation, bool) {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.pendingDraft.Get()
}

// WriteMarker reports whether folder has a write recovery marker.
func (c *MailCache) WriteMarker(folder domainmail.FolderReference) bool {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.writeMarkers[folder]
}

// Pending returns the stored send marker.
func (c *MailCache) Pending() (domainmail.PendingSend, bool) {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.pending.Get()
}

// SeedSignature stores sig as the account's signature.
func (c *MailCache) SeedSignature(sig domainmail.Signature) {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.signature = sig
}

// Signature returns the stored signature, empty when none is stored.
func (c *MailCache) Signature() domainmail.Signature {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.signature
}

// Cutoff returns the stored account cutoff.
func (c *MailCache) Cutoff() (time.Time, bool) {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.cutoff.Get()
}

// Entry returns a cached message and its body.
func (c *MailCache) Entry(
	folder domainmail.FolderReference,
	id domainshared.MessageID,
) (domainmail.Message, domainshared.Option[domainmail.MessageBody], bool) {
	c.mu.Lock()
	defer c.mu.Unlock()
	index := c.indexLocked(folder, id)
	if index < 0 {
		return domainmail.Message{}, domainshared.None[domainmail.MessageBody](), false
	}
	entry := c.messages[folder][index]
	return entry.message, entry.body, true
}

func (c *MailCache) begin(method string, account domainshared.AccountID) error {
	c.Record(method)
	if err := c.failures[method]; err != nil {
		return err
	}
	if account != c.account {
		return appshared.ErrCacheAccountMismatch
	}
	return nil
}

func (c *MailCache) indexLocked(folder domainmail.FolderReference, id domainshared.MessageID) int {
	return slices.IndexFunc(c.messages[folder], func(entry cachedEntry) bool { return entry.message.ID() == id })
}

func (c *MailCache) hasFolderLocked(folder domainmail.FolderReference) bool {
	return slices.ContainsFunc(c.folders, func(f domainmail.Folder) bool { return f.Reference() == folder })
}

// ReplaceFolders implements appmail.MailCache.
func (c *MailCache) ReplaceFolders(_ context.Context, account domainshared.AccountID, folders []domainmail.Folder) error {
	c.mu.Lock()
	defer c.mu.Unlock()
	if err := c.begin("ReplaceFolders", account); err != nil {
		return err
	}
	c.folders = slices.Clone(folders)
	c.deltaCursor = domainshared.None[domainmail.FolderDeltaCursor]()
	return nil
}

// LoadFolderDeltaCursor implements appmail.MailCache.
func (c *MailCache) LoadFolderDeltaCursor(_ context.Context, account domainshared.AccountID) (domainmail.FolderDeltaCursor, bool, error) {
	c.mu.Lock()
	defer c.mu.Unlock()
	if err := c.begin("LoadFolderDeltaCursor", account); err != nil {
		return domainmail.FolderDeltaCursor{}, false, err
	}
	cursor, found := c.deltaCursor.Get()
	return cursor, found, nil
}

// ClearFolderDeltaCursor implements appmail.MailCache.
func (c *MailCache) ClearFolderDeltaCursor(_ context.Context, account domainshared.AccountID) error {
	c.mu.Lock()
	defer c.mu.Unlock()
	if err := c.begin("ClearFolderDeltaCursor", account); err != nil {
		return err
	}
	c.deltaCursor = domainshared.None[domainmail.FolderDeltaCursor]()
	return nil
}

// ReplaceFoldersWithCursor implements appmail.MailCache.
func (c *MailCache) ReplaceFoldersWithCursor(
	_ context.Context,
	account domainshared.AccountID,
	folders []domainmail.Folder,
	cursor domainmail.FolderDeltaCursor,
) error {
	c.mu.Lock()
	defer c.mu.Unlock()
	if err := c.begin("ReplaceFoldersWithCursor", account); err != nil {
		return err
	}
	c.folders = slices.Clone(folders)
	c.deltaCursor = domainshared.Some(cursor)
	return nil
}

// ApplyFolderDelta implements appmail.MailCache. It mirrors the real cache:
// upserts keep a folder's kind, removals cascade to children, and a round that
// leaves a missing parent or a parent cycle changes nothing.
func (c *MailCache) ApplyFolderDelta(
	_ context.Context,
	account domainshared.AccountID,
	upserts []domainmail.Folder,
	removed []domainshared.FolderID,
	cursor domainmail.FolderDeltaCursor,
) error {
	c.mu.Lock()
	defer c.mu.Unlock()
	if err := c.begin("ApplyFolderDelta", account); err != nil {
		return err
	}
	next := slices.Clone(c.folders)
	for _, upsert := range upserts {
		at := slices.IndexFunc(next, func(f domainmail.Folder) bool { return f.Reference() == upsert.Reference() })
		if at < 0 {
			next = append(next, upsert)
			continue
		}
		merged := upsert.WithKind(next[at].Kind())
		if !upsert.UnreadCount().IsSome() {
			merged = merged.WithUnreadCount(next[at].UnreadCount())
		}
		next[at] = merged
	}
	for _, id := range removed {
		next = removeFolderTree(next, id)
	}
	if !validFolderTree(next) {
		return appshared.ErrCacheInvalidData
	}
	c.folders = next
	c.deltaCursor = domainshared.Some(cursor)
	return nil
}

// RebaselineFolderUnread implements appmail.MailCache.
func (c *MailCache) RebaselineFolderUnread(
	_ context.Context,
	folder domainmail.FolderReference,
	unread domainshared.Option[domainmail.UnreadCount],
) error {
	c.mu.Lock()
	defer c.mu.Unlock()
	if err := c.begin("RebaselineFolderUnread", folder.AccountID()); err != nil {
		return err
	}
	at := slices.IndexFunc(c.folders, func(f domainmail.Folder) bool { return f.Reference() == folder })
	if at < 0 {
		return appshared.ErrCacheInvalidData
	}
	c.folders[at] = c.folders[at].WithUnreadCount(unread)
	return nil
}

func removeFolderTree(folders []domainmail.Folder, id domainshared.FolderID) []domainmail.Folder {
	gone := map[domainshared.FolderID]struct{}{id: {}}
	for grew := true; grew; {
		grew = false
		for _, folder := range folders {
			parent, ok := folder.Parent().Get()
			if _, parentGone := gone[parent.FolderID()]; ok && parentGone {
				if _, already := gone[folder.Reference().FolderID()]; !already {
					gone[folder.Reference().FolderID()] = struct{}{}
					grew = true
				}
			}
		}
	}
	return slices.DeleteFunc(slices.Clone(folders), func(f domainmail.Folder) bool {
		_, remove := gone[f.Reference().FolderID()]
		return remove
	})
}

func validFolderTree(folders []domainmail.Folder) bool {
	parents := make(map[domainshared.FolderID]domainshared.Option[domainmail.FolderReference], len(folders))
	for _, folder := range folders {
		parents[folder.Reference().FolderID()] = folder.Parent()
	}
	for _, folder := range folders {
		id := folder.Reference().FolderID()
		for steps := 0; ; steps++ {
			parent, known := parents[id]
			if !known || steps > len(folders) {
				return false
			}
			next, hasParent := parent.Get()
			if !hasParent {
				break
			}
			id = next.FolderID()
		}
	}
	return true
}

// HasUnresolvedFolderKinds implements appmail.MailCache.
func (c *MailCache) HasUnresolvedFolderKinds(_ context.Context, account domainshared.AccountID) (bool, error) {
	c.mu.Lock()
	defer c.mu.Unlock()
	if err := c.begin("HasUnresolvedFolderKinds", account); err != nil {
		return false, err
	}
	return c.unresolvedKinds, nil
}

// StoreFolderKinds implements appmail.MailCache.
func (c *MailCache) StoreFolderKinds(
	_ context.Context,
	account domainshared.AccountID,
	resolution domainmail.FolderKindResolution,
) error {
	c.mu.Lock()
	defer c.mu.Unlock()
	if err := c.begin("StoreFolderKinds", account); err != nil {
		return err
	}
	for kind, folderID := range resolution.Assignments() {
		for index, folder := range c.folders {
			if folder.Reference().FolderID() == folderID {
				c.folders[index] = folder.WithKind(domainshared.Some(kind))
			}
		}
	}
	c.unresolvedKinds = resolution.HasUnresolved()
	return nil
}

// EnsureAccountSyncScope implements appmail.MailCache.
func (c *MailCache) EnsureAccountSyncScope(_ context.Context, account domainshared.AccountID, cutoff time.Time) error {
	c.mu.Lock()
	defer c.mu.Unlock()
	if err := c.begin("EnsureAccountSyncScope", account); err != nil {
		return err
	}
	if !c.cutoff.IsSome() {
		c.cutoff = domainshared.Some(cutoff)
	}
	return nil
}

// EnsureFolderSyncState implements appmail.MailCache.
func (c *MailCache) EnsureFolderSyncState(
	_ context.Context,
	folder domainmail.FolderReference,
	cutoff time.Time,
) (appmail.SyncState, error) {
	c.mu.Lock()
	defer c.mu.Unlock()
	if err := c.begin("EnsureFolderSyncState", folder.AccountID()); err != nil {
		return appmail.SyncState{}, err
	}
	if !c.hasFolderLocked(folder) {
		return appmail.SyncState{}, appshared.ErrCacheInvalidData
	}
	state, found := c.states[folder]
	if !found {
		stored, _ := c.cutoff.Get()
		if stored.IsZero() {
			stored = cutoff
		}
		state = appmail.InitialSyncState(stored)
		c.states[folder] = state
	}
	return state, nil
}

// LoadFolderSyncState implements appmail.MailCache.
func (c *MailCache) LoadFolderSyncState(
	_ context.Context,
	folder domainmail.FolderReference,
) (appmail.SyncState, bool, error) {
	c.mu.Lock()
	defer c.mu.Unlock()
	if err := c.begin("LoadFolderSyncState", folder.AccountID()); err != nil {
		return appmail.SyncState{}, false, err
	}
	state, found := c.states[folder]
	return state, found, nil
}

// CommitMessageDeltaPage implements appmail.MailCache.
func (c *MailCache) CommitMessageDeltaPage(
	_ context.Context,
	folder domainmail.FolderReference,
	expected appmail.SyncState,
	page domainmail.DeltaPage,
	completedAt time.Time,
) (appmail.SyncState, error) {
	c.mu.Lock()
	defer c.mu.Unlock()
	if err := c.begin("CommitMessageDeltaPage", folder.AccountID()); err != nil {
		return appmail.SyncState{}, err
	}
	if c.states[folder].CheckpointRevision() != expected.CheckpointRevision() {
		return appmail.SyncState{}, appmail.ErrSyncStateChanged
	}
	for _, change := range page.Changes() {
		c.applyChangeLocked(folder, change)
	}
	checkpoint := expected.Checkpoint()
	checkpoint.CheckpointRevision++
	progress := page.Progress()
	if progress.IsComplete() {
		checkpoint.DeltaLink = domainshared.Some(progress.Link())
		checkpoint.NextLink = domainshared.None[domainmail.DeltaLink]()
		checkpoint.LastSynchronizedAt = domainshared.Some(completedAt)
		checkpoint.FullSyncGeneration = domainshared.None[uint64]()
		delete(c.writeMarkers, folder)
	} else {
		checkpoint.NextLink = domainshared.Some(progress.Link())
	}
	state, err := appmail.RestoreSyncState(checkpoint)
	if err != nil {
		return appmail.SyncState{}, err
	}
	c.states[folder] = state
	return state, nil
}

func (c *MailCache) applyChangeLocked(folder domainmail.FolderReference, change domainmail.DeltaChange) {
	index := c.indexLocked(folder, change.ID())
	if change.IsRemoved() {
		if index >= 0 {
			c.messages[folder] = slices.Delete(c.messages[folder], index, index+1)
		}
		return
	}
	patch, _ := change.Upsert()
	if index >= 0 {
		c.messages[folder][index].message.ApplyPatch(patch)
		return
	}
	if message, complete := patch.CompleteMessage(folder, change.ID()); complete {
		c.messages[folder] = append(c.messages[folder], cachedEntry{message: message})
	}
}

// BeginMessageFullResync implements appmail.MailCache.
func (c *MailCache) BeginMessageFullResync(
	_ context.Context,
	folder domainmail.FolderReference,
	expected appmail.SyncState,
	resetLink domainmail.DeltaLink,
) (appmail.SyncState, error) {
	c.mu.Lock()
	defer c.mu.Unlock()
	if err := c.begin("BeginMessageFullResync", folder.AccountID()); err != nil {
		return appmail.SyncState{}, err
	}
	if c.states[folder].CheckpointRevision() != expected.CheckpointRevision() {
		return appmail.SyncState{}, appmail.ErrSyncStateChanged
	}
	checkpoint := expected.Checkpoint()
	checkpoint.CheckpointRevision++
	generation, _ := checkpoint.FullSyncGeneration.Get()
	checkpoint.FullSyncGeneration = domainshared.Some(generation + 1)
	checkpoint.NextLink = domainshared.Some(resetLink)
	state, err := appmail.RestoreSyncState(checkpoint)
	if err != nil {
		return appmail.SyncState{}, err
	}
	c.states[folder] = state
	return state, nil
}

// ListFolders implements appmail.MailCache.
func (c *MailCache) ListFolders(_ context.Context, account domainshared.AccountID) ([]domainmail.Folder, error) {
	c.mu.Lock()
	defer c.mu.Unlock()
	if err := c.begin("ListFolders", account); err != nil {
		return nil, err
	}
	return slices.Clone(c.folders), nil
}

// ListMessages implements appmail.MailCache.
func (c *MailCache) ListMessages(_ context.Context, folder domainmail.FolderReference) ([]domainmail.Message, error) {
	c.mu.Lock()
	defer c.mu.Unlock()
	if err := c.begin("ListMessages", folder.AccountID()); err != nil {
		return nil, err
	}
	var messages []domainmail.Message
	for _, entry := range c.messages[folder] {
		messages = append(messages, entry.message)
	}
	return messages, nil
}

// SearchMessages implements appmail.MailCache. It matches the subject, the
// sender names and addresses and the preview, ignoring case, newest first.
func (c *MailCache) SearchMessages(
	ctx context.Context,
	folder domainmail.FolderReference,
	query domainmail.SearchQuery,
	limit int,
) ([]domainmail.Message, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	if err := c.begin("SearchMessages", folder.AccountID()); err != nil {
		return nil, err
	}
	if limit < 1 || query.IsZero() {
		return nil, appshared.ErrCacheInvalidData
	}
	needle := domainmail.FoldSearchText(query.Text())
	var found []domainmail.Message
	for _, entry := range c.messages[folder] {
		if strings.Contains(searchableText(entry.message), needle) {
			found = append(found, entry.message)
		}
	}
	slices.SortStableFunc(found, func(a, b domainmail.Message) int {
		return b.Metadata().ReceivedAt().Compare(a.Metadata().ReceivedAt())
	})
	if len(found) > limit {
		found = found[:limit]
	}
	return found, nil
}

// searchableText is the case-folded text a cache search matches.
func searchableText(message domainmail.Message) string {
	meta := message.Metadata()
	var parts []string
	if subject, ok := meta.Subject().Get(); ok {
		parts = append(parts, subject)
	}
	for _, mailbox := range []domainshared.Option[domainmail.Mailbox]{meta.Origin().From(), meta.Origin().Sender()} {
		if m, ok := mailbox.Get(); ok {
			parts = append(parts, m.Address())
			if name, ok := m.DisplayName().Get(); ok {
				parts = append(parts, name)
			}
		}
	}
	if preview, ok := meta.Preview().Get(); ok {
		parts = append(parts, preview.Value())
	}
	return domainmail.FoldSearchText(strings.Join(parts, "\n"))
}

// ReadMessage implements appmail.MailCache.
func (c *MailCache) ReadMessage(
	_ context.Context,
	folder domainmail.FolderReference,
	id domainshared.MessageID,
) (appmail.CachedMessage, bool, error) {
	c.mu.Lock()
	defer c.mu.Unlock()
	if err := c.begin("ReadMessage", folder.AccountID()); err != nil {
		return appmail.CachedMessage{}, false, err
	}
	index := c.indexLocked(folder, id)
	if index < 0 {
		return appmail.CachedMessage{}, false, nil
	}
	entry := c.messages[folder][index]
	return appmail.CachedMessage{Message: entry.message, Body: entry.body}, true, nil
}

// MessageReadState implements appmail.MailCache.
func (c *MailCache) MessageReadState(
	_ context.Context,
	folder domainmail.FolderReference,
	id domainshared.MessageID,
) (domainmail.ReadState, bool, error) {
	c.mu.Lock()
	defer c.mu.Unlock()
	if err := c.begin("MessageReadState", folder.AccountID()); err != nil {
		return 0, false, err
	}
	index := c.indexLocked(folder, id)
	if index < 0 {
		return 0, false, nil
	}
	return c.messages[folder][index].message.Metadata().ReadState(), true, nil
}

// SetMessageReadState implements appmail.MailCache.
func (c *MailCache) SetMessageReadState(
	_ context.Context,
	folder domainmail.FolderReference,
	id domainshared.MessageID,
	state domainmail.ReadState,
) error {
	return c.patchMessage("SetMessageReadState", folder, id, func(patch *domainmail.MessageMetadataPatch) {
		patch.SetReadState(state)
	})
}

// SetMessageFollowUpFlagStatus implements appmail.MailCache.
func (c *MailCache) SetMessageFollowUpFlagStatus(
	_ context.Context,
	folder domainmail.FolderReference,
	id domainshared.MessageID,
	status domainmail.FollowUpFlagStatus,
) error {
	return c.patchMessage("SetMessageFollowUpFlagStatus", folder, id, func(patch *domainmail.MessageMetadataPatch) {
		patch.SetFollowUpFlagStatus(domainshared.Some(status))
	})
}

// SetMessageInferenceClassification implements appmail.MailCache.
func (c *MailCache) SetMessageInferenceClassification(
	_ context.Context,
	folder domainmail.FolderReference,
	id domainshared.MessageID,
	classification domainmail.InferenceClassification,
) error {
	return c.patchMessage("SetMessageInferenceClassification", folder, id, func(patch *domainmail.MessageMetadataPatch) {
		patch.SetInferenceClassification(domainshared.Some(classification))
	})
}

// SetMessageCategories implements appmail.MailCache.
func (c *MailCache) SetMessageCategories(
	_ context.Context,
	folder domainmail.FolderReference,
	id domainshared.MessageID,
	categories []domainmail.CategoryName,
) error {
	return c.patchMessage("SetMessageCategories", folder, id, func(patch *domainmail.MessageMetadataPatch) {
		patch.SetCategories(domainshared.Some(categories))
	})
}

// SeedMasterCategories stores the category catalog as if a sync had replaced it.
func (c *MailCache) SeedMasterCategories(categories ...domainmail.MasterCategory) {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.masterCats = slices.Clone(categories)
}

// MasterCategories returns the stored category catalog.
func (c *MailCache) MasterCategories() []domainmail.MasterCategory {
	c.mu.Lock()
	defer c.mu.Unlock()
	return slices.Clone(c.masterCats)
}

// ListMasterCategories implements appmail.MailCache.
func (c *MailCache) ListMasterCategories(_ context.Context, account domainshared.AccountID) ([]domainmail.MasterCategory, error) {
	c.mu.Lock()
	defer c.mu.Unlock()
	if err := c.begin("ListMasterCategories", account); err != nil {
		return nil, err
	}
	return slices.Clone(c.masterCats), nil
}

// ReplaceMasterCategories implements appmail.MailCache.
func (c *MailCache) ReplaceMasterCategories(
	_ context.Context,
	account domainshared.AccountID,
	categories []domainmail.MasterCategory,
) error {
	c.mu.Lock()
	defer c.mu.Unlock()
	if err := c.begin("ReplaceMasterCategories", account); err != nil {
		return err
	}
	c.masterCats = slices.Clone(categories)
	return nil
}

// SeedContacts stores the contact snapshot as if a sync had replaced it.
func (c *MailCache) SeedContacts(contacts ...domainmail.Contact) {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.contacts = slices.Clone(contacts)
}

// Contacts returns the stored contact snapshot.
func (c *MailCache) Contacts() []domainmail.Contact {
	c.mu.Lock()
	defer c.mu.Unlock()
	return slices.Clone(c.contacts)
}

// ListContacts implements appmail.MailCache.
func (c *MailCache) ListContacts(_ context.Context, account domainshared.AccountID) ([]domainmail.Contact, error) {
	c.mu.Lock()
	defer c.mu.Unlock()
	if err := c.begin("ListContacts", account); err != nil {
		return nil, err
	}
	return slices.Clone(c.contacts), nil
}

// ReplaceContacts implements appmail.MailCache.
func (c *MailCache) ReplaceContacts(_ context.Context, account domainshared.AccountID, contacts []domainmail.Contact) error {
	c.mu.Lock()
	defer c.mu.Unlock()
	if err := c.begin("ReplaceContacts", account); err != nil {
		return err
	}
	c.contacts = slices.Clone(contacts)
	return nil
}

func (c *MailCache) patchMessage(
	method string,
	folder domainmail.FolderReference,
	id domainshared.MessageID,
	edit func(*domainmail.MessageMetadataPatch),
) error {
	c.mu.Lock()
	defer c.mu.Unlock()
	if err := c.begin(method, folder.AccountID()); err != nil {
		return err
	}
	index := c.indexLocked(folder, id)
	if index < 0 {
		return appmail.ErrMessageNotCached
	}
	var patch domainmail.MessageMetadataPatch
	edit(&patch)
	c.messages[folder][index].message.ApplyPatch(patch)
	delete(c.writeMarkers, folder)
	return nil
}

// FolderWriteSyncRequired implements appmail.MailCache.
func (c *MailCache) FolderWriteSyncRequired(_ context.Context, folder domainmail.FolderReference) (bool, error) {
	c.mu.Lock()
	defer c.mu.Unlock()
	if err := c.begin("FolderWriteSyncRequired", folder.AccountID()); err != nil {
		return false, err
	}
	return c.writeMarkers[folder], nil
}

// RequireFolderWriteSync implements appmail.MailCache.
func (c *MailCache) RequireFolderWriteSync(_ context.Context, folder domainmail.FolderReference) error {
	c.mu.Lock()
	defer c.mu.Unlock()
	if err := c.beginFolder("RequireFolderWriteSync", folder); err != nil {
		return err
	}
	if !c.hasFolderLocked(folder) {
		return appshared.ErrCacheInvalidData
	}
	c.writeMarkers[folder] = true
	return nil
}

// ClearFolderWriteSyncRequirement implements appmail.MailCache.
func (c *MailCache) ClearFolderWriteSyncRequirement(_ context.Context, folder domainmail.FolderReference) error {
	c.mu.Lock()
	defer c.mu.Unlock()
	if err := c.beginFolder("ClearFolderWriteSyncRequirement", folder); err != nil {
		return err
	}
	delete(c.writeMarkers, folder)
	return nil
}

// RemoveCachedMessage implements appmail.MailCache.
func (c *MailCache) RemoveCachedMessage(
	_ context.Context,
	folder domainmail.FolderReference,
	id domainshared.MessageID,
) error {
	c.mu.Lock()
	defer c.mu.Unlock()
	if err := c.begin("RemoveCachedMessage", folder.AccountID()); err != nil {
		return err
	}
	index := c.indexLocked(folder, id)
	if index < 0 {
		return appmail.ErrMessageNotCached
	}
	c.messages[folder] = slices.Delete(c.messages[folder], index, index+1)
	delete(c.writeMarkers, folder)
	return nil
}

// RemoveCachedFolderMessages implements appmail.MailCache.
func (c *MailCache) RemoveCachedFolderMessages(_ context.Context, folder domainmail.FolderReference) error {
	c.mu.Lock()
	defer c.mu.Unlock()
	if err := c.beginFolder("RemoveCachedFolderMessages", folder); err != nil {
		return err
	}
	delete(c.messages, folder)
	delete(c.writeMarkers, folder)
	return nil
}

// MoveCachedMessage implements appmail.MailCache.
func (c *MailCache) MoveCachedMessage(
	_ context.Context,
	source, destination domainmail.FolderReference,
	sourceID, destinationID domainshared.MessageID,
) error {
	return c.transfer("MoveCachedMessage", source, destination, sourceID, destinationID, true)
}

// CopyCachedMessage implements appmail.MailCache.
func (c *MailCache) CopyCachedMessage(
	_ context.Context,
	source, destination domainmail.FolderReference,
	sourceID, destinationID domainshared.MessageID,
) error {
	if sourceID == destinationID {
		return appshared.ErrCacheInvalidData
	}
	return c.transfer("CopyCachedMessage", source, destination, sourceID, destinationID, false)
}

func (c *MailCache) transfer(
	method string,
	source, destination domainmail.FolderReference,
	sourceID, destinationID domainshared.MessageID,
	removeSource bool,
) error {
	c.mu.Lock()
	defer c.mu.Unlock()
	if err := c.begin(method, source.AccountID()); err != nil {
		return err
	}
	if source == destination || !c.hasFolderLocked(destination) {
		return appshared.ErrCacheInvalidData
	}
	index := c.indexLocked(source, sourceID)
	if index < 0 {
		return appmail.ErrMessageNotCached
	}
	entry := c.messages[source][index]
	if removeSource {
		c.messages[source] = slices.Delete(c.messages[source], index, index+1)
	}
	if c.indexLocked(destination, destinationID) < 0 {
		moved := domainmail.NewMessage(destination, destinationID, entry.message.Metadata())
		c.messages[destination] = append(c.messages[destination], cachedEntry{message: moved, body: entry.body})
	}
	return nil
}

// StoreMessageBody implements appmail.MailCache.
func (c *MailCache) StoreMessageBody(
	_ context.Context,
	folder domainmail.FolderReference,
	id domainshared.MessageID,
	body domainmail.MessageBody,
) error {
	c.mu.Lock()
	defer c.mu.Unlock()
	if err := c.begin("StoreMessageBody", folder.AccountID()); err != nil {
		return err
	}
	index := c.indexLocked(folder, id)
	if index < 0 {
		return appmail.ErrMessageNotCached
	}
	c.messages[folder][index].body = domainshared.Some(body)
	return nil
}

// LoadPendingSend implements appmail.MailCache.
func (c *MailCache) LoadPendingSend(
	_ context.Context,
	account domainshared.AccountID,
) (domainmail.PendingSend, bool, error) {
	c.mu.Lock()
	defer c.mu.Unlock()
	if err := c.begin("LoadPendingSend", account); err != nil {
		return domainmail.PendingSend{}, false, err
	}
	pending, found := c.pending.Get()
	return pending, found, nil
}

// StagePendingSend implements appmail.MailCache.
func (c *MailCache) StagePendingSend(_ context.Context, pending domainmail.PendingSend) error {
	c.mu.Lock()
	defer c.mu.Unlock()
	if err := c.begin("StagePendingSend", pending.AccountID()); err != nil {
		return err
	}
	if c.pending.IsSome() {
		return appmail.ErrSendAlreadyPending
	}
	c.pending = domainshared.Some(pending)
	return nil
}

// AdvancePendingSend implements appmail.MailCache.
func (c *MailCache) AdvancePendingSend(_ context.Context, expected, next domainmail.PendingSend) error {
	c.mu.Lock()
	defer c.mu.Unlock()
	if err := c.begin("AdvancePendingSend", expected.AccountID()); err != nil {
		return err
	}
	stored, found := c.pending.Get()
	if !found {
		return appmail.ErrPendingSendNotFound
	}
	if stored.OperationID() != expected.OperationID() || stored.Phase().Kind() != expected.Phase().Kind() {
		return appmail.ErrPendingSendMismatch
	}
	c.pending = domainshared.Some(next)
	return nil
}

// ClearPendingSend implements appmail.MailCache.
func (c *MailCache) ClearPendingSend(
	_ context.Context,
	account domainshared.AccountID,
	operationID domainmail.SendOperationID,
) error {
	c.mu.Lock()
	defer c.mu.Unlock()
	if err := c.begin("ClearPendingSend", account); err != nil {
		return err
	}
	stored, found := c.pending.Get()
	if !found {
		return appmail.ErrPendingSendNotFound
	}
	if stored.OperationID() != operationID {
		return appmail.ErrPendingSendMismatch
	}
	c.pending = domainshared.None[domainmail.PendingSend]()
	return nil
}

// LoadPendingDraftCreation implements appmail.MailCache.
func (c *MailCache) LoadPendingDraftCreation(
	_ context.Context,
	account domainshared.AccountID,
) (domainmail.PendingDraftCreation, bool, error) {
	c.mu.Lock()
	defer c.mu.Unlock()
	if err := c.begin("LoadPendingDraftCreation", account); err != nil {
		return domainmail.PendingDraftCreation{}, false, err
	}
	pending, found := c.pendingDraft.Get()
	return pending, found, nil
}

// StagePendingDraftCreation implements appmail.MailCache.
func (c *MailCache) StagePendingDraftCreation(_ context.Context, pending domainmail.PendingDraftCreation) error {
	c.mu.Lock()
	defer c.mu.Unlock()
	if err := c.begin("StagePendingDraftCreation", pending.AccountID()); err != nil {
		return err
	}
	if c.pendingDraft.IsSome() {
		return appmail.ErrDraftCreationAlreadyPending
	}
	c.pendingDraft = domainshared.Some(pending)
	return nil
}

// ClearPendingDraftCreation implements appmail.MailCache.
func (c *MailCache) ClearPendingDraftCreation(
	_ context.Context,
	account domainshared.AccountID,
	operationID domainmail.DraftOperationID,
) error {
	c.mu.Lock()
	defer c.mu.Unlock()
	if err := c.begin("ClearPendingDraftCreation", account); err != nil {
		return err
	}
	stored, found := c.pendingDraft.Get()
	if !found {
		return appmail.ErrPendingDraftCreationNotFound
	}
	if stored.OperationID() != operationID {
		return appmail.ErrPendingDraftCreationMismatch
	}
	c.pendingDraft = domainshared.None[domainmail.PendingDraftCreation]()
	return nil
}

// LoadSignature implements appmail.MailCache.
func (c *MailCache) LoadSignature(_ context.Context, account domainshared.AccountID) (domainmail.Signature, error) {
	c.mu.Lock()
	defer c.mu.Unlock()
	if err := c.begin("LoadSignature", account); err != nil {
		return domainmail.Signature{}, err
	}
	return c.signature, nil
}

// SaveSignature implements appmail.MailCache.
func (c *MailCache) SaveSignature(_ context.Context, account domainshared.AccountID, sig domainmail.Signature) error {
	c.mu.Lock()
	defer c.mu.Unlock()
	if err := c.begin("SaveSignature", account); err != nil {
		return err
	}
	c.signature = sig
	return nil
}

// MailProvider is a scriptable in-memory appmail.MailProvider.
//
// Set its exported fields before use. Each write calls its function field
// when set and otherwise confirms the request. Delta pages come from the
// per-folder queue in Deltas, then default to an empty complete round.
type MailProvider struct {
	CallLog

	mu sync.Mutex

	Capabilities   domainaccount.MailCapabilities
	CapabilitiesFn func() (domainaccount.MailCapabilities, error)
	Folders        []domainmail.Folder
	// FolderDeltaFn scripts FolderDelta. Without it the provider has no folder delta.
	FolderDeltaFn func(continuation domainshared.Option[domainmail.FolderDeltaCursor]) (domainmail.FolderDeltaRound, error)
	// FolderUnreadFn scripts FolderUnreadCount. Without it the provider cannot read one folder's count.
	FolderUnreadFn func(folder domainmail.FolderReference) (domainshared.Option[domainmail.UnreadCount], error)
	Hierarchy      func() (appmail.FolderHierarchySnapshot, error)
	Kinds          func() (domainmail.FolderKindResolution, error)
	WellKnown      map[domainmail.FolderKind]domainmail.FolderReference
	Deltas         map[domainmail.FolderReference][]DeltaStep
	Body           domainmail.MessageBody
	// FetchBodyFn scripts FetchMessageBody. Without it the provider returns Body.
	FetchBodyFn func(ctx context.Context) (domainmail.MessageBody, error)

	SetReadStateFn func(requested domainmail.ReadState) (domainmail.ReadState, error)
	SetFlagFn      func(requested domainmail.FollowUpFlagStatus) (domainmail.FollowUpFlagStatus, error)
	MarkFolderFn   func() (appmail.MarkFolderReadReport, error)
	MoveFn         func(id domainshared.MessageID) (domainshared.MessageID, error)
	CopyFn         func(id domainshared.MessageID) (domainshared.MessageID, error)
	JunkFn         func(id domainshared.MessageID) (domainshared.MessageID, error)
	// SetClassificationFn scripts SetMessageInferenceClassification. Without it the request is confirmed.
	SetClassificationFn func(requested domainmail.InferenceClassification) (domainmail.InferenceClassification, error)
	// MasterCategories is what ListMasterCategories returns without MasterCategoriesFn.
	MasterCategories []domainmail.MasterCategory
	// MasterCategoriesFn scripts ListMasterCategories.
	MasterCategoriesFn func() ([]domainmail.MasterCategory, error)
	// Contacts is what ListContacts returns without ContactsFn.
	Contacts []domainmail.Contact
	// ContactsFn scripts ListContacts.
	ContactsFn func() ([]domainmail.Contact, error)
	// SetCategoriesFn scripts SetMessageCategories. Without it the request is confirmed as sent.
	SetCategoriesFn func(requested []domainmail.CategoryName) ([]domainmail.CategoryName, error)
	// SetSenderOverrideFn scripts SetSenderInferenceClassificationOverride. Without it the rule is confirmed.
	SetSenderOverrideFn func(override domainmail.SenderClassificationOverride) (domainmail.InferenceClassification, error)
	// PermanentDeleteFn scripts PermanentDeleteMessage. Without it the delete is confirmed.
	PermanentDeleteFn func() error
	// EmptyFolderFn scripts EmptyFolder. Without it the whole folder is emptied.
	EmptyFolderFn func() (appmail.EmptyFolderReport, error)
	// DeleteFolderFn scripts DeleteFolder. Without it the delete is confirmed.
	DeleteFolderFn func() error
	// EmptyToDeletedFn scripts EmptyFolderToDeletedItems. Without it the whole folder is emptied.
	EmptyToDeletedFn func() (appmail.EmptyFolderReport, error)
	FolderWriteFn    func(account domainshared.AccountID) (domainmail.FolderReference, error)
	SendFn           func() error
	CreateDraftFn    func() (domainshared.MessageID, error)
	SendDraftFn      func() error
	ForwardSourceFn  func() (domainmail.ForwardSourceText, error)
	// ReplyContextFn scripts ReadReplyContext. By default the source came from
	// sender@example.test, nobody else is addressed, and a forward drops nothing.
	ReplyContextFn func() (domainmail.ReplyContext, error)
	// SetDraftRecipientsFn scripts SetReplyAllDraftRecipients and sees the set.
	SetDraftRecipientsFn func(recipients domainmail.ReplyAllRecipients) error

	// SearchFn scripts SearchMessages. Without it the provider has no server search.
	SearchFn func(
		ctx context.Context,
		folder domainmail.FolderReference,
		query domainmail.SearchQuery,
		cursor domainshared.Option[appmail.SearchCursor],
	) (appmail.SearchPage, error)

	// LoadDraftFn scripts LoadServerDraft. Without it the draft is empty at version "v1".
	LoadDraftFn func(id domainshared.MessageID) (domainmail.VersionedServerDraft, error)
	// CreateServerDraftFn scripts CreateServerDraft. Without it the draft is created as "server-draft" at version "v1".
	CreateServerDraftFn func(
		operationID domainmail.DraftOperationID,
		content domainmail.DraftContent,
	) (domainmail.VersionedServerDraft, error)
	// RecoverDraftFn scripts RecoverServerDraftCreation. Without it nothing was created.
	RecoverDraftFn func(operationID domainmail.DraftOperationID) (domainmail.VersionedServerDraft, error)
	// UpdateServerDraftFn scripts UpdateServerDraft. Without it the update is confirmed at version "v2".
	UpdateServerDraftFn func(update domainmail.DraftUpdate) (domainmail.VersionedServerDraft, error)
	// DiscardServerDraftFn scripts DiscardServerDraft. Without it the discard is confirmed.
	DiscardServerDraftFn func(id domainshared.MessageID, version domainmail.DraftVersion) error
	// SendSavedDraftFn scripts SendSavedDraft. Without it the send is accepted.
	SendSavedDraftFn func(draft domainmail.VersionedServerDraft) error
	// OnWrite runs at the start of every write, before its function field.
	OnWrite func(method string)
	// Senders is what VerifiedSenders returns without VerifiedSendersFn.
	Senders []domainmail.Recipient
	// VerifiedSendersFn scripts VerifiedSenders.
	VerifiedSendersFn func() ([]domainmail.Recipient, error)
	// AttachmentsByMessage scripts default attachment listings by message ID.
	AttachmentsByMessage map[domainshared.MessageID][]domainmail.Attachment
	// ListAttachmentsFn scripts ListMessageAttachments.
	ListAttachmentsFn func(folder domainmail.FolderReference, messageID domainshared.MessageID) ([]domainmail.Attachment, error)
	// AttachmentBytesByID scripts default attachment payloads by attachment ID value.
	AttachmentBytesByID map[string][]byte
	// DownloadAttachmentFn scripts DownloadMessageAttachment.
	DownloadAttachmentFn func(folder domainmail.FolderReference, messageID domainshared.MessageID, attachmentID domainmail.AttachmentID) ([]byte, error)

	sentBodies      []string
	sentOutgoing    []domainmail.OutgoingBody
	sentFroms       []domainshared.Option[domainmail.Recipient]
	sentAttachments [][]domainmail.OutgoingAttachment
	senderOverrides []domainmail.SenderClassificationOverride
	categoryWrites  [][]domainmail.CategoryName
	createdDrafts   []domainmail.DraftContent
	draftOperations []domainmail.DraftOperationID
	draftUpdates    []domainmail.DraftUpdate
}

// CategoryWrites returns the category list of each SetMessageCategories the provider received, in order.
func (p *MailProvider) CategoryWrites() [][]domainmail.CategoryName {
	p.mu.Lock()
	defer p.mu.Unlock()
	return slices.Clone(p.categoryWrites)
}

// SenderOverrides returns each sender classification rule the provider received, in order.
func (p *MailProvider) SenderOverrides() []domainmail.SenderClassificationOverride {
	p.mu.Lock()
	defer p.mu.Unlock()
	return slices.Clone(p.senderOverrides)
}

// SentBodies returns the body of each send, reply, reply-all draft and
// forward draft the provider received, in order.
func (p *MailProvider) SentBodies() []string {
	p.mu.Lock()
	defer p.mu.Unlock()
	return slices.Clone(p.sentBodies)
}

// SentFroms returns the chosen sender of each send, reply, reply-all draft and
// forward draft the provider received, in order. None is the primary address.
func (p *MailProvider) SentFroms() []domainshared.Option[domainmail.Recipient] {
	p.mu.Lock()
	defer p.mu.Unlock()
	return slices.Clone(p.sentFroms)
}

// SentAttachments returns the outgoing attachments of each SendMail call, in order.
func (p *MailProvider) SentAttachments() [][]domainmail.OutgoingAttachment {
	p.mu.Lock()
	defer p.mu.Unlock()
	out := make([][]domainmail.OutgoingAttachment, len(p.sentAttachments))
	for i, list := range p.sentAttachments {
		out[i] = slices.Clone(list)
	}
	return out
}

// SentOutgoingBodies returns the outgoing body of each send, reply, reply-all
// draft and forward draft the provider received, in order.
func (p *MailProvider) SentOutgoingBodies() []domainmail.OutgoingBody {
	p.mu.Lock()
	defer p.mu.Unlock()
	return slices.Clone(p.sentOutgoing)
}

func (p *MailProvider) recordSend(body domainmail.OutgoingBody, from domainshared.Option[domainmail.Recipient]) {
	p.mu.Lock()
	defer p.mu.Unlock()
	p.sentBodies = append(p.sentBodies, body.PlainText())
	p.sentOutgoing = append(p.sentOutgoing, body)
	p.sentFroms = append(p.sentFroms, from)
}

// DeltaStep is one scripted delta response or error.
type DeltaStep struct {
	Response appmail.DeltaResponse
	Err      error
}

// NewMailProvider returns a provider that supports every mail action.
func NewMailProvider() *MailProvider {
	var actions []domainaccount.MailAction
	for action := domainaccount.MailActionSetReadState; action <= domainaccount.MailActionMoveFolder; action++ {
		actions = append(actions, action)
	}
	actions = append(
		actions,
		domainaccount.MailActionPermanentDelete,
		domainaccount.MailActionEmptyDeletedItems,
		domainaccount.MailActionSetInferenceClassification,
		domainaccount.MailActionSetCategories,
		domainaccount.MailActionSendFromAlias,
		domainaccount.MailActionReadContacts,
		domainaccount.MailActionSaveDraft,
		domainaccount.MailActionSendAttachments,
		domainaccount.MailActionSendHTML,
		domainaccount.MailActionDeleteFolder,
		domainaccount.MailActionEmptyFolder,
	)
	return &MailProvider{
		Capabilities: domainaccount.NewMailCapabilities(actions...),
		Body:         domainmail.NewMessageBody(domainmail.BodyTypeText, "synthetic body"),
	}
}

func (p *MailProvider) write(method string) {
	p.Record(method)
	p.mu.Lock()
	hook := p.OnWrite
	p.mu.Unlock()
	if hook != nil {
		hook(method)
	}
}

// MailCapabilities implements appmail.MailProvider.
func (p *MailProvider) MailCapabilities(context.Context, domainshared.AccountID) (domainaccount.MailCapabilities, error) {
	p.Record("MailCapabilities")
	if p.CapabilitiesFn != nil {
		return p.CapabilitiesFn()
	}
	return p.Capabilities, nil
}

// ListFolders implements appmail.MailProvider.
func (p *MailProvider) ListFolders(context.Context, domainshared.AccountID) ([]domainmail.Folder, error) {
	p.Record("ListFolders")
	return slices.Clone(p.Folders), nil
}

// FolderDelta implements appmail.MailProvider.
func (p *MailProvider) FolderDelta(
	_ context.Context,
	_ domainshared.AccountID,
	continuation domainshared.Option[domainmail.FolderDeltaCursor],
) (domainmail.FolderDeltaRound, error) {
	p.Record("FolderDelta")
	if p.FolderDeltaFn == nil {
		return domainmail.FolderDeltaRound{}, appshared.ErrUnsupportedOperation
	}
	return p.FolderDeltaFn(continuation)
}

// FolderUnreadCount implements appmail.MailProvider.
func (p *MailProvider) FolderUnreadCount(
	_ context.Context,
	folder domainmail.FolderReference,
) (domainshared.Option[domainmail.UnreadCount], error) {
	p.Record("FolderUnreadCount")
	if p.FolderUnreadFn == nil {
		return domainshared.None[domainmail.UnreadCount](), appshared.ErrUnsupportedOperation
	}
	return p.FolderUnreadFn(folder)
}

// FreshFolderHierarchy implements appmail.MailProvider.
func (p *MailProvider) FreshFolderHierarchy(context.Context, domainshared.AccountID) (appmail.FolderHierarchySnapshot, error) {
	p.Record("FreshFolderHierarchy")
	if p.Hierarchy == nil {
		return appmail.FolderHierarchySnapshot{}, appshared.ErrUnsupportedOperation
	}
	return p.Hierarchy()
}

// CreateFolder implements appmail.MailProvider.
func (p *MailProvider) CreateFolder(
	_ context.Context,
	account domainshared.AccountID,
	_ appmail.FolderCreateRequest,
) (domainmail.FolderReference, error) {
	return p.folderWrite("CreateFolder", account)
}

// RenameFolder implements appmail.MailProvider.
func (p *MailProvider) RenameFolder(
	_ context.Context,
	account domainshared.AccountID,
	request appmail.FolderRenameRequest,
	_ domainmail.FolderReference,
) (domainmail.FolderReference, error) {
	if p.FolderWriteFn == nil {
		p.write("RenameFolder")
		return request.Folder, nil
	}
	return p.folderWrite("RenameFolder", account)
}

// MoveFolder implements appmail.MailProvider.
func (p *MailProvider) MoveFolder(
	_ context.Context,
	account domainshared.AccountID,
	request appmail.FolderMoveRequest,
) (domainmail.FolderReference, error) {
	if p.FolderWriteFn == nil {
		p.write("MoveFolder")
		return request.Folder, nil
	}
	return p.folderWrite("MoveFolder", account)
}

// DeleteFolder implements appmail.MailProvider.
func (p *MailProvider) DeleteFolder(context.Context, domainshared.AccountID, domainmail.FolderReference) error {
	p.write("DeleteFolder")
	if p.DeleteFolderFn != nil {
		return p.DeleteFolderFn()
	}
	return nil
}

func (p *MailProvider) folderWrite(method string, account domainshared.AccountID) (domainmail.FolderReference, error) {
	p.write(method)
	if p.FolderWriteFn == nil {
		return FolderRef(account, "created"), nil
	}
	return p.FolderWriteFn(account)
}

// MessageDeltaPage implements appmail.MailProvider.
func (p *MailProvider) MessageDeltaPage(
	_ context.Context,
	folder domainmail.FolderReference,
	_ domainshared.Option[domainmail.DeltaLink],
) (appmail.DeltaResponse, error) {
	p.Record("MessageDeltaPage")
	p.mu.Lock()
	defer p.mu.Unlock()
	queue := p.Deltas[folder]
	if len(queue) == 0 {
		link := domainmail.NewDeltaLink("https://example.test/delta/" + folder.FolderID().Value())
		return appmail.NewDeltaPageResponse(domainmail.NewDeltaPage(nil, domainmail.CompletedDeltaRound(link)), 64), nil
	}
	p.Deltas[folder] = queue[1:]
	return queue[0].Response, queue[0].Err
}

// SearchMessages implements appmail.MailProvider. It is a read, so it is not
// logged as a write.
func (p *MailProvider) SearchMessages(
	ctx context.Context,
	folder domainmail.FolderReference,
	query domainmail.SearchQuery,
	cursor domainshared.Option[appmail.SearchCursor],
) (appmail.SearchPage, error) {
	p.Record("SearchMessages")
	if p.SearchFn == nil {
		return appmail.SearchPage{}, appshared.ErrUnsupportedOperation
	}
	return p.SearchFn(ctx, folder, query, cursor)
}

// FetchMessageBody implements appmail.MailProvider.
func (p *MailProvider) FetchMessageBody(
	ctx context.Context,
	_ domainmail.FolderReference,
	_ domainshared.MessageID,
) (domainmail.MessageBody, error) {
	p.Record("FetchMessageBody")
	if p.FetchBodyFn != nil {
		return p.FetchBodyFn(ctx)
	}
	return p.Body, nil
}

// SetMessageReadState implements appmail.MailProvider.
func (p *MailProvider) SetMessageReadState(
	_ context.Context,
	_ domainmail.FolderReference,
	_ domainshared.MessageID,
	requested domainmail.ReadState,
) (domainmail.ReadState, error) {
	p.write("SetMessageReadState")
	if p.SetReadStateFn != nil {
		return p.SetReadStateFn(requested)
	}
	return requested, nil
}

// SetMessageInferenceClassification implements appmail.MailProvider.
func (p *MailProvider) SetMessageInferenceClassification(
	_ context.Context,
	_ domainmail.FolderReference,
	_ domainshared.MessageID,
	requested domainmail.InferenceClassification,
) (domainmail.InferenceClassification, error) {
	p.write("SetMessageInferenceClassification")
	if p.SetClassificationFn != nil {
		return p.SetClassificationFn(requested)
	}
	return requested, nil
}

// ListMasterCategories implements appmail.MailProvider.
func (p *MailProvider) ListMasterCategories(context.Context, domainshared.AccountID) ([]domainmail.MasterCategory, error) {
	p.Record("ListMasterCategories")
	if p.MasterCategoriesFn != nil {
		return p.MasterCategoriesFn()
	}
	return slices.Clone(p.MasterCategories), nil
}

// ListContacts implements appmail.MailProvider.
func (p *MailProvider) ListContacts(context.Context, domainshared.AccountID) ([]domainmail.Contact, error) {
	p.Record("ListContacts")
	if p.ContactsFn != nil {
		return p.ContactsFn()
	}
	return slices.Clone(p.Contacts), nil
}

// SetMessageCategories implements appmail.MailProvider.
func (p *MailProvider) SetMessageCategories(
	_ context.Context,
	_ domainmail.FolderReference,
	_ domainshared.MessageID,
	categories []domainmail.CategoryName,
) ([]domainmail.CategoryName, error) {
	p.write("SetMessageCategories")
	p.mu.Lock()
	p.categoryWrites = append(p.categoryWrites, slices.Clone(categories))
	p.mu.Unlock()
	if p.SetCategoriesFn != nil {
		return p.SetCategoriesFn(categories)
	}
	return slices.Clone(categories), nil
}

// SetSenderInferenceClassificationOverride implements appmail.MailProvider.
func (p *MailProvider) SetSenderInferenceClassificationOverride(
	_ context.Context,
	_ domainshared.AccountID,
	override domainmail.SenderClassificationOverride,
) (domainmail.InferenceClassification, error) {
	p.write("SetSenderInferenceClassificationOverride")
	p.mu.Lock()
	p.senderOverrides = append(p.senderOverrides, override)
	p.mu.Unlock()
	if p.SetSenderOverrideFn != nil {
		return p.SetSenderOverrideFn(override)
	}
	return override.ClassifyAs(), nil
}

// MarkFolderRead implements appmail.MailProvider.
func (p *MailProvider) MarkFolderRead(context.Context, domainmail.FolderReference) (appmail.MarkFolderReadReport, error) {
	p.write("MarkFolderRead")
	if p.MarkFolderFn != nil {
		return p.MarkFolderFn()
	}
	return appmail.NoUnreadReport(), nil
}

// SetMessageFollowUpFlagStatus implements appmail.MailProvider.
func (p *MailProvider) SetMessageFollowUpFlagStatus(
	_ context.Context,
	_ domainmail.FolderReference,
	_ domainshared.MessageID,
	status domainmail.FollowUpFlagStatus,
) (domainmail.FollowUpFlagStatus, error) {
	p.write("SetMessageFollowUpFlagStatus")
	if p.SetFlagFn != nil {
		return p.SetFlagFn(status)
	}
	return status, nil
}

// MoveMessage implements appmail.MailProvider.
func (p *MailProvider) MoveMessage(
	_ context.Context,
	_ domainmail.FolderReference,
	id domainshared.MessageID,
	_ domainmail.FolderReference,
) (domainshared.MessageID, error) {
	p.write("MoveMessage")
	if p.MoveFn != nil {
		return p.MoveFn(id)
	}
	return id, nil
}

// CopyMessage implements appmail.MailProvider.
func (p *MailProvider) CopyMessage(
	_ context.Context,
	_ domainmail.FolderReference,
	id domainshared.MessageID,
	_ domainmail.FolderReference,
) (domainshared.MessageID, error) {
	p.write("CopyMessage")
	if p.CopyFn != nil {
		return p.CopyFn(id)
	}
	return MessageID("copy-of-" + id.Value()), nil
}

// PermanentDeleteMessage implements appmail.MailProvider.
func (p *MailProvider) PermanentDeleteMessage(context.Context, domainmail.FolderReference, domainshared.MessageID) error {
	p.write("PermanentDeleteMessage")
	if p.PermanentDeleteFn != nil {
		return p.PermanentDeleteFn()
	}
	return nil
}

// EmptyFolder implements appmail.MailProvider.
func (p *MailProvider) EmptyFolder(context.Context, domainmail.FolderReference) (appmail.EmptyFolderReport, error) {
	p.write("EmptyFolder")
	if p.EmptyFolderFn != nil {
		return p.EmptyFolderFn()
	}
	return appmail.FolderEmptiedReport(), nil
}

// EmptyFolderToDeletedItems implements appmail.MailProvider.
func (p *MailProvider) EmptyFolderToDeletedItems(
	context.Context,
	domainmail.FolderReference,
	domainmail.FolderReference,
) (appmail.EmptyFolderReport, error) {
	p.write("EmptyFolderToDeletedItems")
	if p.EmptyToDeletedFn != nil {
		return p.EmptyToDeletedFn()
	}
	return appmail.FolderEmptiedReport(), nil
}

// SetJunkStatus implements appmail.MailProvider.
func (p *MailProvider) SetJunkStatus(
	_ context.Context,
	_ domainmail.FolderReference,
	id domainshared.MessageID,
	_ domainmail.JunkStatus,
	_ domainshared.FolderID,
) (domainshared.MessageID, error) {
	p.write("SetJunkStatus")
	if p.JunkFn != nil {
		return p.JunkFn(id)
	}
	return id, nil
}

// WellKnownFolder implements appmail.MailProvider.
func (p *MailProvider) WellKnownFolder(
	_ context.Context,
	_ domainshared.AccountID,
	kind domainmail.FolderKind,
) (domainmail.FolderReference, bool, error) {
	p.Record("WellKnownFolder")
	folder, found := p.WellKnown[kind]
	return folder, found, nil
}

// FolderKinds implements appmail.MailProvider.
func (p *MailProvider) FolderKinds(context.Context, domainshared.AccountID) (domainmail.FolderKindResolution, error) {
	p.Record("FolderKinds")
	if p.Kinds == nil {
		return domainmail.FolderKindResolution{}, appshared.ErrUnsupportedOperation
	}
	return p.Kinds()
}

// VerifiedSenders implements appmail.MailProvider.
func (p *MailProvider) VerifiedSenders(context.Context, domainshared.AccountID) ([]domainmail.Recipient, error) {
	p.Record("VerifiedSenders")
	if p.VerifiedSendersFn != nil {
		return p.VerifiedSendersFn()
	}
	return slices.Clone(p.Senders), nil
}

// SendMail implements appmail.MailProvider.
func (p *MailProvider) SendMail(_ context.Context, _ domainshared.AccountID, draft domainmail.Draft) error {
	p.recordSend(draft.OutgoingBody(), draft.From())
	p.mu.Lock()
	p.sentAttachments = append(p.sentAttachments, draft.Attachments())
	p.mu.Unlock()
	return p.send("SendMail")
}

// ListMessageAttachments implements appmail.MailProvider.
func (p *MailProvider) ListMessageAttachments(
	_ context.Context,
	folder domainmail.FolderReference,
	messageID domainshared.MessageID,
) ([]domainmail.Attachment, error) {
	p.Record("ListMessageAttachments")
	if p.ListAttachmentsFn != nil {
		return p.ListAttachmentsFn(folder, messageID)
	}
	p.mu.Lock()
	defer p.mu.Unlock()
	return slices.Clone(p.AttachmentsByMessage[messageID]), nil
}

// DownloadMessageAttachment implements appmail.MailProvider.
func (p *MailProvider) DownloadMessageAttachment(
	_ context.Context,
	folder domainmail.FolderReference,
	messageID domainshared.MessageID,
	attachmentID domainmail.AttachmentID,
) ([]byte, error) {
	p.Record("DownloadMessageAttachment")
	if p.DownloadAttachmentFn != nil {
		return p.DownloadAttachmentFn(folder, messageID, attachmentID)
	}
	p.mu.Lock()
	defer p.mu.Unlock()
	data, ok := p.AttachmentBytesByID[attachmentID.Value()]
	if !ok {
		return nil, appmail.ErrAttachmentNotFound
	}
	return slices.Clone(data), nil
}

// ReplyToMessage implements appmail.MailProvider.
func (p *MailProvider) ReplyToMessage(_ context.Context, _ domainshared.AccountID, draft domainmail.ReplyDraft) error {
	p.recordSend(draft.OutgoingBody(), draft.From())
	return p.send("ReplyToMessage")
}

func (p *MailProvider) send(method string) error {
	p.write(method)
	if p.SendFn != nil {
		return p.SendFn()
	}
	return nil
}

// ReadForwardSourceText implements appmail.MailProvider.
func (p *MailProvider) ReadForwardSourceText(
	context.Context,
	domainshared.AccountID,
	domainmail.ReplySource,
) (domainmail.ForwardSourceText, error) {
	p.Record("ReadForwardSourceText")
	if p.ForwardSourceFn != nil {
		return p.ForwardSourceFn()
	}
	return domainmail.NewForwardSourceText(domainmail.ForwardHeaders{}, domainmail.NewPlainTextBody("source")), nil
}

// ReadReplyContext implements appmail.MailProvider.
func (p *MailProvider) ReadReplyContext(
	context.Context,
	domainshared.AccountID,
	domainmail.ReplySource,
) (domainmail.ReplyContext, error) {
	p.Record("ReadReplyContext")
	if p.ReplyContextFn != nil {
		return p.ReplyContextFn()
	}
	sender := Must(domainmail.ParseRecipient("sender@example.test"))
	addressing := domainmail.NewReplyAddressing(nil, domainshared.Some(sender), nil, nil)
	return domainmail.NewReplyContext(addressing, false), nil
}

// SetReplyAllDraftRecipients implements appmail.MailProvider.
func (p *MailProvider) SetReplyAllDraftRecipients(
	_ context.Context,
	_ domainshared.AccountID,
	_ domainshared.MessageID,
	recipients domainmail.ReplyAllRecipients,
) error {
	p.write("SetReplyAllDraftRecipients")
	if p.SetDraftRecipientsFn != nil {
		return p.SetDraftRecipientsFn(recipients)
	}
	return nil
}

// CreateReplyAllDraft implements appmail.MailProvider.
func (p *MailProvider) CreateReplyAllDraft(
	_ context.Context,
	_ domainshared.AccountID,
	draft domainmail.ReplyAllDraft,
) (domainshared.MessageID, error) {
	p.recordSend(draft.OutgoingBody(), draft.From())
	return p.createDraft("CreateReplyAllDraft")
}

// CreateForwardDraft implements appmail.MailProvider.
func (p *MailProvider) CreateForwardDraft(
	_ context.Context,
	_ domainshared.AccountID,
	submission domainmail.ForwardSubmission,
) (domainshared.MessageID, error) {
	p.recordSend(submission.OutgoingBody(), submission.From())
	return p.createDraft("CreateForwardDraft")
}

func (p *MailProvider) createDraft(method string) (domainshared.MessageID, error) {
	p.write(method)
	if p.CreateDraftFn != nil {
		return p.CreateDraftFn()
	}
	return MessageID("draft"), nil
}

// SendDraft implements appmail.MailProvider.
func (p *MailProvider) SendDraft(context.Context, domainshared.AccountID, domainshared.MessageID) error {
	p.write("SendDraft")
	if p.SendDraftFn != nil {
		return p.SendDraftFn()
	}
	return nil
}

// LoadServerDraft implements appmail.MailProvider.
func (p *MailProvider) LoadServerDraft(
	_ context.Context,
	account domainshared.AccountID,
	id domainshared.MessageID,
) (domainmail.VersionedServerDraft, error) {
	p.Record("LoadServerDraft")
	if p.LoadDraftFn != nil {
		return p.LoadDraftFn(id)
	}
	return serverDraft(account, id, "v1", emptyDraftContent())
}

// CreateServerDraft implements appmail.MailProvider.
func (p *MailProvider) CreateServerDraft(
	_ context.Context,
	account domainshared.AccountID,
	operationID domainmail.DraftOperationID,
	content domainmail.DraftContent,
) (domainmail.VersionedServerDraft, error) {
	p.write("CreateServerDraft")
	p.mu.Lock()
	p.createdDrafts = append(p.createdDrafts, content)
	p.draftOperations = append(p.draftOperations, operationID)
	p.mu.Unlock()
	if p.CreateServerDraftFn != nil {
		return p.CreateServerDraftFn(operationID, content)
	}
	return serverDraft(account, MessageID("server-draft"), "v1", content)
}

// RecoverServerDraftCreation implements appmail.MailProvider.
func (p *MailProvider) RecoverServerDraftCreation(
	_ context.Context,
	_ domainshared.AccountID,
	operationID domainmail.DraftOperationID,
) (domainmail.VersionedServerDraft, error) {
	p.Record("RecoverServerDraftCreation")
	if p.RecoverDraftFn != nil {
		return p.RecoverDraftFn(operationID)
	}
	return domainmail.VersionedServerDraft{}, appmail.ErrDraftCreationNotFound
}

// UpdateServerDraft implements appmail.MailProvider.
func (p *MailProvider) UpdateServerDraft(
	_ context.Context,
	account domainshared.AccountID,
	update domainmail.DraftUpdate,
) (domainmail.VersionedServerDraft, error) {
	p.write("UpdateServerDraft")
	p.mu.Lock()
	p.draftUpdates = append(p.draftUpdates, update)
	p.mu.Unlock()
	if p.UpdateServerDraftFn != nil {
		return p.UpdateServerDraftFn(update)
	}
	return serverDraft(account, update.Source().MessageID(), "v2", update.Updated())
}

// DiscardServerDraft implements appmail.MailProvider.
func (p *MailProvider) DiscardServerDraft(
	_ context.Context,
	_ domainshared.AccountID,
	id domainshared.MessageID,
	version domainmail.DraftVersion,
) error {
	p.write("DiscardServerDraft")
	if p.DiscardServerDraftFn != nil {
		return p.DiscardServerDraftFn(id, version)
	}
	return nil
}

// SendSavedDraft implements appmail.MailProvider.
func (p *MailProvider) SendSavedDraft(
	_ context.Context,
	_ domainshared.AccountID,
	draft domainmail.VersionedServerDraft,
) error {
	p.write("SendSavedDraft")
	if p.SendSavedDraftFn != nil {
		return p.SendSavedDraftFn(draft)
	}
	return nil
}

// CreatedDrafts returns the content of each CreateServerDraft the provider received, in order.
func (p *MailProvider) CreatedDrafts() []domainmail.DraftContent {
	p.mu.Lock()
	defer p.mu.Unlock()
	return slices.Clone(p.createdDrafts)
}

// DraftOperations returns the operation ID of each CreateServerDraft the provider received, in order.
func (p *MailProvider) DraftOperations() []domainmail.DraftOperationID {
	p.mu.Lock()
	defer p.mu.Unlock()
	return slices.Clone(p.draftOperations)
}

// DraftUpdates returns each UpdateServerDraft the provider received, in order.
func (p *MailProvider) DraftUpdates() []domainmail.DraftUpdate {
	p.mu.Lock()
	defer p.mu.Unlock()
	return slices.Clone(p.draftUpdates)
}

func emptyDraftContent() domainmail.DraftContent {
	content, err := domainmail.NewDraftContent(nil, nil, nil, "", domainmail.NewPlainTextBody(""), domainshared.None[domainmail.Recipient]())
	if err != nil {
		panic("applicationtest: empty draft content: " + err.Error())
	}
	return content
}

// ServerDraft builds a draft the fake provider could return, from synthetic parts.
func ServerDraft(
	account domainshared.AccountID,
	id domainshared.MessageID,
	version string,
	content domainmail.DraftContent,
) domainmail.VersionedServerDraft {
	draft, err := serverDraft(account, id, version, content)
	if err != nil {
		panic("applicationtest: server draft: " + err.Error())
	}
	return draft
}

func serverDraft(
	account domainshared.AccountID,
	id domainshared.MessageID,
	version string,
	content domainmail.DraftContent,
) (domainmail.VersionedServerDraft, error) {
	changeKey, err := domainmail.NewDraftVersion(version)
	if err != nil {
		return domainmail.VersionedServerDraft{}, err
	}
	return domainmail.NewVersionedServerDraft(account, id, changeKey, content)
}
