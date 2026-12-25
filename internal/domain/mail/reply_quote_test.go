package mail_test

import (
	"errors"
	"fmt"
	"strings"
	"testing"
	"time"
	"unicode/utf8"

	"einfach-mail/internal/domain/mail"
	"einfach-mail/internal/domain/shared"
)

var quoteReceivedAt = time.Date(2026, time.December, 23, 9, 4, 5, 0, time.UTC)

func quoteMetadata(t *testing.T, name, address, subject string) mail.MessageMetadata {
	t.Helper()
	sender, err := mail.NewMailbox(address, shared.Some(name))
	if err != nil {
		t.Fatal(err)
	}
	origin := mail.NewMessageOrigin(shared.Some(sender), shared.None[mail.Mailbox]())
	return mail.NewMessageMetadata(origin, quoteReceivedAt, mail.ReadStateRead).WithSubject(shared.Some(subject))
}

func quoteRecipients(to, cc, bcc []mail.RecipientEntry) mail.MessageRecipients {
	return mail.NewMessageRecipients(to, cc, bcc)
}

func entry(name, address string) mail.RecipientEntry {
	return mail.RecipientEntry{Name: name, Address: address}
}

func syntheticQuote(t *testing.T, text, cleanedHTML string) mail.ReplyQuote {
	t.Helper()
	return mail.NewReplyQuote(
		quoteMetadata(t, "Ana Example", "ana@example.test", "Quarterly plan"),
		quoteRecipients(
			[]mail.RecipientEntry{entry("Ben Example", "ben@example.test")},
			[]mail.RecipientEntry{entry("", "cy@example.test")},
			nil,
		),
		text, cleanedHTML,
	)
}

func htmlTyped(t *testing.T, fragment, plain string) mail.OutgoingBody {
	t.Helper()
	body, err := mail.NewHTMLOutgoingBody(fragment, plain)
	if err != nil {
		t.Fatal(err)
	}
	return body
}

func compose(t *testing.T, quote mail.ReplyQuote, typed mail.OutgoingBody) mail.OutgoingBody {
	t.Helper()
	body, err := quote.Compose(typed)
	if err != nil {
		t.Fatalf("Compose() error = %v", err)
	}
	return body
}

func TestReplyQuotePlainPutsHeaderAndPrefixedBodyBelowTheTypedText(t *testing.T) {
	t.Parallel()
	quote := syntheticQuote(t, "first line\r\n\r\nsecond line\n> older reply", "")

	body := compose(t, quote, mail.NewPlainOutgoingBody("typed text\n\n-- \nsignature\n"))

	want := "typed text\n\n-- \nsignature\n\n" +
		"From: Ana Example <ana@example.test>\n" +
		"Date: " + quoteReceivedAt.Local().Format(time.RFC1123Z) + "\n" +
		"To: Ben Example <ben@example.test>\n" +
		"Cc: cy@example.test\n" +
		"Subject: Quarterly plan\n\n" +
		"> first line\n>\n> second line\n> > older reply"
	if body.IsHTML() || body.PlainText() != want {
		t.Fatalf("plain body = %q (html %v), want %q", body.PlainText(), body.IsHTML(), want)
	}
}

func TestReplyQuoteHTMLQuotesTheCleanedHTMLAfterTheTypedText(t *testing.T) {
	t.Parallel()
	quote := syntheticQuote(t, "hello\nworld", "<p>hello</p><p><b>world</b></p>")
	typed := htmlTyped(t, "<p>typed</p><p>-- <br>signature</p>", "typed\n\n-- \nsignature")

	body := compose(t, quote, typed)

	wantHTML := "<p>typed</p><p>-- <br>signature</p>" +
		"<hr><p>From: Ana Example &lt;ana@example.test&gt;" +
		"<br>Date: " + quoteReceivedAt.Local().Format(time.RFC1123Z) +
		"<br>To: Ben Example &lt;ben@example.test&gt;" +
		"<br>Cc: cy@example.test" +
		"<br>Subject: Quarterly plan</p>" +
		"<blockquote dir=\"auto\"><p>hello</p><p><b>world</b></p></blockquote>"
	if !body.IsHTML() || body.HTML() != wantHTML {
		t.Fatalf("html = %q, want %q", body.HTML(), wantHTML)
	}
	if !strings.HasPrefix(body.PlainText(), "typed\n\n-- \nsignature\n\nFrom: Ana Example") ||
		!strings.HasSuffix(body.PlainText(), "\n\n> hello\n> world") {
		t.Fatalf("plain companion = %q", body.PlainText())
	}
}

