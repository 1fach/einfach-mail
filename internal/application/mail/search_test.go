package mail_test

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"log"
	"log/slog"
	"strings"
	"testing"
	"time"

	"einfach-mail/internal/application/applicationtest"
	appmail "einfach-mail/internal/application/mail"
	appshared "einfach-mail/internal/application/shared"
	domainaccount "einfach-mail/internal/domain/account"
	domainmail "einfach-mail/internal/domain/mail"
	domainshared "einfach-mail/internal/domain/shared"
	"einfach-mail/internal/domain/shared/redacttest"
)

var searchBase = time.Date(2030, 3, 1, 9, 0, 0, 0, time.UTC)

func searchQuery(t *testing.T, text string) domainmail.SearchQuery {
	t.Helper()
	return applicationtest.Must(domainmail.ParseSearchQuery(text))
}

// searchMessage is a synthetic cached message received at searchBase+age.
func searchMessage(
	folder domainmail.FolderReference,
	name, subject string,
	age time.Duration,
) domainmail.Message {
	from := applicationtest.Must(domainmail.NewMailbox("sender@example.test", domainshared.Some("Synthetic Sender")))
	origin := domainmail.NewMessageOrigin(domainshared.Some(from), domainshared.Some(from))
	meta := domainmail.NewMessageMetadata(origin, searchBase.Add(age), domainmail.ReadStateRead).
		WithSubject(domainshared.Some(subject))
	return domainmail.NewMessage(folder, applicationtest.MessageID(name), meta)
}

func (f *mailFixture) seedSearch(m domainmail.Message) {
	f.cache.SeedMessage(m, domainshared.None[domainmail.MessageBody]())
}

// withServerSearch declares the server-search capability on the fixture's provider.
func (f *mailFixture) withServerSearch() *mailFixture {
	f.provider.Capabilities = domainaccount.NewMailCapabilities(
		domainaccount.MailActionSetReadState,
		domainaccount.MailActionSearchServer,
	)
	return f
}

func hitIDs(hits []appmail.SearchHit) []string {
	ids := make([]string, 0, len(hits))
	for _, h := range hits {
		ids = append(ids, strings.TrimPrefix(h.Message.ID().Value(), "message-"))
	}
	return ids
}

func TestSearchCachedReturnsCachedHitsNewestFirstInTheFolderOnly(t *testing.T) {
	t.Parallel()
	f := newMailFixture(t)
	f.seedSearch(searchMessage(f.inbox, "old", "Quarterly report", 0))
	f.seedSearch(searchMessage(f.inbox, "new", "QUARTERLY REPORT draft", 48*time.Hour))
	f.seedSearch(searchMessage(f.inbox, "other", "Lunch plans", 72*time.Hour))
	f.seedSearch(searchMessage(f.custom, "elsewhere", "Quarterly report", 96*time.Hour))

	hits, err := f.workflow.SearchCached(context.Background(), f.inbox, searchQuery(t, "quarterly"))
	if err != nil {
		t.Fatalf("SearchCached() error = %v", err)
	}
	if got, want := strings.Join(hitIDs(hits), ","), "new,old"; got != want {
		t.Fatalf("hits = %q, want %q (newest first, inbox only, case-insensitive)", got, want)
	}
	for _, h := range hits {
		if !h.Cached || h.Folder != f.inbox {
			t.Errorf("hit %s = {Cached: %v, Folder: %v}, want cached in the inbox", h.Message.ID().Value(), h.Cached, h.Folder)
		}
	}
	if calls := f.provider.Calls(); len(calls) != 0 {
		t.Fatalf("a cached search called the provider: %v", calls)
	}
}

