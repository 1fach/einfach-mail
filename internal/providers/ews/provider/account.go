package provider

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"net/http"
	"net/url"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	appaccount "einfach-mail/internal/application/account"
	appshared "einfach-mail/internal/application/shared"
	domainaccount "einfach-mail/internal/domain/account"
	domainshared "einfach-mail/internal/domain/shared"
	"einfach-mail/internal/persistence/crypto"
	"einfach-mail/internal/providers/ews"
	ewsauth "einfach-mail/internal/providers/ews/auth"
	"einfach-mail/internal/providers/ews/autodiscover"
	"einfach-mail/internal/providers/ews/transport"
	"einfach-mail/internal/providers/ews/wire"
)

// RestoreAccount implements [appaccount.AccountProvider].
func (p *Provider) RestoreAccount(ctx context.Context) (appaccount.ConnectedAccount, bool, error) {
	p.opMu.Lock()
	defer p.opMu.Unlock()

	if _, err := p.requireAnySession(); err == nil {
		return appaccount.ConnectedAccount{}, false, appaccount.ErrAccountAlreadyConnected
	}

	settings, found, err := p.cfg.Settings.LoadEwsSettings(ctx)
	if err != nil {
		return appaccount.ConnectedAccount{}, false, fmt.Errorf("%w: %w", appaccount.ErrEwsSettingsUnavailable, err)
	}
	if !found {
		return appaccount.ConnectedAccount{}, false, nil
	}

	accountID, err := accountIDForSettings(settings)
	if err != nil {
		return appaccount.ConnectedAccount{}, false, err
	}

	pwBytes, hasPassword, err := p.loadPasswordForRestore(accountID, settings.AuthScheme())
	if err != nil {
		return appaccount.ConnectedAccount{}, false, err
	}
	if !hasPassword {
		return appaccount.ConnectedAccount{}, false, nil
	}
	defer crypto.ZeroBytes(pwBytes)

	session, err := p.openVerifiedSession(ctx, settings, pwBytes, nil)
	if err != nil {
		return appaccount.ConnectedAccount{}, false, mapRestoreError(err)
	}

	p.mu.Lock()
	p.active = session
	p.mu.Unlock()
	return appaccount.ConnectedAccount{
		Profile:      session.profile,
		ProviderKind: appaccount.ProviderExchangeEws,
	}, true, nil
}

func (p *Provider) loadPasswordForRestore(accountID domainshared.AccountID, scheme appaccount.EwsAuthScheme) ([]byte, bool, error) {
	pwBytes, err := p.creds.LoadPassword(accountID)
	if err == nil {
		return pwBytes, true, nil
	}
	if errors.Is(err, crypto.ErrSecretNotFound) {
		if scheme == appaccount.EwsAuthBearer {
			return nil, true, nil
		}
		return nil, false, nil
	}
	if errors.Is(err, ewsauth.ErrInvalidPassword) {
		return nil, false, appaccount.ErrSignInExpired
	}
	return nil, false, fmt.Errorf("%w: %w", appshared.ErrCredentialStoreUnavailable, err)
}

// SavedCredentialAccountID implements [appaccount.AccountProvider].
func (p *Provider) SavedCredentialAccountID(ctx context.Context) (domainshared.AccountID, bool, error) {
	p.opMu.Lock()
	defer p.opMu.Unlock()

	p.mu.RLock()
	active := p.active
	p.mu.RUnlock()

	settings, found, err := p.cfg.Settings.LoadEwsSettings(ctx)
	if err != nil {
		return domainshared.AccountID{}, false, fmt.Errorf("%w: %w", appaccount.ErrEwsSettingsUnavailable, err)
	}
	if !found {
		return domainshared.AccountID{}, false, nil
	}
	savedID, err := accountIDForSettings(settings)
	if err != nil {
		return domainshared.AccountID{}, false, err
	}
	if active != nil && active.profile.ID() != savedID {
		return domainshared.AccountID{}, false, appshared.ErrAccountMismatch
	}
	if settings.AuthScheme() != appaccount.EwsAuthBearer {
		pwBytes, err := p.creds.LoadPassword(savedID)
		if err != nil {
			if errors.Is(err, crypto.ErrSecretNotFound) {
				return domainshared.AccountID{}, false, nil
			}
			if errors.Is(err, ewsauth.ErrInvalidPassword) {
				return domainshared.AccountID{}, false, nil
			}
			return domainshared.AccountID{}, false, fmt.Errorf("%w: %w", appshared.ErrCredentialStoreUnavailable, err)
		}
		crypto.ZeroBytes(pwBytes)
	}
	return savedID, true, nil
}

