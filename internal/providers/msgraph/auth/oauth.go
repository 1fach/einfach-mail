package auth

import (
	"context"
	"crypto/subtle"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/url"
	"slices"
	"strings"
	"sync"
	"time"

	"einfach-mail/internal/domain/shared"
	"einfach-mail/internal/providers/msgraph/config"
)

const (
	defaultCallbackTimeout = 10 * time.Minute
	oauthConnectTimeout    = 10 * time.Second
	oauthRequestTimeout    = 30 * time.Second
	maxOAuthResponseBytes  = 1 * 1024 * 1024 // 1 MiB cap for token & OAuth error payloads.
	oauthStateEntropyBytes = 32
	loopbackShutdownGrace  = 2 * time.Second
	callbackSuccessHTML    = "<!doctype html><html><head><meta charset=\"utf-8\"><title>Einfach Mail</title></head><body><p>Sign-in response received. You may close this window and return to Einfach Mail.</p></body></html>"
)

// BrowserLauncher opens the system browser to the Microsoft Entra authorization URL.
type BrowserLauncher interface {
	Open(authorizationURL *url.URL) error
}

// AuthorizeRequest holds inputs for an interactive OAuth 2.0 Authorization Code + PKCE flow.
type AuthorizeRequest struct {
	ClientID        shared.UUID
	CallbackPort    config.CallbackPort
	Endpoints       config.Endpoints
	Scope           config.PermissionScope
	HTTPClient      *http.Client
	Browser         BrowserLauncher
	CallbackTimeout time.Duration
	Now             func() time.Time
}

// RefreshRequest holds inputs for an OAuth 2.0 refresh-token exchange.
type RefreshRequest struct {
	ClientID     shared.UUID
	Endpoints    config.Endpoints
	Scope        config.PermissionScope
	HTTPClient   *http.Client
	RefreshToken RefreshToken
	Now          func() time.Time
}

// AuthorizationExpectation defines the exact parameters allowed in an outbound /authorize URL.
type AuthorizationExpectation struct {
	Endpoint    *url.URL
	ClientID    shared.UUID
	RedirectURI string
	Scopes      []string
}

type callbackOutcome struct {
	code string
	err  error
}

// Authorize executes the Entra Authorization Code + PKCE (S256) flow over 127.0.0.1 loopback.
func Authorize(ctx context.Context, req AuthorizeRequest) (TokenResponse, error) {
	if err := validateAuthorizeInputs(req); err != nil {
		return TokenResponse{}, err
	}

	listener, redirectURI, err := bindLoopbackListener(req.CallbackPort)
	if err != nil {
		return TokenResponse{}, err
	}
	defer func() { _ = listener.Close() }()

	pkce, err := NewPKCEChallenge()
	if err != nil {
		return TokenResponse{}, ErrSignInFailed
	}
	state, err := randomURLToken(oauthStateEntropyBytes)
	if err != nil {
		return TokenResponse{}, ErrSignInFailed
	}

	scopes := req.Scope.Scopes()
	authURL, err := buildAuthorizationURL(authURLInput{
		endpoint:    req.Endpoints.Authorization,
		clientID:    req.ClientID,
		redirectURI: redirectURI,
		state:       state,
		scopes:      scopes,
		pkce:        pkce,
	})
	if err != nil {
		return TokenResponse{}, ErrSignInFailed
	}
	expected := AuthorizationExpectation{
		Endpoint:    req.Endpoints.Authorization,
		ClientID:    req.ClientID,
		RedirectURI: redirectURI,
		Scopes:      scopes,
	}
	if err := ValidateAuthorizationRequest(authURL, expected); err != nil {
		return TokenResponse{}, ErrSignInFailed
	}

	callbackCh, shutdownServer := startLoopbackCallbackServer(listener, state)
	defer shutdownServer()

	if err := req.Browser.Open(authURL); err != nil {
		return TokenResponse{}, ErrServiceUnavailable
	}

	code, err := waitForCallback(ctx, callbackCh, req.CallbackTimeout)
	if err != nil {
		return TokenResponse{}, err
	}

	return exchangeAuthorizationCode(ctx, req, codeExchangeInput{
		redirectURI: redirectURI,
		code:        code,
		pkce:        pkce,
	})
}

