package mail

import (
	"bytes"
	"context"
	"log"
	"log/slog"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/egoist/mygo/ui"

	"einfach-mail/internal/application/applicationtest"
	appmail "einfach-mail/internal/application/mail"
	appshared "einfach-mail/internal/application/shared"
	domainaccount "einfach-mail/internal/domain/account"
	domainmail "einfach-mail/internal/domain/mail"
	domainshared "einfach-mail/internal/domain/shared"
	"einfach-mail/internal/ui/components"
)

const (
	searchField      = "Search messages"
	localOnlyNotice  = "Older mail on the server is not searched for this account."
	longDebounce     = 10 * time.Minute
	shortDebounce    = 15 * time.Millisecond
	rowQuarterly     = "Alice <alice@example.test>. Quarterly report"
	rowArchive       = "Bob <bob@example.test>. Report archive 2020"
	rowLunch         = "Carol <carol@example.test>. Lunch plans"
	rowRoadmap       = "Dave <dave@example.test>. Quarterly roadmap"
	rowServerOnly    = "Erin <erin@example.test>. Quarterly report 2018"
	statusLocalTwo   = "2 results from the last 90 days on this device. " + localOnlyNotice
	statusLocalNone  = "No results on this device in the last 90 days. " + localOnlyNotice
	noMatchesNotice  = "No messages match your search."
	tooLongNotice    = "Search is limited to 128 characters."
	serverRunning    = "Showing results from this device. Searching the server…"
	serverDoneOne    = "3 results. 1 older result is only on the server."
	notOnDeviceLabel = "Not on this device"
)

type searchUIHarness struct {
	*mailTestHarness
	tt *ui.Tester
}

// gatedSearchCache holds searches for one query text until the test opens the
// gate, and ignores cancellation on purpose so that only the view's own
// generation check can drop its late answer.
type gatedSearchCache struct {
	*applicationtest.MailCache
	hold    string
	gate    chan struct{}
	started chan struct{}
	once    sync.Once
}

func (c *gatedSearchCache) SearchMessages(ctx context.Context, folder domainmail.FolderReference, q domainmail.SearchQuery, limit int) ([]domainmail.Message, error) {
	if q.Text() == c.hold {
		c.once.Do(func() { close(c.started) })
		<-c.gate
	}
	return c.MailCache.SearchMessages(context.WithoutCancel(ctx), folder, q, limit)
}

type searchOptions struct {
	debounce time.Duration
	server   bool
	cache    func(*applicationtest.MailCache) appmail.MailCache
}

func newSearchUIHarness(t *testing.T, opts searchOptions) *searchUIHarness {
	t.Helper()
	caps := allMailCapabilities()
	if opts.server {
		var actions []domainaccount.MailAction
		for a := domainaccount.MailActionSetReadState; a <= domainaccount.MailActionMoveFolder; a++ {
			actions = append(actions, a)
		}
		actions = append(actions, domainaccount.MailActionSearchServer)
		caps = domainaccount.NewCapabilities(domainaccount.NewMailCapabilities(actions...), domainaccount.ViewOnlyCalendarCapabilities()).WithWritePermissionReview()
	}
	h := newMailTestHarness(t, caps)
	none := domainshared.None[domainmail.FollowUpFlagStatus]()
	seed := func(folder domainmail.FolderReference, id, name, subject string, age time.Duration) {
		h.cache.SeedMessage(makeTestMessage(folder, id, strings.ToUpper(name[:1])+name[1:], name+"@example.test", subject, "Body text", h.now.Add(-age), domainmail.ReadStateRead, none),
			domainshared.None[domainmail.MessageBody]())
	}
	seed(h.inboxRef, "q1", "alice", "Quarterly report", time.Hour)
	seed(h.inboxRef, "q2", "bob", "Report archive 2020", 48*time.Hour)
	seed(h.inboxRef, "l1", "carol", "Lunch plans", 2*time.Hour)
	seed(h.customRef, "r1", "dave", "Quarterly roadmap", time.Hour)

	var cache appmail.MailCache = h.cache
	if opts.cache != nil {
		cache = opts.cache(h.cache)
	}
	wf := appmail.NewMailWorkflow(h.accountID, h.provider, cache, appshared.NewReservationRegistry(), appshared.NewAccountRecovery())
	h.view.Close()
	clock := components.ClockAt(time.UTC, h.now)
	h.view = NewView(Options{Account: h.account, Workflow: wf, Clock: &clock, SkipInitialLoad: true, SearchDebounce: opts.debounce})
	tt := ui.NewTester(h.renderShell, 1600, 800)
	t.Cleanup(func() { h.view.Close() })
	h.waitSynced(t, tt)
	return &searchUIHarness{mailTestHarness: h, tt: tt}
}

