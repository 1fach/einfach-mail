package calendar

import (
	"context"
	"sync"
	"time"

	"github.com/egoist/mygo/i18n"
	"github.com/egoist/mygo/ui"

	appaccount "einfach-mail/internal/application/account"
	appcalendar "einfach-mail/internal/application/calendar"
	appshared "einfach-mail/internal/application/shared"
	domainaccount "einfach-mail/internal/domain/account"
	domaincalendar "einfach-mail/internal/domain/calendar"
	domainshared "einfach-mail/internal/domain/shared"
	"einfach-mail/internal/ui/components"
)

// Options configures a Calendar view.
type Options struct {
	Account  appaccount.ConnectedAccount
	Workflow *appcalendar.CalendarWorkflow
	// RequestPermission opens the account's permission review, for writes
	// the provider denied.
	RequestPermission func(appaccount.PermissionRequest)
	// PostUI runs a function on the UI thread. When nil, the view queues
	// updates and posts them to the window that shows it.
	PostUI func(func())
	// Clock is the local calendar; nil uses components.SystemClock.
	Clock *components.LocalClock
	// SkipInitialLoad starts idle without loading the period, for tests.
	SkipInitialLoad bool
	// BuildSidebarToggle builds the button that hides or shows the sidebar. The
	// header strip hosts it, so the title bar leaves its own out.
	BuildSidebarToggle func()
	// CloseDrawer closes the drawer that may hold the navigation, before an
	// action there opens something that takes the focus. Nil does nothing.
	CloseDrawer func()
}

// Layout is how the period is laid out.
type Layout int

// Period layouts, in switcher order.
const (
	LayoutGrid Layout = iota
	LayoutAgenda
)

// loadStatus is the phase of loading and syncing the shown period.
type loadStatus int

const (
	statusIdle loadStatus = iota
	statusLoadingCache
	statusSyncing
	statusUpToDate
	statusFailed
)

func (s loadStatus) active() bool { return s == statusLoadingCache || s == statusSyncing }

