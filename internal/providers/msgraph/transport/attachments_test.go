package transport_test

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"einfach-mail/internal/providers/msgraph/auth"
	"einfach-mail/internal/providers/msgraph/transport"
)

func mustAttachmentProdAuthority(t *testing.T) transport.Authority {
	t.Helper()
	u, err := url.Parse("https://graph.microsoft.com/v1.0/me")
	if err != nil {
		t.Fatalf("parse: %v", err)
	}
	a, err := transport.NewAuthorityFromProfileEndpoint(u)
	if err != nil {
		t.Fatalf("NewAuthorityFromProfileEndpoint: %v", err)
	}
	return a
}

func mustLoopbackAuthority(t *testing.T, serverURL string) transport.Authority {
	t.Helper()
	u, err := url.Parse(serverURL + "/v1.0/me")
	if err != nil {
		t.Fatalf("parse: %v", err)
	}
	a, err := transport.NewLoopbackAuthorityFromProfileEndpoint(u)
	if err != nil {
		t.Fatalf("NewLoopbackAuthorityFromProfileEndpoint: %v", err)
	}
	return a
}

func mustTestToken(t *testing.T) *auth.AccessToken {
	t.Helper()
	tok, err := auth.NewAccessToken("synthetic-bearer-token", time.Now(), time.Hour)
	if err != nil {
		t.Fatalf("NewAccessToken: %v", err)
	}
	return tok
}

func TestAttachmentURLsValidation(t *testing.T) {
	t.Parallel()
	a := mustAttachmentProdAuthority(t)

	u, err := a.MessageAttachmentsURL("msg-1")
	if err != nil {
		t.Fatalf("MessageAttachmentsURL: %v", err)
	}
	if !strings.HasPrefix(u.Raw(), "https://graph.microsoft.com/v1.0/me/messages/msg-1/attachments?$select=") {
		t.Fatalf("unexpected list URL: %q", u.Raw())
	}

	u2, err := a.MessageAttachmentsCreateURL("msg-1")
	if err != nil || u2.Raw() != "https://graph.microsoft.com/v1.0/me/messages/msg-1/attachments" {
		t.Fatalf("MessageAttachmentsCreateURL = %q, %v", u2.Raw(), err)
	}

	u3, err := a.MessageAttachmentValueURL("msg-1", "att+1=2")
	if err != nil || u3.Raw() != "https://graph.microsoft.com/v1.0/me/messages/msg-1/attachments/att+1=2/$value" {
		t.Fatalf("MessageAttachmentValueURL = %q, %v", u3.Raw(), err)
	}

	u4, err := a.MessageAttachmentCreateUploadSessionURL("msg-1")
	if err != nil || u4.Raw() != "https://graph.microsoft.com/v1.0/me/messages/msg-1/attachments/createUploadSession" {
		t.Fatalf("MessageAttachmentCreateUploadSessionURL = %q, %v", u4.Raw(), err)
	}

	for _, bad := range []string{"", ".", "..", "a/b", `a\b`, "a\nb", "a\x00b"} {
		if _, err := a.MessageAttachmentsURL(bad); err == nil {
			t.Errorf("MessageAttachmentsURL(%q) succeeded, want error", bad)
		}
		if _, err := a.MessageAttachmentValueURL("msg-1", bad); err == nil {
			t.Errorf("MessageAttachmentValueURL(msg-1, %q) succeeded, want error", bad)
		}
	}
}

