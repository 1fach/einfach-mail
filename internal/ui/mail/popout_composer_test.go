package mail

import (
	"slices"
	"testing"

	"github.com/egoist/mygo/ui"
	"github.com/egoist/mygo/ui/richtext"

	domainmail "einfach-mail/internal/domain/mail"
	"einfach-mail/internal/ui/components"
)

func poppedComposer(t *testing.T, h *popoutHarness) (*composerState, *fakePopoutWindow) {
	t.Helper()
	openInline(t, h)
	cs := fillComposer(t, h)
	h.tt.Frame()
	click(t, h.tt, "Pop out")
	return cs, h.host.only()
}

func TestPopOutOpensTheComposerInA960x760WindowOfItsOwn(t *testing.T) {
	h := newPopoutHarness(t)
	cs, w := poppedComposer(t, h)
	if w.opts.Width != 960 || w.opts.Height != 760 || w.opts.MinWidth != 560 || w.opts.MinHeight != 480 {
		t.Errorf("window = %dx%d min %dx%d, want 960x760 min 560x480", w.opts.Width, w.opts.Height, w.opts.MinWidth, w.opts.MinHeight)
	}
	if w.opts.Title != "New message" {
		t.Errorf("window title = %q, want the composer title", w.opts.Title)
	}
	if h.view.composer != cs || h.view.composerWindow == nil {
		t.Fatal("the view does not hold the composer and its window")
	}
	wt := w.tester()
	if !wt.HasText("New message") || !wt.HasText("Send") || !wt.HasText("Discard") {
		t.Errorf("the window lacks the composer; texts=%q", wt.Texts())
	}
	if !roleOf(wt, ui.RoleButton, "Dock back") || roleOf(wt, ui.RoleButton, "Pop out") {
		t.Error("the window header must offer Dock back and not Pop out")
	}
	if roleOf(wt, ui.RoleGroup, "Message list") || wt.HasText(firstRow) {
		t.Error("the composer window shows the message list")
	}
}

func TestPopOutWindowTitleBarCarriesTheCaptionControlsOnly(t *testing.T) {
	h := newPopoutHarness(t)
	_, w := poppedComposer(t, h)
	wt := w.tester()
	wt.Frame()
	for _, name := range []string{"Minimize", "Maximize", "Close"} {
		if !roleOf(wt, ui.RoleButton, name) {
			t.Errorf("the title bar lacks the %q caption control; buttons=%v", name, buttonNames(wt))
		}
	}
	click(t, wt, "Maximize")
	if !w.maximized.Peek() {
		t.Error("Maximize did not toggle the window")
	}
	// The bar adds no title: the composer's own is the only one.
	count := 0
	for _, s := range wt.Texts() {
		if s == "New message" {
			count++
		}
	}
	if count != 1 {
		t.Errorf("the window title shows %d times, want once", count)
	}
}

var allCaptionButtons = components.CaptionButtons{Minimize: true, Maximize: true, Close: true}

// captionButtonsOf names the caption buttons the pop-out window's title bar
// draws.
func captionButtonsOf(tt *ui.Tester) []string {
	var names []string
	for _, name := range []string{"Minimize", "Maximize", "Close"} {
		if roleOf(tt, ui.RoleButton, name) {
			names = append(names, name)
		}
	}
	return names
}

// requireFollowsDesktopButtons changes the buttons the desktop has under an open
// pop-out window and checks that its title bar draws only those.
func requireFollowsDesktopButtons(t *testing.T, w *fakePopoutWindow) {
	t.Helper()
	wt := w.tester()
	steps := []struct {
		buttons components.CaptionButtons
		want    []string
	}{
		{allCaptionButtons, []string{"Minimize", "Maximize", "Close"}},
		{components.CaptionButtons{}, nil},
		{components.CaptionButtons{Minimize: true, Close: true}, []string{"Minimize", "Close"}},
		{allCaptionButtons, []string{"Minimize", "Maximize", "Close"}},
	}
	for _, step := range steps {
		w.buttons.Set(step.buttons)
		wt.Frame()
		if got := captionButtonsOf(wt); !slices.Equal(got, step.want) {
			t.Fatalf("with %+v the title bar draws %v, want %v", step.buttons, got, step.want)
		}
	}
}

