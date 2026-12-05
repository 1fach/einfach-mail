package provider_test

import (
	"bytes"
	"context"
	"encoding/xml"
	"errors"
	"fmt"
	"log"
	"log/slog"
	"net/http"
	"regexp"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	appaccount "einfach-mail/internal/application/account"
	"einfach-mail/internal/application/applicationtest"
	appmail "einfach-mail/internal/application/mail"
	appshared "einfach-mail/internal/application/shared"
	domainaccount "einfach-mail/internal/domain/account"
	domainmail "einfach-mail/internal/domain/mail"
	domainshared "einfach-mail/internal/domain/shared"
	"einfach-mail/internal/domain/shared/redacttest"
	"einfach-mail/internal/providers/ews/provider"
	"einfach-mail/internal/providers/ews/wire"
)

var (
	itemIDAttr   = regexp.MustCompile(`<ItemId[^>]* Id="([^"]*)"`)
	offsetAttr   = regexp.MustCompile(`<IndexedPageItemView[^>]* Offset="(\d+)"`)
	queryElement = regexp.MustCompile(`(?s)<QueryString>(.*?)</QueryString>`)
)

// searchEnv is one synthetic Exchange server that answers FindItem and the
// metadata GetItem of a search, and records what the provider sent.
type searchEnv struct {
	srv      *syntheticEWS
	prov     *provider.Provider
	accounts domainshared.AccountID
	folder   domainmail.FolderReference

	mu    sync.Mutex
	finds []string
}

// findBodies returns the SOAP body of every FindItem the server received.
func (e *searchEnv) findBodies() []string {
	e.mu.Lock()
	defer e.mu.Unlock()
	return append([]string(nil), e.finds...)
}

func (e *searchEnv) actions() []string {
	var out []string
	for _, r := range e.srv.recorded() {
		out = append(out, r.Action)
	}
	return out
}

// searchServer scripts the synthetic server of one test.
type searchServer struct {
	// find answers the nth FindItem (1-based).
	find func(n int, body string) (int, string)
	// metadata answers one id of the metadata GetItem with a whole
	// GetItemResponseMessage. Nil answers a synthetic message whose ChangeKey
	// differs from the one a sync would have seen.
	metadata func(id string) string
	// other answers every other action first; handled false falls through to
	// the default bootstrap handler.
	other func(action, body string) (status int, response string, handled bool)
}

func successMessage(inner string) string {
	return `<m:GetItemResponseMessage ResponseClass="Success"><m:ResponseCode>NoError</m:ResponseCode><m:Items>` + inner +
		`</m:Items></m:GetItemResponseMessage>`
}

func syntheticMetadata(id string) string { return metadataWithKey(id, "search-ck") }

func metadataWithKey(id, changeKey string) string {
	return successMessage(`<t:Message><t:ItemId Id="` + id + `" ChangeKey="` + changeKey + `"/><t:ItemClass>IPM.Note</t:ItemClass>` +
		`<t:Subject>Subject ` + id + `</t:Subject><t:DateTimeReceived>2026-05-10T09:00:00Z</t:DateTimeReceived>` +
		`<t:IsRead>false</t:IsRead><t:Importance>Normal</t:Importance></t:Message>`)
}

func newSearchEnv(t *testing.T, prof serverProfile, script searchServer) *searchEnv {
	t.Helper()
	env := &searchEnv{}
	if script.metadata == nil {
		script.metadata = syntheticMetadata
	}
	var srv *syntheticEWS
	base := defaultBootstrapHandler(&srv)
	srv = newSyntheticEWS(t, prof, false, func(action, reqVersion, body string) (int, string) {
		if script.other != nil {
			if status, response, handled := script.other(action, body); handled {
				return status, response
			}
		}
		switch {
		case action == "FindItem":
			env.mu.Lock()
			env.finds = append(env.finds, body)
			n := len(env.finds)
			env.mu.Unlock()
			return script.find(n, body)
		case action == "GetItem" && !strings.Contains(body, "IncludeMimeContent") && !strings.Contains(body, ">Best</BodyType>"):
			var out strings.Builder
			out.WriteString(`<m:GetItemResponse><m:ResponseMessages>`)
			for _, m := range itemIDAttr.FindAllStringSubmatch(body, -1) {
				out.WriteString(script.metadata(m[1]))
			}
			out.WriteString(`</m:ResponseMessages></m:GetItemResponse>`)
			return http.StatusOK, srv.envelope(out.String())
		default:
			return base(action, reqVersion, body)
		}
	})
	prov, _, _, accountID := connectSyntheticProvider(t, srv, appaccount.EwsAuthBasic)
	inbox, _ := domainshared.NewFolderID("inbox-id")
	env.srv, env.prov, env.accounts = srv, prov, accountID
	env.folder = domainmail.NewFolderReference(accountID, inbox)
	return env
}

