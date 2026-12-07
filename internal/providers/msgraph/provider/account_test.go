package provider_test

import (
	"context"
	"crypto/sha256"
	"encoding/base64"
	"errors"
	"net"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strconv"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	appaccount "einfach-mail/internal/application/account"
	appshared "einfach-mail/internal/application/shared"
	domainaccount "einfach-mail/internal/domain/account"
	"einfach-mail/internal/domain/shared"
	"einfach-mail/internal/persistence/crypto"
	"einfach-mail/internal/providers/msgraph/auth"
	"einfach-mail/internal/providers/msgraph/config"
	"einfach-mail/internal/providers/msgraph/provider"
	"einfach-mail/internal/providers/msgraph/transport"
	"einfach-mail/internal/providers/msgraph/wire"
)

type funcBrowser struct {
	open func(authorizationURL *url.URL) error
}

func (b funcBrowser) Open(authorizationURL *url.URL) error {
	return b.open(authorizationURL)
}

type blockingSecretStore struct {
	inner     *crypto.FakeSecretStore
	onSetHook func()
}

func (s *blockingSecretStore) Get(key string) ([]byte, error) {
	return s.inner.Get(key)
}

func (s *blockingSecretStore) Set(key string, value []byte) error {
	if s.onSetHook != nil {
		s.onSetHook()
	}
	return s.inner.Set(key, value)
}

func (s *blockingSecretStore) Delete(key string) error {
	return s.inner.Delete(key)
}

type testProviderOpts struct {
	secrets      crypto.SecretStore
	browser      auth.BrowserLauncher
	callbackPort config.CallbackPort
	clock        func() time.Time
}

func newTestProvider(t *testing.T, handler http.Handler, opts testProviderOpts) (*httptest.Server, *provider.Provider) {
	t.Helper()
	srv := httptest.NewTLSServer(handler)
	t.Cleanup(srv.Close)

	authURL, _ := url.Parse(srv.URL + "/organizations/oauth2/v2.0/authorize")
	tokenURL, _ := url.Parse(srv.URL + "/organizations/oauth2/v2.0/token")
	graphMeURL, _ := url.Parse(srv.URL + "/v1.0/me")

	clientID, err := shared.ParseUUID("00000000-0000-0000-0000-000000000001")
	if err != nil {
		t.Fatalf("ParseUUID: %v", err)
	}
	cfg, err := config.NewClientConfig(clientID, opts.callbackPort, config.Endpoints{
		Authorization: authURL,
		Token:         tokenURL,
		GraphMe:       graphMeURL,
	})
	if err != nil {
		t.Fatalf("NewClientConfig: %v", err)
	}
	authority, err := transport.NewLoopbackAuthorityFromProfileEndpoint(graphMeURL)
	if err != nil {
		t.Fatalf("NewLoopbackAuthorityFromProfileEndpoint: %v", err)
	}
	secrets := opts.secrets
	if secrets == nil {
		secrets = crypto.NewFakeSecretStore()
	}
	p, err := provider.NewWithAuthority(cfg, authority, provider.Dependencies{
		Secrets:         secrets,
		Browser:         opts.browser,
		HTTPClient:      srv.Client(),
		Clock:           opts.clock,
		Sleep:           func(context.Context, time.Duration) error { return nil },
		CallbackTimeout: 5 * time.Second,
	})
	if err != nil {
		t.Fatalf("NewWithAuthority: %v", err)
	}
	t.Cleanup(func() { _ = p.Close() })
	return srv, p
}

func completeCallbackBrowser(code string, capturedURL chan<- *url.URL) auth.BrowserLauncher {
	return funcBrowser{
		open: func(authURL *url.URL) error {
			if capturedURL != nil {
				capturedURL <- authURL
			}
			cbURL, err := url.Parse(authURL.Query().Get("redirect_uri"))
			if err != nil {
				return err
			}
			q := url.Values{
				"code":  {code},
				"state": {authURL.Query().Get("state")},
			}
			cbURL.RawQuery = q.Encode()
			go func() {
				if resp, err := http.Get(cbURL.String()); err == nil {
					_ = resp.Body.Close()
				}
			}()
			return nil
		},
	}
}

