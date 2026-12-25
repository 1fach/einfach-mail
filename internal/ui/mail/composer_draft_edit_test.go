package mail

import (
	"testing"

	"github.com/egoist/mygo/ui"

	"einfach-mail/internal/application/applicationtest"
)

func openHTMLDraft(t *testing.T, html string) (*mailTestHarness, *ui.Tester, *composerState, func()) {
	t.Helper()
	h, tt := newRichHarness(t, "")
	draft := applicationtest.ServerDraft(h.accountID, applicationtest.MessageID("d1"), "v1",
		draftContent(t, []string{"bob@example.test"}, "Plan", "").WithBody(richDraftBody(t, html)))
	h.view.commit(func() { h.view.openBoundComposer(loadedFor(t, draft)) })
	tt.Frame()
	return h, tt, h.view.composer, func() { click(t, tt, "Save draft"); tt.Frame() }
}

func TestDraftEditedAndPutBackIsNotChanged(t *testing.T) {
	for name, html := range map[string]string{
		"formatted":   "<p><b>Body</b></p>",
		"unformatted": "<p>Body</p>",
	} {
		t.Run(name, func(t *testing.T) {
			h, _, cs, save := openHTMLDraft(t, html)
			cs.doc.SetSelection(cs.doc.Text().Len(), cs.doc.Text().Len())
			cs.doc.InsertText("!")
			if !h.view.HasUnsavedComposer() {
				t.Fatal("an edited draft is not reported as changed")
			}
			cs.doc.Undo()
			if h.view.HasUnsavedComposer() {
				t.Error("a draft put back as it was is reported as changed")
			}
			save()
			if cs.status != composerDraftUnchanged || len(h.provider.DraftUpdates()) != 0 {
				t.Errorf("a draft put back as it was was saved: status=%v updates=%d", cs.status, len(h.provider.DraftUpdates()))
			}
		})
	}
}

func TestSendAsPlainTextOnAnUnchangedHTMLDraftSavesPlainText(t *testing.T) {
	for name, tc := range map[string]struct{ html, want string }{
		"formatted":   {"<p><b>Body</b></p>", "Body"},
		"unformatted": {"<p>Body</p>", "Body"},
	} {
		t.Run(name, func(t *testing.T) {
			h, tt, cs, save := openHTMLDraft(t, tc.html)
			h.view.commit(cs.setPlainOnly)
			if !h.view.HasUnsavedComposer() {
				t.Error("the draft is not reported as changed after Send as plain text")
			}
			save()
			waitMailUntil(t, tt, func() bool { return len(h.provider.DraftUpdates()) == 1 && !cs.inFlight }, "plain draft saved")
			body := h.provider.DraftUpdates()[0].Updated().Body()
			if body.IsHTML() || body.PlainText() != tc.want {
				t.Errorf("saved html=%v %q, want plain %q", body.IsHTML(), body.PlainText(), tc.want)
			}
		})
	}
}
