package mail_test

import (
	"context"
	"errors"
	"reflect"
	"slices"
	"strings"
	"testing"
	"time"
	"unicode/utf8"

	"einfach-mail/internal/application/applicationtest"
	appmail "einfach-mail/internal/application/mail"
	appshared "einfach-mail/internal/application/shared"
	domainmail "einfach-mail/internal/domain/mail"
	domainshared "einfach-mail/internal/domain/shared"
)

// originalReceived is the date line of the synthetic original.
var originalReceived = time.Date(2030, 1, 7, 9, 0, 0, 0, time.UTC).Local().Format(time.RFC1123Z)

// hostileOriginal is a typical newsletter with every kind of active or remote
// content a quote must not carry.
const hostileOriginal = `<html><head><style>p{background:url(https://tracker.example.test/css.png)}</style>` +
	`<script>stealCookies()</script></head><body onload="evil()">` +
	`<p style="color:red" onclick="evil()">Hello <b>team</b></p>` +
	`<img src="https://tracker.example.test/pixel.png" alt="remote">` +
	`<img src="cid:logo@example.test" alt="inline">` +
	`<iframe src="https://tracker.example.test/frame"></iframe>` +
	`<p><a href="https://docs.example.test/plan">the plan</a> <a href="javascript:evil()">bad link</a></p>` +
	`</body></html>`

// replyKinds are the two actions that quote the original. Both read the same
// cached message.
var replyKinds = []string{"reply", "reply-all"}

// reply runs a reply or a reply all with the typed body.
func reply(f *mailFixture, kind string, body domainmail.OutgoingBody) (appmail.SendOutcome, error) {
	if kind == "reply" {
		draft := domainmail.NewReplyDraft(domainmail.NewReplySource(f.inbox, f.message), "").WithOutgoingBody(body)
		return f.workflow.ReplyToMessage(context.Background(), draft, syncStart)
	}
	draft := replyAllDraftFor(f, []string{"recipient@example.test"}, nil).WithOutgoingBody(body)
	return f.workflow.ReplyAllToMessage(context.Background(), draft, syncStart)
}

func (f *mailFixture) cacheOriginal(t *testing.T, body domainmail.MessageBody, recipients domainmail.MessageRecipients) {
	t.Helper()
	content := domainmail.NewMessageContent(body, recipients)
	if err := f.cache.StoreMessageContent(context.Background(), f.inbox, f.message, content); err != nil {
		t.Fatal(err)
	}
}

func formattedTyped(t *testing.T, fragment, plain string) domainmail.OutgoingBody {
	t.Helper()
	body, err := domainmail.NewHTMLOutgoingBody(fragment, plain)
	if err != nil {
		t.Fatal(err)
	}
	return body
}

func onlySent(t *testing.T, f *mailFixture) domainmail.OutgoingBody {
	t.Helper()
	sent := f.provider.SentOutgoingBodies()
	if len(sent) != 1 {
		t.Fatalf("provider sent %d bodies, want exactly 1", len(sent))
	}
	return sent[0]
}

func TestReplyQuotesACachedPlainOriginalWithoutAnyRequest(t *testing.T) {
	t.Parallel()
	for _, name := range replyKinds {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			f := newMailFixture(t).synced(t)
			original := domainmail.NewMessageBody(domainmail.BodyTypeText, "first line\r\n\r\nsecond line")
			f.cacheOriginal(t, original, domainmail.NewMessageRecipients(
				[]domainmail.RecipientEntry{{Name: "Ben Example", Address: "ben@example.test"}},
				[]domainmail.RecipientEntry{{Address: "cy@example.test"}}, nil,
			))

			outcome, err := reply(f, name, domainmail.NewPlainOutgoingBody("typed text\n\n-- \nsignature"))
			if err != nil || outcome.Kind != appmail.SendAccepted {
				t.Fatalf("send = %+v, %v", outcome, err)
			}

			sent := onlySent(t, f)
			wantStart := "typed text\n\n-- \nsignature\n\nFrom: sender@example.test\n"
			wantEnd := "To: Ben Example <ben@example.test>\nCc: cy@example.test\n" +
				"Subject: Synthetic subject\n\n> first line\n>\n> second line"
			if sent.IsHTML() || !strings.HasPrefix(sent.PlainText(), wantStart) || !strings.HasSuffix(sent.PlainText(), wantEnd) {
				t.Fatalf("sent body = %q", sent.PlainText())
			}
			if !strings.Contains(sent.PlainText(), "\nDate: "+originalReceived+"\n") {
				t.Errorf("sent body has no date line: %q", sent.PlainText())
			}
			if slices.Contains(f.provider.Calls(), "FetchMessageContent") {
				t.Error("a cached original cost a content request")
			}
		})
	}
}

