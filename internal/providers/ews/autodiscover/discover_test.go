package autodiscover

import (
	"bytes"
	"context"
	"crypto/tls"
	"crypto/x509"
	"errors"
	"fmt"
	"io"
	"log"
	"net"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"sync"
	"testing"

	"einfach-mail/internal/providers/ews/auth"
	"einfach-mail/internal/providers/ews/transport"
)

var urlHTTP = url.URL{Scheme: "http", Host: "autodiscover.example.test", Path: poxPath}

// world routes every synthetic host name to one TLS server (https) or one
// plain server (http) and records what each host received.
type world struct {
	t        *testing.T
	tlsSrv   *httptest.Server
	plainSrv *httptest.Server
	https    map[string]http.HandlerFunc
	http     map[string]http.HandlerFunc
	srv      []*net.SRV

	mu        sync.Mutex
	confirmed []string
	approve   map[string]bool
	posted    map[string][]string // host -> EMailAddress bodies
	plainHits []string
}

func newWorld(t *testing.T) *world {
	w := &world{t: t, https: map[string]http.HandlerFunc{}, http: map[string]http.HandlerFunc{}, approve: map[string]bool{}, posted: map[string][]string{}}
	w.tlsSrv = httptest.NewUnstartedServer(http.HandlerFunc(w.serveTLS))
	w.tlsSrv.Config.ErrorLog = log.New(io.Discard, "", 0) // Cancelled losers abort handshakes.
	w.tlsSrv.StartTLS()
	w.plainSrv = httptest.NewServer(http.HandlerFunc(w.servePlain))
	t.Cleanup(w.tlsSrv.Close)
	t.Cleanup(w.plainSrv.Close)
	return w
}

func (w *world) serveTLS(rw http.ResponseWriter, r *http.Request) {
	body, _ := io.ReadAll(r.Body)
	r.Body = io.NopCloser(bytes.NewReader(body))
	w.mu.Lock()
	if r.Method == http.MethodPost {
		_, after, _ := strings.Cut(string(body), "<EMailAddress>")
		addr, _, _ := strings.Cut(after, "</EMailAddress>")
		w.posted[r.Host] = append(w.posted[r.Host], addr)
	}
	h := w.https[r.Host]
	w.mu.Unlock()
	if h == nil {
		http.NotFound(rw, r)
		return
	}
	h(rw, r)
}

func (w *world) servePlain(rw http.ResponseWriter, r *http.Request) {
	w.mu.Lock()
	w.plainHits = append(w.plainHits, r.Method+" "+r.Host+r.URL.Path)
	h := w.http[r.Host]
	w.mu.Unlock()
	if h == nil {
		http.NotFound(rw, r)
		return
	}
	h(rw, r)
}

// dialer sends every connection to server unless the host is unknown,
// which simulates a DNS failure.
func (w *world) dialer(server *httptest.Server, known map[string]http.HandlerFunc) func(context.Context, string, string) (net.Conn, error) {
	return func(ctx context.Context, network, addr string) (net.Conn, error) {
		host, port, _ := net.SplitHostPort(addr)
		if port != "443" && port != "80" {
			host = addr
		}
		w.mu.Lock()
		_, ok := known[host]
		w.mu.Unlock()
		if !ok {
			return nil, &net.DNSError{Err: "no such host", Name: host, IsNotFound: true}
		}
		var d net.Dialer
		return d.DialContext(ctx, network, server.Listener.Addr().String())
	}
}

// poster is an authenticated client stand-in: Basic credentials over the
// shared TLS server, 401 mapped to the typed auth error like transport.
type poster struct{ client *http.Client }

func (p poster) Do(ctx context.Context, req transport.Request) (*transport.Response, error) {
	hreq, err := http.NewRequestWithContext(ctx, http.MethodPost, req.URL.String(), bytes.NewReader(req.Body))
	if err != nil {
		return nil, err
	}
	hreq.SetBasicAuth("synthetic", "synthetic-password")
	resp, err := p.client.Do(hreq)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()
	body, err := io.ReadAll(resp.Body)
	if err != nil {
		return nil, err
	}
	if resp.StatusCode == http.StatusUnauthorized {
		return nil, auth.ErrAuthFailed
	}
	return &transport.Response{StatusCode: resp.StatusCode, Header: resp.Header, Body: body}, nil
}

func (poster) Close() {}