func TestAttachmentUploadSessionURLValidationAndRedaction(t *testing.T) {
	t.Parallel()
	prod := mustAttachmentProdAuthority(t)

	allowed := []string{
		"https://graph.microsoft.com/v1.0/upload/session?sig=secret",
		"https://outlook.office.com:443/api/v2.0/upload?token=abc",
		"https://sub.outlook.office365.com/upload/1",
		"https://attachments.outlook.com/u/1",
		"https://files.live.com/u/1",
		"https://cdn.1drv.com/u/1",
		"https://contoso.sharepoint.com/u/1",
	}
	for _, raw := range allowed {
		got, err := prod.AttachmentUploadSessionURL(raw)
		if err != nil {
			t.Errorf("AttachmentUploadSessionURL(%q) error = %v", raw, err)
			continue
		}
		if got.Raw() != raw {
			t.Errorf("Raw() = %q, want %q", got.Raw(), raw)
		}
		for _, rendered := range []string{got.String(), got.GoString(), fmt.Sprintf("%v", got), fmt.Sprintf("%#v", got)} {
			if strings.Contains(rendered, "secret") || strings.Contains(rendered, "token") || strings.Contains(rendered, "upload") {
				t.Errorf("UploadSessionURL leaked in %q", rendered)
			}
		}
	}

	rejected := []struct {
		name string
		raw  string
		want error
	}{
		{"empty", "", transport.ErrUnsafeLink},
		{"http scheme", "http://outlook.office.com/u/1", transport.ErrUnsafeLink},
		{"non-443 port", "https://outlook.office.com:8443/u/1", transport.ErrUnsafeLink},
		{"suffix spoof", "https://eviloutlook.com/u/1", transport.ErrUnsafeLink},
		{"trailing dot", "https://outlook.office.com./u/1", transport.ErrUnsafeLink},
		{"ip literal", "https://127.0.0.1/u/1", transport.ErrUnsafeLink},
		{"metadata ip", "https://169.254.169.254/latest", transport.ErrUnsafeLink},
		{"userinfo", "https://user:pass@outlook.office.com/u/1", transport.ErrUnsafeLink},
		{"fragment", "https://outlook.office.com/u/1#frag", transport.ErrUnsafeLink},
		{"dot segment", "https://outlook.office.com/u/../secret", transport.ErrUnsafeLink},
		{"unrelated domain", "https://example.test/u/1", transport.ErrUnsafeLink},
		{"too long", "https://outlook.office.com/" + strings.Repeat("a", transport.MaxAttachmentUploadURLBytes), transport.ErrResponseTooLarge},
	}
	for _, tc := range rejected {
		t.Run(tc.name, func(t *testing.T) {
			if _, err := prod.AttachmentUploadSessionURL(tc.raw); !errors.Is(err, tc.want) {
				t.Errorf("AttachmentUploadSessionURL(%q) = %v, want %v", tc.raw, err, tc.want)
			}
		})
	}

	t.Run("loopback pins exact origin", func(t *testing.T) {
		loop := mustLoopbackAuthority(t, "http://127.0.0.1:45678")
		if _, err := loop.AttachmentUploadSessionURL("http://127.0.0.1:45678/upload/1"); err != nil {
			t.Fatalf("same loopback origin rejected: %v", err)
		}
		if _, err := loop.AttachmentUploadSessionURL("http://127.0.0.1:45679/upload/1"); !errors.Is(err, transport.ErrUnsafeLink) {
			t.Fatalf("other loopback port err = %v, want ErrUnsafeLink", err)
		}
		if _, err := loop.AttachmentUploadSessionURL("https://outlook.office.com/u/1"); !errors.Is(err, transport.ErrUnsafeLink) {
			t.Fatalf("external host in loopback mode err = %v, want ErrUnsafeLink", err)
		}
	})
}

func TestGetAttachmentValueCapRedirectAndRetry(t *testing.T) {
	t.Parallel()
	var calls atomic.Int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("Prefer") != `IdType="ImmutableId"` {
			w.WriteHeader(http.StatusBadRequest)
			return
		}
		switch r.URL.Path {
		case "/v1.0/me/messages/m1/attachments/ok/$value":
			if calls.Add(1) == 1 {
				w.Header().Set("Retry-After", "0")
				w.WriteHeader(http.StatusTooManyRequests)
				return
			}
			w.WriteHeader(http.StatusOK)
			_, _ = w.Write([]byte("hello"))
		case "/v1.0/me/messages/m1/attachments/big/$value":
			w.WriteHeader(http.StatusOK)
			_, _ = w.Write(bytes.Repeat([]byte("x"), 20))
		case "/v1.0/me/messages/m1/attachments/missing/$value":
			w.WriteHeader(http.StatusNotFound)
		case "/v1.0/me/messages/m1/attachments/redir/$value":
			w.Header().Set("Location", "http://127.0.0.1:1/other")
			w.WriteHeader(http.StatusFound)
		}
	}))
	defer srv.Close()

	a := mustLoopbackAuthority(t, srv.URL)
	client := transport.NewClient(transport.ClientConfig{
		Sleep: func(context.Context, time.Duration) error { return nil },
	})
	tok := mustTestToken(t)

	uOK, _ := a.MessageAttachmentValueURL("m1", "ok")
	got, err := client.GetAttachmentValue(context.Background(), uOK, tok, 10)
	if err != nil || string(got) != "hello" || calls.Load() != 2 {
		t.Fatalf("ok download = %q, %v (calls=%d)", got, err, calls.Load())
	}

	uBig, _ := a.MessageAttachmentValueURL("m1", "big")
	if _, err := client.GetAttachmentValue(context.Background(), uBig, tok, 10); !errors.Is(err, transport.ErrAttachmentTooLarge) {
		t.Fatalf("oversized download err = %v, want ErrAttachmentTooLarge", err)
	}

	uMissing, _ := a.MessageAttachmentValueURL("m1", "missing")
	if _, err := client.GetAttachmentValue(context.Background(), uMissing, tok, 10); !errors.Is(err, transport.ErrAttachmentNotFound) {
		t.Fatalf("missing download err = %v, want ErrAttachmentNotFound", err)
	}

	uRedir, _ := a.MessageAttachmentValueURL("m1", "redir")
	if _, err := client.GetAttachmentValue(context.Background(), uRedir, tok, 10); !errors.Is(err, transport.ErrTransport) {
		t.Fatalf("redirect download err = %v, want ErrTransport", err)
	}
}

