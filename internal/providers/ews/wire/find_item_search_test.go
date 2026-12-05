package wire

import (
	"encoding/xml"
	"errors"
	"strings"
	"testing"
)

func searchFindItem(queryString string) FindItem {
	return FindItem{
		Folders:     FolderIDs{FolderID{ID: "inbox-id"}},
		Shape:       ItemShape{BaseShape: ShapeIDOnly},
		IndexedPage: &IndexedPageItemView{MaxEntries: 50, Offset: 100},
		Sort:        &FieldOrder{Path: FieldURI{FieldURI: "item:DateTimeReceived"}, Descending: true},
		QueryString: queryString,
	}
}

// queryStringText returns the decoded text of the <QueryString> element of an
// encoded request and the raw bytes between its tags.
func queryStringText(t *testing.T, request string) (decoded, raw string) {
	t.Helper()
	const open, closing = "<QueryString>", "</QueryString>"
	start := strings.Index(request, open)
	end := strings.Index(request, closing)
	if start < 0 || end < start {
		t.Fatalf("no <QueryString> element in:\n%s", request)
	}
	raw = request[start+len(open) : end]
	var element struct {
		Text string `xml:",chardata"`
	}
	if err := xml.Unmarshal([]byte(request[start:end+len(closing)]), &element); err != nil {
		t.Fatalf("QueryString is not well-formed XML: %v", err)
	}
	return element.Text, raw
}

// The element order is the schema order of the Microsoft AQS sample:
// ItemShape, IndexedPageItemView, SortOrder, ParentFolderIds, QueryString.
// https://learn.microsoft.com/en-us/exchange/client-developer/exchange-web-services/how-to-perform-an-aqs-search-by-using-ews-in-exchange
func TestFindItemQueryStringRequestGolden(t *testing.T) {
	t.Parallel()
	got := encode(t, searchFindItem(`"project plan"*`), Exchange2013)
	assertOrder(t, got,
		`<FindItem xmlns="`+NSMessages+`" Traversal="Shallow">`,
		`<ItemShape>`, `IdOnly`, `</ItemShape>`,
		`<IndexedPageItemView MaxEntriesReturned="50" Offset="100" BasePoint="Beginning">`,
		`<SortOrder>`, `Order="Descending"`, `FieldURI="item:DateTimeReceived"`, `</SortOrder>`,
		`<ParentFolderIds>`, `Id="inbox-id"`, `</ParentFolderIds>`,
		`<QueryString>`, `</QueryString>`, `</FindItem>`)
	assertAbsent(t, got, `<Restriction>`, `<CalendarView`)
	const t2006 = `xmlns="http://schemas.microsoft.com/exchange/services/2006/types"`
	wantBody := `<FindItem xmlns="` + NSMessages + `" Traversal="Shallow">` +
		`<ItemShape><BaseShape ` + t2006 + `>IdOnly</BaseShape></ItemShape>` +
		`<IndexedPageItemView MaxEntriesReturned="50" Offset="100" BasePoint="Beginning"></IndexedPageItemView>` +
		`<SortOrder><FieldOrder ` + t2006 + ` Order="Descending"><FieldURI ` + t2006 + ` FieldURI="item:DateTimeReceived"></FieldURI></FieldOrder></SortOrder>` +
		`<ParentFolderIds><FolderId ` + t2006 + ` Id="inbox-id"></FolderId></ParentFolderIds>` +
		`<QueryString>&#34;project plan&#34;*</QueryString></FindItem>`
	if !strings.Contains(got, wantBody) {
		t.Fatalf("request body differs from the golden:\n got %s\nwant %s", got, wantBody)
	}
	if text, _ := queryStringText(t, got); text != `"project plan"*` {
		t.Fatalf("QueryString = %q", text)
	}
}

func TestFindItemWithoutAQueryStringHasNoSortOrOrQueryElements(t *testing.T) {
	t.Parallel()
	op := searchFindItem("")
	op.Sort = nil
	got := encode(t, op, Exchange2007SP1)
	assertAbsent(t, got, `<QueryString`, `<SortOrder`)
}

func TestAQSPhrase(t *testing.T) {
	t.Parallel()
	for _, tc := range []struct {
		name, in, want string
	}{
		{"words", "project plan", `"project plan"*`},
		{"one word is a prefix match", "inv", `"inv"*`},
		{"double quote becomes a space", `say "hi" now`, `"say hi now"*`},
		{"quote at the edges", `"hello"`, `"hello"*`},
		{"backslash becomes a space", `a\b`, `"a b"*`},
		{"backslash then quote", `a\"b`, `"a b"*`},
		{"markup characters stay text", `a<b & c>d`, `"a<b & c>d"*`},
		{"operators stay phrase text", `from:x OR (y) AND z..w subject:q`, `"from:x OR (y) AND z..w subject:q"*`},
		{"a star inside is a space", `a*b`, `"a b"*`},
		{"stars at the edges", `*abc*`, `"abc"*`},
		{"star between quotes", `"x*y"`, `"x y"*`},
		{"non-ASCII is kept", `café Ünï 日本語 😀`, `"café Ünï 日本語 😀"*`},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			got, ok := AQSPhrase(tc.in)
			if !ok || got != tc.want {
				t.Fatalf("AQSPhrase(%q) = %q, %v, want %q", tc.in, got, ok, tc.want)
			}
		})
	}
}

