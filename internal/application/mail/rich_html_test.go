package mail_test

import (
	"context"
	"regexp"
	"strconv"
	"strings"
	"testing"

	"golang.org/x/net/html"

	appmail "einfach-mail/internal/application/mail"
	domainmail "einfach-mail/internal/domain/mail"
	"einfach-mail/internal/domain/shared/redacttest"
)

func prepareRich(raw string) appmail.MessageHTMLForDisplay {
	return appmail.PrepareMessageHTMLForDisplay(domainmail.NewMessageBody(domainmail.BodyTypeHTML, raw))
}

func sanitizeRich(t *testing.T, raw string) appmail.SanitizedRichHTML {
	t.Helper()
	display := prepareRich(raw)
	rich, ok := display.HTML()
	if !ok || display.Kind() != appmail.RichHTMLAvailable {
		t.Fatalf("PrepareMessageHTMLForDisplay() kind = %v, want RichHTMLAvailable", display.Kind())
	}
	return rich
}

func TestRichSanitizerRemovesActiveAndRemoteContent(t *testing.T) {
	t.Parallel()
	tests := []struct {
		name      string
		raw       string
		forbidden []string
	}{
		{"script", `<script>alert("x")</script>`, []string{"script", "alert"}},
		{"iframe", `<iframe src="https://example.test/frame">inside</iframe>`, []string{"iframe", "inside"}},
		{"object", `<object data="https://example.test/o">fallback</object>`, []string{"object", "fallback"}},
		{"embed", `<embed src="https://example.test/e">`, []string{"embed"}},
		{"form", `<form action="https://example.test"><input value="secret"></form>`, []string{"form", "input", "secret"}},
		{"svg", `<svg onload="x()"><text>vector</text></svg>`, []string{"svg", "vector", "onload"}},
		{"math", `<math><mi>hidden</mi></math>`, []string{"math", "hidden"}},
		{"style element", `<style>p{color:red}</style>`, []string{"<style", "color:red"}},
		{"event handler", `<div onclick="steal()" onmouseover="x()">t</div>`, []string{"onclick", "onmouseover", "steal"}},
		{"meta", `<meta http-equiv="refresh" content="0;url=https://example.test">`, []string{"meta", "refresh"}},
		{"base", `<base href="https://example.test/">`, []string{"base"}},
		{"link", `<link rel="stylesheet" href="https://example.test/s.css">`, []string{"stylesheet", "s.css"}},
		{"remote image", `<img src="https://tracker.example.test/pixel.gif">`, []string{"img", "tracker"}},
		{"data image", `<img src="data:image/png;base64,AAAA">`, []string{"img", "data:"}},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			t.Parallel()
			got := sanitizeRich(t, test.raw+`<p>keep</p>`).Fragment()
			for _, forbidden := range test.forbidden {
				if strings.Contains(strings.ToLower(got), forbidden) {
					t.Errorf("sanitized HTML %q contains %q", got, forbidden)
				}
			}
			if !strings.Contains(got, "<p>keep</p>") {
				t.Errorf("sanitized HTML %q lost the safe paragraph", got)
			}
		})
	}
}

func TestRichSanitizerRemovesDangerousCSS(t *testing.T) {
	t.Parallel()
	tests := []struct {
		name      string
		style     string
		forbidden string
	}{
		{"position", "position:fixed", "position"},
		{"z-index", "z-index:9999", "z-index"},
		{"background-image", "background-image:url(https://tracker.example.test/a.png)", "url"},
		{"background url", "background:url(https://tracker.example.test/a.png)", "url"},
		{"expression", "width:expression(alert(1))", "expression"},
		{"escaped url", `background:\75rl(https://tracker.example.test/a.png)`, "tracker"},
		{"import", "color:@import 'https://example.test/x.css'", "import"},
		{"behavior", "behavior:url(x.htc)", "behavior"},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			t.Parallel()
			got := sanitizeRich(t, `<p style="`+test.style+`">keep</p>`).Fragment()
			if strings.Contains(strings.ToLower(got), test.forbidden) {
				t.Errorf("sanitized HTML %q contains %q", got, test.forbidden)
			}
			if !strings.Contains(got, "keep") {
				t.Errorf("sanitized HTML %q lost the text", got)
			}
		})
	}
}

