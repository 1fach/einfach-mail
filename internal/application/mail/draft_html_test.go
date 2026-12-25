package mail_test

import (
	"errors"
	"fmt"
	"reflect"
	"runtime"
	"strings"
	"testing"

	appmail "einfach-mail/internal/application/mail"
	domainmail "einfach-mail/internal/domain/mail"
)

func body(text string) appmail.RichParagraph {
	return appmail.RichParagraph{Runs: []appmail.RichRun{{Text: text}}}
}

func block(kind appmail.RichBlock, level, quotes int, runs ...appmail.RichRun) appmail.RichParagraph {
	return appmail.RichParagraph{Block: kind, Level: level, QuoteDepth: quotes, Runs: runs}
}

func text(t string) appmail.RichRun { return appmail.RichRun{Text: t} }

const br = string(appmail.RichLineBreak)

// richDraftCases are documents the composer can write, each with what it shows.
var richDraftCases = map[string][]appmail.RichParagraph{
	"one paragraph":         {body("Hello")},
	"empty paragraph":       {{}},
	"empty paragraphs":      {body("a"), {}, {}, body("b"), {}},
	"leading spaces":        {body("  two spaces first")},
	"repeated spaces":       {body("a  b   c    d")},
	"trailing spaces":       {body("end  ")},
	"only spaces":           {body("   ")},
	"one space":             {body(" ")},
	"markup characters":     {body(`a & b < c > d "e" 'f' &amp; <b>`)},
	"non-ASCII and emoji":   {body("Grüße, 東京, Ελληνικά, עברית 😀👍🏽")},
	"no-break space":        {body("a\u00a0b")},
	"line breaks":           {body("one" + br + "two" + br + br + "four")},
	"trailing line break":   {body("one" + br)},
	"only a line break":     {body(br)},
	"two trailing breaks":   {body("x" + br + br)},
	"spaces around a break": {body("a " + br + " b")},
	"inline formats": {{Runs: []appmail.RichRun{
		{Text: "bold", Bold: true}, text(" "), {Text: "italic", Italic: true}, text(" "),
		{Text: "under", Underline: true}, text(" "), {Text: "struck", Strikethrough: true}, text(" "),
		{Text: "code  x", Code: true}, text(" "), {Text: "all", Bold: true, Italic: true, Underline: true, Strikethrough: true, Code: true},
	}}},
	"formatted line break": {{Runs: []appmail.RichRun{{Text: "a" + br + "b", Bold: true}, text("c")}}},
	"spaces at a format edge": {{Runs: []appmail.RichRun{
		{Text: "a ", Bold: true}, text(" b"), {Text: "  ", Italic: true}, text("c"),
	}}},
	"links": {{Runs: []appmail.RichRun{
		text("see "), {Text: "the site", Link: "https://example.test/a?b=1&c=2#d"},
		text(" or "), {Text: "write", Bold: true, Link: "mailto:ada@example.test"},
		{Text: " us", Link: "mailto:ada@example.test"}, {Text: "next", Link: "https://example.test/other"},
	}}},
	"headings": {
		block(appmail.RichHeading, 1, 0, text("One")), block(appmail.RichHeading, 2, 0, text("Two")),
		block(appmail.RichHeading, 3, 0, text("Three")), block(appmail.RichHeading, 4, 0, text("Four")),
		block(appmail.RichHeading, 5, 0, text("Five")), block(appmail.RichHeading, 6, 0, text("Six")),
		block(appmail.RichHeading, 2, 0),
	},
	"nested lists": {
		block(appmail.RichBullet, 0, 0, text("a")), block(appmail.RichBullet, 1, 0, text("a.1")),
		block(appmail.RichNumber, 2, 0, text("a.1.i")), block(appmail.RichNumber, 2, 0),
		block(appmail.RichBullet, 1, 0, text("a.2")), block(appmail.RichBullet, 0, 0, text("b")),
		block(appmail.RichNumber, 0, 0, text("one")), block(appmail.RichNumber, 0, 0, text("two")),
		body("after"),
	},
	"a list that skips levels": {
		block(appmail.RichBullet, 2, 0, text("deep")), block(appmail.RichBullet, 0, 0, text("top")),
		block(appmail.RichNumber, 3, 0, text("deeper")),
	},
	"the deepest list": {block(appmail.RichBullet, appmail.MaxRichListIndent, 0, text("deep"))},
	"quotes": {
		body("before"), block(appmail.RichBody, 0, 1, text("quoted")),
		block(appmail.RichBody, 0, 2, text("nested")), block(appmail.RichBody, 0, 1, text("back")),
		block(appmail.RichHeading, 3, 1, text("heading in a quote")),
		block(appmail.RichBullet, 0, 1, text("list in a quote")), block(appmail.RichBullet, 1, 1, text("nested")),
		block(appmail.RichNumber, 0, 0, text("outside")), block(appmail.RichBody, 0, appmail.MaxRichQuoteDepth, text("deepest")),
	},
	"code": {
		block(appmail.RichCode, 0, 0, text("func main() {")), block(appmail.RichCode, 0, 0, text("\tif a < b && c {")),
		block(appmail.RichCode, 0, 0), block(appmail.RichCode, 0, 0, text("    spaces  kept  ")),
		block(appmail.RichCode, 0, 0, text("}")), body("between"), block(appmail.RichCode, 0, 0),
		block(appmail.RichCode, 0, 1, text("quoted code")), block(appmail.RichCode, 0, 1),
	},
	"a code block that starts empty": {block(appmail.RichCode, 0, 0), block(appmail.RichCode, 0, 0, text("x"))},
	"signature":                      {body("Thanks,"), {}, body("-- "), body("Ada Example"), {Runs: []appmail.RichRun{{Text: "example.test", Link: "https://example.test"}}}},
	"reply with the quoted original": {
		body("Sounds good."), {}, body("-- "), body("Ada"), {},
		body("On Tuesday, Bob <bob@example.test> wrote:"),
		block(appmail.RichBody, 0, 1, text("Shall we meet?")), block(appmail.RichBody, 0, 1),
		block(appmail.RichBody, 0, 2, text("Earlier: "), appmail.RichRun{Text: "agenda", Bold: true}),
	},
}

