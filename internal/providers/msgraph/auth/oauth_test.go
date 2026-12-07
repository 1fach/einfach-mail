package auth_test

import (
	"context"
	"crypto/sha256"
	"encoding/base64"
	"errors"
	"net"
	"net/http"
	"net/http/httptest"
	"net/url"
	"slices"
	"strconv"
	"sync"
	"testing"
	"time"

	"einfach-mail/internal/domain/shared"
	"einfach-mail/internal/providers/msgraph/auth"
	"einfach-mail/internal/providers/msgraph/config"
)

type funcBrowser struct {
	open func(authorizationURL *url.URL) error
}

func (b funcBrowser) Open(authorizationURL *url.URL) error {
	return b.open(authorizationURL)
}

func TestValidateAuthorizationRequest(t *testing.T) {
	t.Parallel()

	clientID, _ := shared.ParseUUID("00000000-0000-0000-0000-000000000001")
	endpoint, _ := url.Parse("https://login.microsoftonline.com/organizations/oauth2/v2.0/authorize")

	validBase, _ := url.Parse(
		"https://login.microsoftonline.com/organizations/oauth2/v2.0/authorize?" +
			"client_id=00000000-0000-0000-0000-000000000001&response_type=code&" +
			"redirect_uri=http%3A%2F%2F127.0.0.1%3A1234%2Fcallback&state=test-state&" +
			"scope=Calendars.ReadWrite%20Contacts.Read%20Mail.ReadWrite%20Mail.Send%20MailboxSettings.Read%20User.Read%20offline_access&" +
			"code_challenge_method=S256&code_challenge=synthetic-challenge",
	)

	expectedBase := auth.AuthorizationExpectation{
		Endpoint:    endpoint,
		ClientID:    clientID,
		RedirectURI: "http://127.0.0.1:1234/callback",
		Scopes:      config.PermissionCurrent.Scopes(),
	}
	if err := auth.ValidateAuthorizationRequest(validBase, expectedBase); err != nil {
		t.Fatalf("expected valid authorization URL, got %v", err)
	}

	// Duplicate parameter must fail.
	dupURL := *validBase
	dupURL.RawQuery += "&response_type=token"
	if err := auth.ValidateAuthorizationRequest(&dupURL, expectedBase); !errors.Is(err, auth.ErrSignInFailed) {
		t.Fatalf("duplicate parameter should fail, got %v", err)
	}

	// OIDC scope / nonce must fail.
	oidcURL, _ := url.Parse(
		"https://login.microsoftonline.com/organizations/oauth2/v2.0/authorize?" +
			"client_id=00000000-0000-0000-0000-000000000001&response_type=code&" +
			"redirect_uri=http%3A%2F%2F127.0.0.1%3A1234%2Fcallback&state=test-state&" +
			"scope=openid%20Calendars.ReadWrite%20Contacts.Read%20Mail.ReadWrite%20Mail.Send%20MailboxSettings.Read%20User.Read%20offline_access&nonce=abc&" +
			"code_challenge_method=S256&code_challenge=synthetic-challenge",
	)
	if err := auth.ValidateAuthorizationRequest(oidcURL, expectedBase); !errors.Is(err, auth.ErrSignInFailed) {
		t.Fatalf("OIDC/nonce URL should fail, got %v", err)
	}

	// Narrower read-only scope URL must be rejected against the full-scope expectation.
	readOnlyURL, _ := url.Parse(
		"https://login.microsoftonline.com/organizations/oauth2/v2.0/authorize?" +
			"client_id=00000000-0000-0000-0000-000000000001&response_type=code&" +
			"redirect_uri=http%3A%2F%2F127.0.0.1%3A1234%2Fcallback&state=test-state&" +
			"scope=Calendars.Read%20Mail.Read%20User.Read%20offline_access&" +
			"code_challenge_method=S256&code_challenge=synthetic-challenge",
	)
	if err := auth.ValidateAuthorizationRequest(readOnlyURL, expectedBase); !errors.Is(err, auth.ErrSignInFailed) {
		t.Fatalf("narrower read-only scope URL must not match full-scope expectation")
	}
}