// findPage builds a FindItemResponse of Message items with the given ids.
func findPage(srv *syntheticEWS, offset int, last bool, ids ...string) (int, string) {
	var items strings.Builder
	for _, id := range ids {
		items.WriteString(`<t:Message><t:ItemId Id="` + id + `" ChangeKey="find-ck"/></t:Message>`)
	}
	return http.StatusOK, srv.envelope(
		`<m:FindItemResponse><m:ResponseMessages><m:FindItemResponseMessage ResponseClass="Success"><m:ResponseCode>NoError</m:ResponseCode>` +
			`<m:RootFolder IndexedPagingOffset="` + strconv.Itoa(offset) + `" TotalItemsInView="9" IncludesLastItemInRange="` + strconv.FormatBool(last) + `">` +
			`<t:Items>` + items.String() + `</t:Items></m:RootFolder></m:FindItemResponseMessage></m:ResponseMessages></m:FindItemResponse>`)
}

func findError(srv *syntheticEWS, code, text string) (int, string) {
	return http.StatusOK, srv.envelope(
		`<m:FindItemResponse><m:ResponseMessages><m:FindItemResponseMessage ResponseClass="Error">` +
			`<m:MessageText>` + text + `</m:MessageText><m:ResponseCode>` + code + `</m:ResponseCode>` +
			`<m:DescriptiveLinkKey>0</m:DescriptiveLinkKey></m:FindItemResponseMessage></m:ResponseMessages></m:FindItemResponse>`)
}

func searchQuery(t *testing.T, text string) domainmail.SearchQuery {
	t.Helper()
	return applicationtest.Must(domainmail.ParseSearchQuery(text))
}

func noSearchCursor() domainshared.Option[appmail.SearchCursor] {
	return domainshared.None[appmail.SearchCursor]()
}

// queryText decodes the AQS text a FindItem body carries.
func queryText(t *testing.T, body string) string {
	t.Helper()
	m := queryElement.FindStringSubmatch(body)
	if m == nil {
		t.Fatalf("FindItem body has no QueryString:\n%s", body)
	}
	var element struct {
		Text string `xml:",chardata"`
	}
	if err := xml.Unmarshal([]byte("<q>"+m[1]+"</q>"), &element); err != nil {
		t.Fatalf("QueryString is not XML text: %v", err)
	}
	return element.Text
}

// Server search needs Exchange 2013: QueryString is a string before it and
// QueryStringType from it (docs/architecture.md, Message Search).
func TestEWSServerSearchCapabilityStartsAtExchange2013(t *testing.T) {
	t.Parallel()
	for _, tc := range []struct {
		version wire.Version
		want    bool
	}{
		{wire.Exchange2007SP1, false},
		{wire.Exchange2010, false},
		{wire.Exchange2010SP1, false},
		{wire.Exchange2010SP2, false},
		{wire.Exchange2013, true},
		{wire.Exchange2013SP1, true},
	} {
		caps := provider.CapabilitiesForVersion(tc.version)
		if got := caps.Mail().Supports(domainaccount.MailActionSearchServer); got != tc.want {
			t.Errorf("%v: MailActionSearchServer = %v, want %v", tc.version, got, tc.want)
		}
		if got := provider.OperationSupportFor(tc.version).QueryStringSearch; got != tc.want {
			t.Errorf("%v: QueryStringSearch = %v, want %v", tc.version, got, tc.want)
		}
	}
	if !domainaccount.NewMailCapabilities(domainaccount.MailActionSearchServer).IsReadOnly() {
		t.Error("server search must stay a read capability")
	}
}

