package provider_test

import (
	"context"
	"crypto/tls"
	"crypto/x509"
	"errors"
	"io"
	"log"
	"net"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"sync"
	"testing"

	appaccount "einfach-mail/internal/application/account"
	appshared "einfach-mail/internal/application/shared"
	domainaccount "einfach-mail/internal/domain/account"
	"einfach-mail/internal/persistence/crypto"
	ewsauth "einfach-mail/internal/providers/ews/auth"
	"einfach-mail/internal/providers/ews/auth/ntlmtest"
	"einfach-mail/internal/providers/ews/autodiscover"
	"einfach-mail/internal/providers/ews/provider"
	"einfach-mail/internal/providers/ews/transport"
	"einfach-mail/internal/providers/ews/wire"
)

func TestAccount_ConnectRestoreSignOutAndEPA(t *testing.T) {
	t.Parallel()
	var srv *syntheticEWS
	srv = newSyntheticEWS(t, profile2013SP1, true, defaultBootstrapHandler(&srv))

	prov, settingsStore, secretStore, accountID := connectSyntheticProvider(t, srv, appaccount.EwsAuthAutomatic)
	if !strings.HasPrefix(accountID.Value(), "ews:") {
		t.Fatalf("accountID = %q", accountID.Value())
	}
	if srv.ntlm.Handshakes.Load() == 0 || srv.ntlm.Rejected401.Load() != 0 {
		t.Fatalf("handshakes=%d rejected401=%d", srv.ntlm.Handshakes.Load(), srv.ntlm.Rejected401.Load())
	}
	if _, err := secretStore.Get("ews-password:" + accountID.Value()); err != nil {
		t.Fatalf("per-account secret missing: %v", err)
	}

	seen := srv.recorded()
	if seen[0].Version != "Exchange2007_SP1" || seen[1].Version != "Exchange2013_SP1" {
		t.Fatalf("version negotiation = %+v", seen)
	}

	savedID, found, err := prov.SavedCredentialAccountID(t.Context())
	if err != nil || !found || savedID != accountID {
		t.Fatalf("SavedCredentialAccountID = %v, %v, %v", savedID, found, err)
	}

	// ReauthorizeAccount is unsupported for EWS.
	if _, err := prov.ReauthorizeAccount(t.Context(), accountID, appaccount.PermissionCurrent, nil); !errors.Is(err, appshared.ErrUnsupportedOperation) {
		t.Fatalf("ReauthorizeAccount err = %v", err)
	}

	// Restore in a fresh provider using persisted settings & per-account secret.
	prov2, err := provider.NewProvider(provider.Config{
		Settings:  settingsStore,
		Secrets:   secretStore,
		TLSConfig: srv.tlsConfig(),
	})
	if err != nil {
		t.Fatal(err)
	}
	defer prov2.Close()

	restored, ok, err := prov2.RestoreAccount(t.Context())
	if err != nil || !ok || restored.Profile.ID() != accountID {
		t.Fatalf("RestoreAccount = %v, %v, %v", restored, ok, err)
	}
	if restored.ProviderKind != appaccount.ProviderExchangeEws {
		t.Fatalf("ProviderKind = %v", restored.ProviderKind)
	}

	// SignOut rollback when SecretStore.Delete fails.
	secretStore.SetDeleteError(errors.New("keyring locked"))
	if err := prov2.SignOut(t.Context()); !errors.Is(err, appshared.ErrCredentialStoreUnavailable) {
		t.Fatalf("SignOut delete failure err = %v", err)
	}
	if _, stillHas, _ := settingsStore.LoadEwsSettings(t.Context()); !stillHas {
		t.Fatal("settings were not rolled back on secret delete failure")
	}

	secretStore.SetDeleteError(nil)
	if err := prov2.SignOut(t.Context()); err != nil {
		t.Fatalf("SignOut err = %v", err)
	}
	if _, found, err := prov2.SavedCredentialAccountID(t.Context()); err != nil || found {
		t.Fatalf("after SignOut SavedCredentialAccountID = %v, %v", found, err)
	}
	if _, ok, err := prov2.RestoreAccount(t.Context()); err != nil || ok {
		t.Fatalf("after SignOut RestoreAccount = %v, %v", ok, err)
	}
}

