package mail

import (
	"fmt"
	"regexp"
	"strings"
	"sync"

	"github.com/microcosm-cc/bluemonday"
	nethtml "golang.org/x/net/html"
	"golang.org/x/net/html/atom"

	domainmail "einfach-mail/internal/domain/mail"
	domainshared "einfach-mail/internal/domain/shared"
)

// RichHTMLKind is the outcome of preparing a body for the rich HTML view.
type RichHTMLKind int

const (
	// RichHTMLAvailable is sanitized HTML ready to render.
	RichHTMLAvailable RichHTMLKind = iota + 1
	// RichHTMLNotHTML is a plain-text body with no HTML view.
	RichHTMLNotHTML
	// RichHTMLTooLarge is HTML above the limit the sanitizer accepts or emits.
	RichHTMLTooLarge
)

// RichHTMLAppearance selects the palette of the document wrapper.
type RichHTMLAppearance int

const (
	// RichHTMLLight wraps the message for a light app palette.
	RichHTMLLight RichHTMLAppearance = iota
	// RichHTMLDark wraps the message for a dark app palette.
	RichHTMLDark
)

// richOnlyTags extend allowedTags with layout and semantic elements common
// in email. img is absent on purpose: the https scheme allowed for links
// applies to every URL attribute, so img[src] would admit tracking pixels.
var richOnlyTags = []string{
	"abbr", "address", "article", "aside", "big", "center", "cite", "col", "colgroup",
	"figcaption", "figure", "font", "footer", "header", "main", "mark", "nav", "section",
	"time", "wbr",
}

// richStyleProperties are the visual CSS properties allowed inline. Layout
// escapes (position, z-index, transform), generated content, and every
// property that can load a resource are absent on purpose.
var richStyleProperties = []string{
	"color", "background-color", "background", "font-family", "font-size", "font-weight",
	"font-style", "font-variant", "line-height", "letter-spacing", "word-spacing", "text-align",
	"text-decoration", "text-transform", "text-indent", "white-space", "word-break", "word-wrap",
	"overflow-wrap", "vertical-align", "direction",
	"margin", "margin-top", "margin-right", "margin-bottom", "margin-left",
	"padding", "padding-top", "padding-right", "padding-bottom", "padding-left",
	"width", "min-width", "max-width", "height", "min-height", "max-height", "box-sizing",
	"border", "border-top", "border-right", "border-bottom", "border-left",
	"border-width", "border-style", "border-color",
	"border-top-width", "border-right-width", "border-bottom-width", "border-left-width",
	"border-top-style", "border-right-style", "border-bottom-style", "border-left-style",
	"border-top-color", "border-right-color", "border-bottom-color", "border-left-color",
	"border-radius", "border-collapse", "border-spacing",
	"flex-direction", "flex-wrap", "justify-content", "align-items", "align-self",
	"gap", "row-gap", "column-gap", "table-layout", "list-style-type", "opacity",
	"overflow", "overflow-x", "overflow-y", "float", "clear", "box-shadow",
}

// unsafeCSSFragments are lowercase substrings that can load a resource,
// run script, or hide such a construct inside a CSS value.
var unsafeCSSFragments = []string{
	"/*", "*/", "//", "url", "image-set", "image(", "cross-fade", "element(", "expression",
	"behavior", "binding", "import", "javascript", "vbscript", "data:", "http:", "https:",
	"ftp:", "file:",
}

var (
	alignedElements = []string{
		"p", "div", "h1", "h2", "h3", "h4", "h5", "h6", "table", "tr", "td", "th", "thead",
		"tbody", "tfoot", "col", "colgroup", "hr", "caption",
	}
	valignedElements = []string{"tr", "td", "th", "thead", "tbody", "tfoot", "col", "colgroup"}
	sizedElements    = []string{"table", "td", "th", "col", "colgroup", "hr"}
	htmlColorPattern = regexp.MustCompile(`^(#[0-9a-fA-F]{3,6}|[a-zA-Z]{3,20})$`)
)

