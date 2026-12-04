package wire_test

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"strings"
	"sync"
	"testing"

	"einfach-mail/internal/domain/mail"
	"einfach-mail/internal/domain/shared"
	"einfach-mail/internal/providers/msgraph/wire"
)

// folderReadServer is a synthetic Graph endpoint that serves unread ids across pages
// and answers $batch calls through a caller-supplied responder.
type folderReadServer struct {
	t       *testing.T
	pages   [][]string
	respond func(call int, subIDs, urls []string, w http.ResponseWriter)

	mu       sync.Mutex
	batches  [][]string
	getQuery []string
}

func (s *folderReadServer) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	if r.URL.Path == "/v1.0/$batch" {
		s.serveBatch(w, r)
		return
	}
	s.mu.Lock()
	s.getQuery = append(s.getQuery, r.URL.RawQuery)
	s.mu.Unlock()
	page := 0
	if r.URL.Query().Get("$skiptoken") != "" {
		_, _ = fmt.Sscanf(r.URL.Query().Get("$skiptoken"), "p%d", &page)
	}
	items := make([]string, 0, len(s.pages[page]))
	for _, id := range s.pages[page] {
		items = append(items, fmt.Sprintf(`{"id":%q,"isReadReceiptRequested":false}`, id))
	}
	next := ""
	if page+1 < len(s.pages) {
		next = fmt.Sprintf(`,"@odata.nextLink":"https://%s%s?$skiptoken=p%d"`, r.Host, r.URL.Path, page+1)
	}
	_, _ = fmt.Fprintf(w, `{"value":[%s]%s}`, strings.Join(items, ","), next)
}

func (s *folderReadServer) serveBatch(w http.ResponseWriter, r *http.Request) {
	var req struct {
		Requests []struct {
			ID     string `json:"id"`
			Method string `json:"method"`
			URL    string `json:"url"`
			Body   struct {
				IsRead bool `json:"isRead"`
			} `json:"body"`
		} `json:"requests"`
	}
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		s.t.Errorf("decode batch: %v", err)
		w.WriteHeader(http.StatusBadRequest)
		return
	}
	subIDs := make([]string, 0, len(req.Requests))
	urls := make([]string, 0, len(req.Requests))
	for _, sub := range req.Requests {
		if sub.Method != http.MethodPatch || !sub.Body.IsRead || !strings.HasPrefix(sub.URL, "/me/messages/") {
			s.t.Errorf("unexpected batch sub-request %s %s isRead=%t", sub.Method, sub.URL, sub.Body.IsRead)
		}
		subIDs = append(subIDs, sub.ID)
		urls = append(urls, strings.TrimPrefix(sub.URL, "/me/messages/"))
	}
	s.mu.Lock()
	s.batches = append(s.batches, urls)
	call := len(s.batches)
	s.mu.Unlock()
	s.respond(call, subIDs, urls, w)
}

func (s *folderReadServer) batchSizes() []int {
	s.mu.Lock()
	defer s.mu.Unlock()
	sizes := make([]int, 0, len(s.batches))
	for _, b := range s.batches {
		sizes = append(sizes, len(b))
	}
	return sizes
}

// writeBatch answers every sub-request with status(i) (0-based) and a confirming body for 200.
func writeBatch(w http.ResponseWriter, subIDs []string, status func(i int) int) {
	parts := make([]string, 0, len(subIDs))
	for i, id := range subIDs {
		code := status(i)
		body := `{}`
		if code == http.StatusOK {
			body = `{"isRead":true}`
		}
		parts = append(parts, fmt.Sprintf(`{"id":%q,"status":%d,"body":%s}`, id, code, body))
	}
	_, _ = fmt.Fprintf(w, `{"responses":[%s]}`, strings.Join(parts, ","))
}

func unreadPages(total, pageSize int) [][]string {
	var pages [][]string
	for start := 0; start < total; start += pageSize {
		var page []string
		for i := start; i < min(start+pageSize, total); i++ {
			page = append(page, fmt.Sprintf("em-verify-%03d", i))
		}
		pages = append(pages, page)
	}
	return pages
}

func folderReadRef() mail.FolderReference {
	accID, _ := shared.NewAccountID("acc-1")
	folderID, _ := shared.NewFolderID("inbox")
	return mail.NewFolderReference(accID, folderID)
}

