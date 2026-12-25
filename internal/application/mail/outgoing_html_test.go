package mail_test

import (
	"errors"
	"strings"
	"testing"

	appmail "einfach-mail/internal/application/mail"
	domainmail "einfach-mail/internal/domain/mail"
)

func TestSanitizeOutgoingHTMLKeepsAllowlistedFormatting(t *testing.T) {
	t.Parallel()
	const markup = `<h1>Title</h1><p><b>bold</b> <strong>strong</strong> <i>i</i> <em>em</em> <u>u</u> <s>s</s> <del>d</del> ` +
		`<code>code</code><br></p><blockquote>quote</blockquote><ul><li>one</li></ul><ol><li>two</li></ol>` +
		`<pre>pre</pre><hr><div>div</div><h6>six</h6>`
	body, err := appmail.SanitizeOutgoingHTML(markup, "plain")
	if err != nil {
		t.Fatal(err)
	}
	if !body.IsHTML() || body.PlainText() != "plain" {
		t.Fatalf("body = html %v, plain %q", body.IsHTML(), body.PlainText())
	}
	for _, tag := range []string{
		"<h1>", "<b>", "<strong>", "<i>", "<em>", "<u>", "<s>", "<del>", "<code>", "<br>", "<blockquote>",
		"<ul>", "<ol>", "<li>", "<pre>", "<hr>", "<div>", "<h6>", "<p>",
	} {
		if !strings.Contains(body.HTML(), tag) {
			t.Errorf("sanitized html lost %s: %q", tag, body.HTML())
		}
	}
}

func TestSanitizeOutgoingHTMLStripsActiveAndRemoteContent(t *testing.T) {
	t.Parallel()
	tests := []struct {
		name, in string
		absent   []string
		kept     string
	}{
		{"script with its content", `<p>a</p><script>alert(1)</script>`, []string{"script", "alert"}, "<p>a</p>"},
		{"style element with its content", `<style>p{color:red}</style><p>a</p>`, []string{"style", "color"}, "<p>a</p>"},
		{"style attribute", `<p style="color:red">a</p>`, []string{"style", "color"}, "<p>a</p>"},
		{"image", `<p>a<img src="https://example.test/x.png"></p>`, []string{"img", "x.png"}, "<p>a</p>"},
		{"iframe with its content", `<iframe src="https://example.test">inside</iframe><p>a</p>`, []string{"iframe", "inside"}, "<p>a</p>"},
		{"svg with its content", `<svg><circle r="1"/></svg><p>a</p>`, []string{"svg", "circle"}, "<p>a</p>"},
		{"object and embed", `<object data="x">o</object><embed src="x"><p>a</p>`, []string{"object", "embed"}, "<p>a</p>"},
		{"form and input", `<form action="https://example.test"><input name="n"></form><p>a</p>`, []string{"form", "input"}, "<p>a</p>"},
		{"meta and link and base", `<meta http-equiv="refresh" content="0"><link rel="stylesheet" href="x"><base href="https://example.test"><p>a</p>`, []string{"meta", "link", "base"}, "<p>a</p>"},
		{"video and audio", `<video src="x">v</video><audio src="x">au</audio><p>a</p>`, []string{"video", "audio"}, "<p>a</p>"},
		{"button with its content", `<button>BTN</button><p>a</p>`, []string{"button", "BTN"}, "<p>a</p>"},
		{"select with its content", `<select><option>OPT</option></select><p>a</p>`, []string{"select", "OPT"}, "<p>a</p>"},
		{"template with its content", `<template>TPL</template><p>a</p>`, []string{"template", "TPL"}, "<p>a</p>"},
		{"math with its content", `<math>MTH</math><p>a</p>`, []string{"math", "MTH"}, "<p>a</p>"},
		{"canvas with its content", `<canvas>CNV</canvas><p>a</p>`, []string{"canvas", "CNV"}, "<p>a</p>"},
		{"form with its content", `<form>FRM</form><p>a</p>`, []string{"form", "FRM"}, "<p>a</p>"},
		{"class on a span", `<p><span class="x">a</span></p>`, []string{"class"}, "<p><span>a</span></p>"},
		{"attributes on a table", `<table border="1" style="width:9px" onclick="x()"><tr><td colspan="2" bgcolor="red">a</td></tr></table>`, []string{"border", "style", "onclick", "colspan", "bgcolor"}, "<table><tr><td>a</td></tr></table>"},
		{"event handler", `<p onclick="alert(1)">a</p>`, []string{"onclick", "alert"}, "<p>a</p>"},
		{"class and id", `<p class="c" id="i">a</p>`, []string{"class", "id="}, "<p>a</p>"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			body, err := appmail.SanitizeOutgoingHTML(tt.in, "a")
			if err != nil {
				t.Fatal(err)
			}
			for _, absent := range tt.absent {
				if strings.Contains(body.HTML(), absent) {
					t.Errorf("sanitized html still contains %q: %q", absent, body.HTML())
				}
			}
			if !strings.Contains(body.HTML(), tt.kept) {
				t.Errorf("sanitized html = %q, want it to keep %q", body.HTML(), tt.kept)
			}
		})
	}
}

