package applicationtest

import (
	"context"
	"slices"
	"sync"
	"time"

	appcalendar "einfach-mail/internal/application/calendar"
	appshared "einfach-mail/internal/application/shared"
	domainaccount "einfach-mail/internal/domain/account"
	domaincalendar "einfach-mail/internal/domain/calendar"
	domainshared "einfach-mail/internal/domain/shared"
)

type viewEntry struct {
	view   domaincalendar.ViewReference
	state  appcalendar.SyncState
	events []domaincalendar.Occurrence
	staged []domaincalendar.Occurrence
	marked bool
}

// CalendarCache is an in-memory appcalendar.CalendarCache for one account.
type CalendarCache struct {
	CallLog

	mu        sync.Mutex
	account   domainshared.AccountID
	views     []*viewEntry
	calendars []domaincalendar.Calendar
	pending   domainshared.Option[domaincalendar.PendingEventCreation]
	failures  map[string]error
}

// NewCalendarCache returns an empty cache owned by account.
func NewCalendarCache(account domainshared.AccountID) *CalendarCache {
	return &CalendarCache{account: account, failures: make(map[string]error)}
}

// Fail makes method return err until cleared with a nil err.
func (c *CalendarCache) Fail(method string, err error) {
	c.mu.Lock()
	defer c.mu.Unlock()
	if err == nil {
		delete(c.failures, method)
		return
	}
	c.failures[method] = err
}

// SeedPendingCreation stores a creation marker.
func (c *CalendarCache) SeedPendingCreation(pending domaincalendar.PendingEventCreation) {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.pending = domainshared.Some(pending)
}

// Pending returns the stored creation marker.
func (c *CalendarCache) Pending() (domaincalendar.PendingEventCreation, bool) {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.pending.Get()
}

// Marked reports whether view has a write recovery marker.
func (c *CalendarCache) Marked(view domaincalendar.ViewReference) bool {
	c.mu.Lock()
	defer c.mu.Unlock()
	entry := c.entryLocked(view)
	return entry != nil && entry.marked
}

// State returns the stored sync state of view.
func (c *CalendarCache) State(view domaincalendar.ViewReference) (appcalendar.SyncState, bool) {
	c.mu.Lock()
	defer c.mu.Unlock()
	entry := c.entryLocked(view)
	if entry == nil {
		return appcalendar.SyncState{}, false
	}
	return entry.state, true
}

func (c *CalendarCache) begin(method string, account domainshared.AccountID) error {
	c.Record(method)
	if err := c.failures[method]; err != nil {
		return err
	}
	if account != c.account {
		return appshared.ErrCacheAccountMismatch
	}
	return nil
}

func (c *CalendarCache) entryLocked(view domaincalendar.ViewReference) *viewEntry {
	for _, entry := range c.views {
		if entry.view.Equal(view) {
			return entry
		}
	}
	return nil
}

func (c *CalendarCache) ensureLocked(view domaincalendar.ViewReference) *viewEntry {
	entry := c.entryLocked(view)
	if entry == nil {
		entry = &viewEntry{view: view, state: appcalendar.InitialSyncState()}
		c.views = append(c.views, entry)
	}
	return entry
}

// EnsureView implements appcalendar.CalendarCache.
func (c *CalendarCache) EnsureView(_ context.Context, view domaincalendar.ViewReference) (appcalendar.SyncState, error) {
	c.mu.Lock()
	defer c.mu.Unlock()
	if err := c.begin("EnsureView", view.AccountID()); err != nil {
		return appcalendar.SyncState{}, err
	}
	return c.ensureLocked(view).state, nil
}

// AccountHasActiveReplacement implements appcalendar.CalendarCache.
func (c *CalendarCache) AccountHasActiveReplacement(_ context.Context, account domainshared.AccountID) (bool, error) {
	c.mu.Lock()
	defer c.mu.Unlock()
	if err := c.begin("AccountHasActiveReplacement", account); err != nil {
		return false, err
	}
	return slices.ContainsFunc(c.views, func(entry *viewEntry) bool {
		return entry.view.IsPrimaryCalendar() && entry.state.ReplacementActive()
	}), nil
}