func TestAccount_ConnectCancellationBeforeCommit(t *testing.T) {
	t.Parallel()
	var srv *syntheticEWS
	srv = newSyntheticEWS(t, profile2016, false, defaultBootstrapHandler(&srv))

	settingsStore := &memSettingsStore{}
	secretStore := crypto.NewFakeSecretStore()
	prov, err := provider.NewProvider(provider.Config{
		Settings:  settingsStore,
		Secrets:   secretStore,
		TLSConfig: srv.tlsConfig(),
	})
	if err != nil {
		t.Fatal(err)
	}
	defer prov.Close()

	settings, _ := appaccount.NewExchangeEwsAccountSettings(
		srv.endpointURL(), "alice@example.test", `EXAMPLE\alice`, appaccount.EwsAuthBasic,
	)
	input, _ := appaccount.NewExchangeEwsConnectionInput(settings, "synthetic-password")

	cancel := appaccount.NewOperationCancellation()
	cancel.Cancel()

	_, err = prov.ConnectAccount(t.Context(), appaccount.ExchangeEwsConnectionRequest(input), cancel)
	if !errors.Is(err, appaccount.ErrSignInCancelled) {
		t.Fatalf("ConnectAccount cancelled err = %v", err)
	}
	if _, has, _ := settingsStore.LoadEwsSettings(t.Context()); has {
		t.Fatal("cancelled connect must not persist settings")
	}
}

type fakeTokenSource struct {
	mu      sync.Mutex
	token   string
	refresh string
	calls   int
}

func (f *fakeTokenSource) Token(context.Context) (string, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.token, nil
}

func (f *fakeTokenSource) Refresh(context.Context) (string, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.calls++
	f.token = f.refresh
	return f.token, nil
}

func TestAccount_BearerRefreshOn401(t *testing.T) {
	t.Parallel()
	var srv *syntheticEWS
	baseHandler := defaultBootstrapHandler(&srv)

	ts := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("Authorization") != "Bearer fresh-token" {
			w.Header().Set("WWW-Authenticate", `Bearer error="invalid_token"`)
			w.WriteHeader(http.StatusUnauthorized)
			return
		}
		raw, _ := io.ReadAll(r.Body)
		action := strings.TrimPrefix(r.Header.Get("SOAPAction"), wire.NSMessages+"/")
		status, body := baseHandler(action, extractRequestVersion(string(raw)), string(raw))
		w.Header().Set("Content-Type", "text/xml; charset=utf-8")
		w.WriteHeader(status)
		_, _ = io.WriteString(w, body)
	}))
	defer ts.Close()

	srv = &syntheticEWS{profile: profile2016, tlsSrv: ts}
	tokens := &fakeTokenSource{token: "stale-token", refresh: "fresh-token"}
	settingsStore := &memSettingsStore{}
	secretStore := crypto.NewFakeSecretStore()

	prov, err := provider.NewProvider(provider.Config{
		Settings:  settingsStore,
		Secrets:   secretStore,
		TLSConfig: srv.tlsConfig(),
		NewBearerSource: func(context.Context, appaccount.ExchangeEwsAccountSettings, []byte) (ewsauth.TokenSource, error) {
			return tokens, nil
		},
	})
	if err != nil {
		t.Fatal(err)
	}
	defer prov.Close()

	settings, _ := appaccount.NewExchangeEwsAccountSettings(
		srv.endpointURL(), "alice@example.test", "", appaccount.EwsAuthBearer,
	)
	input, _ := appaccount.NewExchangeEwsConnectionInput(settings, "")
	acct, err := prov.ConnectAccount(t.Context(), appaccount.ExchangeEwsConnectionRequest(input), nil)
	if err != nil {
		t.Fatalf("Bearer ConnectAccount err = %v", err)
	}
	if tokens.calls != 1 {
		t.Fatalf("expected 1 bearer refresh on 401, got %d", tokens.calls)
	}
	if acct.Profile.Capabilities().CanReviewWritePermission() {
		t.Fatal("EWS capabilities must not advertise Graph WritePermissionReview")
	}
}

