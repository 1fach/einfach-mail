package mail

import (
	"github.com/egoist/mygo/ui"
	"github.com/egoist/mygo/ui/richtext"
)

// loadSignature reads off the UI thread. A composer that opened before the read
// finished gets the signature when it arrives.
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

// settleSignature inserts only into the empty body of an editable composer with
// no send awaiting resolution, so the signature is never added twice, never
// over typed text, and never at send time: it stays in the body to edit or
// delete. Reply and forward bodies sit above the content the provider appends,
// so the signature precedes the quote. The caret stays above it.
func (v *View) settleSignature(cs *composerState) {
	if !v.signatureLoaded {
		return
	}
	if cs.bound || cs.status != composerEditing || v.pendingSend != nil {
		return
	}
	if ui.Untrack(cs.doc.Text).Len() != 0 {
		return
	}
	initial := v.signature.InitialBody()
	if initial == "" {
		return
	}
	cs.signed = richtext.NewText(initial)
	cs.doc.SetText(cs.signed)
	cs.doc.SetSelection(0, 0)
}