// ListCalendars implements appcalendar.CalendarCache.
func (c *CalendarCache) ListCalendars(_ context.Context, account domainshared.AccountID) ([]domaincalendar.Calendar, error) {
	c.mu.Lock()
	defer c.mu.Unlock()
	if err := c.begin("ListCalendars", account); err != nil {
		return nil, err
	}
	return slices.Clone(c.calendars), nil
}

// ReplaceCalendars implements appcalendar.CalendarCache. Like the SQLite cache
// it keeps the visibility of calendars it already has and drops the views of
// secondary calendars that are gone.
func (c *CalendarCache) ReplaceCalendars(
	_ context.Context,
	account domainshared.AccountID,
	calendars []domaincalendar.Calendar,
) error {
	c.mu.Lock()
	defer c.mu.Unlock()
	if err := c.begin("ReplaceCalendars", account); err != nil {
		return err
	}
	visible := make(map[domaincalendar.CalendarID]bool, len(c.calendars))
	for _, existing := range c.calendars {
		visible[existing.ID()] = existing.Visible()
	}
	kept := make(map[domaincalendar.CalendarID]bool, len(calendars))
	next := make([]domaincalendar.Calendar, 0, len(calendars))
	for _, cal := range calendars {
		if shown, ok := visible[cal.ID()]; ok {
			cal = cal.WithVisible(shown)
		} else {
			cal = cal.WithVisible(true)
		}
		kept[cal.ID()] = true
		next = append(next, cal)
	}
	c.calendars = next
	c.views = slices.DeleteFunc(c.views, func(entry *viewEntry) bool {
		id, secondary := entry.view.CalendarID().Get()
		return secondary && !kept[id]
	})
	return nil
}

// SetCalendarVisible implements appcalendar.CalendarCache.
func (c *CalendarCache) SetCalendarVisible(
	_ context.Context,
	account domainshared.AccountID,
	calendarID domaincalendar.CalendarID,
	visible bool,
) error {
	c.mu.Lock()
	defer c.mu.Unlock()
	if err := c.begin("SetCalendarVisible", account); err != nil {
		return err
	}
	for i, cal := range c.calendars {
		if cal.ID() == calendarID {
			c.calendars[i] = cal.WithVisible(visible)
			return nil
		}
	}
	return appcalendar.ErrCalendarNotFound
}

// SeedCalendars stores calendars without validation, for tests.
func (c *CalendarCache) SeedCalendars(calendars ...domaincalendar.Calendar) {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.calendars = slices.Clone(calendars)
}

// MarkCalendarWriteSyncRequired implements appcalendar.CalendarCache.
func (c *CalendarCache) MarkCalendarWriteSyncRequired(_ context.Context, view domaincalendar.ViewReference) error {
	c.mu.Lock()
	defer c.mu.Unlock()
	if err := c.begin("MarkCalendarWriteSyncRequired", view.AccountID()); err != nil {
		return err
	}
	source := c.entryLocked(view)
	if source == nil || !source.state.LastSynchronizedAt().IsSome() {
		return appshared.ErrCacheInvalidData
	}
	for _, entry := range c.views {
		if entry.state.LastSynchronizedAt().IsSome() {
			entry.marked = true
		}
	}
	return nil
}

// AccountHasCalendarWriteSyncRequired implements appcalendar.CalendarCache.
func (c *CalendarCache) AccountHasCalendarWriteSyncRequired(
	_ context.Context,
	account domainshared.AccountID,
) (bool, error) {
	c.mu.Lock()
	defer c.mu.Unlock()
	if err := c.begin("AccountHasCalendarWriteSyncRequired", account); err != nil {
		return false, err
	}
	return slices.ContainsFunc(c.views, func(entry *viewEntry) bool { return entry.marked }), nil
}

// CalendarWriteSyncRequiredViews implements appcalendar.CalendarCache.
func (c *CalendarCache) CalendarWriteSyncRequiredViews(
	_ context.Context,
	account domainshared.AccountID,
) ([]domaincalendar.ViewReference, error) {
	c.mu.Lock()
	defer c.mu.Unlock()
	if err := c.begin("CalendarWriteSyncRequiredViews", account); err != nil {
		return nil, err
	}
	var views []domaincalendar.ViewReference
	for _, entry := range c.views {
		if entry.marked {
			views = append(views, entry.view)
		}
	}
	slices.SortStableFunc(views, func(a, b domaincalendar.ViewReference) int {
		if c := a.Range().Start().Compare(b.Range().Start()); c != 0 {
			return c
		}
		return a.Range().End().Compare(b.Range().End())
	})
	return views, nil
}