// Refresh exchanges a saved refresh token for a fresh access token (and optional rotated refresh token).
//
// A refresh token granted before Contacts.Read, or before MailboxSettings.Read,
// cannot be exchanged for them, and the token endpoint answers invalid_grant.
// When the caller asked for the current scopes, Refresh then retries with each
// of config.FallbackScopeSets in order (without Contacts.Read, then without
// MailboxSettings.Read as well) so that sign-in keeps working; recipient
// suggestions and mail categories stay unavailable until the user reviews
// permissions. A retry is made only after the previous request failed
// definitively, never after any other failure, and the last result is final.
func Refresh(ctx context.Context, req RefreshRequest) (TokenResponse, error) {
	scope := req.Scope
	if scope == 0 {
		scope = config.PermissionCurrent
	}
	invalidClient := req.ClientID == (shared.UUID{})
	invalidToken := !isValidSecretValue(req.RefreshToken.value)
	invalidEndpoint := validateOAuthEndpointURL(req.Endpoints.Token) != nil
	if invalidClient || invalidToken || invalidEndpoint || !scope.Valid() {
		return TokenResponse{}, ErrServiceUnavailable
	}
	response, err := postRefresh(ctx, req, scope.Scopes())
	if scope != config.PermissionCurrent {
		return response, err
	}
	for _, fallback := range config.FallbackScopeSets() {
		if !errors.Is(err, ErrSignInExpired) {
			break
		}
		response, err = postRefresh(ctx, req, fallback)
	}
	return response, err
}

func postRefresh(ctx context.Context, req RefreshRequest, scopes []string) (TokenResponse, error) {
	form := url.Values{
		"grant_type":    {"refresh_token"},
		"client_id":     {req.ClientID.String()},
		"refresh_token": {req.RefreshToken.value},
		"scope":         {strings.Join(scopes, " ")},
	}
	return postTokenForm(ctx, tokenPostInput{
		baseClient:    req.HTTPClient,
		tokenEndpoint: req.Endpoints.Token.String(),
		form:          form,
		now:           nowFn(req.Now),
		mapErr:        mapRefreshTokenError,
	})
}

func validateAuthorizeInputs(req AuthorizeRequest) error {
	if req.ClientID == (shared.UUID{}) || !req.Scope.Valid() {
		return ErrSignInFailed
	}
	if validateOAuthEndpointURL(req.Endpoints.Authorization) != nil || validateOAuthEndpointURL(req.Endpoints.Token) != nil {
		return ErrSignInFailed
	}
	if req.Browser == nil {
		return ErrServiceUnavailable
	}
	return nil
}

func validateOAuthEndpointURL(u *url.URL) error {
	if u == nil || u.Host == "" || u.User != nil || u.Fragment != "" {
		return ErrSignInFailed
	}
	if u.Scheme == "https" {
		return nil
	}
	if u.Scheme == "http" {
		ip := net.ParseIP(u.Hostname())
		if ip != nil && ip.IsLoopback() {
			return nil
		}
	}
	return ErrSignInFailed
}

func bindLoopbackListener(port config.CallbackPort) (net.Listener, string, error) {
	addr := fmt.Sprintf("%s:%d", config.CallbackHost, port.Number())
	listener, err := net.Listen("tcp4", addr)
	if err != nil {
		return nil, "", ErrServiceUnavailable
	}
	tcpAddr, ok := listener.Addr().(*net.TCPAddr)
	if !ok || tcpAddr.Port <= 0 || tcpAddr.Port > 65535 {
		_ = listener.Close()
		return nil, "", ErrServiceUnavailable
	}
	return listener, config.FormatLoopbackRedirectURI(uint16(tcpAddr.Port)), nil
}

type authURLInput struct {
	endpoint    *url.URL
	clientID    shared.UUID
	redirectURI string
	state       string
	scopes      []string
	pkce        PKCEChallenge
}

