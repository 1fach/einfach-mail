package mail

import (
	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	appmail "einfach-mail/internal/application/mail"
	"einfach-mail/internal/ui/theme"
)

// What a reply says of the original it quotes. The unreadable text is also what
// a send says when it cannot read the original, so the person sees it once.
const (
	replyQuoteAddedText      = "The original is added below your text."
	replyQuoteShortenedText  = "The original is long. Only its start is added."
	replyQuoteUnreadableText = "The original could not be read. Nothing was sent."
)

// quotesOriginal says whether the message quotes its original.
func (c *composerState) quotesOriginal() bool {
	return c.mode == composerReply || c.mode == composerReplyAll
}

// loadReplyQuoteStatus reads, off the main thread, what the reply will quote.
// The answer is dropped when the composer is gone or another message has taken
// its place. Reading it marks, reserves and stores nothing.
func (v *View) loadReplyQuoteStatus(cs *composerState) {
	if v.workflow == nil {
		return
	}
	workflow, ctx, source := v.workflow, v.rootCtx, cs.source
	go func() {
		status := workflow.LoadReplyQuoteStatus(ctx, source)
		v.postUI(func() {
			if v.composer != cs {
				return
			}
			cs.quote, cs.quoteRead = status, true
		})
	}()
}

// replyQuoteLine is the line under the message, or "" when there is none. The
// unreadable original is said by the composer's notice, and so is every error
// of a send, so the line gives way to a notice and never repeats it.
func (c *composerState) replyQuoteLine() string {
	if !c.quotesOriginal() || !c.quoteRead || c.status != composerEditing {
		return ""
	}
	switch c.quote {
	case appmail.ReplyQuoteAdded:
		return replyQuoteAddedText
	case appmail.ReplyQuoteShortened:
		return replyQuoteShortenedText
	default:
		return ""
	}
}

// replyQuoteRowShown keeps the row of the line from the start of a reply, so
// the text above it does not move when the answer arrives.
func (c *composerState) replyQuoteRowShown() bool {
	return c.quotesOriginal() && (!c.quoteRead || c.replyQuoteLine() != "")
}

// buildReplyQuoteLine says under the message that the original is added.
func (v *View) buildReplyQuoteLine(cs *composerState) {
	if !cs.quotesOriginal() {
		return
	}
	v.show(cs.replyQuoteRowShown, func() {
		ui.Column().Key("mail-composer-quote-line").
			Style(s.NoShrink(true), s.Padding(theme.SpaceS, theme.SpaceXL)).
			Children(func() {
				ui.Text(live(v, cs.replyQuoteLine)).
					Style(s.FontSize(theme.Label), s.TextColor(theme.Of().TextSubtle))
			})
	})
}
