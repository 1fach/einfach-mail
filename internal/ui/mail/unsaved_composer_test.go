package mail

import (
	"testing"

	"github.com/egoist/mygo/ui"

	"einfach-mail/internal/application/applicationtest"
	domainaccount "einfach-mail/internal/domain/account"
	domainmail "einfach-mail/internal/domain/mail"
	domainshared "einfach-mail/internal/domain/shared"
)

// unsaved reads what the sign-out confirmation reads, outside any binding.
func unsaved(h *mailTestHarness) bool {
	return ui.Untrack(h.view.HasUnsavedComposer)
}

func TestNoComposerHoldsNoUnsavedInput(t *testing.T) {
	h, _ := newSignedMailHarness(t, syntheticSignatureText)
	if unsaved(h) {
		t.Fatal("a view without a composer reports unsaved input")
	}
}

func TestAComposerHoldsUnsavedInputOnlyForWhatThePersonAdded(t *testing.T) {
	type edit func(cs *composerState)
	tests := []struct {
		name string
		edit edit
		want bool
	}{
		{"nothing typed", func(*composerState) {}, false},
		{"recipient", func(cs *composerState) { cs.to.Set("bob@example.test") }, true},
		{"cc", func(cs *composerState) { cs.cc.Set("cc@example.test") }, true},
		{"bcc", func(cs *composerState) { cs.bcc.Set("bcc@example.test") }, true},
		{"subject", func(cs *composerState) { cs.subject.Set("Synthetic plan") }, true},
		{"body", func(cs *composerState) { cs.setBodyText("Synthetic words") }, true},
		{"words added below the signature", func(cs *composerState) { cs.setBodyText(cs.bodyText() + "more") }, true},
		{"blank recipient and subject", func(cs *composerState) { cs.to.Set(" ,; "); cs.subject.Set("  ") }, false},
		{"signature deleted", func(cs *composerState) { cs.setBodyText("") }, false},
		{"blank body", func(cs *composerState) { cs.setBodyText(" \n ") }, false},
		{"picked file", func(cs *composerState) {
			cs.attachments = []SelectedLocalFile{{Path: "/synthetic/doc.txt", Name: "doc.txt", Size: 1}}
		}, true},
		{"formatted signature", func(cs *composerState) {
			cs.doc.SetSelection(0, cs.doc.Text().Len())
			cs.doc.ToggleBold()
		}, true},
		{"typed above the signature", func(cs *composerState) {
			cs.doc.SetSelection(0, 0)
			cs.doc.InsertText("Synthetic words")
		}, true},
		{"sent message", func(cs *composerState) {
			cs.setBodyText("Synthetic words")
			cs.status = composerAccepted
		}, false},
	}
	for _, mode := range composerModes {
		for _, tc := range tests {
			t.Run(mode.name+"/"+tc.name, func(t *testing.T) {
				h, tt := newSignedMailHarness(t, syntheticSignatureText)
				openComposer(t, h, tt, mode.open, mode.mode)
				if got := h.view.composer.bodyText(); got != wantSignedBody {
					t.Fatalf("composer body = %q, want the signature %q", got, wantSignedBody)
				}
				h.view.commit(func() { tc.edit(h.view.composer) })
				if got := unsaved(h); got != tc.want {
					t.Errorf("HasUnsavedComposer() = %v, want %v", got, tc.want)
				}
			})
		}
	}
}

func TestADraftThatMatchesTheServerHoldsNothingUnsaved(t *testing.T) {
	h, tt := newSignedMailHarness(t, "")
	openComposer(t, h, tt, "New mail", composerNewMessage)
	cs := h.view.composer
	content := draftContent(t, []string{"bob@example.test"}, "Synthetic plan", "Synthetic words")
	version := applicationtest.Must(domainmail.NewDraftVersion("v1"))
	draft := applicationtest.Must(domainmail.NewVersionedServerDraft(h.accountID, applicationtest.MessageID("d1"), version, content))
	h.view.commit(func() {
		cs.fillFromDraft(loadedDraft{draft: draft})
		cs.bindDraft(draft)
	})
	if unsaved(h) {
		t.Fatal("a draft equal to the server's reports unsaved input")
	}
	h.view.commit(func() { cs.subject.Set("Another subject") })
	if !unsaved(h) {
		t.Error("an edit of a saved draft is not reported")
	}
	h.view.commit(func() { cs.subject.Set("Synthetic plan") })
	if unsaved(h) {
		t.Error("an edit that was undone is still reported")
	}
	h.view.commit(func() {
		cs.attachments = []SelectedLocalFile{{Path: "/synthetic/doc.txt", Name: "doc.txt", Size: 1}}
	})
	if !unsaved(h) {
		t.Error("a picked file on a saved draft is not reported")
	}
}

