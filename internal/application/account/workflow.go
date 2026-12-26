package account

import (
	"context"
	"fmt"
	"sync"

	appshared "einfach-mail/internal/application/shared"
	domainaccount "einfach-mail/internal/domain/account"
	domainshared "einfach-mail/internal/domain/shared"
)

// AccountWorkflow coordinates the application's single active account.
//
// One account operation runs at a time, and another returns
// appshared.ErrOperationInProgress. A connection or discovery is refused
// while an account is active. It is safe for concurrent use.
type AccountWorkflow struct {
	provider     AccountProvider
	reservations *appshared.ReservationRegistry

	mu     sync.Mutex
	busy   *appshared.Reservation
	active domainshared.Option[domainaccount.Profile]
}

func NewAccountWorkflow(provider AccountProvider) *AccountWorkflow {
	return &AccountWorkflow{provider: provider, reservations: appshared.NewReservationRegistry()}
}

func (w *AccountWorkflow) ActiveAccount() (domainaccount.Profile, bool) {
	w.mu.Lock()
	defer w.mu.Unlock()
	return w.active.Get()
}

func (w *AccountWorkflow) RestoreAccount(ctx context.Context) (account ConnectedAccount, found bool, err error) {
	if err := w.begin(false); err != nil {
		return ConnectedAccount{}, false, err
	}
	defer w.end()
	account, found, err = w.provider.RestoreAccount(ctx)
	if err != nil {
		return ConnectedAccount{}, false, fmt.Errorf("restore account: %w", err)
	}
	w.setActive(found, account.Profile)
	return account, found, nil
}

// SavedCredentialAccountID returns the verified identity that authorizes
// removing the account cache.
func (w *AccountWorkflow) SavedCredentialAccountID(ctx context.Context) (domainshared.AccountID, bool, error) {
	if err := w.begin(false); err != nil {
		return domainshared.AccountID{}, false, err
	}
	defer w.end()
	id, found, err := w.provider.SavedCredentialAccountID(ctx)
	if err != nil {
		return domainshared.AccountID{}, false, fmt.Errorf("read saved account identity: %w", err)
	}
	return id, found, nil
}

// ConnectAccount accepts a nil cancellation. Cancelling before the provider's
// credential commit returns ErrSignInCancelled.
func (w *AccountWorkflow) ConnectAccount(
	ctx context.Context,
	request ConnectionRequest,
	cancellation *OperationCancellation,
) (ConnectedAccount, error) {
	if err := w.begin(true); err != nil {
		return ConnectedAccount{}, err
	}
	defer w.end()
	if cancellation == nil {
		cancellation = NewOperationCancellation()
	}
	account, err := w.provider.ConnectAccount(ctx, request, cancellation)
	if err != nil {
		return ConnectedAccount{}, fmt.Errorf("connect account: %w", err)
	}
	w.setActive(true, account.Profile)
	return account, nil
}

// DiscoverExchangeEwsEndpoint runs Autodiscover while no account is active. It
// does not persist any secret.
func (w *AccountWorkflow) DiscoverExchangeEwsEndpoint(
	ctx context.Context,
	request ExchangeEwsDiscoveryRequest,
) (ExchangeEwsDiscoveryResult, error) {
	if err := w.begin(true); err != nil {
		return ExchangeEwsDiscoveryResult{}, err
	}
	defer w.end()
	result, err := w.provider.DiscoverExchangeEwsEndpoint(ctx, request)
	if err != nil {
		return ExchangeEwsDiscoveryResult{}, fmt.Errorf("discover EWS endpoint: %w", err)
	}
	return result, nil
}

// ReauthorizeAccount returns appshared.ErrAccountMismatch for a provider result
// for another account and leaves the active account unchanged. cancellation may
// be nil.
func (w *AccountWorkflow) ReauthorizeAccount(
	ctx context.Context,
	expected domainshared.AccountID,
	request PermissionRequest,
	cancellation *OperationCancellation,
) (ConnectedAccount, error) {
	if err := w.begin(false); err != nil {
		return ConnectedAccount{}, err
	}
	defer w.end()
	if err := w.ensureActive(expected); err != nil {
		return ConnectedAccount{}, err
	}
	if cancellation == nil {
		cancellation = NewOperationCancellation()
	}
	account, err := w.provider.ReauthorizeAccount(ctx, expected, request, cancellation)
	if err != nil {
		return ConnectedAccount{}, fmt.Errorf("reauthorize account: %w", err)
	}
	if account.Profile.ID() != expected {
		return ConnectedAccount{}, appshared.ErrAccountMismatch
	}
	w.setActive(true, account.Profile)
	return account, nil
}

func (w *AccountWorkflow) SignOut(ctx context.Context) error {
	if err := w.begin(false); err != nil {
		return err
	}
	defer w.end()
	if err := w.provider.SignOut(ctx); err != nil {
		return fmt.Errorf("remove saved credential: %w", err)
	}
	w.setActive(false, domainaccount.Profile{})
	return nil
}

type AccountCacheRemover interface {
	RemoveAccountCache(ctx context.Context, accountID domainshared.AccountID) error
}

// RemoveCacheAndSignOut signs out in the only safe order: it reads the verified
// saved identity, removes that account's cache, and only then removes the
// credential. A failure leaves the later steps undone, so the user can retry
// without losing the identity that authorizes the cache removal.
func (w *AccountWorkflow) RemoveCacheAndSignOut(ctx context.Context, remover AccountCacheRemover) error {
	reservation, err := w.reservations.ReserveLocalWrite()
	if err != nil {
		return err
	}
	defer reservation.Release()
	accountID, found, err := w.SavedCredentialAccountID(ctx)
	if err != nil {
		return err
	}
	if !found {
		return ErrSavedAccountIdentityUnavailable
	}
	if err := remover.RemoveAccountCache(ctx, accountID); err != nil {
		return fmt.Errorf("remove account cache: %w", err)
	}
	return w.SignOut(ctx)
}

func (w *AccountWorkflow) begin(connecting bool) error {
	w.mu.Lock()
	defer w.mu.Unlock()
	if w.busy != nil {
		return appshared.ErrOperationInProgress
	}
	if connecting && w.active.IsSome() {
		return ErrAccountAlreadyConnected
	}
	reservation, err := w.reservations.ReserveLocalWrite()
	w.busy = reservation
	return err
}

func (w *AccountWorkflow) end() {
	w.mu.Lock()
	defer w.mu.Unlock()
	w.busy.Release()
	w.busy = nil
}

func (w *AccountWorkflow) setActive(active bool, profile domainaccount.Profile) {
	w.mu.Lock()
	defer w.mu.Unlock()
	if active {
		w.active = domainshared.Some(profile)
	} else {
		w.active = domainshared.None[domainaccount.Profile]()
	}
}

func (w *AccountWorkflow) ensureActive(expected domainshared.AccountID) error {
	w.mu.Lock()
	defer w.mu.Unlock()
	profile, active := w.active.Get()
	if !active {
		return ErrAccountNotConnected
	}
	if profile.ID() != expected {
		return appshared.ErrAccountMismatch
	}
	return nil
}
