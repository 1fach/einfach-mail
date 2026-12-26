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

func TestClient_DraftWritesSendOnceAndNeverRetry(t *testing.T) {
	t.Parallel()
	tok := syntheticAccessToken(t)

	for _, status := range []int{http.StatusInternalServerError, http.StatusBadGateway, http.StatusServiceUnavailable, http.StatusRequestTimeout} {
		t.Run(http.StatusText(status), func(t *testing.T) {
			t.Parallel()
			var hits atomic.Int32
			_, authority, client := newTLSFixture(t, http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
				hits.Add(1)
				w.WriteHeader(status)
			}))
			createURL, err := authority.MessagesCreateURL()
			if err != nil {
				t.Fatal(err)
			}
			draftURL, err := authority.ServerDraftURL("draft-1")
			if err != nil {
				t.Fatal(err)
			}

			_, err = client.PostJSON(context.Background(), transport.PostJSONRequest{Operation: transport.PostServerDraftCreate, URL: createURL, Body: []byte(`{}`)}, tok)
			if !errors.Is(err, transport.ErrDraftSaveOutcomeUnknown) {
				t.Fatalf("create error = %v, want ErrDraftSaveOutcomeUnknown", err)
			}
			_, err = client.PatchJSON(context.Background(), transport.PatchJSONRequest{Operation: transport.PatchServerDraftUpdate, URL: draftURL, Body: []byte(`{}`), IfMatch: `W/"tag-1"`}, tok)
			if !errors.Is(err, transport.ErrDraftSaveOutcomeUnknown) {
				t.Fatalf("update error = %v, want ErrDraftSaveOutcomeUnknown", err)
			}
			err = client.DeleteServerDraft(context.Background(), draftURL, tok, `W/"tag-1"`)
			if !errors.Is(err, transport.ErrDraftDiscardOutcomeUnknown) {
				t.Fatalf("discard error = %v, want ErrDraftDiscardOutcomeUnknown", err)
			}
			if got := hits.Load(); got != 3 {
				t.Fatalf("requests = %d, want one per write", got)
			}
		})
	}
}

func TestClient_DraftUpdateNeedsAnEntityTagBeforeAnyRequest(t *testing.T) {
	t.Parallel()
	var hits atomic.Int32
	_, authority, client := newTLSFixture(t, http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		hits.Add(1)
		w.WriteHeader(http.StatusOK)
	}))
	draftURL, err := authority.ServerDraftURL("draft-1")
	if err != nil {
		t.Fatal(err)
	}
	for _, etag := range []string{"", "no quotes", "W/\"a\"\r\nX: y"} {
		_, err = client.PatchJSON(context.Background(), transport.PatchJSONRequest{Operation: transport.PatchServerDraftUpdate, URL: draftURL, Body: []byte(`{}`), IfMatch: etag}, syntheticAccessToken(t))
		if !errors.Is(err, transport.ErrInvalidResponse) {
			t.Fatalf("etag %q: error = %v, want ErrInvalidResponse", etag, err)
		}
	}
	if hits.Load() != 0 {
		t.Fatalf("a draft update without a valid entity tag sent %d requests", hits.Load())
	}
}

func TestClient_DeleteServerDraftNeedsAnEntityTagBeforeAnyRequest(t *testing.T) {
	t.Parallel()
	var hits atomic.Int32
	_, authority, client := newTLSFixture(t, http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		hits.Add(1)
		w.WriteHeader(http.StatusNoContent)
	}))
	draftURL, err := authority.ServerDraftURL("draft-1")
	if err != nil {
		t.Fatal(err)
	}
	for _, etag := range []string{"", "no quotes", "W/\"a\"\r\nX: y"} {
		err = client.DeleteServerDraft(context.Background(), draftURL, syntheticAccessToken(t), etag)
		if !errors.Is(err, transport.ErrInvalidResponse) {
			t.Fatalf("etag %q: error = %v, want ErrInvalidResponse", etag, err)
		}
	}
	if hits.Load() != 0 {
		t.Fatalf("DeleteServerDraft without a valid entity tag sent %d requests", hits.Load())
	}
}