func TestComposerWindowTitleBarFollowsTheDesktopsButtons(t *testing.T) {
	h := newPopoutHarness(t)
	_, w := poppedComposer(t, h)
	requireFollowsDesktopButtons(t, w)
}

func TestReaderWindowTitleBarFollowsTheDesktopsButtons(t *testing.T) {
	h := newPopoutHarness(t)
	requireFollowsDesktopButtons(t, popoutAB(t, h))
}

func buttonNames(tt *ui.Tester) []string {
	var names []string
	for _, info := range tt.AccessAll() {
		if info.Role == ui.RoleButton && !info.Offscreen {
			names = append(names, info.Name)
		}
	}
	return names
}

func TestMainPaneShowsAPlaceholderWhileTheComposerIsPoppedOut(t *testing.T) {
	h := newPopoutHarness(t)
	_, _ = poppedComposer(t, h)
	if !h.tt.HasText(composerPoppedPlaceholder) {
		t.Fatalf("the reading pane lacks the placeholder; texts=%q", h.tt.Texts())
	}
	if roleOf(h.tt, ui.RoleGroup, "Composer") || h.tt.HasText("Send") {
		t.Error("the main window still draws the composer")
	}
	if h.view.inlineComposerOpen() {
		t.Error("inlineComposerOpen is true for a popped-out composer")
	}
}

func TestDockBackReturnsTheComposerWithAllItsState(t *testing.T) {
	h := newPopoutHarness(t, "alias@example.test")
	openInline(t, h)
	cs := fillComposer(t, h)
	h.view.commit(func() { cs.bindDraft(newOpenedDraft(t, h)) })
	h.view.commit(func() { cs.status = composerInvalidDraft })
	h.view.commit(func() { cs.attachErr = "Synthetic attach notice." })
	h.tt.Frame()
	click(t, h.tt, "Pop out")
	w := h.host.only()
	snapshot, texts := *cs, composerTextsOf(cs)
	attachments := append([]SelectedLocalFile(nil), cs.attachments...)

	click(t, w.tester(), "Dock back")
	if !w.closed {
		t.Fatal("Dock back left the window open")
	}
	if h.view.composer != cs {
		t.Fatal("Dock back replaced the composer state")
	}
	if composerTextsOf(cs) != texts || cs.status != snapshot.status ||
		cs.validationErr != snapshot.validationErr || !cs.bound || cs.draft.Version() != snapshot.draft.Version() ||
		cs.richMode != snapshot.richMode || cs.attachErr != snapshot.attachErr {
		t.Errorf("Dock back changed the draft: %+v vs %+v", cs, snapshot)
	}
	if len(cs.attachments) != len(attachments) || cs.attachments[0] != attachments[0] {
		t.Errorf("attachments = %v, want %v", cs.attachments, attachments)
	}
	h.tt.Frame()
	if h.view.composerWindow != nil || !h.view.inlineComposerOpen() {
		t.Fatal("the composer is not inline again")
	}
	if !h.tt.HasText("New message") && !h.tt.HasText("Draft") {
		t.Errorf("the composer is not drawn inline; texts=%q", h.tt.Texts())
	}
	if h.tt.HasText(composerPoppedPlaceholder) {
		t.Error("the placeholder stayed after Dock back")
	}
	if !roleOf(h.tt, ui.RoleButton, "Pop out") {
		t.Error("Pop out is not offered again")
	}
}

func TestDockBackKeepsRichTextAndTheEditorContent(t *testing.T) {
	h := newPopoutHarness(t)
	openInline(t, h)
	cs := switchToRich(t, h.mailTestHarness, h.tt)
	cs.richDoc.SetText(richtext.NewText("Hello world"))
	doc := cs.richDoc
	click(t, h.tt, "Pop out")
	w := h.host.only()
	click(t, w.tester(), "Dock back")
	if h.view.composer != cs || !cs.richMode || cs.richDoc != doc || cs.richDoc.Text().String() != "Hello world" {
		t.Fatal("the rich text document did not survive the round trip")
	}
}

