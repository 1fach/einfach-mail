// Package transport sends EWS and Autodiscover HTTP requests to one https
// origin for one account. Connection-oriented schemes (NTLM, Negotiate) run
// on connection-pinned HTTP/1.1 lanes; stateless schemes (Bearer, Basic) and
// anonymous requests share an HTTP/2-capable pool. Every request honours the
// account's shared throttling [Gate].
package transport

import (
	"bytes"
	"compress/gzip"
	"context"
	"crypto/tls"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/http/cookiejar"
	"net/http/httptrace"
	"net/url"
	"strings"
	"sync/atomic"
	"time"

	"einfach-mail/internal/providers/ews/auth"
)

// Defaults and bounds for [Config].
const (
	DefaultMaxConnsPerHost       = 4
	MaxConnsPerHostLimit         = 6
	DefaultMaxResponseBytes      = 64 << 20
	DefaultResponseHeaderTimeout = 35 * time.Second
	DefaultUserAgent             = "EinfachMail"

	idleConnTimeout     = 60 * time.Second
	tlsHandshakeTimeout = 10 * time.Second
)

// Errors reported by [Client.Do].
var (
	// ErrOutcomeUnknown marks failures after the request body was fully
	// transmitted: the server may have executed the operation.
	ErrOutcomeUnknown = errors.New("ews request outcome unknown")
	// ErrResponseTooLarge reports a (decompressed) body above the configured cap.
	ErrResponseTooLarge = errors.New("ews response exceeds size limit")
	// ErrCrossOrigin reports a request URL outside the client's origin.
	ErrCrossOrigin = errors.New("ews request leaves the configured origin")
)

// Config configures one [Client].
type Config struct {
	// Endpoint is the default request URL; its origin bounds every request.
	Endpoint *url.URL
	// Authenticator is nil for anonymous requests.
	Authenticator auth.Authenticator
	// Jar keeps exchangecookie / X-BackEndCookie affinity per account. A new
	// in-memory jar is created when nil.
	Jar http.CookieJar
	// Gate is the account-scoped throttling gate; a new gate when nil.
	Gate *Gate
	// UserAgent defaults to [DefaultUserAgent].
	UserAgent string
	// AnchorMailbox is sent as X-AnchorMailbox when set.
	AnchorMailbox string
	// MaxConnsPerHost bounds concurrency (1..6, default 4).
	MaxConnsPerHost int
	// MaxResponseBytes caps decompressed bodies (default 64 MiB).
	MaxResponseBytes int64
	// ResponseHeaderTimeout defaults to 35s.
	ResponseHeaderTimeout time.Duration
	// TLSConfig supplies roots or other client settings; MinVersion is raised
	// to TLS 1.2.
	TLSConfig *tls.Config
}

// Request is one HTTP exchange.
type Request struct {
	// URL defaults to Config.Endpoint and must share its origin.
	URL *url.URL
	// Method defaults to POST.
	Method string
	// ContentType defaults to "text/xml; charset=utf-8".
	ContentType string
	// SOAPAction is sent as the SOAPAction header when set.
	SOAPAction string
	Body       []byte
	// PreferServerAffinity sends X-PreferServerAffinity for streaming
	// notification connections.
	PreferServerAffinity bool
	// Idempotent marks a safe read: net/http may replay it on a fresh
	// connection when a reused keep-alive socket was closed underneath it.
	// Writes must leave it false so a lost response stays OutcomeUnknown.
	Idempotent bool
}

// Response is a fully read, decompressed response.
type Response struct {
	StatusCode int
	Header     http.Header
	Body       []byte
}

// Client sends requests to one origin.
type Client struct {
	cfg       Config
	scheme    auth.Scheme
	stateless *http.Client
	lanes     chan *lane
	allLanes  []*lane
}

// New validates cfg and builds a Client.
func New(cfg Config) (*Client, error) {
	if err := normalize(&cfg); err != nil {
		return nil, err
	}
	c := &Client{cfg: cfg}
	if cfg.Authenticator != nil {
		c.scheme = cfg.Authenticator.Scheme()
	}
	switch cfg.Authenticator.(type) {
	case auth.ConnectionAuthenticator:
		c.lanes = make(chan *lane, cfg.MaxConnsPerHost)
		for range cfg.MaxConnsPerHost {
			l := newLane(cfg)
			c.allLanes = append(c.allLanes, l)
			c.lanes <- l
		}
	case auth.HeaderAuthenticator, nil:
		c.stateless = newStatelessClient(cfg)
	default:
		return nil, fmt.Errorf("unsupported authenticator %T", cfg.Authenticator)
	}
	return c, nil
}

