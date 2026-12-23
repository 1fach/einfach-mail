package mail

import (
	"unicode/utf8"

	"github.com/egoist/mygo/ui"
	"github.com/egoist/mygo/ui/richtext"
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
// body of an editable composer with no send awaiting resolution, so the
// signature is never added twice, never over text the user already typed, and
// never at send time: it stays in the body for the user to edit or delete.
// Reply, reply all and forward bodies sit above the quoted or forwarded
// content the provider appends, so the signature follows the user's text and
// precedes the quote.
func (v *View) settleSignature(cs *composerState) {
	if !v.signatureLoaded {
		return
	}
	if cs.bound || cs.status != composerEditing || v.pendingSend != nil {
		return
	}
	if cs.richMode {
		// The signature arrived after the user chose Rich text: it goes into
		// an empty document only, above which the caret stays.
		if cs.richDoc.Text().Len() != 0 {
			return
		}
		initial := v.signature.InitialBody()
		if initial == "" {
			return
		}
		cs.body.Set(initial)
		cs.signedBody = initial
		cs.richDoc.SetText(richtext.NewText(initial))
		cs.richDoc.SetSelection(0, 0)
		return
	}
	if cs.body.Peek() != "" {
		return
	}
	cs.signedBody = v.signature.InitialBody()
	cs.body.Set(cs.signedBody)
	cs.caretToStart = cs.signedBody != ""
}

// keepCaretAboveSignature keeps the caret above an inserted signature until
// the user edits the body: it starts there, and the select-all that Tab into
// the field applies collapses to the start instead of letting the first typed
// character replace the signature. A click places the caret where it landed.
func (v *View) keepCaretAboveSignature(cs *composerState, body *ui.TextAreaElement) {
	untouched := func() bool { return cs.signedBody != "" && cs.body.Peek() == cs.signedBody }
	ui.Watch(live(v, func() bool { return cs.caretToStart }), func(wanted, _ bool) {
		if wanted && untouched() {
			cs.caretToStart = false
			body.SetTextSelection(0, 0)
		}
	})
	collapse := func() {
		if start, end := body.TextSelection(); untouched() && start == 0 && end == utf8.RuneCountInString(cs.signedBody) {
			body.SetTextSelection(0, 0)
		}
	}
	window := ui.Current()
	ui.Watch(body.Focused, func(focused, _ bool) {
		if focused {
			// Tab selects the text only once the field has the focus.
			window.Post(collapse)
		}
	})
}
