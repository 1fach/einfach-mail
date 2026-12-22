package mail

import (
	"context"
	"fmt"
	"math"
	"time"

	appshared "einfach-mail/internal/application/shared"
	domainaccount "einfach-mail/internal/domain/account"
	domainmail "einfach-mail/internal/domain/mail"
	domainshared "einfach-mail/internal/domain/shared"
)

// DeltaResponse is one provider delta page, or a provider-requested reset
// that starts a replacement snapshot.
type DeltaResponse struct {
	page          domainmail.DeltaPage
	responseBytes int
	reset         domainshared.Option[domainmail.DeltaLink]
}

// NewDeltaPageResponse returns a page with the size of its HTTP response body.
func NewDeltaPageResponse(page domainmail.DeltaPage, responseBytes int) DeltaResponse {
	return DeltaResponse{page: page, responseBytes: responseBytes}
}

// NewDeltaResetResponse returns a reset to the provider-issued, validated link.
func NewDeltaResetResponse(resetLink domainmail.DeltaLink) DeltaResponse {
	return DeltaResponse{reset: domainshared.Some(resetLink)}
}

// Page returns the page and its response size when the response is a page.
func (r DeltaResponse) Page() (domainmail.DeltaPage, int, bool) {
	return r.page, r.responseBytes, !r.reset.IsSome()
}

// Reset returns the replacement link when the response is a reset.
func (r DeltaResponse) Reset() (domainmail.DeltaLink, bool) { return r.reset.Get() }

// Format prints the redacted form for every verb.
func (r DeltaResponse) Format(state fmt.State, _ rune) {
	if r.reset.IsSome() {
		domainshared.WriteFormatted(state, "DeltaResponse::Reset(<redacted>)")
		return
	}
	domainshared.WriteFormatted(state, "DeltaResponse::Page(<redacted>)")
}

// CachedMessage is a cached message with its raw body, when one is stored.
type CachedMessage struct {
	Message domainmail.Message
	Body    domainshared.Option[domainmail.MessageBody]
}

// Format prints the redacted form for every verb.
func (m CachedMessage) Format(state fmt.State, _ rune) {
	domainshared.WriteFormatted(state, "CachedMessage(<redacted>)")
}

// MarkFolderReadReportKind is the shape of a provider's mark-folder-read result.
type MarkFolderReadReportKind int

const (
	// MarkFolderReadNoUnread means the provider found no unread messages.
	MarkFolderReadNoUnread MarkFolderReadReportKind = iota + 1
	// MarkFolderReadFolderLevel means the provider returned one folder-wide status.
	MarkFolderReadFolderLevel
	// MarkFolderReadItems means the provider returned per-message counts.
	MarkFolderReadItems
)

// MarkFolderReadStatus is the status of one folder-wide mark-read request.
type MarkFolderReadStatus int

const (
	// MarkFolderReadConfirmed means the provider confirmed the request.
	MarkFolderReadConfirmed MarkFolderReadStatus = iota + 1
	// MarkFolderReadFailed means the provider explicitly reported a failure.
	MarkFolderReadFailed
	// MarkFolderReadUncertain means the provider could not establish the outcome.
	MarkFolderReadUncertain
)

// MarkFolderReadBreakdown counts each outcome category of the unread set.
type MarkFolderReadBreakdown struct {
	Confirmed    int
	Failed       int
	Uncertain    int
	NotAttempted int
}

// MarkFolderReadCounts partitions the provider's complete unread set by outcome.
type MarkFolderReadCounts struct {
	total     int
	breakdown MarkFolderReadBreakdown
}

// NewMarkFolderReadCounts validates counts whose categories partition total.
//
// It returns appshared.ErrInvalidResponse when total is zero, a count is
// negative, or the counts do not add up to total. An empty unread set uses
// NoUnreadReport instead.
func NewMarkFolderReadCounts(total int, breakdown MarkFolderReadBreakdown) (MarkFolderReadCounts, error) {
	sum := 0
	for _, count := range []int{breakdown.Confirmed, breakdown.Failed, breakdown.Uncertain, breakdown.NotAttempted} {
		if count < 0 || count > math.MaxInt-sum {
			return MarkFolderReadCounts{}, appshared.ErrInvalidResponse
		}
		sum += count
	}
	if total == 0 || sum != total {
		return MarkFolderReadCounts{}, appshared.ErrInvalidResponse
	}
	return MarkFolderReadCounts{total: total, breakdown: breakdown}, nil
}

// Total returns the number of unread messages in the provider's result set.
func (c MarkFolderReadCounts) Total() int { return c.total }

// Breakdown returns the count of each outcome category.
func (c MarkFolderReadCounts) Breakdown() MarkFolderReadBreakdown { return c.breakdown }

