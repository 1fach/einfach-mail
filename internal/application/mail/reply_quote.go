package mail

import (
	"context"
	"errors"
	"fmt"
	"strings"

	nethtml "golang.org/x/net/html"
	"golang.org/x/net/html/atom"

	appshared "einfach-mail/internal/application/shared"
	domainmail "einfach-mail/internal/domain/mail"
)

// quotedReplyBody returns the typed body, sanitized, with the original quoted
// below it.
//
// It reads the original from the cache and fetches it only when the body is not
// cached, which is a read-only request under a folder reservation. Callers run
// it before reserveSend: an account reservation excludes the folder reservation
// of that fetch, and a read failure must leave no reservation, marker or write.
// The original is cleaned with the display policy, and the composed body goes
// through the outgoing policy again. Nothing cleaned is stored.
func (w *MailWorkflow) quotedReplyBody(
	ctx context.Context,
	source domainmail.ReplySource,
	typed domainmail.OutgoingBody,
) (domainmail.OutgoingBody, error) {
	// The typed part is sanitized first, so a missing SendHTML capability or an
	// oversize body is refused before the original is read.
	typed, err := w.prepareOutgoingBody(ctx, typed)
	if err != nil {
		return domainmail.OutgoingBody{}, err
	}
	if typed, err = balanceTypedBody(typed); err != nil {
		return domainmail.OutgoingBody{}, err
	}
	cached, content, _, err := w.readOrFetchContent(ctx, source.Folder(), source.MessageID())
	if errors.Is(err, ErrMessageNotCached) {
		return domainmail.OutgoingBody{}, ErrReplySourceNotCached
	}
	if err != nil {
		return domainmail.OutgoingBody{}, replyQuoteReadError(err)
	}
	quote, err := replyQuoteOf(cached, content)
	if err != nil {
		return domainmail.OutgoingBody{}, err
	}
	composed, err := quote.Compose(typed)
	if err != nil {
		return domainmail.OutgoingBody{}, err
	}
	// The second pass is the gate: the quote and its header are part of the body.
	return w.prepareOutgoingBody(ctx, composed)
}

// replyQuoteOf is the quote of one cached original. A send and the status the
// composer shows build it the same way, so the status cannot disagree.
func replyQuoteOf(cached CachedMessage, content domainmail.MessageContent) (domainmail.ReplyQuote, error) {
	text, formatted, cut, err := quotedOriginal(content.Body())
	if err != nil {
		return domainmail.ReplyQuote{}, err
	}
	quote := domainmail.NewReplyQuote(cached.Message.Metadata(), content.Recipients(), text, formatted)
	if cut {
		quote = quote.WithCutOriginal()
	}
	return quote, nil
}

// replyQuoteReadError tags a failed read of the original and keeps its cause for
// the sign-in, cache and busy answers. A refused read keeps no cause: the
// composer reads ErrAccessDenied as a refused send and would offer the send
// permission.
func replyQuoteReadError(cause error) error {
	if errors.Is(cause, appshared.ErrAccessDenied) {
		return ErrReplyQuoteUnavailable
	}
	return fmt.Errorf("%w: %w", ErrReplyQuoteUnavailable, cause)
}

// quotedOriginal returns the text of an untrusted body and, for an HTML body,
// its markup cleaned with the display policy and balanced. cut reports an
// original over the display limit, of which only the start was read.
func quotedOriginal(body domainmail.MessageBody) (text, formatted string, cut bool, err error) {
	raw := body.Content()
	if len(raw) > maxHTMLBodyBytes {
		raw, cut = boundedPrefix(raw, maxHTMLBodyBytes), true
	}
	if body.ContentType() == domainmail.BodyTypeText {
		return raw, "", cut, nil
	}
	sanitized := emailPolicy().Sanitize(raw)
	if len(sanitized) > maxHTMLBodyBytes {
		return htmlText(boundedPrefix(sanitized, maxHTMLFallbackInputBytes), maxHTMLBodyBytes), "", true, nil
	}
	text = htmlText(sanitized, maxHTMLBodyBytes)
	if len(sanitized) > domainmail.MaxReplyQuoteBytes {
		// Too big to quote as markup, so the domain quotes and cuts the text.
		return text, "", cut, nil
	}
	formatted, err = balanceHTML(sanitized)
	if err != nil {
		// Markup nested deeper than maxQuoteNesting, or too deep for the parser,
		// is quoted as its text.
		return text, "", cut, nil
	}
	return text, formatted, cut, nil
}

// maxQuoteNesting is how deep the markup of a quote or of a typed part may
// nest. The HTML parser refuses a document that holds more than 512 open
// elements, and a mail program or a reader may be as strict. The sent body adds
// html, body and the quote around the markup, so this leaves room for them and
// for a reader's own wrappers.
const maxQuoteNesting = 256

// errNestedTooDeep reports markup nested deeper than maxQuoteNesting.
var errNestedTooDeep = errors.New("html is nested too deep")

// balanceTypedBody balances the HTML of a typed body, so what the person left
// open cannot swallow the quote that follows it. A plain body is unchanged.
func balanceTypedBody(typed domainmail.OutgoingBody) (domainmail.OutgoingBody, error) {
	if !typed.IsHTML() {
		return typed, nil
	}
	balanced, err := balanceHTML(typed.HTML())
	if err != nil {
		// The editor cannot nest this deep, so only a caller that skips it gets
		// here. The message is refused as one that is too large to send.
		return domainmail.OutgoingBody{}, fmt.Errorf("%w: %w", domainmail.ErrOutgoingBodyTooLarge, err)
	}
	return domainmail.NewHTMLOutgoingBody(balanced, typed.PlainText())
}

// nestingDepth is the number of elements from node down to its deepest child,
// counting node. The parser keeps a tree no deeper than 512 elements, so the
// recursion is bounded.
func nestingDepth(node *nethtml.Node) int {
	deepest := 0
	for child := node.FirstChild; child != nil; child = child.NextSibling {
		deepest = max(deepest, nestingDepth(child))
	}
	if node.Type == nethtml.ElementNode {
		deepest++
	}
	return deepest
}

// balanceHTML parses a fragment the way a receiving mail client does and writes
// it back, so every tag it opens is closed and a stray end tag is gone. The
// sanitizers filter tags one by one and leave a lone </blockquote> as it is.
// Wrapped around such a fragment, that tag would end the quote early, and text
// of the original would read as the sender's own answer. Markup nested deeper
// than maxQuoteNesting is refused.
func balanceHTML(fragment string) (string, error) {
	inDiv := &nethtml.Node{Type: nethtml.ElementNode, DataAtom: atom.Div, Data: "div"}
	nodes, err := nethtml.ParseFragment(strings.NewReader(fragment), inDiv)
	if err != nil {
		return "", fmt.Errorf("balance reply html: %w", err)
	}
	var balanced strings.Builder
	for _, node := range nodes {
		if nestingDepth(node) > maxQuoteNesting {
			return "", fmt.Errorf("balance reply html: %w", errNestedTooDeep)
		}
		if err := nethtml.Render(&balanced, node); err != nil {
			return "", fmt.Errorf("balance reply html: %w", err)
		}
	}
	return balanced.String(), nil
}
