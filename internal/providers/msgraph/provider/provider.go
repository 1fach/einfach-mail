// Package provider implements the Microsoft Graph application provider ports
// (AccountProvider, SessionProvider, MailProvider, and CalendarProvider) over
// msgraph/{config,auth,transport,wire} and the provider runtime coordinator.
package provider

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"net/url"
	"os/exec"
	"time"

	appaccount "einfach-mail/internal/application/account"
	appcalendar "einfach-mail/internal/application/calendar"
	appmail "einfach-mail/internal/application/mail"
	appshared "einfach-mail/internal/application/shared"
	"einfach-mail/internal/domain/shared"
	"einfach-mail/internal/persistence/crypto"
	"einfach-mail/internal/providers/msgraph/auth"
	"einfach-mail/internal/providers/msgraph/config"
	"einfach-mail/internal/providers/msgraph/transport"
	"einfach-mail/internal/providers/msgraph/wire"
	"einfach-mail/internal/providers/runtime"
)

var (
	_ appaccount.AccountProvider   = (*Provider)(nil)
	_ appaccount.SessionProvider   = (*Provider)(nil)
	_ appmail.MailProvider         = (*Provider)(nil)
	_ appcalendar.CalendarProvider = (*Provider)(nil)
)

// Dependencies configures external boundaries used by Provider. Zero values
// select production defaults.
type Dependencies struct {
	Secrets         crypto.SecretStore
	CredentialKey   string
	Browser         auth.BrowserLauncher
	HTTPClient      *http.Client
	Clock           func() time.Time
	Sleep           func(ctx context.Context, d time.Duration) error
	Coordinator     *runtime.Coordinator
	CallbackTimeout time.Duration
}

// Provider implements AccountProvider, SessionProvider, MailProvider, and
// CalendarProvider backed by Microsoft Entra OAuth 2.0 PKCE and Microsoft Graph v1.0.
type Provider struct {
	clientID        shared.UUID
	callbackPort    config.CallbackPort
	endpoints       config.Endpoints
	browser         auth.BrowserLauncher
	httpClient      *http.Client
	callbackTimeout time.Duration
	session         *auth.TokenSession
	api             *wire.API
	coordinator     *runtime.Coordinator
	ownsCoordinator bool
}

// New constructs a configured Microsoft Graph Provider using production Graph
// authority validation (https://graph.microsoft.com:443).
func New(cfg config.ClientConfig, deps Dependencies) (*Provider, error) {
	if cfg.ClientID == (shared.UUID{}) {
		return nil, config.ErrInvalidClientID
	}
	if err := cfg.Endpoints.Validate(); err != nil {
		return nil, err
	}
	authority, err := transport.NewAuthorityFromProfileEndpoint(cfg.Endpoints.GraphMe)
	if err != nil {
		return nil, err
	}
	return newProvider(cfg, authority, deps)
}

// NewWithAuthority constructs a configured Provider pinned to an explicit
// transport.Authority (for example, a loopback authority in TLS tests).
func NewWithAuthority(
	cfg config.ClientConfig,
	authority transport.Authority,
	deps Dependencies,
) (*Provider, error) {
	if cfg.ClientID == (shared.UUID{}) {
		return nil, config.ErrInvalidClientID
	}
	if err := cfg.Endpoints.Validate(); err != nil {
		return nil, err
	}
	return newProvider(cfg, authority, deps)
}

// NewUnconfigured constructs a Provider that can inspect and remove saved
// Microsoft 365 credentials without an Entra client ID. Connect, refresh, and
// reauthorization fail closed with appshared.ErrServiceUnavailable.
func NewUnconfigured(deps Dependencies) (*Provider, error) {
	endpoints := config.MicrosoftEndpoints()
	authority, err := transport.NewAuthorityFromProfileEndpoint(endpoints.GraphMe)
	if err != nil {
		return nil, err
	}
	cfg := config.ClientConfig{
		CallbackPort: config.EphemeralCallbackPort(),
		Endpoints:    endpoints,
	}
	return newProvider(cfg, authority, deps)
}

