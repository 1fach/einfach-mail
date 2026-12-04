package provider

import (
	"context"
	"errors"
	"fmt"

	appaccount "einfach-mail/internal/application/account"
	appshared "einfach-mail/internal/application/shared"
	domainaccount "einfach-mail/internal/domain/account"
	"einfach-mail/internal/domain/shared"
	"einfach-mail/internal/providers/msgraph/auth"
	"einfach-mail/internal/providers/msgraph/config"
	"einfach-mail/internal/providers/msgraph/transport"
	"einfach-mail/internal/providers/runtime"
)

type authorizedAccount struct {
	profile      domainaccount.Profile
	accessToken  *auth.AccessToken
	refreshToken auth.RefreshToken
}

// RestoreAccount restores any saved Microsoft 365 account via ADR 0041 pending-identity
// refresh rotation and Graph /me verification.
func (p *Provider) RestoreAccount(ctx context.Context) (appaccount.ConnectedAccount, bool, error) {
	type restoreOutcome struct {
		account appaccount.ConnectedAccount
		found   bool
	}
	res, err := runtime.Run(ctx, p.coordinator, func(opCtx context.Context) (restoreOutcome, error) {
		var loadedProfile domainaccount.Profile
		result, found, err := p.session.Restore(opCtx, auth.RestoreRequest{
			ClientID:   p.clientID,
			Endpoints:  p.endpoints,
			HTTPClient: p.httpClient,
			Verify: func(verifyCtx context.Context, accessToken *auth.AccessToken) (shared.AccountID, error) {
				profile, err := p.api.LoadProfile(verifyCtx, p.endpoints.GraphMe, accessToken)
				if err != nil {
					return shared.AccountID{}, mapProfileGraphError(err)
				}
				loadedProfile = profile
				return profile.ID(), nil
			},
		})
		if err != nil {
			return restoreOutcome{}, mapAccountAuthError(err)
		}
		if !found {
			return restoreOutcome{}, nil
		}
		if loadedProfile.ID() != result.AccountID {
			return restoreOutcome{}, appaccount.ErrProfileUnavailable
		}
		return restoreOutcome{
			account: appaccount.ConnectedAccount{
				Profile:      loadedProfile,
				ProviderKind: appaccount.ProviderMicrosoftGraph,
			},
			found: true,
		}, nil
	})
	if err != nil {
		return appaccount.ConnectedAccount{}, false, mapRuntimeError(err)
	}
	return res.account, res.found, nil
}

// SavedCredentialAccountID returns the Graph-verified saved account ID (never an
// unverified pending identity) and verifies it matches any active session.
func (p *Provider) SavedCredentialAccountID(ctx context.Context) (shared.AccountID, bool, error) {
	type idOutcome struct {
		id    shared.AccountID
		found bool
	}
	res, err := runtime.Run(ctx, p.coordinator, func(context.Context) (idOutcome, error) {
		id, found, err := p.session.SavedVerifiedAccountID()
		if err != nil {
			return idOutcome{}, mapAccountAuthError(err)
		}
		return idOutcome{id: id, found: found}, nil
	})
	if err != nil {
		return shared.AccountID{}, false, mapRuntimeError(err)
	}
	return res.id, res.found, nil
}