// serverForms are the shapes a server may return our HTML in. The Graph shape
// is the documented answer of POST /me/messages for an HTML body, and the EWS
// shape is the HTML part the EWS provider writes into its MIME.
var serverForms = map[string]func(string) string{
	"as written": func(s string) string { return s },
	"Graph documented wrapper": func(s string) string {
		return "<html>\r\n<head>\r\n<meta http-equiv=\"Content-Type\" content=\"text/html; charset=utf-8\">\r\n" +
			"<meta content=\"text/html; charset=us-ascii\">\r\n</head>\r\n<body>\r\n" + s + "\r\n</body>\r\n</html>\r\n"
	},
	"EWS MIME document": func(s string) string {
		return `<!DOCTYPE html><html><head><meta charset="utf-8"></head><body>` + s + `</body></html>`
	},
	"line breaks between blocks": func(s string) string {
		for _, tag := range []string{"</p>", "</li>", "</ul>", "</ol>", "</blockquote>", "</pre>", "</h1>", "</h2>", "</h3>", "</h4>", "</h5>", "</h6>", "<ul>", "<ol>", "<blockquote>"} {
			s = strings.ReplaceAll(s, tag, tag+"\r\n")
		}
		return "\r\n" + s
	},
	"ASCII with character references": func(s string) string {
		var b strings.Builder
		for _, r := range s {
			if r > 127 {
				fmt.Fprintf(&b, "&#%d;", r)
				continue
			}
			b.WriteRune(r)
		}
		return strings.ReplaceAll(strings.ReplaceAll(b.String(), "&nbsp;", "&#160;"), "&amp;", "&#38;")
	},
}

