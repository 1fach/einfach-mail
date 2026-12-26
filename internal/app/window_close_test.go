package app

import (
	"testing"
	"time"

	"github.com/egoist/mygo/ui"

	"einfach-mail/internal/ui/components"
	"einfach-mail/internal/ui/workspace"
)

const (
	windowCloseHeading = "Close Einfach Mail?"
	windowCloseBody    = "The message you are writing is kept on this computer. Einfach Mail offers it again when it starts."
)

type mainWindowCloseRig struct {
	t       *testing.T
	ws      *workspace.Workspace
	tt      *ui.Tester
	mainWin *fakeNative
	popouts *popoutRig
}

func newMainWindowCloseRig(t *testing.T) *mainWindowCloseRig {
	t.Helper()
	mainWin := &fakeNative{}
	popouts := newPopoutRig()
	ws := buildPreviewWorkspace(previewConfig{
		Enabled:            true,
		Scenario:           workspace.PreviewFullAccess,
		InitialDestination: workspace.DestinationMail,
		Now:                testNow,
	}, nil, &previewHTMLRenderer{}, workspace.WindowControls{
		Buttons: func() components.CaptionButtons {
			return components.CaptionButtons{Minimize: true, Maximize: true, Close: true}
		},
		Minimize:       mainWin.Minimize,
		ToggleMaximize: mainWin.ToggleMaximize,
		IsMaximized:    mainWin.IsMaximized,
		Close:          mainWin.Close,
	}, popouts.host)
	guardMainWindowClose(mainWin, ws)
	popouts.host.closeWithMain(mainWin)

	tt := newTester(t, ws.Build, defaultWindowWidth, defaultWindowHeight, ui.TesterOptions{Now: testNow})
	waitUntil(t, tt, func() bool {
		return ws.Destination() == workspace.DestinationMail && tt.HasText("Q4 release checklist")
	}, "Mail preview loaded")
	return &mainWindowCloseRig{t: t, ws: ws, tt: tt, mainWin: mainWin, popouts: popouts}
}

func (r *mainWindowCloseRig) compose() {
	r.t.Helper()
	clickWhenReady(r.t, r.tt, "New mail")
	clickWhenReady(r.t, r.tt, "To")
	r.tt.Type("bob@example.test")
	clickWhenReady(r.t, r.tt, "Subject")
	r.tt.Type("Synthetic plan")
	clickWhenReady(r.t, r.tt, "Message")
	r.tt.Type("Alpha beta")
	r.tt.Frame()
	if !r.ws.ShouldConfirmWindowClose() {
		r.t.Fatal("composed message did not register as unsaved")
	}
}

func (r *mainWindowCloseRig) settleDialog() {
	r.tt.Advance(500 * time.Millisecond)
	r.tt.Frame()
}

func (r *mainWindowCloseRig) requireCloseDialog() {
	r.t.Helper()
	r.tt.Frame()
	if _, ok := r.tt.AccessByRole(ui.RoleAlertDialog, windowCloseHeading); !ok {
		r.t.Fatalf("expected %q alert dialog; texts=%q", windowCloseHeading, r.tt.Texts())
	}
	if !r.tt.HasText(windowCloseBody) {
		r.t.Fatalf("expected %q body; texts=%q", windowCloseBody, r.tt.Texts())
	}
	if !r.tt.Focused("Cancel") {
		r.t.Error("Cancel button should have initial focus")
	}
}