func connectTestAccount(t *testing.T, p *provider.Provider) appaccount.ConnectedAccount {
	t.Helper()
	acc, err := p.ConnectAccount(context.Background(), appaccount.Microsoft365ConnectionRequest(), nil)
	if err != nil {
		t.Fatalf("ConnectAccount: %v", err)
	}
	return acc
}

func TestProvider_ConnectPKCEProfileStorageAndSignOut(t *testing.T) {
	t.Parallel()

	var mu sync.Mutex
	var lastChallenge string
	var folderHits atomic.Int32

	secrets := crypto.NewFakeSecretStore()
	authURLs := make(chan *url.URL, 1)

	_, p := newTestProvider(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch {
		case r.Method == http.MethodPost && r.URL.Path == "/organizations/oauth2/v2.0/token":
			_ = r.ParseForm()
			mu.Lock()
			wantChallenge := lastChallenge
			mu.Unlock()
			sum := sha256.Sum256([]byte(r.Form.Get("code_verifier")))
			if got := base64.RawURLEncoding.EncodeToString(sum[:]); got != wantChallenge {
				t.Errorf("PKCE mismatch: got %q, want %q", got, wantChallenge)
				w.WriteHeader(http.StatusBadRequest)
				return
			}
			w.Header().Set("Content-Type", "application/json")
			_, _ = w.Write([]byte(`{"token_type":"Bearer","expires_in":3600,"access_token":"access-1","refresh_token":"refresh-1","scope":"Calendars.ReadWrite Mail.ReadWrite Mail.Send MailboxSettings.Read User.Read offline_access"}`))
		case r.Method == http.MethodGet && r.URL.Path == "/v1.0/me":
			if r.Header.Get("Authorization") != "Bearer access-1" {
				w.WriteHeader(http.StatusUnauthorized)
				return
			}
			w.Header().Set("Content-Type", "application/json")
			_, _ = w.Write([]byte(`{"id":"account-123","displayName":"Ada Example","mail":"ada@example.test","userPrincipalName":"ada@tenant.example.test"}`))
		case r.Method == http.MethodGet && r.URL.Path == "/v1.0/me/mailFolders":
			folderHits.Add(1)
			w.Header().Set("Content-Type", "application/json")
			_, _ = w.Write([]byte(`{"value":[]}`))
		default:
			w.WriteHeader(http.StatusNotFound)
		}
	}), testProviderOpts{
		secrets: secrets,
		browser: funcBrowser{open: func(u *url.URL) error {
			mu.Lock()
			lastChallenge = u.Query().Get("code_challenge")
			mu.Unlock()
			return completeCallbackBrowser("auth-code-1", authURLs).Open(u)
		}},
	})

	connected := connectTestAccount(t, p)
	authURL := <-authURLs
	q := authURL.Query()
	if q.Get("response_type") != "code" || q.Get("code_challenge_method") != "S256" || q.Get("nonce") != "" {
		t.Fatalf("unexpected authorize params: %v", q)
	}
	if connected.ProviderKind != appaccount.ProviderMicrosoftGraph {
		t.Fatalf("ProviderKind = %v, want MicrosoftGraph", connected.ProviderKind)
	}
	if connected.Profile.ID().Value() != "account-123" || connected.Profile.Label() != "Ada Example" {
		t.Fatalf("unexpected profile: %v", connected.Profile)
	}
	if !connected.Profile.Capabilities().CanReviewWritePermission() {
		t.Fatal("expected WritePermissionReview enabled")
	}

	// Verify saved credential is verified v2 and ListFolders uses active token.
	savedID, found, err := p.SavedCredentialAccountID(context.Background())
	if err != nil || !found || savedID.Value() != "account-123" {
		t.Fatalf("SavedCredentialAccountID = (%v, %t, %v), want account-123", savedID, found, err)
	}
	folders, err := p.ListFolders(context.Background(), savedID)
	if err != nil || len(folders) != 0 || folderHits.Load() != 1 {
		t.Fatalf("ListFolders = (%v, %v), hits=%d", folders, err, folderHits.Load())
	}

	// Second connect while active is refused.
	if _, err := p.ConnectAccount(context.Background(), appaccount.Microsoft365ConnectionRequest(), nil); !errors.Is(err, appaccount.ErrAccountAlreadyConnected) {
		t.Fatalf("second ConnectAccount err = %v, want ErrAccountAlreadyConnected", err)
	}

	// Failed SecretStore delete keeps active session intact for retry.
	secrets.SetDeleteError(errors.New("keyring busy"))
	if err := p.SignOut(context.Background()); !errors.Is(err, appshared.ErrCredentialStoreUnavailable) {
		t.Fatalf("SignOut on delete error = %v, want ErrCredentialStoreUnavailable", err)
	}
	if _, err := p.ListFolders(context.Background(), savedID); err != nil {
		t.Fatalf("session lost after failed SignOut delete: %v", err)
	}

	// Retry SignOut succeeds and clears credential + session.
	secrets.SetDeleteError(nil)
	if err := p.SignOut(context.Background()); err != nil {
		t.Fatalf("SignOut retry err = %v", err)
	}
	if _, found, err := p.SavedCredentialAccountID(context.Background()); err != nil || found {
		t.Fatalf("SavedCredentialAccountID after SignOut = (%t, %v), want (false, nil)", found, err)
	}
	if _, err := p.ListFolders(context.Background(), savedID); !errors.Is(err, appshared.ErrSignInRequired) {
		t.Fatalf("ListFolders after SignOut err = %v, want ErrSignInRequired", err)
	}
}