func TestAPI_MarkFolderReadPaginatesAndBatchesTwentyPerRequest(t *testing.T) {
	t.Parallel()

	srv := &folderReadServer{
		t:     t,
		pages: unreadPages(41, 25),
		respond: func(_ int, subIDs, _ []string, w http.ResponseWriter) {
			writeBatch(w, subIDs, func(int) int { return http.StatusOK })
		},
	}
	_, api := newWireTLSFixture(t, srv)

	res, err := api.MarkFolderRead(context.Background(), folderReadRef(), syntheticToken(t))
	if err != nil {
		t.Fatalf("MarkFolderRead: %v", err)
	}
	if got := srv.batchSizes(); fmt.Sprint(got) != "[20 20 1]" {
		t.Fatalf("batch sizes = %v, want [20 20 1]", got)
	}
	want := wire.MarkFolderReadCounts{Total: 41, Confirmed: 41}
	if res.Counts != want || res.NoUnread || res.InvalidateAccessToken {
		t.Fatalf("result = %+v, want counts %+v", res, want)
	}

	patched := map[string]struct{}{}
	for _, batch := range srv.batches {
		for _, id := range batch {
			patched[id] = struct{}{}
		}
	}
	if len(patched) != 41 {
		t.Fatalf("patched %d distinct messages, want 41", len(patched))
	}
	if len(srv.getQuery) != 2 {
		t.Fatalf("unread listing requests = %d, want 2 (follow @odata.nextLink once)", len(srv.getQuery))
	}
	first := srv.getQuery[0]
	for _, part := range []string{"%24filter=isRead+eq+false", "%24select=id%2CisReadReceiptRequested", "%24top="} {
		if !strings.Contains(strings.ReplaceAll(first, "$", "%24"), part) {
			t.Fatalf("first listing query %q lacks %q", first, part)
		}
	}
}

func TestAPI_MarkFolderReadStopsOnFirstBatchWithoutReplay(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name    string
		respond func(w http.ResponseWriter, subIDs []string)
		want    wire.MarkFolderReadCounts
	}{
		{
			name: "sub-request 429 is failed, never resent, later batches not attempted",
			respond: func(w http.ResponseWriter, subIDs []string) {
				w.Header().Set("Retry-After", "1")
				writeBatch(w, subIDs, func(i int) int {
					if i >= 18 {
						return http.StatusTooManyRequests
					}
					return http.StatusOK
				})
			},
			want: wire.MarkFolderReadCounts{Total: 41, Confirmed: 18, Failed: 2, NotAttempted: 21},
		},
		{
			name: "sub-request 503 is uncertain",
			respond: func(w http.ResponseWriter, subIDs []string) {
				writeBatch(w, subIDs, func(i int) int {
					if i == 0 {
						return http.StatusServiceUnavailable
					}
					return http.StatusOK
				})
			},
			want: wire.MarkFolderReadCounts{Total: 41, Confirmed: 19, Uncertain: 1, NotAttempted: 21},
		},
		{
			name: "sub-request 200 without confirming isRead is uncertain",
			respond: func(w http.ResponseWriter, subIDs []string) {
				_, _ = fmt.Fprintf(w, `{"responses":[{"id":%q,"status":200,"body":{"isRead":false}}`, subIDs[0])
				for _, id := range subIDs[1:] {
					_, _ = fmt.Fprintf(w, `,{"id":%q,"status":200,"body":{"isRead":true}}`, id)
				}
				_, _ = w.Write([]byte(`]}`))
			},
			want: wire.MarkFolderReadCounts{Total: 41, Confirmed: 19, Uncertain: 1, NotAttempted: 21},
		},
		{
			name: "top-level 503 leaves the whole batch uncertain",
			respond: func(w http.ResponseWriter, _ []string) {
				w.WriteHeader(http.StatusServiceUnavailable)
			},
			want: wire.MarkFolderReadCounts{Total: 41, Uncertain: 20, NotAttempted: 21},
		},
		{
			name: "top-level 429 with Retry-After leaves the whole batch uncertain",
			respond: func(w http.ResponseWriter, _ []string) {
				w.Header().Set("Retry-After", "1")
				w.WriteHeader(http.StatusTooManyRequests)
			},
			want: wire.MarkFolderReadCounts{Total: 41, Uncertain: 20, NotAttempted: 21},
		},
		{
			name: "malformed batch body leaves the whole batch uncertain",
			respond: func(w http.ResponseWriter, _ []string) {
				_, _ = w.Write([]byte(`{"responses":[`))
			},
			want: wire.MarkFolderReadCounts{Total: 41, Uncertain: 20, NotAttempted: 21},
		},
		{
			name: "response id outside the request is untrusted and uncertain",
			respond: func(w http.ResponseWriter, subIDs []string) {
				writeBatch(w, append([]string{"999"}, subIDs[1:]...), func(int) int { return http.StatusOK })
			},
			want: wire.MarkFolderReadCounts{Total: 41, Uncertain: 20, NotAttempted: 21},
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
			want: wire.MarkFolderReadCounts{Total: 41, Uncertain: 20, NotAttempted: 21},
		},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			t.Parallel()

			srv := &folderReadServer{
				t:     t,
				pages: unreadPages(41, 25),
				respond: func(_ int, subIDs, _ []string, w http.ResponseWriter) {
					test.respond(w, subIDs)
				},
			}
			_, api := newWireTLSFixture(t, srv)

			res, err := api.MarkFolderRead(context.Background(), folderReadRef(), syntheticToken(t))
			if err != nil {
				t.Fatalf("MarkFolderRead: %v", err)
			}
			if res.Counts != test.want {
				t.Fatalf("counts = %+v, want %+v", res.Counts, test.want)
			}
			if got := srv.batchSizes(); len(got) != 1 || got[0] != 20 {
				t.Fatalf("batch sizes = %v, want exactly one 20-item dispatch and no resend", got)
			}
		})
	}
}