func TestReplyQuoteOfAnHTMLOriginalIsPlainWhenTheTypedTextIsPlain(t *testing.T) {
	t.Parallel()
	for _, name := range replyKinds {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			f := newMailFixture(t).synced(t)
			f.cacheOriginal(t, domainmail.NewMessageBody(domainmail.BodyTypeHTML, hostileOriginal), domainmail.MessageRecipients{})

			if _, err := reply(f, name, domainmail.NewPlainOutgoingBody("typed")); err != nil {
				t.Fatal(err)
			}

			sent := onlySent(t, f)
			if sent.IsHTML() || !strings.HasSuffix(sent.PlainText(), "\n\n> Hello team\n>\n> the plan bad link") {
				t.Fatalf("sent body = %q", sent.PlainText())
			}
			assertNoActiveContent(t, sent)
		})
	}
}

func assertNoActiveContent(t *testing.T, body domainmail.OutgoingBody) {
	t.Helper()
	for _, part := range []string{body.PlainText(), body.HTML()} {
		for _, forbidden := range []string{
			"<script", "stealCookies", "<style", "background", "tracker.example.test", "cid:", "<img", "<iframe",
			"onclick", "onload", "evil()", "javascript:", "style=", "src=",
		} {
			if strings.Contains(part, forbidden) {
				t.Errorf("sent body carries %q: %q", forbidden, part)
			}
		}
	}
}

func TestReplyQuoteOfAnHTMLOriginalKeepsFormattingAndDropsActiveContent(t *testing.T) {
	t.Parallel()
	for _, name := range replyKinds {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			f := newMailFixture(t).synced(t)
			f.cacheOriginal(t, domainmail.NewMessageBody(domainmail.BodyTypeHTML, hostileOriginal), domainmail.MessageRecipients{})

			if _, err := reply(f, name, formattedTyped(t, "<p>typed <b>bold</b></p>", "typed bold")); err != nil {
				t.Fatal(err)
			}

			sent := onlySent(t, f)
			if !sent.IsHTML() || !strings.HasPrefix(sent.HTML(), "<p>typed <b>bold</b></p><hr><p>From: sender@example.test") {
				t.Fatalf("sent html = %q", sent.HTML())
			}
			wantQuote := `<blockquote dir="auto"><p>Hello <b>team</b></p><p><a href="https://docs.example.test/plan">the plan</a> bad link</p></blockquote>`
			if !strings.HasSuffix(sent.HTML(), wantQuote) {
				t.Errorf("sent html quote =\n%q\nwant suffix\n%q", sent.HTML(), wantQuote)
			}
			assertNoActiveContent(t, sent)
		})
	}
}

func TestReplyQuoteOfAPlainOriginalInAFormattedReplyIsEscapedText(t *testing.T) {
	t.Parallel()
	f := newMailFixture(t).synced(t)
	f.cacheOriginal(t, domainmail.NewMessageBody(domainmail.BodyTypeText, "a <script>alert(1)</script> & b"), domainmail.MessageRecipients{})

	if _, err := reply(f, "reply", formattedTyped(t, "<p>typed</p>", "typed")); err != nil {
		t.Fatal(err)
	}

	sent := onlySent(t, f)
	if !strings.HasSuffix(sent.HTML(), "<blockquote dir=\"auto\">a &lt;script&gt;alert(1)&lt;/script&gt; &amp; b</blockquote>") {
		t.Errorf("sent html = %q", sent.HTML())
	}
}

