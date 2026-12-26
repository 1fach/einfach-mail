package applicationtest

import (
	"context"
	"fmt"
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
	content domainshared.Option[domainmail.MessageContent]
}

type MailCache struct {
	CallLog

	mu           sync.Mutex
	account      domainshared.AccountID
	folders      []domainmail.Folder
	deltaCursor  domainshared.Option[domainmail.FolderDeltaCursor]
	messages     map[domainmail.FolderReference][]cachedEntry
	states       map[domainmail.FolderReference]appmail.SyncState
	writeMarkers map[domainmail.FolderReference]bool
	pending      domainshared.Option[domainmail.PendingSend]
	pendingDraft domainshared.Option[domainmail.PendingDraftSave]
	signature    domainmail.Signature
	recovery     domainshared.Option[domainmail.ComposerRecovery]
	// recoverySaveGate holds each SaveComposerRecovery until it is closed.
	recoverySaveGate chan struct{}
	masterCats       []domainmail.MasterCategory
	contacts         []domainmail.Contact
	cutoff           domainshared.Option[time.Time]
	unresolvedKinds  bool
	failures         map[string]error
	folderFailures   map[folderFailure]error
}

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

// FailFolder applies only to the write marker and cached message removal
// methods.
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

func (c *MailCache) SeedFolders(folders ...domainmail.Folder) {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.folders = slices.Clone(folders)
}

// SeedMessage caches a message. A body is cached with no recipients, as the
// real cache keeps a body only together with its recipients.
func (c *MailCache) SeedMessage(message domainmail.Message, body domainshared.Option[domainmail.MessageBody]) {
	content := domainshared.None[domainmail.MessageContent]()
	if stored, ok := body.Get(); ok {
		content = domainshared.Some(domainmail.NewMessageContent(stored, domainmail.MessageRecipients{}))
	}
	c.SeedMessageContent(message, content)
}

// SeedMessageContent caches a message with its body and recipients, or with
// neither.
func (c *MailCache) SeedMessageContent(message domainmail.Message, content domainshared.Option[domainmail.MessageContent]) {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.messages[message.Folder()] = append(c.messages[message.Folder()], cachedEntry{message: message, content: content})
}

func (c *MailCache) SeedPendingSend(pending domainmail.PendingSend) {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.pending = domainshared.Some(pending)
}

func (c *MailCache) SeedPendingDraftSave(pending domainmail.PendingDraftSave) {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.pendingDraft = domainshared.Some(pending)
}

func (c *MailCache) PendingDraft() (domainmail.PendingDraftSave, bool) {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.pendingDraft.Get()
}

func (c *MailCache) WriteMarker(folder domainmail.FolderReference) bool {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.writeMarkers[folder]
}

func (c *MailCache) Pending() (domainmail.PendingSend, bool) {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.pending.Get()
}

func (c *MailCache) SeedSignature(sig domainmail.Signature) {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.signature = sig
}

func (c *MailCache) Signature() domainmail.Signature {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.signature
}

func (c *MailCache) Cutoff() (time.Time, bool) {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.cutoff.Get()
}

