package provider_test

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"log"
	"log/slog"
	"net/http"
	"strings"
	"sync"
	"testing"
	"time"

	appmail "einfach-mail/internal/application/mail"
	appshared "einfach-mail/internal/application/shared"
	domainaccount "einfach-mail/internal/domain/account"
	domainmail "einfach-mail/internal/domain/mail"
	"einfach-mail/internal/domain/shared"
	"einfach-mail/internal/domain/shared/redacttest"
	"einfach-mail/internal/providers/msgraph/provider"
)

const searchSelect = "id%2Csubject%2Cfrom%2Csender%2CreceivedDateTime%2CisRead%2Cflag%2CbodyPreview%2ChasAttachments%2Cimportance"

type searchRequest struct {
	method, path, rawQuery, prefer, consistency string
}

// searchServer answers the folder-scoped message search and records what the
// provider sent. respond writes the answer for the nth search request.
type searchServer struct {
	mu       sync.Mutex
	requests []searchRequest
	respond  func(n int, host string, w http.ResponseWriter)
}

func (s *searchServer) handle(w http.ResponseWriter, r *http.Request) {
	s.mu.Lock()
	s.requests = append(s.requests, searchRequest{
		method: r.Method, path: r.URL.Path, rawQuery: r.URL.RawQuery,
		prefer: r.Header.Get("Prefer"), consistency: r.Header.Get("ConsistencyLevel"),
	})
	n := len(s.requests)
	s.mu.Unlock()
	w.Header().Set("Content-Type", "application/json")
	s.respond(n, r.Host, w)
}

func (s *searchServer) seen() []searchRequest {
	s.mu.Lock()
	defer s.mu.Unlock()
	return append([]searchRequest(nil), s.requests...)
}

func newSearchProvider(t *testing.T, respond func(n int, host string, w http.ResponseWriter)) (*provider.Provider, shared.AccountID, *searchServer) {
	t.Helper()
	s := &searchServer{respond: respond}
	p, accountID := connectWithMux(t, s.handle, nil)
	return p, accountID, s
}

func searchFolder(accountID shared.AccountID) domainmail.FolderReference {
	id, _ := shared.NewFolderID("inbox-id")
	return domainmail.NewFolderReference(accountID, id)
}

func parseQuery(t *testing.T, text string) domainmail.SearchQuery {
	t.Helper()
	q, err := domainmail.ParseSearchQuery(text)
	if err != nil {
		t.Fatalf("ParseSearchQuery(%q): %v", text, err)
	}
	return q
}

func noCursor() shared.Option[appmail.SearchCursor] { return shared.None[appmail.SearchCursor]() }

func TestGraphDeclaresServerSearch(t *testing.T) {
	t.Parallel()
	p, accountID, _ := newSearchProvider(t, func(int, string, http.ResponseWriter) {})
	caps, err := p.MailCapabilities(context.Background(), accountID)
	if err != nil || !caps.Supports(domainaccount.MailActionSearchServer) {
		t.Fatalf("MailCapabilities = %v, %v, want server search", caps, err)
	}
}

func TestGraphSearchSendsOneFolderScopedPhraseRequest(t *testing.T) {
	t.Parallel()
	p, accountID, s := newSearchProvider(t, func(_ int, _ string, w http.ResponseWriter) {
		_, _ = w.Write([]byte(`{"value":[]}`))
	})
	_, err := p.SearchMessages(context.Background(), searchFolder(accountID), parseQuery(t, `say "hi" OR from:x`), noCursor())
	if err != nil {
		t.Fatalf("SearchMessages: %v", err)
	}
	got := s.seen()
	if len(got) != 1 {
		t.Fatalf("Graph saw %d requests, want 1", len(got))
	}
	want := searchRequest{
		method:   http.MethodGet,
		path:     "/v1.0/me/mailFolders/inbox-id/messages",
		rawQuery: `$search=%22say%20%5C%22hi%5C%22%20OR%20from%3Ax%22&$select=` + searchSelect + `&$top=50`,
		prefer:   `IdType="ImmutableId"`,
	}
	if got[0] != want {
		t.Fatalf("request = %+v\nwant      %+v", got[0], want)
	}
}

const searchPageBody = `{"value":[
 {"id":"hit-1","subject":"Quarterly report","from":{"emailAddress":{"name":"Erin Example","address":"erin@example.test"}},
  "sender":{"emailAddress":{"address":"erin@example.test"}},"receivedDateTime":"2018-05-01T09:00:00Z","isRead":true,
  "flag":{"flagStatus":"flagged"},"bodyPreview":"Synthetic preview","hasAttachments":true,"importance":"high"},
 {"id":"hit-2","subject":null,"from":null,"sender":null,"receivedDateTime":"2018-04-01T09:00:00Z","isRead":false}
]}`

