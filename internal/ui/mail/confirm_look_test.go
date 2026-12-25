package mail

import (
	"image/color"
	"testing"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"einfach-mail/internal/ui/theme"
)

// buttonFill is the color a person sees at the left edge of a button, inside its
// border and before its label.
func buttonFill(t *testing.T, tt *ui.Tester, label string) color.RGBA {
	t.Helper()
	// A confirmation fades in, so wait for its colors.
	tt.Advance(theme.MotionOpen.Duration)
	info, ok := tt.AccessByRole(ui.RoleButton, label)
	if !ok {
		t.Fatalf("no %q button; texts %q", label, tt.Texts())
	}
	return tt.Image().RGBAAt(int(info.Bounds.X)+5, int(info.Bounds.Y+info.Bounds.H/2))
}

func closeTo(got color.RGBA, want s.Color, tol int) bool {
	d := func(a, b uint8) int { return max(int(a)-int(b), int(b)-int(a)) }
	return d(got.R, want.R) <= tol && d(got.G, want.G) <= tol && d(got.B, want.B) <= tol
}

func TestAConfirmationThatRemovesDataHasASoftRedAction(t *testing.T) {
	for name, dark := range map[string]bool{"light": false, "dark": true} {
		t.Run(name, func(t *testing.T) {
			h := newMailTestHarness(t, fullCaps())
			tt := newTester(t, h.renderShell, 1600, 800, ui.TesterOptions{Dark: dark})
			defer h.view.Close()
			openConfirmation(t, h, tt)
			p := theme.Light()
			if dark {
				p = theme.Dark()
			}
			if got, want := buttonFill(t, tt, permanentDeleteLabel), p.DangerSoft.Over(p.Card); !closeTo(got, want, 6) {
				t.Errorf("%q is filled %v, want the soft red %v", permanentDeleteLabel, got, want)
			}
			if got := buttonFill(t, tt, "Cancel"); closeTo(got, p.Primary, 40) {
				t.Errorf("Cancel is filled %v like the primary action", got)
			}
		})
	}
}

func TestAConfirmationThatOnlyActsHasThePrimaryAction(t *testing.T) {
	h := newMailTestHarness(t, fullCaps())
	tt := newTester(t, h.renderShell, 1600, 800)
	defer h.view.Close()
	h.waitSynced(t, tt)
	chooseFolderMenuItem(t, tt, "Inbox", markAllReadLabel)
	if got := buttonFill(t, tt, markAllReadLabel); !closeTo(got, theme.Light().Primary, 6) {
		t.Errorf("%q is filled %v, want the primary color", markAllReadLabel, got)
	}
	// The primary action has the focus, so Enter does what the question says.
	if !tt.Focused(markAllReadLabel) {
		t.Errorf("the focus is not on %q", markAllReadLabel)
	}
}

func TestAPressOutsideAConfirmationDeletesNothing(t *testing.T) {
	h := newMailTestHarness(t, fullCaps())
	tt := newTester(t, h.renderShell, 1600, 800)
	defer h.view.Close()
	openConfirmation(t, h, tt)

	tt.ClickAt(ui.Point{X: 8, Y: 8})
	waitMailUntil(t, tt, func() bool { return !tt.HasText("This cannot be undone.") }, "dialog closed")
	if got := h.provider.Count("PermanentDeleteMessage"); got != 0 {
		t.Fatalf("a press outside sent %d permanent deletes", got)
	}
}

func TestFormDialogsHaveThePanelOfAConfirmation(t *testing.T) {
	confirmH := newMailTestHarness(t, fullCaps())
	confirmTT := newTester(t, confirmH.renderShell, 1600, 800)
	defer confirmH.view.Close()
	openConfirmation(t, confirmH, confirmTT)
	confirm, ok := confirmTT.AccessByRole(ui.RoleAlertDialog, "Delete this message permanently?")
	if !ok {
		t.Fatalf("no confirmation; texts %q", confirmTT.Texts())
	}
	question, _ := confirmTT.AccessByRole(ui.RoleHeading, "Delete this message permanently?")

	h := newMailTestHarness(t, allMailCapabilities())
	tt := newTester(t, h.renderShell, 1600, 800)
	defer h.view.Close()
	h.waitSynced(t, tt)
	chooseFolderMenuItem(t, tt, "Folders", newFolderLabel)
	waitMailUntil(t, tt, func() bool { return tt.HasText("Create folder") }, "create folder dialog")
	var form ui.AccessInfo
	for _, info := range tt.AccessAll() {
		if info.Role == ui.RoleDialog {
			form = info
		}
	}
	if form.Bounds.W != confirm.Bounds.W {
		t.Errorf("the Create folder panel is %v wide, the confirmation %v", form.Bounds.W, confirm.Bounds.W)
	}
	if got, ok := tt.AccessByRole(ui.RoleHeading, "Create folder"); !ok || got.Bounds.H != question.Bounds.H {
		t.Errorf("the Create folder heading is %v tall, the confirmation's %v", got.Bounds.H, question.Bounds.H)
	}
}
