package mail

import (
	"fmt"
	"html"
	"net/url"
	"regexp"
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
	maxHTMLBodyBytes          = 8 * 1024 * 1024
	maxHTMLFallbackInputBytes = maxHTMLBodyBytes / 8
	maxHTMLFallbackTextBytes  = maxHTMLBodyBytes / 128
	maxExternalMessageLinks   = 100
)

var allowedTags = []string{
	"a", "b", "blockquote", "br", "caption", "code", "dd", "del", "div", "dl", "dt", "em",
	"h1", "h2", "h3", "h4", "h5", "h6", "hr", "i", "ins", "kbd", "li", "ol", "p", "pre",
	"q", "s", "small", "span", "strong", "sub", "sup", "table", "tbody", "td", "tfoot",
	"th", "thead", "tr", "u", "ul",
}

// directionElements are the block elements that may carry dir. Inline elements
// do not: a direction there would reorder text inside a line.
var directionElements = []string{
	"blockquote", "caption", "dd", "div", "dl", "dt", "h1", "h2", "h3", "h4", "h5", "h6",
	"li", "ol", "p", "pre", "table", "td", "th", "ul",
}

// directionPattern is the whole of what dir may hold. The values are the three
// the HTML standard defines, so the attribute can only set a text direction.
var directionPattern = regexp.MustCompile(`^(?i)(ltr|rtl|auto)$`)

// listStartPattern is the whole of what start may hold on an ol, as in the rich
// policy. It is a number a person wrote, so a list that a paragraph splits
// keeps counting. reversed, type and value are not allowed.
var listStartPattern = regexp.MustCompile(`^[0-9]{1,6}$`)

// removeContentTags are removed together with everything inside them. Void
// elements such as input, embed, frame, source, and track are absent on
// purpose: they never close, so skipping their content would swallow the rest of
// the message, and the allowlist already drops them.
var removeContentTags = []string{
	"applet", "audio", "button", "canvas", "fieldset", "form", "frameset", "iframe", "math",
	"noembed", "noframes", "noscript", "object", "option", "plaintext", "script", "select",
	"style", "svg", "template", "textarea", "title", "video", "xmp",
}

// A built emailPolicy is safe for concurrent use.
var emailPolicy = sync.OnceValue(func() *bluemonday.Policy {
	policy := bluemonday.NewPolicy()
	policy.AllowElements(allowedTags...)
	policy.AllowAttrs("href").OnElements("a")
	policy.AllowAttrs("dir").Matching(directionPattern).OnElements(directionElements...)
	policy.AllowAttrs("start").Matching(listStartPattern).OnElements("ol")
	policy.AllowURLSchemes("https", "mailto")
	policy.RequireParseableURLs(true)
	policy.AllowRelativeURLs(false)
	policy.SkipElementsContent(removeContentTags...)
	return policy
})

type DisplayKind int

const (
	DisplayPlainText DisplayKind = iota + 1
	DisplaySanitizedHTML
	// DisplayPlainTextFallback is escaped text in <pre>, for sanitized HTML above
	// the rich-render limit.
	DisplayPlainTextFallback
	DisplayHTMLTooLarge
)

// No MessageBodyForDisplay kind exposes unsanitized HTML.
type MessageBodyForDisplay struct {
	kind DisplayKind
	text string
	html SanitizedEmailHTML
}

func (b MessageBodyForDisplay) Kind() DisplayKind { return b.kind }

// PlainText's text must be shown as text, never interpreted as markup.
func (b MessageBodyForDisplay) PlainText() (string, bool) {
	return b.text, b.kind == DisplayPlainText
}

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

func (b MessageBodyForDisplay) Format(state fmt.State, _ rune) {
	domainshared.WriteFormatted(state, b.String())
}

// SanitizedEmailHTML is created only by this package and is never persisted.
type SanitizedEmailHTML struct {
	html         string
	links        []ExternalMessageLink
	linksOmitted bool
}

func (h SanitizedEmailHTML) HTML() string { return h.html }

func (h SanitizedEmailHTML) ExternalLinks() []ExternalMessageLink {
	return append([]ExternalMessageLink(nil), h.links...)
}

func (h SanitizedEmailHTML) ExternalLinksOmitted() bool { return h.linksOmitted }

func (SanitizedEmailHTML) String() string { return "SanitizedEmailHTML(<redacted>)" }

func (h SanitizedEmailHTML) Format(state fmt.State, _ rune) {
	domainshared.WriteFormatted(state, h.String())
}

// ExternalMessageLink is a destination that passed link policy.
type ExternalMessageLink struct {
	url  string
	host string
}

func (l ExternalMessageLink) URL() string { return l.url }

// Host is the lowercase host of an https link, or "" for a mailto link.
func (l ExternalMessageLink) Host() string { return l.host }

func (ExternalMessageLink) String() string { return "ExternalMessageLink(<redacted>)" }

func (l ExternalMessageLink) Format(state fmt.State, _ rune) {
	domainshared.WriteFormatted(state, l.String())
}

// AllowedExternalMessageURL validates a message link again before the desktop
// opens it. It accepts only an absolute https URL with a host and no user
// information, or a mailto URL with an address.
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

// PrepareMessageBodyForDisplay is called whenever a message is opened, so the
// cache keeps the original body and the current policy always applies.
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

func plainTextFallback(sanitized string) (SanitizedEmailHTML, bool) {
	text := htmlText(boundedPrefix(sanitized, maxHTMLFallbackInputBytes), maxHTMLFallbackTextBytes)
	if text == "" {
		return SanitizedEmailHTML{}, false
	}
	return SanitizedEmailHTML{html: "<pre>" + html.EscapeString(text) + "</pre>"}, true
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

// boundedPrefix does not cut a UTF-8 character in half.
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
