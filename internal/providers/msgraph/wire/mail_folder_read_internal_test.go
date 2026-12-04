package wire

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"einfach-mail/internal/domain/shared"
	"einfach-mail/internal/providers/msgraph/auth"
	"einfach-mail/internal/providers/msgraph/transport"
)

// A batch that cannot be built must fail before any batch is dispatched. Otherwise the
// caller sees a bare error for a run that already changed messages and drops its marker.
func TestSubmitFolderReadBatches_ConstructionFailureIsPreDispatch(t *testing.T) {
	t.Parallel()

	var posts atomic.Int32
	srv := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		posts.Add(1)
		var req struct {
			Requests []struct {
				ID string `json:"id"`
			} `json:"requests"`
		}
		_ = json.NewDecoder(r.Body).Decode(&req)
		parts := make([]string, 0, len(req.Requests))
		for _, sub := range req.Requests {
			parts = append(parts, `{"id":"`+sub.ID+`","status":200,"body":{"isRead":true}}`)
		}
		_, _ = w.Write([]byte(`{"responses":[` + strings.Join(parts, ",") + `]}`))
	}))
	t.Cleanup(srv.Close)
	endpoint, err := url.Parse(srv.URL + "/v1.0/me")
	if err != nil {
		t.Fatal(err)
	}
	authority, err := transport.NewLoopbackAuthorityFromProfileEndpoint(endpoint)
	if err != nil {
		t.Fatal(err)
	}
	api := NewAPI(authority, transport.NewClient(transport.ClientConfig{HTTPTransport: srv.Client().Transport}))
	token, err := auth.NewAccessToken("synthetic-token", time.Date(2030, 1, 7, 10, 0, 0, 0, time.UTC), time.Hour)
	if err != nil {
		t.Fatal(err)
	}

	ids := make([]shared.MessageID, 30)
	for i := range ids {
		ids[i], _ = shared.NewMessageID("em-verify-" + string(rune('a'+i%26)) + string(rune('a'+i/26)))
	}
	ids[25] = shared.MessageID{} // unbuildable batch-2 sub-request

	if _, err := api.submitFolderReadBatches(context.Background(), ids, token); err == nil {
		t.Fatal("submitFolderReadBatches succeeded with an unbuildable sub-request")
	}
	if got := posts.Load(); got != 0 {
		t.Fatalf("dispatched %d batches before a later batch failed to build, want 0", got)
	}
}
