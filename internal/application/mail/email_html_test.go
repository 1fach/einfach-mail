package mail_test

import (
	"fmt"
	"regexp"
	"strings"
	"testing"

	"golang.org/x/net/html"

	appmail "einfach-mail/internal/application/mail"
	domainmail "einfach-mail/internal/domain/mail"
	"einfach-mail/internal/domain/shared/redacttest"
)

func sanitize(t *testing.T, raw string) appmail.SanitizedEmailHTML {
	t.Helper()
	display := appmail.PrepareMessageBodyForDisplay(domainmail.NewMessageBody(domainmail.BodyTypeHTML, raw))
	sanitized, ok := display.HTML()
	if !ok || display.Kind() != appmail.DisplaySanitizedHTML {
		t.Fatalf("PrepareMessageBodyForDisplay() kind = %v, want SanitizedHTML", display.Kind())
	}
	return sanitized
}

func TestSanitizerRemovesActiveContent(t *testing.T) {
	t.Parallel()
	tests := []struct {
		name      string
		raw       string
		forbidden []string
		keep      string
	}{
		{"script", `<p>keep</p><script>alert("x")</script>`, []string{"script", "alert"}, "<p>keep</p>"},
		{"style", `<style>body{display:none}</style><p>keep</p>`, []string{"style", "display"}, "<p>keep</p>"},
		{"inline style", `<p style="position:fixed">keep</p>`, []string{"style", "fixed"}, "<p>keep</p>"},
		{"event handler", `<p onclick="steal()">keep</p><a href="https://example.test" onmouseover="x()">l</a>`, []string{"onclick", "onmouseover", "steal"}, "keep"},
		{"iframe", `<iframe src="https://example.test/frame">inside</iframe><p>keep</p>`, []string{"iframe", "inside", "frame"}, "<p>keep</p>"},
		{"svg", `<svg onload="x()"><text>vector</text></svg><p>keep</p>`, []string{"svg", "vector", "onload"}, "<p>keep</p>"},
		{"math", `<math><mi>hidden</mi></math><p>keep</p>`, []string{"math", "hidden"}, "<p>keep</p>"},
		{"form", `<form action="https://example.test"><input value="secret"></form><p>keep</p>`, []string{"form", "input", "secret"}, "<p>keep</p>"},
		{"unclosed void elements", `<input value="secret"><embed src="https://example.test/e"><p>keep</p>`, []string{"input", "embed", "secret"}, "<p>keep</p>"},
		{"title", `<title>page title</title><p>keep</p>`, []string{"title"}, "<p>keep</p>"},
		{"remote image", `<img src="https://tracker.example.test/pixel.gif"><p>keep</p>`, []string{"img", "tracker", "pixel"}, "<p>keep</p>"},
		{"data image", `<img src="data:image/png;base64,AAAA"><p>keep</p>`, []string{"img", "data:"}, "<p>keep</p>"},
		{"css background", `<div background="https://tracker.example.test/bg.png">keep</div>`, []string{"background", "tracker"}, "keep"},
		{"meta refresh", `<meta http-equiv="refresh" content="0;url=https://example.test"><p>keep</p>`, []string{"meta", "refresh"}, "<p>keep</p>"},
		{"base", `<base href="https://example.test/"><p>keep</p>`, []string{"base"}, "<p>keep</p>"},
		{"link stylesheet", `<link rel="stylesheet" href="https://example.test/s.css"><p>keep</p>`, []string{"stylesheet", "s.css"}, "<p>keep</p>"},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			t.Parallel()
			got := sanitize(t, test.raw).HTML()
			for _, forbidden := range test.forbidden {
				if strings.Contains(strings.ToLower(got), forbidden) {
					t.Errorf("sanitized HTML %q contains %q", got, forbidden)
				}
			}
			if !strings.Contains(got, test.keep) {
				t.Errorf("sanitized HTML %q lost %q", got, test.keep)
			}
		})
	}
}

