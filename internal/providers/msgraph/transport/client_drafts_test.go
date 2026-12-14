package transport_test

import (
	"context"
	"errors"
	"net/http"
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