func TestAuthorize_PKCELoopbackFlowEndToEnd(t *testing.T) {
	t.Parallel()

	clientID, _ := shared.ParseUUID("00000000-0000-0000-0000-000000000001")
	var mu sync.Mutex
	var capturedChallenge string
	var capturedRedirectURI string

	tokenSrv := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodPost || r.URL.Path != "/organizations/oauth2/v2.0/token" {
			t.Errorf("unexpected token request: %s %s", r.Method, r.URL.Path)
			w.WriteHeader(http.StatusNotFound)
			return
		}
		if err := r.ParseForm(); err != nil {
			t.Errorf("ParseForm: %v", err)
			w.WriteHeader(http.StatusBadRequest)
			return
		}
		mu.Lock()
		wantChallenge := capturedChallenge
		wantRedirect := capturedRedirectURI
		mu.Unlock()

		verifier := r.Form.Get("code_verifier")
		sum := sha256.Sum256([]byte(verifier))
		gotChallenge := base64.RawURLEncoding.EncodeToString(sum[:])
		if gotChallenge != wantChallenge {
			t.Errorf("PKCE S256 mismatch: verifier challenge=%q want=%q", gotChallenge, wantChallenge)
			w.WriteHeader(http.StatusBadRequest)
			return
		}
		if r.Form.Get("grant_type") != "authorization_code" ||
			r.Form.Get("client_id") != clientID.String() ||
			r.Form.Get("code") != "synthetic-auth-code" ||
			r.Form.Get("redirect_uri") != wantRedirect ||
			r.Form.Get("scope") != "Calendars.ReadWrite Contacts.Read Mail.ReadWrite Mail.Send MailboxSettings.Read User.Read offline_access" {
			t.Errorf("unexpected token form: %v", r.Form)
			w.WriteHeader(http.StatusBadRequest)
			return
		}

		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"token_type":"Bearer","expires_in":3600,"access_token":"synthetic-access-1","refresh_token":"synthetic-refresh-1","scope":"Calendars.ReadWrite Contacts.Read Mail.ReadWrite Mail.Send MailboxSettings.Read User.Read offline_access"}`))
	}))
	defer tokenSrv.Close()

	authURLParsed, _ := url.Parse(tokenSrv.URL + "/organizations/oauth2/v2.0/authorize")
	tokenURLParsed, _ := url.Parse(tokenSrv.URL + "/organizations/oauth2/v2.0/token")
	graphMeParsed, _ := url.Parse(tokenSrv.URL + "/v1.0/me")

	browser := funcBrowser{
		open: func(authorizationURL *url.URL) error {
			q := authorizationURL.Query()
			mu.Lock()
			capturedChallenge = q.Get("code_challenge")
			capturedRedirectURI = q.Get("redirect_uri")
			mu.Unlock()

			cbURL, err := url.Parse(q.Get("redirect_uri"))
			if err != nil {
				return err
			}
			cbQuery := url.Values{
				"code":  {"synthetic-auth-code"},
				"state": {q.Get("state")},
			}
			cbURL.RawQuery = cbQuery.Encode()

			go func() {
				resp, err := http.Get(cbURL.String())
				if err == nil {
					_ = resp.Body.Close()
				}
			}()
			return nil
		},
	}

	resp, err := auth.Authorize(context.Background(), auth.AuthorizeRequest{
		ClientID:     clientID,
		CallbackPort: config.EphemeralCallbackPort(),
		Endpoints: config.Endpoints{
			Authorization: authURLParsed,
			Token:         tokenURLParsed,
			GraphMe:       graphMeParsed,
		},
		Scope:           config.PermissionCurrent,
		HTTPClient:      tokenSrv.Client(),
		Browser:         browser,
		CallbackTimeout: 5 * time.Second,
	})
	if err != nil {
		t.Fatalf("Authorize: %v", err)
	}
	hdr, err := resp.AccessToken.AuthorizationHeader()
	if err != nil || hdr != "Bearer synthetic-access-1" {
		t.Fatalf("unexpected access token header: %q err=%v", hdr, err)
	}
	rt, ok := resp.RefreshToken.Get()
	wantRT, _ := auth.NewRefreshToken("synthetic-refresh-1")
	if !ok || !rt.Equal(wantRT) {
		t.Fatalf("refresh token mismatch")
	}
}

func TestAuthorize_AccessDeniedAndStateMismatchAndCancellationReleasePort(t *testing.T) {
	t.Parallel()

	clientID, _ := shared.ParseUUID("00000000-0000-0000-0000-000000000001")
	dummyEndpoint, _ := url.Parse("https://login.microsoftonline.com/organizations/oauth2/v2.0/authorize")
	dummyToken, _ := url.Parse("https://login.microsoftonline.com/organizations/oauth2/v2.0/token")
	dummyMe, _ := url.Parse("https://graph.microsoft.com/v1.0/me")
	endpoints := config.Endpoints{
		Authorization: dummyEndpoint,
		Token:         dummyToken,
		GraphMe:       dummyMe,
	}

	t.Run("access_denied maps to ErrAccessDenied", func(t *testing.T) {
		t.Parallel()

		browser := funcBrowser{open: func(u *url.URL) error {
			q := u.Query()
			cbURL := q.Get("redirect_uri") + "?error=access_denied&state=" + url.QueryEscape(q.Get("state"))
			go func() {
				if resp, err := http.Get(cbURL); err == nil {
					_ = resp.Body.Close()
				}
			}()
			return nil
		}}

		_, err := auth.Authorize(context.Background(), auth.AuthorizeRequest{
			ClientID:        clientID,
			CallbackPort:    config.EphemeralCallbackPort(),
			Endpoints:       endpoints,
			Scope:           config.PermissionCurrent,
			Browser:         browser,
			CallbackTimeout: 5 * time.Second,
		})
		if !errors.Is(err, auth.ErrAccessDenied) {
			t.Fatalf("err = %v, want ErrAccessDenied", err)
		}
	})

	t.Run("mismatched state maps to ErrSignInFailed", func(t *testing.T) {
		t.Parallel()

		browser := funcBrowser{open: func(u *url.URL) error {
			cbURL := u.Query().Get("redirect_uri") + "?code=abc&state=wrong-state"
			go func() {
				if resp, err := http.Get(cbURL); err == nil {
					_ = resp.Body.Close()
				}
			}()
			return nil
		}}

		_, err := auth.Authorize(context.Background(), auth.AuthorizeRequest{
			ClientID:        clientID,
			CallbackPort:    config.EphemeralCallbackPort(),
			Endpoints:       endpoints,
			Scope:           config.PermissionCurrent,
			Browser:         browser,
			CallbackTimeout: 5 * time.Second,
		})
		if !errors.Is(err, auth.ErrSignInFailed) {
			t.Fatalf("err = %v, want ErrSignInFailed", err)
		}
	})

	t.Run("context cancellation releases fixed loopback port immediately", func(t *testing.T) {
		t.Parallel()

		// Reserve and immediately release a free port so we know a free port number.
		probe, err := net.Listen("tcp4", "127.0.0.1:0")
		if err != nil {
			t.Fatalf("probe listen: %v", err)
		}
		portNum := uint16(probe.Addr().(*net.TCPAddr).Port)
		_ = probe.Close()

		fixedPort, err := config.FixedCallbackPort(portNum)
		if err != nil {
			t.Fatalf("FixedCallbackPort: %v", err)
		}

		ctx, cancel := context.WithCancel(context.Background())
		opened := make(chan struct{})
		browser := funcBrowser{open: func(_ *url.URL) error {
			close(opened)
			return nil
		}}

		errCh := make(chan error, 1)
		go func() {
			_, authErr := auth.Authorize(ctx, auth.AuthorizeRequest{
				ClientID:        clientID,
				CallbackPort:    fixedPort,
				Endpoints:       endpoints,
				Scope:           config.PermissionCurrent,
				Browser:         browser,
				CallbackTimeout: 5 * time.Second,
			})
			errCh <- authErr
		}()

		<-opened
		cancel()

		if err := <-errCh; !errors.Is(err, context.Canceled) {
			t.Fatalf("expected context.Canceled, got %v", err)
		}

		// Port must be immediately re-bindable after cancellation.
		rebind, err := net.Listen("tcp4", net.JoinHostPort("127.0.0.1", strconv.Itoa(int(portNum))))
		if err != nil {
			t.Fatalf("loopback port was not released after cancellation: %v", err)
		}
		_ = rebind.Close()
	})
}

func TestRefresh_ErrorsAndNoRedirects(t *testing.T) {
	t.Parallel()

	clientID, _ := shared.ParseUUID("00000000-0000-0000-0000-000000000001")
	rt, _ := auth.NewRefreshToken("synthetic-refresh")

	t.Run("invalid_grant maps to ErrSignInExpired", func(t *testing.T) {
		t.Parallel()

		srv := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
			w.WriteHeader(http.StatusBadRequest)
			_, _ = w.Write([]byte(`{"error":"invalid_grant"}`))
		}))
		defer srv.Close()

		tokenURL, _ := url.Parse(srv.URL + "/token")
		_, err := auth.Refresh(context.Background(), auth.RefreshRequest{
			ClientID:     clientID,
			Endpoints:    config.Endpoints{Token: tokenURL},
			HTTPClient:   srv.Client(),
			RefreshToken: rt,
		})
		if !errors.Is(err, auth.ErrSignInExpired) {
			t.Fatalf("err = %v, want ErrSignInExpired", err)
		}
	})

	t.Run("sends explicit scope on refresh_token exchange", func(t *testing.T) {
		t.Parallel()

		srv := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			if err := r.ParseForm(); err != nil {
				t.Errorf("ParseForm: %v", err)
				w.WriteHeader(http.StatusBadRequest)
				return
			}
			if r.Form.Get("grant_type") != "refresh_token" ||
				r.Form.Get("client_id") != clientID.String() ||
				r.Form.Get("refresh_token") != "synthetic-refresh" ||
				r.Form.Get("scope") != "Calendars.ReadWrite Contacts.Read Mail.ReadWrite Mail.Send MailboxSettings.Read User.Read offline_access" {
				t.Errorf("unexpected refresh form: %v", r.Form)
				w.WriteHeader(http.StatusBadRequest)
				return
			}
			w.Header().Set("Content-Type", "application/json")
			_, _ = w.Write([]byte(`{"token_type":"Bearer","expires_in":3600,"access_token":"synthetic-access-refreshed","refresh_token":"synthetic-refresh-rotated","scope":"Calendars.ReadWrite Contacts.Read Mail.ReadWrite Mail.Send MailboxSettings.Read User.Read offline_access"}`))
		}))
		defer srv.Close()

		tokenURL, _ := url.Parse(srv.URL + "/token")
		resp, err := auth.Refresh(context.Background(), auth.RefreshRequest{
			ClientID:     clientID,
			Endpoints:    config.Endpoints{Token: tokenURL},
			HTTPClient:   srv.Client(),
			RefreshToken: rt,
		})
		if err != nil {
			t.Fatalf("Refresh: %v", err)
		}
		hdr, err := resp.AccessToken.AuthorizationHeader()
		if err != nil || hdr != "Bearer synthetic-access-refreshed" {
			t.Fatalf("unexpected refreshed access token header: %q err=%v", hdr, err)
		}
	})

	t.Run("redirects on token endpoint are never followed", func(t *testing.T) {
		t.Parallel()

		followed := false
		target := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
			followed = true
			w.WriteHeader(http.StatusOK)
		}))
		defer target.Close()

		srv := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			http.Redirect(w, r, target.URL+"/steal", http.StatusFound)
		}))
		defer srv.Close()

		tokenURL, _ := url.Parse(srv.URL + "/token")
		_, err := auth.Refresh(context.Background(), auth.RefreshRequest{
			ClientID:     clientID,
			Endpoints:    config.Endpoints{Token: tokenURL},
			HTTPClient:   srv.Client(),
			RefreshToken: rt,
		})
		if !errors.Is(err, auth.ErrServiceUnavailable) {
			t.Fatalf("err = %v, want ErrServiceUnavailable", err)
		}
		if followed {
			t.Fatalf("redirect on token endpoint must never be followed")
		}
	})
}

const (
	currentScopeForm         = "Calendars.ReadWrite Contacts.Read Mail.ReadWrite Mail.Send MailboxSettings.Read User.Read offline_access"
	withoutContactsScopeForm = "Calendars.ReadWrite Mail.ReadWrite Mail.Send MailboxSettings.Read User.Read offline_access"
	legacyScopeForm          = "Calendars.ReadWrite Mail.ReadWrite Mail.Send User.Read offline_access"
)

// scopeRecordingServer answers each refresh by the scope it asked for and
// records the scopes in order.
func scopeRecordingServer(t *testing.T, respond func(scope string, w http.ResponseWriter)) (*httptest.Server, func() []string) {
	t.Helper()
	var mu sync.Mutex
	var scopes []string
	srv := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if err := r.ParseForm(); err != nil {
			w.WriteHeader(http.StatusBadRequest)
			return
		}
		scope := r.Form.Get("scope")
		mu.Lock()
		scopes = append(scopes, scope)
		mu.Unlock()
		respond(scope, w)
	}))
	t.Cleanup(srv.Close)
	return srv, func() []string {
		mu.Lock()
		defer mu.Unlock()
		return append([]string(nil), scopes...)
	}
}

func refreshWith(t *testing.T, srv *httptest.Server, scope config.PermissionScope) (auth.TokenResponse, error) {
	t.Helper()
	clientID, _ := shared.ParseUUID("00000000-0000-0000-0000-000000000001")
	rt, _ := auth.NewRefreshToken("synthetic-refresh")
	tokenURL, _ := url.Parse(srv.URL + "/token")
	return auth.Refresh(context.Background(), auth.RefreshRequest{
		ClientID:     clientID,
		Endpoints:    config.Endpoints{Token: tokenURL},
		Scope:        scope,
		HTTPClient:   srv.Client(),
		RefreshToken: rt,
	})
}

func writeInvalidGrant(w http.ResponseWriter) {
	w.WriteHeader(http.StatusBadRequest)
	_, _ = w.Write([]byte(`{"error":"invalid_grant"}`))
}

func writeToken(w http.ResponseWriter, scope string) {
	w.Header().Set("Content-Type", "application/json")
	_, _ = w.Write([]byte(`{"token_type":"Bearer","expires_in":3600,"access_token":"synthetic-access-refreshed","refresh_token":"synthetic-refresh-rotated","scope":"` + scope + `"}`))
}

func TestRefresh_FirstAskForMailboxSettingsReadAndSendItOnce(t *testing.T) {
	t.Parallel()

	srv, recorded := scopeRecordingServer(t, func(scope string, w http.ResponseWriter) { writeToken(w, scope) })
	if _, err := refreshWith(t, srv, config.PermissionCurrent); err != nil {
		t.Fatalf("Refresh: %v", err)
	}
	if got := recorded(); len(got) != 1 || got[0] != currentScopeForm {
		t.Fatalf("scopes requested = %q, want one request for %q", got, currentScopeForm)
	}
}

func TestRefresh_DropsContactsReadFirstWhenTheTokenPredatesIt(t *testing.T) {
	t.Parallel()

	for name, scope := range map[string]config.PermissionScope{"unset": 0, "current": config.PermissionCurrent} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			srv, recorded := scopeRecordingServer(t, func(scope string, w http.ResponseWriter) {
				if scope == currentScopeForm {
					writeInvalidGrant(w)
					return
				}
				writeToken(w, scope)
			})
			resp, err := refreshWith(t, srv, scope)
			if err != nil {
				t.Fatalf("Refresh: %v", err)
			}
			if resp.Scope != withoutContactsScopeForm {
				t.Fatalf("granted scope = %q, want the scopes without Contacts.Read", resp.Scope)
			}
			if got := recorded(); len(got) != 2 || got[0] != currentScopeForm || got[1] != withoutContactsScopeForm {
				t.Fatalf("scopes requested = %q, want the current scopes, then the set without Contacts.Read once", got)
			}
		})
	}
}

func TestRefresh_DropsMailboxSettingsReadSecondWhenTheTokenPredatesIt(t *testing.T) {
	t.Parallel()

	srv, recorded := scopeRecordingServer(t, func(scope string, w http.ResponseWriter) {
		if scope == currentScopeForm || scope == withoutContactsScopeForm {
			writeInvalidGrant(w)
			return
		}
		writeToken(w, scope)
	})
	resp, err := refreshWith(t, srv, config.PermissionCurrent)
	if err != nil {
		t.Fatalf("Refresh: %v", err)
	}
	if resp.Scope != legacyScopeForm {
		t.Fatalf("granted scope = %q, want the legacy scopes", resp.Scope)
	}
	want := []string{currentScopeForm, withoutContactsScopeForm, legacyScopeForm}
	if got := recorded(); !slices.Equal(got, want) {
		t.Fatalf("scopes requested = %q, want %q in order", got, want)
	}
}

func TestRefresh_DoesNotFallBackAgainWhenTheLegacyRetryAlsoFails(t *testing.T) {
	t.Parallel()

	srv, recorded := scopeRecordingServer(t, func(_ string, w http.ResponseWriter) { writeInvalidGrant(w) })
	_, err := refreshWith(t, srv, config.PermissionCurrent)
	if !errors.Is(err, auth.ErrSignInExpired) {
		t.Fatalf("err = %v, want ErrSignInExpired", err)
	}
	want := []string{currentScopeForm, withoutContactsScopeForm, legacyScopeForm}
	if got := recorded(); !slices.Equal(got, want) {
		t.Fatalf("requests = %q, want exactly the first ask and each fallback once, in order", got)
	}
}

func TestRefresh_StopsFallingBackAtTheFirstFailureThatIsNotInvalidGrant(t *testing.T) {
	t.Parallel()

	srv, recorded := scopeRecordingServer(t, func(scope string, w http.ResponseWriter) {
		if scope == currentScopeForm {
			writeInvalidGrant(w)
			return
		}
		w.WriteHeader(http.StatusInternalServerError)
	})
	_, err := refreshWith(t, srv, config.PermissionCurrent)
	if !errors.Is(err, auth.ErrServiceUnavailable) {
		t.Fatalf("err = %v, want ErrServiceUnavailable", err)
	}
	if got := recorded(); len(got) != 2 {
		t.Fatalf("requests = %q, want the first ask and one fallback, never the legacy set", got)
	}
}

func TestRefresh_DoesNotFallBackForOtherFailuresOrScopes(t *testing.T) {
	t.Parallel()

	for name, tc := range map[string]struct {
		scope   config.PermissionScope
		respond func(w http.ResponseWriter)
		want    error
	}{
		"server error": {config.PermissionCurrent, func(w http.ResponseWriter) { w.WriteHeader(http.StatusInternalServerError) }, auth.ErrServiceUnavailable},
		"invalid_scope": {config.PermissionCurrent, func(w http.ResponseWriter) {
			w.WriteHeader(http.StatusBadRequest)
			_, _ = w.Write([]byte(`{"error":"invalid_scope"}`))
		}, auth.ErrServiceUnavailable},
		"invalid_client": {config.PermissionCurrent, func(w http.ResponseWriter) {
			w.WriteHeader(http.StatusBadRequest)
			_, _ = w.Write([]byte(`{"error":"invalid_client"}`))
		}, auth.ErrServiceUnavailable},
		"explicit mail scope":     {config.PermissionMailReadWrite, writeInvalidGrant, auth.ErrSignInExpired},
		"explicit calendar scope": {config.PermissionCalendarReadWrite, writeInvalidGrant, auth.ErrSignInExpired},
		"explicit send scope":     {config.PermissionSendMail, writeInvalidGrant, auth.ErrSignInExpired},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			srv, recorded := scopeRecordingServer(t, func(_ string, w http.ResponseWriter) { tc.respond(w) })
			_, err := refreshWith(t, srv, tc.scope)
			if !errors.Is(err, tc.want) {
				t.Fatalf("err = %v, want %v", err, tc.want)
			}
			if got := recorded(); len(got) != 1 || got[0] != currentScopeForm {
				t.Fatalf("requests = %q, want a single request with the current scopes", got)
			}
		})
	}
}
