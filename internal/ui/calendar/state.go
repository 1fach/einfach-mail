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
	// updates and redraws through the window's services.
	PostUI func(func())
	// Clock is the local calendar; nil uses components.SystemClock.
	Clock *components.LocalClock
	// SkipInitialLoad starts idle without loading the week, for tests.
	SkipInitialLoad bool
}

// Layout is how the week is laid out.
type Layout int

// Week layouts, in switcher order.
const (
	LayoutGrid Layout = iota
	LayoutAgenda
)

// loadStatus is the phase of loading and syncing the shown week.
type loadStatus int

const (
	statusIdle loadStatus = iota
	statusLoadingCache
	statusSyncing
	statusUpToDate
	statusFailed
)

func (s loadStatus) active() bool { return s == statusLoadingCache || s == statusSyncing }

// View is the Calendar feature pane. Its fields are owned by the UI thread.
type View struct {
	account           appaccount.ConnectedAccount
	workflow          *appcalendar.CalendarWorkflow
	requestPermission func(appaccount.PermissionRequest)
	clock             components.LocalClock

	week      CalendarWeek
	miniMonth components.Date
	layout    int // a Layout, bound to the switcher

	// anchor is the date the person last chose, which the shown week
	// contains. The week is derived from it, so a change of the region's
	// first weekday realigns the week without losing the date.
	anchor components.Date
	// hourCycle is the region's, read each frame. regionRead says the first
	// frame has read the region, and loadPending that the initial load waits
	// for it, so the week that loads starts on the region's first weekday.
	hourCycle   int
	regionRead  bool
	loadPending bool

	events          []domaincalendar.Occurrence
	pendingCreation domainshared.Option[domaincalendar.PendingEventCreation]
	lastSync        time.Time
	writeReadiness  appshared.CalendarWriteReadiness
	status          loadStatus
	statusErr       error
	selected        domainshared.Option[agendaKey]
	composer        *composer

	// requestID rejects results of loads the view no longer waits for;
	// composerID does the same for a dialog that was closed and reopened.
	requestID  uint64
	composerID uint64

	ctx           context.Context
	cancel        context.CancelFunc
	refreshCancel context.CancelFunc
	workers       sync.WaitGroup
	closed        bool

	eventFocus components.FocusGroup[agendaKey]
	// hoursScroll is the grid's hour scroll; hoursOpened says it was
	// scrolled to the working day for the shown week.
	hoursScroll ui.ScrollState
	hoursOpened bool
	// allDayListOpen says which day's "+N more" list is open, indexed like
	// the shown week's days.
	allDayListOpen [7]bool

	mu             sync.Mutex
	servicesReady  bool
	uiServices     ui.Services
	pendingUpdates []func()
	postUIFn       func(func())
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
		writeReadiness:    appshared.CalendarViewSyncRequired,
		ctx:               ctx,
		cancel:            cancel,
		postUIFn:          opts.PostUI,
	}
	v.anchor = clock.Today()
	// A placeholder week: the first build replaces it with the region's week
	// before anything loads.
	v.week = weekForZone(opts.Account.Profile.ID(), v.anchor, clock.Zone(), time.Monday)
	v.miniMonth = monthOfWeek(v.week.Start())
	v.loadPending = !opts.SkipInitialLoad
	return v
}

// Week returns the shown week.
func (v *View) Week() CalendarWeek { return v.week }

// Layout returns the layout of the week.
func (v *View) Layout() Layout { return Layout(v.layout) }

// SetLayout switches between the time grid and the agenda.
func (v *View) SetLayout(layout Layout) { v.layout = int(layout) }

// CanNavigateAway reports whether the workspace may leave the calendar: not
// while an event write is in flight, as its outcome must be shown.
func (v *View) CanNavigateAway() bool {
	return v.composer == nil || !v.composer.writeInFlight()
}