// ClearCalendarWriteSyncRequired implements appcalendar.CalendarCache.
func (c *CalendarCache) ClearCalendarWriteSyncRequired(_ context.Context, account domainshared.AccountID) error {
	c.mu.Lock()
	defer c.mu.Unlock()
	if err := c.begin("ClearCalendarWriteSyncRequired", account); err != nil {
		return err
	}
	c.clearMarkersLocked()
	return nil
}

func (c *CalendarCache) clearMarkersLocked() {
	for _, entry := range c.views {
		entry.marked = false
	}
}

// CommitCalendarDeltaPage implements appcalendar.CalendarCache.
func (c *CalendarCache) CommitCalendarDeltaPage(
	_ context.Context,
	view domaincalendar.ViewReference,
	page domaincalendar.DeltaPage,
	completedAt time.Time,
) (appcalendar.SyncState, error) {
	c.mu.Lock()
	defer c.mu.Unlock()
	if err := c.begin("CommitCalendarDeltaPage", view.AccountID()); err != nil {
		return appcalendar.SyncState{}, err
	}
	entry := c.ensureLocked(view)
	replacing := entry.state.ReplacementActive()
	target := &entry.events
	if replacing {
		target = &entry.staged
	}
	for _, change := range page.Changes() {
		*target = applyCalendarChange(view, *target, change)
	}
	checkpoint := entry.state.Checkpoint()
	progress := page.Progress()
	if progress.IsComplete() {
		if replacing {
			entry.events, entry.staged = entry.staged, nil
		}
		checkpoint = appcalendar.SyncCheckpoint{
			DeltaLink:          domainshared.Some(progress.Link()),
			LastSynchronizedAt: domainshared.Some(completedAt),
			Mode:               appcalendar.SyncIncremental,
		}
		entry.marked = false
	} else {
		checkpoint.NextLink = domainshared.Some(progress.Link())
	}
	state, err := appcalendar.RestoreSyncState(checkpoint)
	if err != nil {
		return appcalendar.SyncState{}, err
	}
	entry.state = state
	return state, nil
}

func applyCalendarChange(
	view domaincalendar.ViewReference,
	events []domaincalendar.Occurrence,
	change domaincalendar.DeltaChange,
) []domaincalendar.Occurrence {
	index := slices.IndexFunc(events, func(event domaincalendar.Occurrence) bool { return event.ID() == change.ID() })
	patch, upsert := change.Upsert()
	_, isSeriesMaster := change.SeriesMaster()
	_, isSeriesInstance := change.SeriesInstance()
	switch {
	case isSeriesMaster || isSeriesInstance:
		return events
	case !upsert && index >= 0:
		return slices.Delete(events, index, index+1)
	case !upsert:
		return events
	case index >= 0:
		if err := patch.ApplyTo(&events[index]); err != nil {
			return slices.Delete(events, index, index+1)
		}
		return events
	}
	if event, err := patch.NewOccurrence(view, change.ID()); err == nil {
		return append(events, event)
	}
	return events
}

// ReplaceCalendarSnapshot implements appcalendar.CalendarCache.
func (c *CalendarCache) ReplaceCalendarSnapshot(
	_ context.Context,
	view domaincalendar.ViewReference,
	events []domaincalendar.Occurrence,
	completedAt time.Time,
) (appcalendar.SyncState, error) {
	c.mu.Lock()
	defer c.mu.Unlock()
	if err := c.begin("ReplaceCalendarSnapshot", view.AccountID()); err != nil {
		return appcalendar.SyncState{}, err
	}
	for _, event := range events {
		if !event.Reference().Equal(view) || !event.OverlapsView() {
			return appcalendar.SyncState{}, appshared.ErrCacheInvalidData
		}
	}
	entry := c.ensureLocked(view)
	entry.events = slices.Clone(events)
	entry.state = appcalendar.SnapshotSyncState(completedAt)
	entry.marked = false
	return entry.state, nil
}