// ConnectAccount signs in a Microsoft 365 account via OAuth 2.0 PKCE loopback,
// fetches /me, and persists the verified refresh credential.
func (p *Provider) ConnectAccount(
	ctx context.Context,
	request appaccount.ConnectionRequest,
	cancellation *appaccount.OperationCancellation,
) (appaccount.ConnectedAccount, error) {
	if request.Kind() != appaccount.ProviderMicrosoftGraph {
		return appaccount.ConnectedAccount{}, appshared.ErrUnsupportedOperation
	}
	if cancellation == nil {
		cancellation = appaccount.NewOperationCancellation()
	}
	account, err := runtime.RunWithAccountCancellation(
		ctx,
		p.coordinator,
		cancellation,
		func(opCtx context.Context) (appaccount.ConnectedAccount, error) {
			if _, connected := p.session.ActiveAccountID(); connected {
				return appaccount.ConnectedAccount{}, appaccount.ErrAccountAlreadyConnected
			}
			if err := p.session.CanReplaceSavedCredential(shared.None[shared.AccountID]()); err != nil {
				return appaccount.ConnectedAccount{}, mapAccountAuthError(err)
			}
			if p.clientID == (shared.UUID{}) {
				return appaccount.ConnectedAccount{}, appshared.ErrServiceUnavailable
			}

			authorized, err := p.authorizeProfile(opCtx, config.PermissionCurrent)
			if err != nil {
				return appaccount.ConnectedAccount{}, err
			}
			if _, connected := p.session.ActiveAccountID(); connected {
				return appaccount.ConnectedAccount{}, appaccount.ErrAccountAlreadyConnected
			}
			if err := p.session.CanReplaceSavedCredential(shared.Some(authorized.profile.ID())); err != nil {
				return appaccount.ConnectedAccount{}, mapAccountAuthError(err)
			}
			if err := cancellation.BeginCredentialCommit(); err != nil {
				return appaccount.ConnectedAccount{}, err
			}
			if err := p.session.CommitNewConnection(
				authorized.profile.ID(),
				authorized.accessToken,
				authorized.refreshToken,
			); err != nil {
				return appaccount.ConnectedAccount{}, mapAccountAuthError(err)
			}
			return appaccount.ConnectedAccount{
				Profile:      authorized.profile,
				ProviderKind: appaccount.ProviderMicrosoftGraph,
			}, nil
		},
	)
	if err != nil {
		return appaccount.ConnectedAccount{}, mapRuntimeError(err)
	}
	return account, nil
}

// DiscoverExchangeEwsEndpoint is unsupported by the Microsoft Graph provider.
func (p *Provider) DiscoverExchangeEwsEndpoint(
	context.Context,
	appaccount.ExchangeEwsDiscoveryRequest,
) (appaccount.ExchangeEwsDiscoveryResult, error) {
	return appaccount.ExchangeEwsDiscoveryResult{}, appshared.ErrUnsupportedOperation
}

// ReauthorizeAccount requests incremental delegated Graph permissions for the
// expected active account without replacing credentials on mismatch or denial.
func (p *Provider) ReauthorizeAccount(
	ctx context.Context,
	expected shared.AccountID,
	request appaccount.PermissionRequest,
	cancellation *appaccount.OperationCancellation,
) (appaccount.ConnectedAccount, error) {
	scope, ok := mapPermissionScope(request)
	if !ok {
		return appaccount.ConnectedAccount{}, appshared.ErrUnsupportedOperation
	}
	if cancellation == nil {
		cancellation = appaccount.NewOperationCancellation()
	}
	account, err := runtime.RunWithAccountCancellation(
		ctx,
		p.coordinator,
		cancellation,
		func(opCtx context.Context) (appaccount.ConnectedAccount, error) {
			if activeID, connected := p.session.ActiveAccountID(); connected && activeID != expected {
				return appaccount.ConnectedAccount{}, appshared.ErrAccountMismatch
			}
			if p.clientID == (shared.UUID{}) {
				return appaccount.ConnectedAccount{}, appshared.ErrServiceUnavailable
			}

			authorized, err := p.authorizeProfile(opCtx, scope)
			if err != nil {
				return appaccount.ConnectedAccount{}, err
			}
			if authorized.profile.ID() != expected {
				return appaccount.ConnectedAccount{}, appshared.ErrAccountMismatch
			}
			if err := cancellation.BeginCredentialCommit(); err != nil {
				return appaccount.ConnectedAccount{}, err
			}
			if err := p.session.CommitReauthorization(
				expected,
				authorized.profile.ID(),
				authorized.accessToken,
				authorized.refreshToken,
			); err != nil {
				return appaccount.ConnectedAccount{}, mapAccountAuthError(err)
			}
			return appaccount.ConnectedAccount{
				Profile:      authorized.profile,
				ProviderKind: appaccount.ProviderMicrosoftGraph,
			}, nil
		},
	)
	if err != nil {
		return appaccount.ConnectedAccount{}, mapRuntimeError(err)
	}
	return account, nil
}

// SignOut removes the saved refresh credential and clears the active session.
func (p *Provider) SignOut(ctx context.Context) error {
	_, err := runtime.Run(ctx, p.coordinator, func(context.Context) (struct{}, error) {
		if err := p.session.SignOut(); err != nil {
			return struct{}{}, mapAccountAuthError(err)
		}
		return struct{}{}, nil
	})
	return mapRuntimeError(err)
}

