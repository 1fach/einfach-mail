package transport

import (
	"context"
	"crypto/tls"
	"encoding/base64"
	"errors"
	"fmt"
	"net"
	"net/http"
	"net/url"
	"strings"
	"sync"
	"sync/atomic"

	"einfach-mail/internal/providers/ews/auth"
)

// maxHandshakes bounds connection-oriented handshakes per request: the first
// one plus one re-authentication after the server dropped a connection.
const maxHandshakes = 2

var errHandshakeInterrupted = errors.New("connection closed during authentication handshake")

// pinnedConn is a client TLS connection whose closure is observable, so an
// authenticated lane notices when IIS or the pool drops the socket.
type pinnedConn struct {
	*tls.Conn
	closed atomic.Bool
}

func (c *pinnedConn) Close() error {
	c.closed.Store(true)
	return c.Conn.Close()
}

// lane is one HTTP/1.1 connection slot. Its transport allows exactly one
// connection, so consecutive requests on a lane reuse the same socket. A lane
// is used by one goroutine at a time (it is checked out of Client.lanes).
type lane struct {
	transport *http.Transport
	client    *http.Client
	tlsConfig *tls.Config

	// pending is a pre-dialed connection the next dial hands to the transport.
	mu      sync.Mutex
	pending *pinnedConn

	// authConn is the connection the handshake authenticated; owner-only.
	authConn *pinnedConn
}

func newLane(cfg Config) *lane {
	l := &lane{tlsConfig: cfg.TLSConfig.Clone()}
	l.tlsConfig.NextProtos = []string{"http/1.1"}
	l.transport = &http.Transport{
		DialTLSContext:        l.dialTLS,
		ForceAttemptHTTP2:     false,
		TLSNextProto:          map[string]func(string, *tls.Conn) http.RoundTripper{},
		MaxConnsPerHost:       1,
		MaxIdleConnsPerHost:   1,
		IdleConnTimeout:       idleConnTimeout,
		ResponseHeaderTimeout: cfg.ResponseHeaderTimeout,
		DisableCompression:    true,
	}
	l.client = &http.Client{Transport: l.transport, Jar: cfg.Jar, CheckRedirect: noRedirects}
	return l
}

func (l *lane) dialTLS(ctx context.Context, network, addr string) (net.Conn, error) {
	l.mu.Lock()
	conn := l.pending
	l.pending = nil
	l.mu.Unlock()
	if conn != nil {
		return conn, nil
	}
	return l.dial(ctx, network, addr)
}

func (l *lane) dial(ctx context.Context, network, addr string) (*pinnedConn, error) {
	host, _, err := net.SplitHostPort(addr)
	if err != nil {
		return nil, fmt.Errorf("dial %s: %w", network, err)
	}
	cfg := l.tlsConfig.Clone()
	if cfg.ServerName == "" {
		cfg.ServerName = host
	}
	dialer := &tls.Dialer{NetDialer: &net.Dialer{Timeout: tlsHandshakeTimeout}, Config: cfg}
	conn, err := dialer.DialContext(ctx, network, addr)
	if err != nil {
		return nil, fmt.Errorf("dial ews endpoint: %w", err)
	}
	tlsConn, ok := conn.(*tls.Conn)
	if !ok {
		conn.Close()
		return nil, errors.New("dial ews endpoint: not a tls connection")
	}
	return &pinnedConn{Conn: tlsConn}, nil
}

// freshConn drops any idle socket and pre-dials the connection the next
// request will use, so the handshake can bind to its TLS state up front.
func (l *lane) freshConn(ctx context.Context, hostPort string) (*pinnedConn, error) {
	l.forget()
	conn, err := l.dial(ctx, "tcp", hostPort)
	if err != nil {
		return nil, err
	}
	l.mu.Lock()
	defer l.mu.Unlock()
	if l.pending != nil {
		l.pending.Close()
	}
	l.pending = conn
	return conn, nil
}

func (l *lane) authenticated() bool {
	return l.authConn != nil && !l.authConn.closed.Load()
}

// forget resets connection-scoped authentication and closes the idle socket.
func (l *lane) forget() {
	l.authConn = nil
	l.transport.CloseIdleConnections()
}

func (l *lane) close() {
	l.forget()
	l.mu.Lock()
	defer l.mu.Unlock()
	if l.pending != nil {
		l.pending.Close()
		l.pending = nil
	}
}

func (c *Client) acquire(ctx context.Context) (*lane, error) {
	select {
	case l := <-c.lanes:
		return l, nil
	case <-ctx.Done():
		return nil, ctx.Err()
	}
}

// doPinned sends req on an authenticated lane. A 401 on an already
// authenticated connection is rejected by IIS before EWS runs, so one fresh
// handshake and resend is safe for reads and writes alike.
func (c *Client) doPinned(ctx context.Context, req Request) (*Response, error) {
	l, err := c.acquire(ctx)
	if err != nil {
		return nil, err
	}
	defer func() { c.lanes <- l }()

	handshakes := maxHandshakes
	if l.authenticated() {
		resp, err := c.sendAuthenticated(ctx, l, req)
		if err != nil || resp.StatusCode != http.StatusUnauthorized {
			return resp, err
		}
		handshakes--
	}
	var lastErr error
	for range handshakes {
		resp, err := c.handshake(ctx, l, req)
		if !errors.Is(err, errHandshakeInterrupted) {
			return resp, err
		}
		lastErr = err
	}
	return nil, lastErr
}