// BeginCalendarFullResync implements appcalendar.CalendarCache.
func (c *CalendarCache) BeginCalendarFullResync(
	_ context.Context,
	view domaincalendar.ViewReference,
	resetLink domainshared.Option[domaincalendar.DeltaLink],
) (appcalendar.SyncState, error) {
	c.mu.Lock()
	defer c.mu.Unlock()
	if err := c.begin("BeginCalendarFullResync", view.AccountID()); err != nil {
		return appcalendar.SyncState{}, err
	}
	entry := c.ensureLocked(view)
	checkpoint := entry.state.Checkpoint()
	checkpoint.Mode = appcalendar.SyncReplacement
	checkpoint.NextLink = resetLink
	state, err := appcalendar.RestoreSyncState(checkpoint)
	if err != nil {
		return appcalendar.SyncState{}, err
	}
	entry.state = state
	entry.staged = nil
	return state, nil
}

// ListEvents implements appcalendar.CalendarCache.
func (c *CalendarCache) ListEvents(
	_ context.Context,
	view domaincalendar.ViewReference,
) ([]domaincalendar.Occurrence, error) {
	c.mu.Lock()
	defer c.mu.Unlock()
	if err := c.begin("ListEvents", view.AccountID()); err != nil {
		return nil, err
	}
	entry := c.entryLocked(view)
	if entry == nil {
		return nil, nil
	}
	return slices.Clone(entry.events), nil
}

// StageEventCreation implements appcalendar.CalendarCache.
func (c *CalendarCache) StageEventCreation(
	_ context.Context,
	creation domaincalendar.EventCreation,
) (appcalendar.CreationStage, error) {
	c.mu.Lock()
	defer c.mu.Unlock()
	if err := c.begin("StageEventCreation", creation.View().AccountID()); err != nil {
		return 0, err
	}
	pending, found := c.pending.Get()
	if !found {
		c.pending = domainshared.Some(domaincalendar.UnresolvedEventCreation(creation))
		return appcalendar.CreationNewlyStaged, nil
	}
	if pending.IsRejected() || pending.Creation().ID() != creation.ID() {
		return 0, appcalendar.ErrCreationAlreadyPending
	}
	return appcalendar.CreationExistingUnresolved, nil
}

// PendingEventCreation implements appcalendar.CalendarCache.
func (c *CalendarCache) PendingEventCreation(
	_ context.Context,
	account domainshared.AccountID,
) (domaincalendar.PendingEventCreation, bool, error) {
	c.mu.Lock()
	defer c.mu.Unlock()
	if err := c.begin("PendingEventCreation", account); err != nil {
		return domaincalendar.PendingEventCreation{}, false, err
	}
	pending, found := c.pending.Get()
	return pending, found, nil
}

// MarkEventCreationRejected implements appcalendar.CalendarCache.
func (c *CalendarCache) MarkEventCreationRejected(_ context.Context, creation domaincalendar.EventCreation) error {
	c.mu.Lock()
	defer c.mu.Unlock()
	if err := c.begin("MarkEventCreationRejected", creation.View().AccountID()); err != nil {
		return err
	}
	pending, found := c.pending.Get()
	if !found {
		return nil
	}
	if pending.Creation().ID() != creation.ID() {
		return appcalendar.ErrCreationAlreadyPending
	}
	c.pending = domainshared.Some(domaincalendar.RejectedEventCreation(creation))
	return nil
}

// DiscardEventCreation implements appcalendar.CalendarCache.
func (c *CalendarCache) DiscardEventCreation(_ context.Context, creation domaincalendar.EventCreation) error {
	c.mu.Lock()
	defer c.mu.Unlock()
	if err := c.begin("DiscardEventCreation", creation.View().AccountID()); err != nil {
		return err
	}
	pending, found := c.pending.Get()
	if found && pending.IsRejected() && pending.Creation().ID() == creation.ID() {
		c.pending = domainshared.None[domaincalendar.PendingEventCreation]()
	}
	return nil
}

