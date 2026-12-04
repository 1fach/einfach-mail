package mail

import (
	"fmt"
	"html"
	"net/url"
	"strings"
	"sync"
	"unicode"
	"unicode/utf8"

	"github.com/microcosm-cc/bluemonday"
	nethtml "golang.org/x/net/html"
	"golang.org/x/net/html/atom"

	domainmail "einfach-mail/internal/domain/mail"
	domainshared "einfach-mail/internal/domain/shared"
)

const (
	// maxHTMLBodyBytes bounds both raw HTML accepted by the sanitizer and
	// sanitized HTML rendered as rich text.
	maxHTMLBodyBytes = 8 * 1024 * 1024
	// maxHTMLFallbackInputBytes bounds the sanitized prefix read for the plain-text fallback.
	maxHTMLFallbackInputBytes = maxHTMLBodyBytes / 8
	// maxHTMLFallbackTextBytes bounds the plain text kept by the fallback.
	maxHTMLFallbackTextBytes = maxHTMLBodyBytes / 128
	// maxExternalMessageLinks bounds the distinct links exposed for one body.
	maxExternalMessageLinks = 100
)

var allowedTags = []string{
	"a", "b", "blockquote", "br", "caption", "code", "dd", "del", "div", "dl", "dt", "em",
	"h1", "h2", "h3", "h4", "h5", "h6", "hr", "i", "ins", "kbd", "li", "ol", "p", "pre",
	"q", "s", "small", "span", "strong", "sub", "sup", "table", "tbody", "td", "tfoot",
	"th", "thead", "tr", "u", "ul",
}

// removeContentTags are removed together with everything inside them. Void
// elements such as input, embed, frame, source, and track are absent on
// purpose: they have no content, the allowlist already drops them, and
// skipping their content would swallow the rest of the message because they
// never close.
var removeContentTags = []string{
	"applet", "audio", "button", "canvas", "fieldset", "form", "frameset", "iframe", "math",
	"noembed", "noframes", "noscript", "object", "option", "plaintext", "script", "select",
	"style", "svg", "template", "textarea", "title", "video", "xmp",
}

// emailPolicy is the allowlist for message HTML. A built policy is safe for
// concurrent use.
var emailPolicy = sync.OnceValue(func() *bluemonday.Policy {
	policy := bluemonday.NewPolicy()
	policy.AllowElements(allowedTags...)
	policy.AllowAttrs("href").OnElements("a")
	policy.AllowURLSchemes("https", "mailto")
	policy.RequireParseableURLs(true)
	policy.AllowRelativeURLs(false)
	policy.SkipElementsContent(removeContentTags...)
	return policy
})

// DisplayKind is how a message body is presented.
type DisplayKind int

const (
	// DisplayPlainText is plain text retained from the provider body.
	DisplayPlainText DisplayKind = iota + 1
	// DisplaySanitizedHTML is HTML that passed the allowlist sanitizer.
	DisplaySanitizedHTML
	// DisplayPlainTextFallback is escaped plain text, wrapped in <pre>, from
	// sanitized HTML above the rich-render limit.
	DisplayPlainTextFallback
	// DisplayHTMLTooLarge is HTML above the limit the sanitizer accepts.
	DisplayHTMLTooLarge
)

// MessageBodyForDisplay is a message body after the display policy is
// applied. No kind exposes unsanitized HTML. Format redacts the content.
type MessageBodyForDisplay struct {
	kind DisplayKind
	text string
	html SanitizedEmailHTML
}

// Kind returns how the body is presented.
func (b MessageBodyForDisplay) Kind() DisplayKind { return b.kind }

// PlainText returns the text of a DisplayPlainText body. It must be shown
// as text, never interpreted as markup.
func (b MessageBodyForDisplay) PlainText() (string, bool) {
	return b.text, b.kind == DisplayPlainText
}

// HTML returns the sanitized fragment of a DisplaySanitizedHTML or
// DisplayPlainTextFallback body.
func (b MessageBodyForDisplay) HTML() (SanitizedEmailHTML, bool) {
	return b.html, b.kind == DisplaySanitizedHTML || b.kind == DisplayPlainTextFallback
}