func TestCapabilities_PerOperationVersionGating(t *testing.T) {
	t.Parallel()
	profiles := []serverProfile{profile2010RTM, profile2010SP1, profile2013RTM, profile2013SP1, profile2016}
	for _, prof := range profiles {
		t.Run(prof.name, func(t *testing.T) {
			t.Parallel()
			var srv *syntheticEWS
			srv = newSyntheticEWS(t, prof, false, defaultBootstrapHandler(&srv))
			prov, _, _, accountID := connectSyntheticProvider(t, srv, appaccount.EwsAuthBasic)

			mailCaps, err := prov.MailCapabilities(t.Context(), accountID)
			if err != nil {
				t.Fatal(err)
			}
			for action := domainaccount.MailActionSetReadState; action <= domainaccount.MailActionMoveFolder; action++ {
				if !mailCaps.Supports(action) {
					t.Errorf("%s: expected MailAction %v supported", prof.name, action)
				}
			}
			calCaps, err := prov.CalendarCapabilities(t.Context())
			if err != nil {
				t.Fatal(err)
			}
			for action := domainaccount.CalendarActionViewEvents; action <= domainaccount.CalendarActionDeleteEvent; action++ {
				if !calCaps.Supports(action) {
					t.Errorf("%s: expected CalendarAction %v supported", prof.name, action)
				}
			}

			support, err := prov.OperationSupport(t.Context())
			if err != nil {
				t.Fatal(err)
			}
			if support.Version != prof.negotiated {
				t.Fatalf("support.Version = %v, want %v", support.Version, prof.negotiated)
			}
			if support.NativeMarkAsJunk != (prof.negotiated >= wire.Exchange2013) {
				t.Errorf("NativeMarkAsJunk = %v", support.NativeMarkAsJunk)
			}
			if support.UpdateSuppressReadReceipts != (prof.negotiated >= wire.Exchange2013SP1) {
				t.Errorf("UpdateSuppressReadReceipts = %v", support.UpdateSuppressReadReceipts)
			}
			if support.ReturnNewItemIDs != (prof.negotiated >= wire.Exchange2010SP1) {
				t.Errorf("ReturnNewItemIDs = %v", support.ReturnNewItemIDs)
			}
		})
	}
}

type stubSRVResolver []*net.SRV

func (r stubSRVResolver) LookupSRV(_ context.Context, service, proto, name string) (string, []*net.SRV, error) {
	if service != "autodiscover" || proto != "tcp" || len(r) == 0 {
		return "", nil, &net.DNSError{Err: "no such host", Name: name, IsNotFound: true}
	}
	return "_autodiscover._tcp." + name + ".", r, nil
}

