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
// original is inside it, and no typed or header text is.
func assertQuoteHoldsOnlyTheOriginal(t *testing.T, sentHTML string) {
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
