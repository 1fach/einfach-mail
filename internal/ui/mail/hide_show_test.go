package mail

import (
	"context"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/egoist/mygo/ui"

	appmail "einfach-mail/internal/application/mail"
	domainaccount "einfach-mail/internal/domain/account"
	domainmail "einfach-mail/internal/domain/mail"
	domainshared "einfach-mail/internal/domain/shared"
	"einfach-mail/internal/ui/components"
)

var _ interface {
	Hide()
	Show(composeTo string)
} = (*View)(nil)

// hideHarness hosts the view as the workspace does: Hide, then nothing in the
// window, and later Show and the view again. Results reach the view through the
// window whether or not the view is built, as the workspace's PostUI does.
type hideHarness struct {
	*mailTestHarness
	tt       *ui.Tester
	host     *fakePopoutHost
	renderer *fakeHTMLRenderer
	shown    *ui.Signal[bool]

	mu      sync.Mutex
	window  *ui.Context
	waiting []func()
}

// post is the view's PostUI. A result that comes before the window waits for it.
func (h *hideHarness) post(fn func()) {
	h.mu.Lock()
	defer h.mu.Unlock()
	if h.window == nil {
		h.waiting = append(h.waiting, fn)
		return
	}
	h.window.Post(fn)
}

func (h *hideHarness) attach() {
	h.mu.Lock()
	defer h.mu.Unlock()
	h.window = ui.Current()
	for _, fn := range h.waiting {
		h.window.Post(fn)
	}
	h.waiting = nil
}

func newHideHarness(t *testing.T, debounce time.Duration) *hideHarness {
	t.Helper()
	return newHideHarnessWith(t, debounce, popoutCapabilities())
}

func newHideHarnessWith(t *testing.T, debounce time.Duration, caps domainaccount.Capabilities) *hideHarness {
	t.Helper()
	h := newMailTestHarness(t, caps)
	first := makeTestMessage(h.inboxRef, "r1", "Alice", "alice@example.test", "Original Topic", "Preview", h.now.Add(-1),
		domainmail.ReadStateRead, domainshared.None[domainmail.FollowUpFlagStatus]())
	h.cache.SeedMessage(first, domainshared.Some(domainmail.NewMessageBody(domainmail.BodyTypeText, "Hello first")))
	second := makeTestMessage(h.inboxRef, "r2", "Bob", "bob@example.test", "Second Topic", "Preview", h.now.Add(-2),
		domainmail.ReadStateRead, domainshared.None[domainmail.FollowUpFlagStatus]())
	h.cache.SeedMessage(second, domainshared.Some(domainmail.NewMessageBody(domainmail.BodyTypeText, "Hello second")))

	hh := &hideHarness{
		mailTestHarness: h,
		host:            &fakePopoutHost{t: t},
		renderer:        &fakeHTMLRenderer{},
		shown:           ui.NewSignal(true),
	}
	h.view.Close()
	clock := components.ClockAt(time.UTC, h.now)
	h.view = NewView(Options{
		Account:         h.account,
		Workflow:        h.workflow,
		Clock:           &clock,
		SkipInitialLoad: true,
		SearchDebounce:  debounce,
		PopoutHost:      hh.host,
		PostUI:          hh.post,
	})
	h.view.mainReader.renderer = hh.renderer
	hh.tt = newTester(t, func() {
		hh.attach()
		ui.Show(hh.shown.Get, h.renderShell)
	}, 1280, 900)
	t.Cleanup(h.view.Close)
	h.waitSynced(t, hh.tt)
	waitMailUntil(t, hh.tt, func() bool { return h.view.signatureLoaded }, "signature loaded")
	return hh
}

func (h *hideHarness) hide() {
	h.view.Hide()
	h.shown.Set(false)
	h.tt.Frame()
}

func (h *hideHarness) show() {
	h.view.Show("")
	h.shown.Set(true)
	h.tt.Frame()
}

func (h *hideHarness) syncs() int { return h.provider.Count("ListFolders") }