func TestSanitizeOutgoingHTMLLinkPolicy(t *testing.T) {
	t.Parallel()
	tests := []struct {
		name, href string
		kept       bool
	}{
		{"https", "https://example.test/path?q=1", true},
		{"mailto with address", "mailto:alice@example.test", true},
		{"http", "http://example.test", false},
		{"javascript", "javascript:alert(1)", false},
		{"data", "data:text/html,x", false},
		{"userinfo", "https://user:pass@example.test", false},
		{"hostless https", "https:///path", false},
		{"empty mailto", "mailto:", false},
		{"relative", "/path", false},
		{"protocol relative", "//example.test", false},
		{"ftp", "ftp://example.test", false},
		{"file", "file:///etc/passwd", false},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			body, err := appmail.SanitizeOutgoingHTML(`<p><a href="`+tt.href+`">link</a></p>`, "link")
			if err != nil {
				t.Fatal(err)
			}
			hasHref := strings.Contains(body.HTML(), "href=")
			if hasHref != tt.kept {
				t.Fatalf("href kept = %v, want %v: %q", hasHref, tt.kept, body.HTML())
			}
			if !strings.Contains(body.HTML(), "link") {
				t.Fatalf("link text was lost: %q", body.HTML())
			}
		})
	}
}

func TestSanitizeOutgoingHTMLBounds(t *testing.T) {
	t.Parallel()
	over := strings.Repeat("a", domainmail.MaxOutgoingHTMLBytes+1)
	if _, err := appmail.SanitizeOutgoingHTML(over, "x"); !errors.Is(err, domainmail.ErrOutgoingBodyTooLarge) {
		t.Fatalf("oversized raw html err = %v", err)
	}
	if _, err := appmail.SanitizeOutgoingHTML("<p>x</p>", over); !errors.Is(err, domainmail.ErrOutgoingBodyTooLarge) {
		t.Fatalf("oversized plain text err = %v", err)
	}
	atLimit := strings.Repeat("a", domainmail.MaxOutgoingHTMLBytes)
	if _, err := appmail.SanitizeOutgoingHTML(atLimit, atLimit); err != nil {
		t.Fatalf("a body at the limit err = %v", err)
	}
	// "&" grows to "&amp;" when sanitized, so the input fits raw and overflows after.
	growing := strings.Repeat("&", 500_000)
	if len(growing) > domainmail.MaxOutgoingHTMLBytes {
		t.Fatal("test input must fit the raw bound")
	}
	if _, err := appmail.SanitizeOutgoingHTML(growing, "x"); !errors.Is(err, domainmail.ErrOutgoingBodyTooLarge) {
		t.Fatalf("html that grows past the bound when sanitized err = %v", err)
	}
}

func TestSanitizeOutgoingHTMLBoundsRawInputBeforeSanitizing(t *testing.T) {
	t.Parallel()
	// The markup sanitizes to nothing, so only the raw-input bound can refuse it.
	raw := "<script>" + strings.Repeat("a", domainmail.MaxOutgoingHTMLBytes) + "</script>"
	if _, err := appmail.SanitizeOutgoingHTML(raw, "x"); !errors.Is(err, domainmail.ErrOutgoingBodyTooLarge) {
		t.Fatalf("oversized raw html that sanitizes to nothing err = %v", err)
	}
}

func TestSanitizeOutgoingHTMLLinkKeepsOnlyHref(t *testing.T) {
	t.Parallel()
	body, err := appmail.SanitizeOutgoingHTML(`<a href="https://example.test" style="color:red">link</a>`, "link")
	if err != nil {
		t.Fatal(err)
	}
	const want = `<a href="https://example.test">link</a>`
	if body.HTML() != want {
		t.Fatalf("html = %q, want %q", body.HTML(), want)
	}
}

func TestSanitizeOutgoingHTMLPlainTextCompanion(t *testing.T) {
	t.Parallel()
	body, err := appmail.SanitizeOutgoingHTML("<p>Hello</p>", "A\uFFFCB")
	if err != nil {
		t.Fatal(err)
	}
	if body.PlainText() != "AB" {
		t.Fatalf("plain = %q, want the object replacement character stripped", body.PlainText())
	}

	fallback, err := appmail.SanitizeOutgoingHTML("<p>Hello <b>world</b></p><p>Bye</p>", " \uFFFC \n")
	if err != nil {
		t.Fatal(err)
	}
	if fallback.PlainText() != "Hello world\n\nBye" {
		t.Fatalf("fallback plain = %q", fallback.PlainText())
	}

	empty, err := appmail.SanitizeOutgoingHTML("", "  ")
	if err != nil {
		t.Fatal(err)
	}
	if empty.HTML() != "" || empty.PlainText() != "  " {
		t.Fatalf("an empty body derived text from nothing: html %q plain %q", empty.HTML(), empty.PlainText())
	}
}

func TestSanitizeOutgoingHTMLRejectsInvalidUTF8(t *testing.T) {
	t.Parallel()
	if _, err := appmail.SanitizeOutgoingHTML("<p>x</p>", "\xff"); !errors.Is(err, domainmail.ErrInvalidOutgoingBody) {
		t.Fatalf("err = %v, want ErrInvalidOutgoingBody", err)
	}
}

func FuzzSanitizeOutgoingHTMLNeverEmitsActiveContent(f *testing.F) {
	for _, seed := range []string{
		`<script>x</script>`,
		`<a href="javascript:x">l</a><a href="https:">l</a>`,
		`<img src=x onerror=alert(1)>`,
		`<table dir="rtl" onclick="x"><tr><td dir="auto" style="x">a</td></tr></table>`,
		`<p dir="javascript:x">a</p><span dir="rtl">b</span><a dir="rtl" href="https://example.test">c</a>`,
		`<div dir="rtl&#x22; onclick=&#x22;x">a</div>`,
		`<<script>script>x<</script>/script>`,
		`<ol start="3" reversed type="a"><li value="9" start="2">a</li></ol><ul start="1"><li>b</li></ul>`,
	} {
		f.Add(seed)
	}
	f.Fuzz(func(t *testing.T, raw string) {
		body, err := appmail.SanitizeOutgoingHTML(raw, "plain")
		if err != nil {
			return
		}
		assertOnlyAllowedMarkup(t, body.HTML())
	})
}