// View is the Calendar feature pane. Its fields are owned by the UI thread and
// change in commit, which rev tells the bindings about.
type View struct {
	account           appaccount.ConnectedAccount
	workflow          *appcalendar.CalendarWorkflow
	requestPermission func(appaccount.PermissionRequest)
	clock             components.LocalClock
	// ownClock says Options gave the clock; without it the window's time
	// counts, which a headless tester moves.
	ownClock      bool
	sidebarToggle func()
	closeDrawer   func()

	rev        components.Revision
	committing int

	// pendingToast is the status toast to show next. watchedComposer and
	// watchedResponder are the dialogs the last commit saw, so one that
	// closed after a confirmed write can say so. syncRequested says the sync
	// that runs is one the person asked for.
	pendingToast     *components.StatusToastSpec
	watchedComposer  *composer
	watchedResponder *responder
	syncRequested    bool

	period    CalendarPeriod
	miniMonth components.Date
	layout    int // a Layout
	// periodChoice is the PeriodKind of the shown period, bound to the period
	// switcher.
	periodChoice *ui.Signal[int]

	// anchor is the date the person last chose, which the shown period
	// contains. The period is derived from it, so switching between day,
	// work week, week and month, or a change of the region's first weekday,
	// shows the matching period without losing the date.
	anchor components.Date
	// hourCycle is the region's. regionRead says a build has read the region,
	// and loadPending that the initial load waits for it, so the period that loads starts on the region's first weekday.
	hourCycle   int
	regionRead  bool
	loadPending bool

	events []domaincalendar.Occurrence
	// calendars is the cached calendar list, primary first, and styles what
	// each one's events show, by calendar key. syncedCalendars says which
	// secondary calendars have synced this period. calendarVisible says which
	// calendars show, and calendarBoxes holds their checkboxes.
	calendars       []domaincalendar.Calendar
	styles          map[string]calendarStyle
	syncedCalendars map[domaincalendar.CalendarID]bool
	calendarVisible map[domaincalendar.CalendarID]bool
	calendarBoxes   map[domaincalendar.CalendarID]*ui.Signal[bool]
	// calendarWarn says a calendar did not refresh: the list, or a secondary
	// calendar. cursorRejected says a secondary calendar's saved sync position
	// was rejected, which a rebuild repairs.
	calendarWarn    bool
	cursorRejected  bool
	pendingCreation domainshared.Option[domaincalendar.PendingEventCreation]
	lastSync        time.Time
	writeReadiness  appshared.CalendarWriteReadiness
	status          loadStatus
	statusErr       error
	selected        domainshared.Option[agendaKey]
	composer        *composer
	responder       *responder
	// composerShown and responderShown are the dialogs that show.
	composerShown  *ui.Signal[*composer]
	responderShown *ui.Signal[*responder]

	// requestID rejects results of loads the view no longer waits for;
	// composerID does the same for a dialog that was closed and reopened.
	requestID   uint64
	composerID  uint64
	responderID uint64

	ctx           context.Context
	cancel        context.CancelFunc
	refreshCancel context.CancelFunc
	workers       sync.WaitGroup
	closed        bool

	eventFocus components.FocusGroup[drawnKey]
	// dayFocus holds the focus of the month grid's day headers.
	dayFocus components.FocusGroup[components.Date]
	// hoursScroll is the grid's hour scroll; hoursOpened says it was
	// scrolled to the working day for the shown period.
	hoursScroll *ui.ScrollState
	hoursOpened bool
	// monthScroll keeps the month grid's scroll while its month changes.
	monthScroll *ui.ScrollState
	// moreListOpen holds, by day, whether that day's "+N more" list is open,
	// which its popover also writes.
	moreListOpen map[components.Date]*ui.Signal[bool]

	postUIFn func(func())
	mu       sync.Mutex
	window   *ui.Context
	results  []func()
}

// NewView creates a Calendar view for the week containing today. Unless
// SkipInitialLoad is set it loads that week on its first build, which is the
// first time it can read the region's first weekday.
func NewView(opts Options) *View {
	clock := components.SystemClock()
	if opts.Clock != nil {
		clock = *opts.Clock
	}
	ctx, cancel := context.WithCancel(context.Background())
	v := &View{
		account:           opts.Account,
		workflow:          opts.Workflow,
		requestPermission: opts.RequestPermission,
		clock:             clock,
		ownClock:          opts.Clock != nil,
		sidebarToggle:     opts.BuildSidebarToggle,
		closeDrawer:       opts.CloseDrawer,
		writeReadiness:    appshared.CalendarViewSyncRequired,
		ctx:               ctx,
		cancel:            cancel,
		postUIFn:          opts.PostUI,
		moreListOpen:      map[components.Date]*ui.Signal[bool]{},
		calendarVisible:   map[domaincalendar.CalendarID]bool{},
		calendarBoxes:     map[domaincalendar.CalendarID]*ui.Signal[bool]{},
		periodChoice:      ui.NewSignal(int(PeriodWeek)),
		composerShown:     ui.NewSignal[*composer](nil),
		responderShown:    ui.NewSignal[*responder](nil),
		hoursScroll:       ui.NewScrollState(),
		monthScroll:       ui.NewScrollState(),
	}
	v.anchor = clock.Today()
	// A placeholder week: the first build replaces it with the region's week
	// before anything loads.
	v.period = periodForZone(PeriodWeek, opts.Account.Profile.ID(), v.anchor, clock.Zone(), time.Monday)
	v.miniMonth = v.period.miniMonth()
	v.loadPending = !opts.SkipInitialLoad
	return v
}

// Period returns the shown period.
func (v *View) Period() CalendarPeriod { return v.period }

// Layout returns the layout of the period.
func (v *View) Layout() Layout { return Layout(v.layout) }