func TestSearchCachedStopsAtTheHitLimit(t *testing.T) {
	t.Parallel()
	f := newMailFixture(t)
	for i := range appmail.MaxSearchHits + 25 {
		f.seedSearch(searchMessage(f.inbox, fmt.Sprintf("m%03d", i), "Quarterly report", time.Duration(i)*time.Minute))
	}
	hits, err := f.workflow.SearchCached(context.Background(), f.inbox, searchQuery(t, "quarterly"))
	if err != nil {
		t.Fatalf("SearchCached() error = %v", err)
	}
	if len(hits) != appmail.MaxSearchHits {
		t.Fatalf("len(hits) = %d, want %d", len(hits), appmail.MaxSearchHits)
	}
	if appmail.MaxSearchHits != 200 || appmail.SearchPageSize != 50 {
		t.Fatalf("limits = %d hits, %d per page, want 200 and 50 (docs/architecture.md Message Search)",
			appmail.MaxSearchHits, appmail.SearchPageSize)
	}
	if got := hitIDs(hits)[0]; got != fmt.Sprintf("m%03d", appmail.MaxSearchHits+24) {
		t.Fatalf("first hit = %s, want the newest message", got)
	}
}

func TestSearchRejectsAForeignAccountFolder(t *testing.T) {
	t.Parallel()
	f := newMailFixture(t).withServerSearch()
	foreign := applicationtest.FolderRef(applicationtest.AccountID("someone-else"), "inbox")
	q := searchQuery(t, "report")

	if _, err := f.workflow.SearchCached(context.Background(), foreign, q); !errors.Is(err, appshared.ErrAccountMismatch) {
		t.Fatalf("SearchCached(foreign) error = %v, want ErrAccountMismatch", err)
	}
	if _, err := f.workflow.SearchServer(context.Background(), foreign, q, domainshared.None[appmail.SearchCursor]()); !errors.Is(err, appshared.ErrAccountMismatch) {
		t.Fatalf("SearchServer(foreign) error = %v, want ErrAccountMismatch", err)
	}
	if f.provider.Count("SearchMessages") != 0 {
		t.Fatal("the provider saw a foreign-account search")
	}
}

func TestSearchCachedReportsCacheFailuresWithoutTheQuery(t *testing.T) {
	t.Parallel()
	f := newMailFixture(t)
	f.cache.Fail("SearchMessages", appshared.ErrCacheUnavailable)
	_, err := f.workflow.SearchCached(context.Background(), f.inbox, searchQuery(t, "canary-text"))
	if !errors.Is(err, appshared.ErrCacheUnavailable) {
		t.Fatalf("SearchCached() error = %v, want ErrCacheUnavailable", err)
	}
	if strings.Contains(err.Error(), "canary-text") {
		t.Fatalf("error %q carries the query", err)
	}
}

func TestSearchServerIsUnsupportedWithoutTheCapability(t *testing.T) {
	t.Parallel()
	f := newMailFixture(t)
	_, err := f.workflow.SearchServer(context.Background(), f.inbox, searchQuery(t, "report"), domainshared.None[appmail.SearchCursor]())
	if !errors.Is(err, appshared.ErrUnsupportedOperation) {
		t.Fatalf("SearchServer() error = %v, want ErrUnsupportedOperation", err)
	}
	if f.provider.Count("SearchMessages") != 0 {
		t.Fatal("the provider was asked to search without declaring the capability")
	}
}

func TestSearchServerDelegatesAndLabelsHitsAsNotCached(t *testing.T) {
	t.Parallel()
	f := newMailFixture(t).withServerSearch()
	cursor := appmail.NewSearchCursor("opaque-next")
	var gotQuery, gotCursor string
	f.provider.SearchFn = func(_ context.Context, folder domainmail.FolderReference, q domainmail.SearchQuery, c domainshared.Option[appmail.SearchCursor]) (appmail.SearchPage, error) {
		gotQuery = q.Text()
		if v, ok := c.Get(); ok {
			gotCursor = v.Value()
		}
		return appmail.SearchPage{
			Hits: []appmail.SearchHit{{Message: searchMessage(folder, "remote", "Quarterly report 2019", 0), Folder: folder, Cached: true}},
			Next: domainshared.Some(cursor),
		}, nil
	}

	page, err := f.workflow.SearchServer(context.Background(), f.inbox, searchQuery(t, "quarterly"), domainshared.Some(appmail.NewSearchCursor("opaque-in")))
	if err != nil {
		t.Fatalf("SearchServer() error = %v", err)
	}
	if gotQuery != "quarterly" || gotCursor != "opaque-in" {
		t.Fatalf("provider saw query %q cursor %q", gotQuery, gotCursor)
	}
	if len(page.Hits) != 1 || page.Hits[0].Cached {
		t.Fatalf("page = %+v, want one hit labelled not cached whatever the provider said", page.Hits)
	}
	if next, ok := page.Next.Get(); !ok || next.Value() != "opaque-next" {
		t.Fatalf("Next = %v, want the provider cursor", page.Next)
	}
}

