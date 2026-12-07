package wire_test

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strings"
	"sync"
	"testing"

	"einfach-mail/internal/providers/msgraph/transport"
	"einfach-mail/internal/providers/msgraph/wire"
)

// emptyFolderServer is a synthetic Graph endpoint that lists a folder's
// message ids across pages and answers $batch calls of permanentDelete
// sub-requests through a caller-supplied responder.
type emptyFolderServer struct {
	t       *testing.T
	pages   [][]string
	failGET int
	respond func(call int, subIDs []string, w http.ResponseWriter)

	mu      sync.Mutex
	gets    []string
	batches [][]string
	raw     [][]byte
}

func (s *emptyFolderServer) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	if r.URL.Path == "/v1.0/$batch" {
		s.serveBatch(w, r)
		return
	}
	s.mu.Lock()
	s.gets = append(s.gets, r.URL.RawQuery)
	s.mu.Unlock()
	if s.failGET != 0 {
		w.WriteHeader(s.failGET)
		return
	}
	page := 0
	if tok := r.URL.Query().Get("$skiptoken"); tok != "" {
		_, _ = fmt.Sscanf(tok, "p%d", &page)
	}
	items := make([]string, 0, len(s.pages[page]))
	for _, id := range s.pages[page] {
		if id == "" {
			items = append(items, `{}`)
			continue
		}
		items = append(items, fmt.Sprintf(`{"id":%q}`, id))
	}
	next := ""
	if page+1 < len(s.pages) {
		next = fmt.Sprintf(`,"@odata.nextLink":"https://%s%s?$skiptoken=p%d"`, r.Host, r.URL.Path, page+1)
	}
	_, _ = fmt.Fprintf(w, `{"value":[%s]%s}`, strings.Join(items, ","), next)
}

func (s *emptyFolderServer) serveBatch(w http.ResponseWriter, r *http.Request) {
	var req struct {
		Requests []struct {
			ID      string            `json:"id"`
			Method  string            `json:"method"`
			URL     string            `json:"url"`
			Headers map[string]string `json:"headers"`
			Body    json.RawMessage   `json:"body"`
		} `json:"requests"`
	}
	raw, _ := io.ReadAll(r.Body)
	if err := json.Unmarshal(raw, &req); err != nil {
		s.t.Errorf("decode batch: %v", err)
		w.WriteHeader(http.StatusBadRequest)
		return
	}
	subIDs := make([]string, 0, len(req.Requests))
	urls := make([]string, 0, len(req.Requests))
	for _, sub := range req.Requests {
		if sub.Method != http.MethodPost || !strings.HasPrefix(sub.URL, "/me/messages/") ||
			!strings.HasSuffix(sub.URL, "/permanentDelete") || string(sub.Body) != "{}" ||
			sub.Headers["Content-Type"] != "application/json" {
			s.t.Errorf("unexpected batch sub-request %s %s headers=%v body=%q", sub.Method, sub.URL, sub.Headers, sub.Body)
		}
		subIDs = append(subIDs, sub.ID)
		urls = append(urls, strings.TrimSuffix(strings.TrimPrefix(sub.URL, "/me/messages/"), "/permanentDelete"))
	}
	s.mu.Lock()
	s.batches = append(s.batches, urls)
	s.raw = append(s.raw, raw)
	call := len(s.batches)
	s.mu.Unlock()
	s.respond(call, subIDs, w)
}

func (s *emptyFolderServer) batchSizes() []int {
	s.mu.Lock()
	defer s.mu.Unlock()
	sizes := make([]int, 0, len(s.batches))
	for _, b := range s.batches {
		sizes = append(sizes, len(b))
	}
	return sizes
}

func writeDeleteBatch(w http.ResponseWriter, subIDs []string, status func(i int) int) {
	writeDeleteBatchWithBodies(w, subIDs, status, func(int) string { return "" })
}