func (h *hideHarness) read(t *testing.T, row, id string) {
	t.Helper()
	if err := h.tt.Click(row); err != nil {
		t.Fatalf("select %s: %v", row, err)
	}
	waitMailUntil(t, h.tt, func() bool {
		return h.view.mainReader.detail.kind == detailOpened && h.view.mainReader.detail.messageID.Value() == "message-"+id
	}, "message "+id+" opened")
}

func TestHidingDropsTheWebViewAndDrawsNothing(t *testing.T) {
	h := newHideHarness(t, 0)
	h.read(t, firstRow, "r1")
	h.view.commit(func() {
		main := h.view.mainReader
		main.detail.htmlState = htmlViewLoaded
		main.detail.richHTML = &appmail.SanitizedRichHTML{}
	})
	clears := h.renderer.clearCount()

	h.hide()

	if h.renderer.clearCount() == clears || h.view.mainReader.detail.htmlState != htmlViewText || h.view.mainReader.detail.richHTML != nil {
		t.Errorf("the web view stays: clears %d, state %v", h.renderer.clearCount(), h.view.mainReader.detail.htmlState)
	}
	if len(h.view.windows) != 0 {
		t.Errorf("%d windows are attached to a hidden view", len(h.view.windows))
	}
	for range 10 {
		h.tt.Frame()
	}
	if h.tt.FrameRequested() || h.tt.Timers() != 0 {
		t.Error("a hidden view asks for frames or runs a timer")
	}
	syncs := h.syncs()

	h.show()
	waitMailUntil(t, h.tt, func() bool { return h.syncs() == syncs+1 && !h.view.syncTaskActive }, "the one sync of the return")
	if h.view.mainReader.detail.messageID.Value() != "message-r1" || h.view.selectedFolder == nil || h.view.selectedFolder.FolderID() != h.inboxRef.FolderID() {
		t.Errorf("the folder or message is not as it was: %v %q", h.view.selectedFolder, h.view.mainReader.detail.messageID.Value())
	}
	if h.view.mainReader.detail.htmlState != htmlViewText {
		t.Error("the message does not come back as text")
	}
}

type stubWindow struct{ closed int }

func (w *stubWindow) Focus() {}
func (w *stubWindow) Close() { w.closed++ }

func TestHidingClosesTheDockedAttachmentViewerAndLeavesItsWindowOpen(t *testing.T) {
	h := newHideHarness(t, 0)
	h.read(t, firstRow, "r1")
	viewer := &h.view.mainReader.viewer
	h.view.commit(func() { viewer.phase = viewerLoading })
	h.hide()
	if viewer.phase != viewerClosed {
		t.Error("the docked viewer is still open")
	}
	h.show()
	waitMailUntil(t, h.tt, func() bool {
		return !h.view.syncTaskActive && h.view.mainReader.detail.kind == detailOpened
	}, "the sync of the return and the message it opens again")

	win := &stubWindow{}
	h.view.commit(func() { viewer.phase, viewer.window = viewerLoading, win })
	h.hide()
	if win.closed != 0 || viewer.phase != viewerLoading {
		t.Errorf("the viewer in its own window was closed: window closes %d, phase %v", win.closed, viewer.phase)
	}
	h.view.commit(func() { viewer.window = nil })
}

func TestASearchThatWaitedOnItsPauseRunsOnShowAndNotWhileHidden(t *testing.T) {
	// The pause is an hour, so that no clock but the harness's moves the test.
	h := newHideHarness(t, time.Hour)
	if err := h.tt.Click(searchField); err != nil {
		t.Fatalf("focus the search field: %v", err)
	}
	h.tt.Type("Original")
	h.tt.Frame()
	if h.view.search.timer == nil || h.view.search.active {
		t.Fatal("the search is not waiting on its pause")
	}

	h.hide()
	if h.view.search.timer != nil || !h.view.search.paused || h.view.search.active {
		t.Fatalf("the pause still runs while hidden: timer %v, paused %v, active %v",
			h.view.search.timer != nil, h.view.search.paused, h.view.search.active)
	}

	h.show()
	waitMailUntil(t, h.tt, func() bool { return h.view.search.shown && h.view.search.phase != searchRunningLocal }, "the search to run")
	if h.view.search.paused || h.view.search.timer != nil {
		t.Error("the pause is still held")
	}
}