func TestSearchServerRejectsProviderDataOutsideTheRequest(t *testing.T) {
	t.Parallel()
	for name, page := range map[string]func(folder domainmail.FolderReference, other domainmail.FolderReference) appmail.SearchPage{
		"hit from another folder": func(folder, other domainmail.FolderReference) appmail.SearchPage {
			return appmail.SearchPage{Hits: []appmail.SearchHit{{Message: searchMessage(other, "stray", "x", 0), Folder: other}}}
		},
		"more hits than a page": func(folder, _ domainmail.FolderReference) appmail.SearchPage {
			var hits []appmail.SearchHit
			for i := range appmail.SearchPageSize + 1 {
				hits = append(hits, appmail.SearchHit{Message: searchMessage(folder, fmt.Sprintf("m%d", i), "x", 0), Folder: folder})
			}
			return appmail.SearchPage{Hits: hits}
		},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			f := newMailFixture(t).withServerSearch()
			f.provider.SearchFn = func(_ context.Context, folder domainmail.FolderReference, _ domainmail.SearchQuery, _ domainshared.Option[appmail.SearchCursor]) (appmail.SearchPage, error) {
				return page(folder, f.custom), nil
			}
			_, err := f.workflow.SearchServer(context.Background(), f.inbox, searchQuery(t, "x"), domainshared.None[appmail.SearchCursor]())
			if !errors.Is(err, appshared.ErrInvalidResponse) {
				t.Fatalf("SearchServer() error = %v, want ErrInvalidResponse", err)
			}
		})
	}
}

func TestSearchServerHoldsNoReservationAndDoesNotBlockWrites(t *testing.T) {
	t.Parallel()
	f := newMailFixture(t).withServerSearch().synced(t)
	started, release := make(chan struct{}), make(chan struct{})
	f.provider.SearchFn = func(ctx context.Context, _ domainmail.FolderReference, _ domainmail.SearchQuery, _ domainshared.Option[appmail.SearchCursor]) (appmail.SearchPage, error) {
		close(started)
		select {
		case <-release:
			return appmail.SearchPage{}, appshared.ErrServiceUnavailable
		case <-ctx.Done():
			return appmail.SearchPage{}, ctx.Err()
		}
	}
	done := make(chan error, 1)
	go func() {
		_, err := f.workflow.SearchServer(context.Background(), f.inbox, searchQuery(t, "report"), domainshared.None[appmail.SearchCursor]())
		done <- err
	}()
	<-started

	reservation, err := f.reservations.ReserveAccount(f.account)
	if err != nil {
		t.Fatalf("ReserveAccount() during a search = %v, want the search to hold nothing", err)
	}
	reservation.Release()
	folderReservation, err := f.reservations.ReserveFolders(f.inbox)
	if err != nil {
		t.Fatalf("ReserveFolders() during a search = %v", err)
	}
	folderReservation.Release()

	close(release)
	if err := <-done; !errors.Is(err, appshared.ErrServiceUnavailable) {
		t.Fatalf("SearchServer() error = %v, want ErrServiceUnavailable", err)
	}
	// A failed search is a read: it must not leave writes blocked until a sync.
	if _, err := f.workflow.SetMessageReadState(context.Background(), f.inbox, f.message, domainmail.ReadStateRead); err != nil {
		t.Fatalf("SetMessageReadState() after a failed search = %v, want writes to stay ready", err)
	}
}

func TestSearchServerStopsWhenTheContextIsCancelled(t *testing.T) {
	t.Parallel()
	f := newMailFixture(t).withServerSearch()
	started := make(chan struct{})
	f.provider.SearchFn = func(ctx context.Context, _ domainmail.FolderReference, _ domainmail.SearchQuery, _ domainshared.Option[appmail.SearchCursor]) (appmail.SearchPage, error) {
		close(started)
		<-ctx.Done()
		return appmail.SearchPage{}, ctx.Err()
	}
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan error, 1)
	go func() {
		_, err := f.workflow.SearchServer(ctx, f.inbox, searchQuery(t, "report"), domainshared.None[appmail.SearchCursor]())
		done <- err
	}()
	<-started
	cancel()
	select {
	case err := <-done:
		if !errors.Is(err, context.Canceled) {
			t.Fatalf("SearchServer() error = %v, want context.Canceled", err)
		}
	case <-time.After(2 * time.Second):
		t.Fatal("SearchServer() ignored a cancelled context")
	}
}