func TestPutUploadChunkAndDeleteUploadSessionSendNoAuthorization(t *testing.T) {
	t.Parallel()
	var sawAuth atomic.Bool
	var putRange string
	var putCT string
	var putCount atomic.Int32
	var deleteCount atomic.Int32

	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("Authorization") != "" {
			sawAuth.Store(true)
		}
		switch r.URL.Path {
		case "/upload/ok":
			if r.Method == http.MethodPut {
				putCount.Add(1)
				putRange = r.Header.Get("Content-Range")
				putCT = r.Header.Get("Content-Type")
				if putCount.Load() == 1 {
					w.WriteHeader(http.StatusAccepted)
				} else {
					w.WriteHeader(http.StatusCreated)
				}
				return
			}
			if r.Method == http.MethodDelete {
				deleteCount.Add(1)
				w.WriteHeader(http.StatusNoContent)
				return
			}
		case "/upload/413":
			w.WriteHeader(http.StatusRequestEntityTooLarge)
		case "/upload/500":
			putCount.Add(1)
			w.WriteHeader(http.StatusInternalServerError)
		}
	}))
	defer srv.Close()

	a := mustLoopbackAuthority(t, srv.URL)
	client := transport.NewClient(transport.ClientConfig{})

	uOK, err := a.AttachmentUploadSessionURL(srv.URL + "/upload/ok")
	if err != nil {
		t.Fatalf("AttachmentUploadSessionURL: %v", err)
	}
	if err := client.PutUploadChunk(context.Background(), uOK, 0, 10, []byte("01234"), false); err != nil {
		t.Fatalf("chunk 1 err = %v", err)
	}
	if putRange != "bytes 0-4/10" || putCT != "application/octet-stream" {
		t.Fatalf("chunk 1 headers: range=%q ct=%q", putRange, putCT)
	}
	if err := client.PutUploadChunk(context.Background(), uOK, 5, 10, []byte("56789"), true); err != nil {
		t.Fatalf("chunk 2 err = %v", err)
	}
	if putRange != "bytes 5-9/10" {
		t.Fatalf("chunk 2 range = %q", putRange)
	}
	if err := client.DeleteUploadSession(context.Background(), uOK); err != nil {
		t.Fatalf("DeleteUploadSession err = %v", err)
	}
	if deleteCount.Load() != 1 {
		t.Fatalf("deleteCount = %d, want 1", deleteCount.Load())
	}

	u413, _ := a.AttachmentUploadSessionURL(srv.URL + "/upload/413")
	if err := client.PutUploadChunk(context.Background(), u413, 0, 5, []byte("hello"), true); !errors.Is(err, transport.ErrAttachmentTooLarge) {
		t.Fatalf("413 err = %v, want ErrAttachmentTooLarge", err)
	}

	putCount.Store(0)
	u500, _ := a.AttachmentUploadSessionURL(srv.URL + "/upload/500")
	if err := client.PutUploadChunk(context.Background(), u500, 0, 5, []byte("hello"), true); !errors.Is(err, transport.ErrAttachmentUploadFailed) {
		t.Fatalf("500 err = %v, want ErrAttachmentUploadFailed", err)
	}
	if putCount.Load() != 1 {
		t.Fatalf("500 retried: putCount = %d, want 1", putCount.Load())
	}

	if sawAuth.Load() {
		t.Fatal("Authorization header was sent to upload session URL")
	}
}

