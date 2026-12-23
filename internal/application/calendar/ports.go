package calendar

import (
	"context"
	"fmt"
	"time"

	appshared "einfach-mail/internal/application/shared"
	domainaccount "einfach-mail/internal/domain/account"
	domaincalendar "einfach-mail/internal/domain/calendar"
	domainshared "einfach-mail/internal/domain/shared"
)

type SyncMode int

const (
	SyncIncremental SyncMode = iota + 1
	// SyncReplacement rebuilds a delta-backed snapshot while the active one stays visible.
	SyncReplacement
	// SyncSnapshot is a complete provider snapshot without a delta cursor.
	SyncSnapshot
)

type SyncState struct {
	deltaLink          domainshared.Option[domaincalendar.DeltaLink]
	nextLink           domainshared.Option[domaincalendar.DeltaLink]
	lastSynchronizedAt domainshared.Option[time.Time]
	mode               SyncMode
}

type SyncCheckpoint struct {
	DeltaLink          domainshared.Option[domaincalendar.DeltaLink]
	NextLink           domainshared.Option[domaincalendar.DeltaLink]
	LastSynchronizedAt domainshared.Option[time.Time]
	Mode               SyncMode
}

func InitialSyncState() SyncState { return SyncState{mode: SyncIncremental} }

func SnapshotSyncState(completedAt time.Time) SyncState {
	return SyncState{lastSynchronizedAt: domainshared.Some(completedAt.UTC()), mode: SyncSnapshot}
}

// RestoreSyncState returns appshared.ErrCacheInvalidData for a checkpoint whose
// mode and values disagree.
func RestoreSyncState(checkpoint SyncCheckpoint) (SyncState, error) {
	var invalid bool
	switch checkpoint.Mode {
	case SyncSnapshot:
		invalid = checkpoint.DeltaLink.IsSome() || checkpoint.NextLink.IsSome() ||
			!checkpoint.LastSynchronizedAt.IsSome()
	case SyncIncremental, SyncReplacement:
		invalid = checkpoint.LastSynchronizedAt.IsSome() && !checkpoint.DeltaLink.IsSome()
	default:
		invalid = true
	}
	if invalid {
		return SyncState{}, appshared.ErrCacheInvalidData
	}
	return SyncState{
		deltaLink:          checkpoint.DeltaLink,
		nextLink:           checkpoint.NextLink,
		lastSynchronizedAt: checkpoint.LastSynchronizedAt,
		mode:               checkpoint.Mode,
	}, nil
}

func (s SyncState) Checkpoint() SyncCheckpoint {
	return SyncCheckpoint{
		DeltaLink:          s.deltaLink,
		NextLink:           s.nextLink,
		LastSynchronizedAt: s.lastSynchronizedAt,
		Mode:               s.mode,
	}
}

// DeltaLink returns the link of the last completed round, if one exists.
func (s SyncState) DeltaLink() domainshared.Option[domaincalendar.DeltaLink] { return s.deltaLink }

// NextLink returns the next-page link of an interrupted round, if one exists.
func (s SyncState) NextLink() domainshared.Option[domaincalendar.DeltaLink] { return s.nextLink }

func (s SyncState) LastSynchronizedAt() domainshared.Option[time.Time] { return s.lastSynchronizedAt }

func (s SyncState) Mode() SyncMode { return s.mode }

func (s SyncState) ReplacementActive() bool { return s.mode == SyncReplacement }

// Request returns the link the next delta request resumes from. None means the
// view's initial query. A replacement scan never resumes from the old delta
// link.
func (s SyncState) Request() domainshared.Option[domaincalendar.DeltaLink] {
	if s.nextLink.IsSome() || s.ReplacementActive() {
		return s.nextLink
	}
	return s.deltaLink
}

func (s SyncState) String() string {
	return fmt.Sprintf("SyncState{delta_link: %v, next_link: %v, mode: %d}", s.deltaLink, s.nextLink, s.mode)
}

func (s SyncState) Format(state fmt.State, _ rune) { domainshared.WriteFormatted(state, s.String()) }

type CreationStage int

const (
	CreationNewlyStaged CreationStage = iota + 1
	CreationExistingUnresolved
)

type SyncStrategy int

