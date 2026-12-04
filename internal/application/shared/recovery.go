package shared

import (
	"sync"
	"sync/atomic"

	"einfach-mail/internal/domain/calendar"
)

// CalendarWriteReadiness is whether a cached calendar view can accept an event write.
type CalendarWriteReadiness int

const (
	// CalendarWriteReady means the view completed a sync in this process.
	CalendarWriteReady CalendarWriteReadiness = iota + 1
	// CalendarViewSyncRequired means the view must sync before it accepts an event write.
	CalendarViewSyncRequired
	// CalendarAccountSyncRequired means a persisted account view needs recovery
	// or has an active replacement scan.
	CalendarAccountSyncRequired
)

func (r CalendarWriteReadiness) String() string {
	switch r {
	case CalendarWriteReady:
		return "Ready"
	case CalendarViewSyncRequired:
		return "ViewSyncRequired"
	case CalendarAccountSyncRequired:
		return "AccountSyncRequired"
	default:
		return "CalendarWriteReadiness(invalid)"
	}
}

// AccountRecovery is the in-memory recovery state that every session of one
// account shares.
//
// Mail writes need a successful account sync since the last uncertain
// write, and calendar writes need a successful sync of their view in this
// process. Durable markers live in the encrypted cache; this state adds the
// process-local requirement on top of them. It is safe for concurrent use.
type AccountRecovery struct {
	mailSyncReady atomic.Bool

	mu          sync.Mutex
	syncedViews map[viewKey]struct{}
}

// NewAccountRecovery returns state that requires a mail sync and a view sync
// before any write.
func NewAccountRecovery() *AccountRecovery {
	return &AccountRecovery{syncedViews: make(map[viewKey]struct{})}
}

// MailSyncReady reports whether a mail account sync completed since the last
// uncertain write.
func (r *AccountRecovery) MailSyncReady() bool { return r.mailSyncReady.Load() }

// MarkMailSyncRequired blocks mail writes until the next successful account sync.
func (r *AccountRecovery) MarkMailSyncRequired() { r.mailSyncReady.Store(false) }

// MarkMailSyncReady allows mail writes after a successful account sync.
func (r *AccountRecovery) MarkMailSyncReady() { r.mailSyncReady.Store(true) }

// CalendarWriteReadiness reports whether view synced in this process.
// It returns CalendarWriteReady or CalendarViewSyncRequired; the calendar
// workflow adds CalendarAccountSyncRequired from the cache.
func (r *AccountRecovery) CalendarWriteReadiness(view calendar.ViewReference) CalendarWriteReadiness {
	r.mu.Lock()
	defer r.mu.Unlock()
	if _, synced := r.syncedViews[newViewKey(view)]; synced {
		return CalendarWriteReady
	}
	return CalendarViewSyncRequired
}

// MarkCalendarViewSynchronized records a successful sync of view.
func (r *AccountRecovery) MarkCalendarViewSynchronized(view calendar.ViewReference) {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.syncedViews[newViewKey(view)] = struct{}{}
}

// Reset forgets every completed sync, as after the account cache is removed.
func (r *AccountRecovery) Reset() {
	r.MarkMailSyncRequired()
	r.mu.Lock()
	defer r.mu.Unlock()
	clear(r.syncedViews)
}