func TestSearchCachedHonoursAnAlreadyCancelledContext(t *testing.T) {
	t.Parallel()
	f := newMailFixture(t)
	f.seedSearch(searchMessage(f.inbox, "a", "Quarterly report", 0))
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	if _, err := f.workflow.SearchCached(ctx, f.inbox, searchQuery(t, "quarterly")); !errors.Is(err, context.Canceled) {
		t.Fatalf("SearchCached(cancelled) error = %v, want context.Canceled", err)
	}
}

func TestMergeSearchHitsDedupesByIDKeepsCachedAndSortsNewestFirst(t *testing.T) {
	t.Parallel()
	f := newMailFixture(t)
	hit := func(name string, age time.Duration, cached bool) appmail.SearchHit {
		return appmail.SearchHit{Message: searchMessage(f.inbox, name, "s", age), Folder: f.inbox, Cached: cached}
	}
	local := []appmail.SearchHit{hit("a", 3*time.Hour, true), hit("b", time.Hour, true)}
	server := []appmail.SearchHit{hit("b", time.Hour, false), hit("c", 2*time.Hour, false), hit("old", -24*time.Hour, false)}

	merged := appmail.MergeSearchHits(local, server)
	if got, want := strings.Join(hitIDs(merged), ","), "a,c,b,old"; got != want {
		t.Fatalf("merged = %q, want %q", got, want)
	}
	want := map[string]bool{"a": true, "b": true, "c": false, "old": false}
	for i, h := range merged {
		id := hitIDs(merged)[i]
		if h.Cached != want[id] {
			t.Errorf("%s: Cached = %v, want %v (a message the cache has stays cached)", id, h.Cached, !h.Cached)
		}
	}
	if len(appmail.MergeSearchHits(nil, nil)) != 0 {
		t.Fatal("merging nothing returned hits")
	}
}

func TestMergeSearchHitsCapsTheList(t *testing.T) {
	t.Parallel()
	f := newMailFixture(t)
	var server []appmail.SearchHit
	for i := range appmail.MaxSearchHits + 10 {
		server = append(server, appmail.SearchHit{Message: searchMessage(f.inbox, fmt.Sprintf("m%03d", i), "s", time.Duration(i)*time.Minute), Folder: f.inbox})
	}
	if got := len(appmail.MergeSearchHits(nil, server)); got != appmail.MaxSearchHits {
		t.Fatalf("len(merged) = %d, want %d", got, appmail.MaxSearchHits)
	}
}

// TestSearchNeverWritesTheCache is the sync-state isolation guard of #670:
// neither search path may add a row, a body, or touch a checkpoint.
func TestSearchNeverWritesTheCache(t *testing.T) {
	t.Parallel()
	f := newMailFixture(t).withServerSearch().synced(t)
	f.seedSearch(searchMessage(f.inbox, "local", "Quarterly report", 0))
	stateBefore, foundBefore, err := f.workflow.CachedSyncState(context.Background(), f.inbox)
	if err != nil {
		t.Fatalf("CachedSyncState() error = %v", err)
	}
	before := f.cache.Calls()
	f.provider.SearchFn = func(_ context.Context, folder domainmail.FolderReference, _ domainmail.SearchQuery, _ domainshared.Option[appmail.SearchCursor]) (appmail.SearchPage, error) {
		return appmail.SearchPage{Hits: []appmail.SearchHit{{Message: searchMessage(folder, "remote-only", "Quarterly report 2019", -9000*time.Hour), Folder: folder}}}, nil
	}

	q := searchQuery(t, "quarterly")
	if _, err := f.workflow.SearchCached(context.Background(), f.inbox, q); err != nil {
		t.Fatalf("SearchCached() error = %v", err)
	}
	page, err := f.workflow.SearchServer(context.Background(), f.inbox, q, domainshared.None[appmail.SearchCursor]())
	if err != nil || len(page.Hits) != 1 {
		t.Fatalf("SearchServer() = %d hits, %v", len(page.Hits), err)
	}

	if _, _, found := f.cache.Entry(f.inbox, applicationtest.MessageID("remote-only")); found {
		t.Fatal("a server-only search hit was written to the cache")
	}
	for _, call := range f.cache.Calls()[len(before):] {
		switch call {
		case "SearchMessages", "MailCapabilities":
		default:
			t.Errorf("search called cache method %s, want only SearchMessages", call)
		}
	}
	stateAfter, foundAfter, err := f.workflow.CachedSyncState(context.Background(), f.inbox)
	if err != nil || foundAfter != foundBefore || stateAfter != stateBefore {
		t.Fatalf("checkpoint changed by search: %+v -> %+v (%v)", stateBefore, stateAfter, err)
	}
	for _, call := range f.provider.Calls() {
		if call == "FetchMessageBody" {
			t.Fatal("search fetched a body")
		}
	}
}