func buildAuthorizationURL(in authURLInput) (*url.URL, error) {
	if in.endpoint == nil {
		return nil, ErrSignInFailed
	}
	built := *in.endpoint
	query := url.Values{}
	query.Set("client_id", in.clientID.String())
	query.Set("response_type", "code")
	query.Set("redirect_uri", in.redirectURI)
	query.Set("state", in.state)
	query.Set("scope", strings.Join(in.scopes, " "))
	query.Set("code_challenge_method", in.pkce.Method())
	query.Set("code_challenge", in.pkce.Challenge())
	built.RawQuery = query.Encode()
	return &built, nil
}

// ValidateAuthorizationRequest verifies that authURL targets the exact configured authorization
// endpoint with PKCE S256, non-empty state, exact sorted scopes, no nonce, and no duplicate params.
func ValidateAuthorizationRequest(authURL *url.URL, expected AuthorizationExpectation) error {
	if authURL == nil || expected.Endpoint == nil {
		return ErrSignInFailed
	}
	endpointMatches := sameOrigin(authURL, expected.Endpoint) &&
		authURL.Path == expected.Endpoint.Path &&
		authURL.User == nil &&
		authURL.Fragment == ""
	if !endpointMatches {
		return ErrSignInFailed
	}

	params, err := url.ParseQuery(authURL.RawQuery)
	if err != nil {
		return ErrSignInFailed
	}
	if _, hasNonce := params["nonce"]; hasNonce {
		return ErrSignInFailed
	}
	if !matchesCoreAuthParams(params, expected) {
		return ErrSignInFailed
	}
	if !matchesExactScopes(params, expected.Scopes) {
		return ErrSignInFailed
	}
	return nil
}

func matchesCoreAuthParams(params url.Values, expected AuthorizationExpectation) bool {
	responseType, okRT := uniqueParam(params, "response_type")
	clientID, okCID := uniqueParam(params, "client_id")
	state, okState := uniqueParam(params, "state")
	redirectURI, okURI := uniqueParam(params, "redirect_uri")
	challengeMethod, okMethod := uniqueParam(params, "code_challenge_method")
	challenge, okChallenge := uniqueParam(params, "code_challenge")

	if !okRT || !okCID || !okState || !okURI || !okMethod || !okChallenge {
		return false
	}
	return responseType == "code" &&
		clientID == expected.ClientID.String() &&
		state != "" &&
		redirectURI == expected.RedirectURI &&
		challengeMethod == "S256" &&
		challenge != ""
}

func matchesExactScopes(params url.Values, expectedScopes []string) bool {
	rawScope, ok := uniqueParam(params, "scope")
	if !ok || rawScope == "" {
		return false
	}
	actual := strings.Fields(rawScope)
	slices.Sort(actual)
	want := make([]string, len(expectedScopes))
	copy(want, expectedScopes)
	slices.Sort(want)
	return slices.Equal(actual, want)
}

func uniqueParam(params url.Values, name string) (string, bool) {
	values, exists := params[name]
	if !exists || len(values) != 1 {
		return "", false
	}
	return values[0], true
}

func sameOrigin(a, b *url.URL) bool {
	return strings.EqualFold(a.Scheme, b.Scheme) &&
		strings.EqualFold(a.Hostname(), b.Hostname()) &&
		effectivePort(a) == effectivePort(b)
}

func effectivePort(u *url.URL) string {
	if port := u.Port(); port != "" {
		return port
	}
	switch strings.ToLower(u.Scheme) {
	case "https":
		return "443"
	case "http":
		return "80"
	default:
		return ""
	}
}

func startLoopbackCallbackServer(listener net.Listener, expectedState string) (<-chan callbackOutcome, func()) {
	resultCh := make(chan callbackOutcome, 1)
	var once sync.Once
	deliver := func(outcome callbackOutcome) {
		once.Do(func() {
			resultCh <- outcome
		})
	}

	mux := http.NewServeMux()
	mux.HandleFunc(config.CallbackPath, func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodGet {
			http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
			return
		}
		outcome := parseCallbackRequest(r, expectedState)
		writeSafeCallbackResponse(w)
		deliver(outcome)
	})

	srv := &http.Server{
		Handler:           mux,
		ReadHeaderTimeout: 5 * time.Second,
		MaxHeaderBytes:    16 << 10,
	}

	doneCh := make(chan struct{})
	go func() {
		defer close(doneCh)
		_ = srv.Serve(listener)
	}()

	shutdown := func() {
		shutdownCtx, cancel := context.WithTimeout(context.Background(), loopbackShutdownGrace)
		defer cancel()
		_ = srv.Shutdown(shutdownCtx)
		_ = listener.Close()
		<-doneCh
	}
	return resultCh, shutdown
}

