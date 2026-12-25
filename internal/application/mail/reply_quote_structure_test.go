package mail_test

import (
	"context"
	"errors"
	"strings"
	"testing"

	nethtml "golang.org/x/net/html"
	"golang.org/x/net/html/atom"

	appmail "einfach-mail/internal/application/mail"
	appshared "einfach-mail/internal/application/shared"
	domainmail "einfach-mail/internal/domain/mail"
)

// parseBody reads sent HTML the way a receiving mail client does.
func parseBody(t *testing.T, markup string) []*nethtml.Node {
	t.Helper()
	nodes, err := nethtml.ParseFragment(strings.NewReader(markup), &nethtml.Node{Type: nethtml.ElementNode, DataAtom: atom.Body, Data: "body"})
	if err != nil {
		t.Fatal(err)
	}
	return nodes
}

// parseDocument reads a body the way the strict parser of a reader or a mail
// program does: it refuses a document with more than 512 open elements.
func parseDocument(t *testing.T, markup string) *nethtml.Node {
	t.Helper()
	document, err := nethtml.Parse(strings.NewReader(markup))
	if err != nil {
		t.Fatalf("a strict parser refuses the body: %v", err)
	}
	return document
}

func textNodes(node *nethtml.Node, into []*nethtml.Node) []*nethtml.Node {
	if node.Type == nethtml.TextNode {
		return append(into, node)
	}
	for child := node.FirstChild; child != nil; child = child.NextSibling {
		into = textNodes(child, into)
	}
	return into
}

func within(node, ancestor *nethtml.Node) bool {
	for ; node != nil; node = node.Parent {
		if node == ancestor {
			return true
		}
	}
	return false
}

// assertQuoteHoldsOnlyTheOriginal parses the body that goes to the provider and
// checks its shape: the last top-level element is the quote, every text of the
// original is inside it, and no typed or header text is. It checks the body
// twice: as sent, and as a client that parses it and writes it out again, as a
// forward or a reply to this message does.
func assertQuoteHoldsOnlyTheOriginal(t *testing.T, sentHTML string) {
	t.Helper()
	assertQuoteShape(t, sentHTML)
	var again strings.Builder
	for _, node := range parseBody(t, sentHTML) {
		if err := nethtml.Render(&again, node); err != nil {
			t.Fatal(err)
		}
	}
	assertQuoteShape(t, again.String())
}

func assertQuoteShape(t *testing.T, sentHTML string) {
	t.Helper()
	top := parseBody(t, sentHTML)
	var quote *nethtml.Node
	for i := len(top) - 1; i >= 0 && quote == nil; i-- {
		switch {
		case top[i].Type == nethtml.TextNode && strings.TrimSpace(top[i].Data) == "":
		case top[i].Type == nethtml.ElementNode && top[i].DataAtom == atom.Blockquote:
			quote = top[i]
		default:
			t.Fatalf("something follows the quote at the top level: %q", sentHTML)
		}
	}
	if quote == nil {
		t.Fatalf("no quote at the end of the body: %q", sentHTML)
	}
	var texts []*nethtml.Node
	for _, node := range top {
		texts = textNodes(node, texts)
	}
	var originals int
	for _, text := range texts {
		inside := within(text, quote)
		switch {
		case strings.Contains(text.Data, "ORIG"):
			originals++
			if !inside {
				t.Errorf("text of the original is outside the quote: %q\nbody: %q", text.Data, sentHTML)
			}
		case inside:
			t.Errorf("text that is not the original's is inside the quote: %q", text.Data)
		}
	}
	if originals == 0 {
		t.Log("no text of the original survived the sanitizer")
	}
}

