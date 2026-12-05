package transport_test

import (
	"context"
	"errors"
	"io"
	"net/http"
	"strings"
	"testing"

	"einfach-mail/internal/providers/msgraph/transport"
)

func TestAuthority_TranslateExchangeIDsURL(t *testing.T) {
	t.Parallel()
	got, err := mustProdAuthority(t).TranslateExchangeIDsURL()
	if err != nil {
		t.Fatalf("TranslateExchangeIDsURL: %v", err)
	}
	if want := "https://graph.microsoft.com/v1.0/me/translateExchangeIds"; got.Raw() != want {
		t.Fatalf("URL = %q, want %q", got.Raw(), want)
	}
}

// The translation is a read, so it asks for no ImmutableId preference: that
// header would not change the ids it is asked to convert.
func TestClient_TranslateIDsPostsJSONWithoutPrefer(t *testing.T) {
	t.Parallel()
	var method, prefer, contentType, body string
	_, authority, client := newTLSFixture(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		raw, _ := io.ReadAll(r.Body)
		method, prefer, contentType, body = r.Method, r.Header.Get("Prefer"), r.Header.Get("Content-Type"), string(raw)
		_, _ = w.Write([]byte(`{"value":[{"sourceId":"a","targetId":"b"}]}`))
	}))
	target, err := authority.TranslateExchangeIDsURL()
	if err != nil {
		t.Fatalf("TranslateExchangeIDsURL: %v", err)
	}
	req := transport.PostJSONRequest{Operation: transport.PostTranslateExchangeIDs, URL: target, Body: []byte(`{"inputIds":["a"]}`)}
	got, err := client.PostJSON(context.Background(), req, syntheticAccessToken(t))
	if err != nil {
		t.Fatalf("PostJSON: %v", err)
	}
	if method != http.MethodPost || prefer != "" || !strings.HasPrefix(contentType, "application/json") || body != `{"inputIds":["a"]}` {
		t.Fatalf("method=%q Prefer=%q Content-Type=%q body=%q", method, prefer, contentType, body)
	}
	if string(got) != `{"value":[{"sourceId":"a","targetId":"b"}]}` {
		t.Fatalf("response body = %q", got)
	}
}

func TestClient_TranslateIDsClassifiesFailures(t *testing.T) {
	t.Parallel()
	for name, tc := range map[string]struct {
		status int
		want   error
	}{
		"401":      {http.StatusUnauthorized, transport.ErrAccessTokenRejected},
		"403":      {http.StatusForbidden, transport.ErrAccessDenied},
		"429":      {http.StatusTooManyRequests, transport.ErrRateLimited},
		"400":      {http.StatusBadRequest, transport.ErrTransport},
		"500":      {http.StatusInternalServerError, transport.ErrTransport},
		"redirect": {http.StatusFound, transport.ErrTransport},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			_, authority, client := newTLSFixture(t, http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
				w.Header().Set("Retry-After", "1")
				w.WriteHeader(tc.status)
				_, _ = w.Write([]byte(`{"error":{"message":"canary-id-text"}}`))
			}))
			target, _ := authority.TranslateExchangeIDsURL()
			req := transport.PostJSONRequest{Operation: transport.PostTranslateExchangeIDs, URL: target, Body: []byte(`{}`)}
			_, err := client.PostJSON(context.Background(), req, syntheticAccessToken(t))
			if !errors.Is(err, tc.want) {
				t.Fatalf("error = %v, want %v", err, tc.want)
			}
			if strings.Contains(err.Error(), "canary-id-text") {
				t.Fatalf("error leaks the server's message: %q", err)
			}
		})
	}
}

// A translation is not a write: a 429 is not retried here, and an uncertain
// outcome is a plain transport failure, not a write-outcome-unknown marker.
func TestClient_TranslateIDsSendsOnce(t *testing.T) {
	t.Parallel()
	var calls int
	_, authority, client := newTLSFixture(t, http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		calls++
		w.WriteHeader(http.StatusInternalServerError)
	}))
	target, _ := authority.TranslateExchangeIDsURL()
	req := transport.PostJSONRequest{Operation: transport.PostTranslateExchangeIDs, URL: target, Body: []byte(`{}`)}
	_, _ = client.PostJSON(context.Background(), req, syntheticAccessToken(t))
	if calls != 1 {
		t.Fatalf("server saw %d requests, want 1", calls)
	}
}
