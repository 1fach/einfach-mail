package mail

import (
	"context"
	"errors"
	"fmt"
	"strings"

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
	typed, err := w.prepareOutgoingBody(ctx, typed)
	if err != nil {
		return domainmail.OutgoingBody{}, err
	}
	cached, content, _, err := w.readOrFetchContent(ctx, source.Folder(), source.MessageID())
	if errors.Is(err, ErrMessageNotCached) {
		return domainmail.OutgoingBody{}, ErrReplySourceNotCached
	}
	if err != nil {
		return domainmail.OutgoingBody{}, fmt.Errorf("%w: %w", ErrReplyQuoteUnavailable, err)
	}
	text, formatted, cut := quotedOriginal(content.Body())
	quote := domainmail.NewReplyQuote(cached.Message.Metadata(), content.Recipients(), text, formatted)
	if cut {
		quote = quote.WithCutOriginal()
	}
	composed, err := quote.Compose(typed)
	if err != nil {
		return domainmail.OutgoingBody{}, err
	}
	return w.prepareOutgoingBody(ctx, composed)
}

// quotedOriginal returns the text of an untrusted body and, for an HTML body,
// its markup cleaned with the display policy. cut reports an original over the
// display limit, of which only the start was read.
func quotedOriginal(body domainmail.MessageBody) (text, formatted string, cut bool) {
	raw := body.Content()
	if len(raw) > maxHTMLBodyBytes {
		raw, cut = boundedPrefix(raw, maxHTMLBodyBytes), true
	}
	if body.ContentType() == domainmail.BodyTypeText {
		return raw, "", cut
	}
	sanitized := emailPolicy().Sanitize(raw)
	if len(sanitized) > maxHTMLBodyBytes {
		return textOfHTML(boundedPrefix(sanitized, maxHTMLFallbackInputBytes)), "", true
	}
	return textOfHTML(sanitized), sanitized, cut
}

// textOfHTML is the text of a cleaned fragment with one line per block, no
// trailing blanks and no run of empty lines.
func textOfHTML(fragment string) string {
	var lines []string
	for _, line := range strings.Split(extractText(fragment), "\n") {
		line = strings.TrimSpace(line)
		afterBlank := len(lines) == 0 || lines[len(lines)-1] == ""
		if line != "" || !afterBlank {
			lines = append(lines, line)
		}
	}
	return strings.Join(lines, "\n")
}