// holdOpening makes the next fetch of a message body wait for the returned
// function, and counts the syncs started after it.
func (h *hideHarness) holdOpening(t *testing.T) (release func()) {
	t.Helper()
	none := domainshared.None[domainmail.FollowUpFlagStatus]()
	h.cache.SeedMessage(makeTestMessage(h.inboxRef, "r3", "Third", "third@example.test", "Third Topic", "Preview", h.now.Add(-3),
		domainmail.ReadStateRead, none), domainshared.None[domainmail.MessageBody]())
	h.view.commit(h.view.Refresh)
	waitMailUntil(t, h.tt, func() bool { return h.tt.HasText("Third <third@example.test>. Third Topic") && !h.view.syncTaskActive }, "the new row")

	gate := make(chan struct{})
	var calls atomic.Int32
	h.provider.ContentBodyFn = func(ctx context.Context) (domainmail.MessageBody, error) {
		if calls.Add(1) == 1 {
			select {
			case <-gate:
			case <-ctx.Done():
			}
		}
		return domainmail.NewMessageBody(domainmail.BodyTypeText, "Body of the third"), nil
	}
	if err := h.tt.Click("Third <third@example.test>. Third Topic"); err != nil {
		t.Fatal(err)
	}
	waitMailUntil(t, h.tt, func() bool { return calls.Load() == 1 }, "the open to start")
	return func() { close(gate) }
}

func TestTheSyncOfAReturnWaitsForAMessageThatIsStillOpening(t *testing.T) {
	h := newHideHarness(t, 0)
	release := h.holdOpening(t)
	syncs := h.syncs()

	h.hide()
	h.show()
	for range 20 {
		h.tt.Frame()
		time.Sleep(time.Millisecond)
	}
	if h.syncs() != syncs || h.view.syncStatus == syncFailed {
		t.Fatalf("a sync started under the open message: %d, status %v", h.syncs()-syncs, h.view.syncStatus)
	}

	release()
	waitMailUntil(t, h.tt, func() bool {
		return h.view.mainReader.detail.kind == detailOpened && h.syncs() == syncs+1 && !h.view.syncTaskActive
	}, "the message to open and the sync to follow")
	if h.view.syncStatus != syncUpToDate || h.view.mainReader.detail.messageID.Value() != "message-r3" || !h.tt.HasText("Body of the third") {
		t.Errorf("status %v, message %q", h.view.syncStatus, h.view.mainReader.detail.messageID.Value())
	}
}

func TestAnOpenThatEndsWhileMailIsHiddenAgainStartsNoSync(t *testing.T) {
	h := newHideHarness(t, 0)
	release := h.holdOpening(t)
	syncs := h.syncs()

	h.hide()
	h.show()
	h.hide()
	release()
	waitMailUntil(t, h.tt, func() bool { return h.view.mainReader.detail.kind == detailOpened }, "the message to open")
	for range 20 {
		h.tt.Frame()
		time.Sleep(time.Millisecond)
	}
	if h.syncs() != syncs || h.view.syncDue {
		t.Errorf("a hidden view started %d syncs, due %v", h.syncs()-syncs, h.view.syncDue)
	}
	h.show()
	waitMailUntil(t, h.tt, func() bool { return h.syncs() == syncs+1 && !h.view.syncTaskActive }, "the sync of the return")
}