func TestSanitizerAllowsOnlyHTTPSAndMailtoLinks(t *testing.T) {
	t.Parallel()
	raw := `<a href="javascript:alert(1)">js</a>` +
		`<a href="JaVaScRiPt:alert(1)">mixed</a>` +
		`<a href="data:text/html,<script>x</script>">data</a>` +
		`<a href="http://plain.example.test/">http</a>` +
		`<a href="vbscript:x">vb</a>` +
		`<a href="/relative">relative</a>` +
		`<a href="https://Safe.Example.test/path?q=1">safe</a>` +
		`<a href="mailto:someone@example.test">mail</a>`
	sanitized := sanitize(t, raw)
	got := sanitized.HTML()
	for _, forbidden := range []string{"javascript", "JaVaScRiPt", "data:", "http://", "vbscript", "/relative"} {
		if strings.Contains(got, forbidden) {
			t.Errorf("sanitized HTML %q contains %q", got, forbidden)
		}
	}
	links := sanitized.ExternalLinks()
	if len(links) != 2 {
		t.Fatalf("ExternalLinks() = %d links, want 2", len(links))
	}
	if links[0].URL() != "https://safe.example.test/path?q=1" || links[0].Host() != "safe.example.test" {
		t.Errorf("https link = %q host %q", links[0].URL(), links[0].Host())
	}
	if links[1].URL() != "mailto:someone@example.test" || links[1].Host() != "" {
		t.Errorf("mailto link = %q host %q", links[1].URL(), links[1].Host())
	}
	if sanitized.ExternalLinksOmitted() {
		t.Error("ExternalLinksOmitted() = true for 2 links")
	}
}

func TestSanitizerBoundsExternalLinks(t *testing.T) {
	t.Parallel()
	var raw strings.Builder
	for index := range 150 {
		fmt.Fprintf(&raw, `<a href="https://example.test/%d">l</a>`, index)
		fmt.Fprintf(&raw, `<a href="https://example.test/%d">duplicate</a>`, index)
	}
	sanitized := sanitize(t, raw.String())
	if got := len(sanitized.ExternalLinks()); got != 100 {
		t.Fatalf("ExternalLinks() = %d, want 100", got)
	}
	if !sanitized.ExternalLinksOmitted() {
		t.Fatal("ExternalLinksOmitted() = false with 150 distinct links")
	}
}

func TestPlainTextBodyIsKeptAsText(t *testing.T) {
	t.Parallel()
	display := appmail.PrepareMessageBodyForDisplay(
		domainmail.NewMessageBody(domainmail.BodyTypeText, "<script>not markup</script>"),
	)
	text, ok := display.PlainText()
	if !ok || display.Kind() != appmail.DisplayPlainText || text != "<script>not markup</script>" {
		t.Fatalf("PlainText() = %q, %t, kind %v", text, ok, display.Kind())
	}
	if _, isHTML := display.HTML(); isHTML {
		t.Fatal("plain text body exposes HTML")
	}
}

func TestOversizedHTMLIsRefused(t *testing.T) {
	t.Parallel()
	raw := strings.Repeat("a", 8*1024*1024+1)
	display := appmail.PrepareMessageBodyForDisplay(domainmail.NewMessageBody(domainmail.BodyTypeHTML, raw))
	if display.Kind() != appmail.DisplayHTMLTooLarge {
		t.Fatalf("Kind() = %v, want HTMLTooLarge", display.Kind())
	}
	if _, ok := display.HTML(); ok {
		t.Fatal("HTMLTooLarge exposes HTML")
	}
}