// CommitEventCreation implements appcalendar.CalendarCache.
func (c *CalendarCache) CommitEventCreation(
	_ context.Context,
	creation domaincalendar.EventCreation,
	event domaincalendar.Occurrence,
) error {
	c.mu.Lock()
	defer c.mu.Unlock()
	if err := c.begin("CommitEventCreation", creation.View().AccountID()); err != nil {
		return err
	}
	own := c.ensureLocked(creation.View())
	for _, entry := range c.views {
		if entry == own || event.Time().Overlaps(entry.view.Range()) {
			entry.events = append(entry.events, event)
		}
	}
	c.pending = domainshared.None[domaincalendar.PendingEventCreation]()
	return nil
}

// CommitEventUpdate implements appcalendar.CalendarCache.
func (c *CalendarCache) CommitEventUpdate(
	_ context.Context,
	update domaincalendar.EventUpdate,
	event domaincalendar.Occurrence,
) error {
	c.mu.Lock()
	defer c.mu.Unlock()
	if err := c.begin("CommitEventUpdate", event.Reference().AccountID()); err != nil {
		return err
	}
	id := update.Source().Occurrence().ID()
	for _, entry := range c.views {
		for index, cached := range entry.events {
			if cached.ID() == id {
				entry.events[index] = event
			}
		}
	}
	c.clearMarkersLocked()
	return nil
}

// CommitEventDeletion implements appcalendar.CalendarCache.
func (c *CalendarCache) CommitEventDeletion(_ context.Context, event domaincalendar.VersionedEvent) error {
	c.mu.Lock()
	defer c.mu.Unlock()
	if err := c.begin("CommitEventDeletion", event.Occurrence().Reference().AccountID()); err != nil {
		return err
	}
	id := event.Occurrence().ID()
	for _, entry := range c.views {
		entry.events = slices.DeleteFunc(entry.events, func(cached domaincalendar.Occurrence) bool {
			return cached.ID() == id
		})
	}
	c.clearMarkersLocked()
	return nil
}

// CommitRecurringEventCreation implements appcalendar.CalendarCache. Like the
// real cache it stores no occurrence; it marks every synced view for a sync.
func (c *CalendarCache) CommitRecurringEventCreation(
	_ context.Context,
	creation domaincalendar.EventCreation,
	_ domaincalendar.SeriesMaster,
) error {
	c.mu.Lock()
	defer c.mu.Unlock()
	if err := c.begin("CommitRecurringEventCreation", creation.View().AccountID()); err != nil {
		return err
	}
	for _, entry := range c.views {
		entry.marked = entry.marked || entry.state.LastSynchronizedAt().IsSome()
	}
	c.pending = domainshared.None[domaincalendar.PendingEventCreation]()
	return nil
}

// CommitSeriesMasterUpdate implements appcalendar.CalendarCache. A template
// update renames the series' cached instances and clears the markers; a
// schedule update leaves the markers for the next sync.
func (c *CalendarCache) CommitSeriesMasterUpdate(
	_ context.Context,
	update domaincalendar.SeriesMasterUpdate,
	master domaincalendar.SeriesMaster,
) error {
	c.mu.Lock()
	defer c.mu.Unlock()
	if err := c.begin("CommitSeriesMasterUpdate", master.Reference().AccountID()); err != nil {
		return err
	}
	if update.ChangesSchedule() {
		return nil
	}
	for _, entry := range c.views {
		for index, cached := range entry.events {
			if cached.Kind() != domaincalendar.OccurrenceSeriesInstance || cached.SeriesMasterID() != domainshared.Some(master.ID()) {
				continue
			}
			var patch domaincalendar.OccurrencePatch
			patch.SetSubject(domainshared.Some(master.Subject()))
			patch.SetReminder(master.Reminder())
			patch.SetOnlineMeeting(master.IsOnlineMeeting())
			patch.SetOnlineMeetingProvider(master.OnlineMeetingProvider())
			Must(struct{}{}, patch.ApplyTo(&entry.events[index]))
		}
	}
	c.clearMarkersLocked()
	return nil
}

