package mail_test

import (
	"strings"
	"testing"

	domainmail "einfach-mail/internal/domain/mail"
)

// layoutOriginal has a table, two lists and right to left text, with the
// attributes a mail program writes around them.
const layoutOriginal = `<div dir="rtl" style="x" class="c"><p dir="rtl" onclick="x()">ORIG مرحبا</p>` +
	`<table class="t" width="600"><tr><th>ORIG Name</th><th>ORIG Amount</th></tr><tr><td>ORIG Ana</td><td>ORIG 10</td></tr></table>` +
	`<ul><li>ORIG one</li><li>ORIG two<ul><li>ORIG in</li></ul></li></ul><ol><li>ORIG first</li><li>ORIG second</li></ol></div>`

func TestReplyQuoteOfALayoutedOriginalIsFormattedAndKeepsItsDirection(t *testing.T) {
	t.Parallel()
	for _, name := range replyKinds {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			f := newMailFixture(t).synced(t)
			f.cacheOriginal(t, domainmail.NewMessageBody(domainmail.BodyTypeHTML, layoutOriginal), domainmail.MessageRecipients{})

			if _, err := reply(f, name, formattedTyped(t, "<p>typed</p>", "typed")); err != nil {
				t.Fatal(err)
			}

			const want = `<blockquote dir="auto"><div dir="rtl"><p dir="rtl">ORIG مرحبا</p>` +
				`<table><tbody><tr><th>ORIG Name</th><th>ORIG Amount</th></tr><tr><td>ORIG Ana</td><td>ORIG 10</td></tr></tbody></table>` +
				`<ul><li>ORIG one</li><li>ORIG two<ul><li>ORIG in</li></ul></li></ul>` +
				`<ol><li>ORIG first</li><li>ORIG second</li></ol></div></blockquote>`
			sent := onlySent(t, f)
			if !strings.HasSuffix(sent.HTML(), want) {
				t.Errorf("sent html =\n%q\nwant suffix\n%q", sent.HTML(), want)
			}
			assertNoActiveContent(t, sent)
			assertQuoteHoldsOnlyTheOriginal(t, sent.HTML())
		})
	}
}

func TestReplyPlainQuoteOfALayoutedOriginalReadsWell(t *testing.T) {
	t.Parallel()
	for name, typed := range map[string]domainmail.OutgoingBody{
		"plain typed text":     domainmail.NewPlainOutgoingBody("typed"),
		"formatted typed text": formattedTyped(t, "<p>typed</p>", "typed"),
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			f := newMailFixture(t).synced(t)
			f.cacheOriginal(t, domainmail.NewMessageBody(domainmail.BodyTypeHTML, layoutOriginal), domainmail.MessageRecipients{})

			if _, err := reply(f, "reply", typed); err != nil {
				t.Fatal(err)
			}

			const want = "> ORIG مرحبا\n" +
				">\n" +
				"> ORIG Name | ORIG Amount\n" +
				"> ORIG Ana | ORIG 10\n" +
				">\n" +
				"> - ORIG one\n" +
				"> - ORIG two\n" +
				">   - ORIG in\n" +
				"> 1. ORIG first\n" +
				"> 2. ORIG second"
			if sent := onlySent(t, f); !strings.HasSuffix(sent.PlainText(), "\n\n"+want) {
				t.Errorf("sent plain =\n%s\nwant suffix\n%s", sent.PlainText(), want)
			}
		})
	}
}