// writeDeleteBatchWithBodies answers sub-request i with status(i) and, when
// body(i) is not empty, that JSON body.
func writeDeleteBatchWithBodies(w http.ResponseWriter, subIDs []string, status func(i int) int, body func(i int) string) {
	parts := make([]string, 0, len(subIDs))
	for i, id := range subIDs {
		if b := body(i); b != "" {
			parts = append(parts, fmt.Sprintf(`{"id":%q,"status":%d,"body":%s}`, id, status(i), b))
			continue
		}
		parts = append(parts, fmt.Sprintf(`{"id":%q,"status":%d}`, id, status(i)))
	}
	_, _ = fmt.Fprintf(w, `{"responses":[%s]}`, strings.Join(parts, ","))
}

func allDeleted(_ int, subIDs []string, w http.ResponseWriter) {
	writeDeleteBatch(w, subIDs, func(int) int { return http.StatusNoContent })
}

func deletedPages(total, pageSize int) [][]string {
	var pages [][]string
	for start := 0; start < total; start += pageSize {
		var page []string
		for i := start; i < min(start+pageSize, total); i++ {
			page = append(page, fmt.Sprintf("em-verify-%04d", i))
		}
		pages = append(pages, page)
	}
	return pages
}

func TestAPI_EmptyFolderEnumeratesEveryPageWithIDsOnlyAndBatchesTwentyPerRequest(t *testing.T) {
	t.Parallel()
	srv := &emptyFolderServer{t: t, pages: deletedPages(41, 25), respond: allDeleted}
	_, api := newWireTLSFixture(t, srv)

	res, err := api.EmptyFolder(context.Background(), folderReadRef(), syntheticToken(t))
	if err != nil {
		t.Fatalf("EmptyFolder: %v", err)
	}
	if got := srv.batchSizes(); fmt.Sprint(got) != "[20 20 1]" {
		t.Fatalf("batch sizes = %v, want [20 20 1]", got)
	}
	want := wire.EmptyFolderCounts{Total: 41, Deleted: 41}
	if res.Counts != want || res.InvalidateAccessToken {
		t.Fatalf("result = %+v, want counts %+v", res, want)
	}
	seen := map[string]struct{}{}
	for _, batch := range srv.batches {
		for _, id := range batch {
			seen[id] = struct{}{}
		}
	}
	if len(seen) != 41 {
		t.Fatalf("permanentDelete sent for %d distinct messages, want 41 (every page, none twice)", len(seen))
	}
	if len(srv.gets) != 2 {
		t.Fatalf("listing requests = %d, want 2 (follow @odata.nextLink once)", len(srv.gets))
	}
	first, err := url.ParseQuery(srv.gets[0])
	if err != nil {
		t.Fatal(err)
	}
	if first.Get("$select") != "id" {
		t.Fatalf("$select = %q, want exactly id: message content is never read", first.Get("$select"))
	}
	if first.Get("$top") != "100" || first.Get("$filter") != "" {
		t.Fatalf("listing query %q must page 100 ids with no filter", srv.gets[0])
	}
}

func TestAPI_EmptyFolderOnAnEmptyFolderSendsNoBatch(t *testing.T) {
	t.Parallel()
	srv := &emptyFolderServer{t: t, pages: [][]string{{}}, respond: allDeleted}
	_, api := newWireTLSFixture(t, srv)

	res, err := api.EmptyFolder(context.Background(), folderReadRef(), syntheticToken(t))
	if err != nil {
		t.Fatalf("EmptyFolder: %v", err)
	}
	if res.Counts != (wire.EmptyFolderCounts{}) || len(srv.batches) != 0 {
		t.Fatalf("result = %+v, batches = %v; an empty folder needs no write", res, srv.batches)
	}
}