func TestGraphSearchDecodesHitsThroughTheDeltaDecoder(t *testing.T) {
	t.Parallel()
	p, accountID, _ := newSearchProvider(t, func(_ int, _ string, w http.ResponseWriter) {
		_, _ = w.Write([]byte(searchPageBody))
	})
	folder := searchFolder(accountID)
	page, err := p.SearchMessages(context.Background(), folder, parseQuery(t, "report"), noCursor())
	if err != nil {
		t.Fatalf("SearchMessages: %v", err)
	}
	if _, more := page.Next.Get(); more || len(page.Hits) != 2 {
		t.Fatalf("page = %d hits, more=%v, want 2 hits and no next page", len(page.Hits), more)
	}
	first := page.Hits[0]
	meta := first.Message.Metadata()
	if first.Folder != folder || first.Message.Folder() != folder || first.Cached ||
		first.Message.ID().Value() != "hit-1" {
		t.Fatalf("hit 1 = %+v, want an uncached hit of the searched folder", first)
	}
	if subject, _ := meta.Subject().Get(); subject != "Quarterly report" ||
		!meta.ReceivedAt().Equal(time.Date(2018, 5, 1, 9, 0, 0, 0, time.UTC)) ||
		meta.ReadState() != domainmail.ReadStateRead {
		t.Errorf("hit 1 metadata = %v", meta)
	}
	if preview, ok := meta.Preview().Get(); !ok || preview.Value() != "Synthetic preview" {
		t.Errorf("hit 1 preview = %v, %v", preview, ok)
	}
	if status, ok := meta.FollowUpFlagStatus().Get(); !ok || status != domainmail.FollowUpFlagged {
		t.Errorf("hit 1 flag = %v, %v", status, ok)
	}
	second := page.Hits[1].Message.Metadata()
	if _, ok := second.Subject().Get(); ok || second.ReadState() != domainmail.ReadStateUnread {
		t.Errorf("hit 2 (null subject) metadata = %v, want no subject and unread", second)
	}
}

// A record that lacks a field a message needs is dropped, as sync drops it;
// it does not fail the page.
func TestGraphSearchSkipsIncompleteRecords(t *testing.T) {
	t.Parallel()
	p, accountID, _ := newSearchProvider(t, func(_ int, _ string, w http.ResponseWriter) {
		_, _ = w.Write([]byte(`{"value":[{"id":"partial","subject":"x"},
		 {"id":"whole","subject":"x","from":null,"sender":null,"receivedDateTime":"2018-05-01T09:00:00Z","isRead":true}]}`))
	})
	page, err := p.SearchMessages(context.Background(), searchFolder(accountID), parseQuery(t, "x"), noCursor())
	if err != nil || len(page.Hits) != 1 || page.Hits[0].Message.ID().Value() != "whole" {
		t.Fatalf("SearchMessages = %d hits, %v, want only the complete record", len(page.Hits), err)
	}
}

func TestGraphSearchPagesByTheOpaqueNextLinkOnly(t *testing.T) {
	t.Parallel()
	const nextQuery = `$search=%22report%22&$select=` + searchSelect + `&$top=50&$skiptoken=opaque-token`
	p, accountID, s := newSearchProvider(t, func(n int, host string, w http.ResponseWriter) {
		if n == 1 {
			_, _ = fmt.Fprintf(w, `{"value":[],"@odata.nextLink":"https://%s/v1.0/me/mailFolders/inbox-id/messages?%s"}`, host, nextQuery)
			return
		}
		_, _ = w.Write([]byte(`{"value":[]}`))
	})
	folder := searchFolder(accountID)
	first, err := p.SearchMessages(context.Background(), folder, parseQuery(t, "report"), noCursor())
	if err != nil {
		t.Fatalf("first page: %v", err)
	}
	cursor, ok := first.Next.Get()
	if !ok {
		t.Fatal("the first page has no cursor although Graph sent a nextLink")
	}
	if text := redacttest.Format(cursor); strings.Contains(text, "opaque-token") || strings.Contains(text, "report") {
		t.Fatalf("the cursor prints its link: %q", text)
	}
	last, err := p.SearchMessages(context.Background(), folder, parseQuery(t, "report"), shared.Some(cursor))
	if err != nil {
		t.Fatalf("second page: %v", err)
	}
	if _, more := last.Next.Get(); more {
		t.Error("the last page still has a cursor")
	}
	got := s.seen()
	if len(got) != 2 || got[1].path != "/v1.0/me/mailFolders/inbox-id/messages" || got[1].rawQuery != nextQuery {
		t.Fatalf("second request = %+v, want exactly the nextLink with nothing added", got)
	}
	for _, r := range got {
		for _, forbidden := range []string{"$skip=", "$orderby", "$filter"} {
			if strings.Contains(r.rawQuery, forbidden) {
				t.Errorf("request %q carries %s", r.rawQuery, forbidden)
			}
		}
		if r.prefer != `IdType="ImmutableId"` || r.consistency != "" {
			t.Errorf("request headers Prefer=%q ConsistencyLevel=%q", r.prefer, r.consistency)
		}
	}
}

