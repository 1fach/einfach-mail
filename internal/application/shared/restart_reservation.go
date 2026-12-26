package shared

// ReserveRestart excludes all existing and future reservations, even across a
// change of active account.
func (r *ReservationRegistry) ReserveRestart() (*Reservation, error) {
	r.mu.Lock()
	defer r.mu.Unlock()
	if r.busyForRestartLocked() {
		return nil, ErrOperationInProgress
	}
	r.restarting = true
	return r.newReservation(func() { r.restarting = false }), nil
}

func (r *ReservationRegistry) BusyForRestart() bool {
	r.mu.Lock()
	defer r.mu.Unlock()
	return r.busyForRestartLocked()
}

func (r *ReservationRegistry) busyForRestartLocked() bool {
	return r.restarting || r.localWrites != 0 || len(r.accounts) != 0 || len(r.folders) != 0 || len(r.views) != 0
}

// ReserveLocalWrite protects a local save from restart without making the save
// conflict with provider operations.
func (r *ReservationRegistry) ReserveLocalWrite() (*Reservation, error) {
	r.mu.Lock()
	defer r.mu.Unlock()
	if r.restarting {
		return nil, ErrOperationInProgress
	}
	r.localWrites++
	return r.newReservation(func() { r.localWrites-- }), nil
}
