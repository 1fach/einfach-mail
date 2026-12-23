package mail

import (
	"errors"
	"testing"

	"github.com/egoist/mygo/ui"

	appmail "einfach-mail/internal/application/mail"
	domainmail "einfach-mail/internal/domain/mail"
	domainshared "einfach-mail/internal/domain/shared"
)

// poppedReader reads the first message in the main window and moves it into its
// window.
func poppedReader(t *testing.T, h *popoutHarness) *fakePopoutWindow {
	t.Helper()
	h.read(t, firstRow, "r1")
	click(t, h.tt, "Pop out")
	return h.host.only()
}

func TestReaderStripOffersPopOutOnlyForAnOpenedMessageWithAHost(t *testing.T) {
	h := newPopoutHarness(t)
	if roleOf(h.tt, ui.RoleButton, "Pop out") {
		t.Fatal("Pop out shows with no message open")
	}
	h.read(t, firstRow, "r1")
	pop, ok := h.tt.AccessByRole(ui.RoleButton, "Pop out")
	if !ok {
		t.Fatalf("an opened message offers no Pop out; buttons=%v", buttonNames(h.tt))
	}
	more, ok := h.tt.AccessByRole(ui.RoleButton, "Move to…")
	if !ok || pop.Bounds.X <= more.Bounds.X {
		t.Errorf("Pop out at %v is not after the Move command at %v", pop.Bounds, more.Bounds)
	}
	h.view.commit(func() { h.view.opts.PopoutHost = nil })
	h.tt.Frame()
	if roleOf(h.tt, ui.RoleButton, "Pop out") {
		t.Error("Pop out shows without a window host")
	}
}

func TestPopOutReaderOpensA960x760WindowWithItsOwnRenderer(t *testing.T) {
	h := newPopoutHarness(t)
	w := poppedReader(t, h)
	if w.opts.Width != 960 || w.opts.Height != 760 || w.opts.MinWidth != 560 || w.opts.MinHeight != 480 {
		t.Errorf("window = %dx%d min %dx%d", w.opts.Width, w.opts.Height, w.opts.MinWidth, w.opts.MinHeight)
	}
	if w.opts.Title != "Original Topic" {
		t.Errorf("window title = %q, want the subject", w.opts.Title)
	}
	if w.renderer == nil || HTMLRenderer(w.renderer) == HTMLRenderer(h.renderer) {
		t.Fatal("the reader window has no renderer of its own")
	}
	wt := w.tester()
	for _, want := range []string{"Original Topic", "Hello first"} {
		if !wt.HasText(want) {
			t.Errorf("the reader window lacks %q; texts=%q", want, wt.Texts())
		}
	}
	for _, name := range []string{"Dock back", "Minimize", "Maximize", "Close", "Archive", "Reply"} {
		if !roleOf(wt, ui.RoleButton, name) {
			t.Errorf("the reader window lacks %q; buttons=%v", name, buttonNames(wt))
		}
	}
	if roleOf(wt, ui.RoleButton, "Pop out") {
		t.Error("the reader window offers Pop out")
	}
	if wt.HasText(firstRow) || wt.HasText(secondRow) {
		t.Error("the reader window shows the list or the sidebar")
	}
}

func TestMainPaneShowsAPlaceholderForTheMessageInItsOwnWindow(t *testing.T) {
	h := newPopoutHarness(t)
	_ = poppedReader(t, h)
	if !h.tt.HasText(readerPoppedPlaceholder) {
		t.Fatalf("the reading pane lacks the placeholder; texts=%q", h.tt.Texts())
	}
	if h.tt.HasText("Hello first") {
		t.Error("the main window still draws the popped message")
	}
	if roleOf(h.tt, ui.RoleButton, "Pop out") || roleOf(h.tt, ui.RoleButton, "Reply") {
		t.Error("the placeholder shows the reader's actions")
	}
}

func TestReadingAnotherMessageWhileOneIsPoppedOut(t *testing.T) {
	h := newPopoutHarness(t)
	w := poppedReader(t, h)
	h.read(t, secondRow, "r2")
	if h.tt.HasText(readerPoppedPlaceholder) {
		t.Error("the placeholder stayed over another message")
	}
	if !h.tt.HasText("Hello second") {
		t.Errorf("the main window did not read the second message; texts=%q", h.tt.Texts())
	}
	if w.closed || h.view.popped == nil {
		t.Fatal("reading another message closed the popped reader")
	}
	if !w.tester().HasText("Hello first") {
		t.Error("the window lost its message")
	}
	// Selecting the popped message again shows its placeholder.
	h.read(t, firstRow, "r1")
	if !h.tt.HasText(readerPoppedPlaceholder) {
		t.Errorf("the popped message lacks its placeholder after reselecting; texts=%q", h.tt.Texts())
	}
}