// CommitSeriesMasterDeletion implements appcalendar.CalendarCache.
func (c *CalendarCache) CommitSeriesMasterDeletion(
	_ context.Context,
	master domaincalendar.VersionedSeriesMaster,
) error {
	c.mu.Lock()
	defer c.mu.Unlock()
	if err := c.begin("CommitSeriesMasterDeletion", master.Master().Reference().AccountID()); err != nil {
		return err
	}
	masterID := domainshared.Some(master.Master().ID())
	for _, entry := range c.views {
		entry.events = slices.DeleteFunc(entry.events, func(cached domaincalendar.Occurrence) bool {
			return cached.SeriesMasterID() == masterID
		})
	}
	c.clearMarkersLocked()
	return nil
}

// CalendarProvider is a scriptable in-memory appcalendar.CalendarProvider.
//
// Writes call their function field when set and otherwise confirm the
// request. Delta pages come from the Deltas queue, then default to an empty
// complete round.
type CalendarProvider struct {
	CallLog

	mu sync.Mutex

	Capabilities domainaccount.CalendarCapabilities
	Strategy     appcalendar.SyncStrategy
	Deltas       []CalendarDeltaStep
	// DeltaRequests records the continuation link of every CalendarDeltaPage call.
	DeltaRequests []domainshared.Option[domaincalendar.DeltaLink]
	Snapshot      func(view domaincalendar.ViewReference) (appcalendar.SnapshotResponse, error)
	// DeltaViews records the view of every CalendarDeltaPage call.
	DeltaViews []domaincalendar.ViewReference
	// DeltaFn, when set, answers CalendarDeltaPage instead of the Deltas queue,
	// so tests can script a different response per calendar.
	DeltaFn func(view domaincalendar.ViewReference, continuation domainshared.Option[domaincalendar.DeltaLink]) (appcalendar.DeltaResponse, error)
	// Calendars is the ListCalendars answer. With CalendarsErr unset and no
	// calendars the provider reports ErrUnsupportedOperation, like a provider
	// that cannot list calendars.
	Calendars    []domaincalendar.Calendar
	CalendarsErr error
	// OnlineMeetingSupport is the CalendarOnlineMeetingSupport answer; the
	// zero value reports unsupported meetings and NewCalendarProvider allows Teams.
	OnlineMeetingSupport domaincalendar.OnlineMeetingSupport
	// OnlineMeetingSupportErr makes CalendarOnlineMeetingSupport fail.
	OnlineMeetingSupportErr error

	CreateFn  func(creation domaincalendar.EventCreation) (domaincalendar.Occurrence, error)
	RecoverFn func(creation domaincalendar.EventCreation) (domaincalendar.Occurrence, error)
	LoadFn    func(event domaincalendar.Occurrence) (domaincalendar.VersionedEvent, error)
	UpdateFn  func(update domaincalendar.EventUpdate) (domaincalendar.Occurrence, error)
	DeleteFn  func(event domaincalendar.VersionedEvent) error

	CreateRecurringFn  func(creation domaincalendar.EventCreation) (domaincalendar.SeriesMaster, error)
	RecoverRecurringFn func(creation domaincalendar.EventCreation) (domaincalendar.SeriesMaster, error)
	LoadSeriesFn       func(view domaincalendar.ViewReference, id domainshared.EventID) (domaincalendar.VersionedSeriesMaster, error)
	UpdateSeriesFn     func(update domaincalendar.SeriesMasterUpdate) (domaincalendar.SeriesMaster, error)
	DeleteSeriesFn     func(master domaincalendar.VersionedSeriesMaster) error

	LoadInvitationFn func(
		view domaincalendar.ViewReference,
		id domainshared.EventID,
		seriesMaster bool,
	) (domaincalendar.VersionedInvitation, error)
	RespondFn func(request domaincalendar.MeetingResponseRequest) error
}

// CalendarDeltaStep is one scripted calendar delta response or error.
type CalendarDeltaStep struct {
	Response appcalendar.DeltaResponse
	Err      error
}

// NewCalendarProvider returns a delta provider with full calendar capabilities.
func NewCalendarProvider() *CalendarProvider {
	return &CalendarProvider{
		Capabilities:         domainaccount.FullCalendarCapabilities(),
		Strategy:             appcalendar.SyncByDelta,
		OnlineMeetingSupport: Must(domaincalendar.AllowedOnlineMeetings(domaincalendar.OnlineMeetingProviderTeamsForBusiness)),
	}
}