func (b MessageBodyForDisplay) String() string {
	switch b.kind {
	case DisplayPlainText:
		return "PlainText(<redacted>)"
	case DisplaySanitizedHTML:
		return "SanitizedHTML(<redacted>)"
	case DisplayPlainTextFallback:
		return "PlainTextFallback(<redacted>)"
	case DisplayHTMLTooLarge:
		return "HTMLTooLarge"
	default:
		return "MessageBodyForDisplay(empty)"
	}
}

// Format prints the redacted form for every verb.
func (b MessageBodyForDisplay) Format(state fmt.State, _ rune) {
	domainshared.WriteFormatted(state, b.String())
}

// SanitizedEmailHTML is an HTML fragment produced by the application's
// sanitizer. Only this package creates one, and it is never persisted.
type SanitizedEmailHTML struct {
	html         string
	links        []ExternalMessageLink
	linksOmitted bool
}

// HTML returns the sanitized fragment.
func (h SanitizedEmailHTML) HTML() string { return h.html }

// ExternalLinks returns up to 100 distinct validated links found in the fragment.
func (h SanitizedEmailHTML) ExternalLinks() []ExternalMessageLink {
	return append([]ExternalMessageLink(nil), h.links...)
}

// ExternalLinksOmitted reports whether the fragment has more distinct links
// than ExternalLinks returns.
func (h SanitizedEmailHTML) ExternalLinksOmitted() bool { return h.linksOmitted }

func (SanitizedEmailHTML) String() string { return "SanitizedEmailHTML(<redacted>)" }

// Format prints the redacted form for every verb.
func (h SanitizedEmailHTML) Format(state fmt.State, _ rune) {
	domainshared.WriteFormatted(state, h.String())
}

// ExternalMessageLink is a message link destination that passed link policy.
type ExternalMessageLink struct {
	url  string
	host string
}

// URL returns the normalized destination.
func (l ExternalMessageLink) URL() string { return l.url }

// Host returns the lowercase host of an https link, or "" for a mailto link.
func (l ExternalMessageLink) Host() string { return l.host }

func (ExternalMessageLink) String() string { return "ExternalMessageLink(<redacted>)" }

// Format prints the redacted form for every verb.
func (l ExternalMessageLink) Format(state fmt.State, _ rune) {
	domainshared.WriteFormatted(state, l.String())
}

// AllowedExternalMessageURL validates a message link again before the
// desktop opens it. It accepts only an absolute https URL with a host and no
// user information, or a mailto URL with an address.
func AllowedExternalMessageURL(href string) (ExternalMessageLink, bool) {
	parsed, err := url.Parse(strings.TrimSpace(href))
	if err != nil || parsed.User != nil {
		return ExternalMessageLink{}, false
	}
	switch strings.ToLower(parsed.Scheme) {
	case "https":
		host := strings.ToLower(parsed.Hostname())
		if host == "" || parsed.Opaque != "" {
			return ExternalMessageLink{}, false
		}
		parsed.Scheme = "https"
		parsed.Host = strings.ToLower(parsed.Host)
		return ExternalMessageLink{url: parsed.String(), host: host}, true
	case "mailto":
		if parsed.Opaque == "" {
			return ExternalMessageLink{}, false
		}
		parsed.Scheme = "mailto"
		return ExternalMessageLink{url: parsed.String()}, true
	default:
		return ExternalMessageLink{}, false
	}
}

// PrepareMessageBodyForDisplay applies the display policy to a raw cached
// or provider body. Call it whenever a message is opened so the cache keeps
// the original body and the current policy always applies.
func PrepareMessageBodyForDisplay(body domainmail.MessageBody) MessageBodyForDisplay {
	content := body.Content()
	switch {
	case body.ContentType() == domainmail.BodyTypeText:
		return MessageBodyForDisplay{kind: DisplayPlainText, text: content}
	case len(content) > maxHTMLBodyBytes:
		return MessageBodyForDisplay{kind: DisplayHTMLTooLarge}
	default:
		return prepareHTMLForDisplay(content)
	}
}

