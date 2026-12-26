package account

import appshared "einfach-mail/internal/application/shared"

func (f *AccountSessionFactory) ReserveRestart() (*appshared.Reservation, error) {
	return f.reservations.ReserveRestart()
}

func (f *AccountSessionFactory) BusyForRestart() bool {
	return f.reservations.BusyForRestart()
}

// NewAccountWorkflow includes account operations in the same restart exclusion
// as mail and calendar, including operations before the first session opens.
func (f *AccountSessionFactory) NewAccountWorkflow(provider AccountProvider) *AccountWorkflow {
	return &AccountWorkflow{provider: provider, reservations: f.reservations}
}
