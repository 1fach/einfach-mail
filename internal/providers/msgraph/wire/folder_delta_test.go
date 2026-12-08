package wire_test

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"strings"
	"sync"
	"testing"

	"einfach-mail/internal/domain/mail"
	"einfach-mail/internal/domain/shared"
	"einfach-mail/internal/providers/msgraph/transport"
	"einfach-mail/internal/providers/msgraph/wire"
)

func noCursor() shared.Option[mail.FolderDeltaCursor] {
	return shared.None[mail.FolderDeltaCursor]()
}

func cursorAt(t *testing.T, link string) shared.Option[mail.FolderDeltaCursor] {
	t.Helper()
	root, err := shared.NewFolderID("synthetic-root")
	if err != nil {
		t.Fatal(err)
	}
	return shared.Some(mail.NewFolderDeltaCursor(mail.NewDeltaLink(link), root))
}

type deltaRequest struct {
	path, query, prefer string
}

type deltaRequestLog struct {
	mu       sync.Mutex
	requests []deltaRequest
}

func (l *deltaRequestLog) record(r *http.Request) {
	l.mu.Lock()
	defer l.mu.Unlock()
	l.requests = append(l.requests, deltaRequest{path: r.URL.Path, query: r.URL.RawQuery, prefer: r.Header.Get("Prefer")})
}

func (l *deltaRequestLog) all() []deltaRequest {
	l.mu.Lock()
	defer l.mu.Unlock()
	return append([]deltaRequest(nil), l.requests...)
}

func TestAPI_FolderDeltaInitialRoundPagesAndParsesChanges(t *testing.T) {
	t.Parallel()

	var log deltaRequestLog
	_, api := newWireTLSFixture(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		log.record(r)
		if r.URL.Query().Get("$skiptoken") == "" {
			_, _ = fmt.Fprintf(w, `{"value":[
				{"id":"inbox","displayName":"Inbox","parentFolderId":"root","isHidden":false,"unreadItemCount":3,"childFolderCount":1},
				{"id":"hidden","displayName":"Hidden","parentFolderId":"root","isHidden":true,"unreadItemCount":9}
			],"@odata.nextLink":"https://%s/v1.0/me/mailFolders/delta?$skiptoken=page-2"}`, r.Host)
			return
		}
		_, _ = fmt.Fprintf(w, `{"value":[
			{"id":"child","displayName":"Child","parentFolderId":"inbox","isHidden":false,"unreadItemCount":"bad"},
			{"id":"gone","@removed":{"reason":"deleted"}}
		],"@odata.deltaLink":"https://%s/v1.0/me/mailFolders/delta?$deltatoken=done"}`, r.Host)
	}))

	round, err := api.FolderDelta(context.Background(), noCursor(), syntheticToken(t))
	if err != nil {
		t.Fatalf("FolderDelta: %v", err)
	}

	requests := log.all()
	if len(requests) != 2 || requests[0].path != "/v1.0/me/mailFolders/delta" || requests[0].query != "" {
		t.Fatalf("requests = %+v, want the bare delta URL then the skiptoken page", requests)
	}
	for _, request := range requests {
		if request.prefer != "" {
			t.Fatalf("request sent Prefer %q; folder delta must not request immutable ids", request.prefer)
		}
	}
	if !round.IsInitial() || !strings.HasSuffix(round.NextLink().Value(), "/v1.0/me/mailFolders/delta?$deltatoken=done") {
		t.Fatalf("round initial = %v, next = %q", round.IsInitial(), round.NextLink().Value())
	}
	changes := round.Changes()
	if len(changes) != 4 {
		t.Fatalf("changes = %d, want 4", len(changes))
	}
	inbox := changes[0]
	parent, _ := inbox.ParentID().Get()
	if unread, ok := inbox.UnreadCount().Get(); inbox.ID().Value() != "inbox" || inbox.DisplayName() != "Inbox" ||
		parent.Value() != "root" || !ok || unread != 3 || inbox.IsHidden() || inbox.IsRemoved() {
		t.Fatalf("inbox change = %+v", inbox)
	}
	if !changes[1].IsHidden() {
		t.Fatal("hidden folder not marked hidden")
	}
	if changes[2].UnreadCount().IsSome() {
		t.Fatal("a malformed unread count should decode as unknown")
	}
	if !changes[3].IsRemoved() || changes[3].ID().Value() != "gone" {
		t.Fatalf("removal change = %+v", changes[3])
	}
}

