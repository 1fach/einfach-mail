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

// A built outgoingHTMLPolicy is safe for concurrent use.
var outgoingHTMLPolicy = sync.OnceValue(func() *bluemonday.Policy {
	policy := bluemonday.NewPolicy()
	// The tags are the display policy's, so a quote the reader shows is sent as
	// shown. Images, forms, styles and every active or remote-loading element
	// stay out, and no attribute passes but href, a plain dir and the start of a numbered list.
	policy.AllowElements(allowedTags...)
	policy.AllowAttrs("href").OnElements("a")
	policy.AllowAttrs("dir").Matching(directionPattern).OnElements(directionElements...)
	policy.AllowAttrs("start").Matching(listStartPattern).OnElements("ol")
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

// SanitizeOutgoingHTML returns an HTML body that carries only allowlisted markup
// and links.
//
// The composer already sanitizes, and the workflow calls this again so a caller
// that skips the UI still cannot send markup that loads or runs anything. The
// raw HTML, the plain text and the sanitized result are each bounded by
// domainmail.MaxOutgoingHTMLBytes, and a bound is checked before the work it
// protects. A plainText with no text falls back to the text of the HTML.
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
		plainText = htmlText(sanitized, domainmail.MaxOutgoingHTMLBytes)
	}
	return domainmail.NewHTMLOutgoingBody(sanitized, plainText)
}
