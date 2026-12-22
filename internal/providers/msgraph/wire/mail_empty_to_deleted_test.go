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

	"einfach-mail/internal/domain/mail"
	"einfach-mail/internal/domain/shared"
	"einfach-mail/internal/providers/msgraph/transport"
	"einfach-mail/internal/providers/msgraph/wire"
)

// listedMessage is the JSON of one synthetic listing entry. Missing keys are
// left out, null keys are written as null.
type listedMessage struct {
	id        string
	isRead    string // "true", "false", "null" or "" for a missing key
	requested string // the same four forms
}

func readMessage(id string) listedMessage {
	return listedMessage{id: id, isRead: "true", requested: "false"}
}

func (m listedMessage) json() string {
	parts := []string{fmt.Sprintf(`"id":%q`, m.id)}
	if m.isRead != "" {
		parts = append(parts, `"isRead":`+m.isRead)
	}
	if m.requested != "" {
		parts = append(parts, `"isReadReceiptRequested":`+m.requested)
	}
	return "{" + strings.Join(parts, ",") + "}"
}

func readMessages(total int) []listedMessage {
	messages := make([]listedMessage, total)
	for i := range messages {
		messages[i] = readMessage(fmt.Sprintf("em-verify-%04d", i))
	}
	return messages
}

func pagesOf(messages []listedMessage, size int) [][]listedMessage {
	var pages [][]listedMessage
	for start := 0; start < len(messages); start += size {
		pages = append(pages, messages[start:min(start+size, len(messages))])
	}
	if len(pages) == 0 {
		pages = [][]listedMessage{{}}
	}
	return pages
}

// moveFolderServer is a synthetic Graph endpoint that lists a folder's
// messages across pages and answers $batch calls of move sub-requests.
type moveFolderServer struct {
	t       *testing.T
	pages   [][]listedMessage
	respond func(call int, subIDs []string, w http.ResponseWriter)

	mu      sync.Mutex
	gets    []string
	batches [][]string
}

func (s *moveFolderServer) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	if r.URL.Path == "/v1.0/$batch" {
		s.serveBatch(w, r)
		return
	}
	s.mu.Lock()
	s.gets = append(s.gets, r.URL.RawQuery)
	s.mu.Unlock()
	page := 0
	if token := r.URL.Query().Get("$skiptoken"); token != "" {
		_, _ = fmt.Sscanf(token, "p%d", &page)
	}
	items := make([]string, 0, len(s.pages[page]))
	for _, message := range s.pages[page] {
		items = append(items, message.json())
	}
	next := ""
	if page+1 < len(s.pages) {
		next = fmt.Sprintf(`,"@odata.nextLink":"https://%s%s?$skiptoken=p%d"`, r.Host, r.URL.Path, page+1)
	}
	_, _ = fmt.Fprintf(w, `{"value":[%s]%s}`, strings.Join(items, ","), next)
}

func (s *moveFolderServer) serveBatch(w http.ResponseWriter, r *http.Request) {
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
	messageIDs := make([]string, 0, len(req.Requests))
	for _, sub := range req.Requests {
		if sub.Method != http.MethodPost || !strings.HasPrefix(sub.URL, "/me/messages/") ||
			!strings.HasSuffix(sub.URL, "/move") || string(sub.Body) != `{"destinationId":"deleteditems"}` ||
			sub.Headers["Content-Type"] != "application/json" {
			s.t.Errorf("unexpected batch sub-request %s %s headers=%v body=%q", sub.Method, sub.URL, sub.Headers, sub.Body)
		}
		subIDs = append(subIDs, sub.ID)
		messageIDs = append(messageIDs, strings.TrimSuffix(strings.TrimPrefix(sub.URL, "/me/messages/"), "/move"))
	}
	s.mu.Lock()
	s.batches = append(s.batches, messageIDs)
	call := len(s.batches)
	s.mu.Unlock()
	s.respond(call, subIDs, w)
}

func (s *moveFolderServer) batchSizes() []int {
	s.mu.Lock()
	defer s.mu.Unlock()
	sizes := make([]int, 0, len(s.batches))
	for _, batch := range s.batches {
		sizes = append(sizes, len(batch))
	}
	return sizes
}

func allMoved(_ int, subIDs []string, w http.ResponseWriter) {
	writeDeleteBatch(w, subIDs, func(int) int { return http.StatusCreated })
}

func deletedItemsRef() mail.FolderReference {
	accountID, _ := shared.NewAccountID("acc-1")
	folderID, _ := shared.NewFolderID("deleteditems")
	return mail.NewFolderReference(accountID, folderID)
}