// ConnectAccount implements [appaccount.AccountProvider].
func (p *Provider) ConnectAccount(
	ctx context.Context,
	request appaccount.ConnectionRequest,
	cancellation *appaccount.OperationCancellation,
) (appaccount.ConnectedAccount, error) {
	if request.Kind() != appaccount.ProviderExchangeEws {
		return appaccount.ConnectedAccount{}, appshared.ErrUnsupportedOperation
	}
	input, _ := request.ExchangeEws()
	if cancellation == nil {
		cancellation = appaccount.NewOperationCancellation()
	}

	p.opMu.Lock()
	defer p.opMu.Unlock()

	if _, err := p.requireAnySession(); err == nil {
		return appaccount.ConnectedAccount{}, appaccount.ErrAccountAlreadyConnected
	}

	settings := input.Settings()
	accountID, err := accountIDForSettings(settings)
	if err != nil {
		return appaccount.ConnectedAccount{}, err
	}
	pwBytes := []byte(input.ExposePassword())
	defer crypto.ZeroBytes(pwBytes)

	if settings.AuthScheme() != appaccount.EwsAuthBearer && (len(pwBytes) == 0 || len(pwBytes) > ewsauth.MaxPasswordBytes) {
		return appaccount.ConnectedAccount{}, appaccount.ErrInvalidConnectionDetails
	}

	session, err := p.openVerifiedSession(ctx, settings, pwBytes, cancellation)
	if err != nil {
		return appaccount.ConnectedAccount{}, mapConnectError(err)
	}

	if err := cancellation.BeginCredentialCommit(); err != nil {
		session.close()
		return appaccount.ConnectedAccount{}, err
	}
	if err := p.commitAccountSecrets(ctx, accountID, settings, pwBytes); err != nil {
		session.close()
		return appaccount.ConnectedAccount{}, err
	}

	p.mu.Lock()
	p.active = session
	p.mu.Unlock()
	return appaccount.ConnectedAccount{
		Profile:      session.profile,
		ProviderKind: appaccount.ProviderExchangeEws,
	}, nil
}

func (p *Provider) commitAccountSecrets(
	ctx context.Context,
	accountID domainshared.AccountID,
	settings appaccount.ExchangeEwsAccountSettings,
	pwBytes []byte,
) error {
	savedSecret := false
	if len(pwBytes) > 0 {
		if err := p.creds.SavePassword(accountID, pwBytes); err != nil {
			return fmt.Errorf("%w: %w", appshared.ErrCredentialStoreUnavailable, err)
		}
		savedSecret = true
	}
	if err := p.cfg.Settings.SaveEwsSettings(ctx, settings); err != nil {
		if savedSecret {
			_ = p.creds.DeletePassword(accountID)
		}
		return fmt.Errorf("%w: %w", appaccount.ErrEwsSettingsUnavailable, err)
	}
	return nil
}

// ReauthorizeAccount implements [appaccount.AccountProvider]. EWS does not use
// delegated OAuth permission review.
func (p *Provider) ReauthorizeAccount(
	_ context.Context,
	_ domainshared.AccountID,
	_ appaccount.PermissionRequest,
	_ *appaccount.OperationCancellation,
) (appaccount.ConnectedAccount, error) {
	return appaccount.ConnectedAccount{}, appshared.ErrUnsupportedOperation
}

