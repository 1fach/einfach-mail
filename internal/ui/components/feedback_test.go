package components

import (
	"image/color"
	"strings"
	"testing"
	"time"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"einfach-mail/internal/ui/theme"
)

type feedbackApp struct {
	window  *ui.Context
	actions int
}

func (a *feedbackApp) view() {
	a.window = ui.Current()
	ui.Column().Style(s.Width(s.Fill), s.Height(s.Fill)).Children(func() {
		ui.Text("Workspace")
		ui.Button("Other").Key("other")
	})
	FeedbackHost()
}

func (a *feedbackApp) show(tt *ui.Tester, spec StatusToastSpec) {
	a.window.Post(func() { ShowStatusToast(spec) })
	tt.Frame()
	// The toast fades and slides in.
	tt.Advance(500 * time.Millisecond)
}

func (a *feedbackApp) dismiss(tt *ui.Tester) {
	a.window.Post(DismissStatusToast)
	tt.Frame()
	tt.Advance(500 * time.Millisecond)
}

func (a *feedbackApp) action() func() { return func() { a.actions++ } }

func status(t *testing.T, tt *ui.Tester) ui.AccessInfo {
	t.Helper()
	return mustRole(t, tt, ui.RoleStatus, "")
}

func hasButton(tt *ui.Tester, name string) bool {
	_, ok := tt.AccessByRole(ui.RoleButton, name)
	return ok
}

func TestLoadingToastShowsASpinnerAndNoCloseButtonAndStaysUntilDismissed(t *testing.T) {
	app := &feedbackApp{}
	tt := newTester(t, app.view, 800, 400)
	app.show(tt, StatusToastSpec{Kind: StatusLoading, Message: "Downloading attachment…", ActionLabel: "Cancel", OnAction: app.action()})

	if !tt.HasText("Downloading attachment…") {
		t.Fatalf("message missing, texts %q", tt.Texts())
	}
	if _, ok := tt.AccessByRole(ui.RoleProgress, "In progress"); !ok {
		t.Errorf("no spinner; %d elements", len(tt.AccessAll()))
	}
	if hasButton(tt, "Dismiss") {
		t.Error("a loading toast has a close button")
	}
	if hasButton(tt, "Cancel") {
		t.Error("a loading toast takes an action")
	}
	tt.Advance(time.Minute)
	if !tt.HasText("Downloading attachment…") {
		t.Error("a loading toast went away by itself")
	}
	app.dismiss(tt)
	if tt.HasText("Downloading attachment…") {
		t.Error("DismissStatusToast left the loading toast")
	}
}

func TestSuccessToastHasACheckAnOptionalActionAndAClose(t *testing.T) {
	forEachAppearance(t, func(t *testing.T, a appearance) {
		p := a.palette()
		app := &feedbackApp{}
		tt := newTester(t, app.view, 800, 400, a.options())
		app.show(tt, StatusToastSpec{Kind: StatusSuccess, Message: "Saved to Downloads", ActionLabel: "Show in folder", OnAction: app.action()})

		bar := status(t, tt).Bounds
		if !hasButton(tt, "Dismiss") || !hasButton(tt, "Show in folder") {
			t.Fatalf("buttons missing, texts %q", tt.Texts())
		}
		if !hasColorNear(tt, bar, p.Success.Base, 60) {
			t.Error("the success check is not drawn in the success color")
		}
		if hasColorNear(tt, bar, p.Danger.Base, 30) {
			t.Error("a success toast draws the danger color")
		}
		if err := tt.Click("Show in folder"); err != nil {
			t.Fatal(err)
		}
		tt.Advance(500 * time.Millisecond)
		if app.actions != 1 {
			t.Errorf("the action ran %d times", app.actions)
		}
		if tt.HasText("Saved to Downloads") {
			t.Error("choosing the action did not close the toast")
		}
	})
}

func TestSuccessToastWithoutAnActionHasNoActionButton(t *testing.T) {
	app := &feedbackApp{}
	tt := newTester(t, app.view, 800, 400)
	app.show(tt, StatusToastSpec{Kind: StatusSuccess, Message: "Folder moved", ActionLabel: "Undo"})
	if hasButton(tt, "Undo") {
		t.Error("an action without a handler is shown")
	}
	if !hasButton(tt, "Dismiss") {
		t.Error("the success toast has no close button")
	}
	app.show(tt, StatusToastSpec{Kind: StatusSuccess, Message: "Folder moved", OnAction: app.action()})
	if hasButton(tt, "Undo") {
		t.Error("an action without a label is shown")
	}
}

func TestSuccessToastGoesByItself(t *testing.T) {
	app := &feedbackApp{}
	tt := newTester(t, app.view, 800, 400)
	app.show(tt, StatusToastSpec{Kind: StatusSuccess, Message: "Folder moved"})
	tt.Advance(statusToastSuccessTime - time.Second)
	if !tt.HasText("Folder moved") {
		t.Fatal("the success toast left before its time")
	}
	tt.Advance(3 * time.Second)
	if tt.HasText("Folder moved") {
		t.Error("the success toast did not auto-dismiss")
	}
}