func TestRichSanitizerKeepsSafeEmailFormatting(t *testing.T) {
	t.Parallel()
	raw := `<table width="600" cellpadding="4" border="0"><tr><td bgcolor="#f0f0f0" colspan="2" rowspan="1" ` +
		`style="color: #333333; background-color: #ffffff; padding: 8px; border-radius: 6px">cell</td></tr></table>` +
		`<font color="red" size="3" face="Arial">font</font>` +
		`<a href="https://example.test/path">secure</a><a href="mailto:someone@example.test">mail</a>` +
		`<a href="http://plain.example.test/">plain</a><a href="javascript:alert(1)">js</a>`
	got := sanitizeRich(t, raw).Fragment()
	for _, want := range []string{
		"<table", `bgcolor="#f0f0f0"`, `colspan="2"`, `rowspan="1"`, "color: #333333", "background-color: #ffffff",
		"padding: 8px", "border-radius: 6px", `<font color="red" size="3" face="Arial">`,
		`href="https://example.test/path"`, `href="mailto:someone@example.test"`,
	} {
		if !strings.Contains(got, want) {
			t.Errorf("sanitized HTML %q lost %q", got, want)
		}
	}
	for _, forbidden := range []string{"http://", "javascript"} {
		if strings.Contains(got, forbidden) {
			t.Errorf("sanitized HTML %q contains %q", got, forbidden)
		}
	}
}

func TestRichHTMLFitsFixedDesktopWidthsToThePane(t *testing.T) {
	t.Parallel()
	tests := []struct {
		name, raw, want string
	}{
		{"table width attribute", `<table width="640"><tr><td>x</td></tr></table>`,
			`<table style="width: 100%; max-width: 640px">`},
		{"table width and min-width style", `<table style="width: 600px; min-width: 600px; color: #111111">`,
			`<table style="color: #111111; width: 100%; max-width: 600px">`},
		{"percent table width kept", `<table width="100%"><tr><td>x</td></tr></table>`,
			`<table width="100%">`},
		{"cell pixel widths dropped", `<table><tr><td width="480" style="width: 480px; padding: 4px">x</td></tr></table>`,
			`<td style="padding: 4px">`},
		{"cell percent width kept", `<table><tr><td width="50%">x</td></tr></table>`,
			`<td width="50%">`},
		{"div min-width dropped", `<div style="min-width: 640px">x</div>`,
			`<div>x</div>`},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			if got := sanitizeRich(t, tt.raw).Fragment(); !strings.Contains(got, tt.want) {
				t.Errorf("fragment %q does not contain %q", got, tt.want)
			}
		})
	}
}

func TestRichHTMLReportsBlockedRemoteImages(t *testing.T) {
	t.Parallel()
	tests := []struct {
		raw  string
		want bool
	}{
		{`<p>text</p>`, false},
		{`<img alt="no source">`, false},
		{`<img src="">`, false},
		{`<img src="https://tracker.example.test/pixel.gif">`, true},
		{`<IMG SRC="cid:part1"/>`, true},
	}
	for _, test := range tests {
		if got := sanitizeRich(t, test.raw).RemoteImagesBlocked(); got != test.want {
			t.Errorf("RemoteImagesBlocked(%q) = %t, want %t", test.raw, got, test.want)
		}
	}
}