func TestEWSSearchSendsOneQueryStringFindItemThenOneMetadataGetItem(t *testing.T) {
	t.Parallel()
	for _, prof := range []serverProfile{profile2013RTM, profile2013SP1, profile2016} {
		t.Run(prof.name, func(t *testing.T) {
			t.Parallel()
			var env *searchEnv
			env = newSearchEnv(t, prof, searchServer{find: func(int, string) (int, string) {
				return findPage(env.srv, 2, true, "id-a", "id-b")
			}})
			page, err := env.prov.SearchMessages(t.Context(), env.folder, searchQuery(t, `say "hi" & <b>`), noSearchCursor())
			if err != nil {
				t.Fatalf("SearchMessages: %v", err)
			}
			if len(page.Hits) != 2 {
				t.Fatalf("hits = %d, want 2", len(page.Hits))
			}
			finds := env.findBodies()
			if len(finds) != 1 {
				t.Fatalf("FindItem requests = %d, want 1", len(finds))
			}
			body := finds[0]
			if got := queryText(t, body); got != `"say hi & <b>"*` {
				t.Errorf("AQS text = %q", got)
			}
			for _, want := range []string{
				`Traversal="Shallow"`, `>IdOnly</BaseShape>`,
				`<IndexedPageItemView MaxEntriesReturned="50" Offset="0" BasePoint="Beginning">`,
				`Order="Descending"`, `FieldURI="item:DateTimeReceived"`, `Id="inbox-id"`,
			} {
				if !strings.Contains(body, want) {
					t.Errorf("FindItem lacks %s:\n%s", want, body)
				}
			}
			for _, forbidden := range []string{`<Restriction`, `<CalendarView`, `Traversal="Deep"`} {
				if strings.Contains(body, forbidden) {
					t.Errorf("FindItem carries %s", forbidden)
				}
			}
			var gets int
			for _, a := range env.actions() {
				if a == "GetItem" {
					gets++
				}
			}
			if gets != 1 {
				t.Errorf("GetItem requests = %d, want one metadata chunk", gets)
			}
		})
	}
}

// Hits pass the same mapper as sync, so they are no more trusted than synced
// mail: a missing field is unknown, and a hit gone before its metadata arrived
// is dropped rather than shown.
func TestEWSSearchMapsHitsThroughTheSyncMapper(t *testing.T) {
	t.Parallel()
	var env *searchEnv
	env = newSearchEnv(t, profile2013SP1, searchServer{
		find: func(int, string) (int, string) {
			code, body := findPage(env.srv, 4, true, "hit-1", "gone", "hit-2")
			body = strings.Replace(body, `</t:Items>`, `<t:Contact><t:ItemId Id="contact-1"/></t:Contact></t:Items>`, 1)
			return code, body
		},
		metadata: func(id string) string {
			switch id {
			case "gone":
				return `<m:GetItemResponseMessage ResponseClass="Error"><m:ResponseCode>ErrorItemNotFound</m:ResponseCode></m:GetItemResponseMessage>`
			case "hit-1":
				return successMessage(`<t:Message><t:ItemId Id="hit-1" ChangeKey="ck1"/><t:ItemClass>IPM.Note</t:ItemClass><t:Subject>Quarterly plan</t:Subject>` +
					`<t:DateTimeReceived>2026-05-10T09:00:00Z</t:DateTimeReceived><t:IsRead>true</t:IsRead><t:Preview>Plan preview</t:Preview>` +
					`<t:From><t:Mailbox><t:Name>Sender</t:Name><t:EmailAddress>sender@example.test</t:EmailAddress><t:RoutingType>SMTP</t:RoutingType></t:Mailbox></t:From>` +
					`</t:Message>`)
			}
			return successMessage(`<t:Message><t:ItemId Id="` + id + `"/></t:Message>`)
		},
	})
	page, err := env.prov.SearchMessages(t.Context(), env.folder, searchQuery(t, "plan"), noSearchCursor())
	if err != nil {
		t.Fatalf("SearchMessages: %v", err)
	}
	var ids []string
	for _, hit := range page.Hits {
		ids = append(ids, hit.Message.ID().Value())
		if hit.Folder != env.folder || hit.Message.Folder() != env.folder || hit.Cached {
			t.Errorf("hit %v = %+v, want an uncached hit of the searched folder", hit.Message.ID(), hit)
		}
	}
	if strings.Join(ids, ",") != "hit-1,hit-2" {
		t.Fatalf("hit ids = %v, want hit-1,hit-2 (the vanished item and the contact are dropped)", ids)
	}
	first := page.Hits[0].Message.Metadata()
	if subject, _ := first.Subject().Get(); subject != "Quarterly plan" || first.ReadState() != domainmail.ReadStateRead {
		t.Errorf("hit 1 metadata = %+v", first)
	}
	if preview, ok := first.Preview().Get(); !ok || preview.Value() != "Plan preview" {
		t.Errorf("preview present = %v", ok)
	}
	if page.Next.IsSome() {
		t.Errorf("a complete page has a next cursor")
	}
	// Sync remembers ChangeKeys for writes. A search leaves the session as it was.
	if got := env.prov.RememberedChangeKey("hit-1"); got != "" {
		t.Errorf("search remembered ChangeKey %q for a hit", got)
	}
}