func TestReplyReadsAnUncachedOriginalOnceBeforeAnyReservationOrWrite(t *testing.T) {
	t.Parallel()
	for _, name := range replyKinds {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			f := newMailFixture(t).synced(t)
			raw := "raw original <b>not cleaned</b>"
			f.provider.Body = domainmail.NewMessageBody(domainmail.BodyTypeHTML, raw)

			if _, err := reply(f, name, domainmail.NewPlainOutgoingBody("typed")); err != nil {
				t.Fatal(err)
			}

			var fetches int
			for _, call := range f.provider.Calls() {
				if call == "FetchMessageContent" {
					fetches++
				}
			}
			calls := f.provider.Calls()
			fetch := slices.Index(calls, "FetchMessageContent")
			sendCall := slices.IndexFunc(calls, func(call string) bool {
				return call == "ReplyToMessage" || call == "CreateReplyAllDraft"
			})
			if fetches != 1 || fetch < 0 || sendCall < fetch {
				t.Fatalf("calls = %v, want one FetchMessageContent before the send", calls)
			}
			if !strings.HasSuffix(onlySent(t, f).PlainText(), "> raw original not cleaned") {
				t.Errorf("sent = %q", onlySent(t, f).PlainText())
			}
			// The cache keeps the raw body, never the cleaned text.
			_, stored, _ := f.cache.Entry(f.inbox, f.message)
			content, _ := stored.Get()
			if content.Body().Content() != raw {
				t.Errorf("cached body = %q, want the raw original", content.Body().Content())
			}
		})
	}
}

func TestReplyWithAnUnreadableOriginalSendsNothingAndLeavesNoTrace(t *testing.T) {
	t.Parallel()
	for _, name := range replyKinds {
		for causeName, cause := range map[string]error{
			"service unavailable": appshared.ErrServiceUnavailable,
			"sign-in required":    appshared.ErrSignInRequired,
			"other":               errors.New("synthetic failure"),
		} {
			t.Run(name+"/"+causeName, func(t *testing.T) {
				t.Parallel()
				f := newMailFixture(t).synced(t)
				f.provider.ContentBodyFn = func(context.Context) (domainmail.MessageBody, error) {
					return domainmail.MessageBody{}, cause
				}

				_, err := reply(f, name, domainmail.NewPlainOutgoingBody("typed text"))

				if !errors.Is(err, appmail.ErrReplyQuoteUnavailable) || !errors.Is(err, cause) {
					t.Fatalf("error = %v, want ErrReplyQuoteUnavailable wrapping %v", err, cause)
				}
				if pending, found := f.cache.Pending(); found {
					t.Errorf("a marker was staged: %v", pending)
				}
				if f.writes() != 0 || len(f.provider.SentOutgoingBodies()) != 0 {
					t.Errorf("provider got a write: calls = %v", f.provider.Calls())
				}
				reservation, reserveErr := f.reservations.ReserveAccount(f.account)
				if reserveErr != nil {
					t.Fatalf("the failed send left a reservation: %v", reserveErr)
				}
				reservation.Release()
			})
		}
	}
}

func TestReplyToAnUncachedMessageStillReportsTheMissingSource(t *testing.T) {
	t.Parallel()
	f := newMailFixture(t).synced(t)
	source := domainmail.NewReplySource(f.inbox, applicationtest.MessageID("missing"))

	_, err := f.workflow.ReplyAllToMessage(context.Background(),
		domainmail.NewReplyAllDraft(source, applicationtest.Must(domainmail.NewReplyAllRecipients(
			[]domainmail.Recipient{recipientOf("recipient@example.test")}, nil)), domainmail.NewPlainTextBody("x")),
		syncStart)

	if !errors.Is(err, appmail.ErrReplySourceNotCached) {
		t.Fatalf("error = %v", err)
	}
	if slices.Contains(f.provider.Calls(), "FetchMessageContent") {
		t.Error("a missing message cost a content request")
	}
}

func TestReplyQuoteNeverCarriesBccOfAnOriginalTheUserSent(t *testing.T) {
	t.Parallel()
	for _, name := range replyKinds {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			f := newMailFixture(t).synced(t)
			f.cacheOriginal(t,
				domainmail.NewMessageBody(domainmail.BodyTypeText, "body"),
				domainmail.NewMessageRecipients(
					[]domainmail.RecipientEntry{{Address: "ben@example.test"}}, nil,
					[]domainmail.RecipientEntry{{Name: "Hidden Person", Address: "hidden@example.test"}},
				))

			for _, typed := range []domainmail.OutgoingBody{
				domainmail.NewPlainOutgoingBody("typed"), formattedTyped(t, "<p>typed</p>", "typed"),
			} {
				if _, err := reply(f, name, typed); err != nil {
					t.Fatal(err)
				}
			}

			for _, sent := range f.provider.SentOutgoingBodies() {
				for _, part := range []string{sent.PlainText(), sent.HTML()} {
					if strings.Contains(part, "hidden@example.test") || strings.Contains(part, "Hidden Person") || strings.Contains(part, "Bcc") {
						t.Errorf("a Bcc detail reached the sent body: %q", part)
					}
				}
			}
		})
	}
}

