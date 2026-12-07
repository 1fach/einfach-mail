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

func syntheticCategories(t *testing.T, names ...string) []domainmail.CategoryName {
	t.Helper()
	out := make([]domainmail.CategoryName, 0, len(names))
	for _, raw := range names {
		name, err := domainmail.ParseCategoryName(raw)
		if err != nil {
			t.Fatal(err)
		}
		out = append(out, name)
	}
	return out
}

func TestProvider_DeclaresSetCategories(t *testing.T) {
	t.Parallel()
	p, accountID := connectWithMux(t, func(w http.ResponseWriter, _ *http.Request) { w.WriteHeader(http.StatusNotFound) }, nil)
	caps, err := p.MailCapabilities(context.Background(), accountID)
	if err != nil || !caps.Supports(domainaccount.MailActionSetCategories) {
		t.Fatalf("MailCapabilities() = %v, %v; want SetCategories supported", caps, err)
	}
}

func TestProvider_ListMasterCategoriesReadsTheV1Catalog(t *testing.T) {
	t.Parallel()
	var mu sync.Mutex
	var paths []string
	p, accountID := connectWithMux(t, func(w http.ResponseWriter, r *http.Request) {
		if !strings.HasSuffix(r.URL.Path, "/outlook/masterCategories") {
			w.WriteHeader(http.StatusNotFound)
			return
		}
		mu.Lock()
		paths = append(paths, r.Method+" "+r.URL.EscapedPath())
		mu.Unlock()
		_, _ = w.Write([]byte(`{"value":[{"id":"c1","displayName":"Red","color":"preset0"}]}`))
	}, nil)

	got, err := p.ListMasterCategories(context.Background(), accountID)
	if err != nil || len(got) != 1 || got[0].DisplayName().Value() != "Red" {
		t.Fatalf("ListMasterCategories = (%v, %v)", got, err)
	}
	mu.Lock()
	defer mu.Unlock()
	if len(paths) != 1 || paths[0] != "GET /v1.0/me/outlook/masterCategories" {
		t.Fatalf("requests = %v, want one GET on the v1.0 endpoint", paths)
	}
}

func TestProvider_ListMasterCategoriesMapsDenialAndSignIn(t *testing.T) {
	t.Parallel()
	for name, tc := range map[string]struct {
		status int
		want   error
	}{
		"403 access denied": {http.StatusForbidden, appshared.ErrAccessDenied},
		"401 sign in":       {http.StatusUnauthorized, appshared.ErrSignInRequired},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			p, accountID := connectWithMux(t, func(w http.ResponseWriter, r *http.Request) {
				if !strings.HasSuffix(r.URL.Path, "/outlook/masterCategories") {
					w.WriteHeader(http.StatusNotFound)
					return
				}
				w.WriteHeader(tc.status)
				_, _ = w.Write([]byte(`{"error":{"message":"private-name"}}`))
			}, nil)
			_, err := p.ListMasterCategories(context.Background(), accountID)
			if !errors.Is(err, tc.want) {
				t.Fatalf("error = %v, want %v", err, tc.want)
			}
			if err != nil && strings.Contains(err.Error(), "private") {
				t.Fatalf("error %q leaks the response body", err)
			}
		})
	}
}

func TestProvider_SetMessageCategoriesSendsOnePatchToTheV1Endpoint(t *testing.T) {
	t.Parallel()
	var mu sync.Mutex
	var seen []graphClassificationRequest
	p, accountID := connectWithMux(t, func(w http.ResponseWriter, r *http.Request) {
		if !strings.HasPrefix(r.URL.Path, "/v1.0/me/messages/") {
			w.WriteHeader(http.StatusNotFound)
			return
		}
		body, _ := io.ReadAll(r.Body)
		mu.Lock()
		seen = append(seen, graphClassificationRequest{r.Method, r.URL.EscapedPath(), r.Header.Get("Authorization"), string(body)})
		mu.Unlock()
		_, _ = w.Write([]byte(`{"id":"msg-1","categories":["Red","Blue"]}`))
	}, nil)
	folderID, _ := shared.NewFolderID("inbox")
	msgID, _ := shared.NewMessageID("msg-1")

	got, err := p.SetMessageCategories(context.Background(), domainmail.NewFolderReference(accountID, folderID), msgID, syntheticCategories(t, "Red", "Blue"))
	if err != nil || len(got) != 2 {
		t.Fatalf("SetMessageCategories() = (%v, %v)", got, err)
	}
	mu.Lock()
	defer mu.Unlock()
	if len(seen) != 1 {
		t.Fatalf("requests = %d, want exactly 1", len(seen))
	}
	if seen[0].method != http.MethodPatch || seen[0].path != "/v1.0/me/messages/msg-1" || strings.Contains(seen[0].path, "beta") {
		t.Fatalf("request = %s %s, want PATCH /v1.0/me/messages/msg-1", seen[0].method, seen[0].path)
	}
	if !strings.HasPrefix(seen[0].auth, "Bearer ") || seen[0].body != `{"categories":["Red","Blue"]}` {
		t.Fatalf("auth = %q, body = %q", seen[0].auth, seen[0].body)
	}
}

func TestProvider_SetMessageCategoriesClassifiesEveryOutcomeAndNeverRetries(t *testing.T) {
	t.Parallel()
	tests := []struct {
		name   string
		status int
		body   string
		want   error // nil means success
	}{
		{"200 echo confirms", http.StatusOK, `{"categories":["red"]}`, nil},
		{"200 echoing other categories is uncertain", http.StatusOK, `{"categories":["Blue"]}`, appmail.ErrMessageUpdateOutcomeUnknown},
		{"200 without the field is uncertain", http.StatusOK, `{"id":"msg-1"}`, appmail.ErrMessageUpdateOutcomeUnknown},
		{"403 access denied", http.StatusForbidden, `{"error":{"code":"ErrorAccessDenied"}}`, appshared.ErrAccessDenied},
		{"429 rate limited", http.StatusTooManyRequests, "", &appshared.RateLimitedError{}},
		{"408 timeout is uncertain", http.StatusRequestTimeout, "", appmail.ErrMessageUpdateOutcomeUnknown},
		{"500 is uncertain", http.StatusInternalServerError, "", appmail.ErrMessageUpdateOutcomeUnknown},
		{"400 is a definite service failure", http.StatusBadRequest, `{"error":{"message":"private-name"}}`, appshared.ErrServiceUnavailable},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			var mu sync.Mutex
			hits := 0
			p, accountID := connectWithMux(t, func(w http.ResponseWriter, r *http.Request) {
				if r.Method != http.MethodPatch {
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
			folderID, _ := shared.NewFolderID("inbox")
			msgID, _ := shared.NewMessageID("msg-1")

			_, err := p.SetMessageCategories(context.Background(), domainmail.NewFolderReference(accountID, folderID), msgID, syntheticCategories(t, "Red"))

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
			if err != nil && (strings.Contains(err.Error(), "private") || strings.Contains(err.Error(), "Red")) {
				t.Fatalf("error %q leaks the response body or a category name", err)
			}
			mu.Lock()
			defer mu.Unlock()
			if hits != 1 {
				t.Fatalf("server saw %d requests, want 1: a categories write is never replayed", hits)
			}
		})
	}
}