func TestRichDraftBodyRoundTripsThroughServerForms(t *testing.T) {
	t.Parallel()
	for name, paragraphs := range richDraftCases {
		for form, wrap := range serverForms {
			t.Run(name+"/"+form, func(t *testing.T) {
				t.Parallel()
				written, err := appmail.NewRichDraftBody(paragraphs)
				if err != nil {
					t.Fatalf("NewRichDraftBody() error = %v", err)
				}
				got, err := appmail.ParseRichDraftHTML(wrap(written.HTML()))
				if err != nil {
					t.Fatalf("ParseRichDraftHTML(%q) error = %v", wrap(written.HTML()), err)
				}
				if want := normalizedRich(paragraphs); !reflect.DeepEqual(got, want) {
					t.Fatalf("round trip of %q\n got  %#v\n want %#v", written.HTML(), got, want)
				}
				again, err := appmail.NewRichDraftBody(got)
				if err != nil || again != written {
					t.Fatalf("the body read back writes %q, %v, want the same body", again.HTML(), err)
				}
			})
		}
	}
}

// The send path sanitizes rich text with SanitizeOutgoingHTML, so what a draft
// holds passes it unchanged.
func TestRichDraftHTMLPassesTheOutgoingSanitizerUnchanged(t *testing.T) {
	t.Parallel()
	for name, paragraphs := range richDraftCases {
		written, err := appmail.NewRichDraftBody(paragraphs)
		if err != nil {
			t.Fatalf("%s: %v", name, err)
		}
		sanitized, err := appmail.SanitizeOutgoingHTML(written.HTML(), written.PlainText())
		if err != nil {
			t.Fatalf("%s: %v", name, err)
		}
		if reparsed, err := appmail.ParseRichDraftHTML(sanitized.HTML()); err != nil || !reflect.DeepEqual(reparsed, normalizedRich(paragraphs)) {
			t.Errorf("%s: the sanitizer changed what the draft shows: %q -> %q (%v)", name, written.HTML(), sanitized.HTML(), err)
		}
	}
}

func TestRichDraftBodyWritesKnownHTML(t *testing.T) {
	t.Parallel()
	written, err := appmail.NewRichDraftBody([]appmail.RichParagraph{
		{Runs: []appmail.RichRun{text(" a  "), {Text: "b", Bold: true, Link: "https://example.test"}}},
		block(appmail.RichBullet, 1, 1, text("x")), {}, block(appmail.RichCode, 0, 0),
	})
	if err != nil {
		t.Fatal(err)
	}
	want := `<p>&nbsp;a &nbsp;<a href="https://example.test"><b>b</b></a></p>` +
		`<blockquote><ul><li><ul><li>x</li></ul></li></ul></blockquote><p><br></p><pre><code>` + "\n" + `</code></pre>`
	if written.HTML() != want {
		t.Errorf("HTML = %q\nwant   %q", written.HTML(), want)
	}
	if written.PlainText() != " a  b\nx\n\n" {
		t.Errorf("plain text = %q", written.PlainText())
	}
}