func TestRichHTMLDocumentWrapsFragmentUnderStrictCSP(t *testing.T) {
	t.Parallel()
	rich := sanitizeRich(t, `<p>synthetic body</p>`)
	tests := []struct {
		appearance appmail.RichHTMLAppearance
		outer      string
		other      string
	}{
		{appmail.RichHTMLLight, "#FFFFFF", "#1F2125"},
		{appmail.RichHTMLDark, "#1F2125", "#FFFFFF"},
	}
	for _, test := range tests {
		doc := rich.Document(test.appearance)
		for _, want := range []string{
			`<meta http-equiv="Content-Security-Policy" content="default-src 'none'; script-src 'none';`,
			"img-src 'none'", "style-src 'unsafe-inline'",
			`<div class="einfach-email-canvas"><p>synthetic body</p></div>`,
			"html, body { margin: 0; padding: 0; background: " + test.outer + "; }",
			".einfach-email-canvas a { color: #1559C4; text-decoration: underline; }",
		} {
			if !strings.Contains(doc, want) {
				t.Errorf("Document(%v) lacks %q", test.appearance, want)
			}
		}
		if strings.Contains(doc, "padding: 0; background: "+test.other+"; }") {
			t.Errorf("Document(%v) uses the other palette %q", test.appearance, test.other)
		}
	}
}

func TestRichHTMLRefusesPlainTextAndOversizedBodies(t *testing.T) {
	t.Parallel()
	text := appmail.PrepareMessageHTMLForDisplay(domainmail.NewMessageBody(domainmail.BodyTypeText, "plain"))
	if text.Kind() != appmail.RichHTMLNotHTML {
		t.Fatalf("plain text Kind() = %v, want RichHTMLNotHTML", text.Kind())
	}
	raw := prepareRich(strings.Repeat("a", 8*1024*1024+1))
	// Escaping grows each quote to five bytes, so only the output is oversized.
	expanded := prepareRich(`<p>` + strings.Repeat(`"`, 2*1024*1024) + `</p>`)
	for _, display := range []appmail.MessageHTMLForDisplay{raw, expanded} {
		if display.Kind() != appmail.RichHTMLTooLarge {
			t.Fatalf("Kind() = %v, want RichHTMLTooLarge", display.Kind())
		}
		if _, ok := display.HTML(); ok {
			t.Fatal("RichHTMLTooLarge exposes HTML")
		}
	}
}

func TestRichHTMLValuesRedactContent(t *testing.T) {
	t.Parallel()
	const marker = "private-marker"
	display := prepareRich(`<p>` + marker + `</p>`)
	rich, _ := display.HTML()
	redacttest.AssertHides(t, display, marker)
	redacttest.AssertHides(t, rich, marker)
}

func TestLoadMessageHTMLReadsRawBodyWithoutStoringSanitizedOutput(t *testing.T) {
	t.Parallel()
	f := newMailFixture(t).synced(t)
	const raw = `<p>synthetic</p><script>x()</script>`
	f.provider.Body = domainmail.NewMessageBody(domainmail.BodyTypeHTML, raw)

	for range 2 {
		display, err := f.workflow.LoadMessageHTML(context.Background(), f.inbox, f.message)
		if err != nil {
			t.Fatalf("LoadMessageHTML() error = %v", err)
		}
		rich, ok := display.HTML()
		if !ok || rich.Fragment() != "<p>synthetic</p>" {
			t.Fatalf("LoadMessageHTML() fragment = %q, %t", rich.Fragment(), ok)
		}
	}
	if got := f.provider.Count("FetchMessageBody"); got != 1 {
		t.Fatalf("FetchMessageBody calls = %d, want 1", got)
	}
	_, body, _ := f.cache.Entry(f.inbox, f.message)
	if cached, ok := body.Get(); !ok || cached.Content() != raw {
		t.Fatal("cache does not hold the raw provider body")
	}
}