// SignOut implements [appaccount.AccountProvider].
func (p *Provider) SignOut(ctx context.Context) error {
	p.opMu.Lock()
	defer p.opMu.Unlock()

	p.mu.RLock()
	active := p.active
	p.mu.RUnlock()

	settings, found, err := p.cfg.Settings.LoadEwsSettings(ctx)
	if err != nil {
		return fmt.Errorf("%w: %w", appaccount.ErrEwsSettingsUnavailable, err)
	}
	var accountID domainshared.AccountID
	if found {
		accountID, err = accountIDForSettings(settings)
		if err != nil {
			return err
		}
		if active != nil && active.profile.ID() != accountID {
			return appshared.ErrAccountMismatch
		}
	} else if active != nil {
		accountID = active.profile.ID()
	}

	if err := p.cfg.Settings.DeleteEwsSettings(ctx); err != nil {
		return fmt.Errorf("%w: %w", appaccount.ErrEwsSettingsUnavailable, err)
	}
	if accountID.Value() != "" {
		if err := p.creds.DeletePassword(accountID); err != nil {
			if found {
				_ = p.cfg.Settings.SaveEwsSettings(ctx, settings)
			}
			return fmt.Errorf("%w: %w", appshared.ErrCredentialStoreUnavailable, err)
		}
	}

	p.mu.Lock()
	closing := p.active
	p.active = nil
	p.mu.Unlock()
	if closing != nil {
		closing.close()
	}
	return nil
}

func (p *Provider) openVerifiedSession(
	ctx context.Context,
	settings appaccount.ExchangeEwsAccountSettings,
	pwBytes []byte,
	cancellation *appaccount.OperationCancellation,
) (*accountSession, error) {
	endpoint, err := url.Parse(settings.Endpoint())
	if err != nil || !strings.EqualFold(endpoint.Scheme, "https") || endpoint.Hostname() == "" {
		return nil, appaccount.ErrInvalidConnectionDetails
	}
	accountID, err := accountIDForSettings(settings)
	if err != nil {
		return nil, err
	}

	verifyCtx, stopWatch, mapCancel := watchSignInCancellation(ctx, cancellation)
	defer stopWatch()

	authenticator, err := p.buildAuthenticator(verifyCtx, endpoint, settings, pwBytes)
	if err != nil {
		return nil, mapCancel(err)
	}

	client, err := transport.New(transport.Config{
		Endpoint:      endpoint,
		Authenticator: authenticator,
		UserAgent:     p.cfg.UserAgent,
		AnchorMailbox: settings.MailboxAddress(),
		TLSConfig:     p.cfg.TLSConfig,
	})
	if err != nil {
		return nil, err
	}

	soap := ews.NewSession(client)
	// Probe msgfolderroot first so ServerVersionInfo upgrades the negotiated
	// schema version from Exchange2007_SP1 before computing capabilities.
	version, err := soap.EnsureVersion(verifyCtx)
	if err != nil {
		client.Close()
		return nil, mapCancel(err)
	}

	profile, err := profileFor(accountID, settings, version)
	if err != nil {
		client.Close()
		return nil, err
	}
	session := newAccountSession(profile, settings, client, soap)
	// Warm folder hierarchy during connect/restore so initial folders & ChangeKeys are validated.
	if _, err := session.syncFolderHierarchy(verifyCtx); err != nil {
		client.Close()
		return nil, mapCancel(err)
	}
	return session, nil
}

func watchSignInCancellation(
	ctx context.Context,
	cancellation *appaccount.OperationCancellation,
) (context.Context, func(), func(error) error) {
	verifyCtx, cancelVerify := context.WithCancel(ctx)
	stopWatch := make(chan struct{})
	if cancellation != nil {
		go func() {
			select {
			case <-cancellation.Done():
				cancelVerify()
			case <-stopWatch:
			}
		}()
	}
	cleanup := func() {
		close(stopWatch)
		cancelVerify()
	}
	mapErr := func(err error) error {
		if cancellation != nil && errors.Is(err, context.Canceled) && ctx.Err() == nil {
			return appaccount.ErrSignInCancelled
		}
		return err
	}
	return verifyCtx, cleanup, mapErr
}

