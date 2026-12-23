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
	collapsed   bool
	mode        NavigationMode
	navModes    []NavigationMode
	titleModes  []NavigationMode
}

func (a *shellApp) view(c *ui.Context) {
	theme.Install(c, a.translucent)
	a.mode = Shell(c, ShellSpec{
		TranslucentNav:   a.translucent,
		SidebarCollapsed: a.collapsed,
		TitleBar: func(mode NavigationMode) {
			a.titleModes = append(a.titleModes, mode)
			TitleBar(c, TitleBarSpec{ID: "shell-title", Title: "Shell"})
		},
		Rail: func() {
			AppRail(c, AppRailSpec{ID: "shell-rail", Label: "Destinations"})
		},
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
			var expanded, rail, collapsed, atBreakpoint, besideRail float32
			view := func(c *ui.Context) {
				theme.Install(c, false)
				expanded, rail, collapsed = NavExpanded.Width(c), NavRail.Width(c), NavCollapsed.Width(c)
				atBreakpoint, besideRail = ContentWidth(c, ExpandedMinWindowWidth), ContentWidth(c, 640)
			}
			ui.NewTesterWith(view, 400, 300, ui.TesterOptions{Preferences: ui.Preferences{TextScale: tc.scale}})
			if want := RailWidth*tc.scale + ExpandedPaneWidth; expanded != want {
				t.Errorf("rail and sidebar = %v, want %v: the sidebar keeps its width at every text size", expanded, want)
			}
			if want := RailWidth * tc.scale; rail != want || collapsed != want {
				t.Errorf("rail = %v, collapsed = %v, want %v", rail, collapsed, want)
			}
			if tc.scale != 1 {
				return
			}
			// At the usual size the sidebar turns into a drawer exactly where
			// it would squeeze the content below the room the 22 rem list,
			// 30 rem reader and 1 rem handle need.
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

func TestShellLaysOutTheLFrameAtWideAndCompactSizes(t *testing.T) {
	tests := []struct {
		name      string
		width     int
		wantMode  NavigationMode
		sidebar   float32
		wantSplit bool
	}{
		{name: "wide", width: 1280, wantMode: NavExpanded, sidebar: ExpandedPaneWidth, wantSplit: true},
		{name: "compact", width: 640, wantMode: NavRail},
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
				bar, ok := tt.AccessByRole(ui.RoleBanner, "Window title bar")
				if !ok {
					t.Fatal("no title bar")
				}
				rail, ok := tt.AccessByRole(ui.RoleNavigation, "Destinations")
				if !ok {
					t.Fatal("no app rail")
				}
				main, ok := tt.AccessByRole(ui.RoleMain, "")
				if !ok {
					t.Fatal("no main landmark")
				}
				titleH := theme.TitleBarHeight
				if bar.Bounds.X != 0 || bar.Bounds.Y != 0 || bar.Bounds.W != float32(tc.width) || bar.Bounds.H != titleH {
					t.Errorf("title bar = %+v, want the full width at the top, %v tall", bar.Bounds, titleH)
				}
				if rail.Bounds.X != 0 || rail.Bounds.Y != titleH || rail.Bounds.W != RailWidth || rail.Bounds.H != 800-titleH {
					t.Errorf("rail = %+v, want %v wide under the title bar", rail.Bounds, RailWidth)
				}
				nav, hasNav := tt.AccessByRole(ui.RoleNavigation, "Navigation")
				if hasNav != tc.wantSplit {
					t.Fatalf("sidebar shown = %v, want %v", hasNav, tc.wantSplit)
				}
				wantContentX := RailWidth
				if hasNav {
					if nav.Bounds.X != RailWidth || nav.Bounds.W != tc.sidebar || nav.Bounds.H != 800-titleH {
						t.Errorf("sidebar = %+v, want %v wide beside the rail", nav.Bounds, tc.sidebar)
					}
					wantContentX += tc.sidebar
				}
				if main.Bounds.X != wantContentX || main.Bounds.W != float32(tc.width)-wantContentX || main.Bounds.H != 800-titleH {
					t.Errorf("content = %+v, want x=%v taking the rest of the width", main.Bounds, wantContentX)
				}
				if !tt.HasText("Main contents") || tt.HasText("Navigation contents") != hasNav {
					t.Errorf("texts %q", tt.Texts())
				}
			})
		}
	}
}