func FuzzRichHTMLSanitizerNeverEmitsActiveOrRemoteContent(f *testing.F) {
	for _, seed := range []string{
		`<script>x</script>`,
		`<a href="javascript:x">l</a>`,
		`<img src=x onerror=alert(1)>`,
		`<p style="background:url(https://t.example.test/p)">x</p>`,
		`<p style="color:red;position:fixed">x</p>`,
		`<div style="width:expr\65ssion(x)">x</div>`,
		`<table bgcolor="red"><tr><td style="padding:4px">x</td></tr></table>`,
		`<svg><style>@import "x"</style></svg>`,
	} {
		f.Add(seed)
	}
	f.Fuzz(func(t *testing.T, raw string) {
		rich, ok := prepareRich(raw).HTML()
		if !ok {
			return
		}
		assertOnlyRichMarkup(t, rich.Fragment())
		for _, link := range rich.ExternalLinks() {
			if _, allowed := appmail.AllowedExternalMessageURL(link.URL()); !allowed {
				t.Fatal("exposed link fails revalidation")
			}
		}
	})
}

var forbiddenRichTags = map[string]bool{
	"script": true, "style": true, "iframe": true, "object": true, "embed": true, "form": true,
	"input": true, "svg": true, "img": true, "math": true, "meta": true, "base": true,
	"link": true, "template": true, "textarea": true, "noscript": true,
}

var unsafeStyleFragments = []string{
	"url", "expression", "import", "javascript", "behavior", "binding", "\\", "@", "/*", "<", ">",
	"http:", "https:", "data:",
}

var forbiddenStyleProperties = map[string]bool{
	"position": true, "z-index": true, "content": true, "background-image": true,
	"transform": true, "filter": true, "cursor": true, "pointer-events": true,
}

// assertOnlyRichMarkup fails on any forbidden tag, event handler,
// disallowed link, or style declaration that could load or run content.
func assertOnlyRichMarkup(t *testing.T, fragment string) {
	t.Helper()
	tokenizer := html.NewTokenizer(strings.NewReader(fragment))
	for {
		switch tokenizer.Next() {
		case html.ErrorToken:
			return
		case html.StartTagToken, html.SelfClosingTagToken:
			token := tokenizer.Token()
			if forbiddenRichTags[token.Data] {
				t.Fatalf("sanitized output contains <%s>", token.Data)
			}
			for _, attribute := range token.Attr {
				switch {
				case strings.HasPrefix(attribute.Key, "on"):
					t.Fatalf("sanitized output contains handler %s", attribute.Key)
				case attribute.Key == "href":
					if _, allowed := appmail.AllowedExternalMessageURL(attribute.Val); !allowed {
						t.Fatal("sanitized output contains a disallowed href")
					}
				case attribute.Key == "src":
					t.Fatalf("sanitized output contains src on <%s>", token.Data)
				case attribute.Key == "style":
					lower := strings.ToLower(decodeCSSHexEscapes(attribute.Val))
					for _, unsafe := range unsafeStyleFragments {
						if strings.Contains(lower, unsafe) {
							t.Fatalf("sanitized style %q contains %q", attribute.Val, unsafe)
						}
					}
					for _, declaration := range strings.Split(lower, ";") {
						property, _, _ := strings.Cut(declaration, ":")
						if forbiddenStyleProperties[strings.TrimSpace(property)] {
							t.Fatalf("sanitized style %q sets %q", attribute.Val, property)
						}
					}
				}
			}
		}
	}
}

var cssHexEscape = regexp.MustCompile(`\\[0-9a-fA-F]{1,6}\s?`)

// decodeCSSHexEscapes resolves hex escapes as a browser would, so the
// style check sees what WebKit parses. Other escapes keep their backslash.
func decodeCSSHexEscapes(value string) string {
	return cssHexEscape.ReplaceAllStringFunc(value, func(escape string) string {
		code, err := strconv.ParseUint(strings.TrimSpace(escape[1:]), 16, 32)
		if err != nil {
			return escape
		}
		return string(rune(code))
	})
}
