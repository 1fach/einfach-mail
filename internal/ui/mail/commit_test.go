package mail

import (
	"slices"
	"testing"

	"github.com/egoist/mygo/ui"

	"einfach-mail/internal/ui/components"
)

// mountedHarness is a view whose content shows in the main window only while
// mounted holds, as when the user goes to the calendar.
func mountedHarness(t *testing.T) (*mailTestHarness, *ui.Signal[bool], func() *ui.Tester) {
	t.Helper()
	h := newMailTestHarness(t, popoutCapabilities())
	t.Cleanup(h.view.Close)
	mounted := ui.NewSignal(true)
	return h, mounted, func() *ui.Tester {
		return newTester(t, func() {
			installTheme()
			ui.Show(mounted, func() { h.view.BuildContent(components.Fixed(components.NavExpanded)) })
		}, 1280, 900)
	}
}

func TestPostedResultsRunOnceInOrderWhicheverWindowShows(t *testing.T) {
	h, mounted, open := mountedHarness(t)
	var ran []int
	post := func(n int) { h.view.postUI(func() { ran = append(ran, n) }) }
	wantRan := func(tt *ui.Tester, when string, want ...int) {
		t.Helper()
		if tt != nil {
			tt.Frame()
			tt.Frame()
		}
		if !slices.Equal(ran, want) {
			t.Fatalf("%s: ran %v, want %v", when, ran, want)
		}
	}

	post(1)
	post(2)
	wantRan(nil, "before any window")
	first := open()
	wantRan(first, "the first window", 1, 2)

	mounted.Set(false)
	first.Frame()
	post(3)
	wantRan(first, "while the main window shows another view", 1, 2)
	mounted.Set(true)
	wantRan(first, "back on the view", 1, 2, 3)

	post(4)
	first.Close()
	wantRan(nil, "left by a closed window", 1, 2, 3)
	second := open()
	wantRan(second, "the next window", 1, 2, 3, 4)
}

func TestPostedResultsReachAPopoutWhileTheMainWindowIsGone(t *testing.T) {
	h := newPopoutHarness(t)
	openInline(t, h)
	click(t, h.tt, "Pop out")
	popout := h.host.only().tester()
	runs := 0

	h.view.postUI(func() { runs++ })
	popout.Frame()
	h.tt.Frame()
	if runs != 1 {
		t.Fatalf("with both windows open the result ran %d times, want 1", runs)
	}

	h.tt.Close()
	h.view.postUI(func() {
		runs++
		h.view.composer.status, h.view.composer.validationErr = composerInvalidDraft, "Synthetic validation notice."
	})
	popout.Frame()
	if runs != 2 || !popout.HasText("Synthetic validation notice.") {
		t.Fatalf("the pop-out ran %d results, want 2, and shows %q", runs, popout.Texts())
	}
}

func TestPostedResultsAreDroppedAfterClose(t *testing.T) {
	h, _, open := mountedHarness(t)
	tt := open()
	runs := 0
	h.view.postUI(func() { runs++ }) // still waits when the view closes
	h.view.Close()
	h.view.postUI(func() { runs++ })
	tt.Frame()
	tt.Frame()
	if runs != 0 {
		t.Fatalf("%d results ran after Close", runs)
	}
}

func TestAResultHeldByThePostUIHookIsDroppedAfterClose(t *testing.T) {
	h, _, open := mountedHarness(t)
	open()
	var held []func()
	h.view.opts.PostUI = func(fn func()) { held = append(held, fn) }
	runs := 0
	h.view.postUI(func() { runs++ })
	h.view.postUI(func() { runs++ })
	held[0]()
	h.view.Close()
	held[1]()
	if runs != 1 {
		t.Fatalf("%d results ran, want the one before Close", runs)
	}
}

func TestAResultForAClosedReaderWindowIsDropped(t *testing.T) {
	h := newPopoutHarness(t)
	h.read(t, firstRow, "r1")
	pr := func() *poppedReaderState { poppedReader(t, h); return h.view.popped }()
	var post func(func())
	h.view.at(pr, func() { post = h.view.surfacePoster() })
	runs := 0

	post(func() { runs++ })
	h.tt.Frame()
	if runs != 1 {
		t.Fatalf("a result for the open window ran %d times, want 1", runs)
	}
	post(func() { runs++ })
	h.view.commit(h.view.closePoppedReader)
	h.tt.Frame()
	if runs != 1 {
		t.Fatal("a result ran for a reader window that had closed")
	}
}