func TestReplyQuoteHTMLWithoutFormattedOriginalQuotesEscapedText(t *testing.T) {
	t.Parallel()
	quote := syntheticQuote(t, "a <script>alert(1)</script> & b\n\"quoted\"", "")

	body := compose(t, quote, htmlTyped(t, "<p>typed</p>", "typed"))

	want := "<blockquote dir=\"auto\">a &lt;script&gt;alert(1)&lt;/script&gt; &amp; b<br>&#34;quoted&#34;</blockquote>"
	if !strings.HasSuffix(body.HTML(), want) {
		t.Fatalf("html = %q, want suffix %q", body.HTML(), want)
	}
	if strings.Contains(body.HTML(), "<script") {
		t.Fatal("the original's markup reached the body unescaped")
	}
}

func TestReplyQuoteNeverCarriesBcc(t *testing.T) {
	t.Parallel()
	// The person's own sent message lists a Bcc recipient. It is known only
	// for mail the user sent or drafted.
	own := mail.NewReplyQuote(
		quoteMetadata(t, "Me", "me@example.test", "Sent by me"),
		quoteRecipients(
			[]mail.RecipientEntry{entry("Ben", "ben@example.test")},
			[]mail.RecipientEntry{entry("", "cy@example.test")},
			[]mail.RecipientEntry{entry("Hidden Person", "hidden@example.test")},
		),
		"body", "<p>body</p>",
	)
	for _, typed := range []mail.OutgoingBody{
		mail.NewPlainOutgoingBody("typed"),
		htmlTyped(t, "<p>typed</p>", "typed"),
	} {
		body := compose(t, own, typed)
		for _, part := range []string{body.PlainText(), body.HTML()} {
			for _, leaked := range []string{"hidden@example.test", "Hidden Person", "Bcc"} {
				if strings.Contains(part, leaked) {
					t.Errorf("quote carries Bcc detail %q: %q", leaked, part)
				}
			}
		}
	}
}

func TestReplyQuoteHostileHeaderValuesCannotForgeALineOrAQuote(t *testing.T) {
	t.Parallel()
	hostile := "Ana\r\nBcc: forged@example.test\n> forged quote\u2028To: forged@example.test\u202e"
	quote := mail.NewReplyQuote(
		quoteMetadata(t, hostile, "ana@example.test", hostile),
		quoteRecipients([]mail.RecipientEntry{entry(hostile, "ben@example.test")}, nil, nil),
		"body", "",
	)

	body := compose(t, quote, mail.NewPlainOutgoingBody("typed"))

	headerBlock, quoted, found := strings.Cut(body.PlainText(), "\n\n> ")
	if !found || quoted != "body" {
		t.Fatalf("plain = %q", body.PlainText())
	}
	_, headerBlock, _ = strings.Cut(headerBlock, "typed\n\n")
	lines := strings.Split(headerBlock, "\n")
	if len(lines) != 4 {
		t.Fatalf("header block has %d lines, want From, Date, To, Subject: %q", len(lines), lines)
	}
	for _, line := range lines {
		if strings.ContainsAny(line, "\u2028\u2029\u202e\r") {
			t.Errorf("header line holds a separator or bidirectional character: %q", line)
		}
	}
	if strings.Count(body.PlainText(), "\n> ") != 1 || strings.Contains(body.PlainText(), "\nBcc") {
		t.Errorf("a header value forged a line: %q", body.PlainText())
	}
	htmlBody := compose(t, quote, htmlTyped(t, "<p>typed</p>", "typed"))
	if got := strings.Count(htmlBody.HTML(), "<blockquote dir=\"auto\">"); got != 1 {
		t.Errorf("html has %d blockquotes, want 1", got)
	}
}