// A refusal must happen before the first write, so a record the enumeration
// cannot use on the last page leaves every earlier id alone.
func TestAPI_EmptyFolderBuildsEverythingBeforeTheFirstDispatch(t *testing.T) {
	t.Parallel()
	tests := map[string]struct {
		pages [][]string
		want  error
	}{
		"record without an id on the last page": {
			pages: [][]string{deletedPages(30, 30)[0], {""}},
			want:  transport.ErrInvalidRecord,
		},
		"the same id on two pages": {
			pages: [][]string{{"dup-1", "dup-2"}, {"dup-1"}},
			want:  transport.ErrInvalidResponse,
		},
	}
	for name, test := range tests {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			srv := &emptyFolderServer{t: t, pages: test.pages, respond: allDeleted}
			_, api := newWireTLSFixture(t, srv)

			_, err := api.EmptyFolder(context.Background(), folderReadRef(), syntheticToken(t))
			if !errors.Is(err, test.want) {
				t.Fatalf("error = %v, want %v", err, test.want)
			}
			if len(srv.batches) != 0 {
				t.Fatalf("%d batch(es) were sent although the listing was unusable", len(srv.batches))
			}
		})
	}
}

func TestAPI_EmptyFolderListingFailureSendsNoBatch(t *testing.T) {
	t.Parallel()
	srv := &emptyFolderServer{t: t, failGET: http.StatusServiceUnavailable, respond: allDeleted}
	_, api := newWireTLSFixture(t, srv)

	if _, err := api.EmptyFolder(context.Background(), folderReadRef(), syntheticToken(t)); err == nil {
		t.Fatal("a failed listing reported success")
	}
	if len(srv.batches) != 0 {
		t.Fatalf("%d batch(es) were sent after a failed listing", len(srv.batches))
	}
}

// Past the budget the answer is a refusal that names the limit, never a
// partial delete: nothing is sent.
func TestAPI_EmptyFolderPastTheBudgetRefusesWithoutAnyWrite(t *testing.T) {
	t.Parallel()
	limit := wire.EmptyFolderMaxMessages
	srv := &emptyFolderServer{t: t, pages: deletedPages(limit+1, 100), respond: allDeleted}
	_, api := newWireTLSFixture(t, srv)

	_, err := api.EmptyFolder(context.Background(), folderReadRef(), syntheticToken(t))
	if !errors.Is(err, wire.ErrEmptyFolderTooLarge) {
		t.Fatalf("error = %v, want ErrEmptyFolderTooLarge", err)
	}
	if len(srv.batches) != 0 {
		t.Fatalf("%d batch(es) were sent for a folder over the budget", len(srv.batches))
	}
	if maxPages := limit/100 + 2; len(srv.gets) > maxPages {
		t.Fatalf("listing requests = %d, want the traversal to stop within %d", len(srv.gets), maxPages)
	}
}

func TestAPI_EmptyFolderAtExactlyTheBudgetDeletesEverything(t *testing.T) {
	t.Parallel()
	limit := wire.EmptyFolderMaxMessages
	srv := &emptyFolderServer{t: t, pages: deletedPages(limit, 100), respond: allDeleted}
	_, api := newWireTLSFixture(t, srv)

	res, err := api.EmptyFolder(context.Background(), folderReadRef(), syntheticToken(t))
	if err != nil {
		t.Fatalf("EmptyFolder: %v", err)
	}
	if res.Counts.Total != limit || res.Counts.Deleted != limit {
		t.Fatalf("counts = %+v, want %d deleted", res.Counts, limit)
	}
}