func TestDockBackClosesTheReaderWindowAndDestroysItsRenderer(t *testing.T) {
	h := newPopoutHarness(t)
	w := poppedReader(t, h)
	click(t, w.tester(), "Dock back")
	if !w.closed || !w.renderer.destroyed() {
		t.Fatalf("Dock back left closed=%v destroyed=%v", w.closed, w.renderer.destroyed())
	}
	if h.view.popped != nil {
		t.Fatal("the view still holds the popped reader")
	}
	h.tt.Frame()
	if h.tt.HasText(readerPoppedPlaceholder) || !h.tt.HasText("Hello first") {
		t.Errorf("the message did not return to the reading pane; texts=%q", h.tt.Texts())
	}
	if !roleOf(h.tt, ui.RoleButton, "Pop out") {
		t.Error("Pop out is not offered again")
	}
}

func TestDockBackRestoresTheMessageWhenTheMainPaneMovedOn(t *testing.T) {
	h := newPopoutHarness(t)
	w := poppedReader(t, h)
	h.read(t, secondRow, "r2")
	click(t, w.tester(), "Dock back")
	if !w.closed || h.view.popped != nil {
		t.Fatal("Dock back left the window open")
	}
	h.tt.Frame()
	if !h.tt.HasText("Hello first") {
		t.Errorf("the docked message is not in the reading pane; texts=%q", h.tt.Texts())
	}
}

func TestPoppingOutASecondMessageClosesTheFirstAndItsRenderer(t *testing.T) {
	h := newPopoutHarness(t)
	first := poppedReader(t, h)
	h.read(t, secondRow, "r2")
	click(t, h.tt, "Pop out")
	if !first.closed || !first.renderer.destroyed() {
		t.Fatalf("the first reader window stayed: closed=%v destroyed=%v", first.closed, first.renderer.destroyed())
	}
	second := h.host.only()
	if second == first || second.opts.Title != "Second Topic" || second.renderer.destroyed() {
		t.Fatalf("the second window is wrong: title=%q", second.opts.Title)
	}
	if h.view.popped == nil || h.view.popped.window != PopoutWindow(second) {
		t.Fatal("the view does not track the second window")
	}
	if len(h.host.windows) != 2 {
		t.Errorf("%d windows were opened, want 2", len(h.host.windows))
	}
}

func TestClosingTheReaderWindowFromTheCaptionClearsThePlaceholder(t *testing.T) {
	h := newPopoutHarness(t)
	w := poppedReader(t, h)
	click(t, w.tester(), "Close")
	if !w.closed || !w.renderer.destroyed() || h.view.popped != nil {
		t.Fatalf("caption Close left closed=%v destroyed=%v popped=%v", w.closed, w.renderer.destroyed(), h.view.popped != nil)
	}
	h.tt.Frame()
	if h.tt.HasText(readerPoppedPlaceholder) {
		t.Error("the placeholder stayed after the window closed")
	}
	if !roleOf(h.tt, ui.RoleButton, "Pop out") {
		t.Error("the message cannot pop out again")
	}
}

func TestPopOutReaderFailureKeepsTheMessageInTheReadingPane(t *testing.T) {
	h := newPopoutHarness(t)
	h.read(t, firstRow, "r1")
	h.host.err = errSyntheticWindow
	click(t, h.tt, "Pop out")
	if h.view.popped != nil || h.tt.HasText(readerPoppedPlaceholder) || !h.tt.HasText("Hello first") {
		t.Fatalf("a failed pop-out disturbed the reading pane; texts=%q", h.tt.Texts())
	}
	if !h.tt.HasText("Could not open a new window.") {
		t.Errorf("the failure is not announced; texts=%q", h.tt.Texts())
	}
}

