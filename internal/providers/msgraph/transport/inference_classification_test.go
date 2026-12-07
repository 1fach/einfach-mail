package transport_test

import (
	"context"
	"errors"
	"net/http"
	"strings"
	"sync/atomic"
	"testing"

	"einfach-mail/internal/providers/msgraph/transport"
)

func TestMessageSelectProjectsInferenceClassification(t *testing.T) {
	t.Parallel()
	if !strings.Contains(transport.MessageSelect, ",inferenceClassification") {
		t.Fatalf("MessageSelect = %q, want it to project inferenceClassification", transport.MessageSelect)
	}
	if !strings.Contains(transport.MessageSelect, "importance") {
		t.Fatalf("MessageSelect = %q lost an earlier column", transport.MessageSelect)
	}
	delta, err := mustProdAuthority(t).FolderMessageDeltaURL("folder-1")
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(delta.Raw(), "inferenceClassification") {
		t.Fatalf("delta URL = %s, want the projection", delta.Raw())
	}
}

func TestInferenceClassificationOverridesURLIsV1Only(t *testing.T) {
	t.Parallel()
	got, err := mustProdAuthority(t).InferenceClassificationOverridesURL()
	if err != nil {
		t.Fatal(err)
	}
	if got.Raw() != "https://graph.microsoft.com/v1.0/me/inferenceClassification/overrides" {
		t.Fatalf("URL = %s", got.Raw())
	}
	if strings.Contains(got.Raw(), "beta") {
		t.Fatal("the overrides URL must never use the beta endpoint")
	}
}

func TestClient_InferenceClassificationOverridePostClassifiesEveryStatusWithoutRetry(t *testing.T) {
	t.Parallel()

	for name, tc := range map[string]struct {
		status  int
		body    string
		wantErr error
		wantOK  bool
	}{
		"201 created":              {http.StatusCreated, `{"classifyAs":"other"}`, nil, true},
		"200 updated":              {http.StatusOK, `{"classifyAs":"other"}`, nil, true},
		"401 token rejected":       {http.StatusUnauthorized, ``, transport.ErrAccessTokenRejected, false},
		"403 access denied":        {http.StatusForbidden, ``, transport.ErrAccessDenied, false},
		"429 rate limited":         {http.StatusTooManyRequests, ``, transport.ErrRateLimited, false},
		"408 timeout is unknown":   {http.StatusRequestTimeout, ``, transport.ErrSenderClassificationOutcomeUnknown, false},
		"409 conflict is unknown":  {http.StatusConflict, ``, transport.ErrSenderClassificationOutcomeUnknown, false},
		"500 is unknown":           {http.StatusInternalServerError, ``, transport.ErrSenderClassificationOutcomeUnknown, false},
		"503 is unknown":           {http.StatusServiceUnavailable, ``, transport.ErrSenderClassificationOutcomeUnknown, false},
		"302 redirect is unknown":  {http.StatusFound, ``, transport.ErrSenderClassificationOutcomeUnknown, false},
		"202 other 2xx is unknown": {http.StatusAccepted, ``, transport.ErrSenderClassificationOutcomeUnknown, false},
		"204 other 2xx is unknown": {http.StatusNoContent, ``, transport.ErrSenderClassificationOutcomeUnknown, false},
		"400 is a plain failure":   {http.StatusBadRequest, `{"error":{"message":"private-sender@example.test"}}`, transport.ErrTransport, false},
		"404 is a plain failure":   {http.StatusNotFound, ``, transport.ErrTransport, false},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			var hits atomic.Int32
			var gotPath, gotMethod, gotBody string
			_, authority, client := newTLSFixture(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				hits.Add(1)
				gotPath, gotMethod = r.URL.Path, r.Method
				buf := make([]byte, 256)
				n, _ := r.Body.Read(buf)
				gotBody = string(buf[:n])
				w.Header().Set("Retry-After", "0")
				w.WriteHeader(tc.status)
				_, _ = w.Write([]byte(tc.body))
			}))
			target, err := authority.InferenceClassificationOverridesURL()
			if err != nil {
				t.Fatal(err)
			}

			body, err := client.PostJSON(context.Background(), transport.PostJSONRequest{
				Operation: transport.PostInferenceClassificationOverride,
				URL:       target,
				Body:      []byte(`{"classifyAs":"other"}`),
			}, syntheticAccessToken(t))

			if hits.Load() != 1 {
				t.Fatalf("HTTP attempts = %d, want exactly 1 (a write is never retried)", hits.Load())
			}
			if gotMethod != http.MethodPost || gotPath != "/v1.0/me/inferenceClassification/overrides" || !strings.Contains(gotBody, "classifyAs") {
				t.Fatalf("request = %s %s %q", gotMethod, gotPath, gotBody)
			}
			if tc.wantOK {
				if err != nil || !strings.Contains(string(body), "classifyAs") {
					t.Fatalf("PostJSON = %q, %v; want the response body", body, err)
				}
				return
			}
			if !errors.Is(err, tc.wantErr) {
				t.Fatalf("error = %v, want %v", err, tc.wantErr)
			}
			if strings.Contains(err.Error(), "private-sender") || strings.Contains(err.Error(), "example.test") {
				t.Fatalf("error %q leaks the response body", err)
			}
		})
	}
}

func TestClient_InferenceClassificationOverrideTooLargeBodyIsUnknown(t *testing.T) {
	t.Parallel()
	_, authority, client := newTLSFixture(t, http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.WriteHeader(http.StatusCreated)
		_, _ = w.Write([]byte(strings.Repeat("x", int(transport.MaxResponseBodyBytes)+10)))
	}))
	target, _ := authority.InferenceClassificationOverridesURL()
	_, err := client.PostJSON(context.Background(), transport.PostJSONRequest{
		Operation: transport.PostInferenceClassificationOverride, URL: target, Body: []byte(`{}`),
	}, syntheticAccessToken(t))
	if !errors.Is(err, transport.ErrSenderClassificationOutcomeUnknown) {
		t.Fatalf("error = %v, want outcome unknown (the write may have happened)", err)
	}
}

func TestClient_InferenceClassificationOverrideNetworkFailureIsUnknown(t *testing.T) {
	t.Parallel()
	srv, authority, client := newTLSFixture(t, http.HandlerFunc(func(http.ResponseWriter, *http.Request) {}))
	target, _ := authority.InferenceClassificationOverridesURL()
	srv.Close()
	_, err := client.PostJSON(context.Background(), transport.PostJSONRequest{
		Operation: transport.PostInferenceClassificationOverride, URL: target, Body: []byte(`{}`),
	}, syntheticAccessToken(t))
	if !errors.Is(err, transport.ErrSenderClassificationOutcomeUnknown) {
		t.Fatalf("error = %v, want outcome unknown", err)
	}
}
