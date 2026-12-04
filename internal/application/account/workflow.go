package account

import (
	"context"
	"fmt"
	"sync"

	appshared "einfach-mail/internal/application/shared"
	domainaccount "einfach-mail/internal/domain/account"
	domainshared "einfach-mail/internal/domain/shared"
)

// AccountWorkflow coordinates the product's single active account (ADR 0060).
//
// One account operation runs at a time; another returns
// appshared.ErrOperationInProgress. A connection or discovery is refused
// while an account is active. It is safe for concurrent use.
type AccountWorkflow struct {
	provider AccountProvider

	mu     sync.Mutex
	busy   bool
	active domainshared.Option[domainaccount.Profile]
}

// NewAccountWorkflow returns a workflow backed by provider, with no active account.
func NewAccountWorkflow(provider AccountProvider) *AccountWorkflow {
	return &AccountWorkflow{provider: provider}
}

// ActiveAccount returns the active account's profile, if one is connected.
func (w *AccountWorkflow) ActiveAccount() (domainaccount.Profile, bool) {
	w.mu.Lock()
	defer w.mu.Unlock()
	return w.active.Get()
}

// RestoreAccount restores the saved account and makes it active. found is
// false when the provider has no saved account.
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

// ConnectAccount connects a new account when none is active and makes it
// active. cancellation may be nil; cancelling it before the provider's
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

// DiscoverExchangeEwsEndpoint runs Autodiscover while no account is active.
// The provider receives a mailbox address, optional challenge-gated
// credentials, and confirmation answers, without persisting any secret.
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

// ReauthorizeAccount reviews permissions while expected stays the active
// account. A provider result for another account is appshared.ErrAccountMismatch
// and leaves the active account unchanged. cancellation may be nil.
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

// SignOut removes the provider's saved credential and clears the active account.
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

// AccountCacheRemover removes one account's encrypted cache. Both
// AccountSession and AccountSessionFactory implement it.
type AccountCacheRemover interface {
	RemoveAccountCache(ctx context.Context, accountID domainshared.AccountID) error
}

// RemoveCacheAndSignOut signs out in the only safe order: it reads the
// verified saved identity, removes that account's cache, and only then
// removes the credential. A failure at any step leaves the later steps
// undone, so the user can retry without losing the identity that
// authorizes the cache removal.
func (w *AccountWorkflow) RemoveCacheAndSignOut(ctx context.Context, remover AccountCacheRemover) error {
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

// begin reserves the workflow for one operation. A connecting operation
// also requires that no account is active.
func (w *AccountWorkflow) begin(connecting bool) error {
	w.mu.Lock()
	defer w.mu.Unlock()
	if w.busy {
		return appshared.ErrOperationInProgress
	}
	if connecting && w.active.IsSome() {
		return ErrAccountAlreadyConnected
	}
	w.busy = true
	return nil
}

func (w *AccountWorkflow) end() {
	w.mu.Lock()
	defer w.mu.Unlock()
	w.busy = false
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