func TestAutodiscover_OriginConfirmationAndRedirectSafety(t *testing.T) {
	t.Parallel()
	poxSettings := func(ewsURL string) string {
		return `<?xml version="1.0" encoding="utf-8"?>` +
			`<Autodiscover xmlns="http://schemas.microsoft.com/exchange/autodiscover/responseschema/2006">` +
			`<Response xmlns="http://schemas.microsoft.com/exchange/autodiscover/outlook/responseschema/2006a">` +
			`<Account><Action>settings</Action><Protocol><Type>EXPR</Type><EwsUrl>` + ewsURL + `</EwsUrl></Protocol></Account>` +
			`</Response></Autodiscover>`
	}

	var mu sync.Mutex
	httpsHandlers := map[string]http.HandlerFunc{}
	httpHandlers := map[string]http.HandlerFunc{}
	var srvRecords []*net.SRV

	tlsSrv := httptest.NewUnstartedServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		mu.Lock()
		h := httpsHandlers[r.Host]
		mu.Unlock()
		if h == nil {
			http.NotFound(w, r)
			return
		}
		h(w, r)
	}))
	tlsSrv.Config.ErrorLog = log.New(io.Discard, "", 0)
	tlsSrv.StartTLS()
	defer tlsSrv.Close()

	plainSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		mu.Lock()
		h := httpHandlers[r.Host]
		mu.Unlock()
		if h == nil {
			http.NotFound(w, r)
			return
		}
		h(w, r)
	}))
	defer plainSrv.Close()

	pool := x509.NewCertPool()
	pool.AddCert(tlsSrv.Certificate())

	dialTarget := func(server *httptest.Server, routes map[string]http.HandlerFunc) func(context.Context, string, string) (net.Conn, error) {
		return func(ctx context.Context, network, addr string) (net.Conn, error) {
			host, port, _ := net.SplitHostPort(addr)
			if port != "443" && port != "80" {
				host = addr
			}
			mu.Lock()
			_, ok := routes[host]
			mu.Unlock()
			if !ok {
				return nil, &net.DNSError{Err: "nxdomain", Name: host, IsNotFound: true}
			}
			var d net.Dialer
			return d.DialContext(ctx, network, server.Listener.Addr().String())
		}
	}

	tlsTransport := &http.Transport{
		DialContext:     dialTarget(tlsSrv, httpsHandlers),
		TLSClientConfig: &tls.Config{RootCAs: pool, ServerName: "example.com", MinVersion: tls.VersionTLS12},
	}
	tlsClient := &http.Client{
		Transport:     tlsTransport,
		CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse },
	}
	plainClient := &http.Client{
		Transport:     &http.Transport{DialContext: dialTarget(plainSrv, httpHandlers)},
		CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse },
	}

	newAutoProvider := func() *provider.Provider {
		p, err := provider.NewProvider(provider.Config{
			Settings:          &memSettingsStore{},
			Secrets:           crypto.NewFakeSecretStore(),
			DiscoveryResolver: stubSRVResolver(srvRecords),
			DiscoveryHTTP:     plainClient,
			DiscoveryPoster: func(endpoint *url.URL) (autodiscover.Poster, error) {
				return &clientPoster{client: tlsClient}, nil
			},
		})
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(p.Close)
		return p
	}

	// Case 1: Direct domain HTTPS succeeds without confirmation.
	mu.Lock()
	httpsHandlers["autodiscover.example.test"] = func(w http.ResponseWriter, r *http.Request) {
		_, _ = io.WriteString(w, poxSettings("https://mail.example.test/EWS/Exchange.asmx"))
	}
	mu.Unlock()
	p1 := newAutoProvider()
	res, err := p1.DiscoverExchangeEwsEndpoint(t.Context(), appaccount.StartEwsDiscovery("alice@example.test"))
	if err != nil || res.Kind != appaccount.DiscoveryEndpoint || res.Endpoint != "https://mail.example.test/EWS/Exchange.asmx" {
		t.Fatalf("direct discovery = %+v, %v", res, err)
	}

	// Case 2: Unauthenticated HTTP Step 3 redirect with query string requires confirmation,
	// then ContinueEwsDiscovery completes; CancelEwsDiscovery cancels cleanly.
	mu.Lock()
	delete(httpsHandlers, "autodiscover.example.test")
	httpHandlers["autodiscover.example.test"] = func(w http.ResponseWriter, r *http.Request) {
		http.Redirect(w, r, "https://hosting.partner.test/autodiscover/autodiscover.xml?tenant=contoso", http.StatusFound)
	}
	httpsHandlers["hosting.partner.test"] = func(w http.ResponseWriter, r *http.Request) {
		if r.URL.RawQuery != "tenant=contoso" {
			http.Error(w, "lost query string", http.StatusBadRequest)
			return
		}
		_, _ = io.WriteString(w, poxSettings("https://ews.partner.test/EWS/Exchange.asmx"))
	}
	mu.Unlock()

	p2 := newAutoProvider()
	paused, err := p2.DiscoverExchangeEwsEndpoint(t.Context(), appaccount.StartEwsDiscovery("alice@example.test"))
	if err != nil || paused.Kind != appaccount.DiscoveryConfirmationRequired {
		t.Fatalf("expected ConfirmationRequired, got %+v, %v", paused, err)
	}
	if paused.Confirmation.Destination() != "https://hosting.partner.test" {
		t.Fatalf("destination = %q", paused.Confirmation.Destination())
	}

	res2, err := p2.DiscoverExchangeEwsEndpoint(t.Context(), appaccount.ContinueEwsDiscovery(paused.Confirmation))
	if err != nil || res2.Kind != appaccount.DiscoveryEndpoint || res2.Endpoint != "https://ews.partner.test/EWS/Exchange.asmx" {
		t.Fatalf("continued discovery = %+v, %v", res2, err)
	}

	// Cancel path.
	pausedCancel, err := p2.DiscoverExchangeEwsEndpoint(t.Context(), appaccount.StartEwsDiscovery("alice@example.test"))
	if err != nil || pausedCancel.Kind != appaccount.DiscoveryConfirmationRequired {
		t.Fatalf("expected ConfirmationRequired before cancel, got %+v, %v", pausedCancel, err)
	}
	cancelled, err := p2.DiscoverExchangeEwsEndpoint(t.Context(), appaccount.CancelEwsDiscovery(pausedCancel.Confirmation))
	if err != nil || cancelled.Kind != appaccount.DiscoveryCancelled {
		t.Fatalf("cancel result = %+v, %v", cancelled, err)
	}

	// Case 3: SRV port 80 uses unauthenticated plain-HTTP redirect (never TLS on port 80).
	mu.Lock()
	delete(httpHandlers, "autodiscover.example.test")
	delete(httpsHandlers, "hosting.partner.test")
	srvRecords = []*net.SRV{{Target: "srv80.partner.test.", Port: 80, Priority: 1, Weight: 10}}
	httpHandlers["srv80.partner.test"] = func(w http.ResponseWriter, r *http.Request) {
		http.Redirect(w, r, "https://srv-ews.partner.test/autodiscover/autodiscover.xml", http.StatusFound)
	}
	httpsHandlers["srv-ews.partner.test"] = func(w http.ResponseWriter, r *http.Request) {
		_, _ = io.WriteString(w, poxSettings("https://mail.srv.partner.test/EWS/Exchange.asmx"))
	}
	mu.Unlock()

	p3 := newAutoProvider()
	srvPaused, err := p3.DiscoverExchangeEwsEndpoint(t.Context(), appaccount.StartEwsDiscovery("alice@example.test"))
	if err != nil || srvPaused.Kind != appaccount.DiscoveryConfirmationRequired {
		t.Fatalf("srv port 80 paused = %+v, %v", srvPaused, err)
	}
	srvRes, err := p3.DiscoverExchangeEwsEndpoint(t.Context(), appaccount.ContinueEwsDiscovery(srvPaused.Confirmation))
	if err != nil || srvRes.Kind != appaccount.DiscoveryEndpoint || srvRes.Endpoint != "https://mail.srv.partner.test/EWS/Exchange.asmx" {
		t.Fatalf("srv port 80 result = %+v, %v", srvRes, err)
	}
}

