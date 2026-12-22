package mail

import (
	"net/url"
	"strings"
	"sync"

	"github.com/microcosm-cc/bluemonday"

	domainmail "einfach-mail/internal/domain/mail"
)

// objectReplacement is the placeholder the rich text editor leaves for an
// inline attachment. The composer has none, so it never belongs in a message.
const objectReplacement = "\uFFFC"

// outgoingAllowedTags are the only elements an outgoing HTML body keeps. Images,
// spans, tables, forms, styles and every active or remote-loading element are
// absent on purpose.
var outgoingAllowedTags = []string{
	"a", "b", "blockquote", "br", "code", "del", "div", "em", "h1", "h2", "h3", "h4", "h5", "h6",
	"hr", "i", "li", "ol", "p", "pre", "s", "strong", "u", "ul",
}

// outgoingHTMLPolicy is the allowlist for HTML the user composes. It keeps
// formatting and links to https and mailto addresses, and nothing that loads
// or runs. A built policy is safe for concurrent use.
var outgoingHTMLPolicy = sync.OnceValue(func() *bluemonday.Policy {
	policy := bluemonday.NewPolicy()
	policy.AllowElements(outgoingAllowedTags...)
	policy.AllowAttrs("href").OnElements("a")
	policy.RequireParseableURLs(true)
	policy.AllowRelativeURLs(false)
	allowExternalLink := func(link *url.URL) bool {
		_, allowed := AllowedExternalMessageURL(link.String())
		return allowed
	}
	policy.AllowURLSchemeWithCustomPolicy("https", allowExternalLink)
	policy.AllowURLSchemeWithCustomPolicy("mailto", allowExternalLink)
	policy.SkipElementsContent(removeContentTags...)
	return policy
})

// SanitizeOutgoingHTML turns composer HTML into an outgoing HTML body that
// carries only allowlisted markup and links, with plainText as its companion.
//
// The composer already sanitizes, and the workflow calls this again so a caller
// that skips the UI still cannot send markup that loads or runs anything. The
// raw HTML, the plain text and the sanitized result are each bounded by
// domainmail.MaxOutgoingHTMLBytes, and a bound is checked before the work it
// protects. A companion with no text falls back to the text of the HTML.
func SanitizeOutgoingHTML(rawHTML, plainText string) (domainmail.OutgoingBody, error) {
	if len(rawHTML) > domainmail.MaxOutgoingHTMLBytes || len(plainText) > domainmail.MaxOutgoingHTMLBytes {
		return domainmail.OutgoingBody{}, domainmail.ErrOutgoingBodyTooLarge
	}
	sanitized := outgoingHTMLPolicy().Sanitize(rawHTML)
	if len(sanitized) > domainmail.MaxOutgoingHTMLBytes {
		return domainmail.OutgoingBody{}, domainmail.ErrOutgoingBodyTooLarge
	}
	plainText = strings.ReplaceAll(plainText, objectReplacement, "")
	if strings.TrimSpace(plainText) == "" && sanitized != "" {
		plainText = strings.TrimSpace(extractText(sanitized))
	}
	return domainmail.NewHTMLOutgoingBody(sanitized, plainText)
}