func TestShellCollapsesTheSidebarOnlyWhereItHasRoom(t *testing.T) {
	app := &shellApp{collapsed: true}
	tt := ui.NewTester(app.view, 1280, 800)
	if app.mode != NavCollapsed {
		t.Fatalf("mode = %v, want the collapsed sidebar", app.mode)
	}
	if _, ok := tt.AccessByRole(ui.RoleNavigation, "Navigation"); ok {
		t.Fatal("a collapsed sidebar is still drawn")
	}
	main, _ := tt.AccessByRole(ui.RoleMain, "")
	if main.Bounds.X != RailWidth || main.Bounds.W != 1280-RailWidth {
		t.Errorf("content = %+v, want it to take the sidebar's room", main.Bounds)
	}
	if got := app.titleModes[len(app.titleModes)-1]; got != NavCollapsed {
		t.Errorf("title bar built for %v, want the collapsed mode", got)
	}
	tt.SetSize(640, 800)
	if app.mode != NavRail {
		t.Errorf("a narrow window reports %v, want the rail whatever the user chose", app.mode)
	}
	app.collapsed = false
	tt.SetSize(1280, 800)
	if app.mode != NavExpanded {
		t.Errorf("expanded again = %v", app.mode)
	}
	if _, ok := tt.AccessByRole(ui.RoleNavigation, "Navigation"); !ok {
		t.Error("the sidebar did not come back")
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
	built := len(app.navModes)
	tt.Frame()
	if len(app.navModes) != built {
		t.Errorf("the sidebar was built in a window too narrow for it")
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
			// A pixel in the sidebar that no text covers, and one in the
			// content pane.
			navAlpha := pixel(tt, int(RailWidth)+20, 600)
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

func TestShellSeparatesTheSidebarFromTheContentWithAHairline(t *testing.T) {
	for _, dark := range []bool{false, true} {
		p := theme.For(dark)
		tt := ui.NewTesterWith((&shellApp{}).view, 1280, 800, ui.TesterOptions{Dark: dark})
		img := tt.Image()
		edge := int(RailWidth+ExpandedPaneWidth) - 1
		line, inside := img.RGBAAt(edge, 600), img.RGBAAt(edge-12, 600)
		if line == inside {
			t.Errorf("dark=%v the sidebar's last column %+v matches its interior, want a hairline of %+v", dark, line, p.Divider)
		}
	}
}

func TestShellUsesTheThemesSurfaces(t *testing.T) {
	for _, dark := range []bool{false, true} {
		p := theme.For(dark)
		app := &shellApp{}
		tt := ui.NewTesterWith(app.view, 1280, 800, ui.TesterOptions{Dark: dark})
		img := tt.Image()
		nav, content := img.RGBAAt(int(RailWidth)+20, 600), img.RGBAAt(800, 600)
		rail := img.RGBAAt(10, 600)
		if rail.R != p.Chrome.R || rail.G != p.Chrome.G || rail.B != p.Chrome.B {
			t.Errorf("dark=%v rail pixel %+v, want the chrome %+v", dark, rail, p.Chrome)
		}
		if nav.R != p.Navigation.R || nav.G != p.Navigation.G || nav.B != p.Navigation.B {
			t.Errorf("dark=%v navigation pixel %+v, want %+v", dark, nav, p.Navigation)
		}
		if content.R != p.Content.R || content.G != p.Content.G || content.B != p.Content.B {
			t.Errorf("dark=%v content pixel %+v, want %+v", dark, content, p.Content)
		}
	}
}
