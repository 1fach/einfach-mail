package auth

import (
	"context"
	"errors"
	"net/http"
	"testing"
)

type fakeTokens struct {
	token     string
	refreshes int
}

func (f *fakeTokens) Token(context.Context) (string, error) { return f.token, nil }

func (f *fakeTokens) Refresh(context.Context) (string, error) {
	f.refreshes++
	f.token = "refreshed"
	return f.token, nil
}

func TestBasic_RequiresHTTPS(t *testing.T) {
	t.Parallel()
	b, err := NewBasic("user", []byte("pw"))
	if err != nil {
		t.Fatal(err)
	}
	plain, _ := http.NewRequest(http.MethodPost, "http://mail.example.test/EWS/Exchange.asmx", nil)
	if err := b.Authorize(context.Background(), plain); !errors.Is(err, ErrInsecureTransport) {
		t.Fatalf("plain http: %v", err)
	}
	secure, _ := http.NewRequest(http.MethodPost, "https://mail.example.test/EWS/Exchange.asmx", nil)
	if err := b.Authorize(context.Background(), secure); err != nil {
		t.Fatal(err)
	}
	if got := secure.Header.Get("Authorization"); got != "Basic dXNlcjpwdw==" {
		t.Fatalf("Authorization = %q", got)
	}
	retry, err := b.Renew(context.Background(), &http.Response{Header: http.Header{}})
	if retry || !errors.Is(err, ErrAuthFailed) {
		t.Fatalf("Renew = %v, %v", retry, err)
	}
}

func TestBearer_RenewRefreshesOnce(t *testing.T) {
	t.Parallel()
	tokens := &fakeTokens{token: "initial"}
	b := NewBearer(tokens)
	req, _ := http.NewRequest(http.MethodPost, "https://mail.example.test/EWS/Exchange.asmx", nil)
	if err := b.Authorize(context.Background(), req); err != nil || req.Header.Get("Authorization") != "Bearer initial" {
		t.Fatalf("Authorize: %v %q", err, req.Header.Get("Authorization"))
	}
	retry, err := b.Renew(context.Background(), &http.Response{Header: http.Header{}})
	if !retry || err != nil || tokens.refreshes != 1 {
		t.Fatalf("Renew = %v, %v (refreshes %d)", retry, err, tokens.refreshes)
	}
}

func TestBearer_RenewStopsOnRevokedGrant(t *testing.T) {
	t.Parallel()
	tokens := &fakeTokens{token: "initial"}
	resp := &http.Response{Header: http.Header{"X-Ms-Diagnostics": {`2000001;reason="x";error_category="invalid_grant"`}}}
	retry, err := NewBearer(tokens).Renew(context.Background(), resp)
	if retry || !errors.Is(err, ErrGrantRevoked) || tokens.refreshes != 0 {
		t.Fatalf("Renew = %v, %v (refreshes %d)", retry, err, tokens.refreshes)
	}
}