func TestReplyQuoteKeepsStrayTagsOfTheOriginalInsideTheQuote(t *testing.T) {
	t.Parallel()
	deep := strings.Repeat("<blockquote>", 20_000)
	for name, original := range map[string]string{
		"end tag after a paragraph":      `<p>ORIG-a</p></blockquote><p>ORIG-b</p>`,
		"end tag then a forged header":   `</blockquote><hr><p>ORIG-From: boss@bank.example.test</p><p>ORIG-c</p>`,
		"unclosed div and bold":          `<div><b>ORIG-d</blockquote><p>ORIG-e</p>`,
		"two end tags and a div":         `</blockquote></blockquote></div><p>ORIG-f</p>`,
		"end tag inside a cell":          `<table><tr><td>ORIG-g</blockquote></td></tr></table><p>ORIG-h</p>`,
		"stray paragraph end":            `</p>ORIG-i</p>`,
		"body and html end":              `</body></html><p>ORIG-j</p>`,
		"plaintext":                      `ORIG-k<plaintext><p>ORIG-l</p></blockquote>`,
		"table text a parser moves":      `<table>ORIG-m<tr><td>ORIG-n</td></tr></table>ORIG-o`,
		"select":                         `<select><option>ORIG-p</option></select></blockquote>ORIG-q`,
		"template":                       `<template><p>ORIG-r</p></blockquote></template>ORIG-s`,
		"unclosed comment":               `ORIG-t<!-- <p>ORIG-u</p></blockquote>`,
		"end tag in an attribute":        `<a href="https://docs.example.test/?x=</blockquote>">ORIG-v</a></blockquote>ORIG-w`,
		"unclosed bold and italic":       `<b>ORIG-x<i>ORIG-y`,
		"unclosed table":                 `<table><tr><td>ORIG-a1`,
		"table end tags only":            `</td></tr></table></blockquote>ORIG-a2</table><p>ORIG-a3</p>`,
		"text in a row, outside a cell":  `<table><tr>ORIG-a4<td>ORIG-a5</td></tr></table>`,
		"unclosed table in a table":      `<table><tr><td><table><tr><td>ORIG-a6`,
		"cell and table end the quote":   `<table><tr><td>ORIG-a7</blockquote></td></tr></table></blockquote>ORIG-a8`,
		"caption":                        `<table><caption>ORIG-a9</caption></blockquote>ORIG-b1</table>`,
		"table in a paragraph":           `<p>ORIG-b2<table><tr><td>ORIG-b3</table>ORIG-b4`,
		"cells and rows without a table": `<td>ORIG-b5</td><tr>ORIG-b6</tr></table>ORIG-b7`,
		"direction on a table":           `<table dir="rtl"><tr dir="rtl"><td dir="auto">ORIG-b8</blockquote></td></tr></table>`,
		"head, body and foot of a table": `<table><tfoot><tr><td>ORIG-b9</td></tr></tfoot><thead><tr><td>ORIG-c1</td></tr></thead></blockquote><tbody>ORIG-c2`,
		"list items and cells mixed":     `<ul><li><table><tr><td>ORIG-c3</li></ul></blockquote></td></tr></table>ORIG-c4`,
		"table with moved text, nested":  strings.Repeat(`<table>ORIG-c5<tr><td>`, 50) + `ORIG-c6`,
		"end tag written as text":        `ORIG-z &lt;/blockquote&gt; <script>ORIG-hidden</script>`,
		"very deep, never closed":        deep + `ORIG-deep`,
		"very deep, closed too often":    deep + `ORIG-deeper` + strings.Repeat("</blockquote>", 20_001) + `ORIG-after`,
		"deeper than the quote may take": strings.Repeat("<blockquote>", 80_000) + `ORIG-deepest`,
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			f := newMailFixture(t).synced(t)
			f.cacheOriginal(t, domainmail.NewMessageBody(domainmail.BodyTypeHTML, original), domainmail.MessageRecipients{})

			if _, err := reply(f, "reply", formattedTyped(t, "<p>TYPED text</p>", "TYPED text")); err != nil {
				t.Fatal(err)
			}

			assertQuoteHoldsOnlyTheOriginal(t, onlySent(t, f).HTML())
		})
	}
}

func TestReplyQuoteCannotBeSwallowedByTheTypedPart(t *testing.T) {
	t.Parallel()
	for name, typed := range map[string]string{
		"unclosed bold":         `<p>TYPED <b>open`,
		"unclosed division":     `<div>TYPED open`,
		"unclosed blockquote":   `<blockquote>TYPED open`,
		"unclosed list":         `<ul><li>TYPED open`,
		"stray end tags":        `TYPED </blockquote></div></p>`,
		"unclosed link":         `<a href="https://docs.example.test/">TYPED open`,
		"unclosed table":        `<table><tr><td>TYPED open`,
		"table end tags":        `TYPED </td></tr></table></tbody>`,
		"text a table moves":    `<table>TYPED<tr><td>TYPED</td></tr>`,
		"nested tables":         strings.Repeat(`<table><tr><td>TYPED `, 30),
		"quote closed by typed": `<p>TYPED</p></blockquote>`,
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			f := newMailFixture(t).synced(t)
			f.cacheOriginal(t, domainmail.NewMessageBody(domainmail.BodyTypeHTML, `<p>ORIG-a</p><p>ORIG-b</p>`), domainmail.MessageRecipients{})
			body, err := domainmail.NewHTMLOutgoingBody(typed, "TYPED")
			if err != nil {
				t.Fatal(err)
			}

			if _, err := reply(f, "reply", body); err != nil {
				t.Fatal(err)
			}

			assertQuoteHoldsOnlyTheOriginal(t, onlySent(t, f).HTML())
		})
	}
}

