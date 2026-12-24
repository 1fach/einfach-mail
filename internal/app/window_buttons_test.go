package app

import (
	"maps"
	"slices"
	"testing"

	"github.com/egoist/mygo"
	"github.com/egoist/mygo/ui"

	"einfach-mail/internal/ui/components"
)

// fakeDesktop stands in for mygo.Theme: the buttons its title bars have, and
// the listeners it tells when they change.
type fakeDesktop struct {
	buttons   mygo.WindowButtons
	listeners map[int]func()
	next      int
}

func newFakeDesktop(buttons mygo.WindowButtons) *fakeDesktop {
	return &fakeDesktop{buttons: buttons, listeners: map[int]func(){}}
}

func (d *fakeDesktop) WindowButtons() mygo.WindowButtons { return d.buttons }

func (d *fakeDesktop) OnUpdated(fn func()) func() {
	id := d.next
	d.next++
	d.listeners[id] = fn
	return func() { delete(d.listeners, id) }
}

// change is the desktop's button layout changing under a running app.
func (d *fakeDesktop) change(buttons mygo.WindowButtons) {
	d.buttons = buttons
	for _, fn := range slices.Collect(maps.Values(d.listeners)) {
		fn()
	}
}

var (
	desktopWithAll  = mygo.WindowButtons{End: []string{"minimize", "maximize", "close"}}
	desktopWithNone = mygo.WindowButtons{}
	// desktopWithLeft puts the buttons at the left, as macOS does.
	desktopWithLeft = mygo.WindowButtons{Start: []string{"close", "minimize", "maximize"}}
)

// offeredButtons names the caption buttons the tester's title bar draws.
func offeredButtons(tt *ui.Tester) []string {
	var offered []string
	for _, name := range []string{"Minimize", "Maximize", "Close"} {
		if _, ok := tt.AccessByRole(ui.RoleButton, name); ok {
			offered = append(offered, name)
		}
	}
	return offered
}

var allThree = []string{"Minimize", "Maximize", "Close"}

// requireDrawsFollowing checks a title bar over time: what the desktop has
// decides what it draws, wherever the desktop puts the buttons.
func requireDrawsFollowing(t *testing.T, tt *ui.Tester, desktop *fakeDesktop) {
	t.Helper()
	steps := []struct {
		name    string
		buttons mygo.WindowButtons
		want    []string
	}{
		{"all at the right", desktopWithAll, allThree},
		{"none", desktopWithNone, nil},
		{"all at the left", desktopWithLeft, allThree},
		{"a subset", mygo.WindowButtons{End: []string{"minimize", "close"}}, []string{"Minimize", "Close"}},
		{"none again", desktopWithNone, nil},
		{"all again", desktopWithAll, allThree},
	}
	for _, step := range steps {
		desktop.change(step.buttons)
		tt.Frame()
		if got := offeredButtons(tt); !slices.Equal(got, step.want) {
			t.Fatalf("%s: the title bar draws %v, want %v", step.name, got, step.want)
		}
	}
}

func TestMainWindowDrawsTheDesktopsButtonsUntilItCloses(t *testing.T) {
	desktop := newFakeDesktop(desktopWithNone)
	buttons := newWindowButtonsState()
	native := openFollowingDesktop(buttons, desktop, func() *fakeNative {
		if got := buttons.Get(); got != (components.CaptionButtons{}) {
			t.Fatalf("the window opens with %+v before the desktop is read, want none", got)
		}
		return &fakeNative{}
	})
	controls := windowControls(func() *mygo.Window { return nil }, newMaximizeState(), buttons)
	tt := newTester(t, func() {
		installTheme()
		components.TitleBar(components.TitleBarSpec{ID: "bar", Title: components.Fixed("Synthetic"), Buttons: controls.Buttons})
	}, 600, 400)
	requireDrawsFollowing(t, tt, desktop)

	if native.onClosed == nil {
		t.Fatal("the main window never stops following the desktop")
	}
	native.onClosed()
	if len(desktop.listeners) != 0 {
		t.Fatalf("a closed main window still follows the desktop %d times", len(desktop.listeners))
	}
}

func TestPopoutTitleBarFollowsTheDesktopsButtons(t *testing.T) {
	desktop := newFakeDesktop(desktopWithNone)
	rig := newPopoutRigOn(desktop)
	opts := popoutOptions()
	controlsOf := captureControls(t, rig, &opts)
	rig.openWindow(t, opts)
	controls := controlsOf()
	tt := newTester(t, func() {
		installTheme()
		components.TitleBar(components.TitleBarSpec{ID: "bar", Title: components.Fixed("Synthetic"), Buttons: controls.CaptionButtons})
	}, 600, 400)
	tt.Frame()
	if got := offeredButtons(tt); got != nil {
		t.Fatalf("a desktop without buttons: the pop-out title bar draws %v, want none", got)
	}
	requireDrawsFollowing(t, tt, desktop)
}

func TestPopoutStopsFollowingTheDesktopWhenItsWindowCloses(t *testing.T) {
	desktop := newFakeDesktop(desktopWithAll)
	rig := newPopoutRigOn(desktop)
	opts := popoutOptions()
	controlsOf := captureControls(t, rig, &opts)
	win, _ := rig.openWindow(t, opts)
	controls := controlsOf()
	if len(desktop.listeners) != 1 {
		t.Fatalf("an open pop-out window follows the desktop %d times, want once", len(desktop.listeners))
	}
	win.Close()
	if len(desktop.listeners) != 0 {
		t.Fatalf("a closed pop-out window still follows the desktop %d times", len(desktop.listeners))
	}
	desktop.change(desktopWithNone)
	if got := controls.CaptionButtons(); got != (components.CaptionButtons{Minimize: true, Maximize: true, Close: true}) {
		t.Errorf("a closed window's buttons changed to %+v", got)
	}
}

func TestEachPopoutWindowFollowsTheDesktopOnItsOwn(t *testing.T) {
	desktop := newFakeDesktop(desktopWithAll)
	rig := newPopoutRigOn(desktop)
	for range 2 {
		rig.openWindow(t, popoutOptions())
	}
	windows := rig.host.snapshot()
	windows[0].win.Close()
	desktop.change(desktopWithNone)
	following := 0
	for _, w := range windows {
		if w.CaptionButtons() == (components.CaptionButtons{}) {
			following++
		}
	}
	if len(desktop.listeners) != 1 || following != 1 {
		t.Errorf("after one of two windows closed: %d listeners, %d windows without buttons, want 1 and 1", len(desktop.listeners), following)
	}
}
