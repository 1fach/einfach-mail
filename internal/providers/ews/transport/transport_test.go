package transport

import (
	"bytes"
	"compress/gzip"
	"context"
	"crypto/tls"
	"crypto/x509"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"einfach-mail/internal/providers/ews/auth"
	"einfach-mail/internal/providers/ews/auth/ntlmtest"
)

const syntheticPassword = "synthetic-password"

func echoHandler() http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		body, _ := io.ReadAll(r.Body)
		w.Header().Set("Content-Type", "text/xml; charset=utf-8")
		_, _ = w.Write(body)
	})
}

// newNTLMServer starts an HTTPS server that authenticates connections with
// NTLMv2 + EPA exactly as IIS does.
func newNTLMServer(t *testing.T, configure func(*ntlmtest.Handler)) (*httptest.Server, *ntlmtest.Handler) {
	t.Helper()
	handler := &ntlmtest.Handler{Next: echoHandler()}
	if configure != nil {
		configure(handler)
	}
	srv := httptest.NewUnstartedServer(handler)
	srv.Config.ConnContext = handler.ConnContext
	srv.StartTLS()
	t.Cleanup(srv.Close)

	cert := srv.Certificate()
	if cert.SignatureAlgorithm != x509.SHA256WithRSA && cert.SignatureAlgorithm != x509.ECDSAWithSHA256 {
		t.Fatalf("test assumes a SHA-256 signed httptest certificate, got %v", cert.SignatureAlgorithm)
	}
	u, _ := url.Parse(srv.URL)
	handler.Server = &ntlmtest.Server{
		User:            "synthetic",
		Domain:          "EXAMPLE",
		Password:        syntheticPassword,
		SPN:             "HTTP/" + u.Host,
		EndPoint:        ntlmtest.EndPointSHA256(cert),
		ServerChallenge: [8]byte{9, 8, 7, 6, 5, 4, 3, 2},
	}
	return srv, handler
}

func newTestClient(t *testing.T, srv *httptest.Server, authenticator auth.Authenticator, mutate func(*Config)) *Client {
	t.Helper()
	endpoint, err := url.Parse(srv.URL + "/EWS/Exchange.asmx")
	if err != nil {
		t.Fatal(err)
	}
	pool := x509.NewCertPool()
	pool.AddCert(srv.Certificate())
	cfg := Config{
		Endpoint:      endpoint,
		Authenticator: authenticator,
		TLSConfig:     &tls.Config{RootCAs: pool},
	}
	if mutate != nil {
		mutate(&cfg)
	}
	client, err := New(cfg)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(client.Close)
	return client
}

func ntlmAuth(t *testing.T, password string) auth.Authenticator {
	t.Helper()
	a, err := auth.NewNTLM(`EXAMPLE\synthetic`, []byte(password))
	if err != nil {
		t.Fatal(err)
	}
	return a
}

func soapBody(size int) []byte {
	return []byte("<Envelope>" + strings.Repeat("x", size) + "</Envelope>")
}

func TestClient_NTLMHandshakeWithEPA(t *testing.T) {
	t.Parallel()
	srv, handler := newNTLMServer(t, nil)
	client := newTestClient(t, srv, ntlmAuth(t, syntheticPassword), func(c *Config) { c.MaxConnsPerHost = 1 })
	body := soapBody(256 << 10)

	for i := range 2 {
		resp, err := client.Do(context.Background(), Request{Body: body, SOAPAction: "GetFolder"})
		if err != nil {
			t.Fatalf("request %d: %v", i, err)
		}
		if resp.StatusCode != http.StatusOK || !bytes.Equal(resp.Body, body) {
			t.Fatalf("request %d: status %d, body echoed %v", i, resp.StatusCode, bytes.Equal(resp.Body, body))
		}
	}
	if _, err := handler.LastAuth(); err != nil {
		t.Fatalf("server-side EPA verification: %v", err)
	}
	if got := handler.Handshakes.Load(); got != 1 {
		t.Fatalf("handshakes = %d, want 1 (second request reuses the pinned connection)", got)
	}
	if got, want := handler.BodyBytes.Load(), int64(2*len(body)); got != want {
		t.Fatalf("body bytes uploaded = %d, want %d (probe must be empty)", got, want)
	}
	if got := handler.Rejected401.Load(); got != 0 {
		t.Fatalf("SOAP body rejected %d times", got)
	}
}