// SetLayout switches between the time grid and the agenda.
func (v *View) SetLayout(layout Layout) { v.commit(func() { v.layout = int(layout) }) }

// OwnsSidebarToggle reports that the header strip builds the sidebar toggle,
// so the title bar leaves out its own.
func (v *View) OwnsSidebarToggle() bool { return true }

// CanNavigateAway reports whether the workspace may leave the calendar: not
// while an event write is in flight, as its outcome must be shown.
func (v *View) CanNavigateAway() bool {
	return (v.composer == nil || !v.composer.writeInFlight()) && (v.responder == nil || !v.responder.inFlight())
}

// Close cancels every workflow call the view started and drops their results.
func (v *View) Close() {
	if v.closed {
		return
	}
	v.closed = true
	v.requestID++
	v.cancel()
	v.mu.Lock()
	v.results = nil
	v.mu.Unlock()
}

// capabilities returns the account's calendar capabilities.
func (v *View) capabilities() domainaccount.CalendarCapabilities {
	return v.account.Profile.Capabilities().Calendar()
}

// canReviewWritePermission reports whether the account has a permission review
// flow to offer. The capability is the Graph incremental-consent review shared
// with mail: one account-level reauthorization covers both scopes.
func (v *View) canReviewWritePermission() bool {
	return v.account.Profile.Capabilities().CanReviewWritePermission() && v.requestPermission != nil
}

func (v *View) supports(action domainaccount.CalendarAction) bool {
	return v.capabilities().Supports(action)
}

// now is the current time: the clock of Options, or else the window's.
func (v *View) now() time.Time {
	if !v.ownClock && v.window != nil {
		return v.window.Now()
	}
	return v.clock.Now()
}

// today returns the date that counts as today in the period's zone.
func (v *View) today() components.Date {
	return components.DateOf(v.now().In(v.period.Zone()))
}

// periodAgenda returns the shown period's events as the views show them.
func (v *View) periodAgenda() periodAgenda {
	agenda := buildPeriodAgenda(v.events, v.period, v.today(), v.hourCycle)
	if v.showsCalendarNames() {
		for i := range agenda.events {
			agenda.events[i].calendarName = v.styles[agenda.events[i].key.calendarID].name
		}
	}
	return agenda
}

// spawn runs work off the UI thread and applies its result there unless the
// view closed meanwhile.
func (v *View) spawn(work func(ctx context.Context) func()) {
	v.spawnIn(v.ctx, work)
}

func (v *View) spawnIn(ctx context.Context, work func(ctx context.Context) func()) {
	v.workers.Add(1)
	go func() {
		defer v.workers.Done()
		apply := work(ctx)
		v.postUI(func() {
			if !v.closed {
				apply()
			}
		})
	}()
}

// Refresh shows the cached period, then syncs it and shows the result. While
// a write blocks every synced period, it syncs all of them.
func (v *View) Refresh() {
	if v.writeReadiness == appshared.CalendarAccountSyncRequired {
		v.SyncWriteRequired()
		return
	}
	v.commit(func() { v.refresh((*appcalendar.CalendarWorkflow).SyncView) })
}

// SyncWriteRequired shows the cached period, then syncs it and every other
// synced period a write left marked, so event writes become available again.
func (v *View) SyncWriteRequired() {
	v.commit(func() { v.refresh((*appcalendar.CalendarWorkflow).SyncWriteRequiredViews) })
}

// RebuildPeriod shows the cached period, then replaces it from a fresh server
// scan. It is offered when the server rejected the period's saved sync
// position.
func (v *View) RebuildPeriod() {
	v.commit(func() { v.refresh((*appcalendar.CalendarWorkflow).RebuildView) })
}