// sendAuthenticated sends req on the lane's authenticated connection
// without an Authorization header.
func (c *Client) sendAuthenticated(ctx context.Context, l *lane, req Request) (*Response, error) {
	httpReq, err := c.newHTTPRequest(ctx, req, req.Body)
	if err != nil {
		return nil, err
	}
	resp, used, err := c.send(l.client, httpReq)
	if err != nil {
		l.forget()
		return nil, err
	}
	if used != l.authConn {
		l.authConn = nil
	}
	l.honourPersistentAuth(resp)
	return resp, nil
}

// honourPersistentAuth resets connection-scoped authentication when the
// server announces `Persistent-Auth: false`.
func (l *lane) honourPersistentAuth(resp *Response) {
	if strings.EqualFold(strings.TrimSpace(resp.Header.Get("Persistent-Auth")), "false") {
		l.forget()
	}
}

// handshake runs NEGOTIATE (empty-body probe) -> CHALLENGE -> AUTHENTICATE
// (real body) on one freshly dialed connection.
func (c *Client) handshake(ctx context.Context, l *lane, req Request) (*Response, error) {
	connAuth := c.cfg.Authenticator.(auth.ConnectionAuthenticator)
	conn, err := l.freshConn(ctx, hostPort(req.URL))
	if err != nil {
		return nil, err
	}
	state := conn.ConnectionState()
	hs, err := connAuth.NewHandshake(auth.Target{SPN: auth.ServicePrincipalName(req.URL.Host), TLS: &state})
	if err != nil {
		return nil, err
	}
	serverToken, err := c.probe(ctx, l, conn, req, hs)
	if err != nil {
		return nil, err
	}
	final, err := hs.Respond(serverToken)
	if err != nil {
		return nil, fmt.Errorf("%s handshake: %w", c.scheme, err)
	}
	if conn.closed.Load() {
		return nil, errHandshakeInterrupted
	}
	resp, used, err := c.sendAuthenticate(ctx, l, req, final)
	if err != nil {
		return nil, err
	}
	switch {
	case resp.StatusCode != http.StatusUnauthorized:
		if used == conn {
			l.authConn = conn
		}
		l.honourPersistentAuth(resp)
		return resp, nil
	case used != conn:
		return nil, errHandshakeInterrupted
	default:
		l.forget()
		return nil, auth.ParseDiagnostics(resp.Header).Err()
	}
}

// probe sends the first token in an empty-body POST and returns the server's
// challenge token. The SOAP body is never uploaded on this leg.
func (c *Client) probe(ctx context.Context, l *lane, conn *pinnedConn, req Request, hs auth.Handshake) ([]byte, error) {
	initial, err := hs.Initial()
	if err != nil {
		return nil, fmt.Errorf("%s handshake: %w", c.scheme, err)
	}
	probeReq, err := c.newHTTPRequest(ctx, Request{URL: req.URL, Method: req.Method}, nil)
	if err != nil {
		return nil, err
	}
	probeReq.Header.Set("Authorization", string(c.scheme)+" "+base64.StdEncoding.EncodeToString(initial))
	resp, used, err := c.send(l.client, probeReq)
	if err != nil {
		l.forget()
		return nil, err
	}
	if used != conn {
		l.forget()
		return nil, errHandshakeInterrupted
	}
	if resp.StatusCode != http.StatusUnauthorized {
		l.forget()
		return nil, fmt.Errorf("%s handshake: unexpected HTTP %d to negotiate", c.scheme, resp.StatusCode)
	}
	challenge, ok := auth.Find(auth.ParseChallenges(resp.Header), c.scheme)
	if !ok || challenge.Token68 == "" {
		l.forget()
		return nil, fmt.Errorf("%s handshake: server offered no challenge: %w", c.scheme, auth.ParseDiagnostics(resp.Header).Err())
	}
	token, err := base64.StdEncoding.DecodeString(challenge.Token68)
	if err != nil {
		l.forget()
		return nil, fmt.Errorf("%s handshake: decode challenge: %w", c.scheme, err)
	}
	return token, nil
}

func (c *Client) sendAuthenticate(ctx context.Context, l *lane, req Request, token []byte) (*Response, *pinnedConn, error) {
	httpReq, err := c.newHTTPRequest(ctx, req, req.Body)
	if err != nil {
		return nil, nil, err
	}
	httpReq.Header.Set("Authorization", string(c.scheme)+" "+base64.StdEncoding.EncodeToString(token))
	resp, used, err := c.send(l.client, httpReq)
	if err != nil {
		l.forget()
	}
	return resp, used, err
}

func hostPort(u *url.URL) string {
	if u.Port() != "" {
		return u.Host
	}
	return net.JoinHostPort(u.Hostname(), "443")
}
