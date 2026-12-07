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

type graphClassificationRequest struct{ method, path, auth, body string }

func syntheticClassificationOverride(t *testing.T, name shared.Option[string], classifyAs domainmail.InferenceClassification) domainmail.SenderClassificationOverride {
	t.Helper()
	sender, err := domainmail.ParseRecipient("sender@example.test")
	if err != nil {
		t.Fatal(err)
	}
	override, err := domainmail.NewSenderClassificationOverride(sender, name, classifyAs)
	if err != nil {
		t.Fatal(err)
	}
	return override
}

func TestProvider_SetMessageInferenceClassificationSendsOnePatchToTheV1Endpoint(t *testing.T) {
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
		_, _ = w.Write([]byte(`{"id":"msg-1","inferenceClassification":"other"}`))
	}, nil)
	folderID, _ := shared.NewFolderID("inbox")
	msgID, _ := shared.NewMessageID("msg-1")

	got, err := p.SetMessageInferenceClassification(context.Background(), domainmail.NewFolderReference(accountID, folderID), msgID, domainmail.InferenceClassificationOther)
	if err != nil || got != domainmail.InferenceClassificationOther {
		t.Fatalf("SetMessageInferenceClassification() = (%v, %v)", got, err)
	}
	mu.Lock()
	defer mu.Unlock()
	if len(seen) != 1 {
		t.Fatalf("requests = %d, want exactly 1", len(seen))
	}
	if seen[0].method != http.MethodPatch || seen[0].path != "/v1.0/me/messages/msg-1" || strings.Contains(seen[0].path, "beta") {
		t.Fatalf("request = %s %s, want PATCH /v1.0/me/messages/msg-1", seen[0].method, seen[0].path)
	}
	if !strings.HasPrefix(seen[0].auth, "Bearer ") || seen[0].body != `{"inferenceClassification":"other"}` {
		t.Fatalf("auth = %q, body = %q", seen[0].auth, seen[0].body)
	}
}

func TestProvider_SetMessageInferenceClassificationClassifiesEveryOutcomeAndNeverRetries(t *testing.T) {
	t.Parallel()
	tests := []struct {
		name   string
		status int
		body   string
		want   error // nil means success
	}{
		{"200 echo confirms", http.StatusOK, `{"inferenceClassification":"other"}`, nil},
		{"200 echoing the old value is uncertain", http.StatusOK, `{"inferenceClassification":"focused"}`, appmail.ErrMessageUpdateOutcomeUnknown},
		{"200 without the field is uncertain", http.StatusOK, `{"id":"msg-1"}`, appmail.ErrMessageUpdateOutcomeUnknown},
		{"403 access denied", http.StatusForbidden, `{"error":{"code":"ErrorAccessDenied"}}`, appshared.ErrAccessDenied},
		{"429 rate limited", http.StatusTooManyRequests, "", &appshared.RateLimitedError{}},
		{"408 timeout is uncertain", http.StatusRequestTimeout, "", appmail.ErrMessageUpdateOutcomeUnknown},
		{"500 is uncertain", http.StatusInternalServerError, "", appmail.ErrMessageUpdateOutcomeUnknown},
		{"400 is a definite service failure", http.StatusBadRequest, `{"error":{"message":"private-subject"}}`, appshared.ErrServiceUnavailable},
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

			_, err := p.SetMessageInferenceClassification(context.Background(), domainmail.NewFolderReference(accountID, folderID), msgID, domainmail.InferenceClassificationOther)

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
			if err != nil && strings.Contains(err.Error(), "private") {
				t.Fatalf("error %q leaks the response body", err)
			}
			mu.Lock()
			defer mu.Unlock()
			if hits != 1 {
				t.Fatalf("server saw %d requests, want 1: a classification write is never replayed", hits)
			}
		})
	}
}

func TestProvider_SetSenderInferenceClassificationOverrideSendsOnePostToTheV1Endpoint(t *testing.T) {
	t.Parallel()
	for name, status := range map[string]int{"created": http.StatusCreated, "updated": http.StatusOK} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			var mu sync.Mutex
			var seen []graphClassificationRequest
			p, accountID := connectWithMux(t, func(w http.ResponseWriter, r *http.Request) {
				if !strings.Contains(r.URL.Path, "inferenceClassification") {
					w.WriteHeader(http.StatusNotFound)
					return
				}
				body, _ := io.ReadAll(r.Body)
				mu.Lock()
				seen = append(seen, graphClassificationRequest{r.Method, r.URL.EscapedPath(), r.Header.Get("Authorization"), string(body)})
				mu.Unlock()
				w.WriteHeader(status)
				_, _ = w.Write([]byte(`{"id":"o1","classifyAs":"other","senderEmailAddress":{"name":"Synthetic Sender","address":"sender@example.test"}}`))
			}, nil)

			override := syntheticClassificationOverride(t, shared.Some("Synthetic Sender"), domainmail.InferenceClassificationOther)
			got, err := p.SetSenderInferenceClassificationOverride(context.Background(), accountID, override)
			if err != nil || got != domainmail.InferenceClassificationOther {
				t.Fatalf("SetSenderInferenceClassificationOverride() = (%v, %v)", got, err)
			}
			mu.Lock()
			defer mu.Unlock()
			if len(seen) != 1 {
				t.Fatalf("requests = %d, want exactly 1", len(seen))
			}
			if seen[0].method != http.MethodPost || seen[0].path != "/v1.0/me/inferenceClassification/overrides" {
				t.Fatalf("request = %s %s, want POST /v1.0/me/inferenceClassification/overrides (v1.0 only, never beta)", seen[0].method, seen[0].path)
			}
			if !strings.HasPrefix(seen[0].auth, "Bearer ") ||
				seen[0].body != `{"classifyAs":"other","senderEmailAddress":{"address":"sender@example.test","name":"Synthetic Sender"}}` {
				t.Fatalf("auth = %q, body = %q", seen[0].auth, seen[0].body)
			}
		})
	}
}

