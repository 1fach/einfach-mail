package shared

import (
	"sync"

	"einfach-mail/internal/domain/calendar"
	"einfach-mail/internal/domain/mail"
	domainshared "einfach-mail/internal/domain/shared"
)

// ReservationRegistry serializes conflicting operations across every workflow
// that shares it.
//
// An account reservation excludes every other reservation for that account.
// Folder and calendar-view reservations exclude the same folder or view and the
// account reservation, so different folders or views can run together. The zero
// value is not ready. Use NewReservationRegistry. A registry is safe for
// concurrent use.
type ReservationRegistry struct {
	mu          sync.Mutex
	restarting  bool
	localWrites int
	accounts    map[domainshared.AccountID]struct{}
	folders     map[mail.FolderReference]struct{}
	views       map[viewKey]domainshared.AccountID
}

func NewReservationRegistry() *ReservationRegistry {
	return &ReservationRegistry{
		accounts: make(map[domainshared.AccountID]struct{}),
		folders:  make(map[mail.FolderReference]struct{}),
		views:    make(map[viewKey]domainshared.AccountID),
	}
}

// Reservation is released when the operation that acquired it finishes.
type Reservation struct {
	once    sync.Once
	release func()
}

// Release is safe to call more than once and on a nil reservation.
func (r *Reservation) Release() {
	if r == nil {
		return
	}
	r.once.Do(r.release)
}

func (r *ReservationRegistry) ReserveAccount(account domainshared.AccountID) (*Reservation, error) {
	r.mu.Lock()
	defer r.mu.Unlock()
	if r.restarting || r.accountBusyLocked(account) {
		return nil, ErrOperationInProgress
	}
	r.accounts[account] = struct{}{}
	return r.newReservation(func() { delete(r.accounts, account) }), nil
}

// ReserveFolders reserves all the folders or, on error, none of them.
func (r *ReservationRegistry) ReserveFolders(folders ...mail.FolderReference) (*Reservation, error) {
	unique := make(map[mail.FolderReference]struct{}, len(folders))
	for _, folder := range folders {
		unique[folder] = struct{}{}
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	if r.restarting {
		return nil, ErrOperationInProgress
	}
	for folder := range unique {
		_, accountHeld := r.accounts[folder.AccountID()]
		_, folderHeld := r.folders[folder]
		if accountHeld || folderHeld {
			return nil, ErrOperationInProgress
		}
	}
	for folder := range unique {
		r.folders[folder] = struct{}{}
	}
	return r.newReservation(func() {
		for folder := range unique {
			delete(r.folders, folder)
		}
	}), nil
}

func (r *ReservationRegistry) ReserveCalendarView(view calendar.ViewReference) (*Reservation, error) {
	key := newViewKey(view)
	r.mu.Lock()
	defer r.mu.Unlock()
	_, accountHeld := r.accounts[view.AccountID()]
	_, viewHeld := r.views[key]
	if r.restarting || accountHeld || viewHeld {
		return nil, ErrOperationInProgress
	}
	r.views[key] = view.AccountID()
	return r.newReservation(func() { delete(r.views, key) }), nil
}

func (r *ReservationRegistry) accountBusyLocked(account domainshared.AccountID) bool {
	if _, held := r.accounts[account]; held {
		return true
	}
	for folder := range r.folders {
		if folder.AccountID() == account {
			return true
		}
	}
	for _, viewAccount := range r.views {
		if viewAccount == account {
			return true
		}
	}
	return false
}

func (r *ReservationRegistry) newReservation(free func()) *Reservation {
	return &Reservation{release: func() {
		r.mu.Lock()
		defer r.mu.Unlock()
		free()
	}}
}

// viewKey uses the exact instant and date bounds that
// calendar.ViewReference.Equal compares.
type viewKey struct {
	account          domainshared.AccountID
	calendarID       string // empty for the primary calendar
	start, end       int64
	startDate, until calendar.Date
}

func newViewKey(view calendar.ViewReference) viewKey {
	viewRange := view.Range()
	var calendarID string
	if id, ok := view.CalendarID().Get(); ok {
		calendarID = id.Value()
	}
	return viewKey{
		account:    view.AccountID(),
		calendarID: calendarID,
		start:      viewRange.Start().UnixNano(),
		end:        viewRange.End().UnixNano(),
		startDate:  viewRange.StartDate(),
		until:      viewRange.EndDateExclusive(),
	}
}