func prepareHTMLForDisplay(rawHTML string) MessageBodyForDisplay {
	sanitized := emailPolicy().Sanitize(rawHTML)
	if len(sanitized) <= maxHTMLBodyBytes {
		links, omitted := collectExternalLinks(sanitized)
		return MessageBodyForDisplay{
			kind: DisplaySanitizedHTML,
			html: SanitizedEmailHTML{html: sanitized, links: links, linksOmitted: omitted},
		}
	}
	fallback, ok := plainTextFallback(sanitized)
	if !ok {
		return MessageBodyForDisplay{kind: DisplayHTMLTooLarge}
	}
	return MessageBodyForDisplay{kind: DisplayPlainTextFallback, html: fallback}
}

// collectExternalLinks returns the distinct allowed links of a sanitized fragment.
func collectExternalLinks(sanitized string) ([]ExternalMessageLink, bool) {
	var links []ExternalMessageLink
	seen := make(map[string]struct{})
	omitted := false
	tokenizer := nethtml.NewTokenizer(strings.NewReader(sanitized))
	for {
		tokenType := tokenizer.Next()
		if tokenType == nethtml.ErrorToken {
			return links, omitted
		}
		if tokenType != nethtml.StartTagToken {
			continue
		}
		token := tokenizer.Token()
		if token.DataAtom != atom.A {
			continue
		}
		for _, attribute := range token.Attr {
			if attribute.Key != "href" {
				continue
			}
			link, allowed := AllowedExternalMessageURL(attribute.Val)
			if !allowed {
				continue
			}
			if _, duplicate := seen[link.url]; duplicate {
				continue
			}
			if len(links) == maxExternalMessageLinks {
				omitted = true
				continue
			}
			seen[link.url] = struct{}{}
			links = append(links, link)
		}
	}
}

// blockElements end a line in the plain-text fallback.
var blockElements = map[atom.Atom]bool{
	atom.Blockquote: true, atom.Br: true, atom.Caption: true, atom.Dd: true, atom.Div: true,
	atom.Dl: true, atom.Dt: true, atom.H1: true, atom.H2: true, atom.H3: true, atom.H4: true,
	atom.H5: true, atom.H6: true, atom.Hr: true, atom.Li: true, atom.Ol: true, atom.P: true,
	atom.Pre: true, atom.Table: true, atom.Tr: true, atom.Ul: true,
}

// plainTextFallback converts a bounded prefix of sanitized HTML into
// escaped plain text inside <pre>. It reports false when no text remains.
func plainTextFallback(sanitized string) (SanitizedEmailHTML, bool) {
	text := strings.TrimSpace(boundedPrefix(extractText(boundedPrefix(sanitized, maxHTMLFallbackInputBytes)), maxHTMLFallbackTextBytes))
	if text == "" {
		return SanitizedEmailHTML{}, false
	}
	return SanitizedEmailHTML{html: "<pre>" + html.EscapeString(text) + "</pre>"}, true
}

// extractText returns the text of an HTML fragment with collapsed
// whitespace and a line break after each block element.
func extractText(fragment string) string {
	var builder strings.Builder
	tokenizer := nethtml.NewTokenizer(strings.NewReader(fragment))
	for {
		switch tokenizer.Next() {
		case nethtml.ErrorToken:
			return builder.String()
		case nethtml.TextToken:
			builder.WriteString(collapseSpace(string(tokenizer.Text())))
		case nethtml.StartTagToken, nethtml.EndTagToken, nethtml.SelfClosingTagToken:
			name, _ := tokenizer.TagName()
			if blockElements[atom.Lookup(name)] {
				builder.WriteByte('\n')
			}
		}
	}
}

func collapseSpace(text string) string {
	var builder strings.Builder
	previousSpace := false
	for _, r := range text {
		if unicode.IsSpace(r) {
			if !previousSpace {
				builder.WriteByte(' ')
			}
			previousSpace = true
			continue
		}
		builder.WriteRune(r)
		previousSpace = false
	}
	return builder.String()
}

// boundedPrefix returns the longest prefix of at most maxBytes that ends on
// a UTF-8 character boundary.
func boundedPrefix(content string, maxBytes int) string {
	if len(content) <= maxBytes {
		return content
	}
	end := maxBytes
	for end > 0 && !utf8.RuneStart(content[end]) {
		end--
	}
	return content[:end]
}