func TestReplyQuoteBodyLinesCannotEscapeTheQuote(t *testing.T) {
	t.Parallel()
	// Every kind of line break in the original must keep its quote prefix, and
	// a control character must not hide inside a line.
	quote := syntheticQuote(t, "one\rBcc: x\u2028Subject: y\u2029From: z\x00\x1b[31m\vend", "")

	body := compose(t, quote, mail.NewPlainOutgoingBody("typed"))

	_, quoted, _ := strings.Cut(body.PlainText(), "\n\n> ")
	for i, line := range strings.Split("> "+quoted, "\n") {
		if !strings.HasPrefix(line, "> ") {
			t.Errorf("quoted line %d lost its prefix: %q", i, line)
		}
	}
	if strings.ContainsAny(body.PlainText(), "\r\x00\x1b\v\u2028\u2029") {
		t.Errorf("a control or separator character reached the body: %q", body.PlainText())
	}
}

func TestReplyQuoteSenderIsCleanedLikeARecipient(t *testing.T) {
	t.Parallel()
	for _, tt := range []struct {
		name, display, address, want string
	}{
		{"hidden character in the address", "Ana", "an\u200ba@example.test", "From: Ana\n"},
		{"at sign in the local part", "Ana", `"ceo@bank.test-----"@evil.test`, "From: Ana\n"},
		{"look-alike at sign in the local part", "Ana", "\"ceo\uFF20bank.test\"@evil.test", "From: Ana\n"},
		{"not an address", "Ana", "/o=Org/cn=Recipients/cn=ana", "From: Ana\n"},
		{"bidirectional name", "A\u202ena", "ana@example.test", "From: A na <ana@example.test>\n"},
	} {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			quote := mail.NewReplyQuote(
				quoteMetadata(t, tt.display, tt.address, "s"), mail.MessageRecipients{}, "body", "",
			)
			body := compose(t, quote, mail.NewPlainOutgoingBody("typed"))
			if !strings.Contains(body.PlainText(), tt.want) {
				t.Errorf("plain = %q, want it to hold %q", body.PlainText(), tt.want)
			}
		})
	}
}

func TestReplyQuoteSenderWithNothingUsableHasNoFromLine(t *testing.T) {
	t.Parallel()
	quote := mail.NewReplyQuote(quoteMetadata(t, "\u200b", "/o=Org/cn=ana", "s"), mail.MessageRecipients{}, "body", "")

	body := compose(t, quote, mail.NewPlainOutgoingBody("typed"))

	if strings.Contains(body.PlainText(), "From:") {
		t.Errorf("plain = %q, want no From line", body.PlainText())
	}
}

func TestReplyQuoteKeepsRightToLeftText(t *testing.T) {
	t.Parallel()
	text := "مرحبا بالعالم\nשלום עולם"
	quote := mail.NewReplyQuote(
		quoteMetadata(t, "אנה", "ana@example.test", "موضوع"), mail.MessageRecipients{}, text, "",
	)

	body := compose(t, quote, mail.NewPlainOutgoingBody("typed"))

	for _, want := range []string{"> مرحبا بالعالم\n> שלום עולם", "From: אנה <ana@example.test>", "Subject: موضوع"} {
		if !strings.Contains(body.PlainText(), want) {
			t.Errorf("plain = %q, want it to hold %q", body.PlainText(), want)
		}
	}
}

func TestReplyQuoteWithoutBodyHasOnlyTheHeader(t *testing.T) {
	t.Parallel()
	quote := syntheticQuote(t, " \n\n ", "")

	plain := compose(t, quote, mail.NewPlainOutgoingBody("typed"))
	formatted := compose(t, quote, htmlTyped(t, "<p>typed</p>", "typed"))

	if strings.Contains(plain.PlainText(), "\n> ") || !strings.HasSuffix(plain.PlainText(), "Subject: Quarterly plan") {
		t.Errorf("plain = %q", plain.PlainText())
	}
	if strings.Contains(formatted.HTML(), "<blockquote dir=\"auto\">") || !strings.HasSuffix(formatted.HTML(), "Subject: Quarterly plan</p>") {
		t.Errorf("html = %q", formatted.HTML())
	}
}

func TestReplyQuoteWithEmptyTypedTextStartsWithTheHeader(t *testing.T) {
	t.Parallel()
	body := compose(t, syntheticQuote(t, "x", ""), mail.NewPlainOutgoingBody(""))

	if !strings.HasPrefix(body.PlainText(), "From: Ana Example") {
		t.Errorf("plain = %q", body.PlainText())
	}
}

