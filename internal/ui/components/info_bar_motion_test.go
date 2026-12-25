package components

import (
	"testing"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"einfach-mail/internal/ui/theme"
)

// bannerWindow shows a bar above a button, which the bar's room moves.
type bannerWindow struct {
	shown   *ui.Signal[bool]
	actions int
}

func (b *bannerWindow) view() {
	b.shown = ui.NewSignal(false)
	ui.Column().Style(s.Width(s.Fill), s.Padding(theme.SpaceL), s.Gap(theme.SpaceM)).Children(func() {
		ui.Show(b.shown.Get, func() {
			InfoBar(Fixed(InfoBarSpec{
				ID: "bar", Tone: theme.ToneWarning, Message: "Sync failed",
				ActionLabel: "Retry", OnAction: func() { b.actions++ },
			}))
		})
		ui.Button("Below").Key("below")
	})
}

func openBanner(t *testing.T, reduce bool) (*ui.Tester, *bannerWindow, float32) {
	t.Helper()
	b := &bannerWindow{}
	tt := newTester(t, b.view, 500, 300)
	if reduce {
		tt.SetReduceMotion(true)
		tt.Frame()
	}
	return tt, b, mustRole(t, tt, ui.RoleButton, "Below").Bounds.Y
}

func belowY(t *testing.T, tt *ui.Tester) float32 {
	t.Helper()
	return mustRole(t, tt, ui.RoleButton, "Below").Bounds.Y
}

func TestBannerOpensItsHeightAndTheContentBelowMovesWithIt(t *testing.T) {
	tt, b, bare := openBanner(t, false)
	b.shown.Set(true)
	tt.Advance(theme.MotionOpen.Duration / 4)
	early := belowY(t, tt)
	settle(t, tt)
	full := belowY(t, tt)
	if full <= bare+10 {
		t.Fatalf("the content below sits at %v with the bar and %v without, want room for the bar", full, bare)
	}
	if early <= bare || early >= full {
		t.Errorf("a quarter in, the content below is at %v, want between %v and %v", early, bare, full)
	}
}

func TestBannerClosesItsHeightInLessTimeThanItOpens(t *testing.T) {
	tt, b, bare := openBanner(t, false)
	b.shown.Set(true)
	settle(t, tt)
	full := belowY(t, tt)
	b.shown.Set(false)
	tt.Advance(theme.MotionClose.Duration / 2)
	if mid := belowY(t, tt); mid <= bare || mid >= full {
		t.Errorf("halfway out, the content below is at %v, want between %v and %v", mid, bare, full)
	}
	tt.Advance(theme.MotionClose.Duration)
	if got := belowY(t, tt); got != bare {
		t.Errorf("after the bar left, the content below is at %v, want %v", got, bare)
	}
}

func TestBannerReversedHalfwayGoesOnFromWhereItIs(t *testing.T) {
	tt, b, bare := openBanner(t, false)
	b.shown.Set(true)
	settle(t, tt)
	full := belowY(t, tt)
	b.shown.Set(false)
	tt.Advance(theme.MotionClose.Duration / 2)
	mid := belowY(t, tt)
	b.shown.Set(true)
	tt.Frame()
	if got := belowY(t, tt); got < mid-10 || got > full || got <= bare {
		t.Errorf("reopened at %v, the content below is at %v right after, want it from there toward %v", mid, got, full)
	}
	settle(t, tt)
	if got := belowY(t, tt); got != full {
		t.Errorf("at rest, the content below is at %v, want %v", got, full)
	}
}

func TestBannerThatLeavesTakesNoInput(t *testing.T) {
	tt, b, _ := openBanner(t, false)
	b.shown.Set(true)
	settle(t, tt)
	retry := mustRole(t, tt, ui.RoleButton, "Retry").Bounds
	b.shown.Set(false)
	tt.Advance(theme.MotionClose.Duration / 2)
	tt.ClickAt(center(retry))
	settle(t, tt)
	if b.actions != 0 {
		t.Errorf("a bar on its way out ran its action %d times", b.actions)
	}
}

func TestBannerSnapsWhereTheDesktopAsksForLessMotion(t *testing.T) {
	tt, b, bare := openBanner(t, true)
	b.shown.Set(true)
	tt.Frame()
	shown := belowY(t, tt)
	if shown <= bare+10 {
		t.Fatalf("after one frame, the content below is at %v, want it moved from %v", shown, bare)
	}
	settle(t, tt)
	if got := belowY(t, tt); got != shown {
		t.Errorf("the content below keeps moving: %v, then %v", shown, got)
	}
	b.shown.Set(false)
	tt.Frame()
	if got := belowY(t, tt); got != bare {
		t.Errorf("after one frame without the bar, the content below is at %v, want %v", got, bare)
	}
}

func TestBannerStopsAskingForFramesOnceItIsInAndOut(t *testing.T) {
	tt, b, _ := openBanner(t, false)
	for _, on := range []bool{true, false} {
		b.shown.Set(on)
		tt.Frame()
		if !tt.FrameRequested() {
			t.Fatalf("the bar moves (shown %v) and asks for no frame", on)
		}
		settle(t, tt)
		before := tt.Stats().Frames
		tt.Advance(10 * theme.MotionOpen.Duration)
		if after := tt.Stats().Frames; after != before {
			t.Errorf("%d frames after the bar settled (shown %v)", after-before, on)
		}
	}
}
