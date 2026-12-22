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

func TestClient_DeleteFolderClassifiesEveryStatusAndNeverRetries(t *testing.T) {
	t.Parallel()
	tests := []struct {
		name    string
		respond func(w http.ResponseWriter)
		check   func(t *testing.T, err error)
	}{
		{"204 confirms", func(w http.ResponseWriter) { w.WriteHeader(http.StatusNoContent) },
			func(t *testing.T, err error) {
				if err != nil {
					t.Fatalf("err = %v, want nil", err)
				}
			}},
		{"401 rejects the token", func(w http.ResponseWriter) { w.WriteHeader(http.StatusUnauthorized) }, wantErr(transport.ErrAccessTokenRejected)},
		{"403 is denied", func(w http.ResponseWriter) { w.WriteHeader(http.StatusForbidden) }, wantErr(transport.ErrAccessDenied)},
		{"404 is a missing folder", func(w http.ResponseWriter) { w.WriteHeader(http.StatusNotFound) }, wantErr(transport.ErrFolderNotFound)},
		{"429 is rate limited without a retry", func(w http.ResponseWriter) {
			w.Header().Set("Retry-After", "0")
			w.WriteHeader(http.StatusTooManyRequests)
		}, wantErr(transport.ErrRateLimited)},
		{"400 is a definite refusal", func(w http.ResponseWriter) { w.WriteHeader(http.StatusBadRequest) }, wantErr(transport.ErrTransport)},
		{"405 is a definite refusal", func(w http.ResponseWriter) { w.WriteHeader(http.StatusMethodNotAllowed) }, wantErr(transport.ErrTransport)},
		{"408 may have run", func(w http.ResponseWriter) { w.WriteHeader(http.StatusRequestTimeout) }, wantErr(transport.ErrFolderWriteOutcomeUnknown)},
		{"409 may have run", func(w http.ResponseWriter) { w.WriteHeader(http.StatusConflict) }, wantErr(transport.ErrFolderWriteOutcomeUnknown)},
		{"500 may have run", func(w http.ResponseWriter) { w.WriteHeader(http.StatusInternalServerError) }, wantErr(transport.ErrFolderWriteOutcomeUnknown)},
		{"503 may have run", func(w http.ResponseWriter) { w.WriteHeader(http.StatusServiceUnavailable) }, wantErr(transport.ErrFolderWriteOutcomeUnknown)},
		{"200 is not the documented answer", func(w http.ResponseWriter) { w.WriteHeader(http.StatusOK) }, wantErr(transport.ErrFolderWriteOutcomeUnknown)},
		{"202 is not the documented answer", func(w http.ResponseWriter) { w.WriteHeader(http.StatusAccepted) }, wantErr(transport.ErrFolderWriteOutcomeUnknown)},
		{"302 is never followed", func(w http.ResponseWriter) {
			w.Header().Set("Location", "https://example.test/elsewhere")
			w.WriteHeader(http.StatusFound)
		}, wantErr(transport.ErrFolderWriteOutcomeUnknown)},
		{"a dropped connection may have run", func(w http.ResponseWriter) {
			conn, _, err := w.(http.Hijacker).Hijack()
			if err != nil {
				panic(err)
			}
			_ = conn.Close()
		}, wantErr(transport.ErrFolderWriteOutcomeUnknown)},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			t.Parallel()
			var hits atomic.Int32
			var method, path string
			srv, authority, client := newTLSFixture(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				hits.Add(1)
				method, path = r.Method, r.URL.EscapedPath()
				test.respond(w)
			}))
			_ = srv
			target, err := authority.FolderDeleteURL("folder/id 1")
			if err != nil {
				t.Fatalf("FolderDeleteURL: %v", err)
			}
			test.check(t, client.DeleteFolder(context.Background(), target, syntheticAccessToken(t)))
			if hits.Load() != 1 {
				t.Fatalf("DELETE sent %d times, want exactly 1", hits.Load())
			}
			if method != http.MethodDelete || path != "/v1.0/me/mailFolders/folder%2Fid%201" {
				t.Fatalf("request = %s %s", method, path)
			}
		})
	}
}

func wantErr(want error) func(t *testing.T, err error) {
	return func(t *testing.T, err error) {
		t.Helper()
		if !errors.Is(err, want) {
			t.Fatalf("err = %v, want %v", err, want)
		}
	}
}

func TestAuthority_FolderDeleteAndEmptyURLs(t *testing.T) {
	t.Parallel()
	authority := mustProdAuthority(t)

	deleteURL, err := authority.FolderDeleteURL("a/b c")
	if err != nil || deleteURL.Raw() != "https://graph.microsoft.com/v1.0/me/mailFolders/a%2Fb%20c" {
		t.Fatalf("FolderDeleteURL = %q, %v", deleteURL.Raw(), err)
	}
	listURL, err := authority.FolderEmptyMessageListURL("a/b c")
	want := "https://graph.microsoft.com/v1.0/me/mailFolders/a%2Fb%20c/messages?$select=id,isRead,isReadReceiptRequested&$top=100"
	if err != nil || listURL.Raw() != want {
		t.Fatalf("FolderEmptyMessageListURL = %q, %v, want %q", listURL.Raw(), err, want)
	}
	path, err := authority.MessageMoveBatchPath("m/1 x")
	if err != nil || path != "/me/messages/m%2F1%20x/move" {
		t.Fatalf("MessageMoveBatchPath = %q, %v", path, err)
	}
	for name, call := range map[string]func() error{
		"delete": func() error { _, err := authority.FolderDeleteURL(""); return err },
		"list":   func() error { _, err := authority.FolderEmptyMessageListURL(""); return err },
		"batch":  func() error { _, err := authority.MessageMoveBatchPath(""); return err },
	} {
		if call() == nil {
			t.Errorf("%s accepted an empty id", name)
		}
	}
	for _, raw := range []string{deleteURL.Raw(), listURL.Raw(), path} {
		if len(raw) == 0 || strings.Contains(raw, "/beta/") {
			t.Fatalf("URL %q must be v1.0 only", raw)
		}
	}
}