func (c *MailCache) Entry(
	folder domainmail.FolderReference,
	id domainshared.MessageID,
) (domainmail.Message, domainshared.Option[domainmail.MessageContent], bool) {
	c.mu.Lock()
	defer c.mu.Unlock()
	index := c.indexLocked(folder, id)
	if index < 0 {
		return domainmail.Message{}, domainshared.None[domainmail.MessageContent](), false
	}
	entry := c.messages[folder][index]
	return entry.message, entry.content, true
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

func (c *MailCache) LoadFolderDeltaCursor(_ context.Context, account domainshared.AccountID) (domainmail.FolderDeltaCursor, bool, error) {
	c.mu.Lock()
	defer c.mu.Unlock()
	if err := c.begin("LoadFolderDeltaCursor", account); err != nil {
		return domainmail.FolderDeltaCursor{}, false, err
	}
	cursor, found := c.deltaCursor.Get()
	return cursor, found, nil
}

func (c *MailCache) ClearFolderDeltaCursor(_ context.Context, account domainshared.AccountID) error {
	c.mu.Lock()
	defer c.mu.Unlock()
	if err := c.begin("ClearFolderDeltaCursor", account); err != nil {
		return err
	}
	c.deltaCursor = domainshared.None[domainmail.FolderDeltaCursor]()
	return nil
}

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

// ApplyFolderDelta mirrors the real cache: upserts keep a folder's kind,
// removals cascade to children, and a round that leaves a missing parent or a
// parent cycle changes nothing.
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

func (c *MailCache) HasUnresolvedFolderKinds(_ context.Context, account domainshared.AccountID) (bool, error) {
	c.mu.Lock()
	defer c.mu.Unlock()
	if err := c.begin("HasUnresolvedFolderKinds", account); err != nil {
		return false, err
	}
	return c.unresolvedKinds, nil
}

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

func (c *MailCache) ListFolders(_ context.Context, account domainshared.AccountID) ([]domainmail.Folder, error) {
	c.mu.Lock()
	defer c.mu.Unlock()
	if err := c.begin("ListFolders", account); err != nil {
		return nil, err
	}
	return slices.Clone(c.folders), nil
}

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
	return appmail.CachedMessage{Message: entry.message, Content: entry.content}, true, nil
}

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

func (c *MailCache) SeedMasterCategories(categories ...domainmail.MasterCategory) {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.masterCats = slices.Clone(categories)
}

func (c *MailCache) MasterCategories() []domainmail.MasterCategory {
	c.mu.Lock()
	defer c.mu.Unlock()
	return slices.Clone(c.masterCats)
}

func (c *MailCache) ListMasterCategories(_ context.Context, account domainshared.AccountID) ([]domainmail.MasterCategory, error) {
	c.mu.Lock()
	defer c.mu.Unlock()
	if err := c.begin("ListMasterCategories", account); err != nil {
		return nil, err
	}
	return slices.Clone(c.masterCats), nil
}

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

func (c *MailCache) SeedContacts(contacts ...domainmail.Contact) {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.contacts = slices.Clone(contacts)
}

func (c *MailCache) Contacts() []domainmail.Contact {
	c.mu.Lock()
	defer c.mu.Unlock()
	return slices.Clone(c.contacts)
}

func (c *MailCache) ListContacts(_ context.Context, account domainshared.AccountID) ([]domainmail.Contact, error) {
	c.mu.Lock()
	defer c.mu.Unlock()
	if err := c.begin("ListContacts", account); err != nil {
		return nil, err
	}
	return slices.Clone(c.contacts), nil
}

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

func (c *MailCache) FolderWriteSyncRequired(_ context.Context, folder domainmail.FolderReference) (bool, error) {
	c.mu.Lock()
	defer c.mu.Unlock()
	if err := c.begin("FolderWriteSyncRequired", folder.AccountID()); err != nil {
		return false, err
	}
	return c.writeMarkers[folder], nil
}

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

func (c *MailCache) ClearFolderWriteSyncRequirement(_ context.Context, folder domainmail.FolderReference) error {
	c.mu.Lock()
	defer c.mu.Unlock()
	if err := c.beginFolder("ClearFolderWriteSyncRequirement", folder); err != nil {
		return err
	}
	delete(c.writeMarkers, folder)
	return nil
}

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

func (c *MailCache) MoveCachedMessage(
	_ context.Context,
	source, destination domainmail.FolderReference,
	sourceID, destinationID domainshared.MessageID,
) error {
	return c.transfer("MoveCachedMessage", source, destination, sourceID, destinationID, true)
}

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
		c.messages[destination] = append(c.messages[destination], cachedEntry{message: moved, content: entry.content})
	}
	return nil
}