func (p *Provider) buildAuthenticator(
	ctx context.Context,
	endpoint *url.URL,
	settings appaccount.ExchangeEwsAccountSettings,
	pwBytes []byte,
) (ewsauth.Authenticator, error) {
	if settings.AuthScheme() == appaccount.EwsAuthAutomatic {
		return p.negotiateAuthenticator(ctx, endpoint, settings, pwBytes)
	}
	return p.newSchemeAuthenticator(ctx, settings.AuthScheme(), settings, pwBytes)
}

func (p *Provider) newSchemeAuthenticator(
	ctx context.Context,
	scheme appaccount.EwsAuthScheme,
	settings appaccount.ExchangeEwsAccountSettings,
	pwBytes []byte,
) (ewsauth.Authenticator, error) {
	switch scheme {
	case appaccount.EwsAuthNTLM:
		return ewsauth.NewNTLM(settings.Username(), pwBytes)
	case appaccount.EwsAuthBasic:
		return ewsauth.NewBasic(settings.Username(), pwBytes)
	case appaccount.EwsAuthBearer:
		if p.cfg.NewBearerSource == nil {
			return nil, appshared.ErrUnsupportedOperation
		}
		src, err := p.cfg.NewBearerSource(ctx, settings, pwBytes)
		if err != nil {
			return nil, err
		}
		return ewsauth.NewBearer(src), nil
	case appaccount.EwsAuthNegotiate:
		if p.cfg.NewNegotiate == nil {
			return nil, appshared.ErrUnsupportedOperation
		}
		return p.cfg.NewNegotiate(settings.Username(), pwBytes)
	case appaccount.EwsAuthAutomatic:
		return nil, appaccount.ErrInvalidConnectionDetails
	default:
		return nil, appaccount.ErrInvalidConnectionDetails
	}
}

func (p *Provider) selectChallengeAuthenticator(
	ctx context.Context,
	header http.Header,
	settings appaccount.ExchangeEwsAccountSettings,
	pwBytes []byte,
) (ewsauth.Authenticator, error) {
	supported := []ewsauth.Scheme{ewsauth.SchemeNTLM, ewsauth.SchemeBasic}
	if p.cfg.NewNegotiate != nil {
		supported = append(supported, ewsauth.SchemeNegotiate)
	}
	if p.cfg.NewBearerSource != nil {
		supported = append(supported, ewsauth.SchemeBearer)
	}
	chosen, ok := ewsauth.Strongest(ewsauth.ParseChallenges(header), supported...)
	if !ok {
		return nil, ewsauth.ParseDiagnostics(header).Err()
	}
	return p.newSchemeAuthenticator(ctx, ewsSchemeToAppScheme(chosen.Scheme), settings, pwBytes)
}

func ewsSchemeToAppScheme(scheme ewsauth.Scheme) appaccount.EwsAuthScheme {
	switch scheme {
	case ewsauth.SchemeNegotiate:
		return appaccount.EwsAuthNegotiate
	case ewsauth.SchemeBearer:
		return appaccount.EwsAuthBearer
	case ewsauth.SchemeBasic:
		return appaccount.EwsAuthBasic
	default:
		return appaccount.EwsAuthNTLM
	}
}

func (p *Provider) negotiateAuthenticator(
	ctx context.Context,
	endpoint *url.URL,
	settings appaccount.ExchangeEwsAccountSettings,
	pwBytes []byte,
) (ewsauth.Authenticator, error) {
	probeClient, err := transport.New(transport.Config{
		Endpoint:  endpoint,
		UserAgent: p.cfg.UserAgent,
		TLSConfig: p.cfg.TLSConfig,
	})
	if err != nil {
		return nil, err
	}
	defer probeClient.Close()

	resp, err := probeClient.Do(ctx, transport.Request{
		URL:        endpoint,
		Method:     http.MethodPost,
		Idempotent: true,
	})
	if err != nil {
		return nil, err
	}
	if resp.StatusCode != http.StatusUnauthorized {
		return ewsauth.NewNTLM(settings.Username(), pwBytes)
	}
	return p.selectChallengeAuthenticator(ctx, resp.Header, settings, pwBytes)
}

