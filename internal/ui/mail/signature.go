package mail

import (
	"unicode/utf8"

	"github.com/egoist/mygo/ui"
)

// loadSignature reads the account's signature off the UI thread. A composer
// that opened before the read finished gets it when it arrives.
func (v *View) loadSignature() {
	workflow, ctx := v.workflow, v.rootCtx
	go func() {
		signature, err := workflow.LoadSignature(ctx)
		v.postUI(func() {
			v.signatureLoaded = true
			if err == nil {
				v.signature = signature
			}
			if v.composer != nil {
				v.settleSignature(v.composer)
			}
		})
	}()
}

// settleSignature puts the signature into cs's editable body. It runs when a
// composer opens and when the load finishes, and inserts only into an empty
// body, so the signature is never added twice. The text stays in the body for the user to edit or delete, and it is never added at
// send time. It is inserted only into an untouched body of an editable
// composer, so text the user already typed and a composer that is resolving an
// earlier send are left as they are. Reply, reply all and forward bodies sit
// above the quoted or forwarded content the provider appends, so the signature
// follows the user's text and precedes the quote.
func (v *View) settleSignature(cs *composerState) {
	if !v.signatureLoaded {
		return
	}
	if cs.body != "" || cs.status != composerEditing || v.pendingSend != nil {
		return
	}
	cs.body = v.signature.InitialBody()
	cs.signedBody = cs.body
	cs.caretToStart = cs.body != ""
}

// keepCaretAboveSignature keeps the caret above an inserted signature until
// the user edits the body: it starts there, and the select-all that Tab into
// the field applies collapses to the start instead of letting the first typed
// character replace the signature. A click places the caret where it landed.
func (cs *composerState) keepCaretAboveSignature(c *ui.Context, body ui.Element) {
	if cs.signedBody == "" || cs.body != cs.signedBody {
		return
	}
	focused := cs.bodyFocus.Focused(c)
	gainedFocus := focused && !cs.bodyWasFocused
	cs.bodyWasFocused = focused
	switch {
	case cs.caretToStart:
		cs.caretToStart = false
		body.SetTextSelection(0, 0)
	case gainedFocus:
		if start, end := body.TextSelection(); start == 0 && end == utf8.RuneCountInString(cs.body) {
			body.SetTextSelection(0, 0)
		}
	}
}