func (c *MailCache) StoreMessageContent(
	_ context.Context,
	folder domainmail.FolderReference,
	id domainshared.MessageID,
	content domainmail.MessageContent,
) error {
	c.mu.Lock()
	defer c.mu.Unlock()
	if err := c.begin("StoreMessageContent", folder.AccountID()); err != nil {
		return err
	}
	index := c.indexLocked(folder, id)
	if index < 0 {
		return appmail.ErrMessageNotCached
	}
	c.messages[folder][index].content = domainshared.Some(content)
	return nil
}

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

func (c *MailCache) LoadPendingDraftSave(
	_ context.Context,
	account domainshared.AccountID,
) (domainmail.PendingDraftSave, bool, error) {
	c.mu.Lock()
	defer c.mu.Unlock()
	if err := c.begin("LoadPendingDraftSave", account); err != nil {
		return domainmail.PendingDraftSave{}, false, err
	}
	pending, found := c.pendingDraft.Get()
	return pending, found, nil
}

func (c *MailCache) StagePendingDraftSave(_ context.Context, pending domainmail.PendingDraftSave) error {
	c.mu.Lock()
	defer c.mu.Unlock()
	if err := c.begin("StagePendingDraftSave", pending.AccountID()); err != nil {
		return err
	}
	if c.pendingDraft.IsSome() {
		return appmail.ErrDraftSaveAlreadyPending
	}
	c.pendingDraft = domainshared.Some(pending)
	return nil
}

func (c *MailCache) AdvancePendingDraftSave(_ context.Context, pending domainmail.PendingDraftSave) error {
	c.mu.Lock()
	defer c.mu.Unlock()
	if err := c.begin("AdvancePendingDraftSave", pending.AccountID()); err != nil {
		return err
	}
	stored, found := c.pendingDraft.Get()
	if !found {
		return appmail.ErrPendingDraftSaveNotFound
	}
	if stored.OperationID() != pending.OperationID() {
		return appmail.ErrPendingDraftSaveMismatch
	}
	c.pendingDraft = domainshared.Some(pending)
	return nil
}

func (c *MailCache) ClearPendingDraftSave(
	_ context.Context,
	account domainshared.AccountID,
	operationID domainmail.DraftOperationID,
) error {
	c.mu.Lock()
	defer c.mu.Unlock()
	if err := c.begin("ClearPendingDraftSave", account); err != nil {
		return err
	}
	stored, found := c.pendingDraft.Get()
	if !found {
		return appmail.ErrPendingDraftSaveNotFound
	}
	if stored.OperationID() != operationID {
		return appmail.ErrPendingDraftSaveMismatch
	}
	c.pendingDraft = domainshared.None[domainmail.PendingDraftSave]()
	return nil
}

func (c *MailCache) LoadSignature(_ context.Context, account domainshared.AccountID) (domainmail.Signature, error) {
	c.mu.Lock()
	defer c.mu.Unlock()
	if err := c.begin("LoadSignature", account); err != nil {
		return domainmail.Signature{}, err
	}
	return c.signature, nil
}

func (c *MailCache) SaveSignature(_ context.Context, account domainshared.AccountID, sig domainmail.Signature) error {
	c.mu.Lock()
	defer c.mu.Unlock()
	if err := c.begin("SaveSignature", account); err != nil {
		return err
	}
	c.signature = sig
	return nil
}

func (c *MailCache) LoadComposerRecovery(_ context.Context, account domainshared.AccountID) (domainmail.ComposerRecovery, bool, error) {
	c.mu.Lock()
	defer c.mu.Unlock()
	if err := c.begin("LoadComposerRecovery", account); err != nil {
		return domainmail.ComposerRecovery{}, false, err
	}
	recovery, found := c.recovery.Get()
	return recovery, found, nil
}