func TestAPI_EmptyFolderToDeletedItemsListsEveryPageAndBatchesTwentyMovesPerRequest(t *testing.T) {
	t.Parallel()
	srv := &moveFolderServer{t: t, pages: pagesOf(readMessages(41), 25), respond: allMoved}
	_, api := newWireTLSFixture(t, srv)

	res, err := api.EmptyFolderToDeletedItems(context.Background(), folderReadRef(), deletedItemsRef(), syntheticToken(t))
	if err != nil {
		t.Fatalf("EmptyFolderToDeletedItems: %v", err)
	}
	if got := srv.batchSizes(); fmt.Sprint(got) != "[20 20 1]" {
		t.Fatalf("batch sizes = %v, want [20 20 1]", got)
	}
	if want := (wire.EmptyFolderCounts{Total: 41, Deleted: 41}); res.Counts != want || res.InvalidateAccessToken {
		t.Fatalf("result = %+v, want counts %+v", res, want)
	}
	seen := map[string]struct{}{}
	for _, batch := range srv.batches {
		for _, id := range batch {
			seen[id] = struct{}{}
		}
	}
	if len(seen) != 41 {
		t.Fatalf("move sent for %d distinct messages, want 41", len(seen))
	}
	if len(srv.gets) != 2 {
		t.Fatalf("listing requests = %d, want 2", len(srv.gets))
	}
	first, err := url.ParseQuery(srv.gets[0])
	if err != nil {
		t.Fatal(err)
	}
	if first.Get("$select") != "id,isRead,isReadReceiptRequested" || first.Get("$top") != "100" || first.Get("$filter") != "" {
		t.Fatalf("listing query %q must select the id and both receipt fields, 100 to a page, with no filter", srv.gets[0])
	}
}

func TestAPI_EmptyFolderToDeletedItemsWithOneMessageSendsOneSubRequest(t *testing.T) {
	t.Parallel()
	srv := &moveFolderServer{t: t, pages: pagesOf(readMessages(1), 100), respond: allMoved}
	_, api := newWireTLSFixture(t, srv)
	res, err := api.EmptyFolderToDeletedItems(context.Background(), folderReadRef(), deletedItemsRef(), syntheticToken(t))
	if err != nil || res.Counts != (wire.EmptyFolderCounts{Total: 1, Deleted: 1}) {
		t.Fatalf("result = %+v, %v", res, err)
	}
	if got := srv.batchSizes(); fmt.Sprint(got) != "[1]" {
		t.Fatalf("batch sizes = %v, want [1]", got)
	}
}

func TestAPI_EmptyFolderToDeletedItemsOnAnEmptyFolderSendsNoBatch(t *testing.T) {
	t.Parallel()
	srv := &moveFolderServer{t: t, pages: pagesOf(nil, 100), respond: allMoved}
	_, api := newWireTLSFixture(t, srv)
	res, err := api.EmptyFolderToDeletedItems(context.Background(), folderReadRef(), deletedItemsRef(), syntheticToken(t))
	if err != nil || res.Counts != (wire.EmptyFolderCounts{}) || len(srv.batches) != 0 {
		t.Fatalf("result = %+v, %v, batches = %v; an empty folder needs no write", res, err, srv.batches)
	}
}

func TestAPI_EmptyFolderToDeletedItemsRefusesAFolderOverTheLimitBeforeAnyMove(t *testing.T) {
	t.Parallel()
	srv := &moveFolderServer{t: t, pages: pagesOf(readMessages(wire.EmptyFolderMaxMessages+1), 100), respond: allMoved}
	_, api := newWireTLSFixture(t, srv)
	_, err := api.EmptyFolderToDeletedItems(context.Background(), folderReadRef(), deletedItemsRef(), syntheticToken(t))
	if !errors.Is(err, wire.ErrEmptyFolderTooLarge) {
		t.Fatalf("error = %v, want ErrEmptyFolderTooLarge", err)
	}
	if len(srv.batches) != 0 {
		t.Fatalf("%d batches were sent for a refused folder", len(srv.batches))
	}
}

func TestAPI_EmptyFolderToDeletedItemsAcceptsExactlyTheLimit(t *testing.T) {
	t.Parallel()
	srv := &moveFolderServer{t: t, pages: pagesOf(readMessages(wire.EmptyFolderMaxMessages), 100), respond: allMoved}
	_, api := newWireTLSFixture(t, srv)
	res, err := api.EmptyFolderToDeletedItems(context.Background(), folderReadRef(), deletedItemsRef(), syntheticToken(t))
	if err != nil || res.Counts.Deleted != wire.EmptyFolderMaxMessages || len(srv.batches) != wire.EmptyFolderMaxMessages/20 {
		t.Fatalf("result = %+v, %v after %d batches", res.Counts, err, len(srv.batches))
	}
}