func TestClient_FoldedChallengeHeader(t *testing.T) {
	t.Parallel()
	srv, handler := newNTLMServer(t, func(h *ntlmtest.Handler) { h.FoldChallenges = true })
	client := newTestClient(t, srv, ntlmAuth(t, syntheticPassword), nil)
	if _, err := client.Do(context.Background(), Request{Body: soapBody(16)}); err != nil {
		t.Fatal(err)
	}
	if handler.Handshakes.Load() != 1 {
		t.Fatal("handshake did not complete with a folded WWW-Authenticate header")
	}
}

func TestClient_IdleWrite401ReauthenticatesOnce(t *testing.T) {
	t.Parallel()
	srv, handler := newNTLMServer(t, nil)
	client := newTestClient(t, srv, ntlmAuth(t, syntheticPassword), func(c *Config) { c.MaxConnsPerHost = 1 })
	body := soapBody(64 << 10)
	if _, err := client.Do(context.Background(), Request{Body: body, SOAPAction: "CreateItem"}); err != nil {
		t.Fatal(err)
	}

	handler.Revoke()
	resp, err := client.Do(context.Background(), Request{Body: body, SOAPAction: "CreateItem"})
	if err != nil {
		t.Fatalf("write after revoked connection auth: %v", err)
	}
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("status = %d", resp.StatusCode)
	}
	if got := handler.Handshakes.Load(); got != 2 {
		t.Fatalf("handshakes = %d, want 2", got)
	}
	if got := handler.Rejected401.Load(); got != 1 {
		t.Fatalf("401 rejections with body = %d, want 1", got)
	}
	if got, want := handler.BodyBytes.Load(), int64(3*len(body)); got != want {
		t.Fatalf("uploaded %d body bytes, want %d (at most two uploads for the retried write)", got, want)
	}
}

func TestClient_ReadReplaysAfterServerClosedIdleConnection(t *testing.T) {
	t.Parallel()
	srv, handler := newNTLMServer(t, nil)
	client := newTestClient(t, srv, ntlmAuth(t, syntheticPassword), func(c *Config) { c.MaxConnsPerHost = 1 })
	if _, err := client.Do(context.Background(), Request{Body: soapBody(8)}); err != nil {
		t.Fatal(err)
	}
	srv.CloseClientConnections()
	if _, err := client.Do(context.Background(), Request{Body: soapBody(8), Idempotent: true}); err != nil {
		t.Fatalf("read after server closed the idle connection: %v", err)
	}
	if handler.Handshakes.Load() != 2 {
		t.Fatalf("handshakes = %d, want 2", handler.Handshakes.Load())
	}
}

func TestClient_PersistentAuthFalse(t *testing.T) {
	t.Parallel()
	srv, handler := newNTLMServer(t, func(h *ntlmtest.Handler) { h.NonPersistent = true })
	client := newTestClient(t, srv, ntlmAuth(t, syntheticPassword), func(c *Config) { c.MaxConnsPerHost = 1 })
	for range 2 {
		if _, err := client.Do(context.Background(), Request{Body: soapBody(8)}); err != nil {
			t.Fatal(err)
		}
	}
	if got := handler.Handshakes.Load(); got != 2 {
		t.Fatalf("handshakes = %d, want 2 when the server disables persistent auth", got)
	}
	if got := handler.Rejected401.Load(); got != 0 {
		t.Fatalf("body rejected %d times; Persistent-Auth: false must reset auth before sending", got)
	}
}