func accountIDForSettings(settings appaccount.ExchangeEwsAccountSettings) (domainshared.AccountID, error) {
	parsed, err := url.Parse(settings.Endpoint())
	if err != nil {
		return domainshared.AccountID{}, appaccount.ErrInvalidConnectionDetails
	}
	parsed.Scheme = strings.ToLower(parsed.Scheme)
	parsed.Host = strings.ToLower(parsed.Host)
	accountKey := parsed.String() + "\n" + strings.ToLower(strings.TrimSpace(settings.MailboxAddress()))
	sum := sha256.Sum256([]byte(accountKey))
	id, err := domainshared.NewAccountID("ews:" + hex.EncodeToString(sum[:]))
	if err != nil {
		return domainshared.AccountID{}, appaccount.ErrInvalidConnectionDetails
	}
	return id, nil
}

func profileFor(
	accountID domainshared.AccountID,
	settings appaccount.ExchangeEwsAccountSettings,
	version wire.Version,
) (domainaccount.Profile, error) {
	mailbox := strings.TrimSpace(settings.MailboxAddress())
	profile, err := domainaccount.NewProfile(accountID, domainaccount.Identity{
		DisplayName:       mailbox,
		MailboxAddress:    mailbox,
		UserPrincipalName: settings.Username(),
	}, CapabilitiesForVersion(version))
	if err != nil {
		return domainaccount.Profile{}, appaccount.ErrInvalidConnectionDetails
	}
	return profile, nil
}

func mapConnectError(err error) error {
	if errors.Is(err, appaccount.ErrSignInCancelled) ||
		errors.Is(err, appaccount.ErrInvalidConnectionDetails) ||
		errors.Is(err, appshared.ErrUnsupportedOperation) {
		return err
	}
	if errors.Is(err, ewsauth.ErrGrantRevoked) {
		return fmt.Errorf("%w: %w", appaccount.ErrAccessTokenRejected, err)
	}
	if isAuthError(err) {
		return fmt.Errorf("%w: %w", appaccount.ErrSignInFailed, err)
	}
	return mapCommonError(err)
}

func mapRestoreError(err error) error {
	if errors.Is(err, appaccount.ErrInvalidConnectionDetails) ||
		errors.Is(err, appshared.ErrUnsupportedOperation) {
		return err
	}
	if isAuthError(err) {
		return fmt.Errorf("%w: %w", appaccount.ErrSignInExpired, err)
	}
	return mapCommonError(err)
}

// --- Autodiscover pause/resume bridge over autodiscover.Discover ---

const discoveryHeaderTimeout = 15 * time.Second

var nextDiscoveryChallenge atomic.Uint64

type discoveryStep struct {
	origin string
	done   bool
	result appaccount.ExchangeEwsDiscoveryResult
	err    error
}

type pendingDiscovery struct {
	challenge      uint64
	mailbox        string
	hasCredentials bool
	cancel         context.CancelFunc
	stepCh         chan discoveryStep
	answerCh       chan bool
	done           chan struct{}
}

func (d *pendingDiscovery) stop() {
	d.cancel()
	<-d.done
}

// DiscoverExchangeEwsEndpoint implements [appaccount.AccountProvider]. It runs
// POX Autodiscover (sending challenge-gated credentials only when provided and
// an HTTPS endpoint answers HTTP 401) and pauses before contacting any origin
// outside the mailbox domain that requires user confirmation.
func (p *Provider) DiscoverExchangeEwsEndpoint(
	ctx context.Context,
	request appaccount.ExchangeEwsDiscoveryRequest,
) (appaccount.ExchangeEwsDiscoveryResult, error) {
	switch request.Action() {
	case appaccount.DiscoveryStart:
		return p.startDiscovery(ctx, request)
	case appaccount.DiscoveryContinue:
		return p.continueDiscovery(ctx, request.Confirmation())
	case appaccount.DiscoveryCancel:
		return p.cancelDiscovery(request.Confirmation())
	default:
		return appaccount.ExchangeEwsDiscoveryResult{}, appaccount.ErrAutodiscoverFailed
	}
}