// Close cancels every workflow call the view started and drops their results.
func (v *View) Close() {
	if v.closed {
		return
	}
	v.closed = true
	v.requestID++
	v.cancel()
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

// today returns the date that counts as today in the week's zone.
func (v *View) today() components.Date {
	return components.DateOf(v.clock.Now().In(v.week.Zone()))
}

// weekAgenda returns the shown week's events as the views show them.
func (v *View) weekAgenda() weekAgenda {
	return buildWeekAgenda(v.events, v.week, v.today(), v.hourCycle)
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

// Refresh shows the cached week, then syncs it and shows the result.
func (v *View) Refresh() { v.refresh((*appcalendar.CalendarWorkflow).SyncView) }

// RebuildWeek shows the cached week, then replaces it from a fresh server
// scan. It is offered when the server rejected the week's saved sync position.
func (v *View) RebuildWeek() { v.refresh((*appcalendar.CalendarWorkflow).RebuildView) }

func (v *View) refresh(
	run func(*appcalendar.CalendarWorkflow, context.Context, domaincalendar.ViewReference) (appcalendar.SyncReport, error),
) {
	if v.status.active() || v.closed || v.workflow == nil {
		return
	}
	v.status, v.statusErr = statusLoadingCache, nil
	v.requestID++
	id, view, workflow := v.requestID, v.week.View(), v.workflow
	ctx, cancel := context.WithCancel(v.ctx)
	v.refreshCancel = cancel
	v.spawnIn(ctx, func(ctx context.Context) func() {
		cached, err := workflow.LoadCachedView(ctx, view)
		if err != nil {
			return func() { v.finishRefresh(id, appcalendar.Snapshot{}, err, nil) }
		}
		v.postUI(func() { v.showCached(id, cached) })
		_, syncErr := run(workflow, ctx, view)
		snapshot, err := workflow.LoadCachedView(ctx, view)
		return func() { v.finishRefresh(id, snapshot, err, syncErr) }
	})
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
	id, view, workflow := v.requestID, v.week.View(), v.workflow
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
	v.pendingCreation = snapshot.PendingCreation
	v.writeReadiness = snapshot.WriteReadiness
	if last, ok := snapshot.SyncState.LastSynchronizedAt().Get(); ok {
		v.lastSync = last
	}
	if key, ok := v.selected.Get(); ok {
		if v.weekAgenda().positionOf(key) == components.NoSelection {
			v.selected = domainshared.None[agendaKey]()
		}
	}
}

// requireAccountSync blocks writes until every synced week syncs again,
// after a write whose outcome the cache does not reflect.
func (v *View) requireAccountSync() {
	v.writeReadiness = appshared.CalendarAccountSyncRequired
}

// followRegion applies the region the frame was built in. A week that starts
// on another weekday than the region's is replaced by the week that contains
// the anchor, which loads as any other week does.
func (v *View) followRegion(region i18n.Region) {
	v.hourCycle = region.HourCycle
	first := !v.regionRead
	v.regionRead = true
	if !first && region.FirstWeekday == v.week.FirstWeekday() {
		return
	}
	week, ok := v.week.Containing(v.anchor, region.FirstWeekday)
	if !ok {
		return
	}
	if !first {
		v.showWeek(week)
		return
	}
	v.week, v.miniMonth = week, monthOfWeek(week.Start())
	if v.loadPending {
		v.loadPending = false
		v.Refresh()
	}
}

// showDate moves to the week that contains date, starting on the shown week's
// first weekday, and loads it.
func (v *View) showDate(date components.Date) {
	week, ok := v.week.Containing(date, v.week.FirstWeekday())
	if !ok {
		return
	}
	v.anchor = date
	v.showWeek(week)
}

// showWeek moves to week and loads it.
func (v *View) showWeek(week CalendarWeek) {
	if week.Start() == v.week.Start() {
		return
	}
	v.stopRefresh()
	v.requestID++
	v.week = week
	v.miniMonth = monthOfWeek(week.Start())
	v.status, v.statusErr = statusIdle, nil
	v.events = nil
	v.lastSync = time.Time{}
	v.hoursOpened = false
	v.allDayListOpen = [7]bool{}
	v.selected = domainshared.None[agendaKey]()
	v.writeReadiness = appshared.CalendarViewSyncRequired
	v.Refresh()
}

// stopRefresh cancels the running refresh, if any.
func (v *View) stopRefresh() {
	if v.refreshCancel != nil {
		v.refreshCancel()
		v.refreshCancel = nil
	}
}

// ShowDate shows the week containing date.
func (v *View) ShowDate(date components.Date) { v.showDate(date) }

// ShowToday shows the week containing today.
func (v *View) ShowToday() { v.ShowDate(v.today()) }

// ChangeWeek moves by weeks, back for a negative count.
func (v *View) ChangeWeek(weeks int) { v.showDate(v.anchor.AddDays(7 * weeks)) }

func (v *View) showsToday() bool { return v.week.Contains(v.today()) }

func (v *View) captureServices(c *ui.Context) {
	svc := c.Services()
	v.mu.Lock()
	v.uiServices = svc
	v.servicesReady = true
	v.mu.Unlock()
}

func (v *View) flushUpdates() {
	v.mu.Lock()
	updates := v.pendingUpdates
	v.pendingUpdates = nil
	v.mu.Unlock()
	for _, fn := range updates {
		fn()
	}
}

// postUI runs fn on the UI thread: through the PostUI option when set, else
// on the next build, which it requests.
func (v *View) postUI(fn func()) {
	if v.postUIFn != nil {
		v.postUIFn(fn)
		return
	}
	v.mu.Lock()
	v.pendingUpdates = append(v.pendingUpdates, fn)
	ready, svc := v.servicesReady, v.uiServices
	v.mu.Unlock()
	if ready {
		svc.Invalidate()
	}
}
