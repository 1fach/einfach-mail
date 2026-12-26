package components

import (
	"fmt"
	"math"
	"testing"

	"github.com/egoist/mygo/ui"

	"einfach-mail/internal/ui/theme"
)

func confirmationTester(t *testing.T, width, height float32, options ...ui.TesterOptions) *ui.Tester {
	t.Helper()
	shown := ui.NewSignal("Remove the saved sign-in?")
	return newTester(t, func() {
		ui.DialogFor(shown, func(title string, panel ui.Element) {
			ConfirmPanel(panel).Role(ui.RoleAlertDialog).Label(title)
			DialogHeading(title)
			DialogBody("The saved sign-in is removed from this device.")
			DialogButtons(func() {
				DialogCancelButton("Cancel")
				DialogDangerButton("Remove")
			})
		})
	}, width, height, options...)
}

func within2(got, want float32) bool { return math.Abs(float64(got-want)) <= 2 }

func TestAConfirmationIs440WideWithPaddingOf24(t *testing.T) {
	tt := confirmationTester(t, 1000, 700)
	tt.Frame()
	panel, ok := tt.AccessByRole(ui.RoleAlertDialog, "Remove the saved sign-in?")
	if !ok {
		t.Fatalf("no confirmation; %+v", tt.AccessAll())
	}
	if !within2(panel.Bounds.W, 440) {
		t.Errorf("width = %.1f, want 440", panel.Bounds.W)
	}
	heading, _ := tt.AccessByRole(ui.RoleHeading, "Remove the saved sign-in?")
	if got := heading.Bounds.X - panel.Bounds.X; !within2(got, theme.SpaceXL) {
		t.Errorf("the heading is %.1f px from the left edge, want %.0f", got, theme.SpaceXL)
	}
	cancel, _ := tt.AccessByRole(ui.RoleButton, "Cancel")
	if got := panel.Bounds.X + panel.Bounds.W - (cancel.Bounds.X + cancel.Bounds.W); got < theme.SpaceXL-2 {
		t.Errorf("the buttons are %.1f px from the right edge", got)
	}
}

func TestAConfirmationKeepsInsideASmallWindowAtABigTextSize(t *testing.T) {
	tt := confirmationTester(t, 360, 600, ui.TesterOptions{Preferences: ui.Preferences{TextScale: 1.5}})
	tt.Frame()
	panel, ok := tt.AccessByRole(ui.RoleAlertDialog, "Remove the saved sign-in?")
	if !ok {
		t.Fatalf("no confirmation; %+v", tt.AccessAll())
	}
	if b := panel.Bounds; b.X < 0 || b.X+b.W > 360 {
		t.Errorf("the confirmation leaves the 360 px window: %+v", b)
	}
}

func TestTheConfirmationHeadingIsALevelTwoHeadingAtTheSubheadSize(t *testing.T) {
	tt := confirmationTester(t, 1000, 700)
	tt.Frame()
	heading, ok := tt.AccessByRole(ui.RoleHeading, "Remove the saved sign-in?")
	if !ok {
		t.Fatalf("no heading; %+v", tt.AccessAll())
	}
	if heading.Level != 2 {
		t.Errorf("heading level = %d, want 2", heading.Level)
	}
	if got := heading.Bounds.H; got < 17 || got > 17*1.6 {
		t.Errorf("heading is %.1f px tall, not a 17 px line", got)
	}
}

func TestTheDangerActionIsSetInSemiboldOverTheMediumCancelButton(t *testing.T) {
	width := func(build func()) float32 {
		tt := newTester(t, build, 600, 100)
		tt.Frame()
		button, ok := tt.AccessByRole(ui.RoleButton, "Remove saved sign-in")
		if !ok {
			t.Fatalf("no button; %+v", tt.AccessAll())
		}
		return button.Bounds.W
	}
	cancel := width(func() { ui.Row().Children(func() { DialogCancelButton("Remove saved sign-in") }) })
	danger := width(func() { ui.Row().Children(func() { DialogDangerButton("Remove saved sign-in") }) })
	if danger <= cancel {
		t.Errorf("widths: cancel %.1f, danger %.1f, want the danger action wider (semibold over medium)", cancel, danger)
	}
}

