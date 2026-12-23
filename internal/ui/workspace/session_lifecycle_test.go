package workspace

import (
	"fmt"
	"slices"
	"testing"
	"time"

	"github.com/egoist/mygo/ui"

	appaccount "einfach-mail/internal/application/account"
	uiaccount "einfach-mail/internal/ui/account"
	uisettings "einfach-mail/internal/ui/settings"
)

// numberedPane is a Mail pane that shows which one of several it is and counts
// how often it was closed.
type numberedPane struct {
	*testFeaturePane
	closes int
}

func (p *numberedPane) Close() { p.closes++ }

func TestANewSessionShowsItsOwnPaneAndClosesTheOldOneOnce(t *testing.T) {
	w, _, caches, _ := newLeaseWorkspace(t)
	var panes []*numberedPane
	w.mailFactory = func(args FeatureViewArgs) FeaturePane {
		number := len(panes) + 1
		pane := &numberedPane{testFeaturePane: &testFeaturePane{name: "Mail", args: args, extra: func() {
			ui.Text(fmt.Sprintf("Pane number %d", number))
		}}}
		panes = append(panes, pane)
		return pane
	}
	tt := newTester(t, w.Build, 1280, 800)
	closeSettingsToMail(t, tt)
	waitWorkspaceUntil(t, tt, func() bool { return tt.HasExactText("Pane number 1") }, "first Mail pane")
	first := w.Session()

	tt.Key(ui.Cmd, ui.KeyComma)
	w.Account().StartRestore()
	waitWorkspaceUntil(t, tt, func() bool { return w.Session() != nil && w.Session() != first }, "session of the restored account")
	if tt.HasExactText("Pane number 1") {
		t.Fatal("the pane of the released session still shows")
	}
	closeSettingsToMail(t, tt)
	waitWorkspaceUntil(t, tt, func() bool { return tt.HasExactText("Pane number 2") }, "second Mail pane")

	if tt.HasExactText("Pane number 1") || len(panes) != 2 || panes[0].closes != 1 || panes[1].closes != 0 {
		t.Fatalf("%d panes were built, the first closed %d times; texts %q", len(panes), panes[0].closes, tt.Texts())
	}
	if panes[1].args.Session != w.Session() {
		t.Fatal("the new pane does not hold the new session")
	}
	if got := caches.closeCalls(); !slices.Equal(got, []int{1, 0}) {
		t.Fatalf("close calls per handle = %v, want [1 0]", got)
	}
}

// newGatedWorkspace shows a workspace whose launch session opens only once the
// returned gate is closed.
func newGatedWorkspace(t *testing.T) (*Workspace, *ui.Tester, *countingSessionOpener, *leaseCacheFactory) {
	t.Helper()
	w, sessions, caches, _ := newLeaseWorkspace(t)
	opener := &countingSessionOpener{
		factory:     sessions,
		openStarted: make(chan struct{}, 1),
		openGate:    make(chan struct{}),
	}
	w.sessionFactory = opener
	tt := newTester(t, w.Build, 1280, 800)
	<-opener.openStarted
	return w, tt, opener, caches
}

// eventually waits for cond without running the window, whose posted results
// then keep waiting.
func eventually(t *testing.T, cond func() bool, desc string) {
	t.Helper()
	for deadline := time.Now().Add(2 * time.Second); !cond(); time.Sleep(time.Millisecond) {
		if time.Now().After(deadline) {
			t.Fatalf("timed out waiting for %s", desc)
		}
	}
}

func (w *Workspace) waitingResults() int {
	w.mu.Lock()
	defer w.mu.Unlock()
	return len(w.results)
}

func TestClosingTheWorkspaceClosesASessionThatWasStillOpening(t *testing.T) {
	requireDiscarded := func(t *testing.T, w *Workspace, tt *ui.Tester, caches *leaseCacheFactory) {
		t.Helper()
		eventually(t, func() bool { return slices.Equal(caches.closeCalls(), []int{1}) }, "the late session to close")
		for range 3 {
			tt.Frame()
		}
		if got := caches.closeCalls(); w.Session() != nil || !slices.Equal(got, []int{1}) {
			t.Fatalf("session kept = %v, close calls per handle = %v, want none and [1]", w.Session() != nil, got)
		}
	}

	t.Run("its result waits for the window", func(t *testing.T) {
		w, tt, opener, caches := newGatedWorkspace(t)
		close(opener.openGate)
		eventually(t, func() bool { return w.waitingResults() == 1 }, "the open result")
		w.Close()
		requireDiscarded(t, w, tt, caches)
	})

	t.Run("it opens after the close", func(t *testing.T) {
		w, tt, opener, caches := newGatedWorkspace(t)
		w.Close()
		close(opener.openGate)
		requireDiscarded(t, w, tt, caches)
	})
}

func TestAClosedWorkspaceOpensNoSession(t *testing.T) {
	w, tt, opener, _ := newGatedWorkspace(t)
	close(opener.openGate)
	waitLaunchSession(t, tt)
	w.Close()
	w.NavigateTo(DestinationMail)
	tt.Frame()
	if calls := opener.openCalls.Load(); calls != 1 || w.activePane != nil || w.Session() != nil {
		t.Fatalf("OpenSession calls = %d, pane = %v, session = %v; want only the launch one, closed", calls, w.activePane, w.Session())
	}
}

// The restore at launch can finish before the window exists.
func TestARestoreThatFinishesBeforeTheWindowIsShownInIt(t *testing.T) {
	_, sessions, caches, provider := newLeaseWorkspace(t)
	w := NewWorkspace(Options{
		Workflow:       appaccount.NewAccountWorkflow(provider),
		SessionFactory: sessions,
		SettingsStore:  uisettings.NewMemoryStore(uisettings.AppearanceSettings{}),
	})
	eventually(t, func() bool { return w.waitingResults() == 1 }, "the restore result")
	if kind := w.Account().Status().Kind; kind != uiaccount.StatusRestoring {
		t.Fatalf("status = %v before a window runs the result, want restoring", kind)
	}
	tt := newTester(t, w.Build, 1280, 800)
	waitWorkspaceUntil(t, tt, func() bool { return w.Session() != nil }, "session of the restored account")
	if got := caches.closeCalls(); w.Account().Status().Kind != uiaccount.StatusConnected || !slices.Equal(got, []int{0}) {
		t.Fatalf("status = %v, close calls per handle = %v, want connected with one open handle", w.Account().Status().Kind, got)
	}
}
