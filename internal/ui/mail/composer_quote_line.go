package mail

import (
	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	appmail "einfach-mail/internal/application/mail"
	"einfach-mail/internal/ui/theme"
)

// What a reply says of the original it quotes. The line at open is quiet about
// an original it cannot read, because nothing was sent yet. A send that cannot
// read it says the longer notice, and the notice takes the place of the line.
const (
	replyQuoteAddedText      = "The original is added below your text."
	replyQuoteShortenedText  = "The original is long. Only its start is added."
	replyQuoteUnreadableLine = "The original could not be read."
	replyQuoteUnreadableText = replyQuoteUnreadableLine + " Nothing was sent."
)

// quotesOriginal says whether the message quotes its original.
func (c *composerState) quotesOriginal() bool {
	return c.mode == composerReply || c.mode == composerReplyAll
}

// loadReplyQuoteStatus reads, off the main thread, what the reply will quote.
// The answer is dropped when the composer is gone or another message has taken
// its place. Reading it marks, reserves and stores nothing.
func (v *View) loadReplyQuoteStatus(cs *composerState) {
	if v.workflow == nil || v.composer != cs {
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

// replyQuoteLine is the line under the message, or "" when there is none. A
// send that fails says so in the composer's notice, so the line gives way to the
// notice and never repeats it. Only a reply reads the status, so no other
// message has an answer.
func (c *composerState) replyQuoteLine() string {
	if !c.quoteRead || c.status != composerEditing {
		return ""
	}
	switch c.quote {
	case appmail.ReplyQuoteShortened:
		return replyQuoteShortenedText
	case appmail.ReplyQuoteUnreadable:
		return replyQuoteUnreadableLine
	default:
		return replyQuoteAddedText
	}
}

// replyQuoteRowShown keeps the row of the line from the start of a reply, so
// the text above it does not move when the answer arrives.
func (c *composerState) replyQuoteRowShown() bool {
	return !c.quoteRead || c.replyQuoteLine() != ""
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