// FindItem can name an item twice or without an id. The metadata request
// carries each id once, and none that is empty.
func TestEWSSearchRequestsEachFoundIDOnce(t *testing.T) {
	t.Parallel()
	var env *searchEnv
	env = newSearchEnv(t, profile2013SP1, searchServer{find: func(int, string) (int, string) {
		code, body := findPage(env.srv, 3, true, "dup", "dup", "other")
		return code, strings.Replace(body, `</t:Items>`, `<t:Message><t:ItemId Id=""/></t:Message></t:Items>`, 1)
	}})
	page, err := env.prov.SearchMessages(t.Context(), env.folder, searchQuery(t, "x"), noSearchCursor())
	if err != nil || len(page.Hits) != 2 {
		t.Fatalf("SearchMessages = %d hits, %v, want dup and other", len(page.Hits), err)
	}
	for _, r := range env.srv.recorded() {
		if r.Action != "GetItem" {
			continue
		}
		if ids := itemIDAttr.FindAllStringSubmatch(r.Body, -1); len(ids) != 2 || ids[0][1] != "dup" || ids[1][1] != "other" {
			t.Fatalf("metadata request ids = %v, want dup and other once each", ids)
		}
		// FindItem named "find-ck" as the ChangeKey. The metadata request asks
		// for the current item by Id alone, as sync does, so a stale key never
		// makes it fail or return an old version.
		if strings.Contains(r.Body, "ChangeKey") || strings.Contains(r.Body, "find-ck") {
			t.Fatalf("metadata request carries a ChangeKey: %s", r.Body)
		}
	}
}

// The cursor is the next offset and carries no query text; the query is sent
// again with it.
func TestEWSSearchPagesByTheNextOffset(t *testing.T) {
	t.Parallel()
	const canary = "canary-paging-text"
	var env *searchEnv
	env = newSearchEnv(t, profile2013SP1, searchServer{find: func(n int, body string) (int, string) {
		offset := offsetAttr.FindStringSubmatch(body)
		switch n {
		case 1:
			return findPage(env.srv, 2, false, "p1", "p2")
		case 2:
			if offset == nil || offset[1] != "2" {
				return findError(env.srv, "ErrorInternalServerError", "bad offset")
			}
			return findPage(env.srv, 3, true, "p3")
		}
		return findError(env.srv, "ErrorInternalServerError", "unexpected request")
	}})
	query := searchQuery(t, canary)

	first, err := env.prov.SearchMessages(t.Context(), env.folder, query, noSearchCursor())
	if err != nil || len(first.Hits) != 2 {
		t.Fatalf("page 1 = %d hits, %v", len(first.Hits), err)
	}
	cursor, ok := first.Next.Get()
	if !ok {
		t.Fatal("an incomplete page has no next cursor")
	}
	if strings.Contains(cursor.Value(), canary) || strings.Contains(cursor.Value(), "find-ck") {
		t.Fatalf("cursor carries query text or an item key: %q", cursor.Value())
	}
	if !strings.Contains(cursor.Value(), `"offset":2`) {
		t.Fatalf("cursor = %q, want it to carry offset 2", cursor.Value())
	}

	second, err := env.prov.SearchMessages(t.Context(), env.folder, query, domainshared.Some(cursor))
	if err != nil || len(second.Hits) != 1 || second.Hits[0].Message.ID().Value() != "p3" {
		t.Fatalf("page 2 = %+v, %v", second.Hits, err)
	}
	if second.Next.IsSome() {
		t.Fatal("the last page has a next cursor")
	}
	finds := env.findBodies()
	if len(finds) != 2 || queryText(t, finds[1]) != `"`+canary+`"*` {
		t.Fatalf("the second request must repeat the query: %v", finds)
	}
}

