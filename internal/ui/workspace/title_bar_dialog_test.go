package workspace

import (
	"slices"
	"testing"

	"github.com/egoist/mygo/ui"

	"einfach-mail/internal/ui/components"
)

const endpointConfirmTitle = "Confirm Exchange Server endpoint"

func openEndpointConfirmation(t *testing.T, tt *ui.Tester) {
	t.Helper()
	for _, field := range []struct{ label, value string }{
		{"Mailbox address", "ada@example.test"},
		{"Password", "synthetic-secret"},
	} {
		if err := tt.Click(field.label); err != nil {
			t.Fatal(err)
		}
		tt.Type(field.value)
	}
	clickScrollingDown(t, tt, "Connect")
	waitWorkspaceUntil(t, tt, func() bool { return tt.HasText(endpointConfirmTitle) }, "endpoint confirmation")
}

// clickScrollingDown scrolls the dialog until the control is in reach, as a
// person would when the form is taller than the window.
func clickScrollingDown(t *testing.T, tt *ui.Tester, name string) {
	t.Helper()
	var err error
	for range 12 {
		if err = tt.Click(name); err == nil {
			return
		}
		tt.Scroll(ui.Point{X: 640, Y: 400}, 0, 200)
		tt.Frame()
	}
	t.Fatal(err)
}

// newExchangeFormWorkspace shows the Exchange form in Settings, which cannot
// close with no account.
func newExchangeFormWorkspace(t *testing.T) (tt *ui.Tester, actions *[]string) {
	t.Helper()
	actions = new([]string)
	maximized := ui.NewSignal(false)
	record := func(action string) func() { return func() { *actions = append(*actions, action) } }
	w := NewPreviewWorkspace(PreviewOptions{Scenario: PreviewExchangeForm, WindowControls: WindowControls{
		Buttons:  func() components.CaptionButtons { return allCaptionButtons },
		Minimize: record("minimize"),
		ToggleMaximize: func() {
			record("toggle-maximize")()
			maximized.Set(!maximized.Peek())
		},
		IsMaximized: maximized.Get,
		Close:       record("close"),
	}})
	return newTester(t, w.Build, 1280, 800), actions
}

func TestTitleBarMaximizesAndRestoresOverTheSettingsDialog(t *testing.T) {
	at := captionCenters(t, 1280, 800)["Maximize"]
	tt, actions := newExchangeFormWorkspace(t)
	for _, offer := range []string{"Maximize", "Restore", "Maximize"} {
		if !tt.HasExactText(offer) {
			t.Fatalf("the title bar does not offer %s after %v", offer, *actions)
		}
		tt.ClickAt(at)
		tt.Frame()
	}
	if want := []string{"toggle-maximize", "toggle-maximize", "toggle-maximize"}; !slices.Equal(*actions, want) {
		t.Fatalf("window actions = %v, want %v", *actions, want)
	}
}

func TestTitleBarCaptionButtonsWorkOverSettingsThatCanClose(t *testing.T) {
	centers := captionCenters(t, 1280, 800)
	f := newShellFixture(t, 1280, 800)
	f.openMail(t)
	f.tt.Key(ui.Cmd, ui.KeyComma)
	f.tt.Frame()
	if f.w.Destination() != DestinationSettings || !f.w.canCloseSettings() {
		t.Fatalf("want a closable Settings dialog, destination = %v", f.w.Destination())
	}
	want := []string{"minimize", "toggle-maximize", "close", "toggle-maximize"}
	clickCaptionButtons(t, f.tt, centers, &f.actions)
	f.tt.Frame()
	if !f.tt.HasExactText("Restore") {
		t.Fatalf("a maximized window must offer Restore; texts %q", f.tt.Texts())
	}
	f.tt.ClickAt(centers["Maximize"])
	if !slices.Equal(f.actions, want) || f.w.Destination() != DestinationSettings {
		t.Fatalf("window actions = %v on %v, want %v with Settings still open", f.actions, f.w.Destination(), want)
	}
}

// A confirmation over Settings covers the title bar too: the first click there
// only declines it, and the next one reaches the caption button.
func TestTitleBarUnderAConfirmationOverSettingsDeclinesItFirst(t *testing.T) {
	centers := captionCenters(t, 1280, 800)
	for name, action := range map[string]string{"Minimize": "minimize", "Maximize": "toggle-maximize", "Close": "close"} {
		t.Run(name, func(t *testing.T) {
			tt, actions := newExchangeFormWorkspace(t)
			openEndpointConfirmation(t, tt)
			tt.ClickAt(centers[name])
			tt.Frame()
			if len(*actions) != 0 {
				t.Fatalf("window actions = %v under the confirmation, want none", *actions)
			}
			if tt.HasText(endpointConfirmTitle) {
				t.Fatal("a click outside the confirmation must decline it")
			}
			tt.ClickAt(centers[name])
			if !slices.Equal(*actions, []string{action}) {
				t.Fatalf("window actions = %v after the confirmation closed, want %s", *actions, action)
			}
		})
	}
}