func TestSanitizedHTMLAboveLimitFallsBackToBoundedText(t *testing.T) {
	t.Parallel()
	// Escaping grows each quote to five bytes, so the sanitized output
	// passes the 8 MiB rich-render limit while the raw input does not.
	raw := `<p onclick="x()">` + strings.Repeat(`"`, 2*1024*1024) + `</p><script>secret()</script>`
	display := appmail.PrepareMessageBodyForDisplay(domainmail.NewMessageBody(domainmail.BodyTypeHTML, raw))
	if display.Kind() != appmail.DisplayPlainTextFallback {
		t.Fatalf("Kind() = %v, want PlainTextFallback", display.Kind())
	}
	fallback, ok := display.HTML()
	if !ok {
		t.Fatal("fallback exposes no HTML")
	}
	got := fallback.HTML()
	if !strings.HasPrefix(got, "<pre>") || !strings.HasSuffix(got, "</pre>") {
		t.Fatalf("fallback is not wrapped in <pre>: %.40q", got)
	}
	inner := strings.TrimSuffix(strings.TrimPrefix(got, "<pre>"), "</pre>")
	if strings.ContainsAny(inner, `<>"`) {
		t.Fatal("fallback text is not escaped")
	}
	if len(got) > 8*1024*1024/128*5+len("<pre></pre>") {
		t.Fatalf("fallback length %d exceeds the text bound", len(got))
	}
	if strings.Contains(got, "secret") || strings.Contains(got, "onclick") {
		t.Fatal("fallback kept removed content")
	}
	if len(fallback.ExternalLinks()) != 0 {
		t.Fatal("fallback exposes links")
	}
}

func TestFallbackTextOfAHugeBodyListsItemsAndLaysOutTableRows(t *testing.T) {
	t.Parallel()
	// The quotes grow to five bytes each, so the sanitized body passes the render
	// limit and the reader shows its start as text.
	raw := `<ul><li>one</li><li>two<ul><li>in</li></ul></li></ul>` +
		`<table><tr><th>Name</th><th>Amount</th></tr><tr><td>Ana</td><td>10</td></tr></table><p>` +
		strings.Repeat(`"`, 2*1024*1024) + `</p>`
	display := appmail.PrepareMessageBodyForDisplay(domainmail.NewMessageBody(domainmail.BodyTypeHTML, raw))
	if display.Kind() != appmail.DisplayPlainTextFallback {
		t.Fatalf("Kind() = %v, want PlainTextFallback", display.Kind())
	}
	fallback, _ := display.HTML()
	const want = "<pre>- one\n- two\n  - in\n\nName | Amount\nAna | 10\n\n&#34;"
	if !strings.HasPrefix(fallback.HTML(), want) {
		t.Errorf("fallback = %.120q, want it to start with %q", fallback.HTML(), want)
	}
}

func TestAllowedExternalMessageURLRevalidates(t *testing.T) {
	t.Parallel()
	tests := []struct {
		href string
		want string
		ok   bool
	}{
		{"https://example.test/a", "https://example.test/a", true},
		{"  HTTPS://EXAMPLE.test/A  ", "https://example.test/A", true},
		{"mailto:person@example.test", "mailto:person@example.test", true},
		{"http://example.test/", "", false},
		{"javascript:alert(1)", "", false},
		{"https://user:pass@example.test/", "", false},
		{"https:///no-host", "", false},
		{"https:opaque", "", false},
		{"mailto:", "", false},
		{"file:///etc/passwd", "", false},
		{"/relative", "", false},
		{"://bad", "", false},
	}
	for _, test := range tests {
		t.Run(test.href, func(t *testing.T) {
			t.Parallel()
			link, ok := appmail.AllowedExternalMessageURL(test.href)
			if ok != test.ok || link.URL() != test.want {
				t.Fatalf("AllowedExternalMessageURL(%q) = %q, %t; want %q, %t", test.href, link.URL(), ok, test.want, test.ok)
			}
		})
	}
}

func TestDisplayValuesRedactContent(t *testing.T) {
	t.Parallel()
	const marker = "private-marker"
	raw := `<p>` + marker + `</p><a href="https://` + marker + `.example.test/">l</a>`
	display := appmail.PrepareMessageBodyForDisplay(domainmail.NewMessageBody(domainmail.BodyTypeHTML, raw))
	sanitized, _ := display.HTML()
	redacttest.AssertHides(t, display, marker)
	redacttest.AssertHides(t, sanitized, marker)
	redacttest.AssertHides(t, sanitized.ExternalLinks()[0], marker)
	text := appmail.PrepareMessageBodyForDisplay(domainmail.NewMessageBody(domainmail.BodyTypeText, marker))
	redacttest.AssertHides(t, text, marker)
}