type fakeResolver []*net.SRV

func (r fakeResolver) LookupSRV(_ context.Context, service, proto, name string) (string, []*net.SRV, error) {
	if service != "autodiscover" || proto != "tcp" || len(r) == 0 {
		return "", nil, &net.DNSError{Err: "no such host", Name: name, IsNotFound: true}
	}
	return "_autodiscover._tcp." + name + ".", r, nil
}

// tlsClient trusts the shared TLS server and never follows redirects.
func (w *world) tlsClient() *http.Client {
	pool := x509.NewCertPool()
	pool.AddCert(w.tlsSrv.Certificate())
	return &http.Client{
		CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse },
		Transport: &http.Transport{
			DialContext:     w.dialer(w.tlsSrv, w.https),
			TLSClientConfig: &tls.Config{RootCAs: pool, ServerName: "example.com"},
		},
	}
}

func (w *world) config(email string) Config {
	tlsClient := w.tlsClient()
	noRedirect := func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }
	return Config{
		Email: email,
		NewPoster: func(endpoint *url.URL) (Poster, error) {
			if endpoint.Scheme != "https" {
				return nil, fmt.Errorf("credentials offered to %s", endpoint)
			}
			return poster{client: tlsClient}, nil
		},
		Confirm: func(_ context.Context, origin string) (bool, error) {
			w.mu.Lock()
			defer w.mu.Unlock()
			w.confirmed = append(w.confirmed, origin)
			return w.approve[origin], nil
		},
		Resolver: fakeResolver(w.srv),
		HTTP: &http.Client{CheckRedirect: noRedirect, Transport: &http.Transport{
			DialContext: w.dialer(w.plainSrv, w.http),
		}},
	}
}

func xmlReply(doc string) http.HandlerFunc {
	return func(rw http.ResponseWriter, _ *http.Request) {
		rw.Header().Set("Content-Type", "text/xml; charset=utf-8")
		_, _ = io.WriteString(rw, doc)
	}
}

func ewsSettings(responseNS, ewsURL string) http.HandlerFunc {
	return xmlReply(settingsDoc(responseNS, `<Protocol><Type>EXPR</Type><EwsUrl>`+ewsURL+`</EwsUrl></Protocol>`))
}

func redirectURLReply(target string) http.HandlerFunc {
	return xmlReply(`<Autodiscover xmlns="` + responseNS + `"><Response` + outlookXMLNS + `><Account><Action>redirectUrl</Action>` +
		`<RedirectUrl>` + target + `</RedirectUrl></Account></Response></Autodiscover>`)
}

func location(target string, status int) http.HandlerFunc {
	return func(rw http.ResponseWriter, r *http.Request) {
		http.Redirect(rw, r, target, status)
	}
}

func discover(t *testing.T, w *world, email string) (Result, error) {
	t.Helper()
	return Discover(t.Context(), w.config(email))
}

func TestDiscover_DualNamespaceFirstCandidate(t *testing.T) {
	t.Parallel()
	w := newWorld(t)
	w.https["autodiscover.example.test"] = ewsSettings(outlookXMLNS, "https://mail.example.test/EWS/Exchange.asmx")
	w.https["example.test"] = ewsSettings("", "https://wrong.example.test/EWS/Exchange.asmx")
	res, err := discover(t, w, "user@example.test")
	if err != nil || res.EWSURL.String() != "https://mail.example.test/EWS/Exchange.asmx" || res.Email != "user@example.test" {
		t.Fatalf("Discover = %+v, %v", res, err)
	}
	if len(w.confirmed) != 0 {
		t.Fatalf("own-domain origins must not prompt: %v", w.confirmed)
	}
}

func TestDiscover_HTML200FallsBackToSibling(t *testing.T) {
	t.Parallel()
	w := newWorld(t)
	w.https["autodiscover.example.test"] = func(rw http.ResponseWriter, _ *http.Request) {
		rw.Header().Set("Content-Type", "text/html")
		_, _ = io.WriteString(rw, "<!DOCTYPE html><html><body>Parked domain</body></html>")
	}
	w.https["example.test"] = ewsSettings("", "https://mail.example.test/EWS/Exchange.asmx")
	res, err := discover(t, w, "user@example.test")
	if err != nil || res.EWSURL.Host != "mail.example.test" {
		t.Fatalf("Discover = %+v, %v", res, err)
	}
}