func (p *Provider) authorizeProfile(
	ctx context.Context,
	scope config.PermissionScope,
) (authorizedAccount, error) {
	tokenResp, err := auth.Authorize(ctx, auth.AuthorizeRequest{
		ClientID:        p.clientID,
		CallbackPort:    p.callbackPort,
		Endpoints:       p.endpoints,
		Scope:           scope,
		HTTPClient:      p.httpClient,
		Browser:         p.browser,
		CallbackTimeout: p.callbackTimeout,
	})
	if err != nil {
		return authorizedAccount{}, mapAccountAuthError(err)
	}
	refreshToken, hasRefresh := tokenResp.RefreshToken.Get()
	if !hasRefresh {
		return authorizedAccount{}, appaccount.ErrSignInFailed
	}
	profile, err := p.api.LoadProfile(ctx, p.endpoints.GraphMe, tokenResp.AccessToken)
	if err != nil {
		return authorizedAccount{}, mapProfileGraphError(err)
	}
	return authorizedAccount{
		profile:      profile,
		accessToken:  tokenResp.AccessToken,
		refreshToken: refreshToken,
	}, nil
}

func mapPermissionScope(req appaccount.PermissionRequest) (config.PermissionScope, bool) {
	switch req {
	case appaccount.PermissionCurrent:
		return config.PermissionCurrent, true
	case appaccount.PermissionSendMail:
		return config.PermissionSendMail, true
	case appaccount.PermissionMailReadWrite:
		return config.PermissionMailReadWrite, true
	case appaccount.PermissionCalendarReadWrite:
		return config.PermissionCalendarReadWrite, true
	default:
		return 0, false
	}
}

func mapAccountAuthError(err error) error {
	switch {
	case errors.Is(err, appaccount.ErrSignInCancelled),
		errors.Is(err, appaccount.ErrAccessTokenRejected),
		errors.Is(err, appaccount.ErrProfileUnavailable),
		errors.Is(err, appshared.ErrAccessDenied),
		errors.Is(err, appshared.ErrServiceUnavailable),
		errors.Is(err, appshared.ErrAccountMismatch):
		return err
	case errors.Is(err, auth.ErrSignInFailed), errors.Is(err, auth.ErrInvalidToken):
		return fmt.Errorf("%w: %w", appaccount.ErrSignInFailed, err)
	case errors.Is(err, auth.ErrAccessDenied):
		return appshared.ErrAccessDenied
	case errors.Is(err, auth.ErrSignInExpired):
		return appaccount.ErrSignInExpired
	case errors.Is(err, auth.ErrSignInRequired):
		return appshared.ErrSignInRequired
	case errors.Is(err, auth.ErrAccessTokenRejected):
		return appaccount.ErrAccessTokenRejected
	case errors.Is(err, auth.ErrAccountMismatch):
		return appshared.ErrAccountMismatch
	case errors.Is(err, auth.ErrAccountAlreadyConnected):
		return appaccount.ErrAccountAlreadyConnected
	case errors.Is(err, auth.ErrSavedAccountIdentityUnavailable):
		return appaccount.ErrSavedAccountIdentityUnavailable
	case errors.Is(err, auth.ErrCredentialStoreUnavailable):
		return appshared.ErrCredentialStoreUnavailable
	case errors.Is(err, auth.ErrServiceUnavailable):
		return appshared.ErrServiceUnavailable
	case errors.Is(err, context.Canceled), errors.Is(err, context.DeadlineExceeded):
		return err
	default:
		return appshared.ErrServiceUnavailable
	}
}

func mapProfileGraphError(err error) error {
	switch {
	case errors.Is(err, transport.ErrAccessTokenRejected):
		return appaccount.ErrAccessTokenRejected
	case errors.Is(err, transport.ErrAccessDenied):
		return appshared.ErrAccessDenied
	case errors.Is(err, transport.ErrInvalidResponse),
		errors.Is(err, transport.ErrUnsafeLink),
		errors.Is(err, transport.ErrInvalidRecord),
		errors.Is(err, transport.ErrResponseTooLarge),
		errors.Is(err, transport.ErrPaginationLimitExceeded):
		return appaccount.ErrProfileUnavailable
	case errors.Is(err, context.Canceled), errors.Is(err, context.DeadlineExceeded):
		return err
	default:
		return appshared.ErrServiceUnavailable
	}
}