type clientPoster struct{ client *http.Client }

func (c *clientPoster) Do(ctx context.Context, req transport.Request) (*transport.Response, error) {
	hreq, err := http.NewRequestWithContext(ctx, http.MethodPost, req.URL.String(), strings.NewReader(string(req.Body)))
	if err != nil {
		return nil, err
	}
	hreq.Header.Set("Content-Type", "text/xml; charset=utf-8")
	resp, err := c.client.Do(hreq)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()
	body, err := io.ReadAll(resp.Body)
	if err != nil {
		return nil, err
	}
	return &transport.Response{StatusCode: resp.StatusCode, Header: resp.Header, Body: body}, nil
}

func (*clientPoster) Close() {}

func startChallengeDiscoveryProvider(
	t *testing.T,
	cert *x509.Certificate,
	srv []*net.SRV,
) *provider.Provider {
	t.Helper()
	pool := x509.NewCertPool()
	pool.AddCert(cert)
	prov, err := provider.NewProvider(provider.Config{
		Settings:          &memSettingsStore{},
		Secrets:           crypto.NewFakeSecretStore(),
		TLSConfig:         &tls.Config{RootCAs: pool, MinVersion: tls.VersionTLS12},
		DiscoveryResolver: stubSRVResolver(srv),
	})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(prov.Close)
	return prov
}

func srvForServer(ts *httptest.Server) []*net.SRV {
	addr := ts.Listener.Addr().(*net.TCPAddr)
	return []*net.SRV{{Target: "127.0.0.1.", Port: uint16(addr.Port), Priority: 0, Weight: 100}}
}

func poxSettingsReply(ewsURL string) string {
	return `<?xml version="1.0" encoding="utf-8"?>` +
		`<Autodiscover xmlns="http://schemas.microsoft.com/exchange/autodiscover/responseschema/2006">` +
		`<Response xmlns="http://schemas.microsoft.com/exchange/autodiscover/outlook/responseschema/2006a">` +
		`<Account><Action>settings</Action><Protocol><Type>EXPR</Type><EwsUrl>` + ewsURL + `</EwsUrl></Protocol></Account>` +
		`</Response></Autodiscover>`
}