func TestAPI_EmptyFolderToDeletedItemsRefusesReceiptRisksBeforeAnyMove(t *testing.T) {
	t.Parallel()
	tests := []struct {
		name    string
		message listedMessage
		allowed bool
	}{
		{"unread and a receipt requested", listedMessage{id: "risky", isRead: "false", requested: "true"}, false},
		{"unread and the receipt field omitted", listedMessage{id: "risky", isRead: "false"}, false},
		{"unread and the receipt field null", listedMessage{id: "risky", isRead: "false", requested: "null"}, false},
		{"read state omitted", listedMessage{id: "risky", requested: "false"}, false},
		{"read state null", listedMessage{id: "risky", isRead: "null", requested: "false"}, false},
		{"read state and receipt field both omitted", listedMessage{id: "risky"}, false},
		{"unread and no receipt requested", listedMessage{id: "safe", isRead: "false", requested: "false"}, true},
		{"read with a receipt requested", listedMessage{id: "safe", isRead: "true", requested: "true"}, true},
		{"read with the receipt field omitted", listedMessage{id: "safe", isRead: "true"}, true},
		{"read with the receipt field null", listedMessage{id: "safe", isRead: "true", requested: "null"}, true},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			t.Parallel()
			// The risky message sits on the last page so earlier messages prove
			// that nothing is moved before the whole listing was vetted.
			messages := append(readMessages(130), test.message)
			srv := &moveFolderServer{t: t, pages: pagesOf(messages, 100), respond: allMoved}
			_, api := newWireTLSFixture(t, srv)
			res, err := api.EmptyFolderToDeletedItems(context.Background(), folderReadRef(), deletedItemsRef(), syntheticToken(t))
			if test.allowed {
				if err != nil || res.Counts.Deleted != 131 {
					t.Fatalf("result = %+v, %v; want the message moved", res.Counts, err)
				}
				return
			}
			if !errors.Is(err, transport.ErrReadReceiptRisk) {
				t.Fatalf("error = %v, want ErrReadReceiptRisk", err)
			}
			if len(srv.batches) != 0 {
				t.Fatalf("%d batches were sent despite a receipt risk", len(srv.batches))
			}
		})
	}
}

func TestAPI_EmptyFolderToDeletedItemsRejectsABadListingBeforeAnyMove(t *testing.T) {
	t.Parallel()
	tests := map[string][]listedMessage{
		"duplicate id": append(readMessages(3), readMessage("em-verify-0001")),
		"empty id":     append(readMessages(3), readMessage("")),
	}
	for name, messages := range tests {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			srv := &moveFolderServer{t: t, pages: pagesOf(messages, 100), respond: allMoved}
			_, api := newWireTLSFixture(t, srv)
			if _, err := api.EmptyFolderToDeletedItems(context.Background(), folderReadRef(), deletedItemsRef(), syntheticToken(t)); err == nil {
				t.Fatal("a bad listing was accepted")
			}
			if len(srv.batches) != 0 {
				t.Fatalf("%d batches were sent for a bad listing", len(srv.batches))
			}
		})
	}
}