func TestNewRichDraftBodyRefusesWhatADraftCannotKeep(t *testing.T) {
	t.Parallel()
	for name, tc := range map[string]struct {
		paragraphs []appmail.RichParagraph
		want       error
	}{
		"http link":              {[]appmail.RichParagraph{{Runs: []appmail.RichRun{{Text: "x", Link: "http://example.test"}}}}, appmail.ErrRichTextLink},
		"script link":            {[]appmail.RichParagraph{{Runs: []appmail.RichRun{{Text: "x", Link: "javascript:alert(1)"}}}}, appmail.ErrRichTextLink},
		"tab outside code":       {[]appmail.RichParagraph{body("a\tb")}, appmail.ErrRichTextNotSupported},
		"control character":      {[]appmail.RichParagraph{body("a\x01b")}, appmail.ErrRichTextNotSupported},
		"inline object":          {[]appmail.RichParagraph{body("a\uFFFCb")}, appmail.ErrRichTextNotSupported},
		"paragraph separator":    {[]appmail.RichParagraph{body("a\u2029b")}, appmail.ErrRichTextNotSupported},
		"heading level 7":        {[]appmail.RichParagraph{block(appmail.RichHeading, 7, 0, text("x"))}, appmail.ErrRichTextNotSupported},
		"heading level 0":        {[]appmail.RichParagraph{block(appmail.RichHeading, 0, 0, text("x"))}, appmail.ErrRichTextNotSupported},
		"list too deep":          {[]appmail.RichParagraph{block(appmail.RichBullet, appmail.MaxRichListIndent+1, 0, text("x"))}, appmail.ErrRichTextNotSupported},
		"quote too deep":         {[]appmail.RichParagraph{block(appmail.RichBody, 0, appmail.MaxRichQuoteDepth+1, text("x"))}, appmail.ErrRichTextNotSupported},
		"indented body":          {[]appmail.RichParagraph{block(appmail.RichBody, 1, 0, text("x"))}, appmail.ErrRichTextNotSupported},
		"formatted code":         {[]appmail.RichParagraph{block(appmail.RichCode, 0, 0, appmail.RichRun{Text: "x", Bold: true})}, appmail.ErrRichTextNotSupported},
		"line break in code":     {[]appmail.RichParagraph{block(appmail.RichCode, 0, 0, text("a"+br+"b"))}, appmail.ErrRichTextNotSupported},
		"unknown block":          {[]appmail.RichParagraph{block(appmail.RichBlock(99), 0, 0, text("x"))}, appmail.ErrRichTextNotSupported},
		"invalid UTF-8":          {[]appmail.RichParagraph{body("a\xffb")}, appmail.ErrRichTextNotSupported},
		"too large":              {[]appmail.RichParagraph{body(strings.Repeat("x", domainmail.MaxOutgoingHTMLBytes))}, domainmail.ErrOutgoingBodyTooLarge},
		"negative quote depth":   {[]appmail.RichParagraph{block(appmail.RichBody, 0, -1, text("x"))}, appmail.ErrRichTextNotSupported},
		"negative list indent":   {[]appmail.RichParagraph{block(appmail.RichNumber, -1, 0, text("x"))}, appmail.ErrRichTextNotSupported},
		"tab in a heading":       {[]appmail.RichParagraph{block(appmail.RichHeading, 1, 0, text("a\tb"))}, appmail.ErrRichTextNotSupported},
		"carriage return inside": {[]appmail.RichParagraph{body("a\rb")}, appmail.ErrRichTextNotSupported},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			if _, err := appmail.NewRichDraftBody(tc.paragraphs); !errors.Is(err, tc.want) {
				t.Fatalf("error = %v, want %v", err, tc.want)
			}
		})
	}
}