func (h *searchUIHarness) fieldValue(t *testing.T) string {
	t.Helper()
	info, ok := h.tt.Access(searchField)
	if !ok {
		t.Fatalf("search field not found; texts=%q", h.tt.Texts())
	}
	return info.Value
}

func (h *searchUIHarness) typeQuery(t *testing.T, text string) {
	t.Helper()
	if err := h.tt.Click(searchField); err != nil {
		t.Fatalf("focus the search field: %v", err)
	}
	h.tt.Type(text)
	h.tt.Frame()
}

func (h *searchUIHarness) hasRow(label string) bool {
	_, ok := h.tt.Access(label)
	return ok
}

func (h *searchUIHarness) waitRows(t *testing.T, present []string, absent []string) {
	t.Helper()
	waitMailUntil(t, h.tt, func() bool {
		for _, label := range present {
			if !h.hasRow(label) {
				return false
			}
		}
		for _, label := range absent {
			if h.hasRow(label) {
				return false
			}
		}
		return true
	}, "the message list to show "+strings.Join(present, " + ")+" without "+strings.Join(absent, " + "))
}

func TestSearchFieldIsALabelledSearchLandmark(t *testing.T) {
	h := newSearchUIHarness(t, searchOptions{debounce: longDebounce})
	info, ok := h.tt.Access(searchField)
	if !ok {
		t.Fatalf("no control is named %q; texts=%q", searchField, h.tt.Texts())
	}
	if info.Placeholder != searchField {
		t.Errorf("placeholder = %q, want %q", info.Placeholder, searchField)
	}
	if _, ok := h.tt.AccessByRole(ui.RoleSearch, "Message search"); !ok {
		t.Errorf("the field is not inside a search landmark named %q", "Message search")
	}
	if h.tt.HasText("Clear search") {
		t.Error("a Clear search button shows with an empty field")
	}
	for _, label := range []string{rowQuarterly, rowArchive, rowLunch} {
		if !h.hasRow(label) {
			t.Errorf("folder list lost row %q before any search", label)
		}
	}
}

func TestTypingFiltersTheFolderListAfterTheDebounce(t *testing.T) {
	h := newSearchUIHarness(t, searchOptions{debounce: shortDebounce})
	h.typeQuery(t, "quarterly")

	h.waitRows(t, []string{rowQuarterly}, []string{rowLunch, rowArchive, rowRoadmap})
	waitMailUntil(t, h.tt, func() bool { return h.tt.HasText("1 result from the last 90 days on this device. " + localOnlyNotice) }, "the local-only status line")
	if got := h.fieldValue(t); got != "quarterly" {
		t.Errorf("field value = %q, want what the user typed", got)
	}
}

func TestSearchWaitsForTheDebounceAndEnterRunsItAtOnce(t *testing.T) {
	h := newSearchUIHarness(t, searchOptions{debounce: longDebounce})
	h.typeQuery(t, "report")
	for range 3 {
		h.tt.Frame()
		time.Sleep(10 * time.Millisecond)
	}
	if !h.hasRow(rowLunch) {
		t.Fatal("the list was filtered before the debounce elapsed and before Enter")
	}

	h.tt.Key(0, ui.KeyEnter)
	h.waitRows(t, []string{rowQuarterly, rowArchive}, []string{rowLunch})
	waitMailUntil(t, h.tt, func() bool { return h.tt.HasText(statusLocalTwo) }, "the two-result status line")
}

