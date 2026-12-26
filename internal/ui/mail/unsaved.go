package mail

import (
	"errors"
	"strings"

	"github.com/egoist/mygo/ui/richtext"

	domainmail "einfach-mail/internal/domain/mail"
)

// HasUnsavedComposer reports whether the message being written, inline or in
// its own window, holds input that closing it would lose. Recipients, a
// subject, body text, formatting, a changed From and picked files count. An
// untouched signature, an empty reply and a draft that matches the server's do not.
//
// Read it in a binding, with [View.Follow], and it follows typing.
func (v *View) HasUnsavedComposer() bool {
	cs := v.composer
	return cs != nil && cs.open && cs.holdsUnsavedInput(v.formattingOn())
}

func (cs *composerState) holdsUnsavedInput(htmlOK bool) bool {
	cs.followInput()
	switch {
	case cs.status == composerAccepted, cs.status == composerAcceptedNeedsResolution, cs.status == composerDraftDiscarded:
		// The provider has the message, or already discarded the draft.
		return false
	case cs.changesFiles():
		// Picked files and removals of a draft's files are not saved yet.
		return true
	case cs.bound:
		return cs.differsFromDraft(htmlOK)
	}
	return hasRecipientText(cs.to.Peek()) || hasRecipientText(cs.cc.Peek()) || hasRecipientText(cs.bcc.Peek()) ||
		strings.TrimSpace(cs.subject.Peek()) != "" || cs.bodyEdited() || cs.senderChanged()
}

func (cs *composerState) senderChanged() bool {
	return len(cs.verifiedSenders) > 0 && cs.fromChoice.Peek() != cs.verifiedSenders[0].Value()
}

// followInput makes a binding that calls holdsUnsavedInput rerun at each edit.
// The rest is read untracked, because only an edit changes the answer between
// the commits the view follows.
func (cs *composerState) followInput() {
	cs.to.Get()
	cs.cc.Get()
	cs.bcc.Get()
	cs.subject.Get()
	cs.fromChoice.Get()
	cs.doc.Text()
}

func hasRecipientText(raw string) bool {
	return strings.TrimSpace(strings.NewReplacer(",", "", ";", "").Replace(raw)) != ""
}

// differsFromDraft is true for a form the server's draft would not accept as
// is, as for one that cannot be saved.
func (cs *composerState) differsFromDraft(htmlOK bool) bool {
	content, msg := cs.draftContentFromForm(htmlOK)
	if msg != "" {
		return true
	}
	_, err := domainmail.NewDraftUpdate(cs.draft, content)
	return !errors.Is(err, domainmail.ErrDraftUnchanged)
}

// bodyEdited is false for a body that is blank or only the signature the
// composer inserted, as it inserted it.
func (cs *composerState) bodyEdited() bool {
	text := cs.doc.Text()
	if !hasVisibleText(text) {
		return false
	}
	return text.Len() != cs.signed.Len() || !text.Equal(cs.signed)
}

// hasVisibleText stops at the first character that is not white space, so a
// long message costs no more to check than a short one.
func hasVisibleText(text richtext.Text) bool {
	for _, paragraph := range text.Paragraphs() {
		for _, run := range paragraph.Runs {
			if strings.TrimSpace(run.Text) != "" {
				return true
			}
		}
	}
	return false
}
