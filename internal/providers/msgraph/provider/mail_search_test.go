package provider_test

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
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

const searchSelect = "id%2Csubject%2Cfrom%2Csender%2CreceivedDateTime%2CisRead%2Cflag%2CbodyPreview%2ChasAttachments%2Cimportance%2CinferenceClassification%2Ccategories%2CisDraft"

type searchRequest struct {
	method, path, rawQuery, prefer, consistency string
}

// searchServer answers the folder-scoped message search and the id translation
// that follows it, and records what the provider sent. respond writes the
// answer for the nth search request. Graph returns REST ids for a search, so
// the default translation maps each id to "imm:" + id, the immutable form.
type searchServer struct {
	mu         sync.Mutex
	requests   []searchRequest
	translates []translateRequest
	respond    func(n int, host string, w http.ResponseWriter)
	// translate overrides the answer to a translateExchangeIds request.
	translate func(ids []string, w http.ResponseWriter)
}

type translateRequest struct {
	path, prefer string
	body         map[string]any
}

func (s *searchServer) handle(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Content-Type", "application/json")
	if r.Method == http.MethodPost && r.URL.Path == "/v1.0/me/translateExchangeIds" {
		var body struct {
			InputIDs []string `json:"inputIds"`
		}
		raw, _ := io.ReadAll(r.Body)
		_ = json.Unmarshal(raw, &body)
		var all map[string]any
		_ = json.Unmarshal(raw, &all)
		s.mu.Lock()
		s.translates = append(s.translates, translateRequest{path: r.URL.Path, prefer: r.Header.Get("Prefer"), body: all})
		s.mu.Unlock()
		if s.translate != nil {
			s.translate(body.InputIDs, w)
			return
		}
		items := make([]map[string]string, 0, len(body.InputIDs))
		for _, id := range body.InputIDs {
			items = append(items, map[string]string{"sourceId": id, "targetId": "imm:" + id})
		}
		_ = json.NewEncoder(w).Encode(map[string]any{"value": items})
		return
	}
	s.mu.Lock()
	s.requests = append(s.requests, searchRequest{
		method: r.Method, path: r.URL.Path, rawQuery: r.URL.RawQuery,
		prefer: r.Header.Get("Prefer"), consistency: r.Header.Get("ConsistencyLevel"),
	})
	n := len(s.requests)
	s.mu.Unlock()
	s.respond(n, r.Host, w)
}