func TestTheConfirmationHeadingAndBodyFollowTheTextTheyAreGiven(t *testing.T) {
	subject := ui.NewSignal("Standup")
	tt := newTester(t, func() {
		DialogHeading(func() string { return "Delete “" + subject.Get() + "”?" })
		DialogBody(func() string { return "Removes " + subject.Get() })
	}, 600, 300)
	tt.Frame()
	if !tt.HasText("Delete “Standup”?") || !tt.HasText("Removes Standup") {
		t.Fatalf("texts = %q", tt.Texts())
	}
	subject.Set("Retro")
	tt.Frame()
	if !tt.HasText("Delete “Retro”?") || !tt.HasText("Removes Retro") {
		t.Fatalf("texts after a change = %q", tt.Texts())
	}
}

// The design's buttons are 32 tall and level with each other, and each is sized
// to its label, so the longer label gets the wider button.
func TestTheConfirmationButtonsAre32TallAndSizedToTheirLabels(t *testing.T) {
	tt := newTester(t, func() {
		DialogButtons(func() {
			DialogCancelButton("Cancel")
			DialogDangerButton("Sign out")
		})
	}, 600, 200)
	tt.Frame()
	cancel, _ := tt.AccessByRole(ui.RoleButton, "Cancel")
	danger, _ := tt.AccessByRole(ui.RoleButton, "Sign out")
	for name, got := range map[string]ui.Rect{"Cancel": cancel.Bounds, "Sign out": danger.Bounds} {
		if math.Abs(float64(got.H-32)) > 0.5 {
			t.Errorf("%s is %.1f tall, want 32", name, got.H)
		}
	}
	if danger.Bounds.W <= cancel.Bounds.W {
		t.Errorf("Sign out is %.1f wide and Cancel %.1f, want the longer label wider", danger.Bounds.W, cancel.Bounds.W)
	}
	if cancel.Bounds.Y != danger.Bounds.Y {
		t.Errorf("the buttons are out of line: %.1f and %.1f", cancel.Bounds.Y, danger.Bounds.Y)
	}
}

// The rows are the longest in the app: Mail's category picker with three
// buttons, a form that is busy, and a removal with a long cancel label.
func TestConfirmationButtonsKeepTheirHeightAndStayInsideThePanel(t *testing.T) {
	rows := [][]string{
		{"Clear all", "Cancel", "Apply"},
		{"Cancel", "Creating…"},
		{"Remove saved sign-in", "Remove"},
	}
	for _, dark := range []bool{false, true} {
		for _, scale := range []float32{1, 1.5} {
			for _, width := range []float32{360, 1000} {
				name := fmt.Sprintf("dark=%v/scale=%v/width=%v", dark, scale, width)
				t.Run(name, func(t *testing.T) {
					shown := ui.NewSignal("Pick")
					tt := newTester(t, func() {
						ui.DialogFor(shown, func(title string, panel ui.Element) {
							ConfirmPanel(panel).Role(ui.RoleAlertDialog).Label(title)
							DialogHeading(title)
							DialogButtons(func() {
								DialogCancelButton("Clear all")
								DialogCancelButton("Cancel")
								DialogPrimaryButton("Apply")
							})
							DialogButtons(func() {
								DialogCancelButton("Cancel")
								DialogPrimaryButton(func() string { return "Creating…" })
							})
							DialogButtons(func() {
								DialogCancelButton("Remove saved sign-in")
								DialogDangerButton("Remove")
							})
						})
					}, width, 900, ui.TesterOptions{Dark: dark, Preferences: ui.Preferences{TextScale: scale}})
					tt.Frame()
					panel, ok := tt.AccessByRole(ui.RoleAlertDialog, "Pick")
					if !ok {
						t.Fatalf("no dialog; %+v", tt.AccessAll())
					}
					for _, row := range rows {
						for _, label := range row {
							b, ok := tt.AccessByRole(ui.RoleButton, label)
							if !ok {
								t.Fatalf("no %q button", label)
							}
							if want := theme.ControlHeight * scale; math.Abs(float64(b.Bounds.H-want)) > 1 {
								t.Errorf("%q is %.1f high, want %.1f", label, b.Bounds.H, want)
							}
							if b.Bounds.X < panel.Bounds.X || b.Bounds.X+b.Bounds.W > panel.Bounds.X+panel.Bounds.W {
								t.Errorf("%q at %+v leaves the panel %+v", label, b.Bounds, panel.Bounds)
							}
						}
					}
				})
			}
		}
	}
}