func TestProvider_SetSenderInferenceClassificationOverrideClassifiesEveryOutcomeAndNeverRetries(t *testing.T) {
	t.Parallel()
	const echo = `{"classifyAs":"other","senderEmailAddress":{"address":"sender@example.test"}}`
	tests := []struct {
		name   string
		status int
		body   string
		want   error // nil means success
	}{
		{"201 echo confirms", http.StatusCreated, echo, nil},
		{"200 echo confirms", http.StatusOK, echo, nil},
		{"201 without an echo is uncertain", http.StatusCreated, `{}`, appmail.ErrSenderClassificationOutcomeUnknown},
		{"201 echoing the other view is uncertain", http.StatusCreated, `{"classifyAs":"focused","senderEmailAddress":{"address":"sender@example.test"}}`, appmail.ErrSenderClassificationOutcomeUnknown},
		{"201 echoing another sender is uncertain", http.StatusCreated, `{"classifyAs":"other","senderEmailAddress":{"address":"someone-else@example.test"}}`, appmail.ErrSenderClassificationOutcomeUnknown},
		{"401 asks to sign in again", http.StatusUnauthorized, "", appshared.ErrSignInRequired},
		{"403 access denied", http.StatusForbidden, `{"error":{"code":"ErrorAccessDenied"}}`, appshared.ErrAccessDenied},
		{"429 rate limited", http.StatusTooManyRequests, "", &appshared.RateLimitedError{}},
		{"408 timeout is uncertain", http.StatusRequestTimeout, "", appmail.ErrSenderClassificationOutcomeUnknown},
		{"500 is uncertain", http.StatusInternalServerError, "", appmail.ErrSenderClassificationOutcomeUnknown},
		{"503 is uncertain", http.StatusServiceUnavailable, "", appmail.ErrSenderClassificationOutcomeUnknown},
		{"400 is a definite service failure", http.StatusBadRequest, `{"error":{"message":"private-sender@example.test"}}`, appshared.ErrServiceUnavailable},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			var mu sync.Mutex
			hits := 0
			p, accountID := connectWithMux(t, func(w http.ResponseWriter, r *http.Request) {
				if !strings.Contains(r.URL.Path, "inferenceClassification") {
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

			_, err := p.SetSenderInferenceClassificationOverride(context.Background(), accountID,
				syntheticClassificationOverride(t, shared.None[string](), domainmail.InferenceClassificationOther))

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
			if err != nil && (strings.Contains(err.Error(), "example.test") || strings.Contains(err.Error(), "private")) {
				t.Fatalf("error %q leaks an address or response body", err)
			}
			mu.Lock()
			defer mu.Unlock()
			if hits != 1 {
				t.Fatalf("server saw %d requests, want 1: an uncertain sender rule is never replayed", hits)
			}
		})
	}
}

func TestProvider_SenderInferenceClassificationOverrideConnectionDropIsUncertain(t *testing.T) {
	t.Parallel()
	var mu sync.Mutex
	hits := 0
	p, accountID := connectWithMux(t, func(w http.ResponseWriter, r *http.Request) {
		if !strings.Contains(r.URL.Path, "inferenceClassification") {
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

	_, err := p.SetSenderInferenceClassificationOverride(context.Background(), accountID,
		syntheticClassificationOverride(t, shared.None[string](), domainmail.InferenceClassificationOther))
	if !errors.Is(err, appmail.ErrSenderClassificationOutcomeUnknown) {
		t.Fatalf("error = %v, want an unknown outcome", err)
	}
	mu.Lock()
	defer mu.Unlock()
	if hits != 1 {
		t.Fatalf("server saw %d requests, want 1", hits)
	}
}

func TestProvider_SetInferenceClassificationIsADeclaredCapability(t *testing.T) {
	t.Parallel()
	p, accountID := connectWithMux(t, func(w http.ResponseWriter, _ *http.Request) { w.WriteHeader(http.StatusNotFound) }, nil)
	caps, err := p.MailCapabilities(context.Background(), accountID)
	if err != nil || !caps.Supports(domainaccount.MailActionSetInferenceClassification) {
		t.Fatalf("MailCapabilities() = %v, %v; want SetInferenceClassification supported", caps, err)
	}
}