func (c MarkFolderReadCounts) allFailed() bool {
	return c.total > 0 && c.breakdown.Failed == c.total
}

// MarkFolderReadReport is a provider's result for marking one folder read.
type MarkFolderReadReport struct {
	kind   MarkFolderReadReportKind
	status MarkFolderReadStatus
	counts MarkFolderReadCounts
}

// NoUnreadReport reports that the provider found no unread messages.
func NoUnreadReport() MarkFolderReadReport {
	return MarkFolderReadReport{kind: MarkFolderReadNoUnread}
}

// FolderLevelReport reports one folder-wide status.
func FolderLevelReport(status MarkFolderReadStatus) MarkFolderReadReport {
	return MarkFolderReadReport{kind: MarkFolderReadFolderLevel, status: status}
}

// ItemsReport reports per-message counts.
func ItemsReport(counts MarkFolderReadCounts) MarkFolderReadReport {
	return MarkFolderReadReport{kind: MarkFolderReadItems, counts: counts}
}

// Kind returns the report's shape.
func (r MarkFolderReadReport) Kind() MarkFolderReadReportKind { return r.kind }

// Status returns the folder-wide status of a MarkFolderReadFolderLevel report.
func (r MarkFolderReadReport) Status() MarkFolderReadStatus { return r.status }

// Counts returns the per-message counts of a MarkFolderReadItems report.
func (r MarkFolderReadReport) Counts() MarkFolderReadCounts { return r.counts }

// EmptyFolderReportKind is the shape of a provider's empty-folder result.
type EmptyFolderReportKind int

const (
	// EmptyFolderNothing means the provider listed the folder and it held no messages.
	EmptyFolderNothing EmptyFolderReportKind = iota + 1
	// EmptyFolderAll means the provider confirmed one request that emptied the
	// whole folder and reports no per-message counts.
	EmptyFolderAll
	// EmptyFolderItems means the provider deleted message by message and
	// reports how each one ended.
	EmptyFolderItems
)

// EmptyFolderCounts partitions the messages an empty-folder run listed by outcome.
type EmptyFolderCounts struct {
	total, deleted, failed, uncertain, notAttempted int
}

// NewEmptyFolderCounts builds counts whose categories add up to the total. It
// returns appshared.ErrInvalidResponse for a negative count or no messages at
// all: an empty folder uses NothingToEmptyReport.
func NewEmptyFolderCounts(deleted, failed, uncertain, notAttempted int) (EmptyFolderCounts, error) {
	if min(deleted, failed, uncertain, notAttempted) < 0 {
		return EmptyFolderCounts{}, appshared.ErrInvalidResponse
	}
	total := deleted + failed + uncertain + notAttempted
	if total == 0 {
		return EmptyFolderCounts{}, appshared.ErrInvalidResponse
	}
	return EmptyFolderCounts{total: total, deleted: deleted, failed: failed, uncertain: uncertain, notAttempted: notAttempted}, nil
}

// Total returns the number of messages the run listed.
func (c EmptyFolderCounts) Total() int { return c.total }

// Deleted returns the messages the provider confirmed deleted.
func (c EmptyFolderCounts) Deleted() int { return c.deleted }

// Failed returns the messages the provider definitely refused to delete.
func (c EmptyFolderCounts) Failed() int { return c.failed }

// Uncertain returns the messages whose outcome the provider could not establish.
func (c EmptyFolderCounts) Uncertain() int { return c.uncertain }

// NotAttempted returns the messages no request was sent for.
func (c EmptyFolderCounts) NotAttempted() int { return c.notAttempted }

// EmptyFolderReport is a provider's result for emptying one folder.
type EmptyFolderReport struct {
	kind   EmptyFolderReportKind
	counts EmptyFolderCounts
}

// NothingToEmptyReport reports a folder that held no messages.
func NothingToEmptyReport() EmptyFolderReport { return EmptyFolderReport{kind: EmptyFolderNothing} }

// FolderEmptiedReport reports one confirmed request that emptied the folder.
func FolderEmptiedReport() EmptyFolderReport { return EmptyFolderReport{kind: EmptyFolderAll} }

// EmptyItemsReport reports per-message counts.
func EmptyItemsReport(counts EmptyFolderCounts) EmptyFolderReport {
	return EmptyFolderReport{kind: EmptyFolderItems, counts: counts}
}

// Kind returns the report's shape.
func (r EmptyFolderReport) Kind() EmptyFolderReportKind { return r.kind }

// Counts returns the per-message counts of an EmptyFolderItems report.
func (r EmptyFolderReport) Counts() EmptyFolderCounts { return r.counts }