func TestSearchResultsStayInsideTheSelectedFolder(t *testing.T) {
	h := newSearchUIHarness(t, searchOptions{debounce: shortDebounce})
	h.typeQuery(t, "quarterly")
	h.waitRows(t, []string{rowQuarterly}, []string{rowRoadmap})

	h.view.selectFolder(h.customRef)
	h.tt.Frame()
	waitMailUntil(t, h.tt, func() bool { return h.hasRow(rowRoadmap) }, "the Projects folder list")
	if got := h.fieldValue(t); got != "" {
		t.Errorf("search field = %q after changing folder, want it cleared", got)
	}
	if h.hasRow(rowQuarterly) {
		t.Error("an inbox result outlived a folder change")
	}
}

func TestEscapeClearsTheSearchAndRestoresTheList(t *testing.T) {
	h := newSearchUIHarness(t, searchOptions{debounce: shortDebounce})
	h.typeQuery(t, "lunch")
	h.waitRows(t, []string{rowLunch}, []string{rowQuarterly, rowArchive})

	h.tt.Key(0, ui.KeyEscape)
	h.waitRows(t, []string{rowLunch, rowQuarterly, rowArchive}, nil)
	if got := h.fieldValue(t); got != "" {
		t.Errorf("field value after Escape = %q, want it cleared", got)
	}
	if h.tt.HasText("90 days") {
		t.Error("a search status line outlived Escape")
	}
}

func TestClearSearchButtonRemovesTheSearch(t *testing.T) {
	h := newSearchUIHarness(t, searchOptions{debounce: shortDebounce})
	h.typeQuery(t, "lunch")
	h.waitRows(t, []string{rowLunch}, []string{rowQuarterly})

	if err := h.tt.Click("Clear search"); err != nil {
		t.Fatalf("Clear search: %v", err)
	}
	h.waitRows(t, []string{rowLunch, rowQuarterly}, nil)
	if got := h.fieldValue(t); got != "" {
		t.Errorf("field value after Clear search = %q", got)
	}
}

func TestControlFFocusesTheSearchField(t *testing.T) {
	h := newSearchUIHarness(t, searchOptions{debounce: longDebounce})
	h.tt.Key(ui.Cmd, ui.KeyF)
	h.tt.Frame()
	h.tt.Type("lunch")
	h.tt.Frame()
	if got := h.fieldValue(t); got != "lunch" {
		t.Fatalf("after Ctrl+F and typing the field holds %q, want %q", got, "lunch")
	}
	h.tt.Key(0, ui.KeyEnter)
	h.waitRows(t, []string{rowLunch}, []string{rowQuarterly})
}

func TestNoResultsShowsANoticeNamingTheLocalOnlyLimit(t *testing.T) {
	h := newSearchUIHarness(t, searchOptions{debounce: shortDebounce})
	h.typeQuery(t, "zzz-no-such-message")
	waitMailUntil(t, h.tt, func() bool { return h.tt.HasText(noMatchesNotice) }, "the no-results notice")
	waitMailUntil(t, h.tt, func() bool { return h.tt.HasText(statusLocalNone) }, "the local-only status line")
	for _, label := range []string{rowQuarterly, rowLunch, rowArchive} {
		if h.hasRow(label) {
			t.Errorf("row %q shows for a query that matches nothing", label)
		}
	}
	if _, ok := h.tt.AccessByRole(ui.RoleStatus, statusLocalNone); !ok {
		t.Error("the status line is not announced with the status role")
	}
}

func TestOversizedQueryShowsAMessageAndDoesNotSearch(t *testing.T) {
	h := newSearchUIHarness(t, searchOptions{debounce: shortDebounce})
	h.typeQuery(t, strings.Repeat("a", domainmail.MaxSearchQueryRunes+1))
	waitMailUntil(t, h.tt, func() bool { return h.tt.HasText(tooLongNotice) }, "the length message")
	if !h.hasRow(rowLunch) {
		t.Error("an oversized query filtered the list")
	}
	if n := h.cache.Count("SearchMessages"); n != 0 {
		t.Errorf("an oversized query reached the cache %d times", n)
	}
}

// A write that lands while the cache read of a search is in flight may predate
// that read, so the search runs again over the cache the write changed.
func TestAWriteDuringTheLocalSearchRerunsIt(t *testing.T) {
	gate, started := make(chan struct{}), make(chan struct{})
	h := newSearchUIHarness(t, searchOptions{
		debounce: longDebounce,
		cache: func(c *applicationtest.MailCache) appmail.MailCache {
			return &gatedSearchCache{MailCache: c, hold: "quarterly", gate: gate, started: started}
		},
	})
	h.typeQuery(t, "quarterly")
	h.tt.Key(0, ui.KeyEnter)
	<-started

	h.view.removeMessageFromList(applicationtest.MessageID("l1"))
	close(gate)
	waitMailUntil(t, h.tt, func() bool { return h.cache.Count("SearchMessages") == 2 }, "the search to run a second time")
}