func parseCallbackRequest(r *http.Request, expectedState string) callbackOutcome {
	query, err := url.ParseQuery(r.URL.RawQuery)
	if err != nil {
		return callbackOutcome{err: ErrSignInFailed}
	}
	// Check state first using constant-time comparison to prevent CSRF/login-injection.
	state, okState := uniqueParam(query, "state")
	if !okState || subtle.ConstantTimeCompare([]byte(state), []byte(expectedState)) != 1 {
		return callbackOutcome{err: ErrSignInFailed}
	}
	if oauthErr, okErr := uniqueParam(query, "error"); okErr && oauthErr != "" {
		if oauthErr == "access_denied" {
			return callbackOutcome{err: ErrAccessDenied}
		}
		return callbackOutcome{err: ErrSignInFailed}
	}
	code, okCode := uniqueParam(query, "code")
	if !okCode || code == "" {
		return callbackOutcome{err: ErrSignInFailed}
	}
	return callbackOutcome{code: code}
}

func writeSafeCallbackResponse(w http.ResponseWriter) {
	w.Header().Set("Content-Type", "text/html; charset=utf-8")
	w.Header().Set("Cache-Control", "no-store")
	w.Header().Set("X-Content-Type-Options", "nosniff")
	w.WriteHeader(http.StatusOK)
	_, _ = io.WriteString(w, callbackSuccessHTML)
}

func waitForCallback(
	ctx context.Context,
	callbackCh <-chan callbackOutcome,
	timeout time.Duration,
) (string, error) {
	if timeout <= 0 {
		timeout = defaultCallbackTimeout
	}
	timer := time.NewTimer(timeout)
	defer timer.Stop()

	select {
	case outcome := <-callbackCh:
		if outcome.err != nil {
			return "", outcome.err
		}
		return outcome.code, nil
	case <-ctx.Done():
		return "", fmt.Errorf("oauth callback cancelled: %w", ctx.Err())
	case <-timer.C:
		return "", ErrSignInFailed
	}
}

type codeExchangeInput struct {
	redirectURI string
	code        string
	pkce        PKCEChallenge
}

func exchangeAuthorizationCode(
	ctx context.Context,
	req AuthorizeRequest,
	in codeExchangeInput,
) (TokenResponse, error) {
	form := url.Values{
		"grant_type":    {"authorization_code"},
		"client_id":     {req.ClientID.String()},
		"code":          {in.code},
		"redirect_uri":  {in.redirectURI},
		"code_verifier": {in.pkce.verifier},
		"scope":         {strings.Join(req.Scope.Scopes(), " ")},
	}
	return postTokenForm(ctx, tokenPostInput{
		baseClient:    req.HTTPClient,
		tokenEndpoint: req.Endpoints.Token.String(),
		form:          form,
		now:           nowFn(req.Now),
		mapErr:        mapAuthorizationTokenError,
	})
}

type wireTokenResponse struct {
	AccessToken  string `json:"access_token"`
	RefreshToken string `json:"refresh_token"`
	TokenType    string `json:"token_type"`
	ExpiresIn    int64  `json:"expires_in"`
	Scope        string `json:"scope"`
}

type wireOAuthError struct {
	Code string `json:"error"`
}

type tokenPostInput struct {
	baseClient    *http.Client
	tokenEndpoint string
	form          url.Values
	now           func() time.Time
	mapErr        func(statusCode int, oauthCode string) error
}