func TestAPI_EmptyFolderToDeletedItemsStopsAtTheFirstUnconfirmedBatchAndNeverRetries(t *testing.T) {
	t.Parallel()
	tests := []struct {
		name    string
		respond func(call int, subIDs []string, w http.ResponseWriter)
		want    wire.EmptyFolderCounts
		batches int
		invalid bool
	}{
		{
			name: "a refused sub-request",
			respond: func(call int, subIDs []string, w http.ResponseWriter) {
				writeDeleteBatch(w, subIDs, func(i int) int {
					if i == 3 {
						return http.StatusNotFound
					}
					return http.StatusCreated
				})
			},
			want:    wire.EmptyFolderCounts{Total: 41, Deleted: 19, Failed: 1, NotAttempted: 21},
			batches: 1,
		},
		{
			name: "a throttled sub-request was not executed",
			respond: func(call int, subIDs []string, w http.ResponseWriter) {
				writeDeleteBatch(w, subIDs, func(i int) int {
					if i == 0 {
						return http.StatusTooManyRequests
					}
					return http.StatusCreated
				})
			},
			want:    wire.EmptyFolderCounts{Total: 41, Deleted: 19, Failed: 1, NotAttempted: 21},
			batches: 1,
		},
		{
			name: "a server error sub-request may have run",
			respond: func(call int, subIDs []string, w http.ResponseWriter) {
				writeDeleteBatch(w, subIDs, func(i int) int {
					if i == 0 {
						return http.StatusServiceUnavailable
					}
					return http.StatusCreated
				})
			},
			want:    wire.EmptyFolderCounts{Total: 41, Deleted: 19, Uncertain: 1, NotAttempted: 21},
			batches: 1,
		},
		{
			name: "a request timeout sub-request may have run",
			respond: func(call int, subIDs []string, w http.ResponseWriter) {
				writeDeleteBatch(w, subIDs, func(i int) int {
					if i == 0 {
						return http.StatusRequestTimeout
					}
					return http.StatusCreated
				})
			},
			want:    wire.EmptyFolderCounts{Total: 41, Deleted: 19, Uncertain: 1, NotAttempted: 21},
			batches: 1,
		},
		{
			name: "an unexpected success status may follow a move",
			respond: func(call int, subIDs []string, w http.ResponseWriter) {
				writeDeleteBatch(w, subIDs, func(int) int { return http.StatusOK })
			},
			want:    wire.EmptyFolderCounts{Total: 41, Uncertain: 20, NotAttempted: 21},
			batches: 1,
		},
		{
			name: "a redirect sub-response may follow a move",
			respond: func(call int, subIDs []string, w http.ResponseWriter) {
				writeDeleteBatch(w, subIDs, func(int) int { return http.StatusFound })
			},
			want:    wire.EmptyFolderCounts{Total: 41, Uncertain: 20, NotAttempted: 21},
			batches: 1,
		},
		{
			name:    "an unauthorized batch drops the token",
			respond: func(_ int, _ []string, w http.ResponseWriter) { w.WriteHeader(http.StatusUnauthorized) },
			want:    wire.EmptyFolderCounts{Total: 41, Uncertain: 20, NotAttempted: 21},
			batches: 1,
			invalid: true,
		},
		{
			name:    "a forbidden batch drops the token",
			respond: func(_ int, _ []string, w http.ResponseWriter) { w.WriteHeader(http.StatusForbidden) },
			want:    wire.EmptyFolderCounts{Total: 41, Uncertain: 20, NotAttempted: 21},
			batches: 1,
			invalid: true,
		},
		{
			name:    "a failing batch envelope",
			respond: func(_ int, _ []string, w http.ResponseWriter) { w.WriteHeader(http.StatusInternalServerError) },
			want:    wire.EmptyFolderCounts{Total: 41, Uncertain: 20, NotAttempted: 21},
			batches: 1,
		},
		{
			name: "a dropped connection leaves the whole batch uncertain",
			respond: func(_ int, _ []string, w http.ResponseWriter) {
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
			name: "a missing sub-response is uncertain",
			respond: func(_ int, subIDs []string, w http.ResponseWriter) {
				writeDeleteBatch(w, subIDs[1:], func(int) int { return http.StatusCreated })
			},
			want:    wire.EmptyFolderCounts{Total: 41, Uncertain: 20, NotAttempted: 21},
			batches: 1,
		},
		{
			name: "a later batch can fail after an earlier one was confirmed",
			respond: func(call int, subIDs []string, w http.ResponseWriter) {
				if call == 2 {
					w.WriteHeader(http.StatusServiceUnavailable)
					return
				}
				allMoved(call, subIDs, w)
			},
			want:    wire.EmptyFolderCounts{Total: 41, Deleted: 20, Uncertain: 20, NotAttempted: 1},
			batches: 2,
		},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			t.Parallel()
			srv := &moveFolderServer{t: t, pages: pagesOf(readMessages(41), 25), respond: test.respond}
			_, api := newWireTLSFixture(t, srv)
			res, err := api.EmptyFolderToDeletedItems(context.Background(), folderReadRef(), deletedItemsRef(), syntheticToken(t))
			if err != nil {
				t.Fatalf("EmptyFolderToDeletedItems: %v", err)
			}
			if res.Counts != test.want || res.InvalidateAccessToken != test.invalid {
				t.Fatalf("result = %+v, want %+v (invalidate %t)", res, test.want, test.invalid)
			}
			if len(srv.batches) != test.batches {
				t.Fatalf("batches sent = %d, want %d: a batch was resent or run past a failure", len(srv.batches), test.batches)
			}
		})
	}
}

func TestAPI_EmptyFolderToDeletedItemsReportsAListingFailureBeforeAnyMove(t *testing.T) {
	t.Parallel()
	srv := &moveFolderServer{t: t, pages: pagesOf(readMessages(3), 100), respond: allMoved}
	failing := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/v1.0/$batch" {
			w.WriteHeader(http.StatusNotFound)
			return
		}
		srv.ServeHTTP(w, r)
	})
	_, api := newWireTLSFixture(t, failing)
	_, err := api.EmptyFolderToDeletedItems(context.Background(), folderReadRef(), deletedItemsRef(), syntheticToken(t))
	if err == nil {
		t.Fatal("a failed listing was accepted")
	}
	if len(srv.batches) != 0 {
		t.Fatalf("%d batches were sent after a failed listing", len(srv.batches))
	}
}