// A cursor from elsewhere is refused before anything is sent.
func TestEWSSearchRefusesAForeignOrMalformedCursor(t *testing.T) {
	t.Parallel()
	var env *searchEnv
	env = newSearchEnv(t, profile2013SP1, searchServer{find: func(int, string) (int, string) {
		return findPage(env.srv, 1, true, "x")
	}})
	for name, tc := range map[string]struct {
		raw  string
		want error
	}{
		"not json":       {`not-json`, appshared.ErrInvalidResponse},
		"empty":          {``, appshared.ErrInvalidResponse},
		"other folder":   {`{"version":1,"folder_id":"other-folder","offset":2}`, appshared.ErrInvalidResponse},
		"unknown field":  {`{"version":1,"folder_id":"inbox-id","offset":2,"query":"x"}`, appshared.ErrInvalidResponse},
		"unknown schema": {`{"version":9,"folder_id":"inbox-id","offset":2}`, appshared.ErrInvalidResponse},
		"negative":       {`{"version":1,"folder_id":"inbox-id","offset":-1}`, appshared.ErrInvalidResponse},
		"zero":           {`{"version":1,"folder_id":"inbox-id","offset":0}`, appshared.ErrInvalidResponse},
		"huge":           {`{"version":1,"folder_id":"inbox-id","offset":2000000000}`, appshared.ErrInvalidResponse},
		"oversized":      {`{"version":1,"folder_id":"inbox-id","offset":2}` + strings.Repeat(" ", 300_000), appshared.ErrResourceLimitExceeded},
	} {
		_, err := env.prov.SearchMessages(t.Context(), env.folder, searchQuery(t, "x"), domainshared.Some(appmail.NewSearchCursor(tc.raw)))
		if !errors.Is(err, tc.want) {
			t.Errorf("%s: error = %v, want %v", name, err, tc.want)
		}
	}
	if n := len(env.findBodies()); n != 0 {
		t.Fatalf("a refused cursor still sent %d FindItem requests", n)
	}
}

// A page that does not advance, or holds more than a page, would loop or flood
// the list, so it is an invalid response.
func TestEWSSearchRefusesPagesThatDoNotAdvanceOrOverflow(t *testing.T) {
	t.Parallel()
	tooMany := make([]string, 51)
	for i := range tooMany {
		tooMany[i] = fmt.Sprintf("many-%d", i)
	}
	for name, respond := range map[string]func(*syntheticEWS) (int, string){
		"incomplete without progress": func(s *syntheticEWS) (int, string) { return findPage(s, 0, false, "a") },
		"offset goes backwards":       func(s *syntheticEWS) (int, string) { return findPage(s, -3, false, "a") },
		"more than a page":            func(s *syntheticEWS) (int, string) { return findPage(s, 51, true, tooMany...) },
		"offset beyond the bound":     func(s *syntheticEWS) (int, string) { return findPage(s, 2_000_000_000, false, "a") },
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			var env *searchEnv
			env = newSearchEnv(t, profile2013SP1, searchServer{find: func(int, string) (int, string) { return respond(env.srv) }})
			_, err := env.prov.SearchMessages(t.Context(), env.folder, searchQuery(t, "x"), noSearchCursor())
			if !errors.Is(err, appshared.ErrInvalidResponse) && !errors.Is(err, appshared.ErrResourceLimitExceeded) {
				t.Fatalf("error = %v, want an invalid response", err)
			}
			for _, a := range env.actions() {
				if a == "GetItem" {
					t.Fatal("an invalid page still fetched metadata")
				}
			}
		})
	}
}

// Servers older than Exchange 2013 keep local results: the provider refuses and
// the transport's version check is the backstop, so nothing is sent.
func TestEWSSearchOnAnOlderServerSendsNothing(t *testing.T) {
	t.Parallel()
	for _, prof := range []serverProfile{profile2010RTM, profile2010SP1} {
		t.Run(prof.name, func(t *testing.T) {
			t.Parallel()
			var env *searchEnv
			env = newSearchEnv(t, prof, searchServer{find: func(int, string) (int, string) {
				return findPage(env.srv, 1, true, "x")
			}})
			_, err := env.prov.SearchMessages(t.Context(), env.folder, searchQuery(t, "synthetic"), noSearchCursor())
			if !errors.Is(err, appshared.ErrUnsupportedOperation) {
				t.Fatalf("error = %v, want ErrUnsupportedOperation", err)
			}
			if n := len(env.findBodies()); n != 0 {
				t.Fatalf("an Exchange 2010 server received %d FindItem requests", n)
			}
		})
	}
}