func TestGraphSearchRefusesLinksOffTheAuthority(t *testing.T) {
	t.Parallel()
	for name, link := range map[string]string{
		"another host":   "https://evil.example/v1.0/me/mailFolders/inbox-id/messages?$skiptoken=x",
		"plain http":     "http://graph.microsoft.com/v1.0/me/messages?$skiptoken=x",
		"beta":           "https://graph.microsoft.com/beta/me/messages?$skiptoken=x",
		"user info":      "https://user:pw@graph.microsoft.com/v1.0/me/messages?$skiptoken=x",
		"path traversal": "https://graph.microsoft.com/v1.0/../beta/me/messages",
	} {
		t.Run("nextLink "+name, func(t *testing.T) {
			t.Parallel()
			p, accountID, _ := newSearchProvider(t, func(_ int, _ string, w http.ResponseWriter) {
				_, _ = fmt.Fprintf(w, `{"value":[],"@odata.nextLink":%q}`, link)
			})
			_, err := p.SearchMessages(context.Background(), searchFolder(accountID), parseQuery(t, "report"), noCursor())
			if !errors.Is(err, appshared.ErrInvalidResponse) {
				t.Fatalf("error = %v, want ErrInvalidResponse", err)
			}
		})
		t.Run("cursor "+name, func(t *testing.T) {
			t.Parallel()
			p, accountID, s := newSearchProvider(t, func(int, string, http.ResponseWriter) {})
			_, err := p.SearchMessages(context.Background(), searchFolder(accountID), parseQuery(t, "report"),
				shared.Some(appmail.NewSearchCursor(link)))
			if !errors.Is(err, appshared.ErrInvalidResponse) {
				t.Fatalf("error = %v, want ErrInvalidResponse", err)
			}
			if n := len(s.seen()); n != 0 {
				t.Fatalf("a refused cursor still sent %d requests", n)
			}
		})
	}
}

func TestGraphSearchMapsFailuresToCategoriesWithoutTheQuery(t *testing.T) {
	t.Parallel()
	const canary = "canary-search-text"
	for name, tc := range map[string]struct {
		respond func(w http.ResponseWriter)
		want    error
	}{
		"400 rejected $search": {func(w http.ResponseWriter) {
			w.WriteHeader(http.StatusBadRequest)
			_, _ = w.Write([]byte(`{"error":{"code":"BadRequest","message":"` + canary + ` is not a valid search"}}`))
		}, appshared.ErrUnsupportedOperation},
		"429 throttled": {func(w http.ResponseWriter) {
			w.Header().Set("Retry-After", "1")
			w.WriteHeader(http.StatusTooManyRequests)
		}, appshared.ErrRateLimited},
		"500":            {func(w http.ResponseWriter) { w.WriteHeader(http.StatusInternalServerError) }, appshared.ErrServiceUnavailable},
		"malformed JSON": {func(w http.ResponseWriter) { _, _ = w.Write([]byte(`{"value":`)) }, appshared.ErrInvalidResponse},
		"no value list":  {func(w http.ResponseWriter) { _, _ = w.Write([]byte(`{}`)) }, appshared.ErrInvalidResponse},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			p, accountID, _ := newSearchProvider(t, func(_ int, _ string, w http.ResponseWriter) { tc.respond(w) })
			_, err := p.SearchMessages(context.Background(), searchFolder(accountID), parseQuery(t, canary), noCursor())
			if !errors.Is(err, tc.want) {
				t.Fatalf("error = %v, want %v", err, tc.want)
			}
			if text := fmt.Sprintf("%v|%+v|%#v", err, err, err); strings.Contains(text, canary) {
				t.Fatalf("error leaks the query: %q", text)
			}
		})
	}
}

