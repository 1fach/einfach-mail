package mail_test

import (
	"context"
	"errors"
	"fmt"
	"reflect"
	"strings"
	"testing"
	"time"

	"einfach-mail/internal/application/applicationtest"
	appmail "einfach-mail/internal/application/mail"
	appshared "einfach-mail/internal/application/shared"
	domainaccount "einfach-mail/internal/domain/account"
	domainmail "einfach-mail/internal/domain/mail"
	domainshared "einfach-mail/internal/domain/shared"
)

type searchRow struct {
	id       string
	subject  string
	from     string // "Name <address>" parts: display name then address
	fromAddr string
	sender   string
	// senderName is the display name of the sender mailbox.
	senderName string
	preview    string
	age        time.Duration
}

var searchCutoff = time.Date(2030, 1, 1, 0, 0, 0, 0, time.UTC)

func searchUpsert(t *testing.T, row searchRow) domainmail.DeltaChange {
	t.Helper()
	var patch domainmail.MessageMetadataPatch
	patch.SetSubject(domainshared.Some(row.subject))
	if row.fromAddr != "" {
		from := applicationtest.Must(domainmail.NewMailbox(row.fromAddr, domainshared.Some(row.from)))
		patch.SetFrom(domainshared.Some(from))
	} else {
		patch.SetFrom(domainshared.None[domainmail.Mailbox]())
	}
	if row.sender != "" {
		name := domainshared.None[string]()
		if row.senderName != "" {
			name = domainshared.Some(row.senderName)
		}
		sender := applicationtest.Must(domainmail.NewMailbox(row.sender, name))
		patch.SetSender(domainshared.Some(sender))
	} else {
		patch.SetSender(domainshared.None[domainmail.Mailbox]())
	}
	patch.SetReceivedAt(searchCutoff.Add(row.age))
	patch.SetReadState(domainmail.ReadStateRead)
	if row.preview != "" {
		if prev, ok := domainmail.PreviewFromUntrusted(row.preview); ok {
			patch.SetPreview(domainshared.Some(prev))
		}
	}
	return domainmail.NewUpsertChange(applicationtest.MessageID(row.id), patch)
}

func seedSearchRows(t *testing.T, env *mailTestEnv, folderName string, rows ...searchRow) domainmail.FolderReference {
	t.Helper()
	ctx := context.Background()
	ref := seedFolder(t, env, folderName)
	state, err := env.cache.EnsureFolderSyncState(ctx, ref, searchCutoff)
	if err != nil {
		t.Fatalf("EnsureFolderSyncState failed: %v", err)
	}
	changes := make([]domainmail.DeltaChange, 0, len(rows))
	for _, row := range rows {
		changes = append(changes, searchUpsert(t, row))
	}
	commitPage(t, env, ref, state, changes, searchCutoff.Add(time.Hour))
	return ref
}

func searchIDs(t *testing.T, env *mailTestEnv, folder domainmail.FolderReference, text string, limit int) []string {
	t.Helper()
	q := applicationtest.Must(domainmail.ParseSearchQuery(text))
	messages, err := env.cache.SearchMessages(context.Background(), folder, q, limit)
	if err != nil {
		t.Fatalf("SearchMessages(%q) failed: %v", text, err)
	}
	ids := make([]string, 0, len(messages))
	for _, m := range messages {
		ids = append(ids, strings.TrimPrefix(m.ID().Value(), "message-"))
	}
	return ids
}

func TestSearchMessagesMatchesEveryCachedTextField(t *testing.T) {
	t.Parallel()
	env := newMailTestEnv(t)
	inbox := seedSearchRows(t, env, "inbox",
		searchRow{id: "subject", subject: "Quarterly report", age: 1 * time.Hour},
		searchRow{id: "from-name", subject: "x", from: "Grace Hopper", fromAddr: "grace@example.test", age: 2 * time.Hour},
		searchRow{id: "from-addr", subject: "x", from: "Someone", fromAddr: "zed.person@example.test", age: 3 * time.Hour},
		searchRow{id: "sender", subject: "x", sender: "delegate.assistant@example.test", age: 4 * time.Hour},
		searchRow{id: "preview", subject: "x", preview: "Please review the Budget figures", age: 5 * time.Hour},
		searchRow{id: "none", subject: "Lunch", age: 6 * time.Hour},
	)
	for text, want := range map[string]string{
		"quarterly":   "subject",
		"HOPPER":      "from-name",
		"zed.person":  "from-addr",
		"DELEGATE.as": "sender",
		"budget fig":  "preview",
	} {
		if got := strings.Join(searchIDs(t, env, inbox, text, 50), ","); got != want {
			t.Errorf("search %q = %q, want %q", text, got, want)
		}
	}
	if got := searchIDs(t, env, inbox, "no-such-text", 50); len(got) != 0 {
		t.Errorf("search with no match = %v, want none", got)
	}
}