func TestPoppedReaderLoadsHTMLInItsOwnRenderer(t *testing.T) {
	h := newPopoutHarness(t)
	msg := makeTestMessage(h.inboxRef, "r3", "Carol", "carol@example.test", "Html Topic", "Preview", h.now,
		domainmail.ReadStateRead, domainshared.None[domainmail.FollowUpFlagStatus]())
	h.cache.SeedMessage(msg, domainshared.Some(domainmail.NewMessageBody(domainmail.BodyTypeHTML, htmlViewTestBody)))
	h.refreshAndWait(t, h.tt)
	h.read(t, "Carol <carol@example.test>. Html Topic", "r3")
	waitMailUntil(t, h.tt, func() bool { return h.tt.HasText(textOnlyBlockedNotice) }, "the text-first HTML body")
	click(t, h.tt, "Pop out")
	w := h.host.only()
	wt := w.tester()
	click(t, wt, "Load HTML")
	waitMailUntil(t, h.tt, func() bool {
		docs, _ := w.renderer.loads()
		return len(docs) == 1
	}, "the window's renderer to load")
	wt.Frame()
	if docs, _ := h.renderer.loads(); len(docs) != 0 {
		t.Errorf("the main renderer loaded %d documents for the popped message", len(docs))
	}
	if !roleOf(wt, ui.RoleButton, "Show text") {
		t.Errorf("the window did not switch to the HTML view; buttons=%v", buttonNames(wt))
	}
	h.tt.Frame()
	if h.view.detail.htmlState != htmlViewText {
		t.Error("loading HTML in the window switched the main pane's view")
	}
}

func TestMainAndPoppedReadersKeepTheirOwnLinkMenus(t *testing.T) {
	h := newPopoutHarness(t)
	w := poppedReader(t, h)
	_ = w
	if &h.view.popped.linksOpen == &h.view.readerSurface.linksOpen ||
		&h.view.popped.previewedLinks == &h.view.readerSurface.previewedLinks ||
		&h.view.popped.confirmOpenAttach == &h.view.readerSurface.confirmOpenAttach {
		t.Fatal("the reading pane shares the popped reader's link and attachment state")
	}
	h.view.popped.linksOpen.Set(true)
	if h.view.linksOpen.Peek() {
		t.Fatal("opening the reader window's link menu opened the reading pane's")
	}
}

func TestMarkAllAsReadIsNotOfferedInTheReaderWindow(t *testing.T) {
	h := newPopoutHarness(t)
	w := poppedReader(t, h)
	wt := w.tester()
	click(t, wt, "More")
	if wt.HasText("Mark all as read") {
		t.Errorf("the reader window offers a folder action; texts=%q", wt.Texts())
	}
}

// removal is how a message leaves its folder in the harness: archive, move,
// junk or delete from the reader window.
func TestAConfirmedRemovalClosesThePoppedReader(t *testing.T) {
	for _, action := range []string{"Archive", "Mark as junk", "Delete"} {
		t.Run(action, func(t *testing.T) {
			h := newPopoutHarness(t)
			w := poppedReader(t, h)
			wt := w.tester()
			clickCommandBarAction(t, wt, action)
			waitMailUntil(t, h.tt, func() bool { return w.closed }, "the reader window to close")
			if !w.renderer.destroyed() || h.view.popped != nil {
				t.Errorf("%s left the renderer destroyed=%v popped=%v", action, w.renderer.destroyed(), h.view.popped != nil)
			}
			h.tt.Frame()
			if h.tt.HasText(readerPoppedPlaceholder) {
				t.Errorf("%s left the placeholder", action)
			}
		})
	}
}

func TestMovingTheMessageFromTheReaderWindowClosesIt(t *testing.T) {
	h := newPopoutHarness(t)
	w := poppedReader(t, h)
	wt := w.tester()
	clickCommandBarAction(t, wt, "Move to…")
	if !h.view.messagePicker.open {
		t.Fatalf("Move did not open the folder picker; texts=%q", wt.Texts())
	}
	if !wt.HasText("Move message to") {
		t.Errorf("the folder picker is not in the reader window; texts=%q", wt.Texts())
	}
	h.tt.Frame()
	if h.tt.HasText("Move message to") {
		t.Error("the folder picker also opened in the main window")
	}
	for _, info := range wt.AccessAll() {
		if info.Name == "Archive" && info.Role != ui.RoleButton && !info.Offscreen && info.Bounds.W > 0 {
			wt.ClickAt(ui.Point{X: info.Bounds.X + info.Bounds.W/2, Y: info.Bounds.Y + info.Bounds.H/2})
			break
		}
	}
	wt.Frame()
	click(t, wt, "Move")
	waitMailUntil(t, h.tt, func() bool { return w.closed }, "the reader window to close once the move is confirmed")
	if h.view.popped != nil || !w.renderer.destroyed() {
		t.Error("a confirmed move left the popped reader behind")
	}
}