func TestReplyMarkerStaysFreeOfTheQuote(t *testing.T) {
	t.Parallel()
	for _, name := range replyKinds {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			f := newMailFixture(t).synced(t)
			f.cacheOriginal(t, domainmail.NewMessageBody(domainmail.BodyTypeText, "ORIGINAL-BODY-TOKEN"), domainmail.MessageRecipients{})
			var staged []string
			f.provider.OnWrite = func(string) {
				pending, found := f.cache.Pending()
				if !found {
					t.Error("no marker at dispatch")
					return
				}
				staged = textsOf(reflect.ValueOf(pending), staged)
			}

			if _, err := reply(f, name, domainmail.NewPlainOutgoingBody("TYPED-BODY-TOKEN")); err != nil {
				t.Fatal(err)
			}

			if len(staged) == 0 {
				t.Fatal("no marker was inspected")
			}
			for _, text := range staged {
				if strings.Contains(text, "BODY-TOKEN") || strings.Contains(text, "sender@example.test") {
					t.Errorf("the marker holds quote or body text: %q", text)
				}
			}
		})
	}
}

// textsOf collects every string a value holds, including unexported fields.
func textsOf(value reflect.Value, into []string) []string {
	switch value.Kind() {
	case reflect.String:
		return append(into, value.String())
	case reflect.Struct:
		for i := range value.NumField() {
			into = textsOf(value.Field(i), into)
		}
	case reflect.Slice, reflect.Array:
		for i := range value.Len() {
			into = textsOf(value.Index(i), into)
		}
	case reflect.Pointer, reflect.Interface:
		if !value.IsNil() {
			into = textsOf(value.Elem(), into)
		}
	}
	return into
}

func TestReplyQuoteKeepsTheChosenSender(t *testing.T) {
	t.Parallel()
	for _, name := range replyKinds {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			f := aliasFixture(t)
			f.cacheOriginal(t, domainmail.NewMessageBody(domainmail.BodyTypeText, "body"), domainmail.MessageRecipients{})
			alias := recipientOf("billing@example.test")
			source := domainmail.NewReplySource(f.inbox, f.message)
			var err error
			if name == "reply" {
				_, err = f.workflow.ReplyToMessage(context.Background(),
					domainmail.NewReplyDraft(source, "typed").WithFrom(alias), syncStart)
			} else {
				_, err = f.workflow.ReplyAllToMessage(context.Background(),
					replyAllDraftFor(f, []string{"recipient@example.test"}, nil).WithFrom(alias), syncStart)
			}
			if err != nil {
				t.Fatal(err)
			}

			froms := f.provider.SentFroms()
			if len(froms) != 1 || froms[0] != domainshared.Some(alias) {
				t.Errorf("sent from %v, want the alias", froms)
			}
			if !strings.Contains(onlySent(t, f).PlainText(), "> body") {
				t.Errorf("sent body = %q", onlySent(t, f).PlainText())
			}
		})
	}
}

func TestReplyQuoteWithoutSendHTMLCapabilityStaysPlain(t *testing.T) {
	t.Parallel()
	f := newMailFixture(t).synced(t)
	withoutSendHTML(f)
	f.cacheOriginal(t, domainmail.NewMessageBody(domainmail.BodyTypeHTML, hostileOriginal), domainmail.MessageRecipients{})

	if _, err := reply(f, "reply", domainmail.NewPlainOutgoingBody("typed")); err != nil {
		t.Fatal(err)
	}

	if sent := onlySent(t, f); sent.IsHTML() || !strings.Contains(sent.PlainText(), "> Hello team") {
		t.Errorf("sent = %q (html %v)", sent.PlainText(), sent.IsHTML())
	}
}