// Text that is only quotes, backslashes and stars has no phrase left, and an
// empty AQS phrase is not a query, so nothing is sent and the local results
// stand: the page is empty and there is no error.
func TestEWSSearchWithNoServerTermsFindsNothingWithoutARequest(t *testing.T) {
	t.Parallel()
	var env *searchEnv
	env = newSearchEnv(t, profile2013SP1, searchServer{find: func(int, string) (int, string) {
		return findPage(env.srv, 1, true, "x")
	}})
	for _, text := range []string{` " \\ " `, `*`, `"*"`, `  *  `} {
		page, err := env.prov.SearchMessages(t.Context(), env.folder, searchQuery(t, text), noSearchCursor())
		if err != nil || len(page.Hits) != 0 || page.Next.IsSome() {
			t.Fatalf("SearchMessages(%q) = %+v, %v, want an empty page", text, page, err)
		}
	}
	if n := len(env.findBodies()); n != 0 {
		t.Fatalf("a query with no server terms sent %d FindItem requests", n)
	}
}

// Every failure is a category, never the server's text, and the query never
// reaches an error even when the server echoes it.
func TestEWSSearchMapsFailuresToCategoriesWithoutTheQuery(t *testing.T) {
	t.Parallel()
	const canary = "canary-error-text"
	for _, tc := range []struct {
		name    string
		respond func(*syntheticEWS) (int, string)
		want    error
	}{
		{"query too long", func(s *syntheticEWS) (int, string) { return findError(s, "ErrorQueryFilterTooLong", canary) }, appshared.ErrUnsupportedOperation},
		{"bad paging", func(s *syntheticEWS) (int, string) {
			return findError(s, "ErrorInvalidIndexedPagingParameters", canary)
		}, appshared.ErrUnsupportedOperation},
		{"schema rejected", func(s *syntheticEWS) (int, string) { return findError(s, "ErrorSchemaValidation", canary) }, appshared.ErrUnsupportedOperation},
		{"folder gone", func(s *syntheticEWS) (int, string) { return findError(s, "ErrorFolderNotFound", canary) }, appmail.ErrFolderNotFound},
		{"access denied", func(s *syntheticEWS) (int, string) { return findError(s, "ErrorAccessDenied", canary) }, appshared.ErrAccessDenied},
		{"other code", func(s *syntheticEWS) (int, string) { return findError(s, "ErrorCorruptData", canary) }, appshared.ErrInvalidResponse},
		{"forbidden", func(*syntheticEWS) (int, string) { return http.StatusForbidden, canary }, appshared.ErrAccessDenied},
		{"server error", func(*syntheticEWS) (int, string) { return http.StatusBadGateway, canary }, appshared.ErrServiceUnavailable},
		{"not xml", func(*syntheticEWS) (int, string) { return http.StatusOK, canary }, appshared.ErrInvalidResponse},
		{"no response message", func(s *syntheticEWS) (int, string) {
			return http.StatusOK, s.envelope(`<m:FindItemResponse><m:ResponseMessages/></m:FindItemResponse>`)
		}, appshared.ErrInvalidResponse},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			var env *searchEnv
			env = newSearchEnv(t, profile2013SP1, searchServer{find: func(int, string) (int, string) { return tc.respond(env.srv) }})
			_, err := env.prov.SearchMessages(t.Context(), env.folder, searchQuery(t, canary), noSearchCursor())
			if !errors.Is(err, tc.want) {
				t.Fatalf("error = %v, want %v", err, tc.want)
			}
			if text := fmt.Sprintf("%v|%+v|%#v", err, err, err); strings.Contains(text, canary) {
				t.Fatalf("error leaks text: %s", text)
			}
		})
	}
}