func TestAPI_FolderDeltaContinuationStartsFromTheSavedLink(t *testing.T) {
	t.Parallel()

	var log deltaRequestLog
	srv, api := newWireTLSFixture(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		log.record(r)
		_, _ = fmt.Fprintf(w, `{"value":[],"@odata.deltaLink":"https://%s/v1.0/me/mailFolders/delta?$deltatoken=next"}`, r.Host)
	}))

	round, err := api.FolderDelta(context.Background(), cursorAt(t, srv.URL+"/v1.0/me/mailFolders/delta?$deltatoken=saved"), syntheticToken(t))
	if err != nil {
		t.Fatalf("FolderDelta: %v", err)
	}

	requests := log.all()
	if len(requests) != 1 || requests[0].query != "$deltatoken=saved" {
		t.Fatalf("requests = %+v, want one request carrying the saved token", requests)
	}
	if round.IsInitial() || len(round.Changes()) != 0 || !strings.HasSuffix(round.NextLink().Value(), "$deltatoken=next") {
		t.Fatalf("round = %v", round)
	}
}

func TestAPI_FolderDeltaRejectsUnsafeOrMalformedPages(t *testing.T) {
	t.Parallel()

	cases := []struct {
		name string
		body func(host string) string
		want error
	}{
		{"spoofed nextLink host", func(string) string {
			return `{"value":[],"@odata.nextLink":"https://evil.example/v1.0/me/mailFolders/delta?$skiptoken=x"}`
		}, transport.ErrUnsafeLink},
		{"spoofed deltaLink host", func(string) string {
			return `{"value":[],"@odata.deltaLink":"https://evil.example/v1.0/me/mailFolders/delta?$deltatoken=x"}`
		}, transport.ErrUnsafeLink},
		{"beta nextLink", func(host string) string {
			return `{"value":[],"@odata.nextLink":"https://` + host + `/beta/me/mailFolders/delta?$skiptoken=x"}`
		}, transport.ErrUnsafeLink},
		{"beta deltaLink", func(host string) string {
			return `{"value":[],"@odata.deltaLink":"https://` + host + `/beta/me/mailFolders/delta?$deltatoken=x"}`
		}, transport.ErrUnsafeLink},
		{"link to another resource", func(host string) string {
			return `{"value":[],"@odata.deltaLink":"https://` + host + `/v1.0/me/messages/delta?$deltatoken=x"}`
		}, transport.ErrUnsafeLink},
		{"link without a state token", func(host string) string {
			return `{"value":[],"@odata.deltaLink":"https://` + host + `/v1.0/me/mailFolders/delta"}`
		}, transport.ErrUnsafeLink},
		{"nextLink to another resource", func(host string) string {
			return `{"value":[],"@odata.nextLink":"https://` + host + `/v1.0/me/messages/delta?$skiptoken=x"}`
		}, transport.ErrUnsafeLink},
		{"nextLink without a state token", func(host string) string {
			return `{"value":[],"@odata.nextLink":"https://` + host + `/v1.0/me/mailFolders/delta"}`
		}, transport.ErrUnsafeLink},
		{"oversized nextLink", func(host string) string {
			return `{"value":[],"@odata.nextLink":"https://` + host + `/v1.0/me/mailFolders/delta?$skiptoken=` + strings.Repeat("a", transport.MaxFolderDeltaURLBytes) + `"}`
		}, transport.ErrResponseTooLarge},
		{"link with userinfo", func(host string) string {
			return `{"value":[],"@odata.deltaLink":"https://user@` + host + `/v1.0/me/mailFolders/delta?$deltatoken=x"}`
		}, transport.ErrUnsafeLink},
		{"oversized link", func(host string) string {
			return `{"value":[],"@odata.deltaLink":"https://` + host + `/v1.0/me/mailFolders/delta?$deltatoken=` + strings.Repeat("a", transport.MaxFolderDeltaURLBytes) + `"}`
		}, transport.ErrResponseTooLarge},
		{"both links", func(host string) string {
			return `{"value":[],"@odata.nextLink":"https://` + host + `/v1.0/me/mailFolders/delta?$skiptoken=x","@odata.deltaLink":"https://` + host + `/v1.0/me/mailFolders/delta?$deltatoken=x"}`
		}, transport.ErrInvalidResponse},
		{"neither link", func(string) string { return `{"value":[]}` }, transport.ErrInvalidResponse},
		{"missing value", func(host string) string {
			return `{"@odata.deltaLink":"https://` + host + `/v1.0/me/mailFolders/delta?$deltatoken=x"}`
		}, transport.ErrInvalidResponse},
		{"not json", func(string) string { return `<html>` }, transport.ErrInvalidResponse},
		{"removal without id", func(host string) string {
			return `{"value":[{"@removed":{}}],"@odata.deltaLink":"https://` + host + `/v1.0/me/mailFolders/delta?$deltatoken=x"}`
		}, transport.ErrInvalidResponse},
		{"upsert without name", func(host string) string {
			return `{"value":[{"id":"a","parentFolderId":"r"}],"@odata.deltaLink":"https://` + host + `/v1.0/me/mailFolders/delta?$deltatoken=x"}`
		}, transport.ErrInvalidResponse},
		{"upsert with empty name", func(host string) string {
			return `{"value":[{"id":"a","displayName":"","parentFolderId":"r"}],"@odata.deltaLink":"https://` + host + `/v1.0/me/mailFolders/delta?$deltatoken=x"}`
		}, transport.ErrInvalidRecord},
		{"upsert with empty id", func(host string) string {
			return `{"value":[{"id":"","displayName":"A","parentFolderId":"r"}],"@odata.deltaLink":"https://` + host + `/v1.0/me/mailFolders/delta?$deltatoken=x"}`
		}, transport.ErrInvalidRecord},
		{"upsert naming itself as parent", func(host string) string {
			return `{"value":[{"id":"a","displayName":"A","parentFolderId":"a"}],"@odata.deltaLink":"https://` + host + `/v1.0/me/mailFolders/delta?$deltatoken=x"}`
		}, transport.ErrInvalidRecord},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			_, api := newWireTLSFixture(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				_, _ = w.Write([]byte(tc.body(r.Host)))
			}))
			if _, err := api.FolderDelta(context.Background(), noCursor(), syntheticToken(t)); !errors.Is(err, tc.want) {
				t.Fatalf("FolderDelta error = %v, want %v", err, tc.want)
			}
		})
	}
}

