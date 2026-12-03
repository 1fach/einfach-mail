package components

import (
	"image/color"
	"testing"

	"github.com/egoist/mygo/ui"
)

// testIcon is a small SVG for widgets that take an icon.
var testIcon = ui.MustParseSVG([]byte(
	`<svg xmlns="http://www.w3.org/2000/svg" viewBox="0 0 24 24" fill="none" stroke="currentColor" ` +
		`stroke-width="2"><rect x="3" y="5" width="18" height="14" rx="2"/></svg>`))

// near reports whether a rendered pixel is within a rounding step of a color.
func near(got color.RGBA, want ui.Color) bool {
	diff := func(a, b uint8) int {
		if a > b {
			return int(a - b)
		}
		return int(b - a)
	}
	return diff(got.R, want.R) <= 2 && diff(got.G, want.G) <= 2 && diff(got.B, want.B) <= 2
}

// pixelAt returns the color of the last frame at a point.
func pixelAt(tt *ui.Tester, x, y float32) color.RGBA {
	return tt.Image().RGBAAt(int(x), int(y))
}

// center returns the middle of a box.
func center(r ui.Rect) (x, y float32) { return r.X + r.W/2, r.Y + r.H/2 }

// mustAccess returns what assistive technology sees under a name.
func mustAccess(t *testing.T, tt *ui.Tester, name string) ui.AccessInfo {
	t.Helper()
	info, ok := tt.Access(name)
	if !ok {
		t.Fatalf("no element named %q; texts %q", name, tt.Texts())
	}
	return info
}

func assertColor(t *testing.T, what string, got color.RGBA, want ui.Color) {
	t.Helper()
	if !near(got, want) {
		t.Errorf("%s = %+v, want about %+v", what, got, want)
	}
}

// mustRole returns what assistive technology sees of the first element with a
// role and name.
func mustRole(t *testing.T, tt *ui.Tester, role ui.Role, name string) ui.AccessInfo {
	t.Helper()
	info, ok := tt.AccessByRole(role, name)
	if !ok {
		t.Fatalf("no %v named %q; texts %q", role, name, tt.Texts())
	}
	return info
}
