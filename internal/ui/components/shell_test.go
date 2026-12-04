package components

import (
	"fmt"
	"testing"

	"github.com/egoist/mygo/ui"

	"einfach-mail/internal/ui/theme"
)

// shellApp is the state a test window shows.
type shellApp struct {
	translucent bool
	mode        NavigationMode
	navModes    []NavigationMode
}

func (a *shellApp) view(c *ui.Context) {
	theme.Install(c, a.translucent)
	a.mode = Shell(c, ShellSpec{
		TranslucentNav: a.translucent,
		Navigation: func(mode NavigationMode) {
			a.navModes = append(a.navModes, mode)
			ui.Text(c, "Navigation contents")
		},
		Content: func(NavigationMode) {
			ui.Text(c, "Main contents")
		},
	})
}

func TestNavigationModeSwitchesAtTheBreakpoint(t *testing.T) {
	tests := []struct {
		name  string
		width float32
		want  NavigationMode
	}{
		{name: "wide window", width: 1280, want: NavExpanded},
		{name: "exactly the breakpoint", width: ExpandedMinWindowWidth, want: NavExpanded},
		{name: "one pixel below", width: ExpandedMinWindowWidth - 1, want: NavRail},
		{name: "compact window", width: 640, want: NavRail},
		{name: "empty window", width: 0, want: NavRail},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			if got := NavigationModeFor(tc.width); got != tc.want {
				t.Errorf("NavigationModeFor(%v) = %v, want %v", tc.width, got, tc.want)
			}
		})
	}
}

func TestNavigationModeWidths(t *testing.T) {
	for _, tc := range []struct {
		scale float32
	}{{1}, {1.25}, {1.5}} {
		t.Run(fmt.Sprintf("%vx", tc.scale), func(t *testing.T) {
			var expanded, rail, atBreakpoint, besideRail float32
			view := func(c *ui.Context) {
				theme.Install(c, false)
				expanded, rail = NavExpanded.Width(c), NavRail.Width(c)
				atBreakpoint, besideRail = ContentWidth(c, ExpandedMinWindowWidth), ContentWidth(c, 640)
			}
			ui.NewTesterWith(view, 400, 300, ui.TesterOptions{Preferences: ui.Preferences{TextScale: tc.scale}})
			if expanded != ExpandedPaneWidth {
				t.Errorf("expanded pane = %v, want %v at every text size", expanded, ExpandedPaneWidth)
			}
			if want := RailWidth * tc.scale; rail != want {
				t.Errorf("rail = %v, want %v", rail, want)
			}
			if tc.scale != 1 {
				return
			}
			// At the usual size the pane turns into a rail exactly where it
			// would squeeze the content below the room the 22 rem list, 30 rem
			// reader and 1 rem handle need.
			const mailMinimum = (22 + 30 + 1) * 16
			if atBreakpoint != mailMinimum {
				t.Errorf("content beside the expanded pane at the breakpoint = %v, want %v", atBreakpoint, float32(mailMinimum))
			}
			if besideRail != 640-RailWidth {
				t.Errorf("content beside the rail at 640 = %v, want %v", besideRail, 640-RailWidth)
			}
		})
	}
}