func TestSuccessToastWithAnActionStaysLongEnoughToReachIt(t *testing.T) {
	app := &feedbackApp{}
	tt := newTester(t, app.view, 800, 400)
	app.show(tt, StatusToastSpec{Kind: StatusSuccess, Message: "Saved to Downloads", ActionLabel: "Show in folder", OnAction: app.action()})
	tt.Advance(6 * time.Second)
	if !tt.HasText("Saved to Downloads") {
		t.Fatal("the toast with an action left before the 8 s an action toast gets")
	}
	tt.Advance(3 * time.Second)
	if tt.HasText("Saved to Downloads") {
		t.Error("the toast with an action did not go by itself")
	}
}

func TestToastOfAnUnknownTypeShowsNoSpinner(t *testing.T) {
	app := &feedbackApp{}
	tt := newTester(t, app.view, 800, 400)
	app.window.Post(func() {
		app.window.AddToast(ui.Toast{ID: statusToastID, Title: "Plain note", Type: "note"})
	})
	tt.Frame()
	tt.Advance(500 * time.Millisecond)
	if !tt.HasText("Plain note") {
		t.Fatal("the toast is not shown")
	}
	if _, ok := tt.AccessNamed("In progress"); ok {
		t.Error("a toast that is not a loading one draws the spinner")
	}
}

func TestErrorToastStaysWithARetryAndAClose(t *testing.T) {
	forEachAppearance(t, func(t *testing.T, a appearance) {
		p := a.palette()
		app := &feedbackApp{}
		tt := newTester(t, app.view, 800, 400, a.options())
		app.show(tt, StatusToastSpec{Kind: StatusError, Message: "Couldn't load folders", ActionLabel: "Retry", OnAction: app.action()})
		bar := status(t, tt).Bounds
		if !hasColorNear(tt, bar, p.Danger.Base, 60) {
			t.Error("the error glyph is not drawn in the danger color")
		}
		tt.Advance(time.Minute)
		if !tt.HasText("Couldn't load folders") {
			t.Fatal("an error toast went away by itself")
		}
		if err := tt.Click("Retry"); err != nil {
			t.Fatal(err)
		}
		tt.Advance(500 * time.Millisecond)
		if app.actions != 1 || tt.HasText("Couldn't load folders") {
			t.Errorf("retry ran %d times; toast still showing: %v", app.actions, tt.HasText("Couldn't load folders"))
		}
	})
}

func TestErrorToastCloseButtonDismissesIt(t *testing.T) {
	app := &feedbackApp{}
	tt := newTester(t, app.view, 800, 400)
	app.show(tt, StatusToastSpec{Kind: StatusError, Message: "Couldn't save setting"})
	if err := tt.Click("Dismiss"); err != nil {
		t.Fatal(err)
	}
	tt.Advance(500 * time.Millisecond)
	if tt.HasText("Couldn't save setting") {
		t.Error("the close button did not dismiss the toast")
	}
}

func TestToastsShareOneSlotSoANewResultReplacesTheOperation(t *testing.T) {
	app := &feedbackApp{}
	tt := newTester(t, app.view, 800, 400)
	app.show(tt, StatusToastSpec{Kind: StatusLoading, Message: "Moving folder…"})
	app.show(tt, StatusToastSpec{Kind: StatusSuccess, Message: "Folder moved"})
	tt.Advance(time.Second)
	if tt.HasText("Moving folder…") {
		t.Error("the loading toast is still showing beside its result")
	}
	if !tt.HasText("Folder moved") {
		t.Fatal("the result is not showing")
	}
	n := 0
	for _, info := range tt.AccessAll() {
		if info.Role == ui.RoleStatus {
			n++
		}
	}
	if n != 1 {
		t.Errorf("%d status regions, want a single toast", n)
	}
}

func TestToastIsAFrostedCapsuleCenteredAbove24PxFromTheBottom(t *testing.T) {
	forEachAppearance(t, func(t *testing.T, a appearance) {
		p := a.palette()
		app := &feedbackApp{}
		tt := newTester(t, app.view, 800, 400, a.options())
		app.show(tt, StatusToastSpec{Kind: StatusSuccess, Message: "Folder moved"})
		bar := status(t, tt).Bounds

		if !approx(bar.H, a.scaled(statusToastHeight), 1) {
			t.Errorf("capsule height = %v, want %v", bar.H, a.scaled(statusToastHeight))
		}
		if !approx(bar.X+bar.W/2, 400, 1) {
			t.Errorf("capsule center = %v, want the window's 400", bar.X+bar.W/2)
		}
		if !approx(400-(bar.Y+bar.H), statusToastBottomGap, 1) {
			t.Errorf("capsule is %v px above the bottom, want %v", 400-(bar.Y+bar.H), statusToastBottomGap)
		}
		fill := p.Glass.Menu.Over(p.Content)
		assertColor(t, "capsule fill", pixelAt(tt, bar.X+bar.W/2, bar.Y+3), fill)
		assertColor(t, "surface well beside the capsule, clear of its shadow", pixelAt(tt, bar.X-80, bar.Y+bar.H/2), p.Content)
		if got := theme.ContrastRatio(p.Text, fill); got < 4.5 {
			t.Errorf("message on the capsule %.2f:1", got)
		}
		if got := theme.ContrastRatio(p.TextAccent, p.Active.Over(fill)); got < 4.5 {
			t.Errorf("action label on its chip %.2f:1", got)
		}
		for name, tone := range map[string]color.RGBA{"success": rgba(p.Success.Base), "danger": rgba(p.Danger.Base)} {
			if got := theme.ContrastRatio(s.RGB(tone.R, tone.G, tone.B), fill); got < 3 {
				t.Errorf("%s glyph on the capsule %.2f:1", name, got)
			}
		}
	})
}