func TestAutodiscover_ChallengeFirstAuthAndSafety(t *testing.T) {
	t.Parallel()
	const expectedEWS = "https://mail.rwth-test.invalid/EWS/Exchange.asmx"

	t.Run("SRV NTLMv2+EPA via Automatic", func(t *testing.T) {
		t.Parallel()
		var (
			mu          sync.Mutex
			authHeaders []string
		)
		ntlmSrv := &ntlmtest.Server{
			User:     "alice",
			Domain:   "EXAMPLE",
			Password: "synthetic-password",
		}
		ntlmHandler := &ntlmtest.Handler{
			Server:         ntlmSrv,
			FoldChallenges: true,
			Next: http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				_, _ = io.WriteString(w, poxSettingsReply(expectedEWS))
			}),
		}
		ts := httptest.NewUnstartedServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			mu.Lock()
			authHeaders = append(authHeaders, r.Header.Get("Authorization"))
			mu.Unlock()
			ntlmHandler.ServeHTTP(w, r)
		}))
		ts.Config.ConnContext = ntlmHandler.ConnContext
		ts.Config.ErrorLog = log.New(io.Discard, "", 0)
		ts.StartTLS()
		defer ts.Close()

		hostPort := strings.TrimPrefix(ts.URL, "https://")
		ntlmSrv.SPN = "HTTP/" + strings.ToLower(hostPort)
		ntlmSrv.EndPoint = ntlmtest.EndPointSHA256(ts.Certificate())

		prov := startChallengeDiscoveryProvider(t, ts.Certificate(), srvForServer(ts))
		creds, err := appaccount.NewExchangeEwsDiscoveryCredentials(`EXAMPLE\alice`, "synthetic-password", appaccount.EwsAuthAutomatic)
		if err != nil {
			t.Fatal(err)
		}

		paused, err := prov.DiscoverExchangeEwsEndpoint(t.Context(), appaccount.StartEwsDiscoveryWithCredentials("alice@rwth-test.invalid", creds))
		if err != nil || paused.Kind != appaccount.DiscoveryConfirmationRequired {
			t.Fatalf("expected ConfirmationRequired, got %+v, err=%v", paused, err)
		}
		if !paused.Confirmation.SendsCredentials() {
			t.Fatal("expected Confirmation.SendsCredentials() == true")
		}

		res, err := prov.DiscoverExchangeEwsEndpoint(t.Context(), appaccount.ContinueEwsDiscovery(paused.Confirmation))
		if err != nil || res.Kind != appaccount.DiscoveryEndpoint || res.Endpoint != expectedEWS {
			t.Fatalf("ContinueEwsDiscovery = %+v, err=%v", res, err)
		}
		if ntlmHandler.Handshakes.Load() != 1 {
			t.Fatalf("Handshakes = %d, want 1", ntlmHandler.Handshakes.Load())
		}
		if _, lastErr := ntlmHandler.LastAuth(); lastErr != nil {
			t.Fatalf("LastAuth err = %v", lastErr)
		}
		mu.Lock()
		defer mu.Unlock()
		if len(authHeaders) == 0 || authHeaders[0] != "" {
			t.Fatalf("first discovery request must be unauthenticated, got %q", authHeaders)
		}
	})

	t.Run("SRV Basic over TLS", func(t *testing.T) {
		t.Parallel()
		var (
			mu          sync.Mutex
			authHeaders []string
		)
		ts := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			mu.Lock()
			authHeaders = append(authHeaders, r.Header.Get("Authorization"))
			mu.Unlock()
			user, pass, ok := r.BasicAuth()
			if !ok || user != "alice@rwth-test.invalid" || pass != "synthetic-password" {
				w.Header().Set("WWW-Authenticate", `Basic realm="mail.uni.test"`)
				w.WriteHeader(http.StatusUnauthorized)
				return
			}
			_, _ = io.WriteString(w, poxSettingsReply(expectedEWS))
		}))
		defer ts.Close()

		prov := startChallengeDiscoveryProvider(t, ts.Certificate(), srvForServer(ts))
		creds, err := appaccount.NewExchangeEwsDiscoveryCredentials("alice@rwth-test.invalid", "synthetic-password", appaccount.EwsAuthBasic)
		if err != nil {
			t.Fatal(err)
		}
		paused, err := prov.DiscoverExchangeEwsEndpoint(t.Context(), appaccount.StartEwsDiscoveryWithCredentials("alice@rwth-test.invalid", creds))
		if err != nil || paused.Kind != appaccount.DiscoveryConfirmationRequired {
			t.Fatalf("paused = %+v, err=%v", paused, err)
		}
		res, err := prov.DiscoverExchangeEwsEndpoint(t.Context(), appaccount.ContinueEwsDiscovery(paused.Confirmation))
		if err != nil || res.Kind != appaccount.DiscoveryEndpoint || res.Endpoint != expectedEWS {
			t.Fatalf("res = %+v, err=%v", res, err)
		}
		mu.Lock()
		defer mu.Unlock()
		if len(authHeaders) != 2 || authHeaders[0] != "" || !strings.HasPrefix(authHeaders[1], "Basic ") {
			t.Fatalf("authHeaders = %q", authHeaders)
		}
	})

	t.Run("SRV 401 without credentials returns ErrAutodiscoverAuthRequired", func(t *testing.T) {
		t.Parallel()
		ts := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
			w.Header().Add("WWW-Authenticate", "Negotiate")
			w.Header().Add("WWW-Authenticate", "NTLM")
			w.WriteHeader(http.StatusUnauthorized)
		}))
		defer ts.Close()

		prov := startChallengeDiscoveryProvider(t, ts.Certificate(), srvForServer(ts))
		paused, err := prov.DiscoverExchangeEwsEndpoint(t.Context(), appaccount.StartEwsDiscovery("alice@rwth-test.invalid"))
		if err != nil || paused.Kind != appaccount.DiscoveryConfirmationRequired {
			t.Fatalf("paused = %+v, err=%v", paused, err)
		}
		if paused.Confirmation.SendsCredentials() {
			t.Fatal("expected Confirmation.SendsCredentials() == false")
		}
		_, err = prov.DiscoverExchangeEwsEndpoint(t.Context(), appaccount.ContinueEwsDiscovery(paused.Confirmation))
		if !errors.Is(err, appaccount.ErrAutodiscoverAuthRequired) {
			t.Fatalf("err = %v, want ErrAutodiscoverAuthRequired", err)
		}
	})

	t.Run("SRV wrong credentials returns ErrAccessDenied", func(t *testing.T) {
		t.Parallel()
		ntlmSrv := &ntlmtest.Server{
			User:     "alice",
			Domain:   "EXAMPLE",
			Password: "correct-password",
		}
		ntlmHandler := &ntlmtest.Handler{
			Server:         ntlmSrv,
			FoldChallenges: true,
			Next:           http.HandlerFunc(func(http.ResponseWriter, *http.Request) {}),
		}
		ts := httptest.NewUnstartedServer(ntlmHandler)
		ts.Config.ConnContext = ntlmHandler.ConnContext
		ts.Config.ErrorLog = log.New(io.Discard, "", 0)
		ts.StartTLS()
		defer ts.Close()

		hostPort := strings.TrimPrefix(ts.URL, "https://")
		ntlmSrv.SPN = "HTTP/" + strings.ToLower(hostPort)
		ntlmSrv.EndPoint = ntlmtest.EndPointSHA256(ts.Certificate())

		prov := startChallengeDiscoveryProvider(t, ts.Certificate(), srvForServer(ts))
		creds, _ := appaccount.NewExchangeEwsDiscoveryCredentials(`EXAMPLE\alice`, "wrong-password", appaccount.EwsAuthNTLM)
		paused, err := prov.DiscoverExchangeEwsEndpoint(t.Context(), appaccount.StartEwsDiscoveryWithCredentials("alice@rwth-test.invalid", creds))
		if err != nil || paused.Kind != appaccount.DiscoveryConfirmationRequired {
			t.Fatalf("paused = %+v, err=%v", paused, err)
		}
		_, err = prov.DiscoverExchangeEwsEndpoint(t.Context(), appaccount.ContinueEwsDiscovery(paused.Confirmation))
		if !errors.Is(err, appshared.ErrAccessDenied) {
			t.Fatalf("err = %v, want ErrAccessDenied", err)
		}
	})

	t.Run("Challenge-first sends no Authorization on non-401 responses", func(t *testing.T) {
		t.Parallel()
		var (
			mu          sync.Mutex
			authHeaders []string
		)
		tsDest := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			mu.Lock()
			authHeaders = append(authHeaders, r.Header.Get("Authorization"))
			mu.Unlock()
			_, _ = io.WriteString(w, poxSettingsReply(expectedEWS))
		}))
		defer tsDest.Close()

		tsRedir := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			mu.Lock()
			authHeaders = append(authHeaders, r.Header.Get("Authorization"))
			mu.Unlock()
			http.Redirect(w, r, tsDest.URL+"/autodiscover/autodiscover.xml", http.StatusFound)
		}))
		defer tsRedir.Close()

		ts411 := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			mu.Lock()
			authHeaders = append(authHeaders, r.Header.Get("Authorization"))
			mu.Unlock()
			w.WriteHeader(http.StatusLengthRequired)
		}))
		defer ts411.Close()

		pool := x509.NewCertPool()
		pool.AddCert(ts411.Certificate())
		pool.AddCert(tsRedir.Certificate())
		pool.AddCert(tsDest.Certificate())

		srvRecords := append(srvForServer(ts411), srvForServer(tsRedir)...)
		srvRecords[1].Priority = 1

		prov, err := provider.NewProvider(provider.Config{
			Settings:          &memSettingsStore{},
			Secrets:           crypto.NewFakeSecretStore(),
			TLSConfig:         &tls.Config{RootCAs: pool, MinVersion: tls.VersionTLS12},
			DiscoveryResolver: stubSRVResolver(srvRecords),
		})
		if err != nil {
			t.Fatal(err)
		}
		defer prov.Close()

		creds, _ := appaccount.NewExchangeEwsDiscoveryCredentials("alice@rwth-test.invalid", "synthetic-password", appaccount.EwsAuthBasic)
		step, err := prov.DiscoverExchangeEwsEndpoint(t.Context(), appaccount.StartEwsDiscoveryWithCredentials("alice@rwth-test.invalid", creds))
		for step.Kind == appaccount.DiscoveryConfirmationRequired && err == nil {
			step, err = prov.DiscoverExchangeEwsEndpoint(t.Context(), appaccount.ContinueEwsDiscovery(step.Confirmation))
		}
		if err != nil || step.Kind != appaccount.DiscoveryEndpoint || step.Endpoint != expectedEWS {
			t.Fatalf("redirect chain result = %+v, err=%v", step, err)
		}
		mu.Lock()
		defer mu.Unlock()
		for i, h := range authHeaders {
			if h != "" {
				t.Fatalf("request %d leaked Authorization header %q without 401", i, h)
			}
		}
	})
}