func TestClient_WrongPasswordFailsTyped(t *testing.T) {
	t.Parallel()
	srv, _ := newNTLMServer(t, nil)
	client := newTestClient(t, srv, ntlmAuth(t, "wrong"), nil)
	_, err := client.Do(context.Background(), Request{Body: soapBody(8)})
	if !errors.Is(err, auth.ErrAuthFailed) {
		t.Fatalf("err = %v, want ErrAuthFailed", err)
	}
}

func TestClient_ConcurrentPinnedLanes(t *testing.T) {
	t.Parallel()
	srv, handler := newNTLMServer(t, nil)
	client := newTestClient(t, srv, ntlmAuth(t, syntheticPassword), func(c *Config) { c.MaxConnsPerHost = 3 })
	var wg sync.WaitGroup
	errs := make(chan error, 12)
	for range 12 {
		wg.Go(func() {
			if _, err := client.Do(context.Background(), Request{Body: soapBody(32)}); err != nil {
				errs <- err
			}
		})
	}
	wg.Wait()
	close(errs)
	for err := range errs {
		t.Fatal(err)
	}
	if got := handler.Handshakes.Load(); got < 1 || got > 3 {
		t.Fatalf("handshakes = %d, want 1..3 for three lanes", got)
	}
}

type countingTokens struct {
	refreshes atomic.Int32
}

func (c *countingTokens) Token(context.Context) (string, error) {
	if c.refreshes.Load() > 0 {
		return "fresh", nil
	}
	return "stale", nil
}

func (c *countingTokens) Refresh(context.Context) (string, error) {
	c.refreshes.Add(1)
	return "fresh", nil
}

func TestClient_BearerRefreshesOnceOn401(t *testing.T) {
	t.Parallel()
	srv := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("Authorization") != "Bearer fresh" {
			w.Header().Set("WWW-Authenticate", `Bearer error="invalid_token"`)
			w.WriteHeader(http.StatusUnauthorized)
			return
		}
		_, _ = w.Write([]byte("ok"))
	}))
	t.Cleanup(srv.Close)
	tokens := &countingTokens{}
	client := newTestClient(t, srv, auth.NewBearer(tokens), nil)
	resp, err := client.Do(context.Background(), Request{Body: []byte("<x/>")})
	if err != nil || string(resp.Body) != "ok" {
		t.Fatalf("Do = %v, %v", resp, err)
	}
	if tokens.refreshes.Load() != 1 {
		t.Fatalf("refreshes = %d", tokens.refreshes.Load())
	}
}

func TestClient_HeadersCookiesAndGzip(t *testing.T) {
	t.Parallel()
	var sawCookie, sawHeaders atomic.Bool
	srv := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if c, err := r.Cookie("exchangecookie"); err == nil && c.Value == "affinity" {
			sawCookie.Store(true)
		}
		if r.Header.Get("X-AnchorMailbox") == "user@example.test" && r.Header.Get("X-PreferServerAffinity") == "true" &&
			r.Header.Get("User-Agent") == DefaultUserAgent && r.Header.Get("SOAPAction") == "GetItem" {
			sawHeaders.Store(true)
		}
		http.SetCookie(w, &http.Cookie{Name: "exchangecookie", Value: "affinity", Path: "/"})
		w.Header().Set("Content-Encoding", "gzip")
		gz := gzip.NewWriter(w)
		_, _ = gz.Write([]byte("<compressed/>"))
		_ = gz.Close()
	}))
	t.Cleanup(srv.Close)
	client := newTestClient(t, srv, nil, func(c *Config) { c.AnchorMailbox = "user@example.test" })

	for range 2 {
		resp, err := client.Do(context.Background(), Request{Body: []byte("<x/>"), SOAPAction: "GetItem", PreferServerAffinity: true})
		if err != nil {
			t.Fatal(err)
		}
		if string(resp.Body) != "<compressed/>" {
			t.Fatalf("body = %q", resp.Body)
		}
	}
	if !sawCookie.Load() || !sawHeaders.Load() {
		t.Fatalf("cookie replayed %v, headers sent %v", sawCookie.Load(), sawHeaders.Load())
	}
}