func TestParseRichDraftHTMLRefusesWhatTheEditorCannotShow(t *testing.T) {
	t.Parallel()
	graph := serverForms["Graph documented wrapper"]
	for name, raw := range map[string]string{
		"style attribute":                 `<p style="color:red">x</p>`,
		"class attribute":                 `<p class="MsoNormal">x</p>`,
		"id attribute":                    `<p id="a">x</p>`,
		"dir attribute":                   `<p dir="rtl">x</p>`,
		"bold with a style":               `<p><b style="color:red">x</b></p>`,
		"italic with a class":             `<p><i class="x">x</i></p>`,
		"line break with a class":         `<p>x<br class="x">y</p>`,
		"span":                            `<p><span>x</span></p>`,
		"font":                            `<p><font face="Arial">x</font></p>`,
		"div":                             `<div>x</div>`,
		"image":                           `<p>x<img src="https://example.test/a.png"></p>`,
		"inline image":                    `<p><img src="cid:a@example.test"></p>`,
		"table":                           `<table><tr><td>x</td></tr></table>`,
		"checkbox":                        `<ul><li><input type="checkbox" disabled> x</li></ul>`,
		"horizontal rule":                 `<p>x</p><hr>`,
		"superscript":                     `<p>x<sup>2</sup></p>`,
		"iframe":                          `<iframe src="https://example.test"></iframe>`,
		"script":                          `<p>x</p><script>alert(1)</script>`,
		"svg":                             `<p><svg><text>x</text></svg></p>`,
		"comment":                         `<p>x</p><!-- note -->`,
		"comment in a paragraph":          `<p>x<!-- note -->y</p>`,
		"conditional comment":             `<!--[if mso]><p>only Outlook</p><![endif]--><p>x</p>`,
		"style element":                   graphWithHead(`<style>p{margin:0}</style>`) + `<p>x</p></body></html>`,
		"title":                           graphWithHead(`<title>t</title>`) + `<p>x</p></body></html>`,
		"generator meta":                  graphWithHead(`<meta name="Generator" content="Microsoft Exchange Server">`) + `<p>x</p></body></html>`,
		"base element":                    graphWithHead(`<base href="https://example.test/">`) + `<p>x</p></body></html>`,
		"named charset meta":              graphWithHead(`<meta name="x" content="text/html; charset=utf-8">`) + `<p>x</p></body></html>`,
		"refresh meta":                    graphWithHead(`<meta http-equiv="refresh" content="0">`) + `<p>x</p></body></html>`,
		"other content type":              graphWithHead(`<meta http-equiv="Content-Type" content="text/plain; charset=utf-8">`) + `<p>x</p></body></html>`,
		"body attribute":                  `<html><head></head><body dir="ltr"><p>x</p></body></html>`,
		"html attribute":                  `<html lang="en"><head></head><body><p>x</p></body></html>`,
		"doctype with an identifier":      `<!DOCTYPE html PUBLIC "-//W3C//DTD XHTML 1.0 Strict//EN" "x"><p>x</p>`,
		"http link":                       `<p><a href="http://example.test">x</a></p>`,
		"script link":                     `<p><a href="javascript:alert(1)">x</a></p>`,
		"relative link":                   `<p><a href="/a">x</a></p>`,
		"link with a title":               `<p><a href="https://example.test" title="t">x</a></p>`,
		"link with a target":              `<p><a href="https://example.test" target="_blank">x</a></p>`,
		"anchor without a link":           `<p><a name="top">x</a></p>`,
		"empty paragraph":                 `<p></p>`,
		"blank paragraph":                 `<p> </p>`,
		"empty bold":                      `<p>x<b></b></p>`,
		"empty item":                      `<ul><li></li></ul>`,
		"empty list":                      `<ul></ul>`,
		"empty quote":                     `<blockquote></blockquote>`,
		"empty code":                      `<pre><code></code></pre>`,
		"text in the body":                `x<p>y</p>`,
		"text in a quote":                 `<blockquote>x</blockquote>`,
		"text in a list":                  `<ul>x<li>y</li></ul>`,
		"bold in the body":                `<b>x</b>`,
		"line break in the body":          `<p>x</p><br>`,
		"paragraph in an item":            `<ul><li><p>x</p></li></ul>`,
		"text after a nested list":        `<ul><li>a<ul><li>b</li></ul>c</li></ul>`,
		"code in an item":                 `<ul><li>a<pre>b</pre></li></ul>`,
		"adjacent numbered lists":         `<ol><li>a</li></ol><ol><li>b</li></ol>`,
		"adjacent bulleted lists":         `<ul><li>a</li></ul> <ul><li>b</li></ul>`,
		"adjacent nested lists":           `<ul><li>a<ol><li>b</li></ol><ol><li>c</li></ol></li></ul>`,
		"adjacent quotes":                 `<blockquote><p>a</p></blockquote><blockquote><p>b</p></blockquote>`,
		"adjacent code blocks":            `<pre>a</pre><pre>b</pre>`,
		"a skipped level later on":        `<ul><li>a</li><li><ul><li>b</li></ul></li></ul>`,
		"a skipped level of another kind": `<ol><li><ul><li>b</li></ul></li></ol>`,
		// The editor would read these as its own line break (audit of #760).
		"line separator in text":      "<p>a\u2028b</p>",
		"trailing line separator":     "<p>a\u2028</p>",
		"line separator alone":        "<p>\u2028</p>",
		"paragraph separator in text": "<p>a\u2029b</p>",
		"line separator in code":      "<pre>a\u2028b</pre>",
		"paragraph separator in code": "<pre>a\u2029b</pre>",
		// A browser shows a carriage return as a space, not a new line (audit of #760, B3).
		"carriage return in code":         `<pre>a&#13;b</pre>`,
		"carriage return in a code child": `<pre><code>a&#xD;b</code></pre>`,
		// Each would be saved nested in the list before it (audit of #760, B2).
		"skipped level after a list":        `<ul><li>a</li></ul><ol><li><ol><li>b</li></ol></li><li>c</li></ol>`,
		"skipped bullets after numbers":     `<ol><li>one</li></ol><ul><li><ul><li>two</li></ul></li></ul>`,
		"skipped level after a nested list": `<ul><li>a<ol><li>b</li></ol><ul><li><ul><li>c</li></ul></li></ul></li></ul>`,
		"markup in code":                    `<pre><code>a<b>b</b></code></pre>`,
		"code with a language":              `<pre><code class="language-go">x</code></pre>`,
		"text beside code":                  `<pre>a<code>b</code></pre>`,
		"line break attribute":              `<p>a<br class="x">b</p>`,
		"control character":                 `<p>a&#1;b</p>`,
		"object replacement":                `<p>a&#xFFFC;b</p>`,
		"list too deep":                     strings.Repeat("<ul><li>", appmail.MaxRichListIndent+2) + "x",
		"quote too deep":                    strings.Repeat("<blockquote>", appmail.MaxRichQuoteDepth+1) + "<p>x</p>",
		"inline nesting too deep":           "<p>" + strings.Repeat("<b>", 70) + "x</p>",
		"too large":                         "<p>" + strings.Repeat("x", domainmail.MaxOutgoingHTMLBytes) + "</p>",
		"invalid UTF-8":                     "<p>a\xffb</p>",
		"mathml":                            `<p><math><mi>x</mi></math></p>`,
		"form":                              `<form><p>x</p></form>`,
		"meta in the body":                  `<p>x</p><meta charset="utf-8">`,
		"outlook paragraph":                 graph(`<div class="elementToProof" style="font-family: Aptos; font-size: 12pt; color: rgb(0, 0, 0);">Hello</div>`),
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			if got, err := appmail.ParseRichDraftHTML(raw); !errors.Is(err, appmail.ErrDraftNotEditable) {
				t.Fatalf("ParseRichDraftHTML(%q) = %#v, %v; want ErrDraftNotEditable", raw, got, err)
			}
		})
	}
}