func TestSearchMessagesTreatsWildcardsAndSQLAsLiteralText(t *testing.T) {
	t.Parallel()
	env := newMailTestEnv(t)
	inbox := seedSearchRows(t, env, "inbox",
		searchRow{id: "percent", subject: "Save 100% today", age: 1 * time.Hour},
		searchRow{id: "digits", subject: "Save 1000 today", age: 2 * time.Hour},
		searchRow{id: "underscore", subject: "file a_b.txt", age: 3 * time.Hour},
		searchRow{id: "letter", subject: "file axb.txt", age: 4 * time.Hour},
		searchRow{id: "backslash", subject: `path c:\temp\x`, age: 5 * time.Hour},
		searchRow{id: "slash", subject: `path c:/temp/x`, age: 6 * time.Hour},
		searchRow{id: "quote", subject: `say "hi" 'there'`, age: 7 * time.Hour},
		searchRow{id: "unicode", subject: "Größe und 日本語 café", age: 8 * time.Hour},
	)
	cases := map[string]string{
		"100%":               "percent",
		"%":                  "percent",
		"a_b":                "underscore",
		"_":                  "underscore",
		`c:\temp`:            "backslash",
		`\`:                  "backslash",
		`"hi" 'there'`:       "quote",
		`x' OR '1'='1`:       "",
		`'; DROP TABLE x;--`: "",
		"Größe":              "unicode",
		"日本語":                "unicode",
		"café":               "unicode",
	}
	for text, want := range cases {
		if got := strings.Join(searchIDs(t, env, inbox, text, 50), ","); got != want {
			t.Errorf("search %q = %q, want %q", text, got, want)
		}
	}
	if got := searchIDs(t, env, inbox, "report", 50); len(got) != 0 {
		t.Errorf("the table was damaged by hostile text: report -> %v", got)
	}
}

func TestSearchMessagesIsScopedToTheFolderNewestFirstAndLimited(t *testing.T) {
	t.Parallel()
	env := newMailTestEnv(t)
	ctx := context.Background()
	inbox := seedSearchRows(t, env, "inbox",
		searchRow{id: "a", subject: "Report one", age: 1 * time.Hour},
		searchRow{id: "b", subject: "Report two", age: 3 * time.Hour},
		searchRow{id: "c", subject: "Report three", age: 2 * time.Hour},
		searchRow{id: "d", subject: "Report four", age: 4 * time.Hour},
	)
	// A second folder in the same account holds a match that must not appear.
	archive := applicationtest.FolderRef(env.accountID, "archive")
	if err := env.cache.ReplaceFolders(ctx, env.accountID, []domainmail.Folder{
		applicationtest.Folder(inbox, domainshared.None[domainmail.FolderKind]()),
		applicationtest.Folder(archive, domainshared.None[domainmail.FolderKind]()),
	}); err != nil {
		t.Fatalf("ReplaceFolders failed: %v", err)
	}
	state, err := env.cache.EnsureFolderSyncState(ctx, archive, searchCutoff)
	if err != nil {
		t.Fatalf("EnsureFolderSyncState failed: %v", err)
	}
	commitPage(t, env, archive, state, []domainmail.DeltaChange{searchUpsert(t, searchRow{id: "z", subject: "Report archived", age: 9 * time.Hour})}, searchCutoff.Add(time.Hour))

	if got, want := strings.Join(searchIDs(t, env, inbox, "report", 50), ","), "d,b,c,a"; got != want {
		t.Fatalf("inbox search = %q, want %q (newest first, this folder only)", got, want)
	}
	if got, want := strings.Join(searchIDs(t, env, inbox, "report", 2), ","), "d,b"; got != want {
		t.Fatalf("limited search = %q, want the two newest %q", got, want)
	}
	if got := strings.Join(searchIDs(t, env, archive, "report", 50), ","); got != "z" {
		t.Fatalf("archive search = %q, want only its own message", got)
	}
}

