package provider_test

import (
	"context"
	"errors"
	"io"
	"net/http"
	"strings"
	"sync"
	"testing"

	appmail "einfach-mail/internal/application/mail"
	appshared "einfach-mail/internal/application/shared"
	domainaccount "einfach-mail/internal/domain/account"
	domainmail "einfach-mail/internal/domain/mail"
	"einfach-mail/internal/domain/shared"
)

// graphDeleteRequest is what the synthetic server saw for permanentDelete.
type graphDeleteRequest struct {
	method, path, auth, contentType string
	body                            string
}

func TestProvider_PermanentDeleteSendsOnePostToTheV1Endpoint(t *testing.T) {
	t.Parallel()
	var mu sync.Mutex
	var seen []graphDeleteRequest
	p, accountID := connectWithMux(t, func(w http.ResponseWriter, r *http.Request) {
		if !strings.Contains(r.URL.Path, "permanentDelete") {
			w.WriteHeader(http.StatusNotFound)
			return
		}
		body, _ := io.ReadAll(r.Body)
		mu.Lock()
		seen = append(seen, graphDeleteRequest{
			method: r.Method, path: r.URL.EscapedPath(), auth: r.Header.Get("Authorization"),
			contentType: r.Header.Get("Content-Type"), body: string(body),
		})
		mu.Unlock()
		w.WriteHeader(http.StatusNoContent)
	}, nil)
	folderID, _ := shared.NewFolderID("deleted-folder")
	msgID, _ := shared.NewMessageID("msg-1")

	if err := p.PermanentDeleteMessage(context.Background(), domainmail.NewFolderReference(accountID, folderID), msgID); err != nil {
		t.Fatalf("PermanentDeleteMessage() error = %v", err)
	}

	mu.Lock()
	defer mu.Unlock()
	if len(seen) != 1 {
		t.Fatalf("requests = %d, want exactly 1", len(seen))
	}
	got := seen[0]
	if got.method != http.MethodPost || got.path != "/v1.0/me/messages/msg-1/permanentDelete" {
		t.Fatalf("request = %s %s, want POST /v1.0/me/messages/msg-1/permanentDelete (v1.0 only, never beta)", got.method, got.path)
	}
	if !strings.HasPrefix(got.auth, "Bearer ") {
		t.Fatalf("Authorization = %q, want a bearer token", got.auth)
	}
	if got.body != "" {
		t.Fatalf("permanentDelete takes no body, sent %d bytes", len(got.body))
	}
}

func TestProvider_PermanentDeleteClassifiesEveryOutcomeAndNeverRetries(t *testing.T) {
	t.Parallel()
	tests := []struct {
		name   string
		status int
		body   string
		want   error // nil means success
	}{
		{"204 confirmed", http.StatusNoContent, "", nil},
		{"404 already gone or moved is a definite failure", http.StatusNotFound, `{"error":{"code":"ErrorItemNotFound"}}`, appmail.ErrMessageChanged},
		{"403 access denied", http.StatusForbidden, `{"error":{"code":"ErrorAccessDenied"}}`, appshared.ErrAccessDenied},
		{"429 rate limited before the write", http.StatusTooManyRequests, "", &appshared.RateLimitedError{}},
		{"408 timeout is uncertain", http.StatusRequestTimeout, "", appmail.ErrPermanentDeleteOutcomeUnknown},
		{"500 is uncertain", http.StatusInternalServerError, `{"error":{"code":"generalException"}}`, appmail.ErrPermanentDeleteOutcomeUnknown},
		{"503 is uncertain", http.StatusServiceUnavailable, "", appmail.ErrPermanentDeleteOutcomeUnknown},
		{"200 instead of 204 is uncertain", http.StatusOK, `{"id":"x"}`, appmail.ErrPermanentDeleteOutcomeUnknown},
		{"302 redirect is uncertain", http.StatusFound, "", appmail.ErrPermanentDeleteOutcomeUnknown},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			var mu sync.Mutex
			hits := 0
			p, accountID := connectWithMux(t, func(w http.ResponseWriter, r *http.Request) {
				if !strings.HasSuffix(r.URL.Path, "/permanentDelete") {
					w.WriteHeader(http.StatusNotFound)
					return
				}
				mu.Lock()
				hits++
				mu.Unlock()
				w.Header().Set("Content-Type", "application/json")
				w.Header().Set("Retry-After", "0")
				w.WriteHeader(tc.status)
				_, _ = w.Write([]byte(tc.body))
			}, nil)
			folderID, _ := shared.NewFolderID("deleted-folder")
			msgID, _ := shared.NewMessageID("msg-1")

			err := p.PermanentDeleteMessage(context.Background(), domainmail.NewFolderReference(accountID, folderID), msgID)

			var rateLimited *appshared.RateLimitedError
			switch {
			case tc.want == nil:
				if err != nil {
					t.Fatalf("error = %v, want success", err)
				}
			case errors.As(tc.want, &rateLimited):
				if !errors.As(err, &rateLimited) {
					t.Fatalf("error = %v, want a rate limit error", err)
				}
			case !errors.Is(err, tc.want):
				t.Fatalf("error = %v, want %v", err, tc.want)
			}
			mu.Lock()
			defer mu.Unlock()
			if hits != 1 {
				t.Fatalf("server saw %d requests, want 1: an uncertain permanent delete is never replayed", hits)
			}
		})
	}
}

func TestProvider_PermanentDeleteConnectionDropAfterDispatchIsUncertain(t *testing.T) {
	t.Parallel()
	var mu sync.Mutex
	hits := 0
	p, accountID := connectWithMux(t, func(w http.ResponseWriter, r *http.Request) {
		if !strings.HasSuffix(r.URL.Path, "/permanentDelete") {
			w.WriteHeader(http.StatusNotFound)
			return
		}
		mu.Lock()
		hits++
		mu.Unlock()
		conn, _, err := w.(http.Hijacker).Hijack()
		if err != nil {
			t.Error(err)
			return
		}
		_ = conn.Close()
	}, nil)
	folderID, _ := shared.NewFolderID("deleted-folder")
	msgID, _ := shared.NewMessageID("msg-1")

	err := p.PermanentDeleteMessage(context.Background(), domainmail.NewFolderReference(accountID, folderID), msgID)

	if !errors.Is(err, appmail.ErrPermanentDeleteOutcomeUnknown) {
		t.Fatalf("error = %v, want an unknown outcome", err)
	}
	mu.Lock()
	defer mu.Unlock()
	if hits != 1 {
		t.Fatalf("server saw %d requests, want 1", hits)
	}
}

func TestProvider_PermanentDeleteIsADeclaredCapability(t *testing.T) {
	t.Parallel()
	p, accountID := connectWithMux(t, func(w http.ResponseWriter, _ *http.Request) { w.WriteHeader(http.StatusNotFound) }, nil)
	caps, err := p.MailCapabilities(context.Background(), accountID)
	if err != nil || !caps.Supports(domainaccount.MailActionPermanentDelete) {
		t.Fatalf("MailCapabilities() = %v, %v; want PermanentDelete supported", caps, err)
	}
}