func normalize(cfg *Config) error {
	if cfg.Endpoint == nil || cfg.Endpoint.Host == "" {
		return errors.New("transport: missing endpoint")
	}
	if cfg.Authenticator != nil && cfg.Endpoint.Scheme != "https" {
		return auth.ErrInsecureTransport
	}
	if cfg.Endpoint.Scheme != "https" && cfg.Endpoint.Scheme != "http" {
		return fmt.Errorf("transport: unsupported scheme %q", cfg.Endpoint.Scheme)
	}
	switch {
	case cfg.MaxConnsPerHost == 0:
		cfg.MaxConnsPerHost = DefaultMaxConnsPerHost
	case cfg.MaxConnsPerHost < 1 || cfg.MaxConnsPerHost > MaxConnsPerHostLimit:
		return fmt.Errorf("transport: MaxConnsPerHost %d outside 1..%d", cfg.MaxConnsPerHost, MaxConnsPerHostLimit)
	}
	if cfg.MaxResponseBytes <= 0 {
		cfg.MaxResponseBytes = DefaultMaxResponseBytes
	}
	if cfg.ResponseHeaderTimeout <= 0 {
		cfg.ResponseHeaderTimeout = DefaultResponseHeaderTimeout
	}
	if cfg.UserAgent == "" {
		cfg.UserAgent = DefaultUserAgent
	}
	if cfg.Gate == nil {
		cfg.Gate = NewGate()
	}
	if cfg.Jar == nil {
		jar, err := cookiejar.New(nil)
		if err != nil {
			return fmt.Errorf("transport: cookie jar: %w", err)
		}
		cfg.Jar = jar
	}
	cfg.TLSConfig = tlsConfig(cfg.TLSConfig)
	return nil
}

func tlsConfig(base *tls.Config) *tls.Config {
	cfg := &tls.Config{}
	if base != nil {
		cfg = base.Clone()
	}
	cfg.MinVersion = max(cfg.MinVersion, tls.VersionTLS12)
	return cfg
}

func newStatelessClient(cfg Config) *http.Client {
	return &http.Client{
		Transport: &http.Transport{
			TLSClientConfig:       cfg.TLSConfig,
			ForceAttemptHTTP2:     true,
			MaxConnsPerHost:       cfg.MaxConnsPerHost,
			MaxIdleConnsPerHost:   cfg.MaxConnsPerHost,
			IdleConnTimeout:       idleConnTimeout,
			TLSHandshakeTimeout:   tlsHandshakeTimeout,
			ResponseHeaderTimeout: cfg.ResponseHeaderTimeout,
			DisableCompression:    true,
		},
		Jar:           cfg.Jar,
		CheckRedirect: noRedirects,
	}
}

func noRedirects(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }

// Gate returns the account-scoped throttling gate.
func (c *Client) Gate() *Gate { return c.cfg.Gate }

// Close releases idle connections.
func (c *Client) Close() {
	if c.stateless != nil {
		c.stateless.CloseIdleConnections()
	}
	for _, l := range c.allLanes {
		l.close()
	}
}

// Do sends req after the shared gate opens. HTTP 429/503 become
// [*ThrottledError]; a final 401 becomes the typed auth diagnostic error.
// Other statuses are returned to the caller.
func (c *Client) Do(ctx context.Context, req Request) (*Response, error) {
	target, err := c.resolve(req.URL)
	if err != nil {
		return nil, err
	}
	req.URL = target
	if err := c.cfg.Gate.Wait(ctx); err != nil {
		return nil, err
	}
	var resp *Response
	if c.lanes != nil {
		resp, err = c.doPinned(ctx, req)
	} else {
		resp, err = c.doStateless(ctx, req)
	}
	if err != nil {
		return nil, err
	}
	return resp, throttleError(resp)
}

func (c *Client) resolve(target *url.URL) (*url.URL, error) {
	if target == nil {
		return c.cfg.Endpoint, nil
	}
	sameOrigin := target.Scheme == c.cfg.Endpoint.Scheme && strings.EqualFold(target.Host, c.cfg.Endpoint.Host)
	if !sameOrigin || target.User != nil {
		return nil, ErrCrossOrigin
	}
	return target, nil
}

func throttleError(resp *Response) error {
	switch resp.StatusCode {
	case http.StatusTooManyRequests, http.StatusServiceUnavailable:
		return &ThrottledError{
			RetryAfter: parseRetryAfter(resp.Header.Get("Retry-After"), time.Now()),
			Code:       fmt.Sprintf("HTTP %d", resp.StatusCode),
		}
	default:
		return nil
	}
}