func TestAPI_FolderDeltaRejectsAnUnsafeSavedLink(t *testing.T) {
	t.Parallel()
	var hits int
	var mu sync.Mutex
	_, api := newWireTLSFixture(t, http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		mu.Lock()
		hits++
		mu.Unlock()
		_, _ = w.Write([]byte(`{"value":[]}`))
	}))
	for _, link := range []string{
		"https://evil.example/v1.0/me/mailFolders/delta?$deltatoken=x",
		"https://127.0.0.1:1/beta/me/mailFolders/delta?$deltatoken=x",
		"",
	} {
		if _, err := api.FolderDelta(context.Background(), cursorAt(t, link), syntheticToken(t)); !errors.Is(err, transport.ErrUnsafeLink) {
			t.Fatalf("saved link %q error = %v, want ErrUnsafeLink", link, err)
		}
	}
	if hits != 0 {
		t.Fatalf("server hits = %d; an unsafe saved link must not be sent", hits)
	}
}

func TestAPI_FolderDeltaStopsARepeatedNextLink(t *testing.T) {
	t.Parallel()
	_, api := newWireTLSFixture(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_, _ = fmt.Fprintf(w, `{"value":[],"@odata.nextLink":"https://%s/v1.0/me/mailFolders/delta?$skiptoken=loop"}`, r.Host)
	}))
	if _, err := api.FolderDelta(context.Background(), noCursor(), syntheticToken(t)); !errors.Is(err, transport.ErrUnsafeLink) {
		t.Fatalf("FolderDelta error = %v, want ErrUnsafeLink for the repeated link", err)
	}
}