const (
	SyncByDelta SyncStrategy = iota + 1
	SyncBySnapshot
)

// DeltaResponse is a delta page or a provider-confirmed expired cursor.
type DeltaResponse struct {
	page          domaincalendar.DeltaPage
	responseBytes int
	isReset       bool
	resetLink     domainshared.Option[domaincalendar.DeltaLink]
}

func NewDeltaPageResponse(page domaincalendar.DeltaPage, responseBytes int) DeltaResponse {
	return DeltaResponse{page: page, responseBytes: responseBytes}
}

// NewDeltaResetResponse takes a None link to restart from the view's initial
// query.
func NewDeltaResetResponse(resetLink domainshared.Option[domaincalendar.DeltaLink], responseBytes int) DeltaResponse {
	return DeltaResponse{isReset: true, resetLink: resetLink, responseBytes: responseBytes}
}

func (r DeltaResponse) Page() (domaincalendar.DeltaPage, int, bool) {
	return r.page, r.responseBytes, !r.isReset
}

func (r DeltaResponse) Reset() (domainshared.Option[domaincalendar.DeltaLink], int, bool) {
	return r.resetLink, r.responseBytes, r.isReset
}

func (r DeltaResponse) Format(state fmt.State, _ rune) {
	if r.isReset {
		domainshared.WriteFormatted(state, "DeltaResponse::Reset(<redacted>)")
		return
	}
	domainshared.WriteFormatted(state, "DeltaResponse::Page(<redacted>)")
}

type SnapshotResponse struct {
	Occurrences   []domaincalendar.Occurrence
	ResponseBytes int
}

func (r SnapshotResponse) Format(state fmt.State, _ rune) {
	domainshared.WriteFormatted(state, fmt.Sprintf("SnapshotResponse{occurrences: %d}", len(r.Occurrences)))
}