func TestReadingAnotherMessageWhileTheComposerIsPoppedOut(t *testing.T) {
	h := newPopoutHarness(t)
	cs, w := poppedComposer(t, h)
	h.read(t, secondRow, "r2")
	if h.tt.HasText(composerPoppedPlaceholder) {
		t.Error("the placeholder stayed over the message the user opened")
	}
	if !h.tt.HasText("Hello second") {
		t.Errorf("the message did not read in the main window; texts=%q", h.tt.Texts())
	}
	if w.closed || h.view.composer != cs || h.view.composerWindow == nil {
		t.Fatal("reading a message disturbed the popped composer")
	}
	if cs.subject.Peek() != "Synthetic plan" {
		t.Errorf("the draft subject = %q", cs.subject.Peek())
	}
	if wt := w.tester(); !wt.HasText("Send") {
		t.Errorf("the composer window lost its content; texts=%q", wt.Texts())
	}
}

func TestComposeCommandsFocusThePoppedComposerWithoutLosingTheDraft(t *testing.T) {
	h := newPopoutHarness(t)
	cs, w := poppedComposer(t, h)
	before := w.focused
	click(t, h.tt, "New mail")
	if w.focused != before+1 {
		t.Errorf("New mail focused the window %d times, want 1", w.focused-before)
	}
	h.read(t, secondRow, "r2")
	h.view.commit(func() { h.view.openReplyComposer(h.view.mainReader) })
	h.view.commit(func() { h.view.openReplyAllComposer(h.view.mainReader) })
	h.view.commit(func() { h.view.openForwardComposer(h.view.mainReader) })
	if w.focused != before+4 {
		t.Errorf("window focus count = %d, want %d", w.focused, before+4)
	}
	if h.view.composer != cs || cs.subject.Peek() != "Synthetic plan" || cs.mode != composerNewMessage || len(h.host.open()) != 1 {
		t.Fatal("a compose command lost or replaced the popped draft")
	}
}

func TestClosingTheComposerWindowClosesTheComposerWhenIdle(t *testing.T) {
	h := newPopoutHarness(t)
	_, w := poppedComposer(t, h)
	click(t, w.tester(), "Close")
	if !w.closed || h.view.composer != nil || h.view.composerWindow != nil {
		t.Fatalf("closing the idle window left window=%v composer=%v", !w.closed, h.view.composer != nil)
	}
	h.tt.Frame()
	if h.tt.HasText(composerPoppedPlaceholder) || h.tt.HasText("New message") {
		t.Errorf("the main window still shows the composer or its placeholder; texts=%q", h.tt.Texts())
	}
}

func TestClosingTheComposerWindowIsVetoedWhileASendIsInFlight(t *testing.T) {
	h := newPopoutHarness(t)
	gate := make(chan struct{})
	started := make(chan struct{}, 1)
	h.provider.SendFn = func() error {
		started <- struct{}{}
		<-gate
		return nil
	}
	openInline(t, h)
	cs := h.view.composer
	cs.to.Set("bob@example.test")
	cs.subject.Set("Synthetic plan")
	cs.body.Set("Synthetic body")
	click(t, h.tt, "Pop out")
	w := h.host.only()
	wt := w.tester()
	click(t, wt, "Send")
	<-started
	if !cs.inFlight {
		t.Fatal("the send is not in flight")
	}
	if h.view.CanNavigateAway() {
		t.Fatal("CanNavigateAway() = true while the popped composer sends")
	}

	w.userClose()
	if w.closed || h.view.composer != cs || h.view.composerWindow == nil {
		t.Fatal("the caption Close closed the window while a send is in flight")
	}
	if wt.Frame(); roleOf(wt, ui.RoleButton, "Dock back") && h.view.composerWindow == nil {
		t.Fatal("the window lost its composer")
	}

	close(gate)
	waitMailUntil(t, h.tt, func() bool { return h.view.composer == nil || !cs.inFlight }, "the send to finish")
	waitMailUntil(t, wt, func() bool { return h.view.CanNavigateAway() }, "navigation to be allowed again")
}