func TestAPI_FolderDeltaStopsAfterThePageBudget(t *testing.T) {
	t.Parallel()
	var mu sync.Mutex
	pages := 0
	_, api := newWireTLSFixture(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		mu.Lock()
		pages++
		page := pages
		mu.Unlock()
		_, _ = fmt.Fprintf(w, `{"value":[],"@odata.nextLink":"https://%s/v1.0/me/mailFolders/delta?$skiptoken=p%d"}`, r.Host, page)
	}))
	if _, err := api.FolderDelta(context.Background(), noCursor(), syntheticToken(t)); !errors.Is(err, transport.ErrPaginationLimitExceeded) {
		t.Fatalf("FolderDelta error = %v, want ErrPaginationLimitExceeded", err)
	}
	if pages != wire.MaxPaginationPages {
		t.Fatalf("pages fetched = %d, want the budget of %d", pages, wire.MaxPaginationPages)
	}
}

func TestAPI_FolderDeltaRejectsAContinuationGraphNoLongerAccepts(t *testing.T) {
	t.Parallel()

	cases := []struct {
		name   string
		status int
		body   string
		resume bool
		want   error
	}{
		{"410 on a continuation", http.StatusGone, `{"error":{"code":"syncStateNotFound","message":"m"}}`, true, transport.ErrDeltaCursorRejected},
		{"410 with no body on a continuation", http.StatusGone, ``, true, transport.ErrDeltaCursorRejected},
		{"400 syncStateNotFound", http.StatusBadRequest, `{"error":{"code":"syncStateNotFound","message":"m"}}`, true, transport.ErrDeltaCursorRejected},
		{"400 resyncRequired", http.StatusBadRequest, `{"error":{"code":"resyncRequired","message":"m"}}`, true, transport.ErrDeltaCursorRejected},
		{"400 another error code", http.StatusBadRequest, `{"error":{"code":"invalidRequest","message":"m"}}`, true, transport.ErrTransport},
		{"400 with an unreadable body", http.StatusBadRequest, `nope`, true, transport.ErrTransport},
		{"404 on a continuation", http.StatusNotFound, `{"error":{"code":"syncStateNotFound","message":"m"}}`, true, transport.ErrDeltaCursorRejected},
		{"401 on a continuation", http.StatusUnauthorized, ``, true, transport.ErrAccessTokenRejected},
		{"403 on a continuation", http.StatusForbidden, ``, true, transport.ErrAccessDenied},
		{"503 on a continuation", http.StatusServiceUnavailable, ``, true, transport.ErrTransport},
		{"410 on an initial query", http.StatusGone, `{"error":{"code":"syncStateNotFound","message":"m"}}`, false, transport.ErrTransport},
		{"400 syncStateNotFound on an initial query", http.StatusBadRequest, `{"error":{"code":"syncStateNotFound","message":"m"}}`, false, transport.ErrTransport},
		{"401 on an initial query", http.StatusUnauthorized, ``, false, transport.ErrAccessTokenRejected},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			srv, api := newWireTLSFixture(t, http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
				w.WriteHeader(tc.status)
				_, _ = w.Write([]byte(tc.body))
			}))
			continuation := noCursor()
			if tc.resume {
				continuation = cursorAt(t, srv.URL+"/v1.0/me/mailFolders/delta?$deltatoken=saved")
			}
			if _, err := api.FolderDelta(context.Background(), continuation, syntheticToken(t)); !errors.Is(err, tc.want) {
				t.Fatalf("FolderDelta error = %v, want %v", err, tc.want)
			}
		})
	}
}