// richEmailPolicy is the allowlist for the opt-in rendered HTML view. A
// built policy is safe for concurrent use.
var richEmailPolicy = sync.OnceValue(func() *bluemonday.Policy {
	policy := bluemonday.NewPolicy()
	policy.AllowElements(allowedTags...)
	policy.AllowElements(richOnlyTags...)
	policy.SkipElementsContent(removeContentTags...)

	policy.AllowAttrs("href").OnElements("a")
	policy.AllowURLSchemes("https", "mailto")
	policy.RequireParseableURLs(true)
	policy.AllowRelativeURLs(false)

	policy.AllowAttrs("dir").Matching(regexp.MustCompile(`^(?i)(ltr|rtl|auto)$`)).Globally()
	policy.AllowAttrs("lang").Matching(regexp.MustCompile(`^[a-zA-Z]{1,8}(-[a-zA-Z0-9]{1,8})*$`)).Globally()
	policy.AllowAttrs("title").Matching(regexp.MustCompile(`^[^\x00-\x1f\x7f]{1,256}$`)).Globally()

	policy.AllowAttrs("align").
		Matching(regexp.MustCompile(`^(?i)(left|right|center|justify)$`)).OnElements(alignedElements...)
	policy.AllowAttrs("valign").
		Matching(regexp.MustCompile(`^(?i)(top|middle|bottom|baseline)$`)).OnElements(valignedElements...)
	policy.AllowAttrs("colspan", "rowspan").
		Matching(regexp.MustCompile(`^[1-9][0-9]{0,2}$`)).OnElements("td", "th")
	policy.AllowAttrs("scope").
		Matching(regexp.MustCompile(`^(?i)(row|col|rowgroup|colgroup)$`)).OnElements("th")
	policy.AllowAttrs("width", "height").
		Matching(regexp.MustCompile(`^[0-9]{1,4}(px|%)?$`)).OnElements(sizedElements...)
	policy.AllowAttrs("cellpadding", "cellspacing", "border").
		Matching(regexp.MustCompile(`^[0-9]{1,3}$`)).OnElements("table")

	policy.AllowAttrs("bgcolor").Matching(htmlColorPattern).OnElements("table", "tr", "td", "th", "div")
	policy.AllowAttrs("color").Matching(htmlColorPattern).OnElements("font")
	policy.AllowAttrs("size").Matching(regexp.MustCompile(`^[+-]?[1-7]$`)).OnElements("font")
	policy.AllowAttrs("face").Matching(regexp.MustCompile(`^[a-zA-Z0-9 ,'"_-]{1,120}$`)).OnElements("font")
	policy.AllowAttrs("start").Matching(regexp.MustCompile(`^[0-9]{1,6}$`)).OnElements("ol")
	policy.AllowAttrs("type").Matching(regexp.MustCompile(`^[1aAiI]$`)).OnElements("ol")

	policy.AllowStyles("display").MatchingEnum(
		"block", "inline", "inline-block", "table", "table-row", "table-cell", "table-caption",
		"table-row-group", "table-header-group", "table-footer-group", "flex", "inline-flex",
		"grid", "list-item", "none",
	).Globally()
	policy.AllowStyles(richStyleProperties...).MatchingHandler(isSafeCSSValue).Globally()
	return policy
})

// isSafeCSSValue accepts a short CSS value with no escapes, declaration or
// block delimiters, comments, at-rules, functions that load resources, or
// URL schemes.
func isSafeCSSValue(value string) bool {
	value = strings.TrimSpace(value)
	if value == "" || len(value) > 256 {
		return false
	}
	for i := 0; i < len(value); i++ {
		switch ch := value[i]; {
		case ch < 0x20, ch == 0x7f:
			return false
		case strings.IndexByte(`\<>;{}@`, ch) >= 0:
			return false
		}
	}
	lower := strings.ToLower(value)
	for _, fragment := range unsafeCSSFragments {
		if strings.Contains(lower, fragment) {
			return false
		}
	}
	return true
}

// MessageHTMLForDisplay is a message body prepared for the rich HTML view.
// No kind exposes unsanitized HTML. Format redacts the content.
type MessageHTMLForDisplay struct {
	kind RichHTMLKind
	html SanitizedRichHTML
}

// Kind returns the outcome of the preparation.
func (m MessageHTMLForDisplay) Kind() RichHTMLKind { return m.kind }

// HTML returns the sanitized HTML of a RichHTMLAvailable body.
func (m MessageHTMLForDisplay) HTML() (SanitizedRichHTML, bool) {
	return m.html, m.kind == RichHTMLAvailable
}

func (m MessageHTMLForDisplay) String() string {
	switch m.kind {
	case RichHTMLAvailable:
		return "RichHTML(<redacted>)"
	case RichHTMLNotHTML:
		return "RichHTMLNotHTML"
	case RichHTMLTooLarge:
		return "RichHTMLTooLarge"
	default:
		return "MessageHTMLForDisplay(empty)"
	}
}

// Format prints the redacted form for every verb.
func (m MessageHTMLForDisplay) Format(state fmt.State, _ rune) {
	domainshared.WriteFormatted(state, m.String())
}

// SanitizedRichHTML is an HTML fragment produced by the rich sanitizer.
// Only this package creates one, and it is never persisted.
type SanitizedRichHTML struct {
	html                string
	links               []ExternalMessageLink
	linksOmitted        bool
	remoteImagesBlocked bool
}