func TestSearchMessagesRejectsForeignUnknownAndInvalidRequests(t *testing.T) {
	t.Parallel()
	env := newMailTestEnv(t)
	ctx := context.Background()
	inbox := seedSearchRows(t, env, "inbox", searchRow{id: "a", subject: "Report", age: time.Hour})
	q := applicationtest.Must(domainmail.ParseSearchQuery("report"))

	foreign := applicationtest.FolderRef(env.otherID, "inbox")
	if _, err := env.cache.SearchMessages(ctx, foreign, q, 10); !errors.Is(err, appshared.ErrCacheAccountMismatch) {
		t.Errorf("foreign folder error = %v, want ErrCacheAccountMismatch", err)
	}
	unknown := applicationtest.FolderRef(env.accountID, "never-synced")
	if _, err := env.cache.SearchMessages(ctx, unknown, q, 10); !errors.Is(err, appshared.ErrCacheInvalidData) {
		t.Errorf("unknown folder error = %v, want ErrCacheInvalidData", err)
	}
	for _, limit := range []int{0, -1} {
		if _, err := env.cache.SearchMessages(ctx, inbox, q, limit); !errors.Is(err, appshared.ErrCacheInvalidData) {
			t.Errorf("limit %d error = %v, want ErrCacheInvalidData", limit, err)
		}
	}
	var zero domainmail.SearchQuery
	if _, err := env.cache.SearchMessages(ctx, inbox, zero, 10); !errors.Is(err, appshared.ErrCacheInvalidData) {
		t.Errorf("zero query error = %v, want ErrCacheInvalidData", err)
	}
}

func TestSearchMessagesHonoursCancellationAndNeverEchoesTheQuery(t *testing.T) {
	t.Parallel()
	env := newMailTestEnv(t)
	inbox := seedSearchRows(t, env, "inbox", searchRow{id: "a", subject: "Report", age: time.Hour})
	q := applicationtest.Must(domainmail.ParseSearchQuery("canary-sql-text"))

	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	if _, err := env.cache.SearchMessages(ctx, inbox, q, 10); err == nil {
		t.Error("SearchMessages(cancelled) succeeded")
	} else if strings.Contains(err.Error(), "canary-sql-text") {
		t.Errorf("error %q carries the query", err)
	}

	if err := env.accountDB.Close(); err != nil {
		t.Fatalf("Close failed: %v", err)
	}
	_, err := env.cache.SearchMessages(context.Background(), inbox, q, 10)
	if !errors.Is(err, appshared.ErrCacheUnavailable) {
		t.Fatalf("closed handle error = %v, want ErrCacheUnavailable", err)
	}
	if strings.Contains(fmt.Sprintf("%v %+v %#v", err, err, err), "canary-sql-text") {
		t.Fatalf("error %q carries the query", err)
	}
}