func TestShellLaysOutAPaneBesideTheContentAtWideAndCompactSizes(t *testing.T) {
	tests := []struct {
		name      string
		width     int
		wantMode  NavigationMode
		wantWidth float32
	}{
		{name: "wide", width: 1280, wantMode: NavExpanded, wantWidth: ExpandedPaneWidth},
		{name: "compact", width: 640, wantMode: NavRail, wantWidth: RailWidth},
	}
	for _, dark := range []bool{false, true} {
		for _, tc := range tests {
			name := tc.name + "/light"
			if dark {
				name = tc.name + "/dark"
			}
			t.Run(name, func(t *testing.T) {
				app := &shellApp{}
				tt := ui.NewTesterWith(app.view, tc.width, 800, ui.TesterOptions{Dark: dark})
				if app.mode != tc.wantMode {
					t.Errorf("mode = %v, want %v", app.mode, tc.wantMode)
				}
				nav, ok := tt.AccessByRole(ui.RoleNavigation, "Navigation")
				if !ok {
					t.Fatal("no Navigation landmark")
				}
				main, ok := tt.AccessByRole(ui.RoleMain, "")
				if !ok {
					t.Fatal("no main landmark")
				}
				if nav.Bounds.W != tc.wantWidth {
					t.Errorf("navigation width = %v, want %v", nav.Bounds.W, tc.wantWidth)
				}
				if nav.Bounds.X != 0 || main.Bounds.X != tc.wantWidth {
					t.Errorf("navigation at x=%v, content at x=%v, want 0 and %v", nav.Bounds.X, main.Bounds.X, tc.wantWidth)
				}
				if want := float32(tc.width) - tc.wantWidth; main.Bounds.W != want {
					t.Errorf("content width = %v, want %v", main.Bounds.W, want)
				}
				if main.Bounds.H != 800 || nav.Bounds.H != 800 {
					t.Errorf("heights nav %v content %v, want both to fill 800", nav.Bounds.H, main.Bounds.H)
				}
				if !tt.HasText("Navigation contents") || !tt.HasText("Main contents") {
					t.Errorf("texts %q", tt.Texts())
				}
			})
		}
	}
}

func TestShellFollowsAWindowResize(t *testing.T) {
	app := &shellApp{}
	tt := ui.NewTester(app.view, 1280, 800)
	if app.mode != NavExpanded {
		t.Fatalf("mode at 1280 = %v", app.mode)
	}
	tt.SetSize(640, 800)
	if app.mode != NavRail {
		t.Errorf("mode at 640 = %v, want the rail", app.mode)
	}
	if got := app.navModes[len(app.navModes)-1]; got != NavRail {
		t.Errorf("navigation built for %v, want the rail", got)
	}
	tt.SetSize(1280, 800)
	if app.mode != NavExpanded {
		t.Errorf("mode back at 1280 = %v, want the expanded pane", app.mode)
	}
}

func TestShellPaintsOpaqueContentOverATranslucentNavigation(t *testing.T) {
	pixel := func(tt *ui.Tester, x, y int) uint8 { return tt.Image().RGBAAt(x, y).A }
	tests := []struct {
		name         string
		vibrancy     bool
		translucent  bool
		wantNavAlpha bool
	}{
		{name: "material and translucency", vibrancy: true, translucent: true, wantNavAlpha: true},
		{name: "translucency without a material", vibrancy: false, translucent: true, wantNavAlpha: false},
		{name: "material but translucency off", vibrancy: true, translucent: false, wantNavAlpha: false},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			app := &shellApp{translucent: tc.translucent}
			tt := ui.NewTester(app.view, 1280, 800)
			tt.SetVibrancy(tc.vibrancy)
			tt.Frame()
			// A pixel in the navigation pane that no text covers, and one in
			// the content pane.
			navAlpha := pixel(tt, 10, 600)
			contentAlpha := pixel(tt, 800, 600)
			if contentAlpha != 255 {
				t.Errorf("content pixel alpha = %d, want opaque", contentAlpha)
			}
			if got := navAlpha < 255; got != tc.wantNavAlpha {
				t.Errorf("navigation pixel alpha = %d, translucent = %v, want %v", navAlpha, got, tc.wantNavAlpha)
			}
		})
	}
}

func TestShellUsesTheThemesSurfaces(t *testing.T) {
	for _, dark := range []bool{false, true} {
		p := theme.For(dark)
		app := &shellApp{}
		tt := ui.NewTesterWith(app.view, 1280, 800, ui.TesterOptions{Dark: dark})
		img := tt.Image()
		nav, content := img.RGBAAt(10, 600), img.RGBAAt(800, 600)
		if nav.R != p.Navigation.R || nav.G != p.Navigation.G || nav.B != p.Navigation.B {
			t.Errorf("dark=%v navigation pixel %+v, want %+v", dark, nav, p.Navigation)
		}
		if content.R != p.Content.R || content.G != p.Content.G || content.B != p.Content.B {
			t.Errorf("dark=%v content pixel %+v, want %+v", dark, content, p.Content)
		}
	}
}