func graphWithHead(extra string) string {
	return "<html><head><meta http-equiv=\"Content-Type\" content=\"text/html; charset=utf-8\">" + extra + "</head><body>"
}

func TestParseRichDraftHTMLReadsEquivalentTagsAndShapes(t *testing.T) {
	t.Parallel()
	for name, tc := range map[string]struct {
		raw  string
		want []appmail.RichParagraph
	}{
		"strong, em, del and strike": {
			`<p><strong>a</strong><em>b</em><del>c</del><strike>d</strike></p>`,
			[]appmail.RichParagraph{{Runs: []appmail.RichRun{{Text: "a", Bold: true}, {Text: "b", Italic: true}, {Text: "cd", Strikethrough: true}}}},
		},
		"nested formats in any order": {
			`<p><i><a href="https://example.test"><b>x</b></a></i></p>`,
			[]appmail.RichParagraph{{Runs: []appmail.RichRun{{Text: "x", Bold: true, Italic: true, Link: "https://example.test"}}}},
		},
		"folded whitespace": {
			"<p>\r\n  a \t\r\n b  </p>",
			[]appmail.RichParagraph{body("a b")},
		},
		"code without a code element": {
			"<pre>a\r\n\r\nb\n</pre>",
			[]appmail.RichParagraph{block(appmail.RichCode, 0, 0, text("a")), block(appmail.RichCode, 0, 0), block(appmail.RichCode, 0, 0, text("b"))},
		},
		"a blank HTML document has no paragraphs": {
			"<html><head></head><body>\r\n</body></html>",
			nil,
		},
		"a link host in capitals": {
			`<p><a href="HTTPS://EXAMPLE.test/Path">x</a></p>`,
			[]appmail.RichParagraph{{Runs: []appmail.RichRun{{Text: "x", Link: "https://example.test/Path"}}}},
		},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			got, err := appmail.ParseRichDraftHTML(tc.raw)
			if err != nil || !reflect.DeepEqual(got, tc.want) {
				t.Fatalf("ParseRichDraftHTML() = %#v, %v\nwant %#v", got, err, tc.want)
			}
		})
	}
}