func TestReplyQuoteHTMLDropsControlCharactersWrittenAsEntities(t *testing.T) {
	t.Parallel()
	f := newMailFixture(t).synced(t)
	f.cacheOriginal(t, domainmail.NewMessageBody(domainmail.BodyTypeHTML,
		"<p>ORIG a&#0;b&#8;c&#x1b;d&#x85;e raw\x00\x08\xff end</p>"), domainmail.MessageRecipients{})

	if _, err := reply(f, "reply", formattedTyped(t, "<p>typed</p>", "typed")); err != nil {
		t.Fatal(err)
	}
	if _, err := reply(f, "reply", domainmail.NewPlainOutgoingBody("typed")); err != nil {
		t.Fatal(err)
	}

	for _, sent := range f.provider.SentOutgoingBodies() {
		for _, part := range []string{sent.HTML(), sent.PlainText()} {
			if strings.ContainsAny(part, "\x00\x08\x1b\u0085") || strings.Contains(part, "&#0;") || strings.Contains(part, "&#8;") {
				t.Errorf("a control character reached the body: %q", part)
			}
		}
	}
	if html := f.provider.SentOutgoingBodies()[0].HTML(); !strings.Contains(html, "ORIG a\uFFFDbcd\u2026e raw\uFFFD end") {
		t.Errorf("html = %q", html)
	}
}

func TestReplyBusyFolderIsNotAnUnreadableOriginal(t *testing.T) {
	t.Parallel()
	f := newMailFixture(t).synced(t)
	f.cacheOriginal(t, domainmail.NewMessageBody(domainmail.BodyTypeText, "body"), domainmail.MessageRecipients{})
	busy, err := f.reservations.ReserveAccount(f.account)
	if err != nil {
		t.Fatal(err)
	}
	defer busy.Release()

	_, err = reply(f, "reply", domainmail.NewPlainOutgoingBody("typed"))

	if !errors.Is(err, appshared.ErrOperationInProgress) {
		t.Fatalf("error = %v, want ErrOperationInProgress", err)
	}
	if _, found := f.cache.Pending(); found || f.writes() != 0 {
		t.Error("a busy folder left a marker or a write")
	}
}

func TestReplyRefusedReadOfTheOriginalNeverReadsAsARefusedSend(t *testing.T) {
	t.Parallel()
	f := newMailFixture(t).synced(t)
	f.provider.ContentBodyFn = func(context.Context) (domainmail.MessageBody, error) {
		return domainmail.MessageBody{}, appshared.ErrAccessDenied
	}

	_, err := reply(f, "reply", domainmail.NewPlainOutgoingBody("typed"))

	if !errors.Is(err, appmail.ErrReplyQuoteUnavailable) || errors.Is(err, appshared.ErrAccessDenied) {
		t.Fatalf("error = %v, want ErrReplyQuoteUnavailable without ErrAccessDenied", err)
	}
	if _, found := f.cache.Pending(); found || f.writes() != 0 {
		t.Error("a refused read left a marker or a write")
	}
}

func TestReplyLongOriginalTakesAtMostOneMiBOfEachPart(t *testing.T) {
	t.Parallel()
	f := newMailFixture(t).synced(t)
	f.cacheOriginal(t, domainmail.NewMessageBody(domainmail.BodyTypeText, strings.Repeat("quoted line\n", 600_000)), domainmail.MessageRecipients{})
	typed := strings.Repeat("t", 1_200_000)

	if _, err := reply(f, "reply", domainmail.NewPlainOutgoingBody(typed)); err != nil {
		t.Fatal(err)
	}

	sent := onlySent(t, f).PlainText()
	if quote := len(sent) - len(typed); quote > domainmail.MaxReplyQuoteBytes+4096 || !strings.HasSuffix(sent, "\n> […]") {
		t.Errorf("the quote takes %d bytes beyond the typed text, want at most about 1 MiB with a marker", quote)
	}
}