// CalendarCache is the encrypted local calendar store of one account.
//
// Every method rejects a view or account the cache does not own with
// appshared.ErrCacheAccountMismatch, malformed values with
// appshared.ErrCacheInvalidData, and storage failures with
// appshared.ErrCacheUnavailable. Implementations are safe for concurrent use.
type CalendarCache interface {
	EnsureView(ctx context.Context, view domaincalendar.ViewReference) (SyncState, error)

	// ListCalendars returns the account's cached calendars, primary first.
	ListCalendars(ctx context.Context, accountID domainshared.AccountID) ([]domaincalendar.Calendar, error)
	// ReplaceCalendars stores a validated discovery result atomically. It keeps
	// the user's visibility for calendars that already exist, shows new ones,
	// and removes the cached views of secondary calendars that disappeared.
	ReplaceCalendars(ctx context.Context, accountID domainshared.AccountID, calendars []domaincalendar.Calendar) error
	// SetCalendarVisible returns ErrCalendarNotFound when the calendar is not
	// cached.
	SetCalendarVisible(
		ctx context.Context,
		accountID domainshared.AccountID,
		calendarID domaincalendar.CalendarID,
		visible bool,
	) error
	AccountHasActiveReplacement(ctx context.Context, accountID domainshared.AccountID) (bool, error)
	// MarkCalendarWriteSyncRequired durably marks every previously synced view
	// of the account before an event write. The source view must have
	// completed a sync. Each marker stays until its view syncs or the write is
	// reconciled.
	MarkCalendarWriteSyncRequired(ctx context.Context, view domaincalendar.ViewReference) error
	AccountHasCalendarWriteSyncRequired(ctx context.Context, accountID domainshared.AccountID) (bool, error)
	// CalendarWriteSyncRequiredViews returns the marked views in chronological
	// order.
	CalendarWriteSyncRequiredViews(ctx context.Context, accountID domainshared.AccountID) ([]domaincalendar.ViewReference, error)
	// ClearCalendarWriteSyncRequired clears every write marker of the account
	// after a definitive provider outcome.
	ClearCalendarWriteSyncRequired(ctx context.Context, accountID domainshared.AccountID) error
	// CommitCalendarDeltaPage applies one page and advances the checkpoint in
	// one transaction. Replacement pages stay staged until the final page. A
	// completed round clears only this view's write marker.
	CommitCalendarDeltaPage(
		ctx context.Context,
		view domaincalendar.ViewReference,
		page domaincalendar.DeltaPage,
		completedAt time.Time,
	) (SyncState, error)
	// ReplaceCalendarSnapshot atomically replaces the view's events with a
	// complete snapshot. Every occurrence must reference the view, overlap it,
	// and have a unique event ID.
	ReplaceCalendarSnapshot(
		ctx context.Context,
		view domaincalendar.ViewReference,
		events []domaincalendar.Occurrence,
		completedAt time.Time,
	) (SyncState, error)
	// BeginCalendarFullResync starts a replacement scan while the active
	// snapshot and cursor stay visible. resetLink was validated by the provider.
	BeginCalendarFullResync(
		ctx context.Context,
		view domaincalendar.ViewReference,
		resetLink domainshared.Option[domaincalendar.DeltaLink],
	) (SyncState, error)
	// ListEvents returns cached events that overlap the view.
	ListEvents(ctx context.Context, view domaincalendar.ViewReference) ([]domaincalendar.Occurrence, error)
	// StageEventCreation atomically stores a new creation, or identifies the
	// same unresolved one. A rejected or different pending creation is
	// ErrCreationAlreadyPending.
	StageEventCreation(ctx context.Context, creation domaincalendar.EventCreation) (CreationStage, error)
	PendingEventCreation(
		ctx context.Context,
		accountID domainshared.AccountID,
	) (domaincalendar.PendingEventCreation, bool, error)
	// MarkEventCreationRejected records a definitive provider rejection of the
	// matching creation. It is idempotent. Another creation is ErrCreationAlreadyPending.
	MarkEventCreationRejected(ctx context.Context, creation domaincalendar.EventCreation) error
	// DiscardEventCreation removes the matching rejected creation. An absent
	// marker is already resolved. An unresolved one is left untouched.
	DiscardEventCreation(ctx context.Context, creation domaincalendar.EventCreation) error
	// CommitEventCreation stores a confirmed event and removes the matching
	// creation atomically.
	CommitEventCreation(
		ctx context.Context,
		creation domaincalendar.EventCreation,
		event domaincalendar.Occurrence,
	) error
	// CommitEventUpdate replaces every cached copy of a confirmed event and
	// clears the account's write markers in one transaction.
	CommitEventUpdate(ctx context.Context, update domaincalendar.EventUpdate, event domaincalendar.Occurrence) error
	// CommitEventDeletion removes every cached copy of a confirmed deleted
	// event and clears the account's write markers in one transaction.
	CommitEventDeletion(ctx context.Context, event domaincalendar.VersionedEvent) error
	// CommitRecurringEventCreation removes the matching creation marker and
	// marks the account's synced views for a sync, so the series' occurrences
	// arrive from the provider. It stores no occurrence of its own.
	CommitRecurringEventCreation(
		ctx context.Context,
		creation domaincalendar.EventCreation,
		master domaincalendar.SeriesMaster,
	) error
	// CommitSeriesMasterUpdate stores a confirmed series update. A template
	// update replaces the series' cached occurrences that carry no exception
	// and clears the account's write markers. A schedule update keeps the
	// markers so the views sync the series' occurrences again.
	CommitSeriesMasterUpdate(
		ctx context.Context,
		update domaincalendar.SeriesMasterUpdate,
		master domaincalendar.SeriesMaster,
	) error
	// CommitSeriesMasterDeletion removes every cached occurrence, exception,
	// and template of a confirmed deleted series and clears the account's
	// write markers in one transaction.
	CommitSeriesMasterDeletion(ctx context.Context, master domaincalendar.VersionedSeriesMaster) error
}