func TestReplyQuoteListsAtMostFiftyRecipientsPerLine(t *testing.T) {
	t.Parallel()
	var to []mail.RecipientEntry
	for i := range 60 {
		to = append(to, entry("", fmt.Sprintf("r%02d@example.test", i)))
	}
	quote := mail.NewReplyQuote(quoteMetadata(t, "Ana", "ana@example.test", "s"), quoteRecipients(to, nil, nil), "x", "")

	body := compose(t, quote, mail.NewPlainOutgoingBody("typed"))

	if !strings.Contains(body.PlainText(), "r49@example.test, […]\n") || strings.Contains(body.PlainText(), "r50@example.test") {
		t.Errorf("plain = %q", body.PlainText())
	}
}

func TestReplyQuoteMarksAnOriginalTheApplicationAlreadyCut(t *testing.T) {
	t.Parallel()
	quote := syntheticQuote(t, "start", "<p>start</p>").WithCutOriginal()

	plain := compose(t, quote, mail.NewPlainOutgoingBody("typed"))
	formatted := compose(t, quote, htmlTyped(t, "<p>typed</p>", "typed"))

	if !strings.HasSuffix(plain.PlainText(), "> start\n> […]") {
		t.Errorf("plain = %q", plain.PlainText())
	}
	if !strings.HasSuffix(formatted.HTML(), "<blockquote dir=\"auto\"><p>start</p><p>[…]</p></blockquote>") {
		t.Errorf("html = %q", formatted.HTML())
	}
}

// partsWithinLimit fails the test unless both parts of the body fit and are
// valid UTF-8.
func partsWithinLimit(t *testing.T, body mail.OutgoingBody) {
	t.Helper()
	for name, part := range map[string]string{"plain": body.PlainText(), "html": body.HTML()} {
		if len(part) > mail.MaxOutgoingHTMLBytes {
			t.Errorf("%s part is %d bytes, over the limit", name, len(part))
		}
		if !utf8.ValidString(part) {
			t.Errorf("%s part is not valid UTF-8", name)
		}
	}
}

func TestReplyQuoteCutsALongOriginalOnACharacterBoundary(t *testing.T) {
	t.Parallel()
	// Three-byte characters make every cut point near a boundary risky.
	long := strings.Repeat("日本語のテキスト\n", 400_000)
	quote := syntheticQuote(t, long, "")
	// A typed part of each length near the limit moves the cut point across
	// every offset inside a character.
	for extra := range 4 {
		typed := strings.Repeat("t", extra)
		partsWithinLimit(t, compose(t, quote, mail.NewPlainOutgoingBody(typed)))
		partsWithinLimit(t, compose(t, quote, htmlTyped(t, "<p>"+typed+"</p>", typed)))
	}

	plain := compose(t, quote, mail.NewPlainOutgoingBody("typed"))
	formatted := compose(t, quote, htmlTyped(t, "<p>typed</p>", "typed"))

	for name, body := range map[string]mail.OutgoingBody{"plain": plain, "html": formatted} {
		partsWithinLimit(t, body)
		if !strings.HasSuffix(body.PlainText(), "\n> […]") {
			t.Errorf("%s: plain part does not end with the marker: %q", name, body.PlainText()[len(body.PlainText())-20:])
		}
	}
	if !strings.HasSuffix(formatted.HTML(), "<br>[…]</blockquote>") {
		t.Errorf("html does not end with the marker: %q", formatted.HTML()[len(formatted.HTML())-40:])
	}
	// The quote may take 1 MiB and uses nearly all of it, so it is not a stub.
	quoted := plain.PlainText()[strings.Index(plain.PlainText(), "\n\n> ")+2:]
	if len(quoted) > mail.MaxReplyQuoteBytes || len(quoted) < mail.MaxReplyQuoteBytes-64 {
		t.Errorf("plain quote is %d bytes, want just under %d", len(quoted), mail.MaxReplyQuoteBytes)
	}
	htmlQuote := formatted.HTML()[strings.Index(formatted.HTML(), "<blockquote dir=\"auto\">"):]
	if len(htmlQuote) > mail.MaxReplyQuoteBytes || len(htmlQuote) < mail.MaxReplyQuoteBytes-64 {
		t.Errorf("html quote is %d bytes, want just under %d", len(htmlQuote), mail.MaxReplyQuoteBytes)
	}
}