func TestStaleSearchAnswersAreDropped(t *testing.T) {
	gate, started := make(chan struct{}), make(chan struct{})
	h := newSearchUIHarness(t, searchOptions{
		debounce: longDebounce,
		cache: func(c *applicationtest.MailCache) appmail.MailCache {
			return &gatedSearchCache{MailCache: c, hold: "quarterly", gate: gate, started: started}
		},
	})
	h.typeQuery(t, "quarterly")
	h.tt.Key(0, ui.KeyEnter)
	<-started

	// The user changes their mind while the first answer is still pending.
	h.tt.Key(ui.Cmd, ui.KeyA)
	h.tt.Type("lunch")
	h.tt.Key(0, ui.KeyEnter)
	h.waitRows(t, []string{rowLunch}, []string{rowQuarterly})

	close(gate)
	for range 20 {
		h.tt.Frame()
		time.Sleep(5 * time.Millisecond)
	}
	if h.hasRow(rowQuarterly) || !h.hasRow(rowLunch) {
		t.Fatalf("a stale answer replaced the current results; texts=%q", h.tt.Texts())
	}
}

func TestSearchLeavesNoQueryTextInLogsOrNotices(t *testing.T) {
	const canary = "canary-9c1d-query"
	var logs bytes.Buffer
	prevSlog, prevLog, prevFlags := slog.Default(), log.Writer(), log.Flags()
	slog.SetDefault(slog.New(slog.NewTextHandler(&logs, &slog.HandlerOptions{Level: slog.LevelDebug})))
	log.SetOutput(&logs)
	t.Cleanup(func() {
		slog.SetDefault(prevSlog)
		log.SetOutput(prevLog)
		log.SetFlags(prevFlags)
	})

	h := newSearchUIHarness(t, searchOptions{debounce: shortDebounce})
	h.cache.Fail("SearchMessages", appshared.ErrCacheUnavailable)
	h.typeQuery(t, canary)
	waitMailUntil(t, h.tt, func() bool { return h.tt.HasText("Search failed. Try again.") }, "the failure notice")

	for _, text := range h.tt.Texts() {
		if text != canary && strings.Contains(text, canary) {
			t.Errorf("a notice carries the query text: %q", text)
		}
	}
	for _, info := range h.tt.AccessAll() {
		if info.Name == searchField {
			continue
		}
		if strings.Contains(info.Name+info.Description, canary) {
			t.Errorf("accessible text carries the query: %q / %q", info.Name, info.Description)
		}
	}
	if logs.Len() != 0 {
		t.Fatalf("searching wrote to the logs: %q", logs.String())
	}
}

func serverSearchPage(folder domainmail.FolderReference, next domainshared.Option[appmail.SearchCursor], ids ...string) appmail.SearchPage {
	var hits []appmail.SearchHit
	for _, id := range ids {
		from := applicationtest.Must(domainmail.NewMailbox("erin@example.test", domainshared.Some("Erin")))
		origin := domainmail.NewMessageOrigin(domainshared.Some(from), domainshared.Some(from))
		subject := "Quarterly report 2018"
		if id != "old1" {
			subject = "Quarterly report 2017"
		}
		meta := domainmail.NewMessageMetadata(origin, time.Date(2018, 5, 1, 9, 0, 0, 0, time.UTC), domainmail.ReadStateRead).
			WithSubject(domainshared.Some(subject))
		hits = append(hits, appmail.SearchHit{Message: domainmail.NewMessage(folder, applicationtest.MessageID(id), meta), Folder: folder})
	}
	return appmail.SearchPage{Hits: hits, Next: next}
}