func (s *searchServer) translated() []translateRequest {
	s.mu.Lock()
	defer s.mu.Unlock()
	return append([]translateRequest(nil), s.translates...)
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
		// Graph does not honor ImmutableId for $search, so none is sent and the
		// REST ids it returns are translated afterwards.
		prefer: "",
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
		first.Message.ID().Value() != "imm:hit-1" {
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
	if err != nil || len(page.Hits) != 1 || page.Hits[0].Message.ID().Value() != "imm:whole" {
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
		if r.prefer != "" || r.consistency != "" {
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

// Graph returns REST ids for $search and ignores Prefer IdType="ImmutableId",
// while sync stores immutable ids. The provider translates every page's ids in
// one translateExchangeIds request so a hit carries the id the cache stores.
func TestGraphSearchTranslatesRestIDsToImmutableIDsInOneRequest(t *testing.T) {
	t.Parallel()
	p, accountID, s := newSearchProvider(t, func(_ int, _ string, w http.ResponseWriter) {
		_, _ = w.Write([]byte(searchPageBody))
	})
	page, err := p.SearchMessages(context.Background(), searchFolder(accountID), parseQuery(t, "report"), noCursor())
	if err != nil {
		t.Fatalf("SearchMessages: %v", err)
	}
	got := s.translated()
	if len(got) != 1 {
		t.Fatalf("Graph saw %d translate requests, want 1 for the whole page", len(got))
	}
	want := map[string]any{
		"inputIds":     []any{"hit-1", "hit-2"},
		"sourceIdType": "restId",
		"targetIdType": "restImmutableEntryId",
	}
	if fmt.Sprint(got[0].body) != fmt.Sprint(want) || got[0].prefer != "" {
		t.Fatalf("translate request = %+v, want %v with no Prefer", got[0], want)
	}
	if len(page.Hits) != 2 || page.Hits[0].Message.ID().Value() != "imm:hit-1" || page.Hits[1].Message.ID().Value() != "imm:hit-2" {
		t.Fatalf("hit ids = %v, want the translated immutable ids in order", page.Hits)
	}
}

func TestGraphSearchWithNoHitsSendsNoTranslateRequest(t *testing.T) {
	t.Parallel()
	p, accountID, s := newSearchProvider(t, func(_ int, _ string, w http.ResponseWriter) {
		_, _ = w.Write([]byte(`{"value":[{"id":"partial","subject":"x"}]}`))
	})
	if _, err := p.SearchMessages(context.Background(), searchFolder(accountID), parseQuery(t, "x"), noCursor()); err != nil {
		t.Fatalf("SearchMessages: %v", err)
	}
	if n := len(s.translated()); n != 0 {
		t.Fatalf("a page with no usable hit sent %d translate requests", n)
	}
}

// Regression for the live Outlook.com observation: every message the cache
// held also showed as a "Not on this device" server hit. The search id and the
// id sync stored are the same message in two formats; after the translation
// they are equal, so the merge keeps only the cached copy.
func TestGraphSearchHitsMergeWithTheCachedMessageSyncStored(t *testing.T) {
	t.Parallel()
	const restID = "AAMkAGI2NzE4Zg-rest-format="
	const immutableID = "AAkALgAAAAAAHYQDEapmEc2byACqAC-immutable-format="
	p, accountID, srv := newSearchProvider(t, func(_ int, _ string, w http.ResponseWriter) {
		_, _ = fmt.Fprintf(w, `{"value":[{"id":%q,"subject":"Quarterly report","from":null,"sender":null,
		 "receivedDateTime":"2018-05-01T09:00:00Z","isRead":true}]}`, restID)
	})
	srv.translate = func(ids []string, w http.ResponseWriter) {
		_, _ = fmt.Fprintf(w, `{"value":[{"sourceId":%q,"targetId":%q}]}`, ids[0], immutableID)
	}
	folder := searchFolder(accountID)
	page, err := p.SearchMessages(context.Background(), folder, parseQuery(t, "report"), noCursor())
	if err != nil || len(page.Hits) != 1 {
		t.Fatalf("SearchMessages = %d hits, %v", len(page.Hits), err)
	}
	if page.Hits[0].Message.ID().Value() != immutableID {
		t.Fatalf("hit id = %q, want the immutable id sync stores", page.Hits[0].Message.ID().Value())
	}
	cachedID, err := shared.NewMessageID(immutableID)
	if err != nil {
		t.Fatalf("NewMessageID: %v", err)
	}
	cached := appmail.SearchHit{
		Message: domainmail.NewMessage(folder, cachedID, page.Hits[0].Message.Metadata()),
		Folder:  folder, Cached: true,
	}
	merged := appmail.MergeSearchHits([]appmail.SearchHit{cached}, page.Hits)
	if len(merged) != 1 || !merged[0].Cached {
		t.Fatalf("merged = %d hits (first cached=%v), want the one cached copy", len(merged), len(merged) > 0 && merged[0].Cached)
	}
}

func TestGraphSearchFailsThePageWhenTheTranslationIsInconsistent(t *testing.T) {
	t.Parallel()
	for name, answer := range map[string]func(ids []string, w http.ResponseWriter){
		"a target is missing": func(ids []string, w http.ResponseWriter) {
			_, _ = fmt.Fprintf(w, `{"value":[{"sourceId":%q,"targetId":"imm:a"}]}`, ids[0])
		},
		"a source is unknown": func(ids []string, w http.ResponseWriter) {
			_, _ = fmt.Fprintf(w, `{"value":[{"sourceId":%q,"targetId":"x"},{"sourceId":"unknown","targetId":"y"}]}`, ids[0])
		},
		"a source repeats": func(ids []string, w http.ResponseWriter) {
			_, _ = fmt.Fprintf(w, `{"value":[{"sourceId":%q,"targetId":"x"},{"sourceId":%q,"targetId":"y"}]}`, ids[0], ids[0])
		},
		"an empty target": func(ids []string, w http.ResponseWriter) {
			_, _ = fmt.Fprintf(w, `{"value":[{"sourceId":%q,"targetId":""},{"sourceId":%q,"targetId":"y"}]}`, ids[0], ids[1])
		},
		"no value list": func(_ []string, w http.ResponseWriter) { _, _ = w.Write([]byte(`{}`)) },
		"malformed":     func(_ []string, w http.ResponseWriter) { _, _ = w.Write([]byte(`{"value":`)) },
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			p, accountID, s := newSearchProvider(t, func(_ int, _ string, w http.ResponseWriter) {
				_, _ = w.Write([]byte(searchPageBody))
			})
			s.translate = answer
			page, err := p.SearchMessages(context.Background(), searchFolder(accountID), parseQuery(t, "report"), noCursor())
			if !errors.Is(err, appshared.ErrInvalidResponse) || len(page.Hits) != 0 {
				t.Fatalf("SearchMessages = %d hits, %v, want no hits and ErrInvalidResponse", len(page.Hits), err)
			}
		})
	}
}

func TestGraphSearchMapsTranslationFailuresToCategoriesWithoutTheIDs(t *testing.T) {
	t.Parallel()
	for name, tc := range map[string]struct {
		respond func(w http.ResponseWriter)
		want    error
	}{
		"401": {func(w http.ResponseWriter) { w.WriteHeader(http.StatusUnauthorized) }, appshared.ErrSignInRequired},
		"403": {func(w http.ResponseWriter) { w.WriteHeader(http.StatusForbidden) }, appshared.ErrAccessDenied},
		"429": {func(w http.ResponseWriter) {
			w.Header().Set("Retry-After", "1")
			w.WriteHeader(http.StatusTooManyRequests)
		}, appshared.ErrRateLimited},
		"400": {func(w http.ResponseWriter) { w.WriteHeader(http.StatusBadRequest) }, appshared.ErrServiceUnavailable},
		"500": {func(w http.ResponseWriter) { w.WriteHeader(http.StatusInternalServerError) }, appshared.ErrServiceUnavailable},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			p, accountID, s := newSearchProvider(t, func(_ int, _ string, w http.ResponseWriter) {
				_, _ = w.Write([]byte(searchPageBody))
			})
			s.translate = func(_ []string, w http.ResponseWriter) { tc.respond(w) }
			_, err := p.SearchMessages(context.Background(), searchFolder(accountID), parseQuery(t, "canary-search-text"), noCursor())
			if !errors.Is(err, tc.want) {
				t.Fatalf("error = %v, want %v", err, tc.want)
			}
			if text := fmt.Sprintf("%v|%+v|%#v", err, err, err); strings.Contains(text, "canary-search-text") || strings.Contains(text, "hit-1") {
				t.Fatalf("error leaks the query or a message id: %q", text)
			}
		})
	}
}

