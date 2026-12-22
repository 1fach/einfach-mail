package provider_test

import (
	"errors"
	"io"
	"log"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"

	appaccount "einfach-mail/internal/application/account"
	"einfach-mail/internal/providers/ews/auth/ntlmtest"
)

const seedEWSEndpoint = "https://mail.seed-test.invalid/EWS/Exchange.asmx"

func TestAutodiscoverSeed_ChallengeFirstNTLMNeedsNoConfirmation(t *testing.T) {
	t.Parallel()
	var (
		mu          sync.Mutex
		authHeaders []string
		paths       []string
	)
	ntlmSrv := &ntlmtest.Server{User: "alice", Domain: "EXAMPLE", Password: "synthetic-password"}
	ntlmHandler := &ntlmtest.Handler{
		Server:         ntlmSrv,
		FoldChallenges: true,
		Next: http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
			_, _ = io.WriteString(w, poxSettingsReply(seedEWSEndpoint))
		}),
	}
	ts := httptest.NewUnstartedServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		mu.Lock()
		authHeaders = append(authHeaders, r.Header.Get("Authorization"))
		paths = append(paths, r.URL.Path)
		mu.Unlock()
		ntlmHandler.ServeHTTP(w, r)
	}))
	ts.Config.ConnContext = ntlmHandler.ConnContext
	ts.Config.ErrorLog = log.New(io.Discard, "", 0)
	ts.StartTLS()
	defer ts.Close()
	ntlmSrv.SPN = "HTTP/" + strings.ToLower(strings.TrimPrefix(ts.URL, "https://"))
	ntlmSrv.EndPoint = ntlmtest.EndPointSHA256(ts.Certificate())

	prov := startChallengeDiscoveryProvider(t, ts.Certificate(), nil)
	creds, err := appaccount.NewExchangeEwsDiscoveryCredentials(`EXAMPLE\alice`, "synthetic-password", appaccount.EwsAuthAutomatic)
	if err != nil {
		t.Fatal(err)
	}
	request := appaccount.StartEwsDiscoveryWithCredentials("alice@seed-test.invalid", creds).
		WithSeedURL("  " + ts.URL + "/owa/  ")

	res, err := prov.DiscoverExchangeEwsEndpoint(t.Context(), request)
	if err != nil || res.Kind != appaccount.DiscoveryEndpoint || res.Endpoint != seedEWSEndpoint {
		t.Fatalf("seeded discovery = %+v, %v", res, err)
	}
	mu.Lock()
	defer mu.Unlock()
	if len(authHeaders) == 0 || authHeaders[0] != "" {
		t.Fatalf("the first seed request must be anonymous: %q", authHeaders)
	}
	for _, p := range paths {
		if p != "/autodiscover/autodiscover.xml" {
			t.Fatalf("seed homepage must map to the POX path, got %q", p)
		}
	}
	if ntlmHandler.Handshakes.Load() != 1 {
		t.Fatalf("handshakes = %d, want 1", ntlmHandler.Handshakes.Load())
	}
}

func TestAutodiscoverSeed_InvalidSeedMapsToApplicationError(t *testing.T) {
	t.Parallel()
	prov := startChallengeDiscoveryProvider(t, httptest.NewTLSServer(http.NotFoundHandler()).Certificate(), nil)
	for _, seed := range []string{"http://mail.seed-test.invalid", "mail.seed-test.invalid:0", "mail", "https://user:secret@mail.seed-test.invalid", "https://mail.seed-test.invalid/#x"} {
		request := appaccount.StartEwsDiscovery("alice@seed-test.invalid").WithSeedURL(seed)
		_, err := prov.DiscoverExchangeEwsEndpoint(t.Context(), request)
		if !errors.Is(err, appaccount.ErrInvalidDiscoverySeed) || errors.Is(err, appaccount.ErrAutodiscoverFailed) {
			t.Fatalf("seed %q: err = %v, want ErrInvalidDiscoverySeed", seed, err)
		}
	}
}

func TestAutodiscoverSeed_RedirectToAnotherOriginAsksBeforeContacting(t *testing.T) {
	t.Parallel()
	var (
		mu       sync.Mutex
		destHits []string
	)
	dest := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		mu.Lock()
		destHits = append(destHits, r.Header.Get("Authorization"))
		mu.Unlock()
		_, _ = io.WriteString(w, poxSettingsReply(seedEWSEndpoint))
	}))
	defer dest.Close()
	seedSrv := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		http.Redirect(w, r, dest.URL+"/autodiscover/autodiscover.xml", http.StatusFound)
	}))
	defer seedSrv.Close()

	prov := startChallengeDiscoveryProvider(t, seedSrv.Certificate(), nil)
	request := appaccount.StartEwsDiscovery("alice@seed-test.invalid").WithSeedURL(seedSrv.URL)

	paused, err := prov.DiscoverExchangeEwsEndpoint(t.Context(), request)
	if err != nil || paused.Kind != appaccount.DiscoveryConfirmationRequired {
		t.Fatalf("paused = %+v, %v", paused, err)
	}
	if paused.Confirmation.Destination() != dest.URL {
		t.Fatalf("destination = %q, want %q", paused.Confirmation.Destination(), dest.URL)
	}
	if paused.Confirmation.SendsCredentials() {
		t.Fatal("an anonymous discovery must not claim to send credentials")
	}
	mu.Lock()
	hits := len(destHits)
	mu.Unlock()
	if hits != 0 {
		t.Fatalf("the redirect destination was contacted %d times before approval", hits)
	}

	cancelled, err := prov.DiscoverExchangeEwsEndpoint(t.Context(), appaccount.CancelEwsDiscovery(paused.Confirmation))
	if err != nil || cancelled.Kind != appaccount.DiscoveryCancelled {
		t.Fatalf("cancel = %+v, %v", cancelled, err)
	}
	mu.Lock()
	cancelledHits := len(destHits)
	mu.Unlock()
	if cancelledHits != 0 {
		t.Fatalf("a cancelled destination was contacted %d times", cancelledHits)
	}

	paused, err = prov.DiscoverExchangeEwsEndpoint(t.Context(), request)
	if err != nil || paused.Kind != appaccount.DiscoveryConfirmationRequired {
		t.Fatalf("second paused = %+v, %v", paused, err)
	}
	res, err := prov.DiscoverExchangeEwsEndpoint(t.Context(), appaccount.ContinueEwsDiscovery(paused.Confirmation))
	if err != nil || res.Kind != appaccount.DiscoveryEndpoint || res.Endpoint != seedEWSEndpoint {
		t.Fatalf("approved = %+v, %v", res, err)
	}
	mu.Lock()
	defer mu.Unlock()
	if len(destHits) != 1 || destHits[0] != "" {
		t.Fatalf("approved anonymous request headers = %q", destHits)
	}
}