func TestPostAttachmentPreSendErrorsNeverYieldSendOutcomeUnknown(t *testing.T) {
	t.Parallel()
	var attempts atomic.Int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		attempts.Add(1)
		switch r.URL.Path {
		case "/v1.0/me/messages":
			w.WriteHeader(http.StatusInternalServerError)
		case "/v1.0/me/messages/d1/attachments":
			w.WriteHeader(http.StatusRequestEntityTooLarge)
		case "/v1.0/me/messages/d1/attachments/createUploadSession":
			w.WriteHeader(http.StatusBadGateway)
		}
	}))
	defer srv.Close()

	a := mustLoopbackAuthority(t, srv.URL)
	client := transport.NewClient(transport.ClientConfig{})
	tok := mustTestToken(t)

	draftURL, _ := a.MessagesCreateURL()
	_, err := client.PostJSON(context.Background(), transport.PostJSONRequest{
		Operation: transport.PostAttachmentDraftCreate,
		URL:       draftURL,
		Body:      []byte(`{}`),
	}, tok)
	if !errors.Is(err, transport.ErrAttachmentUploadFailed) || errors.Is(err, transport.ErrSendOutcomeUnknown) {
		t.Fatalf("PostAttachmentDraftCreate 500 err = %v, want ErrAttachmentUploadFailed (not ErrSendOutcomeUnknown)", err)
	}

	attURL, _ := a.MessageAttachmentsCreateURL("d1")
	_, err = client.PostJSON(context.Background(), transport.PostJSONRequest{
		Operation: transport.PostAttachmentCreate,
		URL:       attURL,
		Body:      []byte(`{}`),
	}, tok)
	if !errors.Is(err, transport.ErrAttachmentTooLarge) {
		t.Fatalf("PostAttachmentCreate 413 err = %v, want ErrAttachmentTooLarge", err)
	}

	sessURL, _ := a.MessageAttachmentCreateUploadSessionURL("d1")
	_, err = client.PostJSON(context.Background(), transport.PostJSONRequest{
		Operation: transport.PostAttachmentUploadSession,
		URL:       sessURL,
		Body:      []byte(`{}`),
	}, tok)
	if !errors.Is(err, transport.ErrAttachmentUploadFailed) || errors.Is(err, transport.ErrSendOutcomeUnknown) {
		t.Fatalf("PostAttachmentUploadSession 502 err = %v, want ErrAttachmentUploadFailed", err)
	}
	if attempts.Load() != 3 {
		t.Fatalf("attempts = %d, want 3 (zero retry)", attempts.Load())
	}
}

func TestPutUploadChunkRejectsMismatchedSuccessStatusForChunkPosition(t *testing.T) {
	t.Parallel()
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/upload/created":
			w.WriteHeader(http.StatusCreated)
		case "/upload/accepted":
			w.WriteHeader(http.StatusAccepted)
		case "/upload/ok":
			w.WriteHeader(http.StatusOK)
		}
	}))
	defer srv.Close()
	a := mustLoopbackAuthority(t, srv.URL)
	client := transport.NewClient(transport.ClientConfig{})
	session := func(path string) transport.UploadSessionURL {
		t.Helper()
		u, err := a.AttachmentUploadSessionURL(srv.URL + path)
		if err != nil {
			t.Fatalf("AttachmentUploadSessionURL: %v", err)
		}
		return u
	}

	cases := []struct {
		name    string
		path    string
		isFinal bool
		wantOK  bool
	}{
		{"201 on a non-final chunk is not accepted", "/upload/created", false, false},
		{"201 on the final chunk is accepted", "/upload/created", true, true},
		{"202 on the final chunk is not accepted", "/upload/accepted", true, false},
		{"202 on a non-final chunk is accepted", "/upload/accepted", false, true},
		{"200 on a non-final chunk is accepted", "/upload/ok", false, true},
		{"200 on the final chunk is accepted", "/upload/ok", true, true},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			err := client.PutUploadChunk(context.Background(), session(tc.path), 0, 10, []byte("01234"), tc.isFinal)
			switch {
			case tc.wantOK && err != nil:
				t.Fatalf("err = %v, want success", err)
			case !tc.wantOK && !errors.Is(err, transport.ErrAttachmentUploadFailed):
				t.Fatalf("err = %v, want ErrAttachmentUploadFailed", err)
			}
		})
	}
}