// Fragment returns the sanitized fragment.
func (h SanitizedRichHTML) Fragment() string { return h.html }

// ExternalLinks returns up to 100 distinct validated links found in the fragment.
func (h SanitizedRichHTML) ExternalLinks() []ExternalMessageLink {
	return append([]ExternalMessageLink(nil), h.links...)
}

// ExternalLinksOmitted reports whether the fragment has more distinct links
// than ExternalLinks returns.
func (h SanitizedRichHTML) ExternalLinksOmitted() bool { return h.linksOmitted }

// RemoteImagesBlocked reports whether the original HTML referenced images
// that the sanitizer removed.
func (h SanitizedRichHTML) RemoteImagesBlocked() bool { return h.remoteImagesBlocked }

func (SanitizedRichHTML) String() string { return "SanitizedRichHTML(<redacted>)" }

// Format prints the redacted form for every verb.
func (h SanitizedRichHTML) Format(state fmt.State, _ rune) {
	domainshared.WriteFormatted(state, h.String())
}

// richHTMLContentSecurityPolicy forbids every fetch, script, frame, form,
// and base change. Only the inline styles the sanitizer kept may apply.
const richHTMLContentSecurityPolicy = "default-src 'none'; script-src 'none'; object-src 'none'; " +
	"frame-src 'none'; base-uri 'none'; form-action 'none'; connect-src 'none'; " +
	"media-src 'none'; img-src 'none'; font-src 'none'; style-src 'unsafe-inline';"

const richHTMLCanvasCSS = `.einfach-email-canvas {
  background: #FFFFFF;
  color: #1B1B1B;
  color-scheme: light;
  border-radius: 8px;
  padding: 20px 24px;
  margin: 16px 20px;
  font-family: system-ui, -apple-system, "Segoe UI", "Noto Sans", "Helvetica Neue", Arial, sans-serif;
  font-size: 14px;
  line-height: 1.5;
  overflow-wrap: anywhere;
  overflow-x: auto;
}
.einfach-email-canvas a { color: #1559C4; text-decoration: underline; }
.einfach-email-canvas blockquote { margin: 8px 0; padding-left: 12px; border-left: 3px solid #D1D1D1; color: #5C5C5C; }
.einfach-email-canvas pre, .einfach-email-canvas code { font-family: ui-monospace, "Cascadia Mono", "DejaVu Sans Mono", monospace; font-size: 13px; }
.einfach-email-canvas pre { white-space: pre-wrap; background: #F3F3F3; padding: 8px 12px; border-radius: 4px; }
.einfach-email-canvas hr { border: none; border-top: 1px solid #E5E5E5; margin: 16px 0; }
.einfach-email-canvas table { max-width: 100%; border-collapse: collapse; }
.einfach-email-canvas div { max-width: 100% !important; box-sizing: border-box; }
`

// Document returns a standalone HTML document that renders the fragment
// on a white canvas inside the app palette under a no-fetch, no-script
// Content-Security-Policy.
func (h SanitizedRichHTML) Document(appearance RichHTMLAppearance) string {
	outerBackground, canvasBorder := "#FFFFFF", "#E5E5E5"
	if appearance == RichHTMLDark {
		outerBackground, canvasBorder = "#1F2125", "#3B3B3B"
	}
	var doc strings.Builder
	doc.Grow(len(h.html) + 2048)
	doc.WriteString(`<!DOCTYPE html><html><head><meta charset="utf-8">`)
	doc.WriteString(`<meta http-equiv="Content-Security-Policy" content="`)
	doc.WriteString(richHTMLContentSecurityPolicy)
	doc.WriteString(`"><style>html, body { margin: 0; padding: 0; background: `)
	doc.WriteString(outerBackground)
	doc.WriteString("; }\n")
	doc.WriteString(richHTMLCanvasCSS)
	doc.WriteString(".einfach-email-canvas { border: 1px solid ")
	doc.WriteString(canvasBorder)
	doc.WriteString(`; }</style></head><body><div class="einfach-email-canvas">`)
	doc.WriteString(h.html)
	doc.WriteString(`</div></body></html>`)
	return doc.String()
}