func TestGraphSearchRefusesAnOversizedLinkBeforeSendingAnything(t *testing.T) {
	t.Parallel()
	long := "/v1.0/me/mailFolders/inbox-id/messages?$skiptoken=" + strings.Repeat("x", 9000)
	t.Run("cursor", func(t *testing.T) {
		t.Parallel()
		p, accountID, s := newSearchProvider(t, func(int, string, http.ResponseWriter) {})
		_, err := p.SearchMessages(context.Background(), searchFolder(accountID), parseQuery(t, "report"),
			shared.Some(appmail.NewSearchCursor("https://graph.microsoft.com"+long)))
		if !errors.Is(err, appshared.ErrResourceLimitExceeded) || len(s.seen()) != 0 {
			t.Fatalf("error = %v after %d requests, want ErrResourceLimitExceeded and none", err, len(s.seen()))
		}
	})
	t.Run("nextLink", func(t *testing.T) {
		t.Parallel()
		p, accountID, s := newSearchProvider(t, func(_ int, host string, w http.ResponseWriter) {
			_, _ = fmt.Fprintf(w, `{"value":[],"@odata.nextLink":"https://%s%s"}`, host, long)
		})
		_, err := p.SearchMessages(context.Background(), searchFolder(accountID), parseQuery(t, "report"), noCursor())
		if !errors.Is(err, appshared.ErrResourceLimitExceeded) || len(s.translated()) != 0 {
			t.Fatalf("error = %v, want ErrResourceLimitExceeded and no translation", err)
		}
	})
}

func searchRecords(n int) string {
	records := make([]string, n)
	for i := range records {
		records[i] = fmt.Sprintf(`{"id":"rec-%d","subject":"x","from":null,"sender":null,"receivedDateTime":"2018-05-01T09:00:00Z","isRead":true}`, i)
	}
	return `{"value":[` + strings.Join(records, ",") + `]}`
}

// $top asks for one page, but the response size cap is the only limit on what
// a server sends back. The id translation is bounded by the page size, so a
// page of more hits is refused before any id leaves the client, and a full page
// is translated in one request.
func TestGraphSearchBoundsTheTranslationAtThePageSize(t *testing.T) {
	t.Parallel()
	for _, tc := range []struct {
		name    string
		records int
		wantErr bool
	}{
		{"a full page", appmail.SearchPageSize, false},
		{"one hit too many", appmail.SearchPageSize + 1, true},
		{"far too many", 1000, true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			p, accountID, s := newSearchProvider(t, func(_ int, _ string, w http.ResponseWriter) {
				_, _ = w.Write([]byte(searchRecords(tc.records)))
			})
			page, err := p.SearchMessages(context.Background(), searchFolder(accountID), parseQuery(t, "x"), noCursor())
			translated := s.translated()
			if tc.wantErr {
				if !errors.Is(err, appshared.ErrInvalidResponse) || len(translated) != 0 {
					t.Fatalf("SearchMessages = %v with %d translate requests, want ErrInvalidResponse and none", err, len(translated))
				}
				return
			}
			if err != nil || len(page.Hits) != tc.records || len(translated) != 1 {
				t.Fatalf("SearchMessages = %d hits, %v, %d translate requests, want one request for the page", len(page.Hits), err, len(translated))
			}
			if ids, _ := translated[0].body["inputIds"].([]any); len(ids) != tc.records {
				t.Fatalf("translate request carried %d ids, want %d", len(ids), tc.records)
			}
		})
	}
}