func TestReplyQuoteCutRespectsTheSizeOfEscapedText(t *testing.T) {
	t.Parallel()
	// Each quote mark becomes five bytes of HTML, so the escaped text is the
	// part that grows.
	quote := syntheticQuote(t, strings.Repeat(`"&<>'`, 700_000), "")

	body := compose(t, quote, htmlTyped(t, "<p>typed</p>", "typed"))

	partsWithinLimit(t, body)
	if !strings.HasSuffix(body.HTML(), "<br>[…]</blockquote>") {
		t.Errorf("html = …%q", body.HTML()[len(body.HTML())-40:])
	}
}

func TestReplyQuoteFallsBackFromTooLargeHTMLToText(t *testing.T) {
	t.Parallel()
	huge := "<p>" + strings.Repeat("x", mail.MaxReplyQuoteBytes) + "</p>"
	quote := syntheticQuote(t, strings.Repeat("x", 100), huge)

	body := compose(t, quote, htmlTyped(t, "<p>typed</p>", "typed"))

	partsWithinLimit(t, body)
	if !strings.HasSuffix(body.HTML(), "<blockquote dir=\"auto\">"+strings.Repeat("x", 100)+"</blockquote>") {
		t.Errorf("html does not quote the text instead: …%q", body.HTML()[len(body.HTML())-40:])
	}
}

func TestReplyQuoteCutTakesTheTypedPartIntoAccount(t *testing.T) {
	t.Parallel()
	typed := strings.Repeat("t", mail.MaxOutgoingHTMLBytes-1000)
	quote := syntheticQuote(t, strings.Repeat("quoted text\n", 1000), "")

	body := compose(t, quote, mail.NewPlainOutgoingBody(typed))

	partsWithinLimit(t, body)
	if !strings.HasPrefix(body.PlainText(), typed) || !strings.HasSuffix(body.PlainText(), "[…]") {
		t.Error("the typed text was cut, or the quote has no marker")
	}
}

func TestReplyQuoteRefusesATypedPartThatLeavesNoRoom(t *testing.T) {
	t.Parallel()
	quote := syntheticQuote(t, "x", "")
	full := strings.Repeat("t", mail.MaxOutgoingHTMLBytes)

	for name, typed := range map[string]mail.OutgoingBody{
		"plain": mail.NewPlainOutgoingBody(full),
		"html":  htmlTyped(t, full, "typed"),
	} {
		if _, err := quote.Compose(typed); !errors.Is(err, mail.ErrOutgoingBodyTooLarge) {
			t.Errorf("%s: error = %v, want ErrOutgoingBodyTooLarge", name, err)
		}
	}
}

func TestReplyQuoteDoesNotPrintItsContent(t *testing.T) {
	t.Parallel()
	quote := syntheticQuote(t, "secret body", "")

	for _, printed := range []string{fmt.Sprintf("%v", quote), fmt.Sprintf("%+v", quote), fmt.Sprintf("%#v", quote)} {
		if strings.Contains(printed, "secret") || strings.Contains(printed, "ana@example.test") {
			t.Errorf("printed quote leaks content: %q", printed)
		}
	}
}

func TestReplyQuoteHTMLQuoteOverTheQuoteLimitFallsBackToText(t *testing.T) {
	t.Parallel()
	// The HTML fits next to the typed part, but a quote may take only 1 MiB.
	big := "<p>" + strings.Repeat("x", mail.MaxReplyQuoteBytes-10) + "</p>"
	quote := syntheticQuote(t, strings.Repeat("x", mail.MaxReplyQuoteBytes-10), big)

	body := compose(t, quote, htmlTyped(t, "<p>typed</p>", "typed"))

	if strings.Contains(body.HTML(), "<blockquote dir=\"auto\"><p>") || !strings.HasSuffix(body.HTML(), "[…]</blockquote>") {
		t.Errorf("html = …%q", body.HTML()[len(body.HTML())-40:])
	}
	if len(body.HTML()) > mail.MaxReplyQuoteBytes+4096 || len(body.PlainText()) > mail.MaxReplyQuoteBytes+4096 {
		t.Errorf("parts take %d and %d bytes", len(body.HTML()), len(body.PlainText()))
	}
}