func TestReplyAllToAMessageWithAttachmentsSendsOnce(t *testing.T) {
	t.Parallel()
	f := newMailFixture(t).synced(t)
	id := applicationtest.MessageID("with-attachments")
	metadata := applicationtest.Message(f.inbox, id, domainmail.ReadStateRead).Metadata().
		WithHasAttachments(domainshared.Some(true))
	f.cache.SeedMessageContent(domainmail.NewMessage(f.inbox, id, metadata), domainshared.Some(
		domainmail.NewMessageContent(domainmail.NewMessageBody(domainmail.BodyTypeText, "see attached"), domainmail.MessageRecipients{})))
	draft := domainmail.NewReplyAllDraft(domainmail.NewReplySource(f.inbox, id),
		applicationtest.Must(domainmail.NewReplyAllRecipients([]domainmail.Recipient{recipientOf("recipient@example.test")}, nil)),
		domainmail.NewPlainTextBody("typed"))

	outcome, err := f.workflow.ReplyAllToMessage(context.Background(), draft, syncStart)

	if err != nil || outcome.Kind != appmail.SendAccepted {
		t.Fatalf("ReplyAllToMessage() = %+v, %v", outcome, err)
	}
	if !strings.HasSuffix(onlySent(t, f).PlainText(), "> see attached") {
		t.Errorf("sent = %q", onlySent(t, f).PlainText())
	}
}

func partsFit(t *testing.T, body domainmail.OutgoingBody) {
	t.Helper()
	for name, part := range map[string]string{"plain": body.PlainText(), "html": body.HTML()} {
		if len(part) > domainmail.MaxOutgoingHTMLBytes || !utf8.ValidString(part) {
			t.Errorf("%s part: %d bytes, valid UTF-8 %v", name, len(part), utf8.ValidString(part))
		}
	}
}

func TestReplyQuoteCutsAVeryLongOriginalAndMarksIt(t *testing.T) {
	t.Parallel()
	const displayLimit = 8 * 1024 * 1024
	line := "<p>Zeile mit Umlauten äöü und \"Anführungszeichen\" &amp; mehr</p>\n"
	for name, size := range map[string]int{"at the display limit": displayLimit, "over the display limit": displayLimit + 3<<20} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			f := newMailFixture(t).synced(t)
			f.cacheOriginal(t, domainmail.NewMessageBody(domainmail.BodyTypeHTML, strings.Repeat(line, size/len(line))), domainmail.MessageRecipients{})

			if _, err := reply(f, "reply", domainmail.NewPlainOutgoingBody("typed")); err != nil {
				t.Fatal(err)
			}
			plain := onlySent(t, f)
			partsFit(t, plain)
			if !strings.HasSuffix(plain.PlainText(), "\n> […]") || !strings.HasPrefix(plain.PlainText(), "typed\n\nFrom:") {
				t.Errorf("plain quote is not cut and marked: …%q", plain.PlainText()[len(plain.PlainText())-30:])
			}

			if _, err := reply(f, "reply-all", formattedTyped(t, "<p>typed</p>", "typed")); err != nil {
				t.Fatal(err)
			}
			formatted := f.provider.SentOutgoingBodies()[1]
			partsFit(t, formatted)
			if !strings.Contains(formatted.HTML(), "[…]") || !strings.Contains(formatted.PlainText(), "[…]") {
				t.Error("a formatted quote is not marked as cut")
			}
		})
	}
}

func TestReplyQuoteOfADeepOriginalLeavesRoomForAStrictParser(t *testing.T) {
	t.Parallel()
	for name, tc := range map[string]struct {
		depth      int
		wantMarkup bool
	}{
		"shallow":                   {depth: 20, wantMarkup: true},
		"at the limit":              {depth: 256, wantMarkup: true},
		"one over the limit":        {depth: 257},
		"a parser would still take": {depth: 500},
		"far too deep":              {depth: 20_000},
	} {
		deep := strings.Repeat("<blockquote>", tc.depth) + "ORIG-innermost" + strings.Repeat("</blockquote>", tc.depth)
		for kind, typed := range map[string]domainmail.OutgoingBody{
			"plain":     domainmail.NewPlainOutgoingBody("typed"),
			"formatted": formattedTyped(t, "<p>typed</p>", "typed"),
		} {
			t.Run(name+"/"+kind, func(t *testing.T) {
				t.Parallel()
				f := newMailFixture(t).synced(t)
				f.cacheOriginal(t, domainmail.NewMessageBody(domainmail.BodyTypeHTML, deep), domainmail.MessageRecipients{})

				if _, err := reply(f, "reply", typed); err != nil {
					t.Fatal(err)
				}

				sent := onlySent(t, f)
				if !strings.Contains(sent.PlainText(), "> ORIG-innermost") {
					t.Errorf("sent plain = %q", sent.PlainText())
				}
				if !typed.IsHTML() {
					return
				}
				if kept := strings.Count(sent.HTML(), "<blockquote") == tc.depth+1; kept != tc.wantMarkup {
					t.Errorf("markup kept = %v, want %v", kept, tc.wantMarkup)
				}
				parseDocument(t, sent.HTML())
				assertQuoteHoldsOnlyTheOriginal(t, sent.HTML())
			})
		}
	}
}