func TestAnUnknownRemovalOutcomeKeepsTheReaderWindowAndTheBanner(t *testing.T) {
	h := newPopoutHarness(t)
	h.provider.MoveFn = func(domainshared.MessageID) (domainshared.MessageID, error) {
		return domainshared.MessageID{}, appmail.ErrMoveOutcomeUnknown
	}
	w := poppedReader(t, h)
	wt := w.tester()
	clickCommandBarAction(t, wt, "Archive")
	const banner = "The message may have moved. Sync mail before trying again."
	waitMailUntil(t, h.tt, func() bool { return !h.view.messageUpdateActive && h.view.wellKnownFeedback.kind != writePending }, "the update to settle")
	wt.Frame()
	wt.Frame()
	if !wt.HasText(banner) {
		t.Errorf("the reader window lacks the recovery banner; texts=%q", wt.Texts())
	}
	if w.closed || h.view.popped == nil {
		t.Fatal("an unknown outcome closed the reader window")
	}
	h.tt.Frame()
	if !h.tt.HasText(banner) {
		t.Errorf("the main window lacks the recovery banner; texts=%q", h.tt.Texts())
	}
}

func TestADefiniteRemovalFailureKeepsTheReaderWindowOpen(t *testing.T) {
	h := newPopoutHarness(t)
	h.provider.MoveFn = func(domainshared.MessageID) (domainshared.MessageID, error) {
		return domainshared.MessageID{}, errors.New("synthetic rejection")
	}
	w := poppedReader(t, h)
	clickCommandBarAction(t, w.tester(), "Archive")
	waitMailUntil(t, h.tt, func() bool { return !h.view.messageUpdateActive }, "the update to settle")
	if w.closed || h.view.popped == nil {
		t.Fatal("a rejected move closed the reader window")
	}
}

func TestPermanentDeleteConfirmationRendersInsideTheReaderWindow(t *testing.T) {
	h := newPopoutHarness(t)
	h.seedAndOpen(t, h.tt, h.deletedRef, "Deleted Items", "d1")
	click(t, h.tt, "Pop out")
	w := h.host.only()
	wt := w.tester()
	clickCommandBarAction(t, wt, "Delete permanently")
	if !h.view.permanentDelete.confirmOpen {
		t.Fatal("the permanent delete confirmation did not open")
	}
	if !wt.HasText("Delete this message permanently?") && !roleOf(wt, ui.RoleAlertDialog, "Delete this message permanently?") {
		t.Errorf("the confirmation is not in the reader window; texts=%q", wt.Texts())
	}
	h.tt.Frame()
	if h.tt.HasText("Delete this message permanently?") {
		t.Error("the confirmation also opened in the main window")
	}
}

func TestCanNavigateAwayIsFalseWhileTheReaderWindowSavesAnAttachment(t *testing.T) {
	h := newPopoutHarness(t)
	_ = poppedReader(t, h)
	if !h.view.CanNavigateAway() {
		t.Fatal("CanNavigateAway() = false with nothing in flight")
	}
	h.view.commit(func() { h.view.popped.detail.attachSaveActive = true })
	if h.view.CanNavigateAway() {
		t.Error("CanNavigateAway() = true while the reader window saves an attachment")
	}
	h.view.commit(func() { h.view.popped.detail.attachSaveActive = false })
}

func TestViewCloseDestroysEveryPopoutWindowAndRenderer(t *testing.T) {
	h := newPopoutHarness(t)
	reader := poppedReader(t, h)
	h.read(t, secondRow, "r2")
	click(t, h.tt, "New mail")
	click(t, h.tt, "Pop out")
	if len(h.host.open()) != 2 {
		t.Fatalf("%d windows are open, want the composer and the reader", len(h.host.open()))
	}
	var composer *fakePopoutWindow
	for _, w := range h.host.open() {
		if w != reader {
			composer = w
		}
	}
	h.view.Close()
	if len(h.host.open()) != 0 {
		t.Fatalf("%d windows survived View.Close", len(h.host.open()))
	}
	if !reader.renderer.destroyed() || !composer.renderer.destroyed() {
		t.Error("View.Close left a window renderer alive")
	}
	if h.view.popped != nil || h.view.composerWindow != nil {
		t.Error("the view still tracks a closed window")
	}
}

func TestCanNavigateAwayIsFalseWhileAMessageUpdateFromTheReaderWindowIsInFlight(t *testing.T) {
	h := newPopoutHarness(t)
	gate := make(chan struct{})
	started := make(chan struct{}, 1)
	h.provider.SetReadStateFn = func(domainmail.ReadState) (domainmail.ReadState, error) {
		started <- struct{}{}
		<-gate
		return domainmail.ReadStateUnread, nil
	}
	w := poppedReader(t, h)
	clickCommandBarAction(t, w.tester(), "Mark as unread")
	<-started
	if h.view.CanNavigateAway() {
		t.Error("CanNavigateAway() = true during an update started from the reader window")
	}
	close(gate)
	waitMailUntil(t, h.tt, func() bool { return h.view.CanNavigateAway() }, "the update to finish")
}
