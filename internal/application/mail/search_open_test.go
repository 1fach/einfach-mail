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
	domainmail "einfach-mail/internal/domain/mail"
	"einfach-mail/internal/domain/shared/redacttest"
)

const hostileHTML = `<p>Hello <b>synthetic</b></p><script>alert(1)</script>` +
	`<img src="https://tracker.example.test/p.gif"><iframe src="https://x.example.test"></iframe>` +
	`<a href="javascript:alert(1)">bad</a><a href="https://example.test/ok">ok</a>`

func uncachedHit(f *mailFixture, name string) appmail.SearchHit {
	return appmail.SearchHit{Message: searchMessage(f.inbox, name, "Old quarterly report", -9000*time.Hour), Folder: f.inbox}
}

// OpenSearchHit prepares a body the server holds with the policy OpenMessage
// uses, and keeps nothing: no body, no row, no reservation.
func TestOpenSearchHitFetchesOnceSanitizesAndStoresNothing(t *testing.T) {
	t.Parallel()
	f := newMailFixture(t).withServerSearch().synced(t)
	f.provider.Body = domainmail.NewMessageBody(domainmail.BodyTypeHTML, hostileHTML)
	hit := uncachedHit(f, "remote-only")
	before := f.cache.Calls()
	// A write that holds the folder must not be blocked by, or block, an open.
	held, err := f.reservations.ReserveFolders(f.inbox)
	if err != nil {
		t.Fatalf("ReserveFolders() = %v", err)
	}
	defer held.Release()

	opened, err := f.workflow.OpenSearchHit(context.Background(), hit)
	if err != nil {
		t.Fatalf("OpenSearchHit() error = %v", err)
	}
	if opened.LoadedFromCache() {
		t.Error("an uncached hit reports its body as loaded from the cache")
	}
	if opened.Message().ID() != hit.Message.ID() || opened.Message().Folder() != f.inbox {
		t.Errorf("opened message = %v, want the hit's message", opened.Message().ID())
	}
	sanitized, ok := opened.Body().HTML()
	if !ok || opened.Body().Kind() != appmail.DisplaySanitizedHTML {
		t.Fatalf("body kind = %v, want sanitized HTML", opened.Body().Kind())
	}
	for _, active := range []string{"<script", "alert(1)", "<img", "tracker.example.test", "<iframe", "javascript:"} {
		if strings.Contains(sanitized.HTML(), active) {
			t.Errorf("sanitized body still contains %q: %s", active, sanitized.HTML())
		}
	}
	if !strings.Contains(sanitized.HTML(), "synthetic") || !strings.Contains(sanitized.HTML(), "https://example.test/ok") {
		t.Errorf("sanitized body lost its safe content: %s", sanitized.HTML())
	}
	want := appmail.PrepareMessageBodyForDisplay(f.provider.Body)
	if wantHTML, _ := want.HTML(); wantHTML.HTML() != sanitized.HTML() || want.Kind() != opened.Body().Kind() {
		t.Error("OpenSearchHit used another display policy than OpenMessage")
	}

	fetches := 0
	for _, call := range f.provider.Calls() {
		if call == "FetchMessageBody" {
			fetches++
		}
	}
	if fetches != 1 {
		t.Errorf("the body was fetched %d times, want once", fetches)
	}
	if after := f.cache.Calls(); len(after) != len(before) {
		t.Errorf("OpenSearchHit called the cache: %v", after[len(before):])
	}
	if _, _, found := f.cache.Entry(f.inbox, hit.Message.ID()); found {
		t.Error("OpenSearchHit stored the message in the cache")
	}
	if f.writes() != 0 {
		t.Errorf("OpenSearchHit ran %d provider writes", f.writes())
	}
}

func TestOpenSearchHitShowsPlainTextAndOversizedBodiesLikeOpenMessage(t *testing.T) {
	t.Parallel()
	for name, body := range map[string]domainmail.MessageBody{
		"plain text": domainmail.NewMessageBody(domainmail.BodyTypeText, "<b>not markup</b>"),
		"oversized":  domainmail.NewMessageBody(domainmail.BodyTypeHTML, "<p>"+strings.Repeat("x", 3<<20)+"</p>"),
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			f := newMailFixture(t).withServerSearch().synced(t)
			f.provider.Body = body
			opened, err := f.workflow.OpenSearchHit(context.Background(), uncachedHit(f, "remote-only"))
			if err != nil {
				t.Fatalf("OpenSearchHit() error = %v", err)
			}
			if want := appmail.PrepareMessageBodyForDisplay(body); opened.Body().Kind() != want.Kind() {
				t.Fatalf("body kind = %v, want %v", opened.Body().Kind(), want.Kind())
			}
			if text, ok := opened.Body().PlainText(); ok && text != "<b>not markup</b>" {
				t.Fatalf("plain text = %q", text)
			}
		})
	}
}

func TestOpenSearchHitRejectsAHitOutsideTheAccountOrItsFolder(t *testing.T) {
	t.Parallel()
	f := newMailFixture(t).withServerSearch().synced(t)
	elsewhere := applicationtest.FolderRef(applicationtest.AccountID("elsewhere"), "inbox")
	for name, hit := range map[string]appmail.SearchHit{
		"foreign account": {Message: searchMessage(elsewhere, "x", "x", 0), Folder: elsewhere},
		"folder mismatch": {Message: searchMessage(f.custom, "x", "x", 0), Folder: f.inbox},
	} {
		if _, err := f.workflow.OpenSearchHit(context.Background(), hit); err == nil {
			t.Errorf("%s: OpenSearchHit() succeeded, want an error", name)
		}
	}
	if n := f.provider.Count("FetchMessageBody"); n != 0 {
		t.Fatalf("a rejected hit still fetched %d bodies", n)
	}
}