// FuzzRichDraftRoundTrip builds documents from the fuzz input and checks that
// every one a draft keeps reads back the same in every server form.
func FuzzRichDraftRoundTrip(f *testing.F) {
	f.Add([]byte("a  b\x00\x01c"), uint64(1))
	f.Add([]byte(" <&>\u00a0😀\u2028x"), uint64(77))
	f.Add([]byte("\t\t\n"), uint64(12345))
	f.Fuzz(func(t *testing.T, data []byte, shape uint64) {
		paragraphs := fuzzParagraphs(data, shape)
		written, err := appmail.NewRichDraftBody(paragraphs)
		if err != nil {
			return
		}
		for form, wrap := range serverForms {
			got, err := appmail.ParseRichDraftHTML(wrap(written.HTML()))
			if err != nil {
				t.Fatalf("%s: ParseRichDraftHTML(%q) error = %v", form, written.HTML(), err)
			}
			if want := normalizedRich(paragraphs); !reflect.DeepEqual(got, want) {
				t.Fatalf("%s: round trip of %q\n got  %#v\n want %#v", form, written.HTML(), got, want)
			}
		}
	})
}

// FuzzParseRichDraftHTML feeds the parser arbitrary HTML. Whatever it accepts
// must write back to HTML that reads the same, and that a browser shows as it
// shows the raw document (renderedDocument, which shares no code with the
// parser).
func FuzzParseRichDraftHTML(f *testing.F) {
	for _, seed := range []string{
		`<p>a <b>b</b></p>`, `<ul><li>a<ul><li>b</li></ul></li></ul>`, `<blockquote><pre><code>x</code></pre></blockquote>`,
		`<p>x<br><br></p>`, `<p><a href="mailto:a@example.test">m</a></p>`, `<ol><li><ol><li>x</li></ol></li><li>y</li></ol>`,
		`<ul><li>a</li></ul><ol><li><ol><li>b</li></ol></li><li>c</li></ol>`, `<ol><li>one</li></ol><ul><li><ul><li>two</li></ul></li></ul>`,
		`<ul><li>a<ol><li>b</li></ol><ul><li><ul><li>c</li></ul></li></ul></li></ul>`, `<p> a&nbsp; <i>b </i> <br></p><h2>c</h2>`,
		`<pre>a&#13;b</pre>`, `<pre><code>a&#xD;b</code></pre>`,
	} {
		f.Add(seed)
	}
	f.Fuzz(func(t *testing.T, raw string) {
		paragraphs, err := appmail.ParseRichDraftHTML(raw)
		if err != nil || len(paragraphs) == 0 {
			// No paragraphs is an empty plain draft, which the workflow tests cover.
			return
		}
		written, err := appmail.NewRichDraftBody(paragraphs)
		if err != nil {
			t.Fatalf("accepted %q but cannot write it back: %v", raw, err)
		}
		again, err := appmail.ParseRichDraftHTML(written.HTML())
		if err != nil || !reflect.DeepEqual(again, paragraphs) {
			t.Fatalf("accepted %q as %#v, which writes %q and reads back as %#v, %v", raw, paragraphs, written.HTML(), again, err)
		}
		shown, err := renderedDocument(raw)
		if err != nil {
			t.Fatal(err)
		}
		saved, err := renderedDocument(written.HTML())
		if err != nil {
			t.Fatal(err)
		}
		if !reflect.DeepEqual(shown, saved) {
			t.Fatalf("accepted %q, but saving it as %q changes what shows:\n raw   %q\n saved %q", raw, written.HTML(), shown, saved)
		}
	})
}

