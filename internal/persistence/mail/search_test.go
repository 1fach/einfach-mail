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
	appshared "einfach-mail/internal/application/shared"
	domainmail "einfach-mail/internal/domain/mail"
	domainshared "einfach-mail/internal/domain/shared"
)

type searchRow struct {
	id       string
	subject  string
	from     string // "Name <address>" parts: display name then address
	fromAddr string
	sender   string
	preview  string
	age      time.Duration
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
		sender := applicationtest.Must(domainmail.NewMailbox(row.sender, domainshared.None[string]()))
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
	snapshot := func() (any, any, any) {
		state, found, err := env.cache.LoadFolderSyncState(ctx, inbox)
		if err != nil || !found {
			t.Fatalf("LoadFolderSyncState = %v, %v", found, err)
		}
		messages, err := env.cache.ListMessages(ctx, inbox)
		if err != nil {
			t.Fatalf("ListMessages failed: %v", err)
		}
		read, _, err := env.cache.ReadMessage(ctx, inbox, applicationtest.MessageID("a"))
		if err != nil {
			t.Fatalf("ReadMessage failed: %v", err)
		}
		return state, fmt.Sprintf("%d:%v", len(messages), messages), read.Body
	}
	s1, m1, b1 := snapshot()

	for _, text := range []string{"report", "nothing-matches", "%", `\`} {
		searchIDs(t, env, inbox, text, 50)
	}

	s2, m2, b2 := snapshot()
	if !reflect.DeepEqual(s1, s2) || m1 != m2 || !reflect.DeepEqual(b1, b2) {
		t.Fatalf("search changed the cache:\nstate %+v -> %+v\nrows %v -> %v\nbody %v -> %v", s1, s2, m1, m2, b1, b2)
	}
}