func TestServerResultsMergeAndAreLabelledNotOnThisDevice(t *testing.T) {
	h := newSearchUIHarness(t, searchOptions{debounce: shortDebounce, server: true})
	gate := make(chan struct{})
	h.provider.SearchFn = func(ctx context.Context, folder domainmail.FolderReference, _ domainmail.SearchQuery, _ domainshared.Option[appmail.SearchCursor]) (appmail.SearchPage, error) {
		select {
		case <-gate:
		case <-ctx.Done():
			return appmail.SearchPage{}, ctx.Err()
		}
		return serverSearchPage(folder, domainshared.None[appmail.SearchCursor](), "old1"), nil
	}
	h.typeQuery(t, "quarterly")

	h.waitRows(t, []string{rowQuarterly}, []string{rowServerOnly})
	waitMailUntil(t, h.tt, func() bool { return h.tt.HasText(serverRunning) }, "the server-running status line")

	close(gate)
	h.waitRows(t, []string{rowQuarterly, rowServerOnly}, []string{rowLunch})
	waitMailUntil(t, h.tt, func() bool { return h.tt.HasText("2 results. 1 older result is only on the server.") }, "the done status line")

	info, _ := h.tt.Access(rowServerOnly)
	if !strings.Contains(info.Description, notOnDeviceLabel) {
		t.Errorf("uncached row describes itself as %q, want %q", info.Description, notOnDeviceLabel)
	}
	if !h.tt.HasText(notOnDeviceLabel) {
		t.Errorf("the uncached row shows no %q chip; texts=%q", notOnDeviceLabel, h.tt.Texts())
	}
	cached, _ := h.tt.Access(rowQuarterly)
	if strings.Contains(cached.Description, notOnDeviceLabel) {
		t.Errorf("a cached row is labelled %q", notOnDeviceLabel)
	}
}

func TestServerSearchFailureKeepsTheLocalResultsAndAnnouncesIt(t *testing.T) {
	h := newSearchUIHarness(t, searchOptions{debounce: shortDebounce, server: true})
	h.provider.SearchFn = func(context.Context, domainmail.FolderReference, domainmail.SearchQuery, domainshared.Option[appmail.SearchCursor]) (appmail.SearchPage, error) {
		return appmail.SearchPage{}, appshared.ErrServiceUnavailable
	}
	h.typeQuery(t, "quarterly")
	waitMailUntil(t, h.tt, func() bool {
		return h.tt.HasText("Server search failed. Showing 1 result from the last 90 days on this device.")
	}, "the server-failure status line")
	if !h.hasRow(rowQuarterly) {
		t.Error("the local result vanished when the server failed")
	}
}

func TestServerSearchNeedsTwoCharactersAndPagesOnRequest(t *testing.T) {
	h := newSearchUIHarness(t, searchOptions{debounce: shortDebounce, server: true})
	var mu sync.Mutex
	var cursors []string
	h.provider.SearchFn = func(_ context.Context, folder domainmail.FolderReference, _ domainmail.SearchQuery, c domainshared.Option[appmail.SearchCursor]) (appmail.SearchPage, error) {
		mu.Lock()
		defer mu.Unlock()
		if v, ok := c.Get(); ok {
			cursors = append(cursors, v.Value())
			return serverSearchPage(folder, domainshared.None[appmail.SearchCursor](), "old2"), nil
		}
		cursors = append(cursors, "")
		return serverSearchPage(folder, domainshared.Some(appmail.NewSearchCursor("page-2")), "old1"), nil
	}

	h.typeQuery(t, "q")
	waitMailUntil(t, h.tt, func() bool {
		return h.tt.HasText("1 result from the last 90 days on this device. Type at least 2 characters to search the server.")
	}, "the one-character local search")
	for range 6 {
		h.tt.Frame()
		time.Sleep(10 * time.Millisecond)
	}
	if n := h.provider.Count("SearchMessages"); n != 0 {
		t.Fatalf("a one-character query reached the server %d times", n)
	}

	h.tt.Type("u")
	h.tt.Frame()
	waitMailUntil(t, h.tt, func() bool { return h.tt.HasText("Show more results") }, "the paging row")
	if err := h.tt.Click("Show more results"); err != nil {
		t.Fatalf("Show more results: %v", err)
	}
	waitMailUntil(t, h.tt, func() bool { return !h.tt.HasText("Show more results") }, "the last page")
	mu.Lock()
	defer mu.Unlock()
	if len(cursors) != 2 || cursors[0] != "" || cursors[1] != "page-2" {
		t.Fatalf("cursors seen by the provider = %q, want the first page then page-2", cursors)
	}
}