func (p *Provider) startDiscovery(
	ctx context.Context,
	request appaccount.ExchangeEwsDiscoveryRequest,
) (appaccount.ExchangeEwsDiscoveryResult, error) {
	mailbox := strings.TrimSpace(request.MailboxAddress())
	if mailbox == "" {
		return appaccount.ExchangeEwsDiscoveryResult{}, appaccount.ErrInvalidConnectionDetails
	}
	creds, hasCreds := request.Credentials()
	var pwBytes []byte
	if hasCreds {
		if !creds.AuthScheme().Valid() || (creds.AuthScheme() != appaccount.EwsAuthBearer && (creds.Username() == "" || creds.ExposePassword() == "")) {
			return appaccount.ExchangeEwsDiscoveryResult{}, appaccount.ErrInvalidConnectionDetails
		}
		pwBytes = []byte(creds.ExposePassword())
		if creds.AuthScheme() != appaccount.EwsAuthBearer && len(pwBytes) > ewsauth.MaxPasswordBytes {
			crypto.ZeroBytes(pwBytes)
			return appaccount.ExchangeEwsDiscoveryResult{}, appaccount.ErrInvalidConnectionDetails
		}
	}
	p.clearPendingDiscovery()

	runCtx, cancel := context.WithCancel(context.Background())
	pending := &pendingDiscovery{
		challenge:      nextDiscoveryChallenge.Add(1),
		mailbox:        mailbox,
		hasCredentials: hasCreds,
		cancel:         cancel,
		stepCh:         make(chan discoveryStep),
		answerCh:       make(chan bool),
		done:           make(chan struct{}),
	}

	newPoster := p.cfg.DiscoveryPoster
	if newPoster == nil {
		newPoster = func(endpoint *url.URL) (autodiscover.Poster, error) {
			return p.newDiscoveryPoster(endpoint, mailbox, creds, pwBytes, hasCreds)
		}
	}

	cfg := autodiscover.Config{
		Email:     mailbox,
		SeedURL:   strings.TrimSpace(request.SeedURL()),
		NewPoster: newPoster,
		Resolver:  p.cfg.DiscoveryResolver,
		HTTP:      p.cfg.DiscoveryHTTP,
		Confirm: func(confirmCtx context.Context, origin string) (bool, error) {
			select {
			case pending.stepCh <- discoveryStep{origin: origin}:
			case <-confirmCtx.Done():
				return false, confirmCtx.Err()
			}
			select {
			case approved := <-pending.answerCh:
				return approved, nil
			case <-confirmCtx.Done():
				return false, confirmCtx.Err()
			}
		},
	}

	go func() {
		defer close(pending.done)
		defer crypto.ZeroBytes(pwBytes)
		res, err := autodiscover.Discover(runCtx, cfg)
		var out appaccount.ExchangeEwsDiscoveryResult
		if err == nil {
			out = appaccount.ExchangeEwsDiscoveryResult{
				Kind:     appaccount.DiscoveryEndpoint,
				Endpoint: res.EWSURL.String(),
			}
		}
		select {
		case pending.stepCh <- discoveryStep{done: true, result: out, err: err}:
		case <-runCtx.Done():
		}
	}()

	return p.awaitDiscoveryStep(ctx, pending)
}

type challengeFirstPoster struct {
	anon      *transport.Client
	hasCreds  bool
	buildAuth func(ctx context.Context, challenge http.Header) (*transport.Client, error)

	mu         sync.Mutex
	authClient *transport.Client
	closed     bool
}