func TestOpenSearchHitReportsFetchFailuresAndCancellation(t *testing.T) {
	t.Parallel()
	f := newMailFixture(t).withServerSearch().synced(t)
	f.provider.FetchBodyFn = func(context.Context) (domainmail.MessageBody, error) {
		return domainmail.MessageBody{}, appshared.ErrServiceUnavailable
	}
	if _, err := f.workflow.OpenSearchHit(context.Background(), uncachedHit(f, "a")); !errors.Is(err, appshared.ErrServiceUnavailable) {
		t.Fatalf("OpenSearchHit() error = %v, want ErrServiceUnavailable", err)
	}

	started := make(chan struct{})
	f.provider.FetchBodyFn = func(ctx context.Context) (domainmail.MessageBody, error) {
		close(started)
		<-ctx.Done()
		return domainmail.MessageBody{}, ctx.Err()
	}
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan error, 1)
	go func() {
		_, err := f.workflow.OpenSearchHit(ctx, uncachedHit(f, "b"))
		done <- err
	}()
	select {
	case <-started:
	case <-time.After(2 * time.Second):
		t.Fatal("OpenSearchHit() never asked the provider for the body")
	}
	cancel()
	select {
	case err := <-done:
		if !errors.Is(err, context.Canceled) {
			t.Fatalf("OpenSearchHit() error = %v, want context.Canceled", err)
		}
	case <-time.After(2 * time.Second):
		t.Fatal("OpenSearchHit() ignored a cancelled context")
	}
	if _, _, found := f.cache.Entry(f.inbox, uncachedHit(f, "b").Message.ID()); found {
		t.Error("a failed open stored a row")
	}
}

// The opt-in HTML view of an uncached hit sanitizes on demand with the rich
// policy and stores nothing either.
func TestLoadSearchHitHTMLSanitizesWithTheRichPolicyAndStoresNothing(t *testing.T) {
	t.Parallel()
	f := newMailFixture(t).withServerSearch().synced(t)
	f.provider.Body = domainmail.NewMessageBody(domainmail.BodyTypeHTML, hostileHTML)
	before := f.cache.Calls()

	res, err := f.workflow.LoadSearchHitHTML(context.Background(), uncachedHit(f, "remote-only"))
	if err != nil {
		t.Fatalf("LoadSearchHitHTML() error = %v", err)
	}
	rich, ok := res.HTML()
	if !ok || res.Kind() != appmail.RichHTMLAvailable {
		t.Fatalf("kind = %v, want available", res.Kind())
	}
	for _, active := range []string{"<script", "alert(1)", "<img", "tracker.example.test", "<iframe", "javascript:"} {
		if strings.Contains(rich.Document(appmail.RichHTMLLight), active) {
			t.Errorf("the rich document still contains %q", active)
		}
	}
	if after := f.cache.Calls(); len(after) != len(before) {
		t.Errorf("LoadSearchHitHTML called the cache: %v", after[len(before):])
	}
}

// Nothing a hit carries may reach a log, an error or a formatted value: the
// canary sits in the subject and in the body.
func TestOpenSearchHitLeavesNoMessageTextInLogsErrorsOrFormatting(t *testing.T) {
	const canary = "canary-9c1d-message-text"
	var logs bytes.Buffer
	prevSlog, prevLog, prevFlags := slog.Default(), log.Writer(), log.Flags()
	slog.SetDefault(slog.New(slog.NewTextHandler(&logs, &slog.HandlerOptions{Level: slog.LevelDebug})))
	log.SetOutput(&logs)
	t.Cleanup(func() {
		slog.SetDefault(prevSlog)
		log.SetOutput(prevLog)
		log.SetFlags(prevFlags)
	})

	f := newMailFixture(t).withServerSearch().synced(t)
	f.provider.Body = domainmail.NewMessageBody(domainmail.BodyTypeHTML, "<p>"+canary+"</p>")
	hit := appmail.SearchHit{Message: searchMessage(f.inbox, "remote", canary, 0), Folder: f.inbox}
	var seen []string
	opened, err := f.workflow.OpenSearchHit(context.Background(), hit)
	if err != nil {
		t.Fatalf("OpenSearchHit() error = %v", err)
	}
	seen = append(seen, redacttest.Format(opened), redacttest.Format(opened.Body()), redacttest.Format(hit))
	rich, err := f.workflow.LoadSearchHitHTML(context.Background(), hit)
	if err != nil {
		t.Fatalf("LoadSearchHitHTML() error = %v", err)
	}
	seen = append(seen, redacttest.Format(rich))
	for _, failure := range []error{appshared.ErrServiceUnavailable, appshared.ErrInvalidResponse, context.Canceled} {
		f.provider.FetchBodyFn = func(context.Context) (domainmail.MessageBody, error) {
			return domainmail.MessageBody{}, failure
		}
		_, err = f.workflow.OpenSearchHit(context.Background(), hit)
		seen = append(seen, fmt.Sprintf("%v|%+v|%#v", err, err, err))
	}
	for _, text := range append(seen, logs.String()) {
		if strings.Contains(text, canary) {
			t.Fatalf("message text leaked: %q", text)
		}
	}
	if logs.Len() != 0 {
		t.Fatalf("opening a hit wrote to the logs: %q", logs.String())
	}
}