func TestQueryTextWithControlCharactersShowsAMessageAndDoesNotSearch(t *testing.T) {
	h := newSearchUIHarness(t, searchOptions{debounce: longDebounce})
	h.view.search.text = "bad\x1btext"
	h.view.runSearch()
	h.tt.Frame()
	if !h.tt.HasText("Search text contains characters that cannot be used.") {
		t.Fatalf("expected the invalid text message; texts=%q", h.tt.Texts())
	}
	if !h.hasRow(rowLunch) {
		t.Error("an invalid query filtered the list")
	}
	if n := h.cache.Count("SearchMessages"); n != 0 {
		t.Errorf("an invalid query reached the cache %d times", n)
	}
}

func TestStaleServerAnswersAreDropped(t *testing.T) {
	h := newSearchUIHarness(t, searchOptions{debounce: longDebounce, server: true})
	gate, started := make(chan struct{}), make(chan struct{})
	var once sync.Once
	h.provider.SearchFn = func(_ context.Context, folder domainmail.FolderReference, q domainmail.SearchQuery, _ domainshared.Option[appmail.SearchCursor]) (appmail.SearchPage, error) {
		if q.Text() != "quarterly" {
			return appmail.SearchPage{}, nil
		}
		once.Do(func() { close(started) })
		<-gate // ignores cancellation: only the view's generation can drop this answer
		return serverSearchPage(folder, domainshared.None[appmail.SearchCursor](), "old1"), nil
	}
	h.typeQuery(t, "quarterly")
	h.tt.Key(0, ui.KeyEnter)
	<-started

	h.tt.Key(ui.Cmd, ui.KeyA)
	h.tt.Type("lunch")
	h.tt.Key(0, ui.KeyEnter)
	h.waitRows(t, []string{rowLunch}, []string{rowQuarterly})

	close(gate)
	for range 20 {
		h.tt.Frame()
		time.Sleep(5 * time.Millisecond)
	}
	if h.hasRow(rowServerOnly) || !h.hasRow(rowLunch) {
		t.Fatalf("a stale server page replaced the current results; texts=%q", h.tt.Texts())
	}
}

func TestSyncDuringASearchRerunsItOverTheRefreshedCache(t *testing.T) {
	h := newSearchUIHarness(t, searchOptions{debounce: shortDebounce})
	h.typeQuery(t, "quarterly")
	h.waitRows(t, []string{rowQuarterly}, []string{rowLunch})

	none := domainshared.None[domainmail.FollowUpFlagStatus]()
	h.cache.SeedMessage(makeTestMessage(h.inboxRef, "q3", "Frank", "frank@example.test", "Quarterly plan", "Body text", h.now.Add(-30*time.Minute), domainmail.ReadStateRead, none),
		domainshared.None[domainmail.MessageBody]())
	h.view.Refresh()

	const rowPlan = "Frank <frank@example.test>. Quarterly plan"
	h.waitRows(t, []string{rowQuarterly, rowPlan}, []string{rowLunch})
	if got := h.fieldValue(t); got != "quarterly" {
		t.Errorf("search field = %q after the sync, want the search kept", got)
	}
}

// pagingSearchProvider serves one first page with a cursor, and holds the next
// page until its request context ends, which it reports on canceled.
func pagingSearchProvider(h *searchUIHarness) (started, canceled chan struct{}) {
	started, canceled = make(chan struct{}), make(chan struct{})
	var once sync.Once
	h.provider.SearchFn = func(ctx context.Context, folder domainmail.FolderReference, _ domainmail.SearchQuery, c domainshared.Option[appmail.SearchCursor]) (appmail.SearchPage, error) {
		if _, more := c.Get(); !more {
			return serverSearchPage(folder, domainshared.Some(appmail.NewSearchCursor("page-2")), "old1"), nil
		}
		once.Do(func() { close(started) })
		select {
		case <-ctx.Done():
			close(canceled)
			return appmail.SearchPage{}, ctx.Err()
		case <-time.After(10 * time.Second):
			return appmail.SearchPage{}, nil
		}
	}
	return started, canceled
}