func TestAPI_EmptyFolderClassifiesEveryOutcomeAndNeverReplays(t *testing.T) {
	t.Parallel()
	tests := []struct {
		name    string
		respond func(w http.ResponseWriter, subIDs []string)
		want    wire.EmptyFolderCounts
		batches int
	}{
		{
			name: "404 ErrorItemNotFound means already gone: counted deleted, run continues",
			respond: func(w http.ResponseWriter, subIDs []string) {
				writeDeleteBatchWithBodies(w, subIDs, func(i int) int {
					if i == 3 {
						return http.StatusNotFound
					}
					return http.StatusNoContent
				}, func(i int) string {
					if i == 3 {
						return notFoundBody("ErrorItemNotFound")
					}
					return ""
				})
			},
			want:    wire.EmptyFolderCounts{Total: 41, Deleted: 41},
			batches: 3,
		},
		{
			name: "404 for an unrouted URL is a definite failure, never a deletion",
			respond: func(w http.ResponseWriter, subIDs []string) {
				writeDeleteBatchWithBodies(w, subIDs, func(int) int { return http.StatusNotFound },
					func(int) string { return notFoundBody("ResourceNotFound") })
			},
			want:    wire.EmptyFolderCounts{Total: 41, Failed: 20, NotAttempted: 21},
			batches: 1,
		},
		{
			name: "404 with no error body is a definite failure",
			respond: func(w http.ResponseWriter, subIDs []string) {
				writeDeleteBatch(w, subIDs, func(int) int { return http.StatusNotFound })
			},
			want:    wire.EmptyFolderCounts{Total: 41, Failed: 20, NotAttempted: 21},
			batches: 1,
		},
		{
			name: "404 with a malformed error body is a definite failure",
			respond: func(w http.ResponseWriter, subIDs []string) {
				writeDeleteBatchWithBodies(w, subIDs, func(int) int { return http.StatusNotFound },
					func(int) string { return `"ErrorItemNotFound"` })
			},
			want:    wire.EmptyFolderCounts{Total: 41, Failed: 20, NotAttempted: 21},
			batches: 1,
		},
		{
			name: "403 is a definite failure and stops the run",
			respond: func(w http.ResponseWriter, subIDs []string) {
				writeDeleteBatch(w, subIDs, func(i int) int {
					if i >= 18 {
						return http.StatusForbidden
					}
					return http.StatusNoContent
				})
			},
			want:    wire.EmptyFolderCounts{Total: 41, Deleted: 18, Failed: 2, NotAttempted: 21},
			batches: 1,
		},
		{
			name: "429 was throttled before it ran: definite failure, run stops",
			respond: func(w http.ResponseWriter, subIDs []string) {
				writeDeleteBatch(w, subIDs, func(int) int { return http.StatusTooManyRequests })
			},
			want:    wire.EmptyFolderCounts{Total: 41, Failed: 20, NotAttempted: 21},
			batches: 1,
		},
		{
			name: "503 is uncertain and stops the run",
			respond: func(w http.ResponseWriter, subIDs []string) {
				writeDeleteBatch(w, subIDs, func(i int) int {
					if i == 0 {
						return http.StatusServiceUnavailable
					}
					return http.StatusNoContent
				})
			},
			want:    wire.EmptyFolderCounts{Total: 41, Deleted: 19, Uncertain: 1, NotAttempted: 21},
			batches: 1,
		},
		{
			name: "200 is not the documented 204 and is uncertain",
			respond: func(w http.ResponseWriter, subIDs []string) {
				writeDeleteBatch(w, subIDs, func(i int) int {
					if i == 0 {
						return http.StatusOK
					}
					return http.StatusNoContent
				})
			},
			want:    wire.EmptyFolderCounts{Total: 41, Deleted: 19, Uncertain: 1, NotAttempted: 21},
			batches: 1,
		},
		{
			name:    "top-level 503 leaves the whole batch uncertain",
			respond: func(w http.ResponseWriter, _ []string) { w.WriteHeader(http.StatusServiceUnavailable) },
			want:    wire.EmptyFolderCounts{Total: 41, Uncertain: 20, NotAttempted: 21},
			batches: 1,
		},
		{
			name: "top-level 429 may have run some sub-requests and is uncertain",
			respond: func(w http.ResponseWriter, _ []string) {
				w.Header().Set("Retry-After", "1")
				w.WriteHeader(http.StatusTooManyRequests)
			},
			want:    wire.EmptyFolderCounts{Total: 41, Uncertain: 20, NotAttempted: 21},
			batches: 1,
		},
		{
			name:    "malformed batch body leaves the whole batch uncertain",
			respond: func(w http.ResponseWriter, _ []string) { _, _ = w.Write([]byte(`{"responses":[`)) },
			want:    wire.EmptyFolderCounts{Total: 41, Uncertain: 20, NotAttempted: 21},
			batches: 1,
		},
		{
			name: "response id outside the request is untrusted and uncertain",
			respond: func(w http.ResponseWriter, subIDs []string) {
				writeDeleteBatch(w, append([]string{"999"}, subIDs[1:]...), func(int) int { return http.StatusNoContent })
			},
			want:    wire.EmptyFolderCounts{Total: 41, Uncertain: 20, NotAttempted: 21},
			batches: 1,
		},
		{
			name: "missing sub-response leaves the whole batch uncertain",
			respond: func(w http.ResponseWriter, subIDs []string) {
				writeDeleteBatch(w, subIDs[1:], func(int) int { return http.StatusNoContent })
			},
			want:    wire.EmptyFolderCounts{Total: 41, Uncertain: 20, NotAttempted: 21},
			batches: 1,
		},
		{
			name: "dropped connection leaves the whole batch uncertain",
			respond: func(w http.ResponseWriter, _ []string) {
				conn, _, err := w.(http.Hijacker).Hijack()
				if err != nil {
					panic(err)
				}
				_ = conn.Close()
			},
			want:    wire.EmptyFolderCounts{Total: 41, Uncertain: 20, NotAttempted: 21},
			batches: 1,
		},
		{
			name:    "a later batch can fail after earlier ones were confirmed",
			respond: nil, // replaced below: batch 2 answers 503
			want:    wire.EmptyFolderCounts{Total: 41, Deleted: 20, Uncertain: 20, NotAttempted: 1},
			batches: 2,
		},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			t.Parallel()
			srv := &emptyFolderServer{t: t, pages: deletedPages(41, 25)}
			srv.respond = func(call int, subIDs []string, w http.ResponseWriter) {
				if test.respond == nil {
					if call == 2 {
						w.WriteHeader(http.StatusServiceUnavailable)
						return
					}
					allDeleted(call, subIDs, w)
					return
				}
				test.respond(w, subIDs)
			}
			_, api := newWireTLSFixture(t, srv)

			res, err := api.EmptyFolder(context.Background(), folderReadRef(), syntheticToken(t))
			if err != nil {
				t.Fatalf("EmptyFolder: %v (a write outcome is a report, not an error)", err)
			}
			if res.Counts != test.want {
				t.Fatalf("counts = %+v, want %+v", res.Counts, test.want)
			}
			if got := len(srv.batches); got != test.batches {
				t.Fatalf("batches dispatched = %d, want %d: a batch is never resent and nothing follows an unsettled one", got, test.batches)
			}
		})
	}
}