// MailCache reads and atomically updates one account's encrypted mail cache.
//
// Every method rejects a folder or account the cache does not own with
// appshared.ErrCacheAccountMismatch, malformed stored values with
// appshared.ErrCacheInvalidData, and storage failures with
// appshared.ErrCacheUnavailable. Implementations are safe for concurrent use.
type MailCache interface {
	// ReplaceFolders replaces the visible folder tree and keeps matching cached
	// records. Each folder's unread count is the provider-reported count; the
	// displayed count follows it only when a delta round completes. Folder
	// kinds are ignored: a cached folder keeps its stored kind.
	ReplaceFolders(ctx context.Context, accountID domainshared.AccountID, folders []domainmail.Folder) error
	// LoadFolderDeltaCursor returns the saved folder delta cursor. It reports
	// false when the cached tree did not come from a folder delta, which
	// includes any tree stored by ReplaceFolders.
	LoadFolderDeltaCursor(ctx context.Context, accountID domainshared.AccountID) (domainmail.FolderDeltaCursor, bool, error)
	// ClearFolderDeltaCursor forgets the saved cursor and keeps the cached folders.
	ClearFolderDeltaCursor(ctx context.Context, accountID domainshared.AccountID) error
	// ReplaceFoldersWithCursor replaces the visible folder tree as ReplaceFolders
	// does and saves cursor in the same transaction.
	ReplaceFoldersWithCursor(
		ctx context.Context,
		accountID domainshared.AccountID,
		folders []domainmail.Folder,
		cursor domainmail.FolderDeltaCursor,
	) error
	// ApplyFolderDelta applies a folder delta round and saves its cursor in one
	// transaction. Upserts keep a folder's stored kind, reparent it as needed,
	// and run before removals so a folder moved out of a removed parent
	// survives. A round that would leave a cached folder with no cached parent,
	// or a parent cycle, changes nothing and returns appshared.ErrCacheInvalidData.
	ApplyFolderDelta(
		ctx context.Context,
		accountID domainshared.AccountID,
		upserts []domainmail.Folder,
		removed []domainshared.FolderID,
		cursor domainmail.FolderDeltaCursor,
	) error
	// RebaselineFolderUnread stores a provider-reported unread count for one
	// folder and derives its uncached unread count from it immediately.
	RebaselineFolderUnread(
		ctx context.Context,
		folder domainmail.FolderReference,
		unread domainshared.Option[domainmail.UnreadCount],
	) error
	// HasUnresolvedFolderKinds reports whether folder-kind resolution needs
	// another provider attempt, including a pending account-level retry.
	HasUnresolvedFolderKinds(ctx context.Context, accountID domainshared.AccountID) (bool, error)
	// StoreFolderKinds stores assigned, absent, and unresolved kind outcomes.
	// A complete resolution marks unmatched folders ordinary and clears the
	// retry state; a partial one schedules a retry.
	StoreFolderKinds(
		ctx context.Context,
		accountID domainshared.AccountID,
		resolution domainmail.FolderKindResolution,
	) error
	// EnsureAccountSyncScope stores the account's initial cutoff once.
	EnsureAccountSyncScope(ctx context.Context, accountID domainshared.AccountID, initialCutoff time.Time) error
	// EnsureFolderSyncState returns the folder's checkpoint, creating it from
	// the account cutoff for a new folder. A folder that is not cached is
	// appshared.ErrCacheInvalidData.
	EnsureFolderSyncState(
		ctx context.Context,
		folder domainmail.FolderReference,
		initialCutoff time.Time,
	) (SyncState, error)
	// LoadFolderSyncState returns the folder's checkpoint without creating one.
	LoadFolderSyncState(ctx context.Context, folder domainmail.FolderReference) (SyncState, bool, error)
	// CommitMessageDeltaPage applies one page when expected still matches the
	// stored checkpoint, and advances the revision with its changes. A
	// complete page replaces the delta link, records completedAt, and sets the
	// folder's displayed unread count to the provider's count, all in one
	// transaction. A stale expected state is ErrSyncStateChanged.
	CommitMessageDeltaPage(
		ctx context.Context,
		folder domainmail.FolderReference,
		expected SyncState,
		page domainmail.DeltaPage,
		completedAt time.Time,
	) (SyncState, error)
	// BeginMessageFullResync saves a reset link when expected still matches
	// the stored checkpoint. Cached messages stay visible until the final
	// replacement page commits. A stale expected state is ErrSyncStateChanged.
	BeginMessageFullResync(
		ctx context.Context,
		folder domainmail.FolderReference,
		expected SyncState,
		resetLink domainmail.DeltaLink,
	) (SyncState, error)
	// ListFolders returns the visible folders with their stored kinds and
	// displayed unread counts.
	ListFolders(ctx context.Context, accountID domainshared.AccountID) ([]domainmail.Folder, error)
	// ListMessages returns cached message metadata newest first.
	ListMessages(ctx context.Context, folder domainmail.FolderReference) ([]domainmail.Message, error)
	// SearchMessages returns the folder's cached messages that match query,
	// newest first and at most limit of them. It is a read: it changes no
	// row, body, or checkpoint. A limit below 1 or a zero query is
	// appshared.ErrCacheInvalidData.
	SearchMessages(
		ctx context.Context,
		folder domainmail.FolderReference,
		query domainmail.SearchQuery,
		limit int,
	) ([]domainmail.Message, error)
	// ReadMessage returns a cached message and its raw body, if stored.
	ReadMessage(
		ctx context.Context,
		folder domainmail.FolderReference,
		messageID domainshared.MessageID,
	) (CachedMessage, bool, error)
	// MessageReadState returns the cached read state of a message in folder.
	MessageReadState(
		ctx context.Context,
		folder domainmail.FolderReference,
		messageID domainshared.MessageID,
	) (domainmail.ReadState, bool, error)
	// SetMessageReadState stores a confirmed read state and removes the folder
	// recovery marker in one transaction. An absent message is ErrMessageNotCached.
	SetMessageReadState(
		ctx context.Context,
		folder domainmail.FolderReference,
		messageID domainshared.MessageID,
		readState domainmail.ReadState,
	) error
	// SetMessageInferenceClassification stores a confirmed Focused or Other
	// classification and removes the folder recovery marker in one transaction.
	// An absent message is ErrMessageNotCached.
	SetMessageInferenceClassification(
		ctx context.Context,
		folder domainmail.FolderReference,
		messageID domainshared.MessageID,
		classification domainmail.InferenceClassification,
	) error
	// SetMessageCategories stores a confirmed category list and removes the
	// folder recovery marker in one transaction. An empty list means the message
	// has none. An absent message is ErrMessageNotCached.
	SetMessageCategories(
		ctx context.Context,
		folder domainmail.FolderReference,
		messageID domainshared.MessageID,
		categories []domainmail.CategoryName,
	) error
	// ListMasterCategories returns the cached category catalog in provider order.
	ListMasterCategories(ctx context.Context, accountID domainshared.AccountID) ([]domainmail.MasterCategory, error)
	// ReplaceMasterCategories replaces the cached category catalog, keeping the
	// order of categories, in one transaction.
	ReplaceMasterCategories(
		ctx context.Context,
		accountID domainshared.AccountID,
		categories []domainmail.MasterCategory,
	) error
	// ListContacts returns the cached contacts in provider order.
	ListContacts(ctx context.Context, accountID domainshared.AccountID) ([]domainmail.Contact, error)
	// ReplaceContacts replaces the cached contact snapshot, keeping the order of
	// contacts, in one transaction. A list the cache cannot store leaves the
	// snapshot unchanged.
	ReplaceContacts(ctx context.Context, accountID domainshared.AccountID, contacts []domainmail.Contact) error
	// FolderWriteSyncRequired reports whether folder is blocked until a
	// complete delta round commits.
	FolderWriteSyncRequired(ctx context.Context, folder domainmail.FolderReference) (bool, error)
	// RequireFolderWriteSync durably commits a folder recovery marker before a
	// message write is dispatched.
	RequireFolderWriteSync(ctx context.Context, folder domainmail.FolderReference) error
	// ClearFolderWriteSyncRequirement removes the folder recovery marker after
	// a definite provider outcome.
	ClearFolderWriteSyncRequirement(ctx context.Context, folder domainmail.FolderReference) error
	// SetMessageFollowUpFlagStatus stores a confirmed follow-up status and
	// removes the folder recovery marker in one transaction.
	SetMessageFollowUpFlagStatus(
		ctx context.Context,
		folder domainmail.FolderReference,
		messageID domainshared.MessageID,
		status domainmail.FollowUpFlagStatus,
	) error
	// RemoveCachedMessage deletes a message the provider confirmed deleted
	// permanently, with its body, and clears the folder's write marker in one
	// transaction. It returns ErrMessageNotCached when the folder lacks it.
	RemoveCachedMessage(ctx context.Context, folder domainmail.FolderReference, messageID domainshared.MessageID) error
	// RemoveCachedFolderMessages deletes every cached message of the folder,
	// bodies included, and clears the folder's write marker in one transaction.
	// It succeeds on a folder that holds none.
	RemoveCachedFolderMessages(ctx context.Context, folder domainmail.FolderReference) error
	// MoveCachedMessage moves a cached row, body included, to destination
	// under the provider-confirmed destinationID. When the destination already
	// holds that ID, destination values win and missing values are filled from
	// the source. Equal folders or a missing destination is
	// appshared.ErrCacheInvalidData; an error leaves the source unchanged.
	MoveCachedMessage(
		ctx context.Context,
		source, destination domainmail.FolderReference,
		sourceID, destinationID domainshared.MessageID,
	) error
	// CopyCachedMessage copies a cached row and body to destination under the
	// provider-confirmed destinationID and keeps the source. Equal folders or
	// equal IDs are appshared.ErrCacheInvalidData.
	CopyCachedMessage(
		ctx context.Context,
		source, destination domainmail.FolderReference,
		sourceID, destinationID domainshared.MessageID,
	) error
	// StoreMessageBody stores an opened raw body while its message stays cached.
	StoreMessageBody(
		ctx context.Context,
		folder domainmail.FolderReference,
		messageID domainshared.MessageID,
		body domainmail.MessageBody,
	) error
	// LoadPendingSend returns the account's unresolved, body-free send marker.
	LoadPendingSend(ctx context.Context, accountID domainshared.AccountID) (domainmail.PendingSend, bool, error)
	// StagePendingSend durably stores a send marker before dispatch. An
	// existing marker is ErrSendAlreadyPending.
	StagePendingSend(ctx context.Context, pending domainmail.PendingSend) error
	// AdvancePendingSend atomically replaces expected with next. A different
	// stored marker is ErrPendingSendMismatch; none is ErrPendingSendNotFound.
	AdvancePendingSend(ctx context.Context, expected, next domainmail.PendingSend) error
	// ClearPendingSend removes only the marker with operationID. A different
	// marker is ErrPendingSendMismatch; none is ErrPendingSendNotFound.
	ClearPendingSend(
		ctx context.Context,
		accountID domainshared.AccountID,
		operationID domainmail.SendOperationID,
	) error
	// LoadPendingDraftCreation returns the account's unresolved, body-free
	// draft creation marker.
	LoadPendingDraftCreation(
		ctx context.Context,
		accountID domainshared.AccountID,
	) (domainmail.PendingDraftCreation, bool, error)
	// StagePendingDraftCreation durably stores a draft creation marker before
	// dispatch. An existing marker is ErrDraftCreationAlreadyPending.
	StagePendingDraftCreation(ctx context.Context, pending domainmail.PendingDraftCreation) error
	// ClearPendingDraftCreation removes only the marker with operationID. A
	// different marker is ErrPendingDraftCreationMismatch; none is
	// ErrPendingDraftCreationNotFound.
	ClearPendingDraftCreation(
		ctx context.Context,
		accountID domainshared.AccountID,
		operationID domainmail.DraftOperationID,
	) error
	// LoadSignature returns the account's signature, empty when none is saved.
	// The signature is user-authored text, stored only in the encrypted cache.
	LoadSignature(ctx context.Context, accountID domainshared.AccountID) (domainmail.Signature, error)
	// SaveSignature replaces the account's signature. The empty signature
	// removes it.
	SaveSignature(ctx context.Context, accountID domainshared.AccountID, signature domainmail.Signature) error
}