func TestLoadingMoreResultsIsAbortedWhenTheSearchChanges(t *testing.T) {
	triggers := map[string]func(*testing.T, *searchUIHarness){
		"clear search": func(t *testing.T, h *searchUIHarness) {
			if err := h.tt.Click("Clear search"); err != nil {
				t.Fatalf("Clear search: %v", err)
			}
		},
		"a new query": func(t *testing.T, h *searchUIHarness) {
			if err := h.tt.Click(searchField); err != nil {
				t.Fatalf("focus the search field: %v", err)
			}
			h.tt.Key(ui.Cmd, ui.KeyA)
			h.tt.Type("lunch")
			h.tt.Key(0, ui.KeyEnter)
		},
		"escape": func(t *testing.T, h *searchUIHarness) {
			if err := h.tt.Click(searchField); err != nil {
				t.Fatalf("focus the search field: %v", err)
			}
			h.tt.Key(0, ui.KeyEscape)
		},
		"a folder change": func(t *testing.T, h *searchUIHarness) { h.view.selectFolder(h.customRef) },
	}
	for name, trigger := range triggers {
		t.Run(name, func(t *testing.T) {
			h := newSearchUIHarness(t, searchOptions{debounce: shortDebounce, server: true})
			started, canceled := pagingSearchProvider(h)
			h.typeQuery(t, "quarterly")
			waitMailUntil(t, h.tt, func() bool { return h.tt.HasText("Show more results") }, "the paging row")
			if err := h.tt.Click("Show more results"); err != nil {
				t.Fatalf("Show more results: %v", err)
			}
			select {
			case <-started:
			case <-time.After(3 * time.Second):
				t.Fatal("the next page was never requested")
			}

			trigger(t, h)
			h.tt.Frame()
			select {
			case <-canceled:
			case <-time.After(3 * time.Second):
				t.Fatal("the page request kept running after the search changed")
			}
		})
	}
}

func TestAnUncachedResultSaysWhyItDoesNotOpen(t *testing.T) {
	h := newSearchUIHarness(t, searchOptions{debounce: shortDebounce, server: true})
	h.provider.SearchFn = func(_ context.Context, folder domainmail.FolderReference, _ domainmail.SearchQuery, _ domainshared.Option[appmail.SearchCursor]) (appmail.SearchPage, error) {
		return serverSearchPage(folder, domainshared.None[appmail.SearchCursor](), "old1"), nil
	}
	h.typeQuery(t, "quarterly")
	h.waitRows(t, []string{rowQuarterly, rowServerOnly}, nil)

	const why = "Server results open in a later version."
	waitMailUntil(t, h.tt, func() bool { return h.tt.HasText(why) }, "the visible reason on the uncached row")
	info, _ := h.tt.Access(rowServerOnly)
	if !strings.Contains(info.Description, notOnDeviceLabel+". "+why) {
		t.Errorf("uncached row describes itself as %q, want it to end with %q", info.Description, notOnDeviceLabel+". "+why)
	}
	cached, _ := h.tt.Access(rowQuarterly)
	if strings.Contains(cached.Description, why) {
		t.Errorf("a cached row carries the uncached reason: %q", cached.Description)
	}

	if err := h.tt.Click(rowServerOnly); err != nil {
		t.Fatalf("click the uncached row: %v", err)
	}
	h.tt.Frame()
	if h.view.detail.kind != detailEmpty {
		t.Errorf("an uncached result opened the reader (detail kind %v)", h.view.detail.kind)
	}
	if h.view.compactPane != compactPaneList {
		t.Error("activating an uncached result switched to the reader pane")
	}
}

// A snapshot of another folder (the selected one vanished in a sync) must not
// leave the old folder's results on screen.
func TestASnapshotOfAnotherFolderClearsTheSearch(t *testing.T) {
	h := newSearchUIHarness(t, searchOptions{debounce: shortDebounce})
	h.typeQuery(t, "quarterly")
	h.waitRows(t, []string{rowQuarterly}, []string{rowLunch})

	other := h.customRef
	h.view.applySnapshot(mailSnapshot{folders: h.view.folders, selectedFolder: &other})
	h.tt.Frame()
	if got := h.fieldValue(t); got != "" {
		t.Errorf("search field = %q after the folder changed, want it cleared", got)
	}
	if h.hasRow(rowQuarterly) {
		t.Error("an inbox result outlived a snapshot of another folder")
	}
}