func (c *Client) doStateless(ctx context.Context, req Request) (*Response, error) {
	authenticator, _ := c.cfg.Authenticator.(auth.HeaderAuthenticator)
	for renewed := false; ; renewed = true {
		httpReq, err := c.newHTTPRequest(ctx, req, req.Body)
		if err != nil {
			return nil, err
		}
		if authenticator != nil {
			if err := authenticator.Authorize(ctx, httpReq); err != nil {
				return nil, err
			}
		}
		resp, _, err := c.send(c.stateless, httpReq)
		if err != nil || resp.StatusCode != http.StatusUnauthorized || authenticator == nil {
			return resp, err
		}
		retry, renewErr := authenticator.Renew(ctx, resp.httpResponse())
		if renewErr != nil {
			return nil, renewErr
		}
		if !retry || renewed {
			return nil, auth.ParseDiagnostics(resp.Header).Err()
		}
	}
}

func (r *Response) httpResponse() *http.Response {
	return &http.Response{StatusCode: r.StatusCode, Header: r.Header}
}

func (c *Client) newHTTPRequest(ctx context.Context, req Request, body []byte) (*http.Request, error) {
	method := req.Method
	if method == "" {
		method = http.MethodPost
	}
	httpReq, err := http.NewRequestWithContext(ctx, method, req.URL.String(), bytes.NewReader(body))
	if err != nil {
		return nil, fmt.Errorf("build ews request: %w", err)
	}
	h := httpReq.Header
	h.Set("User-Agent", c.cfg.UserAgent)
	h.Set("Accept-Encoding", "gzip")
	if len(body) > 0 {
		contentType := req.ContentType
		if contentType == "" {
			contentType = "text/xml; charset=utf-8"
		}
		h.Set("Content-Type", contentType)
	}
	if req.SOAPAction != "" {
		h.Set("SOAPAction", req.SOAPAction)
	}
	if c.cfg.AnchorMailbox != "" {
		h.Set("X-AnchorMailbox", c.cfg.AnchorMailbox)
	}
	if req.PreferServerAffinity {
		h.Set("X-PreferServerAffinity", "true")
	}
	if req.Idempotent {
		// A nil-valued Idempotency-Key is never sent but makes net/http treat
		// the POST as replayable (documented in net/http Transport).
		h["Idempotency-Key"] = nil
	}
	return httpReq, nil
}

// send performs one exchange and reads the bounded body. It returns the
// connection that carried the request when the transport exposes it.
func (c *Client) send(client *http.Client, req *http.Request) (*Response, *pinnedConn, error) {
	var wrote atomic.Bool
	var used atomic.Pointer[pinnedConn]
	trace := &httptrace.ClientTrace{
		GotConn: func(info httptrace.GotConnInfo) {
			if pc, ok := info.Conn.(*pinnedConn); ok {
				used.Store(pc)
			}
		},
		WroteRequest: func(info httptrace.WroteRequestInfo) {
			if info.Err == nil {
				wrote.Store(true)
			}
		},
	}
	req = req.WithContext(httptrace.WithClientTrace(req.Context(), trace))
	httpResp, err := client.Do(req)
	if err != nil {
		return nil, used.Load(), sendError(err, wrote.Load())
	}
	defer httpResp.Body.Close()
	body, err := readBody(httpResp, c.cfg.MaxResponseBytes)
	if err != nil {
		return nil, used.Load(), sendError(err, true)
	}
	return &Response{StatusCode: httpResp.StatusCode, Header: httpResp.Header, Body: body}, used.Load(), nil
}

func sendError(err error, transmitted bool) error {
	if transmitted {
		return fmt.Errorf("%w: %w", ErrOutcomeUnknown, err)
	}
	return fmt.Errorf("ews request: %w", err)
}

func readBody(resp *http.Response, limit int64) ([]byte, error) {
	var reader io.Reader = resp.Body
	if strings.EqualFold(strings.TrimSpace(resp.Header.Get("Content-Encoding")), "gzip") {
		gz, err := gzip.NewReader(resp.Body)
		if errors.Is(err, io.EOF) {
			return []byte{}, nil
		}
		if err != nil {
			return nil, fmt.Errorf("gzip response: %w", err)
		}
		defer gz.Close()
		reader = gz
		resp.Header.Del("Content-Encoding")
		resp.Header.Del("Content-Length")
	}
	body, err := io.ReadAll(io.LimitReader(reader, limit+1))
	if err != nil {
		return nil, fmt.Errorf("read response: %w", err)
	}
	if int64(len(body)) > limit {
		return nil, ErrResponseTooLarge
	}
	return body, nil
}