// TestSearchMessagesChangesNothingInTheCache is the persistence half of the
// #670 isolation guard: a search is a read, so rows, bodies and the folder
// checkpoint are identical afterwards.
func TestSearchMessagesChangesNothingInTheCache(t *testing.T) {
	t.Parallel()
	env := newMailTestEnv(t)
	ctx := context.Background()
	inbox := seedSearchRows(t, env, "inbox",
		searchRow{id: "a", subject: "Report one", age: time.Hour},
		searchRow{id: "b", subject: "Report two", age: 2 * time.Hour},
	)
	body := domainmail.NewMessageBody(domainmail.BodyTypeText, "synthetic body")
	if err := env.cache.StoreMessageBody(ctx, inbox, applicationtest.MessageID("a"), body); err != nil {
		t.Fatalf("StoreMessageBody failed: %v", err)
	}
	snapshot := func() map[string][][]any { return dumpEveryTable(t, env) }
	before := snapshot()

	for _, text := range []string{"report", "nothing-matches", "%", `\`} {
		searchIDs(t, env, inbox, text, 50)
	}

	after := snapshot()
	if len(before["mail_messages"]) != 2 {
		t.Fatalf("the dump holds %d message rows, want the 2 seeded", len(before["mail_messages"]))
	}
	for table, rows := range before {
		if !reflect.DeepEqual(rows, after[table]) {
			t.Errorf("search changed table %s:\nbefore %v\nafter  %v", table, rows, after[table])
		}
	}
	if len(before) != len(after) {
		t.Errorf("search changed the set of tables: %d -> %d", len(before), len(after))
	}
}

// dumpEveryTable reads every column of every row of every table as stored, so
// a comparison does not depend on any redacted formatting.
func dumpEveryTable(t *testing.T, env *mailTestEnv) map[string][][]any {
	t.Helper()
	ctx := context.Background()
	db := env.accountDB.DB()
	names, err := db.QueryContext(ctx, `SELECT name FROM sqlite_master WHERE type = 'table' AND name NOT LIKE 'sqlite_%' ORDER BY name`)
	if err != nil {
		t.Fatalf("list tables: %v", err)
	}
	var tables []string
	for names.Next() {
		var name string
		if err := names.Scan(&name); err != nil {
			t.Fatalf("scan table name: %v", err)
		}
		tables = append(tables, name)
	}
	if err := names.Err(); err != nil {
		t.Fatalf("iterate table names: %v", err)
	}
	_ = names.Close()

	dump := make(map[string][][]any, len(tables))
	for _, table := range tables {
		rows, err := db.QueryContext(ctx, "SELECT * FROM "+table)
		if err != nil {
			t.Fatalf("dump %s: %v", table, err)
		}
		columns, err := rows.Columns()
		if err != nil {
			t.Fatalf("columns of %s: %v", table, err)
		}
		table := table
		dump[table] = [][]any{}
		for rows.Next() {
			values := make([]any, len(columns))
			targets := make([]any, len(columns))
			for i := range values {
				targets[i] = &values[i]
			}
			if err := rows.Scan(targets...); err != nil {
				t.Fatalf("scan %s: %v", table, err)
			}
			for i, v := range values {
				if raw, ok := v.([]byte); ok {
					values[i] = string(raw)
				}
			}
			dump[table] = append(dump[table], values)
		}
		if err := rows.Err(); err != nil {
			t.Fatalf("iterate %s: %v", table, err)
		}
		_ = rows.Close()
	}
	return dump
}

func TestSearchMessagesFoldsUnicodeCase(t *testing.T) {
	t.Parallel()
	env := newMailTestEnv(t)
	inbox := seedSearchRows(t, env, "inbox",
		searchRow{id: "cafe", subject: "Treffen im café", age: 1 * time.Hour},
		searchRow{id: "umlaut", subject: "Über Größe", age: 2 * time.Hour},
		searchRow{id: "strasse", subject: "Hauptstraße 5", age: 3 * time.Hour},
		searchRow{id: "from", subject: "x", from: "Jörg Müller", fromAddr: "joerg@example.test", age: 4 * time.Hour},
		searchRow{id: "preview", subject: "x", preview: "Grüße aus Köln", age: 5 * time.Hour},
		searchRow{id: "plain", subject: "cafe without accent", age: 6 * time.Hour},
		searchRow{id: "caps", subject: "x", from: "Özgür Çelik", fromAddr: "oc@example.test", age: 7 * time.Hour},
		searchRow{id: "sender-name", subject: "x", sender: "deputy@example.test", senderName: "Ångström Ünal", age: 8 * time.Hour},
	)
	cases := map[string]string{
		"CAFÉ":         "cafe",
		"café":         "cafe",
		"GRÖSSE":       "umlaut",
		"ÜBER":         "umlaut",
		"STRASSE":      "strasse",
		"hauptstrasse": "strasse",
		"HAUPTSTRAßE":  "strasse",
		"MÜLLER":       "from",
		"JÖRG":         "from",
		"GRÜSSE":       "preview",
		"köln":         "preview",
		"CAFE":         "plain",
		"özgür çelik":  "caps",
		"ÇELIK":        "caps",
		"ÅNGSTRÖM":     "sender-name",
		"ünal":         "sender-name",
	}
	for text, want := range cases {
		if got := strings.Join(searchIDs(t, env, inbox, text, 50), ","); got != want {
			t.Errorf("search %q = %q, want %q", text, got, want)
		}
	}
}

func noSpaces(text string) string { return strings.ReplaceAll(text, " ", "") }

// Every searched column goes through the same LIKE ESCAPE, so a wildcard or the
// escape character typed in a query is literal text in each of them.
func TestSearchMessagesEscapesWildcardsInEveryField(t *testing.T) {
	t.Parallel()
	for _, field := range []string{"subject", "from-name", "from-address", "sender-name", "sender", "preview"} {
		for text, literal := range map[string]string{"50%": "50% off", "a_b": "a_b", `c:\t`: `c:\t`} {
			t.Run(field+"/"+text, func(t *testing.T) {
				t.Parallel()
				env := newMailTestEnv(t)
				hit := searchRow{id: "hit", age: time.Hour, subject: "x"}
				decoy := searchRow{id: "decoy", age: 2 * time.Hour, subject: "x"}
				var wild string
				switch text {
				case "50%":
					wild = "5000 off"
				case "a_b":
					wild = "axb"
				default:
					wild = `c:/t`
				}
				switch field {
				case "subject":
					hit.subject, decoy.subject = literal, wild
				case "from-name":
					hit.from, hit.fromAddr = literal, "h@example.test"
					decoy.from, decoy.fromAddr = wild, "d@example.test"
				case "from-address":
					hit.from, hit.fromAddr = "H", "h"+noSpaces(literal)+"@example.test"
					decoy.from, decoy.fromAddr = "D", "d"+noSpaces(wild)+"@example.test"
				case "sender-name":
					hit.sender, hit.senderName = "h@example.test", literal
					decoy.sender, decoy.senderName = "d@example.test", wild
				case "sender":
					hit.sender, decoy.sender = "h"+noSpaces(literal)+"@example.test", "d"+noSpaces(wild)+"@example.test"
				case "preview":
					hit.preview, decoy.preview = literal, wild
				}
				inbox := seedSearchRows(t, env, "inbox", hit, decoy)
				if got := strings.Join(searchIDs(t, env, inbox, text, 50), ","); got != "hit" {
					t.Errorf("search %q in %s = %q, want only the literal match", text, field, got)
				}
			})
		}
	}
}

// TestOpeningAServerSearchHitChangesNothingInTheCache is the #670 guard for
// slice (b): a search run through the workflow returns ids the cache has never
// seen, one of them is opened as plain text and as rich HTML, and every column
// of every table is identical afterwards, bodies and checkpoint included.
func TestOpeningAServerSearchHitChangesNothingInTheCache(t *testing.T) {
	t.Parallel()
	env := newMailTestEnv(t)
	ctx := context.Background()
	inbox := seedSearchRows(t, env, "inbox",
		searchRow{id: "a", subject: "Report one", age: time.Hour},
		searchRow{id: "b", subject: "Report two", age: 2 * time.Hour},
	)
	cachedBody := domainmail.NewMessageBody(domainmail.BodyTypeText, "synthetic cached body")
	if err := env.cache.StoreMessageBody(ctx, inbox, applicationtest.MessageID("a"), cachedBody); err != nil {
		t.Fatalf("StoreMessageBody failed: %v", err)
	}

	provider := applicationtest.NewMailProvider()
	provider.Capabilities = domainaccount.NewMailCapabilities(domainaccount.MailActionSearchServer)
	provider.Body = domainmail.NewMessageBody(domainmail.BodyTypeHTML, `<p>server body</p><script>x()</script>`)
	// One remote id of each provider's shape: a Graph immutable id and an EWS
	// ItemId, which is opaque base64 with padding and a separate ChangeKey that
	// the id never includes.
	var remoteHits []appmail.SearchHit
	for _, id := range []string{"remote-only", "AAMkAGI2synthetic+/id=="} {
		remote := searchUpsert(t, searchRow{id: id, subject: "Report from 2019", age: -9000 * time.Hour})
		patch, _ := remote.Upsert()
		message, _ := patch.CompleteMessage(inbox, remote.ID())
		remoteHits = append(remoteHits, appmail.SearchHit{Message: message, Folder: inbox})
	}
	provider.SearchFn = func(context.Context, domainmail.FolderReference, domainmail.SearchQuery, domainshared.Option[appmail.SearchCursor]) (appmail.SearchPage, error) {
		return appmail.SearchPage{Hits: remoteHits}, nil
	}
	workflow := appmail.NewMailWorkflow(env.accountID, provider, env.cache, appshared.NewReservationRegistry(), appshared.NewAccountRecovery())

	before := dumpEveryTable(t, env)
	query := applicationtest.Must(domainmail.ParseSearchQuery("report"))
	if _, err := workflow.SearchCached(ctx, inbox, query); err != nil {
		t.Fatalf("SearchCached failed: %v", err)
	}
	page, err := workflow.SearchServer(ctx, inbox, query, domainshared.None[appmail.SearchCursor]())
	if err != nil || len(page.Hits) != len(remoteHits) {
		t.Fatalf("SearchServer = %d hits, %v", len(page.Hits), err)
	}
	for _, hit := range page.Hits {
		if _, err := workflow.OpenSearchHit(ctx, hit); err != nil {
			t.Fatalf("OpenSearchHit failed: %v", err)
		}
		if _, err := workflow.LoadSearchHitHTML(ctx, hit); err != nil {
			t.Fatalf("LoadSearchHitHTML failed: %v", err)
		}
	}
	if want := 2 * len(remoteHits); provider.Count("FetchMessageBody") != want {
		t.Fatalf("the provider fetched %d bodies, want %d, one per open", provider.Count("FetchMessageBody"), want)
	}

	after := dumpEveryTable(t, env)
	if len(before["mail_messages"]) != 2 || len(before) != len(after) {
		t.Fatalf("dump holds %d message rows and %d -> %d tables, want 2 rows and the same tables", len(before["mail_messages"]), len(before), len(after))
	}
	for table, rows := range before {
		if !reflect.DeepEqual(rows, after[table]) {
			t.Errorf("opening a server hit changed table %s:\nbefore %v\nafter  %v", table, rows, after[table])
		}
	}
}