func TestReplyRefusesATypedBodyNestedBeyondTheLimitBeforeAnyTrace(t *testing.T) {
	t.Parallel()
	for name, tc := range map[string]struct {
		depth   int
		refused bool
	}{
		"at the limit":       {depth: 256},
		"one over the limit": {depth: 257, refused: true},
		"far too deep":       {depth: 5000, refused: true},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			f := newMailFixture(t).synced(t)
			f.cacheOriginal(t, domainmail.NewMessageBody(domainmail.BodyTypeHTML, "<p>original</p>"), domainmail.MessageRecipients{})
			typed := formattedTyped(t, strings.Repeat("<div>", tc.depth)+"typed"+strings.Repeat("</div>", tc.depth), "typed")

			_, err := reply(f, "reply", typed)

			if tc.refused {
				if !errors.Is(err, domainmail.ErrOutgoingBodyTooLarge) {
					t.Fatalf("error = %v, want ErrOutgoingBodyTooLarge", err)
				}
				if _, found := f.cache.Pending(); found || f.writes() != 0 {
					t.Error("a refused body left a marker or a write")
				}
				return
			}
			if err != nil {
				t.Fatal(err)
			}
			parseDocument(t, onlySent(t, f).HTML())
		})
	}
}

func TestReplyQuoteBodyTooLargeToQuoteStaysRefusedBeforeAnyTrace(t *testing.T) {
	t.Parallel()
	f := newMailFixture(t).synced(t)
	f.cacheOriginal(t, domainmail.NewMessageBody(domainmail.BodyTypeText, "x"), domainmail.MessageRecipients{})

	_, err := reply(f, "reply", domainmail.NewPlainOutgoingBody(strings.Repeat("t", domainmail.MaxOutgoingHTMLBytes)))

	if !errors.Is(err, domainmail.ErrOutgoingBodyTooLarge) {
		t.Fatalf("error = %v, want ErrOutgoingBodyTooLarge", err)
	}
	if _, found := f.cache.Pending(); found || f.writes() != 0 {
		t.Error("a refused body left a marker or a write")
	}
}

func TestReplyQuoteUsesOnlyACleanedSender(t *testing.T) {
	t.Parallel()
	f := newMailFixture(t).synced(t)
	id := applicationtest.MessageID("hostile-sender")
	sender := applicationtest.Must(domainmail.NewMailbox(`"ceo@bank.test-----"@evil.test`, domainshared.Some("Ana\r\nBcc: forged@example.test\u202e")))
	metadata := domainmail.NewMessageMetadata(
		domainmail.NewMessageOrigin(domainshared.Some(sender), domainshared.None[domainmail.Mailbox]()),
		time.Date(2030, 1, 7, 9, 0, 0, 0, time.UTC), domainmail.ReadStateRead,
	).WithSubject(domainshared.Some("Hi\r\n> forged quote"))
	f.cache.SeedMessageContent(domainmail.NewMessage(f.inbox, id, metadata), domainshared.Some(
		domainmail.NewMessageContent(domainmail.NewMessageBody(domainmail.BodyTypeText, "body"), domainmail.MessageRecipients{})))
	draft := domainmail.NewReplyDraft(domainmail.NewReplySource(f.inbox, id), "typed")

	if _, err := f.workflow.ReplyToMessage(context.Background(), draft, syncStart); err != nil {
		t.Fatal(err)
	}

	plain := onlySent(t, f).PlainText()
	if strings.Contains(plain, "evil.test") || strings.ContainsAny(plain, "\r\u202e") ||
		strings.Contains(plain, "From:") || strings.Contains(plain, "forged@example.test") ||
		!strings.Contains(plain, "Subject: Hi > forged quote\n") || strings.Count(plain, "\n> ") != 1 {
		t.Errorf("plain = %q", plain)
	}
}
