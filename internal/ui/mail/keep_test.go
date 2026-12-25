package mail

import (
	"fmt"
	"testing"
	"time"

	"github.com/egoist/mygo/ui"
	"github.com/egoist/mygo/ui/richtext"

	domainmail "einfach-mail/internal/domain/mail"
	domainshared "einfach-mail/internal/domain/shared"
)

const longListLength = 500

func longListRow(i int) string { return fmt.Sprintf("Alice <alice@example.test>. Note %03d", i) }

func longListHarness(t *testing.T) (*mailTestHarness, *ui.Tester) {
	t.Helper()
	h := newMailTestHarness(t, popoutCapabilities())
	for i := range longListLength {
		msg := makeTestMessage(h.inboxRef, fmt.Sprintf("n%03d", i), "Alice", "alice@example.test", fmt.Sprintf("Note %03d", i), "Preview",
			h.now.Add(-time.Duration(i+1)*time.Second), domainmail.ReadStateRead, domainshared.None[domainmail.FollowUpFlagStatus]())
		h.cache.SeedMessage(msg, domainshared.Some(domainmail.NewMessageBody(domainmail.BodyTypeText, "Body")))
	}
	tt := newTester(t, h.renderShell, 1280, 800)
	t.Cleanup(h.view.Close)
	h.waitSynced(t, tt)
	return h, tt
}

func builtMessageRows(tt *ui.Tester) int {
	n := 0
	for _, info := range tt.AccessAll() {
		if info.Role == ui.RoleListItem || info.Role == ui.RoleOption {
			n++
		}
	}
	return n
}

func TestALongListBuildsTheRowsInViewAndEndFocusesTheLast(t *testing.T) {
	h, tt := longListHarness(t)
	if n := builtMessageRows(tt); n == 0 || n > 60 {
		t.Fatalf("%d rows are built for %d messages, want those in view", n, longListLength)
	}
	click(t, tt, longListRow(0))
	waitMailUntil(t, tt, func() bool { return h.view.mainReader.detail.kind == detailOpened }, "the first message")
	tt.Key(0, ui.KeyEnd)
	last := longListRow(longListLength - 1)
	waitMailUntil(t, tt, func() bool { return tt.Focused(last) }, "End to focus the last message")
}

// TestAChangeToOneMessageKeepsEveryRow also checks that the scroll position,
// the selection and the focus stay.
func TestAChangeToOneMessageKeepsEveryRow(t *testing.T) {
	h, tt := longListHarness(t)
	const at = 40
	list, ok := tt.Find(longListRow(2))
	if !ok {
		t.Fatal("the third row is not in view")
	}
	over := ui.Point{X: list.X + 20, Y: list.Y + 20}
	for range 200 {
		if row, ok := tt.Find(longListRow(at)); ok && row.Y < 500 {
			break
		}
		tt.Scroll(over, 0, 120)
		tt.Frame()
	}
	click(t, tt, longListRow(at))
	waitMailUntil(t, tt, func() bool { return h.view.mainReader.detail.kind == detailOpened }, "the message to open")
	tt.Frame()
	before, _ := tt.Find(longListRow(at))
	remakes := len(tt.Remakes())

	requireKept := func(when string) {
		t.Helper()
		label := longListRow(at)
		row, ok := tt.Find(label)
		if !ok || row.Y != before.Y {
			t.Fatalf("%s: the row is at %v (found %t), want y=%v", when, row, ok, before.Y)
		}
		if !tt.Focused(label) {
			t.Fatalf("%s: the row lost the focus", when)
		}
		if id, ok := h.view.mainReader.selectedMessageID(); !ok || id.Value() != fmt.Sprintf("message-n%03d", at) {
			t.Fatalf("%s: the selection changed", when)
		}
	}
	idle := func() bool { return !h.view.messageUpdateInProgress() && !h.view.syncTaskActive }
	h.view.commandAction(h.view.mainReader, cmdReadState)()
	waitMailUntil(t, tt, idle, "the read state")
	if h.view.messages[at].Metadata().ReadState() != domainmail.ReadStateUnread {
		t.Fatal("the message is not unread")
	}
	requireKept("read state")
	h.view.commandAction(h.view.mainReader, cmdFlag)()
	waitMailUntil(t, tt, idle, "the flag")
	requireKept("flag")
	h.view.Refresh()
	waitMailUntil(t, tt, idle, "the sync")
	requireKept("sync")

	// The reader opens its message anew after a sync. Nothing else is made anew,
	// so no row is.
	const reader = 1
	if made := tt.Remakes()[remakes:]; len(made) > reader {
		t.Errorf("%d parts of the view were made anew, want the reader only: %v", len(made), made)
	}
}