// A hit must carry the id sync stores, or a cached message would show twice.
// EWS ItemIds are an opaque Id plus a ChangeKey that changes with every edit.
// Sync stores the Id alone, and so does the search mapper, so a message that
// changed after it was synced is still one row.
func TestEWSSearchHitMergesWithTheCachedRowSyncStored(t *testing.T) {
	t.Parallel()
	const storedID = "AAMkAGE1synthetic-id=="
	var searching atomic.Bool
	var env *searchEnv
	env = newSearchEnv(t, profile2016, searchServer{
		find: func(int, string) (int, string) { return findPage(env.srv, 1, true, storedID) },
		metadata: func(id string) string {
			if searching.Load() {
				return metadataWithKey(id, "search-ck")
			}
			return metadataWithKey(id, "sync-ck")
		},
		other: func(action, body string) (int, string, bool) {
			if action != "SyncFolderItems" {
				return 0, "", false
			}
			changes := `<m:Changes/>`
			if strings.Contains(body, `Id="inbox-id"`) {
				changes = `<m:Changes><t:Create><t:Message><t:ItemId Id="` + storedID + `" ChangeKey="sync-ck"/></t:Message></t:Create></m:Changes>`
			}
			return http.StatusOK, env.srv.envelope(
				`<m:SyncFolderItemsResponse><m:ResponseMessages><m:SyncFolderItemsResponseMessage ResponseClass="Success"><m:ResponseCode>NoError</m:ResponseCode>` +
					`<m:SyncState>s-1</m:SyncState><m:IncludesLastItemInRange>true</m:IncludesLastItemInRange>` + changes +
					`</m:SyncFolderItemsResponseMessage></m:ResponseMessages></m:SyncFolderItemsResponse>`), true
		},
	})
	cache := applicationtest.NewMailCache(env.accounts)
	wf := appmail.NewMailWorkflow(env.accounts, env.prov, cache, appshared.NewReservationRegistry(), appshared.NewAccountRecovery())
	if _, err := wf.SynchronizeAccount(t.Context(), time.Date(2026, 5, 11, 12, 0, 0, 0, time.UTC), nil); err != nil {
		t.Fatalf("SynchronizeAccount: %v", err)
	}

	query := searchQuery(t, "subject")
	cached, err := wf.SearchCached(t.Context(), env.folder, query)
	if err != nil || len(cached) != 1 || cached[0].Message.ID().Value() != storedID {
		t.Fatalf("SearchCached = %d hits, %v, want the synced row %q", len(cached), err, storedID)
	}
	if got := env.prov.RememberedChangeKey(storedID); got != "sync-ck" {
		t.Fatalf("sync remembered ChangeKey %q, want sync-ck", got)
	}
	searching.Store(true)
	page, err := wf.SearchServer(t.Context(), env.folder, query, noSearchCursor())
	if err != nil || len(page.Hits) != 1 {
		t.Fatalf("SearchServer = %d hits, %v", len(page.Hits), err)
	}
	if got := page.Hits[0].Message.ID(); got != cached[0].Message.ID() {
		t.Fatalf("search hit id %q differs from the id sync stored, %q", got, cached[0].Message.ID())
	}
	// Sync remembered the ChangeKey it saw, and the search, which saw another,
	// did not replace it.
	if got := env.prov.RememberedChangeKey(storedID); got != "sync-ck" {
		t.Errorf("remembered ChangeKey = %q after a search, want the sync one", got)
	}
	merged := appmail.MergeSearchHits(cached, page.Hits)
	if len(merged) != 1 || !merged[0].Cached {
		t.Fatalf("merge = %+v, want one cached row", merged)
	}
}

// Opening an uncached hit fetches its body through the existing read-only body
// fetch. Search, open and the HTML view send no write and keep nothing.
func TestEWSSearchHitOpensThroughTheBodyFetchAndSendsNoWrite(t *testing.T) {
	t.Parallel()
	var env *searchEnv
	env = newSearchEnv(t, profile2013SP1, searchServer{
		find: func(int, string) (int, string) { return findPage(env.srv, 1, true, "open-1") },
		other: func(action, body string) (int, string, bool) {
			if action != "GetItem" {
				return 0, "", false
			}
			switch {
			case strings.Contains(body, "IncludeMimeContent"):
				// No MimeContent sends the provider to the BodyType=Best fallback.
				return http.StatusOK, env.srv.envelope(`<m:GetItemResponse><m:ResponseMessages>` +
					successMessage(`<t:Message><t:ItemId Id="open-1"/></t:Message>`) + `</m:ResponseMessages></m:GetItemResponse>`), true
			case strings.Contains(body, ">Best</BodyType>"):
				return http.StatusOK, env.srv.envelope(`<m:GetItemResponse><m:ResponseMessages>` +
					successMessage(`<t:Message><t:ItemId Id="open-1"/><t:Body BodyType="HTML">&lt;p&gt;server body&lt;/p&gt;</t:Body></t:Message>`) +
					`</m:ResponseMessages></m:GetItemResponse>`), true
			}
			return 0, "", false
		},
	})
	cache := applicationtest.NewMailCache(env.accounts)
	wf := appmail.NewMailWorkflow(env.accounts, env.prov, cache, appshared.NewReservationRegistry(), appshared.NewAccountRecovery())
	page, err := wf.SearchServer(t.Context(), env.folder, searchQuery(t, "open"), noSearchCursor())
	if err != nil || len(page.Hits) != 1 {
		t.Fatalf("SearchServer = %d hits, %v", len(page.Hits), err)
	}
	opened, err := wf.OpenSearchHit(t.Context(), page.Hits[0])
	if err != nil || opened.LoadedFromCache() {
		t.Fatalf("OpenSearchHit = %+v, %v, want a body that was not loaded from the cache", opened, err)
	}
	if _, err := wf.LoadSearchHitHTML(t.Context(), page.Hits[0]); err != nil {
		t.Fatalf("LoadSearchHitHTML: %v", err)
	}
	for _, action := range env.actions() {
		switch action {
		case "FindItem", "GetItem", "GetFolder", "SyncFolderHierarchy":
		default:
			t.Errorf("search and open sent %s, which is not a read of these items", action)
		}
	}
	if calls := cache.Calls(); len(calls) != 0 {
		t.Errorf("search or open called the cache: %v", calls)
	}
}

