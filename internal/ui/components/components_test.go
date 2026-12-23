package components

import (
	"fmt"
	"image/color"
	"math"
	"testing"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"einfach-mail/internal/ui/icons"
	"einfach-mail/internal/ui/theme"
)

// newTester shows view in a window with the app's opaque theme, following the
// system's appearance, as [openWindow] does.
func newTester(t *testing.T, view func(), width, height float32, options ...ui.TesterOptions) *ui.Tester {
	t.Helper()
	return openWindow(t, func() {
		theme.Install(Fixed(theme.AppearanceSystem), Fixed(false))
		view()
	}, width, height, options...)
}

// openWindow shows view in a window. When the test ends it checks that nothing
// the window ran read a signal untracked, made an effect that follows nothing or
// wrote a signal in a binding.
func openWindow(t *testing.T, view func(), width, height float32, options ...ui.TesterOptions) *ui.Tester {
	t.Helper()
	var chosen ui.TesterOptions
	if len(options) > 0 {
		chosen = options[0]
	}
	tt := ui.NewTesterWith(view, width, height, chosen)
	t.Cleanup(func() {
		for what, found := range map[string][]string{
			"untracked reads":        tt.Untracked(),
			"effects without inputs": tt.StaticEffects(),
			"writes in bindings":     tt.OwnedWrites(),
		} {
			if len(found) > 0 {
				t.Errorf("%s: %q", what, found)
			}
		}
	})
	return tt
}

// revision is what the plain state of a test's app bumps as it changes, as the
// app's own views do. A field of the app that changes is read through
// [following].
type revision struct{ signal *ui.Signal[int] }

func (r *revision) current() *ui.Signal[int] {
	if r.signal == nil {
		r.signal = ui.NewSignal(0)
	}
	return r.signal
}

// bump tells the window that the app's state changed, as a handler does.
func (r *revision) bump() { r.current().Set(r.current().Peek() + 1) }

// commit shows the changes made to the app's state.
func (r *revision) commit(tt *ui.Tester) {
	r.bump()
	tt.Frame()
}

// following returns read, following the app's changes.
func following[T any](r *revision, read func() T) func() T {
	return func() T {
		r.current().Get()
		return read()
	}
}

// testIcon is an icon for widgets that take one.
var testIcon = icons.Envelope

// appearance is one way the window can look: light or dark at a text scale.
type appearance struct {
	dark  bool
	scale float32
}

func (a appearance) options() ui.TesterOptions {
	return ui.TesterOptions{Dark: a.dark, Preferences: ui.Preferences{TextScale: a.scale}}
}

func (a appearance) palette() theme.Palette { return theme.For(a.dark) }

// scaled is a length at the usual text size, at this appearance's text scale.
func (a appearance) scaled(px float32) float32 { return px * a.scale }

// forEachAppearance runs fn as a subtest for light and dark at 1x, 1.25x and
// 1.5x text size.
func forEachAppearance(t *testing.T, fn func(t *testing.T, a appearance)) {
	t.Helper()
	for _, dark := range []bool{false, true} {
		for _, scale := range []float32{1, 1.25, 1.5} {
			mode := "light"
			if dark {
				mode = "dark"
			}
			t.Run(fmt.Sprintf("%s/%vx", mode, scale), func(t *testing.T) { fn(t, appearance{dark: dark, scale: scale}) })
		}
	}
}

// approx reports whether got is within tolerance of want.
func approx(got, want, tolerance float32) bool {
	d := got - want
	return d >= -tolerance && d <= tolerance
}

// lighterPixels counts the pixels inside r that are clearly lighter than bg, as
// the strokes of a white glyph are on a dark fill. Thin strokes are
// anti-aliased, so this does not ask for pure white.
func lighterPixels(tt *ui.Tester, r ui.Rect, bg s.Color) int {
	img := tt.Image()
	n := 0
	for y := int(r.Y); y < int(r.Y+r.H); y++ {
		for x := int(r.X); x < int(r.X+r.W); x++ {
			if got := img.RGBAAt(x, y); int(got.G) > int(bg.G)+40 {
				n++
			}
		}
	}
	return n
}

// near reports whether a rendered pixel is within a rounding step of a color.
func near(got color.RGBA, want s.Color) bool {
	diff := func(a, b uint8) int {
		if a > b {
			return int(a - b)
		}
		return int(b - a)
	}
	return diff(got.R, want.R) <= 2 && diff(got.G, want.G) <= 2 && diff(got.B, want.B) <= 2
}

// pixelAt returns the color of the last frame at a point. Boxes are drawn on
// whole pixels, the nearest to where the layout puts them.
func pixelAt(tt *ui.Tester, x, y float32) color.RGBA {
	return tt.Image().RGBAAt(int(math.Round(float64(x))), int(math.Round(float64(y))))
}

// menuLabels returns what the menu drawn in the window lists, "-" for a
// separator, and nil while none shows.
func menuLabels(tt *ui.Tester) []string {
	var labels []string
	for _, info := range tt.AccessAll() {
		switch info.Role {
		case ui.RoleMenuItem:
			labels = append(labels, info.Name)
		case ui.RoleSeparator:
			labels = append(labels, "-")
		}
	}
	return labels
}

// center returns the middle of a box.
func center(r ui.Rect) ui.Point { return ui.Point{X: r.X + r.W/2, Y: r.Y + r.H/2} }

// mustAccess returns what assistive technology sees under a name.
func mustAccess(t *testing.T, tt *ui.Tester, name string) ui.AccessInfo {
	t.Helper()
	info, ok := tt.AccessNamed(name)
	if !ok {
		t.Fatalf("no element named %q; texts %q", name, tt.Texts())
	}
	return info
}

func assertColor(t *testing.T, what string, got color.RGBA, want s.Color) {
	t.Helper()
	if !near(got, want) {
		t.Errorf("%s = %+v, want about %+v", what, got, want)
	}
}

// mustRole returns what assistive technology sees of the first element with a
// role and name.
func mustRole(t *testing.T, tt *ui.Tester, role ui.AccessRole, name string) ui.AccessInfo {
	t.Helper()
	info, ok := tt.AccessByRole(role, name)
	if !ok {
		t.Fatalf("no %v named %q; texts %q", role, name, tt.Texts())
	}
	return info
}
