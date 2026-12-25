package mail

import (
	"errors"
	"strings"

	"github.com/egoist/mygo/ui/richtext"

	domainmail "einfach-mail/internal/domain/mail"
)

// HasUnsavedComposer reports whether the message being written, inline or in
// its own window, holds input that closing it would lose. Recipients, a
// subject, body text, formatting and picked files count. An untouched
// signature, an empty reply and a draft that matches the server's do not.
//
// Read it in a binding, with [View.Follow], and it follows typing.
func (v *View) HasUnsavedComposer() bool {
	cs := v.composer
	return cs != nil && cs.open && cs.holdsUnsavedInput()
}

func (cs *composerState) holdsUnsavedInput() bool {
	cs.followInput()
	switch {
	case cs.status == composerAccepted, cs.status == composerAcceptedNeedsResolution:
		// The provider has the message.
		return false
	case len(cs.attachments) > 0:
		// A draft keeps no attachments.
		return true
	case cs.bound:
		return cs.differsFromDraft()
	}
	return hasRecipientText(cs.to.Peek()) || hasRecipientText(cs.cc.Peek()) || hasRecipientText(cs.bcc.Peek()) ||
		strings.TrimSpace(cs.subject.Peek()) != "" || cs.bodyEdited()
}

// followInput makes a binding that calls holdsUnsavedInput rerun at each edit.
// The rest is read untracked, because only an edit changes the answer between
// the commits the view follows.
func (cs *composerState) followInput() {
	cs.to.Get()
	cs.cc.Get()
	cs.bcc.Get()
	cs.subject.Get()
	cs.body.Get()
	if cs.richMode {
		cs.richDoc.Text()
	}
}

func hasRecipientText(raw string) bool {
	return strings.TrimSpace(strings.NewReplacer(",", "", ";", "").Replace(raw)) != ""
}

// differsFromDraft is true for a form the server's draft would not accept as
// is, as for one that cannot be saved.
func (cs *composerState) differsFromDraft() bool {
	content, msg := cs.draftContentFromForm()
	if msg != "" {
		return true
	}
	_, err := domainmail.NewDraftUpdate(cs.draft, content)
	return !errors.Is(err, domainmail.ErrDraftUnchanged)
}

// bodyEdited is false for a body that is blank or only the signature the
// composer inserted.
func (cs *composerState) bodyEdited() bool {
	if cs.richMode {
		text := cs.richDoc.Text()
		return strings.TrimSpace(text.String()) != "" &&
			(cs.signedBody == "" || !text.Equal(richtext.NewText(cs.signedBody)))
	}
	body := cs.body.Peek()
	return strings.TrimSpace(body) != "" && body != cs.signedBody
}