// CalendarCapabilities implements appcalendar.CalendarProvider.
func (p *CalendarProvider) CalendarCapabilities(context.Context) (domainaccount.CalendarCapabilities, error) {
	p.Record("CalendarCapabilities")
	return p.Capabilities, nil
}

// CalendarSyncStrategy implements appcalendar.CalendarProvider.
func (p *CalendarProvider) CalendarSyncStrategy(context.Context) (appcalendar.SyncStrategy, error) {
	p.Record("CalendarSyncStrategy")
	return p.Strategy, nil
}

// CalendarDeltaPage implements appcalendar.CalendarProvider.
func (p *CalendarProvider) CalendarDeltaPage(
	_ context.Context,
	view domaincalendar.ViewReference,
	continuation domainshared.Option[domaincalendar.DeltaLink],
) (appcalendar.DeltaResponse, error) {
	p.Record("CalendarDeltaPage")
	p.mu.Lock()
	defer p.mu.Unlock()
	p.DeltaRequests = append(p.DeltaRequests, continuation)
	p.DeltaViews = append(p.DeltaViews, view)
	if p.DeltaFn != nil {
		return p.DeltaFn(view, continuation)
	}
	if len(p.Deltas) == 0 {
		link := domaincalendar.NewDeltaLink("https://example.test/calendar/delta")
		page := domaincalendar.NewDeltaPage(nil, domaincalendar.CompletedDeltaRound(link))
		return appcalendar.NewDeltaPageResponse(page, 64), nil
	}
	step := p.Deltas[0]
	p.Deltas = p.Deltas[1:]
	return step.Response, step.Err
}

// ListCalendars implements appcalendar.CalendarProvider.
func (p *CalendarProvider) ListCalendars(
	context.Context,
	domainshared.AccountID,
) ([]domaincalendar.Calendar, error) {
	p.Record("ListCalendars")
	p.mu.Lock()
	defer p.mu.Unlock()
	if p.CalendarsErr != nil {
		return nil, p.CalendarsErr
	}
	if p.Calendars == nil {
		return nil, appshared.ErrUnsupportedOperation
	}
	return slices.Clone(p.Calendars), nil
}

// CalendarOnlineMeetingSupport implements appcalendar.CalendarProvider.
func (p *CalendarProvider) CalendarOnlineMeetingSupport(
	context.Context,
	domainshared.AccountID,
) (domaincalendar.OnlineMeetingSupport, error) {
	p.Record("CalendarOnlineMeetingSupport")
	return p.OnlineMeetingSupport, p.OnlineMeetingSupportErr
}

// CalendarViewSnapshot implements appcalendar.CalendarProvider.
func (p *CalendarProvider) CalendarViewSnapshot(
	_ context.Context,
	view domaincalendar.ViewReference,
) (appcalendar.SnapshotResponse, error) {
	p.Record("CalendarViewSnapshot")
	if p.Snapshot == nil {
		return appcalendar.SnapshotResponse{ResponseBytes: 64}, nil
	}
	return p.Snapshot(view)
}

// CreateEvent implements appcalendar.CalendarProvider.
func (p *CalendarProvider) CreateEvent(
	_ context.Context,
	creation domaincalendar.EventCreation,
) (domaincalendar.Occurrence, error) {
	p.Record("CreateEvent")
	if p.CreateFn != nil {
		return p.CreateFn(creation)
	}
	return CreatedOccurrence(creation, "created"), nil
}

// RecoverEventCreation implements appcalendar.CalendarProvider.
func (p *CalendarProvider) RecoverEventCreation(
	_ context.Context,
	creation domaincalendar.EventCreation,
) (domaincalendar.Occurrence, error) {
	p.Record("RecoverEventCreation")
	if p.RecoverFn != nil {
		return p.RecoverFn(creation)
	}
	return CreatedOccurrence(creation, "recovered"), nil
}

