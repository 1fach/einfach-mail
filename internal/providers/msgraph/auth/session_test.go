package auth_test

import (
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"net/url"
	"sync/atomic"
	"testing"
	"time"

	"einfach-mail/internal/domain/shared"
	"einfach-mail/internal/persistence/crypto"
	"einfach-mail/internal/providers/msgraph/auth"
	"einfach-mail/internal/providers/msgraph/config"
)

func TestTokenSession_ADR0041RotationPendingAndMismatchBlocking(t *testing.T) {
	t.Parallel()

	clientID, _ := shared.ParseUUID("00000000-0000-0000-0000-000000000001")
	expectedAccount, _ := shared.NewAccountID("account-expected")
	wrongAccount, _ := shared.NewAccountID("account-wrong")
	initialRT, _ := auth.NewRefreshToken("refresh-v1")
	rotatedRT, _ := auth.NewRefreshToken("refresh-v2")

	var refreshCalls atomic.Int32
	tokenSrv := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		call := refreshCalls.Add(1)
		_ = r.ParseForm()
		if call == 1 && r.Form.Get("refresh_token") != "refresh-v1" {
			t.Errorf("call 1 expected refresh-v1, got %q", r.Form.Get("refresh_token"))
		}
		if call == 2 && r.Form.Get("refresh_token") != "refresh-v2" {
			t.Errorf("call 2 expected rotated refresh-v2 across restart, got %q", r.Form.Get("refresh_token"))
		}
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"token_type":"Bearer","expires_in":3600,"access_token":"access-rotated","refresh_token":"refresh-v2"}`))
	}))
	defer tokenSrv.Close()

	tokenURL, _ := url.Parse(tokenSrv.URL + "/token")
	endpoints := config.Endpoints{Token: tokenURL}

	secrets := crypto.NewFakeSecretStore()
	credStore, _ := auth.NewCredentialStore(secrets, "")
	// Seed a previously verified credential for account-expected.
	if err := credStore.Save(auth.VerifiedIdentity(expectedAccount), initialRT); err != nil {
		t.Fatalf("seed credential: %v", err)
	}

	session1, _ := auth.NewTokenSession(credStore)

	// Step 1: Restore rotates refresh token, persists pending identity BEFORE /me, then /me returns wrong account.
	var savedBeforeMe auth.SavedRefreshToken
	_, _, err := session1.Restore(context.Background(), auth.RestoreRequest{
		ClientID:   clientID,
		Endpoints:  endpoints,
		HTTPClient: tokenSrv.Client(),
		Verify: func(_ context.Context, _ *auth.AccessToken) (shared.AccountID, error) {
			loaded, ok, loadErr := credStore.Load()
			if loadErr != nil || !ok {
				t.Fatalf("credential missing during /me verification: ok=%v err=%v", ok, loadErr)
			}
			savedBeforeMe = loaded
			return wrongAccount, nil
		},
	})
	if !errors.Is(err, auth.ErrAccountMismatch) {
		t.Fatalf("Restore mismatch err = %v, want ErrAccountMismatch", err)
	}

	// Verify rotated token was persisted as pending BEFORE /me with prior expected ID preserved.
	if _, verified := savedBeforeMe.AccountID(); verified {
		t.Fatalf("pending credential must not expose verified account ID before /me confirms")
	}
	gotExpected, hasExpected := savedBeforeMe.ExpectedAccountID()
	if !hasExpected || gotExpected.Value() != expectedAccount.Value() {
		t.Fatalf("pending credential lost expected account ID")
	}
	if !savedBeforeMe.Token().Equal(rotatedRT) {
		t.Fatalf("pending credential did not save rotated refresh token before /me")
	}

	// Step 2: Simulate process restart with a fresh TokenSession backed by the same CredentialStore.
	session2, _ := auth.NewTokenSession(credStore)

	// Unverified saved ID must NOT be exposed to callers.
	if _, ok, err := session2.SavedVerifiedAccountID(); err != nil || ok {
		t.Fatalf("SavedVerifiedAccountID on pending credential = (_, %v, %v), want (_, false, nil)", ok, err)
	}

	// Replacement sign-in and sign-out MUST be blocked while identity remains unverified (ADR 0041).
	if err := session2.CanReplaceSavedCredential(shared.Some(wrongAccount)); !errors.Is(err, auth.ErrSavedAccountIdentityUnavailable) {
		t.Fatalf("CanReplaceSavedCredential err = %v, want ErrSavedAccountIdentityUnavailable", err)
	}
	if err := session2.SignOut(); !errors.Is(err, auth.ErrSavedAccountIdentityUnavailable) {
		t.Fatalf("SignOut on pending credential err = %v, want ErrSavedAccountIdentityUnavailable", err)
	}

	// Step 3: Subsequent restore uses the rotated refresh-v2 token and succeeds when /me confirms expectedAccount.
	res, ok, err := session2.Restore(context.Background(), auth.RestoreRequest{
		ClientID:   clientID,
		Endpoints:  endpoints,
		HTTPClient: tokenSrv.Client(),
		Verify: func(_ context.Context, _ *auth.AccessToken) (shared.AccountID, error) {
			return expectedAccount, nil
		},
	})
	if err != nil || !ok || res.AccountID.Value() != expectedAccount.Value() {
		t.Fatalf("second Restore = (%v, %v, %v), want verified expectedAccount", res.AccountID, ok, err)
	}
	verifiedID, ok, err := session2.SavedVerifiedAccountID()
	if err != nil || !ok || verifiedID.Value() != expectedAccount.Value() {
		t.Fatalf("SavedVerifiedAccountID after verified restore = (%v, %v, %v)", verifiedID, ok, err)
	}
}

func TestTokenSession_Separate401Vs403Invalidation(t *testing.T) {
	t.Parallel()

	clientID, _ := shared.ParseUUID("00000000-0000-0000-0000-000000000001")
	accountID, _ := shared.NewAccountID("account-1")
	rt, _ := auth.NewRefreshToken("refresh-1")

	var refreshCount atomic.Int32
	tokenSrv := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		n := refreshCount.Add(1)
		w.Header().Set("Content-Type", "application/json")
		if n == 1 {
			_, _ = w.Write([]byte(`{"token_type":"Bearer","expires_in":3600,"access_token":"access-refreshed-2"}`))
			return
		}
		_, _ = w.Write([]byte(`{"token_type":"Bearer","expires_in":3600,"access_token":"access-refreshed-3"}`))
	}))
	defer tokenSrv.Close()

	tokenURL, _ := url.Parse(tokenSrv.URL + "/token")
	endpoints := config.Endpoints{Token: tokenURL}
	now := time.Date(2030, 1, 7, 10, 0, 0, 0, time.UTC)

	secrets := crypto.NewFakeSecretStore()
	credStore, _ := auth.NewCredentialStore(secrets, "")
	session, _ := auth.NewTokenSession(credStore)
	session.WithClock(func() time.Time { return now })

	tok1, _ := auth.NewAccessToken("access-initial-1", now, time.Hour)
	if err := session.CommitNewConnection(accountID, tok1, rt); err != nil {
		t.Fatalf("CommitNewConnection: %v", err)
	}

	// HTTP 403 (AccessDenied) MUST NOT invalidate the cached access token.
	if invalidated := session.HandleGraphAuthStatus(accountID, tok1, http.StatusForbidden); invalidated {
		t.Fatalf("HTTP 403 must not invalidate cached access token")
	}
	ensureReq := auth.EnsureTokenRequest{
		AccountID:  accountID,
		ClientID:   clientID,
		Endpoints:  endpoints,
		HTTPClient: tokenSrv.Client(),
	}
	got, err := session.EnsureAccessToken(context.Background(), ensureReq)
	if err != nil || got != tok1 {
		t.Fatalf("expected cached tok1 to remain active after 403")
	}
	if refreshCount.Load() != 0 {
		t.Fatalf("expected zero refreshes after 403, got %d", refreshCount.Load())
	}

	// HTTP 401 (AccessTokenRejected) MUST invalidate the current access token so next call refreshes.
	if invalidated := session.HandleGraphAuthStatus(accountID, tok1, http.StatusUnauthorized); !invalidated {
		t.Fatalf("HTTP 401 must invalidate current access token")
	}
	tok2, err := session.EnsureAccessToken(context.Background(), ensureReq)
	if err != nil || tok2 == tok1 {
		t.Fatalf("expected refreshed token after 401 invalidation, err=%v", err)
	}
	if refreshCount.Load() != 1 {
		t.Fatalf("expected 1 refresh after 401, got %d", refreshCount.Load())
	}

	// A stale 401 referencing the already-replaced tok1 MUST NOT invalidate tok2.
	if invalidated := session.HandleGraphAuthStatus(accountID, tok1, http.StatusUnauthorized); invalidated {
		t.Fatalf("stale tok1 must not invalidate newer tok2")
	}
	stillTok2, err := session.EnsureAccessToken(context.Background(), ensureReq)
	if err != nil || stillTok2 != tok2 {
		t.Fatalf("expected tok2 to remain cached after stale 401")
	}
}