// MailProvider is the mail operations the application needs from the
// connected account's provider.
//
// Every write is submitted exactly once. A write that may have reached the
// provider without exact confirmation returns its "outcome unknown" error and
// is never retried. Moves, deletes, and junk changes must not be refused for
// read-receipt risk. A method the provider does not implement returns
// appshared.ErrUnsupportedOperation. Implementations are safe for concurrent use.
type MailProvider interface {
	// MailCapabilities returns the mail actions the provider supports for the
	// account. Workflows check it before reserving, staging markers, or writing.
	MailCapabilities(ctx context.Context, accountID domainshared.AccountID) (domainaccount.MailCapabilities, error)
	// ListFolders lists the account's visible mail folders.
	ListFolders(ctx context.Context, accountID domainshared.AccountID) ([]domainmail.Folder, error)
	// FolderDelta reads one complete round of folder hierarchy changes. A none
	// continuation starts a round that lists the whole visible tree; a cursor
	// continues from its saved position. It returns appshared.ErrDeltaCursorRejected
	// for a cursor the provider no longer accepts, and
	// appshared.ErrUnsupportedOperation for a provider with no folder delta.
	FolderDelta(
		ctx context.Context,
		accountID domainshared.AccountID,
		continuation domainshared.Option[domainmail.FolderDeltaCursor],
	) (domainmail.FolderDeltaRound, error)
	// FolderUnreadCount reads one folder's current unread count. None means the
	// provider reported no count. It returns ErrFolderNotFound for a folder the
	// provider no longer has and appshared.ErrUnsupportedOperation for a
	// provider that cannot read one folder's count.
	FolderUnreadCount(
		ctx context.Context,
		folder domainmail.FolderReference,
	) (domainshared.Option[domainmail.UnreadCount], error)
	// FreshFolderHierarchy reads and validates the complete folder hierarchy,
	// hidden and unsupported folders included.
	FreshFolderHierarchy(ctx context.Context, accountID domainshared.AccountID) (FolderHierarchySnapshot, error)
	// CreateFolder creates one folder and returns its confirmed reference, or
	// ErrFolderWriteOutcomeUnknown.
	CreateFolder(
		ctx context.Context,
		accountID domainshared.AccountID,
		request FolderCreateRequest,
	) (domainmail.FolderReference, error)
	// RenameFolder renames one folder whose parent the workflow read under its
	// reservation (the mailbox root for a root child).
	RenameFolder(
		ctx context.Context,
		accountID domainshared.AccountID,
		request FolderRenameRequest,
		expectedParent domainmail.FolderReference,
	) (domainmail.FolderReference, error)
	// MoveFolder moves one folder below another and returns its confirmed reference.
	MoveFolder(
		ctx context.Context,
		accountID domainshared.AccountID,
		request FolderMoveRequest,
	) (domainmail.FolderReference, error)
	// DeleteFolder moves one folder, with its messages and subfolders, to
	// Deleted Items. It returns nil only when the provider confirmed it. A
	// request that may have reached the server fails with
	// ErrFolderWriteOutcomeUnknown. It is never retried.
	DeleteFolder(
		ctx context.Context,
		accountID domainshared.AccountID,
		folder domainmail.FolderReference,
	) error
	// MessageDeltaPage loads one page of folder changes, or a reset when the
	// cursor expired. continuation is None for the initial query; resumed
	// links are validated before the user's credential is attached.
	MessageDeltaPage(
		ctx context.Context,
		folder domainmail.FolderReference,
		continuation domainshared.Option[domainmail.DeltaLink],
	) (DeltaResponse, error)
	// SearchMessages loads one page of messages in folder that match query,
	// newest first by the provider's own order. cursor is None for the first
	// page. It is a read, so it is safe to cancel and is never a recovery
	// marker. The query text is private: implementations must not log it or
	// put it in an error. A provider without server search returns
	// appshared.ErrUnsupportedOperation.
	SearchMessages(
		ctx context.Context,
		folder domainmail.FolderReference,
		query domainmail.SearchQuery,
		cursor domainshared.Option[SearchCursor],
	) (SearchPage, error)
	// FetchMessageBody fetches an untrusted raw body of a cached message.
	FetchMessageBody(
		ctx context.Context,
		folder domainmail.FolderReference,
		messageID domainshared.MessageID,
	) (domainmail.MessageBody, error)
	// ListMessageAttachments lists sanitized metadata for attachments on messageID.
	// It is a read, requires no write capability, and returns at most
	// domainmail.MaxListedAttachments entries.
	ListMessageAttachments(
		ctx context.Context,
		folder domainmail.FolderReference,
		messageID domainshared.MessageID,
	) ([]domainmail.Attachment, error)
	// DownloadMessageAttachment downloads untrusted raw bytes for one file
	// attachment on messageID, bounded at domainmail.MaxAttachmentDownloadBytes.
	// It is a read and requires no write capability.
	DownloadMessageAttachment(
		ctx context.Context,
		folder domainmail.FolderReference,
		messageID domainshared.MessageID,
		attachmentID domainmail.AttachmentID,
	) ([]byte, error)
	// SetMessageReadState sets one message's read state and returns the
	// confirmed state, or ErrMessageUpdateOutcomeUnknown.
	SetMessageReadState(
		ctx context.Context,
		folder domainmail.FolderReference,
		messageID domainshared.MessageID,
		requested domainmail.ReadState,
	) (domainmail.ReadState, error)
	// SetMessageInferenceClassification moves one Inbox message to the Focused
	// or Other view and returns the confirmed classification, or
	// ErrMessageUpdateOutcomeUnknown. It is never retried.
	SetMessageInferenceClassification(
		ctx context.Context,
		folder domainmail.FolderReference,
		messageID domainshared.MessageID,
		requested domainmail.InferenceClassification,
	) (domainmail.InferenceClassification, error)
	// ListMasterCategories reads the mailbox category catalog. It is a read and
	// is safe to cancel. A provider without categories returns
	// appshared.ErrUnsupportedOperation, and a mailbox that denies the catalog
	// returns appshared.ErrAccessDenied.
	ListMasterCategories(ctx context.Context, accountID domainshared.AccountID) ([]domainmail.MasterCategory, error)
	// ListContacts reads the mailbox contacts that recipient suggestions use. It
	// is a read and is safe to cancel. A provider without contacts returns
	// appshared.ErrUnsupportedOperation, and a mailbox that denies them returns
	// appshared.ErrAccessDenied. Contacts are private: implementations must not
	// log them or put them in an error.
	ListContacts(ctx context.Context, accountID domainshared.AccountID) ([]domainmail.Contact, error)
	// SetMessageCategories replaces one message's categories and returns the
	// confirmed list, or ErrMessageUpdateOutcomeUnknown. The request is never
	// retried. Category names are private: implementations must not log them or
	// put them in an error.
	SetMessageCategories(
		ctx context.Context,
		folder domainmail.FolderReference,
		messageID domainshared.MessageID,
		categories []domainmail.CategoryName,
	) ([]domainmail.CategoryName, error)
	// SetSenderInferenceClassificationOverride sets where a sender's future
	// messages go and returns the confirmed classification, or
	// ErrSenderClassificationOutcomeUnknown. It is never retried.
	SetSenderInferenceClassificationOverride(
		ctx context.Context,
		accountID domainshared.AccountID,
		override domainmail.SenderClassificationOverride,
	) (domainmail.InferenceClassification, error)
	// MarkFolderRead marks every currently unread message of folder read.
	MarkFolderRead(ctx context.Context, folder domainmail.FolderReference) (MarkFolderReadReport, error)
	// SetMessageFollowUpFlagStatus sets Flagged, Complete, or NotFlagged and
	// returns the confirmed status, or ErrMessageUpdateOutcomeUnknown.
	SetMessageFollowUpFlagStatus(
		ctx context.Context,
		folder domainmail.FolderReference,
		messageID domainshared.MessageID,
		status domainmail.FollowUpFlagStatus,
	) (domainmail.FollowUpFlagStatus, error)
	// MoveMessage moves one message and returns its confirmed ID at the
	// destination, or ErrMoveOutcomeUnknown.
	MoveMessage(
		ctx context.Context,
		source domainmail.FolderReference,
		messageID domainshared.MessageID,
		destination domainmail.FolderReference,
	) (domainshared.MessageID, error)
	// PermanentDeleteMessage deletes one message so the user cannot recover it
	// and returns nil only when the provider confirmed it. A request that may
	// have reached the server fails with ErrPermanentDeleteOutcomeUnknown. It
	// is never retried.
	PermanentDeleteMessage(ctx context.Context, folder domainmail.FolderReference, messageID domainshared.MessageID) error
	// EmptyFolder deletes every message of the folder so the user cannot
	// recover them, including messages the cache never downloaded. A provider
	// that refuses a folder it cannot take in one run fails with
	// *EmptyFolderTooLargeError before sending any write. A request that may have
	// reached the server fails with ErrEmptyFolderOutcomeUnknown. It is never
	// retried.
	EmptyFolder(ctx context.Context, folder domainmail.FolderReference) (EmptyFolderReport, error)
	// EmptyFolderToDeletedItems moves the direct messages of folder to
	// deletedItems and leaves its subfolders, so the user can recover them. A
	// provider that refuses a folder it cannot take in one run fails with
	// *EmptyFolderTooLargeError, and one that cannot make the read-receipt
	// behavior safe fails with ErrReadReceiptRisk, both before any write. A
	// request that may have reached the server fails with
	// ErrEmptyFolderOutcomeUnknown. It is never retried.
	EmptyFolderToDeletedItems(
		ctx context.Context,
		folder domainmail.FolderReference,
		deletedItems domainmail.FolderReference,
	) (EmptyFolderReport, error)
	// CopyMessage copies one message and returns the confirmed, different
	// destination ID, or ErrCopyOutcomeUnknown.
	CopyMessage(
		ctx context.Context,
		source domainmail.FolderReference,
		messageID domainshared.MessageID,
		destination domainmail.FolderReference,
	) (domainshared.MessageID, error)
	// SetJunkStatus moves a message to the resolved Junk Email or Inbox folder
	// and returns its confirmed destination ID, or ErrMoveOutcomeUnknown.
	SetJunkStatus(
		ctx context.Context,
		source domainmail.FolderReference,
		messageID domainshared.MessageID,
		status domainmail.JunkStatus,
		destinationFolderID domainshared.FolderID,
	) (domainshared.MessageID, error)
	// WellKnownFolder resolves the account's folder of kind. found is false
	// only when the provider confirmed the mailbox has none; any doubt is an error.
	WellKnownFolder(
		ctx context.Context,
		accountID domainshared.AccountID,
		kind domainmail.FolderKind,
	) (folder domainmail.FolderReference, found bool, err error)
	// FolderKinds resolves which folder the mailbox uses for each kind.
	FolderKinds(ctx context.Context, accountID domainshared.AccountID) (domainmail.FolderKindResolution, error)
	// VerifiedSenders returns the addresses the account may send from, its
	// primary address first. The list is empty when the provider cannot name a
	// primary address. It performs no write and returns
	// appshared.ErrUnsupportedOperation when the provider has no alias sending.
	VerifiedSenders(ctx context.Context, accountID domainshared.AccountID) ([]domainmail.Recipient, error)
	// SendMail sends one plain-text message, or returns ErrSendOutcomeUnknown.
	SendMail(ctx context.Context, accountID domainshared.AccountID, draft domainmail.Draft) error
	// ReplyToMessage replies using the source's reply recipients.
	ReplyToMessage(ctx context.Context, accountID domainshared.AccountID, draft domainmail.ReplyDraft) error
	// ReadForwardSourceText reads a verified plain-text source snapshot. It
	// performs no write.
	ReadForwardSourceText(
		ctx context.Context,
		accountID domainshared.AccountID,
		source domainmail.ReplySource,
	) (domainmail.ForwardSourceText, error)
	// ReadReplyContext reads the source's addressing headers and whether a
	// forward would drop its attachments. It performs no write. The headers
	// are untrusted: the provider parses addresses and drops any that fail.
	ReadReplyContext(
		ctx context.Context,
		accountID domainshared.AccountID,
		source domainmail.ReplySource,
	) (domainmail.ReplyContext, error)
	// CreateReplyAllDraft creates one reply-all draft and returns its ID. The
	// draft may still hold the provider's own recipients until
	// SetReplyAllDraftRecipients confirms the user's set.
	CreateReplyAllDraft(
		ctx context.Context,
		accountID domainshared.AccountID,
		draft domainmail.ReplyAllDraft,
	) (domainshared.MessageID, error)
	// SetReplyAllDraftRecipients makes the draft's To and Cc exactly
	// recipients and returns nil only once the provider confirmed that set. A
	// provider that creates the draft with the final recipients returns nil
	// without a request. It is never retried.
	SetReplyAllDraftRecipients(
		ctx context.Context,
		accountID domainshared.AccountID,
		draftID domainshared.MessageID,
		recipients domainmail.ReplyAllRecipients,
	) error
	// CreateForwardDraft creates one forward draft and returns its ID.
	CreateForwardDraft(
		ctx context.Context,
		accountID domainshared.AccountID,
		submission domainmail.ForwardSubmission,
	) (domainshared.MessageID, error)
	// SendDraft sends one previously created draft.
	SendDraft(ctx context.Context, accountID domainshared.AccountID, draftID domainshared.MessageID) error
	// LoadServerDraft reads one draft from the server for editing. It
	// performs no write. It returns ErrDraftNotEditable unless the message is
	// known to be a draft without attachments, with no HTML body and with
	// addresses that all parse, and ErrDraftChanged when the draft is gone.
	LoadServerDraft(
		ctx context.Context,
		accountID domainshared.AccountID,
		messageID domainshared.MessageID,
	) (domainmail.VersionedServerDraft, error)
	// CreateServerDraft creates one draft in the server's Drafts folder and
	// tags it with operationID so RecoverServerDraftCreation can find it. It
	// returns the draft as the server holds it, or ErrDraftSaveOutcomeUnknown
	// when the request may have reached the server. It is never retried.
	CreateServerDraft(
		ctx context.Context,
		accountID domainshared.AccountID,
		operationID domainmail.DraftOperationID,
		content domainmail.DraftContent,
	) (domainmail.VersionedServerDraft, error)
	// RecoverServerDraftCreation looks in Drafts for the draft tagged with
	// operationID. It performs no write. Exactly one match is returned,
	// ErrDraftCreationNotFound means the complete lookup found none, and more
	// than one match or any failure is an error that is not ErrDraftCreationNotFound.
	RecoverServerDraftCreation(
		ctx context.Context,
		accountID domainshared.AccountID,
		operationID domainmail.DraftOperationID,
	) (domainmail.VersionedServerDraft, error)
	// UpdateServerDraft replaces the draft's content if the server still holds
	// the update's source version, and returns the draft at its new version.
	// It returns ErrDraftChanged for another version or a missing draft, and
	// ErrDraftSaveOutcomeUnknown when the request may have reached the server.
	// It is never retried.
	UpdateServerDraft(
		ctx context.Context,
		accountID domainshared.AccountID,
		update domainmail.DraftUpdate,
	) (domainmail.VersionedServerDraft, error)
	// DiscardServerDraft deletes the draft if the server still holds version.
	// It returns ErrDraftChanged for another version or a missing draft, and
	// ErrDraftDiscardOutcomeUnknown when the request may have reached the
	// server. It is never retried.
	DiscardServerDraft(
		ctx context.Context,
		accountID domainshared.AccountID,
		messageID domainshared.MessageID,
		version domainmail.DraftVersion,
	) error
	// SendSavedDraft sends the draft if the server still holds its version.
	// It returns ErrDraftChanged for another version or a missing draft, and
	// ErrSendOutcomeUnknown when the request may have reached the server. It
	// is never retried.
	SendSavedDraft(
		ctx context.Context,
		accountID domainshared.AccountID,
		draft domainmail.VersionedServerDraft,
	) error
}