func (v *View) refresh(
	run func(*appcalendar.CalendarWorkflow, context.Context, domaincalendar.ViewReference) (appcalendar.SyncReport, error),
) {
	if v.status.active() || v.closed || v.workflow == nil {
		return
	}
	ctx, id, view, workflow := v.beginRefresh()
	v.spawnIn(ctx, func(ctx context.Context) func() {
		cached, err := workflow.LoadCachedView(ctx, view)
		if err != nil {
			return func() { v.finishRefresh(id, appcalendar.Snapshot{}, err, nil) }
		}
		v.postUI(func() { v.showCached(id, cached) })
		report, syncErr := run(workflow, ctx, view)
		snapshot, err := workflow.LoadCachedView(ctx, view)
		return func() {
			v.noteCalendarSync(id, report)
			v.finishRefresh(id, snapshot, err, syncErr)
		}
	})
}

// beginRefresh marks the view as loading and returns what the request needs: a
// context that stopRefresh cancels, the request id, and the period's view.
func (v *View) beginRefresh() (context.Context, uint64, domaincalendar.ViewReference, *appcalendar.CalendarWorkflow) {
	v.status, v.statusErr = statusLoadingCache, nil
	v.requestID++
	ctx, cancel := context.WithCancel(v.ctx)
	v.refreshCancel = cancel
	return ctx, v.requestID, v.period.View(), v.workflow
}

// showCached shows the saved events while the sync runs.
func (v *View) showCached(id uint64, snapshot appcalendar.Snapshot) {
	if v.closed || id != v.requestID {
		return
	}
	v.applySnapshot(snapshot)
	v.status = statusSyncing
}

// finishRefresh applies the snapshot read after the sync. A failed sync still
// shows the cached events with its error.
func (v *View) finishRefresh(id uint64, snapshot appcalendar.Snapshot, loadErr, syncErr error) {
	if id != v.requestID {
		return
	}
	v.stopRefresh()
	switch {
	case loadErr != nil:
		v.status, v.statusErr = statusFailed, loadErr
	case syncErr != nil:
		v.applySnapshot(snapshot)
		v.status, v.statusErr = statusFailed, syncErr
	default:
		v.applySnapshot(snapshot)
		v.status, v.statusErr = statusUpToDate, nil
	}
}

// reloadCachedView rereads the cache after an event write, without syncing.
func (v *View) reloadCachedView() {
	if v.status.active() || v.closed || v.workflow == nil {
		return
	}
	v.requestID++
	id, view, workflow := v.requestID, v.period.View(), v.workflow
	v.spawn(func(ctx context.Context) func() {
		snapshot, err := workflow.LoadCachedView(ctx, view)
		return func() {
			if id != v.requestID {
				return
			}
			if err != nil {
				v.status, v.statusErr = statusFailed, err
				return
			}
			v.applySnapshot(snapshot)
		}
	})
}

// applySnapshot shows a snapshot and drops a selection whose event is gone.
func (v *View) applySnapshot(snapshot appcalendar.Snapshot) {
	v.events = snapshot.Events
	v.applyCalendars(snapshot)
	v.pendingCreation = snapshot.PendingCreation
	v.writeReadiness = snapshot.WriteReadiness
	if last, ok := snapshot.SyncState.LastSynchronizedAt().Get(); ok {
		v.lastSync = last
	}
	if key, ok := v.selected.Get(); ok {
		if v.periodAgenda().positionOf(key) == components.NoSelection {
			v.selected = domainshared.None[agendaKey]()
		}
	}
}

// requireAccountSync blocks writes until every synced period syncs again,
// after a write whose outcome the cache does not reflect.
func (v *View) requireAccountSync() {
	v.writeReadiness = appshared.CalendarAccountSyncRequired
}