func TestClient_BoundedGzipBody(t *testing.T) {
	t.Parallel()
	srv := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Encoding", "gzip")
		gz := gzip.NewWriter(w)
		_, _ = gz.Write(bytes.Repeat([]byte("a"), 1<<20))
		_ = gz.Close()
	}))
	t.Cleanup(srv.Close)
	client := newTestClient(t, srv, nil, func(c *Config) { c.MaxResponseBytes = 4096 })
	_, err := client.Do(context.Background(), Request{Body: []byte("<x/>")})
	if !errors.Is(err, ErrResponseTooLarge) || !errors.Is(err, ErrOutcomeUnknown) {
		t.Fatalf("err = %v, want ErrResponseTooLarge after transmission", err)
	}
}

func TestClient_ThrottleStatuses(t *testing.T) {
	t.Parallel()
	tests := []struct {
		name       string
		status     int
		retryAfter string
		want       time.Duration
	}{
		{name: "429 delta seconds", status: http.StatusTooManyRequests, retryAfter: "7", want: 7 * time.Second},
		{name: "503 without hint", status: http.StatusServiceUnavailable},
		{name: "503 capped", status: http.StatusServiceUnavailable, retryAfter: "99999", want: MaxAdvisedBackoff},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			srv := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				if tt.retryAfter != "" {
					w.Header().Set("Retry-After", tt.retryAfter)
				}
				w.WriteHeader(tt.status)
			}))
			t.Cleanup(srv.Close)
			client := newTestClient(t, srv, nil, nil)
			_, err := client.Do(context.Background(), Request{Body: []byte("<x/>")})
			var throttled *ThrottledError
			if !errors.As(err, &throttled) || !errors.Is(err, ErrThrottled) {
				t.Fatalf("err = %v, want ThrottledError", err)
			}
			if throttled.RetryAfter != tt.want {
				t.Fatalf("RetryAfter = %v, want %v", throttled.RetryAfter, tt.want)
			}
		})
	}
}

func TestClient_OutcomeUnknownAfterTransmission(t *testing.T) {
	t.Parallel()
	srv := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_, _ = io.ReadAll(r.Body)
		conn, _, err := http.NewResponseController(w).Hijack()
		if err == nil {
			conn.Close()
		}
	}))
	t.Cleanup(srv.Close)
	client := newTestClient(t, srv, nil, nil)
	_, err := client.Do(context.Background(), Request{Body: []byte("<CreateItem/>")})
	if !errors.Is(err, ErrOutcomeUnknown) {
		t.Fatalf("err = %v, want ErrOutcomeUnknown", err)
	}
}

func TestNew_Validation(t *testing.T) {
	t.Parallel()
	httpsURL, _ := url.Parse("https://mail.example.test/EWS/Exchange.asmx")
	httpURL, _ := url.Parse("http://mail.example.test/EWS/Exchange.asmx")
	tests := []struct {
		name string
		cfg  Config
		want error
	}{
		{name: "credentials over http", cfg: Config{Endpoint: httpURL, Authenticator: ntlmAuth(t, "x")}, want: auth.ErrInsecureTransport},
		{name: "too many connections", cfg: Config{Endpoint: httpsURL, MaxConnsPerHost: 7}},
		{name: "missing endpoint", cfg: Config{}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			_, err := New(tt.cfg)
			if err == nil || (tt.want != nil && !errors.Is(err, tt.want)) {
				t.Fatalf("New err = %v, want %v", err, tt.want)
			}
		})
	}
}

func TestClient_RejectsCrossOrigin(t *testing.T) {
	t.Parallel()
	endpoint, _ := url.Parse("https://mail.example.test/EWS/Exchange.asmx")
	client, err := New(Config{Endpoint: endpoint})
	if err != nil {
		t.Fatal(err)
	}
	other, _ := url.Parse("https://attacker.example.test/EWS/Exchange.asmx")
	if _, err := client.Do(context.Background(), Request{URL: other}); !errors.Is(err, ErrCrossOrigin) {
		t.Fatalf("err = %v, want ErrCrossOrigin", err)
	}
}
