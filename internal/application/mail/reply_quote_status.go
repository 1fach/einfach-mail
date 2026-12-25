package mail

import (
	"context"

	domainmail "einfach-mail/internal/domain/mail"
)

// ReplyQuoteStatus is what a reply says of the original it quotes. It is only a
// kind. No text or markup of the original leaves the workflow with it.
type ReplyQuoteStatus int

const (
	// ReplyQuoteAdded is a whole original, or one the send will read first.
	ReplyQuoteAdded ReplyQuoteStatus = iota
	// ReplyQuoteShortened is an original of which only the start is quoted.
	ReplyQuoteShortened
	// ReplyQuoteUnreadable is an original the cache cannot give.
	ReplyQuoteUnreadable
)

// LoadReplyQuoteStatus tells, for a composer that has just opened, what the
// send of this reply would quote. It reads the cache only. It makes no request,
// takes no reservation and stores nothing, so a stale answer costs nothing.
//
// An original whose body is not cached counts as added, because the send
// fetches it. The send decides: a body that changed, was synced or was evicted
// since this read is quoted as it is when the send runs, and a send that cannot
// read it fails with ErrReplyQuoteUnavailable whatever this said.
func (w *MailWorkflow) LoadReplyQuoteStatus(ctx context.Context, source domainmail.ReplySource) ReplyQuoteStatus {
	if source.AccountID() != w.accountID {
		return ReplyQuoteUnreadable
	}
	cached, err := w.readCachedMessage(ctx, source.Folder(), source.MessageID())
	if err != nil {
		return ReplyQuoteUnreadable
	}
	content, found := cached.Content.Get()
	if !found {
		return ReplyQuoteAdded
	}
	quote, err := replyQuoteOf(cached, content)
	if err != nil {
		return ReplyQuoteUnreadable
	}
	if quote.Shortened() {
		return ReplyQuoteShortened
	}
	return ReplyQuoteAdded
}
