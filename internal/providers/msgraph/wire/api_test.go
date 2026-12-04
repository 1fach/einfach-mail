package wire_test

import (
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"net/url"
	"testing"
	"time"

	"einfach-mail/internal/providers/msgraph/auth"
	"einfach-mail/internal/providers/msgraph/transport"
	"einfach-mail/internal/providers/msgraph/wire"
)

func syntheticToken(t *testing.T) *auth.AccessToken {
	t.Helper()
	tok, err := auth.NewAccessToken("synthetic-token", time.Date(2030, 1, 7, 10, 0, 0, 0, time.UTC), time.Hour)
	if err != nil {
		t.Fatalf("NewAccessToken: %v", err)
	}
	return tok
}

func newWireTLSFixture(t *testing.T, handler http.Handler) (*httptest.Server, *wire.API) {
	t.Helper()
	srv := httptest.NewTLSServer(handler)
	t.Cleanup(srv.Close)

	ep, err := url.Parse(srv.URL + "/v1.0/me")
	if err != nil {
		t.Fatalf("url.Parse: %v", err)
	}
	authority, err := transport.NewLoopbackAuthorityFromProfileEndpoint(ep)
	if err != nil {
		t.Fatalf("NewLoopbackAuthorityFromProfileEndpoint: %v", err)
	}
	client := transport.NewClient(transport.ClientConfig{
		HTTPTransport: srv.Client().Transport,
		Sleep:         func(context.Context, time.Duration) error { return nil },
	})
	return srv, wire.NewAPI(authority, client)
}

func TestAPI_LoadProfile(t *testing.T) {
	t.Parallel()

	srv, api := newWireTLSFixture(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/v1.0/me" {
			w.WriteHeader(http.StatusNotFound)
			return
		}
		w.WriteHeader(http.StatusOK)
		_, _ = w.Write([]byte(`{"id":"acc-1","displayName":"Ada Lovelace","mail":"ada@example.test","userPrincipalName":"ada.upn@example.test"}`))
	}))

	meURL, _ := url.Parse(srv.URL + "/v1.0/me?$select=id,displayName,mail,userPrincipalName")
	profile, err := api.LoadProfile(context.Background(), meURL, syntheticToken(t))
	if err != nil {
		t.Fatalf("LoadProfile: %v", err)
	}
	if profile.ID().Value() != "acc-1" || profile.DisplayName() != "Ada Lovelace" || profile.UserPrincipalName() != "ada.upn@example.test" {
		t.Fatalf("unexpected profile fields")
	}
	mb, ok := profile.Mailbox().Get()
	if !ok || mb.Address() != "ada@example.test" {
		t.Fatalf("unexpected mailbox: ok=%v", ok)
	}
}

func TestDecodeUserProfile_OptionalMailAndValidation(t *testing.T) {
	t.Parallel()

	// Missing mail is allowed when UPN is present (ADR 0013).
	profile, err := wire.DecodeUserProfile([]byte(`{"id":"acc-2","displayName":null,"mail":null,"userPrincipalName":"upn@example.test"}`))
	if err != nil {
		t.Fatalf("DecodeUserProfile without mail: %v", err)
	}
	if profile.Mailbox().IsSome() || profile.Label() != "upn@example.test" {
		t.Fatalf("unexpected fallback label/mailbox")
	}

	// Missing all identity labels rejected.
	if _, err := wire.DecodeUserProfile([]byte(`{"id":"acc-3"}`)); !errors.Is(err, transport.ErrInvalidRecord) {
		t.Fatalf("missing labels err = %v, want ErrInvalidRecord", err)
	}
	// Missing id rejected.
	if _, err := wire.DecodeUserProfile([]byte(`{"displayName":"No ID"}`)); !errors.Is(err, transport.ErrInvalidRecord) {
		t.Fatalf("missing id err = %v, want ErrInvalidRecord", err)
	}
}