func TestCanNavigateAwayStaysFalseWhileAPoppedDraftWriteIsInFlight(t *testing.T) {
	h := newPopoutHarness(t)
	gate := make(chan struct{})
	started := make(chan struct{}, 1)
	h.provider.CreateServerDraftFn = func(domainmail.DraftOperationID, domainmail.DraftContent) (domainmail.VersionedServerDraft, error) {
		started <- struct{}{}
		<-gate
		return newOpenedDraft(t, h), nil
	}
	openInline(t, h)
	cs := h.view.composer
	cs.to.Set("bob@example.test")
	cs.subject.Set("Synthetic plan")
	cs.body.Set("Synthetic body")
	click(t, h.tt, "Pop out")
	w := h.host.only()
	click(t, w.tester(), "Save draft")
	<-started
	if h.view.CanNavigateAway() {
		t.Fatal("CanNavigateAway() = true during a popped draft write")
	}
	w.userClose()
	if w.closed {
		t.Error("the window closed during a draft write")
	}
	close(gate)
	waitMailUntil(t, h.tt, func() bool { return h.view.CanNavigateAway() }, "the draft write to finish")
}

func TestComposerDialogsRenderInsideThePopoutWindow(t *testing.T) {
	h := newPopoutHarness(t)
	openInline(t, h)
	cs := h.view.composer
	h.view.commit(func() { cs.bindDraft(newOpenedDraft(t, h)) })
	h.tt.Frame()
	click(t, h.tt, "Pop out")
	w := h.host.only()
	wt := w.tester()
	click(t, wt, "Discard draft")
	if !cs.confirmDiscard {
		t.Fatal("Discard draft did not ask")
	}
	if !roleOf(wt, ui.RoleAlertDialog, "Discard this draft?") && !roleOf(wt, ui.RoleDialog, "Discard this draft?") {
		t.Errorf("the discard confirmation is not in the popped window; texts=%q", wt.Texts())
	}
	h.tt.Frame()
	if roleOf(h.tt, ui.RoleAlertDialog, "Discard this draft?") || roleOf(h.tt, ui.RoleDialog, "Discard this draft?") {
		t.Error("the discard confirmation also opened in the main window")
	}
}

func TestPlainTextSwitchDialogRendersInsideThePopoutWindow(t *testing.T) {
	h := newPopoutHarness(t)
	openInline(t, h)
	cs := switchToRich(t, h.mailTestHarness, h.tt)
	cs.richDoc.SetText(richtext.NewText("Hello world"))
	cs.richDoc.SetSelection(0, 5)
	cs.richDoc.ToggleBold()
	click(t, h.tt, "Pop out")
	w := h.host.only()
	wt := w.tester()
	click(t, wt, "Plain text")
	if !cs.confirmPlain {
		t.Fatalf("leaving Rich text did not ask; texts=%q", wt.Texts())
	}
	if !wt.HasText("Formatting and links will be removed from this message.") {
		t.Errorf("the confirmation is not in the popped window; texts=%q", wt.Texts())
	}
	h.tt.Frame()
	if h.tt.HasText("Formatting and links will be removed from this message.") {
		t.Error("the Plain text confirmation opened in the main window")
	}
}

func TestPopOutFailureKeepsTheComposerInline(t *testing.T) {
	h := newPopoutHarness(t)
	h.host.err = errSyntheticWindow
	cs := openInline(t, h)
	click(t, h.tt, "Pop out")
	if h.view.composer != cs || h.view.composerWindow != nil || !h.view.inlineComposerOpen() {
		t.Fatal("a failed pop-out disturbed the composer")
	}
	if !h.tt.HasText("Could not open a new window.") {
		t.Errorf("the failure is not announced; texts=%q", h.tt.Texts())
	}
}