func TestEverySwitchLeavesTheSameWindowsAndNoResultWaiting(t *testing.T) {
	h := newHideHarness(t, 0)
	h.read(t, firstRow, "r1")
	var windows []int
	for range 25 {
		h.hide()
		h.show()
		waitMailUntil(t, h.tt, func() bool { return !h.view.syncTaskActive }, "the sync of the return")
		h.tt.Frame()
		windows = append(windows, len(h.view.windows))
	}
	if windows[len(windows)-1] != windows[0] || windows[0] == 0 {
		t.Errorf("attached windows per return: %v", windows)
	}
	h.view.mu.Lock()
	waiting := len(h.view.results)
	h.view.mu.Unlock()
	if waiting != 0 {
		t.Errorf("%d results wait", waiting)
	}
}

func TestASendStartedInTheWindowFinishesWhileMailIsHidden(t *testing.T) {
	h := newHideHarness(t, 0)
	gate := make(chan struct{})
	started := make(chan struct{}, 1)
	h.provider.SendFn = func() error {
		started <- struct{}{}
		<-gate
		return nil
	}
	openComposer(t, h.mailTestHarness, h.tt, "New mail", composerNewMessage)
	cs := h.view.composer
	cs.to.Set("bob@example.test")
	cs.subject.Set("Synthetic plan")
	cs.setBodyText("Synthetic body")
	click(t, h.tt, "Pop out")
	win := h.host.only()
	wt := win.tester()
	h.hide()

	click(t, wt, "Send")
	<-started
	if h.view.CanNavigateAway() {
		t.Fatal("a send is in flight and the view says it can be left")
	}
	syncs := h.syncs()
	h.show()
	if h.syncs() != syncs {
		t.Error("the return started a sync under a send")
	}
	close(gate)
	waitMailUntil(t, h.tt, func() bool {
		wt.Frame()
		return h.view.CanNavigateAway() && wt.HasText("Message sent.")
	}, "the send to be reported")
	// The return that came during the send owed a sync, which starts once, as
	// the send ends.
	waitMailUntil(t, h.tt, func() bool { return h.syncs() == syncs+1 && !h.view.syncTaskActive }, "the one sync the return owes")
	if h.view.syncDue {
		t.Error("the sync is still owed")
	}
}

func TestAFormBuiltAgainAfterAReturnLeavesTheFocusToTheForm(t *testing.T) {
	h := newHideHarness(t, 0)
	openComposer(t, h.mailTestHarness, h.tt, "New mail", composerNewMessage)
	click(t, h.tt, "Message")
	if !h.tt.Focused("Message") {
		t.Fatal("the message did not take the click")
	}
	h.hide()
	h.show()
	waitMailUntil(t, h.tt, func() bool { return h.tt.Focused("Message") }, "the focus to go back")
	for range 3 {
		h.tt.Frame()
	}
	if h.view.composer.refocus != fieldNone {
		t.Fatal("the request to take the focus back outlives the form it served")
	}

	// A window builds the form again: its first field takes the keyboard, not
	// the one the return named.
	click(t, h.tt, "Pop out")
	ct := h.host.only().tester()
	ct.Frame()
	if !ct.Focused("To") || ct.Focused("Message") {
		t.Errorf("the form built again keeps the earlier request: To %v, Message %v", ct.Focused("To"), ct.Focused("Message"))
	}
}

func TestAViewerWindowOfTheMainPaneDoesNotDockIntoAHiddenPane(t *testing.T) {
	h := newHideHarness(t, 0)
	h.read(t, firstRow, "r1")
	win := &stubWindow{}
	viewer := &h.view.mainReader.viewer
	h.view.commit(func() { viewer.phase, viewer.window = viewerLoading, win })

	h.hide()
	h.view.dockViewer(h.view.mainReader)()
	if win.closed != 0 || viewer.window == nil || !h.view.dockHidden(h.view.mainReader) {
		t.Fatalf("the viewer docked into the hidden pane: closes %d", win.closed)
	}

	h.show()
	h.view.dockViewer(h.view.mainReader)()
	if win.closed != 1 {
		t.Errorf("the viewer does not dock once Mail shows: closes %d", win.closed)
	}
}