func (p *Provider) newDiscoveryPoster(
	endpoint *url.URL,
	mailbox string,
	creds appaccount.ExchangeEwsDiscoveryCredentials,
	pwBytes []byte,
	hasCreds bool,
) (autodiscover.Poster, error) {
	anon, err := transport.New(transport.Config{
		Endpoint:              endpoint,
		UserAgent:             p.cfg.UserAgent,
		MaxConnsPerHost:       1,
		ResponseHeaderTimeout: discoveryHeaderTimeout,
		TLSConfig:             p.cfg.TLSConfig,
	})
	if err != nil {
		return nil, err
	}
	return &challengeFirstPoster{
		anon:     anon,
		hasCreds: hasCreds,
		buildAuth: func(ctx context.Context, challenge http.Header) (*transport.Client, error) {
			auth, err := p.buildDiscoveryAuthenticator(ctx, endpoint, mailbox, challenge, creds, pwBytes)
			if err != nil {
				return nil, err
			}
			return transport.New(transport.Config{
				Endpoint:              endpoint,
				Authenticator:         auth,
				UserAgent:             p.cfg.UserAgent,
				MaxConnsPerHost:       1,
				ResponseHeaderTimeout: discoveryHeaderTimeout,
				TLSConfig:             p.cfg.TLSConfig,
			})
		},
	}, nil
}

func (p *Provider) buildDiscoveryAuthenticator(
	ctx context.Context,
	endpoint *url.URL,
	mailbox string,
	challenge http.Header,
	creds appaccount.ExchangeEwsDiscoveryCredentials,
	pwBytes []byte,
) (ewsauth.Authenticator, error) {
	settings, err := appaccount.NewExchangeEwsAccountSettings(
		endpoint.String(),
		mailbox,
		creds.Username(),
		creds.AuthScheme(),
	)
	if err != nil {
		return nil, err
	}
	if creds.AuthScheme() == appaccount.EwsAuthAutomatic {
		return p.selectChallengeAuthenticator(ctx, challenge, settings, pwBytes)
	}
	return p.newSchemeAuthenticator(ctx, creds.AuthScheme(), settings, pwBytes)
}

func (c *challengeFirstPoster) Do(ctx context.Context, req transport.Request) (*transport.Response, error) {
	c.mu.Lock()
	if c.closed {
		c.mu.Unlock()
		return nil, context.Canceled
	}
	authClient := c.authClient
	c.mu.Unlock()

	if authClient != nil {
		return authClient.Do(ctx, req)
	}

	resp, err := c.anon.Do(ctx, req)
	if err != nil || resp.StatusCode != http.StatusUnauthorized || !c.hasCreds {
		return resp, err
	}

	authClient, err = c.getOrBuildAuthClient(ctx, resp.Header)
	if err != nil {
		return nil, err
	}
	return authClient.Do(ctx, req)
}

func (c *challengeFirstPoster) getOrBuildAuthClient(ctx context.Context, challenge http.Header) (*transport.Client, error) {
	c.mu.Lock()
	if c.closed {
		c.mu.Unlock()
		return nil, context.Canceled
	}
	if c.authClient != nil {
		existing := c.authClient
		c.mu.Unlock()
		return existing, nil
	}
	c.mu.Unlock()

	created, err := c.buildAuth(ctx, challenge)
	if err != nil {
		return nil, err
	}

	c.mu.Lock()
	defer c.mu.Unlock()
	if c.closed {
		created.Close()
		return nil, context.Canceled
	}
	if c.authClient != nil {
		created.Close()
		return c.authClient, nil
	}
	c.authClient = created
	return created, nil
}

func (c *challengeFirstPoster) Close() {
	c.mu.Lock()
	c.closed = true
	authClient := c.authClient
	c.authClient = nil
	c.mu.Unlock()

	c.anon.Close()
	if authClient != nil {
		authClient.Close()
	}
}