func notFoundBody(code string) string {
	return fmt.Sprintf(`{"error":{"code":%q,"message":"synthetic"}}`, code)
}

// The request is pinned byte for byte: it is the shape Microsoft's JSON
// batching page shows for a POST action without a body ("body": {} and a
// Content-Type header), so a change here is a change to what Graph is sent.
func TestAPI_EmptyFolderBatchRequestMatchesTheDocumentedPostShape(t *testing.T) {
	t.Parallel()
	srv := &emptyFolderServer{t: t, pages: [][]string{{"em-verify-a", "em-verify-b"}}, respond: allDeleted}
	_, api := newWireTLSFixture(t, srv)

	if _, err := api.EmptyFolder(context.Background(), folderReadRef(), syntheticToken(t)); err != nil {
		t.Fatalf("EmptyFolder: %v", err)
	}
	const golden = `{"requests":[` +
		`{"id":"1","method":"POST","url":"/me/messages/em-verify-a/permanentDelete","headers":{"Content-Type":"application/json"},"body":{}},` +
		`{"id":"2","method":"POST","url":"/me/messages/em-verify-b/permanentDelete","headers":{"Content-Type":"application/json"},"body":{}}]}`
	if len(srv.raw) != 1 || string(srv.raw[0]) != golden {
		t.Fatalf("batch request =\n%s\nwant\n%s", srv.raw, golden)
	}
}