func TestReplyPlainQuoteOfALayoutTableHasNoSeparators(t *testing.T) {
	t.Parallel()
	f := newMailFixture(t).synced(t)
	// Newsletters lay out a page with a table of one cell per row. Nothing in it
	// is a column.
	f.cacheOriginal(t, domainmail.NewMessageBody(domainmail.BodyTypeHTML,
		`<table width="600"><tr><td><img src="https://tracker.example.test/p.png"></td></tr>`+
			`<tr><td><p>ORIG Dear reader</p></td></tr><tr><td><table><tr><td>ORIG Offer</td></tr></table></td></tr>`+
			`<tr><td>&nbsp;</td><td>ORIG Unsubscribe</td></tr></table>`), domainmail.MessageRecipients{})

	if _, err := reply(f, "reply", domainmail.NewPlainOutgoingBody("typed")); err != nil {
		t.Fatal(err)
	}

	got := onlySent(t, f).PlainText()
	if strings.Contains(got, "|") {
		t.Errorf("a layout table has separators: %q", got)
	}
	quote := strings.NewReplacer(">\n", "", "> ", "").Replace(got[strings.Index(got, "> ORIG"):])
	if quote != "ORIG Dear reader\nORIG Offer\nORIG Unsubscribe" {
		t.Errorf("the quote reads %q", quote)
	}
}

// nestedNewsletter is a page of nested layout tables with a data table in each
// section, about 900 KiB of markup.
func nestedNewsletter() string {
	var page strings.Builder
	page.WriteString(`<table><tr><td><table><tr><td>`)
	for page.Len() < 900*1024 {
		page.WriteString(`<table><tr><td><table><tr><td><p>ORIG section</p><ul><li>ORIG item</li><li>ORIG item</li></ul>` +
			`<table><tr><th>ORIG k</th><th>ORIG v</th></tr><tr><td>ORIG a</td><td>ORIG 1</td></tr></table></td></tr></table></td></tr></table>`)
	}
	page.WriteString(`</td></tr></table></td></tr></table>`)
	return page.String()
}

func TestReplyQuoteOfAMiBOfNestedTablesStaysWithinTheLimitsAndTheQuote(t *testing.T) {
	t.Parallel()
	for name, typed := range map[string]domainmail.OutgoingBody{
		"plain typed text":     domainmail.NewPlainOutgoingBody("typed"),
		"formatted typed text": formattedTyped(t, "<p>typed</p>", "typed"),
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			f := newMailFixture(t).synced(t)
			f.cacheOriginal(t, domainmail.NewMessageBody(domainmail.BodyTypeHTML, nestedNewsletter()), domainmail.MessageRecipients{})

			if _, err := reply(f, "reply", typed); err != nil {
				t.Fatal(err)
			}

			sent := onlySent(t, f)
			partsFit(t, sent)
			if !strings.Contains(sent.PlainText(), "> ORIG k | ORIG v") {
				t.Errorf("the plain quote has no table row: %.200q", sent.PlainText())
			}
			if typed.IsHTML() {
				assertQuoteHoldsOnlyTheOriginal(t, sent.HTML())
			}
		})
	}
}

func TestReplyQuoteKeepsTheNumbersOfAListThatAParagraphSplits(t *testing.T) {
	t.Parallel()
	const original = `<ol><li>ORIG a</li><li>ORIG b</li></ol><p>ORIG between</p><ol start="3"><li>ORIG c</li></ol>`
	for name, typed := range map[string]domainmail.OutgoingBody{
		"plain typed text":     domainmail.NewPlainOutgoingBody("typed"),
		"formatted typed text": formattedTyped(t, "<p>typed</p>", "typed"),
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			f := newMailFixture(t).synced(t)
			f.cacheOriginal(t, domainmail.NewMessageBody(domainmail.BodyTypeHTML, original), domainmail.MessageRecipients{})

			if _, err := reply(f, "reply", typed); err != nil {
				t.Fatal(err)
			}

			sent := onlySent(t, f)
			const wantPlain = "> 1. ORIG a\n> 2. ORIG b\n>\n> ORIG between\n> 3. ORIG c"
			if !strings.HasSuffix(sent.PlainText(), wantPlain) {
				t.Errorf("sent plain =\n%s\nwant suffix\n%s", sent.PlainText(), wantPlain)
			}
			if typed.IsHTML() {
				const wantHTML = `<ol><li>ORIG a</li><li>ORIG b</li></ol><p>ORIG between</p><ol start="3"><li>ORIG c</li></ol></blockquote>`
				if !strings.HasSuffix(sent.HTML(), wantHTML) {
					t.Errorf("sent html = %q, want suffix %q", sent.HTML(), wantHTML)
				}
			}
		})
	}
}