func (c *MailCache) SaveComposerRecovery(_ context.Context, account domainshared.AccountID, recovery domainmail.ComposerRecovery) error {
	c.mu.Lock()
	gate := c.recoverySaveGate
	c.mu.Unlock()
	if gate != nil {
		c.Record("SaveComposerRecoveryHeld")
		<-gate
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	if err := c.begin("SaveComposerRecovery", account); err != nil {
		return err
	}
	c.recovery = domainshared.Some(recovery)
	return nil
}

func (c *MailCache) ClearComposerRecovery(_ context.Context, account domainshared.AccountID) error {
	c.mu.Lock()
	defer c.mu.Unlock()
	if err := c.begin("ClearComposerRecovery", account); err != nil {
		return err
	}
	c.recovery = domainshared.None[domainmail.ComposerRecovery]()
	return nil
}

// HoldComposerRecoverySaves makes each SaveComposerRecovery wait, from now on,
// until release is called. A save that waits is recorded as
// SaveComposerRecoveryHeld.
func (c *MailCache) HoldComposerRecoverySaves() (release func()) {
	gate := make(chan struct{})
	c.mu.Lock()
	c.recoverySaveGate = gate
	c.mu.Unlock()
	var once sync.Once
	return func() { once.Do(func() { close(gate) }) }
}

// ComposerRecovery is the kept message as the cache holds it now.
func (c *MailCache) ComposerRecovery() (domainmail.ComposerRecovery, bool) {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.recovery.Get()
}

// SeedComposerRecovery keeps a message as an earlier session left it.
func (c *MailCache) SeedComposerRecovery(recovery domainmail.ComposerRecovery) {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.recovery = domainshared.Some(recovery)
}

// MailProvider's exported fields are set before use. Each write calls its
// function field when set and otherwise confirms the request. Delta pages come
// from the per-folder queue in Deltas, then default to an empty complete round.
type MailProvider struct {
	CallLog

	mu sync.Mutex

	Capabilities   domainaccount.MailCapabilities
	CapabilitiesFn func() (domainaccount.MailCapabilities, error)
	Folders        []domainmail.Folder
	// FolderDeltaFn is nil for a provider without folder delta.
	FolderDeltaFn func(continuation domainshared.Option[domainmail.FolderDeltaCursor]) (domainmail.FolderDeltaRound, error)
	// FolderUnreadFn is nil for a provider that cannot read one folder's count.
	FolderUnreadFn func(folder domainmail.FolderReference) (domainshared.Option[domainmail.UnreadCount], error)
	Hierarchy      func() (appmail.FolderHierarchySnapshot, error)
	Kinds          func() (domainmail.FolderKindResolution, error)
	WellKnown      map[domainmail.FolderKind]domainmail.FolderReference
	Deltas         map[domainmail.FolderReference][]DeltaStep
	Body           domainmail.MessageBody
	// Recipients are the To, Cc and Bcc recipients FetchMessageContent returns.
	Recipients domainmail.MessageRecipients
	// ContentBodyFn replaces the body FetchMessageContent returns, which is Body.
	ContentBodyFn func(ctx context.Context) (domainmail.MessageBody, error)

	SetReadStateFn      func(requested domainmail.ReadState) (domainmail.ReadState, error)
	SetFlagFn           func(requested domainmail.FollowUpFlagStatus) (domainmail.FollowUpFlagStatus, error)
	MarkFolderFn        func() (appmail.MarkFolderReadReport, error)
	MoveFn              func(id domainshared.MessageID) (domainshared.MessageID, error)
	CopyFn              func(id domainshared.MessageID) (domainshared.MessageID, error)
	JunkFn              func(id domainshared.MessageID) (domainshared.MessageID, error)
	SetClassificationFn func(requested domainmail.InferenceClassification) (domainmail.InferenceClassification, error)
	MasterCategories    []domainmail.MasterCategory
	MasterCategoriesFn  func() ([]domainmail.MasterCategory, error)
	Contacts            []domainmail.Contact
	ContactsFn          func() ([]domainmail.Contact, error)
	SetCategoriesFn     func(requested []domainmail.CategoryName) ([]domainmail.CategoryName, error)
	SetSenderOverrideFn func(override domainmail.SenderClassificationOverride) (domainmail.InferenceClassification, error)
	PermanentDeleteFn   func() error
	EmptyFolderFn       func() (appmail.EmptyFolderReport, error)
	DeleteFolderFn      func() error
	EmptyToDeletedFn    func() (appmail.EmptyFolderReport, error)
	FolderWriteFn       func(account domainshared.AccountID) (domainmail.FolderReference, error)
	SendFn              func() error
	CreateDraftFn       func() (domainshared.MessageID, error)
	SendDraftFn         func() error
	ForwardSourceFn     func() (domainmail.ForwardSourceText, error)
	// ReplyContextFn replaces the default: a source from sender@example.test, with
	// nobody else addressed and nothing for a forward to drop.
	ReplyContextFn       func() (domainmail.ReplyContext, error)
	SetDraftRecipientsFn func(recipients domainmail.ReplyAllRecipients) error
	// AttachFilesFn replaces the default no-op that succeeds.
	AttachFilesFn func(files []domainmail.OutgoingAttachment) error

	// SearchFn is nil for a provider without server search.
	SearchFn func(
		ctx context.Context,
		folder domainmail.FolderReference,
		query domainmail.SearchQuery,
		cursor domainshared.Option[appmail.SearchCursor],
	) (appmail.SearchPage, error)

	// LoadDraftFn replaces the default, an empty draft at version "v1".
	LoadDraftFn func(id domainshared.MessageID) (domainmail.VersionedServerDraft, error)
	// CreateServerDraftFn replaces the default, which creates "server-draft" at
	// version "v1".
	CreateServerDraftFn func(
		operationID domainmail.DraftOperationID,
		content domainmail.DraftContent,
	) (domainmail.VersionedServerDraft, error)
	// RecoverDraftFn replaces the default, which finds that nothing was created.
	RecoverDraftFn func(operationID domainmail.DraftOperationID) (domainmail.VersionedServerDraft, error)
	// UpdateServerDraftFn replaces the default, which confirms at version "v2".
	UpdateServerDraftFn  func(update domainmail.DraftUpdate) (domainmail.VersionedServerDraft, error)
	DiscardServerDraftFn func(id domainshared.MessageID, version domainmail.DraftVersion) error
	SendSavedDraftFn     func(draft domainmail.VersionedServerDraft) error
	// OnWrite runs at the start of every write, before its function field.
	OnWrite              func(method string)
	Senders              []domainmail.Recipient
	VerifiedSendersFn    func() ([]domainmail.Recipient, error)
	AttachmentsByMessage map[domainshared.MessageID][]domainmail.Attachment
	ListAttachmentsFn    func(folder domainmail.FolderReference, messageID domainshared.MessageID) ([]domainmail.Attachment, error)
	AttachmentBytesByID  map[string][]byte
	DownloadAttachmentFn func(folder domainmail.FolderReference, messageID domainshared.MessageID, attachmentID domainmail.AttachmentID) ([]byte, error)

	sentBodies        []string
	sentOutgoing      []domainmail.OutgoingBody
	sentFroms         []domainshared.Option[domainmail.Recipient]
	sentAttachments   [][]domainmail.OutgoingAttachment
	senderOverrides   []domainmail.SenderClassificationOverride
	categoryWrites    [][]domainmail.CategoryName
	createdDrafts     []domainmail.DraftContent
	createdDraftFiles [][]domainmail.OutgoingAttachment
	draftOperations   []domainmail.DraftOperationID
	draftUpdates      []domainmail.DraftUpdate
}

func (p *MailProvider) CategoryWrites() [][]domainmail.CategoryName {
	p.mu.Lock()
	defer p.mu.Unlock()
	return slices.Clone(p.categoryWrites)
}

func (p *MailProvider) SenderOverrides() []domainmail.SenderClassificationOverride {
	p.mu.Lock()
	defer p.mu.Unlock()
	return slices.Clone(p.senderOverrides)
}

func (p *MailProvider) SentBodies() []string {
	p.mu.Lock()
	defer p.mu.Unlock()
	return slices.Clone(p.sentBodies)
}

// SentFroms reports None for the primary address.
func (p *MailProvider) SentFroms() []domainshared.Option[domainmail.Recipient] {
	p.mu.Lock()
	defer p.mu.Unlock()
	return slices.Clone(p.sentFroms)
}

// SentAttachments lists the files each send, reply, reply-all or forward carried.
func (p *MailProvider) SentAttachments() [][]domainmail.OutgoingAttachment {
	p.mu.Lock()
	defer p.mu.Unlock()
	out := make([][]domainmail.OutgoingAttachment, len(p.sentAttachments))
	for i, list := range p.sentAttachments {
		out[i] = slices.Clone(list)
	}
	return out
}

func (p *MailProvider) SentOutgoingBodies() []domainmail.OutgoingBody {
	p.mu.Lock()
	defer p.mu.Unlock()
	return slices.Clone(p.sentOutgoing)
}

func (p *MailProvider) recordSend(
	body domainmail.OutgoingBody,
	from domainshared.Option[domainmail.Recipient],
	files []domainmail.OutgoingAttachment,
) {
	p.mu.Lock()
	defer p.mu.Unlock()
	p.sentAttachments = append(p.sentAttachments, files)
	p.sentBodies = append(p.sentBodies, body.PlainText())
	p.sentOutgoing = append(p.sentOutgoing, body)
	p.sentFroms = append(p.sentFroms, from)
}

type DeltaStep struct {
	Response appmail.DeltaResponse
	Err      error
}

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

func (p *MailProvider) MailCapabilities(context.Context, domainshared.AccountID) (domainaccount.MailCapabilities, error) {
	p.Record("MailCapabilities")
	if p.CapabilitiesFn != nil {
		return p.CapabilitiesFn()
	}
	return p.Capabilities, nil
}

func (p *MailProvider) ListFolders(context.Context, domainshared.AccountID) ([]domainmail.Folder, error) {
	p.Record("ListFolders")
	return slices.Clone(p.Folders), nil
}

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

func (p *MailProvider) FreshFolderHierarchy(context.Context, domainshared.AccountID) (appmail.FolderHierarchySnapshot, error) {
	p.Record("FreshFolderHierarchy")
	if p.Hierarchy == nil {
		return appmail.FolderHierarchySnapshot{}, appshared.ErrUnsupportedOperation
	}
	return p.Hierarchy()
}

func (p *MailProvider) CreateFolder(
	_ context.Context,
	account domainshared.AccountID,
	_ appmail.FolderCreateRequest,
) (domainmail.FolderReference, error) {
	return p.folderWrite("CreateFolder", account)
}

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

// SearchMessages is a read, so it is not logged as a write.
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

func (p *MailProvider) FetchMessageContent(
	ctx context.Context,
	_ domainmail.FolderReference,
	_ domainshared.MessageID,
) (domainmail.MessageContent, error) {
	p.Record("FetchMessageContent")
	body := p.Body
	if p.ContentBodyFn != nil {
		var err error
		if body, err = p.ContentBodyFn(ctx); err != nil {
			return domainmail.MessageContent{}, err
		}
	}
	return domainmail.NewMessageContent(body, p.Recipients), nil
}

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

func (p *MailProvider) ListMasterCategories(context.Context, domainshared.AccountID) ([]domainmail.MasterCategory, error) {
	p.Record("ListMasterCategories")
	if p.MasterCategoriesFn != nil {
		return p.MasterCategoriesFn()
	}
	return slices.Clone(p.MasterCategories), nil
}

func (p *MailProvider) ListContacts(context.Context, domainshared.AccountID) ([]domainmail.Contact, error) {
	p.Record("ListContacts")
	if p.ContactsFn != nil {
		return p.ContactsFn()
	}
	return slices.Clone(p.Contacts), nil
}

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

func (p *MailProvider) MarkFolderRead(context.Context, domainmail.FolderReference) (appmail.MarkFolderReadReport, error) {
	p.write("MarkFolderRead")
	if p.MarkFolderFn != nil {
		return p.MarkFolderFn()
	}
	return appmail.NoUnreadReport(), nil
}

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

func (p *MailProvider) PermanentDeleteMessage(context.Context, domainmail.FolderReference, domainshared.MessageID) error {
	p.write("PermanentDeleteMessage")
	if p.PermanentDeleteFn != nil {
		return p.PermanentDeleteFn()
	}
	return nil
}

func (p *MailProvider) EmptyFolder(context.Context, domainmail.FolderReference) (appmail.EmptyFolderReport, error) {
	p.write("EmptyFolder")
	if p.EmptyFolderFn != nil {
		return p.EmptyFolderFn()
	}
	return appmail.FolderEmptiedReport(), nil
}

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

func (p *MailProvider) WellKnownFolder(
	_ context.Context,
	_ domainshared.AccountID,
	kind domainmail.FolderKind,
) (domainmail.FolderReference, bool, error) {
	p.Record("WellKnownFolder")
	folder, found := p.WellKnown[kind]
	return folder, found, nil
}

func (p *MailProvider) FolderKinds(context.Context, domainshared.AccountID) (domainmail.FolderKindResolution, error) {
	p.Record("FolderKinds")
	if p.Kinds == nil {
		return domainmail.FolderKindResolution{}, appshared.ErrUnsupportedOperation
	}
	return p.Kinds()
}

func (p *MailProvider) VerifiedSenders(context.Context, domainshared.AccountID) ([]domainmail.Recipient, error) {
	p.Record("VerifiedSenders")
	if p.VerifiedSendersFn != nil {
		return p.VerifiedSendersFn()
	}
	return slices.Clone(p.Senders), nil
}

func (p *MailProvider) SendMail(_ context.Context, _ domainshared.AccountID, draft domainmail.Draft) error {
	p.recordSend(draft.OutgoingBody(), draft.From(), draft.Attachments())
	return p.send("SendMail")
}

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

func (p *MailProvider) ReplyToMessage(_ context.Context, _ domainshared.AccountID, draft domainmail.ReplyDraft) error {
	p.recordSend(draft.OutgoingBody(), draft.From(), draft.Attachments())
	return p.send("ReplyToMessage")
}

func (p *MailProvider) send(method string) error {
	p.write(method)
	if p.SendFn != nil {
		return p.SendFn()
	}
	return nil
}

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

func (p *MailProvider) AttachFilesToDraft(
	_ context.Context,
	_ domainshared.AccountID,
	_ domainshared.MessageID,
	attachments []domainmail.OutgoingAttachment,
) error {
	p.write("AttachFilesToDraft")
	if p.AttachFilesFn != nil {
		return p.AttachFilesFn(attachments)
	}
	return nil
}

func (p *MailProvider) CreateReplyAllDraft(
	_ context.Context,
	_ domainshared.AccountID,
	draft domainmail.ReplyAllDraft,
) (domainshared.MessageID, error) {
	p.recordSend(draft.OutgoingBody(), draft.From(), draft.Attachments())
	return p.createDraft("CreateReplyAllDraft")
}

func (p *MailProvider) CreateForwardDraft(
	_ context.Context,
	_ domainshared.AccountID,
	submission domainmail.ForwardSubmission,
) (domainshared.MessageID, error) {
	p.recordSend(submission.OutgoingBody(), submission.From(), submission.Attachments())
	return p.createDraft("CreateForwardDraft")
}

func (p *MailProvider) createDraft(method string) (domainshared.MessageID, error) {
	p.write(method)
	if p.CreateDraftFn != nil {
		return p.CreateDraftFn()
	}
	return MessageID("draft"), nil
}

func (p *MailProvider) SendDraft(context.Context, domainshared.AccountID, domainshared.MessageID) error {
	p.write("SendDraft")
	if p.SendDraftFn != nil {
		return p.SendDraftFn()
	}
	return nil
}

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

func (p *MailProvider) CreateServerDraft(
	_ context.Context,
	account domainshared.AccountID,
	operationID domainmail.DraftOperationID,
	content domainmail.DraftContent,
	additions []domainmail.OutgoingAttachment,
) (domainmail.VersionedServerDraft, error) {
	p.write("CreateServerDraft")
	p.mu.Lock()
	p.createdDrafts = append(p.createdDrafts, content)
	p.createdDraftFiles = append(p.createdDraftFiles, slices.Clone(additions))
	p.draftOperations = append(p.draftOperations, operationID)
	p.mu.Unlock()
	if p.CreateServerDraftFn != nil {
		return p.CreateServerDraftFn(operationID, content)
	}
	draft, err := serverDraft(account, MessageID("server-draft"), "v1", content)
	if err != nil {
		return domainmail.VersionedServerDraft{}, err
	}
	return draft.WithAttachments(uploadedFiles(nil, additions))
}

// CreatedDraftFiles returns the additions of every CreateServerDraft call.
func (p *MailProvider) CreatedDraftFiles() [][]domainmail.OutgoingAttachment {
	p.mu.Lock()
	defer p.mu.Unlock()
	return slices.Clone(p.createdDraftFiles)
}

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
	draft, err := serverDraft(account, update.Source().MessageID(), "v2", update.Updated())
	if err != nil {
		return domainmail.VersionedServerDraft{}, err
	}
	return draft.WithAttachments(uploadedFiles(update.KeptFiles(), update.Additions()))
}