// Reply-all excludes the profile mailbox while EWS sends From as the saved
// settings address, so the two must be the same value.
func TestAccount_ProfileMailboxIsTheAddressEWSSendsFrom(t *testing.T) {
	t.Parallel()
	var srv *syntheticEWS
	srv = newSyntheticEWS(t, profile2013SP1, true, defaultBootstrapHandler(&srv))
	_, settingsStore, secretStore, _ := connectSyntheticProvider(t, srv, appaccount.EwsAuthAutomatic)
	fresh, err := provider.NewProvider(provider.Config{Settings: settingsStore, Secrets: secretStore, TLSConfig: srv.tlsConfig()})
	if err != nil {
		t.Fatal(err)
	}
	defer fresh.Close()

	settings, found, err := settingsStore.LoadEwsSettings(t.Context())
	if err != nil || !found {
		t.Fatalf("LoadEwsSettings = %v, %v", found, err)
	}
	restored, ok, err := fresh.RestoreAccount(t.Context())
	if err != nil || !ok {
		t.Fatalf("RestoreAccount = %v, %v", ok, err)
	}
	mailbox, ok := restored.Profile.Mailbox().Get()
	if !ok || mailbox.Address() != settings.MailboxAddress() {
		t.Errorf("profile mailbox = %q, send From = %q; must be equal", mailbox.Address(), settings.MailboxAddress())
	}
}