func newProvider(
	cfg config.ClientConfig,
	authority transport.Authority,
	deps Dependencies,
) (*Provider, error) {
	secrets := deps.Secrets
	if secrets == nil {
		secrets = crypto.NewMyGoSecretStore("")
	}
	credStore, err := auth.NewCredentialStore(secrets, deps.CredentialKey)
	if err != nil {
		return nil, fmt.Errorf("create graph credential store: %w", err)
	}
	session, err := auth.NewTokenSession(credStore)
	if err != nil {
		return nil, fmt.Errorf("create graph token session: %w", err)
	}
	if deps.Clock != nil {
		session.WithClock(deps.Clock)
	}

	browser := deps.Browser
	if browser == nil {
		browser = xdgOpenBrowser{}
	}

	var rt http.RoundTripper
	var timeout time.Duration
	if deps.HTTPClient != nil {
		rt = deps.HTTPClient.Transport
		timeout = deps.HTTPClient.Timeout
	}
	transportClient := transport.NewClient(transport.ClientConfig{
		HTTPTransport:  rt,
		RequestTimeout: timeout,
		Now:            deps.Clock,
		Sleep:          deps.Sleep,
	})

	coord := deps.Coordinator
	ownsCoord := false
	if coord == nil {
		coord = runtime.NewCoordinator()
		ownsCoord = true
	}

	return &Provider{
		clientID:        cfg.ClientID,
		callbackPort:    cfg.CallbackPort,
		endpoints:       cfg.Endpoints.Clone(),
		browser:         browser,
		httpClient:      deps.HTTPClient,
		callbackTimeout: deps.CallbackTimeout,
		session:         session,
		api:             wire.NewAPI(authority, transportClient),
		coordinator:     coord,
		ownsCoordinator: ownsCoord,
	}, nil
}

// Close cancels and drains the provider's owned runtime coordinator.
func (p *Provider) Close() error {
	if p.ownsCoordinator && p.coordinator != nil {
		return p.coordinator.Close()
	}
	return nil
}

// Shutdown cancels and drains the provider's owned runtime coordinator up to ctx.
func (p *Provider) Shutdown(ctx context.Context) error {
	if p.ownsCoordinator && p.coordinator != nil {
		return p.coordinator.Shutdown(ctx)
	}
	return nil
}

func (p *Provider) ensureAccessToken(
	ctx context.Context,
	accountID shared.AccountID,
) (*auth.AccessToken, error) {
	return p.session.EnsureAccessToken(ctx, auth.EnsureTokenRequest{
		AccountID:  accountID,
		ClientID:   p.clientID,
		Endpoints:  p.endpoints,
		HTTPClient: p.httpClient,
	})
}

func (p *Provider) invalidateOnRejectedToken(
	accountID shared.AccountID,
	used *auth.AccessToken,
	err error,
) {
	if errors.Is(err, transport.ErrAccessTokenRejected) {
		p.session.HandleGraphAuthStatus(accountID, used, http.StatusUnauthorized)
	}
}

func runTokenOp[T any](
	ctx context.Context,
	p *Provider,
	accountID shared.AccountID,
	mapTokenErr func(error) error,
	mapOpErr func(error) error,
	op func(opCtx context.Context, token *auth.AccessToken) (T, error),
) (T, error) {
	res, err := runtime.Run(ctx, p.coordinator, func(opCtx context.Context) (T, error) {
		var zero T
		token, err := p.ensureAccessToken(opCtx, accountID)
		if err != nil {
			return zero, mapTokenErr(err)
		}
		out, err := op(opCtx, token)
		if err != nil {
			p.invalidateOnRejectedToken(accountID, token, err)
			return zero, mapOpErr(err)
		}
		return out, nil
	})
	if err != nil {
		var zero T
		return zero, mapRuntimeError(err)
	}
	return res, nil
}

func mapRuntimeError(err error) error {
	if errors.Is(err, runtime.ErrClosed) {
		return appshared.ErrServiceUnavailable
	}
	return err
}

type xdgOpenBrowser struct{}

func (xdgOpenBrowser) Open(authorizationURL *url.URL) error {
	if authorizationURL == nil || authorizationURL.Scheme != "https" {
		return auth.ErrSignInFailed
	}
	cmd := exec.Command("xdg-open", authorizationURL.String())
	if err := cmd.Start(); err != nil {
		return fmt.Errorf("launch browser: %w", err)
	}
	go func() {
		_ = cmd.Wait()
	}()
	return nil
}