func TestDiscover_SRVPort80IsUnauthenticatedRedirectProbe(t *testing.T) {
	t.Parallel()
	w := newWorld(t)
	w.srv = []*net.SRV{
		{Target: "backup.hoster.test.", Port: 443, Priority: 20, Weight: 100},
		{Target: "redirect.hoster.test.", Port: 80, Priority: 10, Weight: 0},
	}
	w.http["redirect.hoster.test"] = location("https://mail.hoster.test/autodiscover/autodiscover.xml?tenant=example", http.StatusFound)
	w.https["mail.hoster.test"] = ewsSettings(outlookXMLNS, "https://mail.hoster.test/EWS/Exchange.asmx")
	w.https["backup.hoster.test"] = ewsSettings(outlookXMLNS, "https://backup.hoster.test/EWS/Exchange.asmx")
	w.approve["https://mail.hoster.test"] = true

	res, err := discover(t, w, "user@example.test")
	if err != nil || res.EWSURL.Host != "mail.hoster.test" {
		t.Fatalf("Discover = %+v, %v", res, err)
	}
	if strings.Join(w.confirmed, ",") != "https://mail.hoster.test" {
		t.Fatalf("confirmations = %v", w.confirmed)
	}
	if hits := strings.Join(w.plainHits, ","); hits != "GET redirect.hoster.test"+poxPath {
		t.Fatalf("plain HTTP hits = %s", hits)
	}
	if len(w.posted["redirect.hoster.test"]) != 0 || len(w.posted["backup.hoster.test"]) != 0 {
		t.Fatalf("credentials sent to an unapproved or port-80 host: %v", w.posted)
	}
}

func TestDiscover_ConfirmationIsTurnBasedAndDeduplicated(t *testing.T) {
	t.Parallel()
	w := newWorld(t)
	w.https["autodiscover.example.test"] = redirectURLReply("https://third.test/autodiscover/autodiscover.xml")
	w.https["example.test"] = ewsSettings(outlookXMLNS, "https://mail.example.test/EWS/Exchange.asmx")
	w.http["autodiscover.example.test"] = location("https://third.test/autodiscover/autodiscover.xml", http.StatusMovedPermanently)
	w.srv = []*net.SRV{{Target: "srv.third.test.", Port: 443}}
	w.https["third.test"] = ewsSettings(outlookXMLNS, "https://third.test/EWS/Exchange.asmx")

	res, err := discover(t, w, "user@example.test")
	if err != nil || res.EWSURL.Host != "mail.example.test" {
		t.Fatalf("declined redirect must fall back to the next candidate: %+v, %v", res, err)
	}
	if strings.Join(w.confirmed, ",") != "https://third.test" {
		t.Fatalf("confirmations = %v", w.confirmed)
	}
	if len(w.posted["third.test"]) != 0 {
		t.Fatal("credentials sent to a declined origin")
	}
}

func TestDiscover_RedirectAddrKeepsCredentialsAndUpdatesAddress(t *testing.T) {
	t.Parallel()
	w := newWorld(t)
	w.https["autodiscover.example.test"] = func(rw http.ResponseWriter, r *http.Request) {
		body, _ := io.ReadAll(io.LimitReader(r.Body, 4096))
		if user, _, _ := r.BasicAuth(); user != "synthetic" {
			rw.WriteHeader(http.StatusUnauthorized)
			return
		}
		if strings.Contains(string(body), "<EMailAddress>user@example.test<") {
			xmlReply(`<Autodiscover xmlns="`+responseNS+`"><Response`+outlookXMLNS+`><Account><Action>redirectAddr</Action>`+
				`<RedirectAddr>user@tenant.example.test</RedirectAddr></Account></Response></Autodiscover>`)(rw, r)
			return
		}
		ewsSettings(outlookXMLNS, "https://outlook.example.test/EWS/Exchange.asmx")(rw, r)
	}
	res, err := discover(t, w, "user@example.test")
	if err != nil || res.Email != "user@tenant.example.test" || res.EWSURL.Host != "outlook.example.test" {
		t.Fatalf("Discover = %+v, %v", res, err)
	}
	if got := strings.Join(w.posted["autodiscover.example.test"], ","); got != "user@example.test,user@tenant.example.test" {
		t.Fatalf("posted addresses = %s", got)
	}
}