func postTokenForm(ctx context.Context, in tokenPostInput) (TokenResponse, error) {
	client := hardenedNoRedirectClient(in.baseClient)
	httpReq, err := http.NewRequestWithContext(
		ctx,
		http.MethodPost,
		in.tokenEndpoint,
		strings.NewReader(in.form.Encode()),
	)
	if err != nil {
		return TokenResponse{}, ErrServiceUnavailable
	}
	httpReq.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	httpReq.Header.Set("Accept", "application/json")

	resp, err := client.Do(httpReq)
	if err != nil {
		return TokenResponse{}, ErrServiceUnavailable
	}
	defer func() { _ = resp.Body.Close() }()

	body, err := readBoundedBody(resp.Body, maxOAuthResponseBytes)
	if err != nil {
		return TokenResponse{}, ErrServiceUnavailable
	}

	if resp.StatusCode != http.StatusOK {
		oauthCode := parseOAuthErrorCode(body)
		return TokenResponse{}, in.mapErr(resp.StatusCode, oauthCode)
	}
	return parseTokenResponse(body, in.now())
}

func parseTokenResponse(body []byte, obtainedAt time.Time) (TokenResponse, error) {
	var wire wireTokenResponse
	if err := json.Unmarshal(body, &wire); err != nil {
		return TokenResponse{}, ErrSignInFailed
	}
	if !strings.EqualFold(wire.TokenType, "Bearer") {
		return TokenResponse{}, ErrSignInFailed
	}
	lifetime := DefaultAccessTokenLifetime
	if wire.ExpiresIn > 0 {
		lifetime = time.Duration(wire.ExpiresIn) * time.Second
	}
	accessToken, err := NewAccessToken(wire.AccessToken, obtainedAt, lifetime)
	if err != nil {
		return TokenResponse{}, ErrSignInFailed
	}

	refreshOpt := shared.None[RefreshToken]()
	if wire.RefreshToken != "" {
		refreshToken, err := NewRefreshToken(wire.RefreshToken)
		if err != nil {
			return TokenResponse{}, ErrSignInFailed
		}
		refreshOpt = shared.Some(refreshToken)
	}

	return TokenResponse{
		AccessToken:  accessToken,
		RefreshToken: refreshOpt,
		Scope:        wire.Scope,
		TokenType:    wire.TokenType,
	}, nil
}

func parseOAuthErrorCode(body []byte) string {
	var oauthErr wireOAuthError
	if err := json.Unmarshal(body, &oauthErr); err != nil {
		return ""
	}
	return oauthErr.Code
}

func mapAuthorizationTokenError(statusCode int, oauthCode string) error {
	if oauthCode == "access_denied" {
		return ErrAccessDenied
	}
	if oauthCode != "" || (statusCode >= 400 && statusCode < 500 && statusCode != http.StatusTooManyRequests && statusCode != http.StatusRequestTimeout) {
		return ErrSignInFailed
	}
	return ErrServiceUnavailable
}

func mapRefreshTokenError(_ int, oauthCode string) error {
	if oauthCode == "invalid_grant" {
		return ErrSignInExpired
	}
	return ErrServiceUnavailable
}

func hardenedNoRedirectClient(base *http.Client) *http.Client {
	client := http.Client{
		Timeout: oauthRequestTimeout,
		Transport: &http.Transport{
			Proxy: http.ProxyFromEnvironment,
			DialContext: (&net.Dialer{
				Timeout: oauthConnectTimeout,
			}).DialContext,
		},
	}
	if base != nil {
		client.Transport = base.Transport
		if base.Timeout > 0 {
			client.Timeout = base.Timeout
		}
	}
	client.CheckRedirect = func(*http.Request, []*http.Request) error {
		return http.ErrUseLastResponse
	}
	return &client
}

func readBoundedBody(r io.Reader, limit int64) ([]byte, error) {
	limited := io.LimitReader(r, limit+1)
	buf, err := io.ReadAll(limited)
	if err != nil {
		return nil, err
	}
	if int64(len(buf)) > limit {
		return nil, errors.New("oauth response body exceeds size limit")
	}
	return buf, nil
}

func nowFn(fn func() time.Time) func() time.Time {
	if fn != nil {
		return fn
	}
	return func() time.Time {
		return time.Now().UTC()
	}
}