func TestProvider_ConnectValidationAndCancellation(t *testing.T) {
	t.Parallel()

	t.Run("rejects EWS connection request and DiscoverExchangeEwsEndpoint", func(t *testing.T) {
		t.Parallel()

		p, err := provider.NewUnconfigured(provider.Dependencies{Secrets: crypto.NewFakeSecretStore()})
		if err != nil {
			t.Fatalf("NewUnconfigured: %v", err)
		}
		defer func() { _ = p.Close() }()

		settings, err := appaccount.NewExchangeEwsAccountSettings(
			"https://mail.example.test/EWS/Exchange.asmx",
			"user@example.test",
			"",
			appaccount.EwsAuthBearer,
		)
		if err != nil {
			t.Fatalf("NewExchangeEwsAccountSettings: %v", err)
		}
		input, err := appaccount.NewExchangeEwsConnectionInput(settings, "")
		if err != nil {
			t.Fatalf("NewExchangeEwsConnectionInput: %v", err)
		}
		if _, err := p.ConnectAccount(context.Background(), appaccount.ExchangeEwsConnectionRequest(input), nil); !errors.Is(err, appshared.ErrUnsupportedOperation) {
			t.Fatalf("ConnectAccount(EWS) err = %v, want ErrUnsupportedOperation", err)
		}
		if _, err := p.DiscoverExchangeEwsEndpoint(context.Background(), appaccount.StartEwsDiscovery("user@example.test")); !errors.Is(err, appshared.ErrUnsupportedOperation) {
			t.Fatalf("DiscoverExchangeEwsEndpoint err = %v, want ErrUnsupportedOperation", err)
		}
	})

	t.Run("cancelling before commit releases fixed loopback port and keeps existing credential", func(t *testing.T) {
		t.Parallel()

		probe, err := net.Listen("tcp4", "127.0.0.1:0")
		if err != nil {
			t.Fatalf("net.Listen: %v", err)
		}
		portNum := uint16(probe.Addr().(*net.TCPAddr).Port)
		_ = probe.Close()
		fixedPort, err := config.FixedCallbackPort(portNum)
		if err != nil {
			t.Fatalf("FixedCallbackPort: %v", err)
		}

		secrets := crypto.NewFakeSecretStore()
		credStore, _ := auth.NewCredentialStore(secrets, "")
		existingID, _ := shared.NewAccountID("account-existing")
		existingRT, _ := auth.NewRefreshToken("existing-refresh")
		if err := credStore.Save(auth.VerifiedIdentity(existingID), existingRT); err != nil {
			t.Fatalf("seed credential: %v", err)
		}

		opened := make(chan struct{})
		_, p := newTestProvider(t, http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
			w.WriteHeader(http.StatusInternalServerError)
		}), testProviderOpts{
			secrets:      secrets,
			callbackPort: fixedPort,
			browser: funcBrowser{open: func(*url.URL) error {
				close(opened)
				return nil
			}},
		})

		cancellation := appaccount.NewOperationCancellation()
		errCh := make(chan error, 1)
		go func() {
			_, connErr := p.ConnectAccount(context.Background(), appaccount.Microsoft365ConnectionRequest(), cancellation)
			errCh <- connErr
		}()

		<-opened
		cancellation.Cancel()

		if err := <-errCh; !errors.Is(err, appaccount.ErrSignInCancelled) {
			t.Fatalf("cancelled ConnectAccount err = %v, want ErrSignInCancelled", err)
		}

		rebind, err := net.Listen("tcp4", net.JoinHostPort("127.0.0.1", strconv.Itoa(int(portNum))))
		if err != nil {
			t.Fatalf("fixed loopback port not released: %v", err)
		}
		_ = rebind.Close()

		loaded, ok, err := credStore.Load()
		if err != nil || !ok || !loaded.Token().Equal(existingRT) {
			t.Fatalf("existing credential altered after cancelled connect")
		}
	})

	t.Run("cancelling after BeginCredentialCommit lets commit finish", func(t *testing.T) {
		t.Parallel()

		innerSecrets := crypto.NewFakeSecretStore()
		saveStarted := make(chan struct{})
		releaseSave := make(chan struct{})
		blockingSecrets := &blockingSecretStore{
			inner: innerSecrets,
			onSetHook: func() {
				close(saveStarted)
				<-releaseSave
			},
		}

		_, p := newTestProvider(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			w.Header().Set("Content-Type", "application/json")
			if r.URL.Path == "/organizations/oauth2/v2.0/token" {
				_, _ = w.Write([]byte(`{"token_type":"Bearer","expires_in":3600,"access_token":"access-commit","refresh_token":"refresh-commit"}`))
				return
			}
			_, _ = w.Write([]byte(`{"id":"account-commit","displayName":"Commit User"}`))
		}), testProviderOpts{
			secrets: blockingSecrets,
			browser: completeCallbackBrowser("code-commit", nil),
		})

		cancellation := appaccount.NewOperationCancellation()
		resCh := make(chan appaccount.ConnectedAccount, 1)
		errCh := make(chan error, 1)
		go func() {
			acc, err := p.ConnectAccount(context.Background(), appaccount.Microsoft365ConnectionRequest(), cancellation)
			resCh <- acc
			errCh <- err
		}()

		<-saveStarted
		cancellation.Cancel()
		close(releaseSave)

		if err := <-errCh; err != nil {
			t.Fatalf("ConnectAccount err = %v, want nil when commit started first", err)
		}
		if acc := <-resCh; acc.Profile.ID().Value() != "account-commit" {
			t.Fatalf("connected ID = %q, want account-commit", acc.Profile.ID().Value())
		}
	})

	t.Run("rejects forged callback state, access_denied, and token endpoint redirect", func(t *testing.T) {
		t.Parallel()

		var tokenHits atomic.Int32
		redirectTarget := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
			tokenHits.Add(1)
			w.WriteHeader(http.StatusOK)
		}))
		defer redirectTarget.Close()

		// Forged callback state.
		_, pState := newTestProvider(t, http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
			tokenHits.Add(1)
			w.WriteHeader(http.StatusOK)
		}), testProviderOpts{
			browser: funcBrowser{open: func(u *url.URL) error {
				cb := u.Query().Get("redirect_uri") + "?code=c1&state=forged"
				go func() {
					if resp, err := http.Get(cb); err == nil {
						_ = resp.Body.Close()
					}
				}()
				return nil
			}},
		})
		if _, err := pState.ConnectAccount(context.Background(), appaccount.Microsoft365ConnectionRequest(), nil); !errors.Is(err, appaccount.ErrSignInFailed) {
			t.Fatalf("forged state err = %v, want ErrSignInFailed", err)
		}

		// Denied consent.
		_, pDenied := newTestProvider(t, http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
			tokenHits.Add(1)
			w.WriteHeader(http.StatusOK)
		}), testProviderOpts{
			browser: funcBrowser{open: func(u *url.URL) error {
				cb := u.Query().Get("redirect_uri") + "?error=access_denied&state=" + url.QueryEscape(u.Query().Get("state"))
				go func() {
					if resp, err := http.Get(cb); err == nil {
						_ = resp.Body.Close()
					}
				}()
				return nil
			}},
		})
		if _, err := pDenied.ConnectAccount(context.Background(), appaccount.Microsoft365ConnectionRequest(), nil); !errors.Is(err, appshared.ErrAccessDenied) {
			t.Fatalf("access_denied err = %v, want ErrAccessDenied", err)
		}

		// Token endpoint redirect never followed.
		_, pRedir := newTestProvider(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			http.Redirect(w, r, redirectTarget.URL+"/steal", http.StatusFound)
		}), testProviderOpts{
			browser: completeCallbackBrowser("code-redir", nil),
		})
		if _, err := pRedir.ConnectAccount(context.Background(), appaccount.Microsoft365ConnectionRequest(), nil); !errors.Is(err, appshared.ErrServiceUnavailable) {
			t.Fatalf("token redirect err = %v, want ErrServiceUnavailable", err)
		}
		if tokenHits.Load() != 0 {
			t.Fatalf("unexpected token/redirect hits: %d", tokenHits.Load())
		}
	})
}