// TestSearchLeavesNoQueryTextInLogsErrorsOrFormatting runs every search path,
// failing ones included, with a canary query and scans everything it could
// leak into. It is not parallel: it swaps the process-wide loggers.
func TestSearchLeavesNoQueryTextInLogsErrorsOrFormatting(t *testing.T) {
	const canary = "canary-7f3a-query"
	var logs bytes.Buffer
	prevSlog, prevLog, prevFlags := slog.Default(), log.Writer(), log.Flags()
	slog.SetDefault(slog.New(slog.NewTextHandler(&logs, &slog.HandlerOptions{Level: slog.LevelDebug})))
	log.SetOutput(&logs)
	t.Cleanup(func() {
		slog.SetDefault(prevSlog)
		log.SetOutput(prevLog)
		log.SetFlags(prevFlags)
	})

	f := newMailFixture(t).withServerSearch()
	f.seedSearch(searchMessage(f.inbox, "hit", "Subject "+"unrelated", 0))
	q := searchQuery(t, canary)
	ctx := context.Background()
	none := domainshared.None[appmail.SearchCursor]()
	var seen []string
	note := func(err error) {
		if err != nil {
			seen = append(seen, err.Error(), fmt.Sprintf("%+v|%#v", err, err))
		}
	}

	_, err := f.workflow.SearchCached(ctx, f.inbox, q)
	note(err)
	f.cache.Fail("SearchMessages", appshared.ErrCacheUnavailable)
	_, err = f.workflow.SearchCached(ctx, f.inbox, q)
	note(err)
	f.cache.Fail("SearchMessages", nil)

	cursor := appmail.NewSearchCursor("https://example.test/next?$search=%22" + canary + "%22")
	f.provider.SearchFn = func(context.Context, domainmail.FolderReference, domainmail.SearchQuery, domainshared.Option[appmail.SearchCursor]) (appmail.SearchPage, error) {
		return appmail.SearchPage{Next: domainshared.Some(cursor)}, nil
	}
	page, err := f.workflow.SearchServer(ctx, f.inbox, q, none)
	note(err)
	seen = append(seen, redacttest.Format(page), redacttest.Format(cursor), redacttest.Format(q))
	for _, failure := range []error{appshared.ErrServiceUnavailable, appshared.ErrRateLimited, appshared.ErrInvalidResponse, context.Canceled} {
		f.provider.SearchFn = func(context.Context, domainmail.FolderReference, domainmail.SearchQuery, domainshared.Option[appmail.SearchCursor]) (appmail.SearchPage, error) {
			return appmail.SearchPage{}, failure
		}
		_, err = f.workflow.SearchServer(ctx, f.inbox, q, none)
		note(err)
	}
	_, err = f.workflow.SearchServer(ctx, applicationtest.FolderRef(applicationtest.AccountID("elsewhere"), "x"), q, none)
	note(err)

	for _, text := range append(seen, logs.String()) {
		if strings.Contains(text, canary) {
			t.Fatalf("query text leaked: %q", text)
		}
	}
	if logs.Len() != 0 {
		t.Fatalf("a search wrote to the logs: %q", logs.String())
	}
}