// A dropped connection is the offline case: the category is the same
// "service unavailable" every other read reports.
func TestGraphSearchOfflineIsServiceUnavailable(t *testing.T) {
	t.Parallel()
	p, accountID, _ := newSearchProvider(t, func(_ int, _ string, w http.ResponseWriter) {
		conn, _, err := w.(http.Hijacker).Hijack()
		if err == nil {
			_ = conn.Close()
		}
	})
	_, err := p.SearchMessages(context.Background(), searchFolder(accountID), parseQuery(t, "canary-search-text"), noCursor())
	if !errors.Is(err, appshared.ErrServiceUnavailable) {
		t.Fatalf("error = %v, want ErrServiceUnavailable", err)
	}
	if strings.Contains(fmt.Sprintf("%v|%+v|%#v", err, err, err), "canary-search-text") {
		t.Fatalf("error leaks the query: %v", err)
	}
}

func TestGraphSearchStopsWhenTheContextIsCancelled(t *testing.T) {
	t.Parallel()
	started, release := make(chan struct{}), make(chan struct{})
	var once sync.Once
	p, accountID, _ := newSearchProvider(t, func(_ int, _ string, w http.ResponseWriter) {
		once.Do(func() { close(started) })
		<-release
		_, _ = w.Write([]byte(`{"value":[]}`))
	})
	// Registered after the server's own cleanup, so it runs first and lets the
	// held handler return before the server waits for it.
	t.Cleanup(func() { close(release) })
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan error, 1)
	go func() {
		_, err := p.SearchMessages(ctx, searchFolder(accountID), parseQuery(t, "report"), noCursor())
		done <- err
	}()
	select {
	case <-started:
	case err := <-done:
		t.Fatalf("SearchMessages returned %v before sending a request", err)
	case <-time.After(5 * time.Second):
		t.Fatal("SearchMessages sent no request")
	}
	cancel()
	select {
	case err := <-done:
		if !errors.Is(err, context.Canceled) {
			t.Fatalf("error = %v, want context.Canceled", err)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("cancelling did not abort the search request")
	}
}

// TestGraphSearchLeavesNoQueryTextInLogsOrErrors runs every Graph search path
// with a canary query. It is not parallel: it swaps the process-wide loggers.
func TestGraphSearchLeavesNoQueryTextInLogsOrErrors(t *testing.T) {
	const canary = "canary-7f3a-graph-query"
	var logs bytes.Buffer
	prevSlog, prevLog, prevFlags := slog.Default(), log.Writer(), log.Flags()
	slog.SetDefault(slog.New(slog.NewTextHandler(&logs, &slog.HandlerOptions{Level: slog.LevelDebug})))
	log.SetOutput(&logs)
	t.Cleanup(func() {
		slog.SetDefault(prevSlog)
		log.SetOutput(prevLog)
		log.SetFlags(prevFlags)
	})

	statuses := []int{http.StatusOK, http.StatusBadRequest, http.StatusTooManyRequests, http.StatusInternalServerError, http.StatusForbidden}
	p, accountID, _ := newSearchProvider(t, func(n int, host string, w http.ResponseWriter) {
		status := statuses[(n-1)%len(statuses)]
		w.WriteHeader(status)
		if status == http.StatusOK {
			_, _ = fmt.Fprintf(w, `{"value":[],"@odata.nextLink":"https://%s/v1.0/me/mailFolders/inbox-id/messages?$search=%%22%s%%22"}`, host, canary)
			return
		}
		_, _ = w.Write([]byte(`{"error":{"message":"` + canary + `"}}`))
	})
	folder, query := searchFolder(accountID), parseQuery(t, canary)
	var seen []string
	for range statuses {
		page, err := p.SearchMessages(context.Background(), folder, query, noCursor())
		seen = append(seen, redacttest.Format(page), redacttest.Format(query))
		if err != nil {
			seen = append(seen, fmt.Sprintf("%v|%+v|%#v", err, err, err))
		}
		if cursor, ok := page.Next.Get(); ok {
			seen = append(seen, redacttest.Format(cursor))
		}
	}
	for _, text := range append(seen, logs.String()) {
		if strings.Contains(text, canary) {
			t.Fatalf("query text leaked: %q", text)
		}
	}
	if logs.Len() != 0 {
		t.Fatalf("a Graph search wrote to the logs: %q", logs.String())
	}
}