func TestProvider_RestoreADR0041AndReauthorize(t *testing.T) {
	t.Parallel()

	t.Run("restore persists pending rotated refresh before /me and blocks mismatch across restart", func(t *testing.T) {
		t.Parallel()

		secrets := crypto.NewFakeSecretStore()
		credStore, _ := auth.NewCredentialStore(secrets, "")
		expectedID, _ := shared.NewAccountID("account-expected")
		initialRT, _ := auth.NewRefreshToken("refresh-v1")
		if err := credStore.Save(auth.VerifiedIdentity(expectedID), initialRT); err != nil {
			t.Fatalf("seed credential: %v", err)
		}

		var meUser atomic.Value
		meUser.Store("account-wrong")

		srv, p1 := newTestProvider(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			w.Header().Set("Content-Type", "application/json")
			switch r.URL.Path {
			case "/organizations/oauth2/v2.0/token":
				_ = r.ParseForm()
				_, _ = w.Write([]byte(`{"token_type":"Bearer","expires_in":3600,"access_token":"access-r","refresh_token":"refresh-v2"}`))
			case "/v1.0/me":
				id := meUser.Load().(string)
				_, _ = w.Write([]byte(`{"id":"` + id + `","displayName":"Restored User"}`))
			default:
				w.WriteHeader(http.StatusNotFound)
			}
		}), testProviderOpts{secrets: secrets})

		if _, _, err := p1.RestoreAccount(context.Background()); !errors.Is(err, appshared.ErrAccountMismatch) {
			t.Fatalf("RestoreAccount mismatch err = %v, want ErrAccountMismatch", err)
		}

		// Simulate fresh process with same SecretStore.
		tokenURL, _ := url.Parse(srv.URL + "/organizations/oauth2/v2.0/token")
		authURL, _ := url.Parse(srv.URL + "/organizations/oauth2/v2.0/authorize")
		meURL, _ := url.Parse(srv.URL + "/v1.0/me")
		clientID, _ := shared.ParseUUID("00000000-0000-0000-0000-000000000001")
		cfg, _ := config.NewClientConfig(clientID, config.EphemeralCallbackPort(), config.Endpoints{
			Authorization: authURL, Token: tokenURL, GraphMe: meURL,
		})
		authority, _ := transport.NewLoopbackAuthorityFromProfileEndpoint(meURL)
		p2, _ := provider.NewWithAuthority(cfg, authority, provider.Dependencies{
			Secrets:    secrets,
			HTTPClient: srv.Client(),
		})
		defer func() { _ = p2.Close() }()

		if _, found, err := p2.SavedCredentialAccountID(context.Background()); err != nil || found {
			t.Fatalf("unverified credential exposed ID: found=%t err=%v", found, err)
		}
		if err := p2.SignOut(context.Background()); !errors.Is(err, appaccount.ErrSavedAccountIdentityUnavailable) {
			t.Fatalf("SignOut on pending credential err = %v, want ErrSavedAccountIdentityUnavailable", err)
		}

		// Now /me confirms expectedID and restore succeeds.
		meUser.Store("account-expected")
		restored, found, err := p2.RestoreAccount(context.Background())
		if err != nil || !found || restored.Profile.ID() != expectedID {
			t.Fatalf("second RestoreAccount = (%v, %t, %v)", restored, found, err)
		}
		id, ok, err := p2.SavedCredentialAccountID(context.Background())
		if err != nil || !ok || id != expectedID {
			t.Fatalf("SavedCredentialAccountID after verified restore = (%v, %t, %v)", id, ok, err)
		}
	})

	t.Run("unconfigured provider restores cleanly when no credential exists and fails when one does", func(t *testing.T) {
		t.Parallel()

		secrets := crypto.NewFakeSecretStore()
		unconfigured, err := provider.NewUnconfigured(provider.Dependencies{Secrets: secrets})
		if err != nil {
			t.Fatalf("NewUnconfigured: %v", err)
		}
		defer func() { _ = unconfigured.Close() }()

		if _, found, err := unconfigured.RestoreAccount(context.Background()); err != nil || found {
			t.Fatalf("RestoreAccount(empty) = (%t, %v), want (false, nil)", found, err)
		}

		credStore, _ := auth.NewCredentialStore(secrets, "")
		id, _ := shared.NewAccountID("account-1")
		rt, _ := auth.NewRefreshToken("refresh-1")
		_ = credStore.Save(auth.VerifiedIdentity(id), rt)

		if _, _, err := unconfigured.RestoreAccount(context.Background()); !errors.Is(err, appshared.ErrServiceUnavailable) {
			t.Fatalf("RestoreAccount(unconfigured with cred) err = %v, want ErrServiceUnavailable", err)
		}
		gotID, found, err := unconfigured.SavedCredentialAccountID(context.Background())
		if err != nil || !found || gotID != id {
			t.Fatalf("SavedCredentialAccountID = (%v, %t, %v)", gotID, found, err)
		}
		if err := unconfigured.SignOut(context.Background()); err != nil {
			t.Fatalf("SignOut on unconfigured provider err = %v", err)
		}
	})

	t.Run("expired refresh token on restore returns ErrSignInExpired", func(t *testing.T) {
		t.Parallel()

		secrets := crypto.NewFakeSecretStore()
		credStore, _ := auth.NewCredentialStore(secrets, "")
		id, _ := shared.NewAccountID("account-exp")
		rt, _ := auth.NewRefreshToken("refresh-expired")
		_ = credStore.Save(auth.VerifiedIdentity(id), rt)

		_, p := newTestProvider(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			w.WriteHeader(http.StatusBadRequest)
			_, _ = w.Write([]byte(`{"error":"invalid_grant"}`))
		}), testProviderOpts{secrets: secrets})

		if _, _, err := p.RestoreAccount(context.Background()); !errors.Is(err, appaccount.ErrSignInExpired) {
			t.Fatalf("RestoreAccount(invalid_grant) err = %v, want ErrSignInExpired", err)
		}
	})

	t.Run("reauthorize preserves full scopes and rejects wrong account without losing credential", func(t *testing.T) {
		t.Parallel()

		secrets := crypto.NewFakeSecretStore()
		var meAccount atomic.Value
		meAccount.Store("account-primary")
		var scopesSeen []string
		var tokenNum atomic.Int32

		_, p := newTestProvider(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			w.Header().Set("Content-Type", "application/json")
			switch r.URL.Path {
			case "/organizations/oauth2/v2.0/token":
				n := tokenNum.Add(1)
				_, _ = w.Write([]byte(`{"token_type":"Bearer","expires_in":3600,"access_token":"access-` + strconv.Itoa(int(n)) + `","refresh_token":"refresh-` + strconv.Itoa(int(n)) + `"}`))
			case "/v1.0/me":
				_, _ = w.Write([]byte(`{"id":"` + meAccount.Load().(string) + `","displayName":"Primary User"}`))
			default:
				w.WriteHeader(http.StatusNotFound)
			}
		}), testProviderOpts{
			secrets: secrets,
			browser: funcBrowser{open: func(u *url.URL) error {
				scopesSeen = append(scopesSeen, u.Query().Get("scope"))
				return completeCallbackBrowser("code-ok", nil).Open(u)
			}},
		})

		acc := connectTestAccount(t, p)

		// Reauthorize returning another account fails with ErrAccountMismatch and keeps refresh-1.
		meAccount.Store("account-intruder")
		if _, err := p.ReauthorizeAccount(context.Background(), acc.Profile.ID(), appaccount.PermissionSendMail, nil); !errors.Is(err, appshared.ErrAccountMismatch) {
			t.Fatalf("ReauthorizeAccount mismatch err = %v, want ErrAccountMismatch", err)
		}
		credStore, _ := auth.NewCredentialStore(secrets, "")
		saved, ok, _ := credStore.Load()
		wantRT1, _ := auth.NewRefreshToken("refresh-1")
		if !ok || !saved.Token().Equal(wantRT1) {
			t.Fatal("mismatched reauthorization overwrote saved refresh token")
		}

		// Reauthorize for same account succeeds with Mail.Send scope and rotates refresh token.
		meAccount.Store("account-primary")
		reauthed, err := p.ReauthorizeAccount(context.Background(), acc.Profile.ID(), appaccount.PermissionSendMail, nil)
		if err != nil || reauthed.Profile.ID() != acc.Profile.ID() {
			t.Fatalf("ReauthorizeAccount err = %v", err)
		}
		const wantFullScope = "Calendars.ReadWrite Contacts.Read Mail.ReadWrite Mail.Send MailboxSettings.Read User.Read offline_access"
		if len(scopesSeen) < 3 || scopesSeen[0] != wantFullScope || scopesSeen[2] != wantFullScope {
			t.Fatalf("expected full mail & calendar scopes on initial connect and reauthorization, got %v", scopesSeen)
		}
		saved2, ok, _ := credStore.Load()
		wantRT3, _ := auth.NewRefreshToken("refresh-3")
		if !ok || !saved2.Token().Equal(wantRT3) {
			t.Fatal("successful reauthorization did not persist rotated refresh token")
		}
		if mailCaps, err := p.MailCapabilities(context.Background(), acc.Profile.ID()); err != nil ||
			!mailCaps.Supports(domainaccount.MailActionSend) ||
			len(wire.GraphMailActions()) == 0 {
			t.Fatalf("unexpected MailCapabilities: %v, err=%v", mailCaps, err)
		}
	})
}