// followRegion applies the window's region. A period whose weeks
// start on another weekday than the region's is replaced by the period that
// contains the anchor, which loads as any other period does.
func (v *View) followRegion(region i18n.Region) {
	v.hourCycle = region.HourCycle
	first := !v.regionRead
	v.regionRead = true
	if !first && region.FirstWeekday == v.period.FirstWeekday() {
		return
	}
	period, ok := v.period.Containing(v.anchor, region.FirstWeekday)
	if !ok {
		return
	}
	if !first {
		v.showPeriod(period)
		return
	}
	v.period, v.miniMonth = period, period.miniMonth()
	if v.loadPending {
		v.loadPending = false
		v.Refresh()
	}
}

// showDate moves to the period of the shown kind that contains date and loads
// it.
func (v *View) showDate(date components.Date) {
	period, ok := v.period.Containing(date, v.period.FirstWeekday())
	if !ok {
		return
	}
	v.anchor = date
	v.showPeriod(period)
}

// SetPeriod shows the period of kind that contains the anchor date.
func (v *View) SetPeriod(kind PeriodKind) {
	v.commit(func() {
		if period, ok := v.period.OfKind(kind, v.anchor); ok {
			v.showPeriod(period)
		}
	})
}

// showPeriod moves to period and loads it. Its events are not known yet, so
// the shown ones, the selection and the open lists go, and writes wait for the
// period's own sync.
func (v *View) showPeriod(period CalendarPeriod) {
	if period.Kind() == v.period.Kind() && period.Start() == v.period.Start() {
		return
	}
	v.stopRefresh()
	v.requestID++
	v.period = period
	v.miniMonth = period.miniMonth()
	v.status, v.statusErr = statusIdle, nil
	v.calendarWarn, v.cursorRejected = false, false
	v.events = nil
	v.lastSync = time.Time{}
	v.hoursOpened = false
	clear(v.moreListOpen)
	v.selected = domainshared.None[agendaKey]()
	v.writeReadiness = appshared.CalendarViewSyncRequired
	v.Refresh()
}

// moreOpen returns the open state of date's "+N more" list.
func (v *View) moreOpen(date components.Date) *ui.Signal[bool] {
	open, ok := v.moreListOpen[date]
	if !ok {
		open = ui.NewSignal(false)
		v.moreListOpen[date] = open
	}
	return open
}

// closeMore closes date's "+N more" list, which a day that fits has none of.
func (v *View) closeMore(date components.Date) {
	if open, ok := v.moreListOpen[date]; ok {
		open.Set(false)
	}
}

// stopRefresh cancels the running refresh, if any.
func (v *View) stopRefresh() {
	if v.refreshCancel != nil {
		v.refreshCancel()
		v.refreshCancel = nil
	}
}

// showDay opens the day: the month grid's way to drill down to a date.
func (v *View) showDay(day components.Date) {
	v.commit(func() {
		v.anchor = day
		v.SetPeriod(PeriodDay)
	})
}

// moveToDay moves the month grid's anchor, and its focus, to day. A day the
// grid pads in from a neighboring month shows that month.
func (v *View) moveToDay(day components.Date) {
	if !v.period.Contains(day) {
		// The grid that shows day is about to be made: it takes a new target,
		// so the request is not spent on the padding day of the grid that goes.
		v.dayFocus.Forget(day)
	}
	v.commit(func() {
		if v.period.Contains(day) {
			v.anchor = day
		} else {
			v.showDate(day)
		}
	})
	v.dayFocus.Focus(day)
}

// ShowDate shows the period containing date.
func (v *View) ShowDate(date components.Date) { v.commit(func() { v.showDate(date) }) }

// ShowToday shows the period containing today.
func (v *View) ShowToday() { v.ShowDate(v.today()) }

// ChangePeriod moves by periods of the shown kind, back for a negative count.
func (v *View) ChangePeriod(count int) { v.ShowDate(v.period.Kind().shift(v.anchor, count)) }

// showsToday reports whether the shown period is the one that contains today.
// A work week on a weekend is the one just ended, so it shows today.
func (v *View) showsToday() bool {
	current, ok := v.period.Containing(v.today(), v.period.FirstWeekday())
	return ok && current.Start() == v.period.Start()
}
