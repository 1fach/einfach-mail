package shared

import (
	"sync"
	"sync/atomic"

	"einfach-mail/internal/domain/calendar"
)

type CalendarWriteReadiness int

const (
	// CalendarWriteReady means the view completed a sync in this process.
	CalendarWriteReady CalendarWriteReadiness = iota + 1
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

// AccountRecovery is the in-memory recovery state shared by every session of one
// account. It is safe for concurrent use.
//
// Mail writes need a successful account sync since the last uncertain write, and
// calendar writes need a successful sync of their view in this process. This
// adds to the durable markers in the encrypted cache.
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

func (r *AccountRecovery) MailSyncReady() bool { return r.mailSyncReady.Load() }

func (r *AccountRecovery) MarkMailSyncRequired() { r.mailSyncReady.Store(false) }

func (r *AccountRecovery) MarkMailSyncReady() { r.mailSyncReady.Store(true) }

// CalendarWriteReadiness never returns CalendarAccountSyncRequired. The calendar
// workflow adds it from the cache.
func (r *AccountRecovery) CalendarWriteReadiness(view calendar.ViewReference) CalendarWriteReadiness {
	r.mu.Lock()
	defer r.mu.Unlock()
	if _, synced := r.syncedViews[newViewKey(view)]; synced {
		return CalendarWriteReady
	}
	return CalendarViewSyncRequired
}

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