func fuzzParagraphs(data []byte, shape uint64) []appmail.RichParagraph {
	alphabet := []rune{'a', ' ', ' ', '\u00a0', '&', '<', '😀', 'é', appmail.RichLineBreak, '\t'}
	var out []appmail.RichParagraph
	next := func(n uint64) uint64 {
		v := shape % n
		shape = shape/n ^ (shape * 6364136223846793005) ^ 1442695040888963407
		return v
	}
	for len(data) > 0 && len(out) < 12 {
		p := appmail.RichParagraph{Block: appmail.RichBlock(next(5)), QuoteDepth: int(next(3))}
		switch p.Block {
		case appmail.RichHeading:
			p.Level = 1 + int(next(6))
		case appmail.RichBullet, appmail.RichNumber:
			p.Level = int(next(4))
		}
		for len(data) > 0 && next(4) != 0 {
			n := 1 + int(data[0])%4
			var b strings.Builder
			for i := 0; i < n && len(data) > 0; i++ {
				b.WriteRune(alphabet[int(data[0])%len(alphabet)])
				data = data[1:]
			}
			run := appmail.RichRun{Text: b.String()}
			if p.Block != appmail.RichCode {
				flags := next(64)
				run.Bold, run.Italic, run.Underline = flags&1 != 0, flags&2 != 0, flags&4 != 0
				run.Strikethrough, run.Code = flags&8 != 0, flags&16 != 0
				if flags&32 != 0 {
					run.Link = []string{"https://example.test/a", "mailto:ada@example.test"}[next(2)]
				}
			}
			p.Runs = append(p.Runs, run)
		}
		out = append(out, p)
	}
	return out
}

// normalizedRich is the test's own statement of the form a draft keeps: no-break
// spaces are spaces, empty runs go, neighbouring runs with one format join, and
// no paragraphs is one empty paragraph.
func normalizedRich(paragraphs []appmail.RichParagraph) []appmail.RichParagraph {
	if len(paragraphs) == 0 {
		return []appmail.RichParagraph{{}}
	}
	out := make([]appmail.RichParagraph, 0, len(paragraphs))
	for _, p := range paragraphs {
		var runs []appmail.RichRun
		for _, r := range p.Runs {
			r.Text = strings.ReplaceAll(r.Text, "\u00a0", " ")
			if r.Text == "" {
				continue
			}
			if n := len(runs); n > 0 {
				last := runs[n-1]
				last.Text = r.Text
				if last == r {
					runs[n-1].Text += r.Text
					continue
				}
			}
			runs = append(runs, r)
		}
		p.Runs = runs
		out = append(out, p)
	}
	return out
}

// TestParseRichDraftHTMLWorkStaysLinear bounds the bytes a parse of the
// largest draft allocates. Joining runs by repeated concatenation made the
// many-line-break document allocate hundreds of gigabytes and take 44 s
// (audit of #760). It runs alone, not in parallel, so the count is its own.
func TestParseRichDraftHTMLWorkStaysLinear(t *testing.T) {
	fill := func(open, piece, closing string) string {
		return open + strings.Repeat(piece, (domainmail.MaxOutgoingHTMLBytes-len(open)-len(closing))/len(piece)) + closing
	}
	for name, raw := range map[string]string{
		"line breaks":      fill("<p>", "<br>", "</p>"),
		"bold pieces":      fill("<p>", "<b>a</b>", "</p>"),
		"spaced words":     fill("<p>", "a &nbsp;", "</p>"),
		"paragraphs":       fill("", "<p>a</p>", ""),
		"list items":       fill("<ul>", "<li>a</li>", "</ul>"),
		"lines of code":    fill("<pre>", "a\n", "</pre>"),
		"breaks in a link": fill(`<p><a href="https://example.test">`, "a<br>", "</a></p>"),
	} {
		var before, after runtime.MemStats
		runtime.GC()
		runtime.ReadMemStats(&before)
		if _, err := appmail.ParseRichDraftHTML(raw); err != nil {
			t.Fatalf("%s: %v", name, err)
		}
		runtime.ReadMemStats(&after)
		// Linear work allocates up to about 220 bytes per input byte here. The
		// quadratic join allocated over 100000 times the input.
		if got, limit := after.TotalAlloc-before.TotalAlloc, uint64(256*len(raw)); got > limit {
			t.Errorf("%s: a %d byte draft allocated %d bytes, over %d", name, len(raw), got, limit)
		}
	}
}