// TestClient_DraftOperationsAskForTheUnfilteredHTML pins that the four draft
// operations ask Graph for the stored HTML, so editability is never decided on
// a copy with parts removed, and that reading a message body still gets
// Graph's filtered HTML.
func TestClient_DraftOperationsAskForTheUnfilteredHTML(t *testing.T) {
	t.Parallel()
	const unfiltered = `IdType="ImmutableId", outlook.allow-unsafe-html`
	var prefer atomic.Value
	_, authority, client := newTLSFixture(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		prefer.Store(r.Header.Get("Prefer"))
		w.WriteHeader(http.StatusInternalServerError)
	}))
	tok := syntheticAccessToken(t)
	draftURL, err := authority.ServerDraftURL("draft-1")
	if err != nil {
		t.Fatal(err)
	}
	createURL, err := authority.MessagesCreateURL()
	if err != nil {
		t.Fatal(err)
	}
	findURL, err := authority.FindDraftByOperationIDURL("4c2a2922-972e-54f9-bf4a-21e6b6d66d82")
	if err != nil {
		t.Fatal(err)
	}
	bodyURL, err := authority.MessageContentURL("message-1")
	if err != nil {
		t.Fatal(err)
	}
	ctx := context.Background()
	for name, tc := range map[string]struct {
		call func()
		want string
	}{
		"read draft":        {func() { _, _ = client.Get(ctx, transport.ReadServerDraft, draftURL, tok) }, unfiltered},
		"find by operation": {func() { _, _ = client.Get(ctx, transport.ReadDraftByOperationID, findURL, tok) }, unfiltered},
		"create draft": {func() {
			_, _ = client.PostJSON(ctx, transport.PostJSONRequest{Operation: transport.PostServerDraftCreate, URL: createURL, Body: []byte(`{}`)}, tok)
		}, unfiltered},
		"update draft": {func() {
			_, _ = client.PatchJSON(ctx, transport.PatchJSONRequest{Operation: transport.PatchServerDraftUpdate, URL: draftURL, Body: []byte(`{}`), IfMatch: `W/"tag-1"`}, tok)
		}, unfiltered},
		"read message body": {func() { _, _ = client.Get(ctx, transport.ReadMessageBody, bodyURL, tok) }, `IdType="ImmutableId"`},
	} {
		prefer.Store("")
		tc.call()
		if got := prefer.Load(); got != tc.want {
			t.Errorf("%s: Prefer = %q, want %q", name, got, tc.want)
		}
	}
}

func TestClient_DeleteDraftAttachmentSendsOneRequestAndClassifiesTheAnswer(t *testing.T) {
	t.Parallel()
	tok := syntheticAccessToken(t)
	for name, tc := range map[string]struct {
		status int
		want   error
	}{
		"deleted":          {http.StatusNoContent, nil},
		"token rejected":   {http.StatusUnauthorized, transport.ErrAccessTokenRejected},
		"access denied":    {http.StatusForbidden, transport.ErrAccessDenied},
		"gone":             {http.StatusNotFound, transport.ErrDraftChanged},
		"rejected":         {http.StatusBadRequest, transport.ErrDraftSaveRejected},
		"server error":     {http.StatusInternalServerError, transport.ErrDraftSaveOutcomeUnknown},
		"timeout":          {http.StatusRequestTimeout, transport.ErrDraftSaveOutcomeUnknown},
		"conflict":         {http.StatusConflict, transport.ErrDraftSaveOutcomeUnknown},
		"undocumented 200": {http.StatusOK, transport.ErrDraftSaveOutcomeUnknown},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			var hits atomic.Int32
			var method, path string
			_, authority, client := newTLSFixture(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				hits.Add(1)
				method, path = r.Method, r.URL.EscapedPath()
				w.WriteHeader(tc.status)
			}))
			target, err := authority.MessageAttachmentURL("draft-1", "file-1")
			if err != nil {
				t.Fatal(err)
			}
			err = client.DeleteDraftAttachment(context.Background(), target, tok)
			if tc.want == nil && err != nil || tc.want != nil && !errors.Is(err, tc.want) {
				t.Fatalf("error = %v, want %v", err, tc.want)
			}
			if hits.Load() != 1 || method != http.MethodDelete || !strings.HasSuffix(path, "/attachments/file-1") {
				t.Fatalf("requests = %d, %s %s, want one DELETE of the attachment path", hits.Load(), method, path)
			}
		})
	}
}