func TestMainWindowCloseWithUnsavedInlineMessage(t *testing.T) {
	rig := newMainWindowCloseRig(t)
	rig.compose()

	// First close attempt via titlebar Close button is prevented and opens the confirmation dialog.
	clickWhenReady(t, rig.tt, "Close")
	if rig.mainWin.closed != 0 {
		t.Fatalf("main window closed %d times on prevented close, want 0", rig.mainWin.closed)
	}
	rig.requireCloseDialog()

	// Cancel closes the dialog and keeps the window and message intact.
	clickWhenReady(t, rig.tt, "Cancel")
	rig.settleDialog()
	if rig.tt.HasText(windowCloseHeading) {
		t.Fatal("Cancel left close dialog open")
	}
	if rig.mainWin.closed != 0 || !rig.ws.ShouldConfirmWindowClose() {
		t.Fatalf("Cancel lost window or message: closed=%d shouldConfirm=%v", rig.mainWin.closed, rig.ws.ShouldConfirmWindowClose())
	}
	if subject, ok := rig.tt.AccessNamed("Subject"); !ok || subject.Value != "Synthetic plan" {
		t.Fatalf("Subject after Cancel = %q (ok=%v), want Synthetic plan", subject.Value, ok)
	}

	// Second close attempt asks again; Close confirms and closes the window.
	rig.mainWin.Close()
	if rig.mainWin.closed != 0 {
		t.Fatalf("second close was not prevented: closed=%d", rig.mainWin.closed)
	}
	rig.requireCloseDialog()

	clickWhenReady(t, rig.tt, "Close")
	rig.settleDialog()
	if rig.mainWin.closed != 1 {
		t.Fatalf("main window closed %d times after confirming Close, want 1", rig.mainWin.closed)
	}
}

func TestMainWindowCloseWithUnsavedPopoutKeepsPopoutAliveOnCancel(t *testing.T) {
	cases := []struct {
		name string
		dest workspace.Destination
	}{
		{name: "Mail visible", dest: workspace.DestinationMail},
		{name: "Mail hidden in Calendar", dest: workspace.DestinationCalendar},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			rig := newMainWindowCloseRig(t)
			rig.compose()
			clickWhenReady(t, rig.tt, "Pop out")
			rig.tt.Frame()
			if len(rig.popouts.host.snapshot()) != 1 {
				t.Fatalf("open pop-outs = %d, want 1", len(rig.popouts.host.snapshot()))
			}
			if tc.dest != workspace.DestinationMail {
				rig.ws.NavigateTo(tc.dest)
				waitUntil(t, rig.tt, func() bool { return rig.ws.Destination() == tc.dest }, tc.dest.String())
			}

			// Attempt to close main window: must be prevented and keep pop-out alive.
			rig.mainWin.Close()
			if rig.mainWin.closed != 0 {
				t.Fatalf("main window closed %d times, want 0", rig.mainWin.closed)
			}
			rig.requireCloseDialog()
			if len(rig.popouts.host.snapshot()) != 1 || rig.popouts.host.isQuitting() {
				t.Fatalf("prevented close affected pop-outs: open=%d quitting=%v",
					len(rig.popouts.host.snapshot()), rig.popouts.host.isQuitting())
			}
			if rig.popouts.renderers[0].closed != 0 {
				t.Fatalf("prevented close destroyed pop-out renderer: closed=%d", rig.popouts.renderers[0].closed)
			}

			// Cancel keeps both main window and pop-out alive and usable.
			clickWhenReady(t, rig.tt, "Cancel")
			rig.settleDialog()
			if rig.tt.HasText(windowCloseHeading) || rig.mainWin.closed != 0 {
				t.Fatalf("Cancel failed: dialog=%v closed=%d", rig.tt.HasText(windowCloseHeading), rig.mainWin.closed)
			}
			if len(rig.popouts.host.snapshot()) != 1 || rig.popouts.host.isQuitting() || rig.popouts.renderers[0].closed != 0 {
				t.Fatalf("Cancel did not preserve pop-out: open=%d quitting=%v rendererClosed=%d",
					len(rig.popouts.host.snapshot()), rig.popouts.host.isQuitting(), rig.popouts.renderers[0].closed)
			}

			// Confirming Close closes both main window and pop-out.
			rig.mainWin.Close()
			rig.requireCloseDialog()
			clickWhenReady(t, rig.tt, "Close")
			rig.settleDialog()
			if rig.mainWin.closed != 1 {
				t.Fatalf("main window closed %d times after Close, want 1", rig.mainWin.closed)
			}
			if len(rig.popouts.host.snapshot()) != 0 || rig.popouts.renderers[0].closed != 1 {
				t.Fatalf("pop-out survived confirmed main close: open=%d rendererClosed=%d",
					len(rig.popouts.host.snapshot()), rig.popouts.renderers[0].closed)
			}
		})
	}
}