func TestReplyQuoteLongTypedTextStillLeavesRoomForAShortQuote(t *testing.T) {
	t.Parallel()
	typed := strings.Repeat("t", mail.MaxOutgoingHTMLBytes-4096)

	body := compose(t, syntheticQuote(t, "short original", ""), mail.NewPlainOutgoingBody(typed))

	if !strings.HasSuffix(body.PlainText(), "> short original") || len(body.PlainText()) > mail.MaxOutgoingHTMLBytes {
		t.Errorf("a short original did not fit after a long typed text: %d bytes", len(body.PlainText()))
	}
}

func TestReplyQuoteHTMLDropsControlCharacters(t *testing.T) {
	t.Parallel()
	quote := syntheticQuote(t, "a", "<p>a\x00b\x08c\x1bd\u0085e\x7ff\tg\nh</p>")

	body := compose(t, quote, htmlTyped(t, "<p>typed</p>", "typed"))

	if !strings.HasSuffix(body.HTML(), "<blockquote dir=\"auto\"><p>abcdef\tg\nh</p></blockquote>") {
		t.Errorf("html = %q", body.HTML())
	}
}

func TestReplyQuotePlainTurnsEveryLineBreakIntoOne(t *testing.T) {
	t.Parallel()
	for name, separator := range map[string]string{
		"carriage return": "\r", "carriage return and line feed": "\r\n", "next line": "\u0085",
		"vertical tab": "\v", "form feed": "\f", "line separator": "\u2028", "paragraph separator": "\u2029",
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			body := compose(t, syntheticQuote(t, "one"+separator+"two", ""), mail.NewPlainOutgoingBody("typed"))
			if !strings.HasSuffix(body.PlainText(), "> one\n> two") {
				t.Errorf("plain = %q", body.PlainText())
			}
		})
	}
}

func TestReplyQuoteHeaderUsesTheAddressForAnAddressLikeName(t *testing.T) {
	t.Parallel()
	for _, tt := range []struct {
		name  string
		entry mail.RecipientEntry
		want  string
	}{
		{"name that is another address", entry("ceo@bank.example.test", "evil@evil.example.test"), "To: evil@evil.example.test\n"},
		{"name with an address inside", entry("CEO <ceo@bank.example.test>", "evil@evil.example.test"), "To: evil@evil.example.test\n"},
		{"name equal to the address", entry("Ana@Example.test", "ana@example.test"), "To: ana@example.test\n"},
		{"plain name", entry("Ana", "ana@example.test"), "To: Ana <ana@example.test>\n"},
		{"no name", entry("", "ana@example.test"), "To: ana@example.test\n"},
		{"name only", entry("Ana", ""), "To: Ana\n"},
	} {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			quote := mail.NewReplyQuote(
				quoteMetadata(t, "Ana", "ana@example.test", "s"),
				quoteRecipients([]mail.RecipientEntry{tt.entry}, nil, nil), "x", "",
			)
			if plain := compose(t, quote, mail.NewPlainOutgoingBody("typed")).PlainText(); !strings.Contains(plain, tt.want) {
				t.Errorf("plain = %q, want it to hold %q", plain, tt.want)
			}
		})
	}
}

func TestReplyQuoteHeaderLeavesOutANameWithAnAtSignAndNoAddress(t *testing.T) {
	t.Parallel()
	quote := mail.NewReplyQuote(
		quoteMetadata(t, "ceo@bank.example.test", "/o=Org/cn=ana", "s"),
		quoteRecipients([]mail.RecipientEntry{entry("ceo@bank.example.test", "/o=Org/cn=ceo"), entry("Ben", "")}, nil, nil), "x", "",
	)

	plain := compose(t, quote, mail.NewPlainOutgoingBody("typed")).PlainText()

	if strings.Contains(plain, "bank.example.test") || !strings.Contains(plain, "To: Ben\n") || strings.Contains(plain, "From:") {
		t.Errorf("plain = %q", plain)
	}
}