// disturb does everything that must not touch an open composer's text.
func disturb(t *testing.T, h *popoutHarness, tt *ui.Tester) {
	t.Helper()
	h.view.postUI(func() { h.view.signatureLoaded = true })
	tt.Frame()
	h.view.commit(h.view.Refresh)
	waitMailUntil(t, tt, func() bool { return !h.view.syncTaskActive }, "the sync")
	for _, width := range []float32{620, 1280} {
		tt.Resize(width, 900)
		tt.Frame()
	}
}

func clickField(t *testing.T, tt *ui.Tester, name string) {
	t.Helper()
	field, ok := tt.AccessByRole(ui.RoleTextField, name)
	if !ok {
		t.Fatalf("no text field %q", name)
	}
	tt.ClickAt(ui.Point{X: field.Bounds.X + field.Bounds.W/2, Y: field.Bounds.Y + field.Bounds.H/2})
	tt.Frame()
}

func TestComposerTextSurvivesResultsResizePopOutAndDockBack(t *testing.T) {
	h := newPopoutHarness(t, "alias@example.test")
	openInline(t, h)
	cs := fillComposer(t, h)
	want := composerTextsOf(cs)
	requireText := func(tt *ui.Tester, when string) {
		t.Helper()
		if h.view.composer != cs || composerTextsOf(cs) != want {
			t.Fatalf("%s changed the composer's text", when)
		}
		if body, ok := tt.AccessByRole(ui.RoleTextField, "Message"); !tt.HasText(want.subject) || !ok || body.Value != want.body {
			t.Fatalf("%s: the fields do not show the text", when)
		}
	}
	disturb(t, h, h.tt)
	requireText(h.tt, "inline")
	click(t, h.tt, "Pop out")
	popout := h.host.only().tester()
	disturb(t, h, popout)
	requireText(popout, "popped out")
	clickField(t, popout, "Subject")
	popout.Key(0, ui.KeyEnd)
	popout.Type(" two")
	want.subject += " two"
	requireText(popout, "typing in the window")
	click(t, popout, "Dock back")
	h.tt.Frame()
	requireText(h.tt, "docked back")
}

func TestTypingGoesOnInTheSameFieldAcrossABackgroundResult(t *testing.T) {
	h := newPopoutHarness(t)
	cs := openInline(t, h)
	clickField(t, h.tt, "Subject")
	h.tt.Type("Synthetic ")
	h.view.commit(h.view.Refresh)
	waitMailUntil(t, h.tt, func() bool { return !h.view.syncTaskActive }, "the sync")
	h.tt.Type("plan")
	if got := cs.subject.Peek(); got != "Synthetic plan" {
		t.Fatalf("subject = %q, want the typing to go on where it was", got)
	}
}

func TestRichDocumentSurvivesResultsResizePopOutAndDockBack(t *testing.T) {
	h := newPopoutHarness(t)
	openInline(t, h)
	cs := openedComposer(t, h.mailTestHarness, h.tt)
	doc := cs.doc
	doc.SetText(richtext.NewText("Synthetic rich body"))
	requireDoc := func(when string) {
		t.Helper()
		if h.view.composer != cs || cs.doc != doc || doc.Text().String() != "Synthetic rich body" {
			t.Fatalf("%s changed the rich document", when)
		}
	}
	disturb(t, h, h.tt)
	requireDoc("inline")
	click(t, h.tt, "Pop out")
	popout := h.host.only().tester()
	disturb(t, h, popout)
	requireDoc("popped out")
	click(t, popout, "Dock back")
	h.tt.Frame()
	requireDoc("docked back")
}