// CalendarProvider is the calendar operations the application needs from
// the connected account's provider.
//
// Every write is submitted exactly once and never retried automatically. A
// method the provider does not implement returns
// appshared.ErrUnsupportedOperation. Implementations are safe for concurrent use.
type CalendarProvider interface {
	CalendarCapabilities(ctx context.Context) (domainaccount.CalendarCapabilities, error)
	CalendarSyncStrategy(ctx context.Context) (SyncStrategy, error)

	// ListCalendars returns the primary calendar first, or
	// appshared.ErrUnsupportedOperation when the provider cannot list calendars.
	ListCalendars(ctx context.Context, accountID domainshared.AccountID) ([]domaincalendar.Calendar, error)
	// CalendarDeltaPage returns a reset for an expired continuation cursor.
	// continuation is None for the initial query.
	CalendarDeltaPage(
		ctx context.Context,
		view domaincalendar.ViewReference,
		continuation domainshared.Option[domaincalendar.DeltaLink],
	) (DeltaResponse, error)
	// CalendarOnlineMeetingSupport is a read-only query. A provider without online
	// meetings returns appshared.ErrUnsupportedOperation.
	CalendarOnlineMeetingSupport(
		ctx context.Context,
		accountID domainshared.AccountID,
	) (domaincalendar.OnlineMeetingSupport, error)
	CalendarViewSnapshot(ctx context.Context, view domaincalendar.ViewReference) (SnapshotResponse, error)
	// CreateEvent sends a newly staged creation. ErrEventCreationRejected
	// means the provider proved it created nothing. ErrCreationOutcomeUnknown
	// means the event may exist.
	CreateEvent(ctx context.Context, creation domaincalendar.EventCreation) (domaincalendar.Occurrence, error)
	// RecoverEventCreation resolves a creation the cache already stores,
	// using the provider's recovery policy with the same ID and draft.
	RecoverEventCreation(ctx context.Context, creation domaincalendar.EventCreation) (domaincalendar.Occurrence, error)
	// LoadVersionedEvent returns ErrEventNotEditable for an event that cannot be
	// edited.
	LoadVersionedEvent(ctx context.Context, event domaincalendar.Occurrence) (domaincalendar.VersionedEvent, error)
	// UpdateEvent rechecks the captured version and updates the event, or
	// returns ErrEventChanged or ErrUpdateOutcomeUnknown.
	UpdateEvent(ctx context.Context, update domaincalendar.EventUpdate) (domaincalendar.Occurrence, error)
	// DeleteEvent rechecks the captured version and deletes the event, or
	// returns ErrEventChanged or ErrDeleteOutcomeUnknown.
	DeleteEvent(ctx context.Context, event domaincalendar.VersionedEvent) error
	// CreateRecurringEvent sends a newly staged recurring creation and returns
	// the series master the provider created, with the same rejection and
	// unknown-outcome errors as CreateEvent.
	CreateRecurringEvent(ctx context.Context, creation domaincalendar.EventCreation) (domaincalendar.SeriesMaster, error)
	// RecoverRecurringEventCreation resolves a recurring creation the cache
	// already stores, like RecoverEventCreation.
	RecoverRecurringEventCreation(
		ctx context.Context,
		creation domaincalendar.EventCreation,
	) (domaincalendar.SeriesMaster, error)
	// LoadVersionedSeriesMaster returns ErrEventNotEditable for a series that cannot
	// be edited.
	LoadVersionedSeriesMaster(
		ctx context.Context,
		view domaincalendar.ViewReference,
		masterID domainshared.EventID,
	) (domaincalendar.VersionedSeriesMaster, error)
	// UpdateSeriesMaster rechecks the captured version and updates the series,
	// or returns ErrEventChanged or ErrUpdateOutcomeUnknown.
	UpdateSeriesMaster(ctx context.Context, update domaincalendar.SeriesMasterUpdate) (domaincalendar.SeriesMaster, error)
	// DeleteSeriesMaster rechecks the captured version and deletes the whole
	// series, or returns ErrEventChanged or ErrDeleteOutcomeUnknown.
	DeleteSeriesMaster(ctx context.Context, master domaincalendar.VersionedSeriesMaster) error
	// LoadVersionedInvitation loads a meeting invitation, or the series master
	// of a recurring one, with its provider version, or ErrEventNotRespondable.
	LoadVersionedInvitation(
		ctx context.Context,
		view domaincalendar.ViewReference,
		eventID domainshared.EventID,
		seriesMaster bool,
	) (domaincalendar.VersionedInvitation, error)
	// RespondToInvitation rechecks the captured version and answers the
	// invitation once, or returns ErrEventChanged, ErrEventNotRespondable,
	// ErrEventResponseRejected or ErrResponseOutcomeUnknown. A response is
	// never retried.
	RespondToInvitation(ctx context.Context, request domaincalendar.MeetingResponseRequest) error
}