func TestAPI_FolderDeltaRejectsACursorOnAMidRoundPage(t *testing.T) {
	t.Parallel()
	var mu sync.Mutex
	calls := 0
	srv, api := newWireTLSFixture(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		mu.Lock()
		calls++
		first := calls == 1
		mu.Unlock()
		if first {
			_, _ = fmt.Fprintf(w, `{"value":[],"@odata.nextLink":"https://%s/v1.0/me/mailFolders/delta?$skiptoken=p2"}`, r.Host)
			return
		}
		w.WriteHeader(http.StatusGone)
	}))
	cursor := cursorAt(t, srv.URL+"/v1.0/me/mailFolders/delta?$deltatoken=saved")
	if _, err := api.FolderDelta(context.Background(), cursor, syntheticToken(t)); !errors.Is(err, transport.ErrDeltaCursorRejected) {
		t.Fatalf("FolderDelta error = %v, want ErrDeltaCursorRejected from the second page", err)
	}
}

func TestAPI_FolderUnreadCount(t *testing.T) {
	t.Parallel()
	folder := mail.NewFolderReference(mustAccount(t), mustFolder(t, "folder id/1"))

	t.Run("reads the count with a narrow select and no immutable ids", func(t *testing.T) {
		t.Parallel()
		var log deltaRequestLog
		_, api := newWireTLSFixture(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			log.record(r)
			_, _ = w.Write([]byte(`{"id":"folder id/1","unreadItemCount":7}`))
		}))
		unread, err := api.FolderUnreadCount(context.Background(), folder, syntheticToken(t))
		if count, ok := unread.Get(); err != nil || !ok || count != 7 {
			t.Fatalf("FolderUnreadCount = (%v, %v), err %v; want 7", count, ok, err)
		}
		requests := log.all()
		if len(requests) != 1 || requests[0].path != "/v1.0/me/mailFolders/folder id/1" ||
			requests[0].query != "$select=unreadItemCount" || requests[0].prefer != "" {
			t.Fatalf("requests = %+v", requests)
		}
	})

	t.Run("an absent or malformed count is unknown", func(t *testing.T) {
		t.Parallel()
		for _, body := range []string{`{"id":"x"}`, `{"unreadItemCount":-1}`, `{"unreadItemCount":"many"}`} {
			_, api := newWireTLSFixture(t, http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
				_, _ = w.Write([]byte(body))
			}))
			unread, err := api.FolderUnreadCount(context.Background(), folder, syntheticToken(t))
			if err != nil || unread.IsSome() {
				t.Fatalf("body %s: FolderUnreadCount = (%v, %v), want unknown", body, unread, err)
			}
		}
	})

	t.Run("a missing folder", func(t *testing.T) {
		t.Parallel()
		_, api := newWireTLSFixture(t, http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
			w.WriteHeader(http.StatusNotFound)
		}))
		if _, err := api.FolderUnreadCount(context.Background(), folder, syntheticToken(t)); !errors.Is(err, transport.ErrFolderNotFound) {
			t.Fatalf("error = %v, want ErrFolderNotFound", err)
		}
	})

	t.Run("an unreadable body", func(t *testing.T) {
		t.Parallel()
		_, api := newWireTLSFixture(t, http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
			_, _ = w.Write([]byte(`[1]`))
		}))
		if _, err := api.FolderUnreadCount(context.Background(), folder, syntheticToken(t)); !errors.Is(err, transport.ErrInvalidResponse) {
			t.Fatalf("error = %v, want ErrInvalidResponse", err)
		}
	})

	t.Run("a rejected token", func(t *testing.T) {
		t.Parallel()
		_, api := newWireTLSFixture(t, http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
			w.WriteHeader(http.StatusUnauthorized)
		}))
		if _, err := api.FolderUnreadCount(context.Background(), folder, syntheticToken(t)); !errors.Is(err, transport.ErrAccessTokenRejected) {
			t.Fatalf("error = %v, want ErrAccessTokenRejected", err)
		}
	})
}

func mustAccount(t *testing.T) shared.AccountID {
	t.Helper()
	id, err := shared.NewAccountID("acc-1")
	if err != nil {
		t.Fatal(err)
	}
	return id
}

func mustFolder(t *testing.T, value string) shared.FolderID {
	t.Helper()
	id, err := shared.NewFolderID(value)
	if err != nil {
		t.Fatal(err)
	}
	return id
}