func (p *Provider) continueDiscovery(
	ctx context.Context,
	confirmation appaccount.ExchangeEwsDiscoveryConfirmation,
) (appaccount.ExchangeEwsDiscoveryResult, error) {
	pending := p.takePendingDiscovery(confirmation.Challenge())
	if pending == nil {
		return appaccount.ExchangeEwsDiscoveryResult{}, appaccount.ErrAutodiscoverFailed
	}

	select {
	case pending.answerCh <- true:
	case <-pending.done:
		return appaccount.ExchangeEwsDiscoveryResult{}, appaccount.ErrAutodiscoverFailed
	case <-ctx.Done():
		pending.stop()
		return appaccount.ExchangeEwsDiscoveryResult{}, ctx.Err()
	}
	return p.awaitDiscoveryStep(ctx, pending)
}

func (p *Provider) cancelDiscovery(
	confirmation appaccount.ExchangeEwsDiscoveryConfirmation,
) (appaccount.ExchangeEwsDiscoveryResult, error) {
	pending := p.takePendingDiscovery(confirmation.Challenge())
	if pending == nil {
		return appaccount.ExchangeEwsDiscoveryResult{}, appaccount.ErrAutodiscoverFailed
	}
	pending.stop()
	return appaccount.ExchangeEwsDiscoveryResult{Kind: appaccount.DiscoveryCancelled}, nil
}

func (p *Provider) awaitDiscoveryStep(
	ctx context.Context,
	pending *pendingDiscovery,
) (appaccount.ExchangeEwsDiscoveryResult, error) {
	select {
	case step := <-pending.stepCh:
		if !step.done {
			p.setPendingDiscovery(pending)
			return appaccount.ExchangeEwsDiscoveryResult{
				Kind: appaccount.DiscoveryConfirmationRequired,
				Confirmation: appaccount.NewExchangeEwsDiscoveryConfirmation(
					pending.challenge,
					pending.mailbox,
					step.origin,
				).WithSendsCredentials(pending.hasCredentials),
			}, nil
		}
		<-pending.done
		if step.err != nil {
			return appaccount.ExchangeEwsDiscoveryResult{}, mapDiscoveryError(step.err)
		}
		return step.result, nil
	case <-ctx.Done():
		pending.stop()
		return appaccount.ExchangeEwsDiscoveryResult{}, ctx.Err()
	}
}

func (p *Provider) setPendingDiscovery(pending *pendingDiscovery) {
	p.mu.Lock()
	old := p.discovery
	p.discovery = pending
	p.mu.Unlock()
	if old != nil && old != pending {
		old.stop()
	}
}

func (p *Provider) takePendingDiscovery(challenge uint64) *pendingDiscovery {
	p.mu.Lock()
	defer p.mu.Unlock()
	if p.discovery == nil || p.discovery.challenge != challenge {
		return nil
	}
	pending := p.discovery
	p.discovery = nil
	return pending
}

func (p *Provider) clearPendingDiscovery() {
	p.mu.Lock()
	old := p.discovery
	p.discovery = nil
	p.mu.Unlock()
	if old != nil {
		old.stop()
	}
}

func mapDiscoveryError(err error) error {
	switch {
	case errors.Is(err, context.Canceled), errors.Is(err, context.DeadlineExceeded):
		return err
	case errors.Is(err, autodiscover.ErrInvalidMailbox):
		return fmt.Errorf("%w: %w", appaccount.ErrInvalidConnectionDetails, err)
	case errors.Is(err, autodiscover.ErrInvalidSeed):
		return fmt.Errorf("%w: %w", appaccount.ErrInvalidDiscoverySeed, err)
	case errors.Is(err, autodiscover.ErrAuthRequired):
		return fmt.Errorf("%w: %w", appaccount.ErrAutodiscoverAuthRequired, err)
	case isAuthError(err):
		return fmt.Errorf("%w: %w", appshared.ErrAccessDenied, err)
	case errors.Is(err, appshared.ErrUnsupportedOperation):
		return err
	default:
		return fmt.Errorf("%w: %w", appaccount.ErrAutodiscoverFailed, err)
	}
}