func FuzzSanitizerNeverEmitsActiveContent(f *testing.F) {
	for _, seed := range []string{
		`<script>x</script>`,
		`<a href="javascript:x">l</a>`,
		`<img src=x onerror=alert(1)>`,
		`<svg><script>x</script></svg>`,
		`<<script>script>x<</script>/script>`,
		`<a href="java&#x09;script:x">l</a>`,
		`<table dir="rtl" onclick="x"><tr><td dir="auto" style="x">a</td></tr></table>`,
		`<p dir="javascript:x">a</p><span dir="rtl">b</span><a dir="rtl" href="https://example.test">c</a>`,
		`<div dir="rtl&#x22; onclick=&#x22;x">a</div>`,
		`<ol start="3" reversed type="a"><li value="9" start="2">a</li></ol><ul start="1"><li>b</li></ul>`,
	} {
		f.Add(seed)
	}
	f.Fuzz(func(t *testing.T, raw string) {
		display := appmail.PrepareMessageBodyForDisplay(domainmail.NewMessageBody(domainmail.BodyTypeHTML, raw))
		sanitized, ok := display.HTML()
		if !ok {
			return
		}
		assertOnlyAllowedMarkup(t, sanitized.HTML())
		for _, link := range sanitized.ExternalLinks() {
			if _, allowed := appmail.AllowedExternalMessageURL(link.URL()); !allowed {
				t.Fatal("exposed link fails revalidation")
			}
		}
	})
}

var inertTags = map[string]bool{
	"a": true, "b": true, "blockquote": true, "br": true, "caption": true, "code": true,
	"dd": true, "del": true, "div": true, "dl": true, "dt": true, "em": true, "h1": true,
	"h2": true, "h3": true, "h4": true, "h5": true, "h6": true, "hr": true, "i": true,
	"ins": true, "kbd": true, "li": true, "ol": true, "p": true, "pre": true, "q": true,
	"s": true, "small": true, "span": true, "strong": true, "sub": true, "sup": true,
	"table": true, "tbody": true, "td": true, "tfoot": true, "th": true, "thead": true,
	"tr": true, "u": true, "ul": true,
}

// directionTags are the block elements that may carry dir, and directionValues
// the only values it may hold.
var (
	directionTags = map[string]bool{
		"blockquote": true, "caption": true, "dd": true, "div": true, "dl": true, "dt": true,
		"h1": true, "h2": true, "h3": true, "h4": true, "h5": true, "h6": true, "li": true,
		"ol": true, "p": true, "pre": true, "table": true, "td": true, "th": true, "ul": true,
	}
	directionValues = map[string]bool{"ltr": true, "rtl": true, "auto": true}
	listStartValue  = regexp.MustCompile(`^[0-9]{1,6}$`)
)

func assertOnlyAllowedMarkup(t *testing.T, fragment string) {
	t.Helper()
	tokenizer := html.NewTokenizer(strings.NewReader(fragment))
	for {
		switch tokenizer.Next() {
		case html.ErrorToken:
			return
		case html.StartTagToken, html.SelfClosingTagToken:
			token := tokenizer.Token()
			if !inertTags[token.Data] {
				t.Fatalf("sanitized output contains <%s>", token.Data)
			}
			for _, attribute := range token.Attr {
				switch {
				case token.Data == "a" && attribute.Key == "href":
					if _, allowed := appmail.AllowedExternalMessageURL(attribute.Val); !allowed {
						t.Fatal("sanitized output contains a disallowed href")
					}
				case attribute.Key == "dir" && directionTags[token.Data] && directionValues[strings.ToLower(attribute.Val)]:
				case attribute.Key == "start" && token.Data == "ol" && listStartValue.MatchString(attribute.Val):
				default:
					t.Fatalf("sanitized output contains attribute %s=%q on <%s>", attribute.Key, attribute.Val, token.Data)
				}
			}
		}
	}
}
