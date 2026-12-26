package mail

import (
	"fmt"
	"slices"

	domainshared "einfach-mail/internal/domain/shared"
)

// ComposerEdit identifies the unsaved input a discard confirmation covers.
type ComposerEdit struct {
	composer    *composerState
	bodyVersion uint64
	fields      [5]string
	files       []SelectedLocalFile
}

func (v *View) UnsavedComposerEdit() (ComposerEdit, bool) {
	if !v.HasUnsavedComposer() {
		return ComposerEdit{}, false
	}
	cs := v.composer
	return ComposerEdit{
		composer: cs, bodyVersion: cs.doc.Version(),
		fields: [5]string{cs.to.Peek(), cs.cc.Peek(), cs.bcc.Peek(), cs.subject.Peek(), cs.fromChoice.Peek()},
		files:  slices.Clone(cs.attachments),
	}, true
}

func (e ComposerEdit) Equal(other ComposerEdit) bool {
	return e.composer == other.composer && e.bodyVersion == other.bodyVersion &&
		e.fields == other.fields && slices.Equal(e.files, other.files)
}

// Format keeps draft fields out of diagnostic output.
func (ComposerEdit) Format(state fmt.State, _ rune) {
	domainshared.WriteFormatted(state, domainshared.Redacted)
}