func TestAQSPhraseOfOnlyQuotesBackslashesAndStarsIsEmpty(t *testing.T) {
	t.Parallel()
	for _, in := range []string{`"`, `\`, ` " \ " `, `""""`, `*`, `"*"`, `  *  `, `* * *`, `*"\*`} {
		if got, ok := AQSPhrase(in); ok || got != "" {
			t.Errorf("AQSPhrase(%q) = %q, %v, want no phrase", in, got, ok)
		}
	}
}

// The phrase is sent as element text. encoding/xml escapes < & >, so text
// cannot close the element or open another one, and decodes back unchanged.
func TestQueryStringIsEscapedAsXMLText(t *testing.T) {
	t.Parallel()
	for _, in := range []string{
		`</QueryString><Restriction/>`,
		`a & b <c> "d" \e`,
		`]]><x/>`,
		"café 日本語",
		`&amp; &lt;`,
	} {
		phrase, ok := AQSPhrase(in)
		if !ok {
			t.Fatalf("AQSPhrase(%q) has no phrase", in)
		}
		got := encode(t, searchFindItem(phrase), Exchange2013)
		decoded, raw := queryStringText(t, got)
		if decoded != phrase {
			t.Errorf("QueryString for %q decodes to %q, want %q", in, decoded, phrase)
		}
		if strings.ContainsAny(raw, "<>") {
			t.Errorf("QueryString for %q has unescaped markup: %s", in, raw)
		}
		if strings.Count(got, "<QueryString>") != 1 || strings.Contains(got, "<Restriction") {
			t.Errorf("QueryString for %q changed the request structure:\n%s", in, got)
		}
	}
	raw := func(in string) string {
		_, r := queryStringText(t, encode(t, searchFindItem(in), Exchange2013))
		return r
	}
	if got := raw(`a<b&c`); !strings.Contains(got, "&lt;") || !strings.Contains(got, "&amp;") {
		t.Errorf("raw text = %q, want &lt; and &amp;", got)
	}
}

// QueryString is a plain string in Exchange 2010 and QueryStringType from 2013,
// and the AQS guide builds its request at Exchange2013, so a query string
// needs Exchange2013.
func TestFindItemQueryStringNeedsExchange2013(t *testing.T) {
	t.Parallel()
	op := searchFindItem(`"x"*`)
	if got := op.MinVersion(); got != Exchange2013 {
		t.Fatalf("MinVersion with a query string = %v, want %v", got, Exchange2013)
	}
	if got := (FindItem{}).MinVersion(); got != Exchange2007SP1 {
		t.Fatalf("MinVersion without one = %v, want %v", got, Exchange2007SP1)
	}
	for _, v := range []Version{Exchange2007SP1, Exchange2010, Exchange2010SP1, Exchange2010SP2} {
		_, err := EncodeRequest(op, v)
		var versionErr *VersionError
		if !errors.Is(err, ErrUnsupportedVersion) || !errors.As(err, &versionErr) ||
			versionErr.Required != Exchange2013 || versionErr.Negotiated != v {
			t.Errorf("EncodeRequest at %v = %v, want a VersionError requiring Exchange2013", v, err)
		}
	}
	for _, v := range []Version{Exchange2013, Exchange2013SP1} {
		if _, err := EncodeRequest(op, v); err != nil {
			t.Errorf("EncodeRequest at %v: %v", v, err)
		}
	}
}

// "The QueryString element excludes the use of EWS restrictions."
// https://learn.microsoft.com/en-us/exchange/client-developer/web-service-reference/querystring-querystringtype
func TestFindItemRejectsAQueryStringWithARestriction(t *testing.T) {
	t.Parallel()
	const canary = "canary-restriction-text"
	op := searchFindItem(`"` + canary + `"*`)
	op.Restriction = Comparison{Op: "IsEqualTo", Path: FieldURI{FieldURI: "message:IsRead"}, Value: "false"}
	_, err := EncodeRequest(op, Exchange2013)
	if err == nil {
		t.Fatal("a query string with a restriction was encoded")
	}
	if strings.Contains(err.Error(), canary) {
		t.Fatalf("error echoes the query: %v", err)
	}
}

func TestFindItemRejectsAQueryStringWithACalendarView(t *testing.T) {
	t.Parallel()
	op := FindItem{
		Folders:      FolderIDs{Distinguished("calendar")},
		Shape:        ItemShape{BaseShape: ShapeIDOnly},
		CalendarView: &CalendarView{Start: viewStart, End: viewEnd},
		QueryString:  `"x"*`,
	}
	if _, err := EncodeRequest(op, Exchange2013); err == nil {
		t.Fatal("a query string with a calendar view was encoded")
	}
}

// A search page reports where the next one starts.
// https://learn.microsoft.com/en-us/exchange/client-developer/web-service-reference/rootfolder
func TestFindItemResponseCarriesTheIndexedPage(t *testing.T) {
	t.Parallel()
	resp := decode[FindItemResponse](t, `<m:FindItemResponse><m:ResponseMessages><m:FindItemResponseMessage ResponseClass="Success">
<m:ResponseCode>NoError</m:ResponseCode><m:RootFolder IndexedPagingOffset="2" TotalItemsInView="7" IncludesLastItemInRange="false">
<t:Items><t:Message><t:ItemId Id="m1" ChangeKey="c1"/></t:Message><t:Message><t:ItemId Id="m2" ChangeKey="c2"/></t:Message></t:Items>
</m:RootFolder></m:FindItemResponseMessage></m:ResponseMessages></m:FindItemResponse>`)
	msg, err := resp.Messages.Single()
	if err != nil {
		t.Fatal(err)
	}
	root := msg.RootFolder
	if root.IndexedPagingOffset != 2 || root.TotalItemsInView != 7 || root.Complete() || len(root.Items.Items) != 2 ||
		root.Items.Items[0].ItemID != (ItemID{ID: "m1", ChangeKey: "c1"}) {
		t.Fatalf("root = %+v", root)
	}
}