// LoadVersionedEvent implements appcalendar.CalendarProvider.
func (p *CalendarProvider) LoadVersionedEvent(
	_ context.Context,
	event domaincalendar.Occurrence,
) (domaincalendar.VersionedEvent, error) {
	p.Record("LoadVersionedEvent")
	if p.LoadFn != nil {
		return p.LoadFn(event)
	}
	return Versioned(event), nil
}

// UpdateEvent implements appcalendar.CalendarProvider.
func (p *CalendarProvider) UpdateEvent(
	_ context.Context,
	update domaincalendar.EventUpdate,
) (domaincalendar.Occurrence, error) {
	p.Record("UpdateEvent")
	if p.UpdateFn != nil {
		return p.UpdateFn(update)
	}
	return UpdatedOccurrence(update), nil
}

// DeleteEvent implements appcalendar.CalendarProvider.
func (p *CalendarProvider) DeleteEvent(_ context.Context, event domaincalendar.VersionedEvent) error {
	p.Record("DeleteEvent")
	if p.DeleteFn != nil {
		return p.DeleteFn(event)
	}
	return nil
}

// CreateRecurringEvent implements appcalendar.CalendarProvider.
func (p *CalendarProvider) CreateRecurringEvent(
	_ context.Context,
	creation domaincalendar.EventCreation,
) (domaincalendar.SeriesMaster, error) {
	p.Record("CreateRecurringEvent")
	if p.CreateRecurringFn != nil {
		return p.CreateRecurringFn(creation)
	}
	return CreatedSeriesMaster(creation, "created-series"), nil
}

// RecoverRecurringEventCreation implements appcalendar.CalendarProvider.
func (p *CalendarProvider) RecoverRecurringEventCreation(
	_ context.Context,
	creation domaincalendar.EventCreation,
) (domaincalendar.SeriesMaster, error) {
	p.Record("RecoverRecurringEventCreation")
	if p.RecoverRecurringFn != nil {
		return p.RecoverRecurringFn(creation)
	}
	return CreatedSeriesMaster(creation, "recovered-series"), nil
}

// LoadVersionedSeriesMaster implements appcalendar.CalendarProvider.
func (p *CalendarProvider) LoadVersionedSeriesMaster(
	_ context.Context,
	view domaincalendar.ViewReference,
	masterID domainshared.EventID,
) (domaincalendar.VersionedSeriesMaster, error) {
	p.Record("LoadVersionedSeriesMaster")
	if p.LoadSeriesFn != nil {
		return p.LoadSeriesFn(view, masterID)
	}
	return VersionedSeriesMaster(SeriesMaster(view, masterID, "Series")), nil
}

// UpdateSeriesMaster implements appcalendar.CalendarProvider.
func (p *CalendarProvider) UpdateSeriesMaster(
	_ context.Context,
	update domaincalendar.SeriesMasterUpdate,
) (domaincalendar.SeriesMaster, error) {
	p.Record("UpdateSeriesMaster")
	if p.UpdateSeriesFn != nil {
		return p.UpdateSeriesFn(update)
	}
	return UpdatedSeriesMaster(update), nil
}

// DeleteSeriesMaster implements appcalendar.CalendarProvider.
func (p *CalendarProvider) DeleteSeriesMaster(_ context.Context, master domaincalendar.VersionedSeriesMaster) error {
	p.Record("DeleteSeriesMaster")
	if p.DeleteSeriesFn != nil {
		return p.DeleteSeriesFn(master)
	}
	return nil
}

// LoadVersionedInvitation implements appcalendar.CalendarProvider.
func (p *CalendarProvider) LoadVersionedInvitation(
	_ context.Context,
	view domaincalendar.ViewReference,
	eventID domainshared.EventID,
	seriesMaster bool,
) (domaincalendar.VersionedInvitation, error) {
	p.Record("LoadVersionedInvitation")
	if p.LoadInvitationFn != nil {
		return p.LoadInvitationFn(view, eventID, seriesMaster)
	}
	return Invitation(view, eventID, seriesMaster), nil
}

// RespondToInvitation implements appcalendar.CalendarProvider.
func (p *CalendarProvider) RespondToInvitation(
	_ context.Context,
	request domaincalendar.MeetingResponseRequest,
) error {
	p.Record("RespondToInvitation")
	if p.RespondFn != nil {
		return p.RespondFn(request)
	}
	return nil
}