func TestAComposerInItsOwnWindowHoldsUnsavedInputToo(t *testing.T) {
	h := newPopoutHarness(t)
	openInline(t, h)
	fillComposer(t, h)
	h.tt.Frame()
	click(t, h.tt, "Pop out")
	if h.view.composerWindow == nil {
		t.Fatal("the composer did not open in a window")
	}
	if !unsaved(h.mailTestHarness) {
		t.Error("a composer in its own window reports no unsaved input")
	}
}

func TestUnsavedInputFollowsTypingInABinding(t *testing.T) {
	h, tt := newSignedMailHarnessWith(t, syntheticSignatureText, func(h *mailTestHarness) {
		h.renderShell()
		ui.Text(func() string {
			h.view.Follow()
			if h.view.HasUnsavedComposer() {
				return "unsaved-input-shown"
			}
			return "unsaved-input-hidden"
		})
	})
	openComposer(t, h, tt, "New mail", composerNewMessage)
	if !tt.HasText("unsaved-input-hidden") {
		t.Fatalf("an untouched composer shows input as unsaved: %q", tt.Texts())
	}
	if err := tt.Click("Message"); err != nil {
		t.Fatalf("focus body: %v", err)
	}
	tt.Type("Synthetic words")
	tt.Frame()
	if !tt.HasText("unsaved-input-shown") {
		t.Errorf("typing did not reach the binding: %q", tt.Texts())
	}
}

func TestUnsavedInputFollowsFromChangeInABinding(t *testing.T) {
	h := newMailTestHarness(t, popoutCapabilitiesWith(domainaccount.MailActionSendFromAlias), "alias@example.test")
	h.restartView(h.workflow)
	msg := makeTestMessage(h.inboxRef, "r1", "Alice", "alice@example.test", "Original Topic", "Preview", h.now.Add(-1),
		domainmail.ReadStateRead, domainshared.None[domainmail.FollowUpFlagStatus]())
	h.cache.SeedMessage(msg, domainshared.Some(domainmail.NewMessageBody(domainmail.BodyTypeText, "Hello")))
	tt := newTester(t, func() {
		h.renderShell()
		ui.Text(func() string {
			h.view.Follow()
			if h.view.HasUnsavedComposer() {
				return "unsaved-input-shown"
			}
			return "unsaved-input-hidden"
		})
	}, 1280, 800)
	t.Cleanup(h.view.Close)
	h.waitSynced(t, tt)
	waitMailUntil(t, tt, func() bool { return h.view.signatureLoaded }, "signature loaded")

	openComposer(t, h, tt, "New mail", composerNewMessage)
	if !tt.HasText("unsaved-input-hidden") {
		t.Fatalf("an untouched composer shows input as unsaved: %q", tt.Texts())
	}
	defaultSender := h.view.composer.fromChoice.Peek()
	h.view.composer.fromChoice.Set("alias@example.test")
	tt.Frame()
	if !tt.HasText("unsaved-input-shown") {
		t.Errorf("changing From did not recompute the binding: %q", tt.Texts())
	}
	h.view.composer.fromChoice.Set(defaultSender)
	tt.Frame()
	if !tt.HasText("unsaved-input-hidden") {
		t.Errorf("restoring default From did not recompute the binding: %q", tt.Texts())
	}
}

// A draft nobody edited holds nothing unsaved in any format it was saved in,
// and any edit of its text does.
func TestAnUneditedDraftHoldsNothingUnsavedInAnyFormat(t *testing.T) {
	for _, tc := range []struct {
		name string
		body func(t *testing.T) domainmail.OutgoingBody
	}{
		{"plain", func(*testing.T) domainmail.OutgoingBody {
			return domainmail.NewPlainOutgoingBody("Body\n\n  indented\n")
		}},
		{"unformatted HTML", func(t *testing.T) domainmail.OutgoingBody { return richDraftBody(t, "<p>Body</p>") }},
		{"formatted HTML", func(t *testing.T) domainmail.OutgoingBody { return richDraftBody(t, "<p><b>Body</b></p>") }},
	} {
		t.Run(tc.name, func(t *testing.T) {
			h, _ := newRichHarness(t, "")
			draft := applicationtest.ServerDraft(h.accountID, applicationtest.MessageID("d1"), "v1",
				draftContent(t, []string{"bob@example.test"}, "Plan", "").WithBody(tc.body(t)))
			h.view.commit(func() { h.view.openBoundComposer(loadedFor(t, draft)) })
			cs := h.view.composer
			if unsaved(h) {
				t.Fatal("a draft that was only opened reports unsaved input")
			}
			h.view.commit(func() { cs.doc.InsertText("!") })
			if !unsaved(h) {
				t.Error("an edit of the text is not reported")
			}
		})
	}
}