func TestMainWindowCloseWithNothingUnsavedClosesImmediately(t *testing.T) {
	cases := []struct {
		name  string
		setup func(r *mainWindowCloseRig)
	}{
		{
			name:  "no composer",
			setup: func(*mainWindowCloseRig) {},
		},
		{
			name: "empty composer",
			setup: func(r *mainWindowCloseRig) {
				clickWhenReady(t, r.tt, "New mail")
			},
		},
		{
			name: "discarded draft",
			setup: func(r *mainWindowCloseRig) {
				r.compose()
				clickWhenReady(t, r.tt, "Discard")
				waitUntil(t, r.tt, func() bool { return !r.ws.ShouldConfirmWindowClose() }, "draft discarded")
			},
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			rig := newMainWindowCloseRig(t)
			tc.setup(rig)
			rig.tt.Frame()

			rig.mainWin.Close()
			rig.tt.Frame()
			if rig.mainWin.closed != 1 {
				t.Fatalf("%s: main window closed %d times, want 1", tc.name, rig.mainWin.closed)
			}
			if rig.tt.HasText(windowCloseHeading) {
				t.Fatalf("%s: unexpected close dialog shown", tc.name)
			}
		})
	}
}

func TestMainWindowCloseWhileQuittingNeverAsks(t *testing.T) {
	for _, popout := range []bool{false, true} {
		name := "inline"
		if popout {
			name = "pop-out"
		}
		t.Run(name, func(t *testing.T) {
			rig := newMainWindowCloseRig(t)
			rig.compose()
			if popout {
				clickWhenReady(t, rig.tt, "Pop out")
				rig.tt.Frame()
			}

			rig.mainWin.closeQuitting()
			rig.tt.Frame()
			if rig.mainWin.closed != 1 {
				t.Fatalf("quitting close closed %d times, want 1", rig.mainWin.closed)
			}
			if rig.tt.HasText(windowCloseHeading) {
				t.Fatal("quitting close opened a confirmation dialog")
			}
			if len(rig.popouts.host.snapshot()) != 0 {
				t.Fatalf("pop-outs left open on quit: %d", len(rig.popouts.host.snapshot()))
			}
		})
	}
}

func TestMainWindowCloseEscapeAndOutsideClickDeclineAndKeepPopout(t *testing.T) {
	rig := newMainWindowCloseRig(t)
	rig.compose()
	clickWhenReady(t, rig.tt, "Pop out")
	rig.tt.Frame()
	rig.ws.NavigateTo(workspace.DestinationCalendar)
	waitUntil(t, rig.tt, func() bool { return rig.ws.Destination() == workspace.DestinationCalendar }, "Calendar")

	for _, tc := range []struct {
		name    string
		dismiss func()
	}{
		{"Escape", func() { rig.tt.Key(0, ui.KeyEscape) }},
		{"outside click", func() { rig.tt.ClickAt(ui.Point{X: 10, Y: 10}) }},
	} {
		rig.mainWin.Close()
		rig.requireCloseDialog()
		tc.dismiss()
		rig.settleDialog()
		if rig.tt.HasText(windowCloseHeading) {
			t.Fatalf("%s left close dialog open", tc.name)
		}
		if rig.mainWin.closed != 0 || len(rig.popouts.host.snapshot()) != 1 || rig.popouts.host.isQuitting() {
			t.Fatalf("%s lost main window or pop-out: closed=%d popouts=%d quitting=%v",
				tc.name, rig.mainWin.closed, len(rig.popouts.host.snapshot()), rig.popouts.host.isQuitting())
		}
	}
}