// AttachSizeOverhead is what the fake adds to the length of an uploaded file,
// as Exchange and Graph report the MAPI attachment size, which counts every
// property of the attachment object and not the content alone.
const AttachSizeOverhead int64 = 384

// uploadedFiles is the file list a server holds after it kept the files in kept
// and stored the additions under new IDs, each with the reported size.
func uploadedFiles(kept []domainmail.Attachment, additions []domainmail.OutgoingAttachment) []domainmail.Attachment {
	files := slices.Clone(kept)
	for i, addition := range additions {
		id, err := domainmail.NewAttachmentID(fmt.Sprintf("uploaded-%d-%s", len(files)+i, addition.Name()))
		if err != nil {
			continue
		}
		file, err := domainmail.NewAttachment(
			id, addition.Name(), addition.ContentType(), domainshared.Some(addition.Size()+AttachSizeOverhead), domainmail.AttachmentKindFile, false,
		)
		if err == nil {
			files = append(files, file)
		}
	}
	return files
}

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

func (p *MailProvider) CreatedDrafts() []domainmail.DraftContent {
	p.mu.Lock()
	defer p.mu.Unlock()
	return slices.Clone(p.createdDrafts)
}

func (p *MailProvider) DraftOperations() []domainmail.DraftOperationID {
	p.mu.Lock()
	defer p.mu.Unlock()
	return slices.Clone(p.draftOperations)
}

func (p *MailProvider) DraftUpdates() []domainmail.DraftUpdate {
	p.mu.Lock()
	defer p.mu.Unlock()
	return slices.Clone(p.draftUpdates)
}

func emptyDraftContent() domainmail.DraftContent {
	content, err := domainmail.NewDraftContent(nil, nil, nil, "", domainmail.NewPlainOutgoingBody(""), domainshared.None[domainmail.Recipient]())
	if err != nil {
		panic("applicationtest: empty draft content: " + err.Error())
	}
	return content
}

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