func TestDiscover_RedirectLimits(t *testing.T) {
	t.Parallel()
	w := newWorld(t)
	w.https["autodiscover.example.test"] = func(rw http.ResponseWriter, r *http.Request) {
		n := len(r.URL.Query().Get("n"))
		redirectURLReply(fmt.Sprintf("https://autodiscover.example.test%s?n=%s", poxPath, strings.Repeat("x", n+1)))(rw, r)
	}
	w.https["example.test"] = redirectURLReply("https://example.test" + poxPath)
	_, err := discover(t, w, "user@example.test")
	if !errors.Is(err, ErrNotFound) || !errors.Is(err, ErrTooManyRedirects) {
		t.Fatalf("err = %v", err)
	}
	if n := len(w.posted["autodiscover.example.test"]); n != maxRedirects+1 {
		t.Fatalf("redirect chain posted %d times", n)
	}
	if n := len(w.posted["example.test"]); n != 1 {
		t.Fatalf("cycle posted %d times", n)
	}
}

func TestDiscover_SurfacesHighestSignalError(t *testing.T) {
	t.Parallel()
	poxError := xmlReply(`<Autodiscover xmlns="` + responseNS + `"><Response><Error><ErrorCode>500</ErrorCode>` +
		`<Message>The e-mail address cannot be found.</Message></Error></Response></Autodiscover>`)
	unauthorized := func(rw http.ResponseWriter, _ *http.Request) { rw.WriteHeader(http.StatusUnauthorized) }

	w := newWorld(t)
	w.https["autodiscover.example.test"] = poxError
	w.https["example.test"] = unauthorized
	if _, err := discover(t, w, "user@example.test"); !errors.Is(err, ErrNotFound) || !errors.Is(err, auth.ErrAuthFailed) {
		t.Fatalf("auth error must outrank POX error: %v", err)
	}

	w = newWorld(t)
	w.https["example.test"] = poxError
	var poxErr *POXError
	if _, err := discover(t, w, "user@example.test"); !errors.As(err, &poxErr) {
		t.Fatalf("POX error must outrank DNS failures: %v", err)
	}

	if _, err := Discover(t.Context(), Config{Email: "not-an-address", NewPoster: w.config("").NewPoster}); !errors.Is(err, ErrInvalidMailbox) {
		t.Fatalf("invalid mailbox err = %v", err)
	}
}

func TestDiscover_SurfacesAuthRequiredFromSRVOverNetworkErrors(t *testing.T) {
	t.Parallel()
	w := newWorld(t)
	w.https["example.test"] = func(rw http.ResponseWriter, _ *http.Request) {
		rw.WriteHeader(http.StatusLengthRequired)
	}
	w.srv = []*net.SRV{{Target: "mail.example.test.", Port: 443, Priority: 0, Weight: 100}}
	w.https["mail.example.test"] = func(rw http.ResponseWriter, _ *http.Request) {
		rw.Header().Add("WWW-Authenticate", "NTLM")
		rw.WriteHeader(http.StatusUnauthorized)
	}
	w.approve["https://mail.example.test"] = true

	pool := x509.NewCertPool()
	pool.AddCert(w.tlsSrv.Certificate())
	noRedirect := func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }
	tlsClient := &http.Client{CheckRedirect: noRedirect, Transport: &http.Transport{
		DialContext:     w.dialer(w.tlsSrv, w.https),
		TLSClientConfig: &tls.Config{RootCAs: pool, ServerName: "example.com"},
	}}
	cfg := w.config("user@example.test")
	cfg.NewPoster = func(endpoint *url.URL) (Poster, error) {
		return anonymousTestPoster{client: tlsClient}, nil
	}

	_, err := Discover(t.Context(), cfg)
	if !errors.Is(err, ErrNotFound) || !errors.Is(err, ErrAuthRequired) {
		t.Fatalf("expected ErrAuthRequired wrapped in ErrNotFound, got %v", err)
	}
}

type anonymousTestPoster struct{ client *http.Client }

func (p anonymousTestPoster) Do(ctx context.Context, req transport.Request) (*transport.Response, error) {
	hreq, err := http.NewRequestWithContext(ctx, http.MethodPost, req.URL.String(), bytes.NewReader(req.Body))
	if err != nil {
		return nil, err
	}
	resp, err := p.client.Do(hreq)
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

func (anonymousTestPoster) Close() {}