// PrepareMessageHTMLForDisplay sanitizes a raw cached or provider body for
// the opt-in rich HTML view. Call it on demand; never persist the result.
func PrepareMessageHTMLForDisplay(body domainmail.MessageBody) MessageHTMLForDisplay {
	content := body.Content()
	if body.ContentType() == domainmail.BodyTypeText {
		return MessageHTMLForDisplay{kind: RichHTMLNotHTML}
	}
	if len(content) > maxHTMLBodyBytes {
		return MessageHTMLForDisplay{kind: RichHTMLTooLarge}
	}
	sanitized := fitFixedWidths(richEmailPolicy().Sanitize(content))
	if len(sanitized) > maxHTMLBodyBytes {
		return MessageHTMLForDisplay{kind: RichHTMLTooLarge}
	}
	links, omitted := collectExternalLinks(sanitized)
	return MessageHTMLForDisplay{
		kind: RichHTMLAvailable,
		html: SanitizedRichHTML{
			html:                sanitized,
			links:               links,
			linksOmitted:        omitted,
			remoteImagesBlocked: hasImageSources(content),
		},
	}
}

// hasImageSources reports whether raw HTML has an img element with a
// non-empty src.
func hasImageSources(rawHTML string) bool {
	tokenizer := nethtml.NewTokenizer(strings.NewReader(rawHTML))
	for {
		switch tokenizer.Next() {
		case nethtml.ErrorToken:
			return false
		case nethtml.StartTagToken, nethtml.SelfClosingTagToken:
			token := tokenizer.Token()
			if token.DataAtom != atom.Img {
				continue
			}
			for _, attribute := range token.Attr {
				if attribute.Key == "src" && strings.TrimSpace(attribute.Val) != "" {
					return true
				}
			}
		}
	}
}

var cssPixelLength = regexp.MustCompile(`^([0-9]{1,4})(\.[0-9]+)?(px)?$`)

// fitFixedWidths lets desktop-width email layouts shrink to the reader
// pane. A table's pixel width becomes its max-width at width 100%, and
// pixel widths on cells and pixel min-widths are dropped, so none of them
// force a minimum wider than the pane. It only rewrites attributes the
// sanitizer already accepted, into plain numeric declarations.
func fitFixedWidths(sanitized string) string {
	var out strings.Builder
	out.Grow(len(sanitized))
	tokenizer := nethtml.NewTokenizer(strings.NewReader(sanitized))
	for {
		kind := tokenizer.Next()
		if kind == nethtml.ErrorToken {
			return out.String()
		}
		raw := tokenizer.Raw()
		if kind != nethtml.StartTagToken && kind != nethtml.SelfClosingTagToken {
			out.Write(raw)
			continue
		}
		token := tokenizer.Token()
		if fitTokenWidths(&token) {
			out.WriteString(token.String())
		} else {
			out.Write(raw)
		}
	}
}

// fitTokenWidths rewrites the width attribute and width declarations of a
// table, td, or th start tag, and drops pixel min-widths on any tag. It
// reports whether the token changed.
func fitTokenWidths(token *nethtml.Token) bool {
	isTable := token.DataAtom == atom.Table
	isCell := token.DataAtom == atom.Td || token.DataAtom == atom.Th
	var maxWidth string
	changed := false
	attrs := token.Attr[:0]
	styleIndex := -1
	for _, attribute := range token.Attr {
		switch {
		case attribute.Key == "width" && (isTable || isCell) && cssPixelLength.MatchString(attribute.Val):
			if isTable {
				maxWidth = strings.TrimSuffix(attribute.Val, "px") + "px"
			}
			changed = true
			continue
		case attribute.Key == "style":
			styleIndex = len(attrs)
		}
		attrs = append(attrs, attribute)
	}
	token.Attr = attrs

	var declarations []string
	if styleIndex >= 0 {
		for _, declaration := range strings.Split(token.Attr[styleIndex].Val, ";") {
			name, value, ok := strings.Cut(declaration, ":")
			name = strings.ToLower(strings.TrimSpace(name))
			value = strings.TrimSpace(value)
			if !ok || name == "" {
				continue
			}
			pixel := cssPixelLength.MatchString(strings.ToLower(value))
			switch {
			case name == "min-width" && pixel:
				changed = true
				continue
			case name == "width" && pixel && isTable:
				maxWidth = value
				changed = true
				continue
			case name == "width" && pixel && isCell:
				changed = true
				continue
			}
			declarations = append(declarations, name+": "+value)
		}
	}
	if !changed {
		return false
	}
	if maxWidth != "" {
		declarations = append(declarations, "width: 100%", "max-width: "+maxWidth)
	}
	style := strings.Join(declarations, "; ")
	switch {
	case styleIndex >= 0 && style == "":
		token.Attr = append(token.Attr[:styleIndex], token.Attr[styleIndex+1:]...)
	case styleIndex >= 0:
		token.Attr[styleIndex].Val = style
	case style != "":
		token.Attr = append(token.Attr, nethtml.Attribute{Key: "style", Val: style})
	}
	return true
}