func TestEWSSearchStopsWhenTheContextIsCancelled(t *testing.T) {
	t.Parallel()
	started, release := make(chan struct{}), make(chan struct{})
	var once sync.Once
	env := newSearchEnv(t, profile2013SP1, searchServer{find: func(int, string) (int, string) {
		once.Do(func() { close(started) })
		<-release
		return http.StatusOK, ""
	}})
	// Registered after the server's own cleanup, so it runs first and lets the
	// held handler return before the server waits for it.
	t.Cleanup(func() { close(release) })
	ctx, cancel := context.WithCancel(t.Context())
	done := make(chan error, 1)
	go func() {
		_, err := env.prov.SearchMessages(ctx, env.folder, searchQuery(t, "report"), noSearchCursor())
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
		if errors.Is(err, appshared.ErrServiceUnavailable) {
			t.Fatalf("a cancelled search reported an outage: %v", err)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("cancelling did not abort the search request")
	}
}

// TestEWSSearchLeavesNoQueryTextInLogsOrErrors runs every EWS search path with
// a canary query. It is not parallel: it swaps the process-wide loggers.
func TestEWSSearchLeavesNoQueryTextInLogsOrErrors(t *testing.T) {
	const canary = "canary-7f3a-ews-query"
	var logs bytes.Buffer
	prevSlog, prevLog, prevFlags := slog.Default(), log.Writer(), log.Flags()
	slog.SetDefault(slog.New(slog.NewTextHandler(&logs, &slog.HandlerOptions{Level: slog.LevelDebug})))
	log.SetOutput(&logs)
	t.Cleanup(func() {
		slog.SetDefault(prevSlog)
		log.SetOutput(prevLog)
		log.SetFlags(prevFlags)
	})

	var env *searchEnv
	env = newSearchEnv(t, profile2013SP1, searchServer{find: func(n int, body string) (int, string) {
		switch n % 4 {
		case 1:
			return findPage(env.srv, 2, false, "c1", "c2")
		case 2:
			return findError(env.srv, "ErrorQueryFilterTooLong", canary)
		case 3:
			return http.StatusForbidden, canary
		default:
			return http.StatusOK, canary
		}
	}})
	folder, query := env.folder, searchQuery(t, canary)
	var seen []string
	var cursor domainshared.Option[appmail.SearchCursor]
	for range 4 {
		page, err := env.prov.SearchMessages(t.Context(), folder, query, cursor)
		seen = append(seen, redacttest.Format(page), redacttest.Format(query))
		if err != nil {
			seen = append(seen, fmt.Sprintf("%v|%+v|%#v", err, err, err))
		}
		if next, ok := page.Next.Get(); ok {
			seen = append(seen, redacttest.Format(next), next.Value())
		}
	}
	for _, text := range append(seen, logs.String()) {
		if strings.Contains(text, canary) {
			t.Fatalf("query text leaked: %q", text)
		}
	}
	if logs.Len() != 0 {
		t.Fatalf("an EWS search wrote to the logs: %q", logs.String())
	}
}