func rgba(c s.Color) color.RGBA { return color.RGBA{R: c.R, G: c.G, B: c.B, A: 255} }

func TestToastIsAStatusRegionThatScreenReadersAnnounce(t *testing.T) {
	app := &feedbackApp{}
	tt := newTester(t, app.view, 800, 400)
	tt.UseScreenReader()
	app.show(tt, StatusToastSpec{Kind: StatusError, Message: "Couldn't save setting"})
	found := false
	for _, a := range tt.Announcements() {
		if strings.Contains(a, "Couldn't save setting") {
			found = true
		}
	}
	if !found {
		t.Errorf("announcements %q do not carry the toast message", tt.Announcements())
	}
	status(t, tt)
}

func TestToastButtonsAreReachableByKeyboardAndEscapeCloses(t *testing.T) {
	app := &feedbackApp{}
	tt := newTester(t, app.view, 800, 400)
	app.show(tt, StatusToastSpec{Kind: StatusSuccess, Message: "Saved to Downloads", ActionLabel: "Show in folder", OnAction: app.action()})
	tt.Key(0, ui.KeyTab)
	tt.Key(0, ui.KeyTab)
	tt.Key(0, ui.KeyTab)
	if !tt.Focused("Show in folder") && !tt.Focused("Dismiss") {
		t.Fatalf("Tab does not reach the toast's buttons")
	}
	tt.Key(0, ui.KeyEscape)
	tt.Advance(500 * time.Millisecond)
	if tt.HasText("Saved to Downloads") {
		t.Error("Escape did not close the toast the focus is in")
	}
}

// hasColorNear matches loosely, because thin glyph strokes are anti-aliased.
func hasColorNear(tt *ui.Tester, r ui.Rect, want s.Color, tol int) bool {
	img := tt.Image()
	diff := func(a uint8, b uint8) int {
		if a > b {
			return int(a - b)
		}
		return int(b - a)
	}
	for y := int(r.Y); y < int(r.Y+r.H); y++ {
		for x := int(r.X); x < int(r.X+r.W); x++ {
			got := img.RGBAAt(x, y)
			if diff(got.R, want.R) <= tol && diff(got.G, want.G) <= tol && diff(got.B, want.B) <= tol {
				return true
			}
		}
	}
	return false
}

func TestToastReplacingAnotherIsTheOnlyOneReadWhileTheyCrossfade(t *testing.T) {
	app := &feedbackApp{}
	tt := newTester(t, app.view, 800, 400)
	app.show(tt, StatusToastSpec{Kind: StatusLoading, Message: "Moving folder…"})
	app.window.Post(func() { ShowStatusToast(StatusToastSpec{Kind: StatusSuccess, Message: "Folder moved"}) })
	tt.Frame()
	tt.Advance(theme.MotionOpen.Duration / 2)
	if tt.HasText("Moving folder…") || !tt.HasText("Folder moved") {
		t.Errorf("texts %q, want the result alone", tt.Texts())
	}
	during := status(t, tt)
	if during.Name != "Folder moved" {
		t.Errorf("the status reads %q", during.Name)
	}
	tt.Advance(theme.MotionOpen.Duration)
	if after := status(t, tt); !approx(during.Bounds.Y, after.Bounds.Y, 8) || !approx(center(during.Bounds).X, center(after.Bounds).X, 1) {
		t.Errorf("the new toast moved from %v to %v as the old one went", during.Bounds, after.Bounds)
	}
}

// The toast comes in over the shared Open time, rising from a little below.
func TestStatusToastRisesIntoPlaceOverTheSharedOpenTime(t *testing.T) {
	app := &feedbackApp{}
	tt := newTester(t, app.view, 800, 400)
	app.window.Post(func() { ShowStatusToast(StatusToastSpec{Kind: StatusSuccess, Message: "Folder moved"}) })
	tt.Frame()
	tt.Advance(theme.MotionOpen.Duration / 4)
	early := status(t, tt).Bounds.Y
	settle(t, tt)
	rest := status(t, tt).Bounds.Y
	if early <= rest {
		t.Errorf("a quarter in, the toast is at %v, want below its place at %v", early, rest)
	}
}
