package shared

import (
	"sync"

	"einfach-mail/internal/domain/calendar"
	"einfach-mail/internal/domain/mail"
	domainshared "einfach-mail/internal/domain/shared"
)

// ReservationRegistry serializes conflicting operations across every
// workflow that shares it.
//
// An account reservation excludes every other reservation for that account.
// Folder reservations exclude the same folder and the account reservation,
// and calendar-view reservations exclude the same view and the account
// reservation. Operations on different folders or views of one account can
// run together. The zero value is not ready; use NewReservationRegistry.
// A registry is safe for concurrent use.
type ReservationRegistry struct {
	mu       sync.Mutex
	accounts map[domainshared.AccountID]struct{}
	folders  map[mail.FolderReference]struct{}
	views    map[viewKey]domainshared.AccountID
}

// NewReservationRegistry returns an empty registry.
func NewReservationRegistry() *ReservationRegistry {
	return &ReservationRegistry{
		accounts: make(map[domainshared.AccountID]struct{}),
		folders:  make(map[mail.FolderReference]struct{}),
		views:    make(map[viewKey]domainshared.AccountID),
	}
}

// Reservation is one held reservation. Release it exactly when the
// operation that acquired it finishes; extra calls do nothing.
type Reservation struct {
	once    sync.Once
	release func()
}

// Release frees the reservation. It is safe to call more than once and on a
// nil reservation.
func (r *Reservation) Release() {
	if r == nil {
		return
	}
	r.once.Do(r.release)
}

// ReserveAccount reserves every operation of account.
//
// It returns ErrOperationInProgress while the account, any of its folders,
// or any of its calendar views is reserved.
func (r *ReservationRegistry) ReserveAccount(account domainshared.AccountID) (*Reservation, error) {
	r.mu.Lock()
	defer r.mu.Unlock()
	if r.accountBusyLocked(account) {
		return nil, ErrOperationInProgress
	}
	r.accounts[account] = struct{}{}
	return r.newReservation(func() { delete(r.accounts, account) }), nil
}

// ReserveFolders reserves every listed folder atomically. Duplicates are
// reserved once.
//
// It returns ErrOperationInProgress, and reserves nothing, while any folder
// or its account is reserved.
func (r *ReservationRegistry) ReserveFolders(folders ...mail.FolderReference) (*Reservation, error) {
	unique := make(map[mail.FolderReference]struct{}, len(folders))
	for _, folder := range folders {
		unique[folder] = struct{}{}
	}
	r.mu.Lock()
	defer r.mu.Unlock()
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

// ReserveCalendarView reserves one calendar view.
//
// It returns ErrOperationInProgress while the view or its account is reserved.
func (r *ReservationRegistry) ReserveCalendarView(view calendar.ViewReference) (*Reservation, error) {
	key := newViewKey(view)
	r.mu.Lock()
	defer r.mu.Unlock()
	_, accountHeld := r.accounts[view.AccountID()]
	_, viewHeld := r.views[key]
	if accountHeld || viewHeld {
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

// viewKey is a comparable identity for a calendar view reference. It uses
// the exact instant and date bounds that calendar.ViewReference.Equal compares.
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
