package transport_test

import (
	"context"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"sync/atomic"
	"testing"

	"einfach-mail/internal/providers/msgraph/transport"
)

const folderMoveOKBody = `{"id":"folder-1","parentFolderId":"dest-1"}`

func TestClient_PostFolderMoveClassifiesEveryStatusAndNeverRetries(t *testing.T) {
	t.Parallel()
	confirm := func(status int) func(w http.ResponseWriter) {
		return func(w http.ResponseWriter) {
			w.WriteHeader(status)
			_, _ = w.Write([]byte(folderMoveOKBody))
		}
	}
	status := func(code int) func(w http.ResponseWriter) {
		return func(w http.ResponseWriter) { w.WriteHeader(code) }
	}
	tests := []struct {
		name    string
		respond func(w http.ResponseWriter)
		want    error
	}{
		{"200 OK confirms", confirm(http.StatusOK), nil},
		{"201 Created confirms", confirm(http.StatusCreated), nil},
		{"401 rejects the token", status(http.StatusUnauthorized), transport.ErrAccessTokenRejected},
		{"403 is denied", status(http.StatusForbidden), transport.ErrAccessDenied},
		{"429 is unknown without a retry", func(w http.ResponseWriter) {
			w.Header().Set("Retry-After", "0")
			w.WriteHeader(http.StatusTooManyRequests)
		}, transport.ErrFolderWriteOutcomeUnknown},
		{"400 is unknown", status(http.StatusBadRequest), transport.ErrFolderWriteOutcomeUnknown},
		{"404 is unknown", status(http.StatusNotFound), transport.ErrFolderWriteOutcomeUnknown},
		{"408 is unknown", status(http.StatusRequestTimeout), transport.ErrFolderWriteOutcomeUnknown},
		{"409 is unknown", status(http.StatusConflict), transport.ErrFolderWriteOutcomeUnknown},
		{"500 is unknown", status(http.StatusInternalServerError), transport.ErrFolderWriteOutcomeUnknown},
		{"503 is unknown", status(http.StatusServiceUnavailable), transport.ErrFolderWriteOutcomeUnknown},
		{"202 is unknown", status(http.StatusAccepted), transport.ErrFolderWriteOutcomeUnknown},
		{"204 is unknown", status(http.StatusNoContent), transport.ErrFolderWriteOutcomeUnknown},
		{"302 is never followed", func(w http.ResponseWriter) {
			w.Header().Set("Location", "https://example.test/elsewhere")
			w.WriteHeader(http.StatusFound)
		}, transport.ErrFolderWriteOutcomeUnknown},
		{"a dropped connection is unknown", func(w http.ResponseWriter) {
			conn, _, err := w.(http.Hijacker).Hijack()
			if err != nil {
				panic(err)
			}
			_ = conn.Close()
		}, transport.ErrFolderWriteOutcomeUnknown},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			t.Parallel()
			var hits atomic.Int32
			var method, path, prefer, body string
			_, authority, client := newTLSFixture(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				hits.Add(1)
				method, path, prefer = r.Method, r.URL.EscapedPath(), r.Header.Get("Prefer")
				raw, _ := io.ReadAll(r.Body)
				body = string(raw)
				test.respond(w)
			}))
			target, err := authority.FolderMoveURL("folder/id 1")
			if err != nil {
				t.Fatalf("FolderMoveURL: %v", err)
			}
			got, err := client.PostJSON(context.Background(), transport.PostJSONRequest{
				Operation: transport.PostFolderMove,
				URL:       target,
				Body:      []byte(`{"destinationId":"dest-1"}`),
			}, syntheticAccessToken(t))
			if test.want == nil {
				if err != nil || string(got) != folderMoveOKBody {
					t.Fatalf("PostJSON = %q, %v, want the response body and no error", got, err)
				}
			} else if !errors.Is(err, test.want) {
				t.Fatalf("PostJSON err = %v, want %v", err, test.want)
			}
			if hits.Load() != 1 {
				t.Fatalf("POST sent %d times, want exactly 1", hits.Load())
			}
			if method != http.MethodPost || path != "/v1.0/me/mailFolders/folder%2Fid%201/move" {
				t.Fatalf("request = %s %s", method, path)
			}
			if body != `{"destinationId":"dest-1"}` {
				t.Fatalf("request body = %q", body)
			}
			if prefer != "" {
				t.Fatalf("PostFolderMove sent Prefer=%q, want none", prefer)
			}
		})
	}
}

func TestClient_PostFolderMoveOversizedBodyIsUnknown(t *testing.T) {
	t.Parallel()
	for _, status := range []int{http.StatusOK, http.StatusCreated} {
		t.Run(http.StatusText(status), func(t *testing.T) {
			t.Parallel()
			var hits atomic.Int32
			srv := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
				hits.Add(1)
				w.WriteHeader(status)
				_, _ = w.Write([]byte(strings.Repeat("x", 1025)))
			}))
			defer srv.Close()
			ep, _ := url.Parse(srv.URL + "/v1.0/me")
			authority, _ := transport.NewLoopbackAuthorityFromProfileEndpoint(ep)
			client := transport.NewClient(transport.ClientConfig{
				HTTPTransport:        srv.Client().Transport,
				MaxResponseBodyBytes: 1024,
			})
			target, _ := authority.FolderMoveURL("folder-1")

			_, err := client.PostJSON(context.Background(), transport.PostJSONRequest{
				Operation: transport.PostFolderMove,
				URL:       target,
				Body:      []byte(`{"destinationId":"dest-1"}`),
			}, syntheticAccessToken(t))
			if !errors.Is(err, transport.ErrFolderWriteOutcomeUnknown) {
				t.Fatalf("oversized body err = %v, want ErrFolderWriteOutcomeUnknown", err)
			}
			if hits.Load() != 1 {
				t.Fatalf("POST sent %d times, want exactly 1", hits.Load())
			}
		})
	}
}

func TestAuthority_FolderEmptyAndMessageMoveBatchURLs(t *testing.T) {
	t.Parallel()
	authority := mustProdAuthority(t)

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
		"list":  func() error { _, err := authority.FolderEmptyMessageListURL(""); return err },
		"batch": func() error { _, err := authority.MessageMoveBatchPath(""); return err },
	} {
		if call() == nil {
			t.Errorf("%s accepted an empty id", name)
		}
	}
	for _, raw := range []string{listURL.Raw(), path} {
		if len(raw) == 0 || strings.Contains(raw, "/beta/") {
			t.Fatalf("URL %q must be v1.0 only", raw)
		}
	}
}
