package icons

import (
	"bytes"
	"fmt"
	"image"
	"image/color"
	"io/fs"
	"os"
	"sort"
	"strings"
	"testing"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"einfach-mail/internal/ui/theme"
)

const wantIcons = 62

func TestLicenseExists(t *testing.T) {
	data, err := os.ReadFile("assets/LICENSE")
	if err != nil {
		t.Fatalf("assets/LICENSE: %v", err)
	}
	if len(bytes.TrimSpace(data)) == 0 {
		t.Fatal("assets/LICENSE is empty")
	}
	if !bytes.Contains(data, []byte("MIT")) {
		t.Error("assets/LICENSE does not name the MIT license")
	}
}

func TestCatalogBijection(t *testing.T) {
	if len(catalog) != wantIcons {
		t.Fatalf("catalog has %d icons, want %d", len(catalog), wantIcons)
	}
	names := map[string]bool{}
	files := map[string]bool{}
	for _, e := range catalog {
		if e.name == "" || e.file == "" {
			t.Errorf("catalog entry %+v has an empty name or file", e)
		}
		if e.svg == nil {
			t.Errorf("%s has no parsed SVG", e.name)
		}
		if names[e.name] {
			t.Errorf("duplicate icon name %q", e.name)
		}
		if files[e.file] {
			t.Errorf("duplicate asset file %q", e.file)
		}
		names[e.name], files[e.file] = true, true
	}

	matches, err := fs.Glob(assetsFS, "assets/*.svg")
	if err != nil {
		t.Fatal(err)
	}
	var assets []string
	for _, m := range matches {
		assets = append(assets, strings.TrimPrefix(m, "assets/"))
	}
	var catalogued []string
	for f := range files {
		catalogued = append(catalogued, f)
	}
	sort.Strings(assets)
	sort.Strings(catalogued)
	if got, want := strings.Join(catalogued, ","), strings.Join(assets, ","); got != want {
		t.Errorf("catalog files and assets differ\ncatalog: %s\nassets:  %s", got, want)
	}
}

func TestEmbeddedSVGsSafeAndRenderable(t *testing.T) {
	forbidden := []string{"<script", "http://", "https://", "data:", "xlink:href"}
	for _, e := range catalog {
		t.Run(e.name, func(t *testing.T) {
			data, err := assetsFS.ReadFile("assets/" + e.file)
			if err != nil {
				t.Fatal(err)
			}
			if !bytes.Contains(data, []byte(`viewBox="0 0 256 256"`)) {
				t.Errorf("%s has no 256 by 256 viewBox", e.file)
			}
			for _, bad := range forbidden {
				// The SVG namespace is the one URL a vendored file may carry.
				plain := bytes.ReplaceAll(data, []byte(`xmlns="http://www.w3.org/2000/svg"`), nil)
				if bytes.Contains(plain, []byte(bad)) {
					t.Errorf("%s contains %q", e.file, bad)
				}
			}
			if missing := e.svg.Unsupported(); len(missing) != 0 {
				t.Errorf("%s has unsupported SVG features %q", e.file, missing)
			}
			if w, h := e.svg.Size(); w != 256 || h != 256 {
				t.Errorf("%s size = %vx%v, want 256x256", e.file, w, h)
			}
			if !hasInk(e.svg.Image(24, 24, color.NRGBA{A: 255})) {
				t.Errorf("%s renders no visible pixels", e.file)
			}
		})
	}
}

func hasInk(img *image.RGBA) bool {
	for i := 3; i < len(img.Pix); i += 4 {
		if img.Pix[i] != 0 {
			return true
		}
	}
	return false
}

// inkBounds returns the bounding box of the pixels that differ from the
// background, and whether there are any.
func inkBounds(img *image.RGBA, bg color.RGBA) (image.Rectangle, bool) {
	var box image.Rectangle
	found := false
	b := img.Bounds()
	for y := b.Min.Y; y < b.Max.Y; y++ {
		for x := b.Min.X; x < b.Max.X; x++ {
			if img.RGBAAt(x, y) == bg {
				continue
			}
			p := image.Rect(x, y, x+1, y+1)
			if !found {
				box, found = p, true
				continue
			}
			box = box.Union(p)
		}
	}
	return box, found
}

// renderIcon draws one icon in the theme at a text scale, as the interface
// does, and returns the frame and the background it was drawn on.
func renderIcon(svg *ui.SVG, dark bool, scale float32) (*image.RGBA, color.RGBA) {
	img, bg, _ := renderIconAt(svg, dark, scale, 0)
	return img, bg
}

// renderIconAt is renderIcon at a font size of px; zero means the body size. It
// also returns the theme's text color, which tints the icon.
func renderIconAt(svg *ui.SVG, dark bool, scale, px float32) (*image.RGBA, color.RGBA, color.RGBA) {
	var bg, text s.Color
	view := func() {
		c := ui.Current()
		p := theme.Install(false)
		bg, text = p.Content, p.Text
		// TODO(mygo 1.0): .Background(p.Content) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.Background(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
		c.Root().Style(s.Background(p.Content), s.Padding(8))
		size := px
		if size == 0 {
			size = theme.Body()
		}
		ui.Icon(svg).Style(s.FontSize(size))
	}
	tt := ui.NewTesterWith(view, 200, 120, ui.TesterOptions{
		Dark:        dark,
		Preferences: ui.Preferences{TextScale: scale},
	})
	return tt.Image(), color.RGBA{R: bg.R, G: bg.G, B: bg.B, A: 255}, color.RGBA{R: text.R, G: text.G, B: text.B, A: 255}
}

func TestRenderIconsThemesAndTextScale(t *testing.T) {
	for _, e := range catalog {
		for _, dark := range []bool{false, true} {
			name := fmt.Sprintf("%s/light", e.name)
			if dark {
				name = fmt.Sprintf("%s/dark", e.name)
			}
			t.Run(name, func(t *testing.T) {
				var prev int
				for _, scale := range []float32{1, 1.25, 1.5} {
					img, bg := renderIcon(e.svg, dark, scale)
					box, ok := inkBounds(img, bg)
					if !ok {
						t.Fatalf("scale %v: icon left every pixel at the background", scale)
					}
					// A flat icon such as More barely grows in height, so
					// compare its longer side.
					size := max(box.Dx(), box.Dy())
					if prev != 0 && size <= prev {
						t.Errorf("scale %v: icon size %d did not grow past %d", scale, size, prev)
					}
					prev = size
				}
			})
		}
	}
}

func TestIconHeightFollowsTextScale(t *testing.T) {
	base, bg := renderIcon(Envelope, false, 1)
	box, ok := inkBounds(base, bg)
	if !ok {
		t.Fatal("no icon pixels at scale 1")
	}
	for _, scale := range []float32{1.25, 1.5} {
		img, bg := renderIcon(Envelope, false, scale)
		got, ok := inkBounds(img, bg)
		if !ok {
			t.Fatalf("scale %v: no icon pixels", scale)
		}
		want := float32(box.Dy()) * scale
		if diff := float32(got.Dy()) - want; diff < -2 || diff > 2 {
			t.Errorf("scale %v: icon height %d, want about %.1f", scale, got.Dy(), want)
		}
	}
}

// TestIconsTintWithTheThemeTextColor draws each icon large enough to have solid
// pixels and checks they take the text color of the light and the dark theme,
// not a color the file carries.
func TestIconsTintWithTheThemeTextColor(t *testing.T) {
	for _, e := range catalog {
		for _, dark := range []bool{false, true} {
			t.Run(fmt.Sprintf("%s/dark=%v", e.name, dark), func(t *testing.T) {
				img, _, text := renderIconAt(e.svg, dark, 1, 96)
				if !hasPixelNear(img, text) {
					t.Errorf("no pixel of the icon has the text color %+v", text)
				}
			})
		}
	}
}

func hasPixelNear(img *image.RGBA, want color.RGBA) bool {
	near := func(a, b uint8) bool {
		d := int(a) - int(b)
		return d >= -2 && d <= 2
	}
	b := img.Bounds()
	for y := b.Min.Y; y < b.Max.Y; y++ {
		for x := b.Min.X; x < b.Max.X; x++ {
			if got := img.RGBAAt(x, y); near(got.R, want.R) && near(got.G, want.G) && near(got.B, want.B) {
				return true
			}
		}
	}
	return false
}

func TestHasPixelNearComparesWithoutWraparound(t *testing.T) {
	for _, tc := range []struct {
		name      string
		got, want uint8
		near      bool
	}{
		{"black is not white", 0x00, 0xFF, false},
		{"white is not black", 0xFF, 0x00, false},
		{"FE is not 01", 0xFE, 0x01, false},
		{"00 is not 03", 0x00, 0x03, false},
		{"equal", 0x80, 0x80, true},
		{"two below", 0x7E, 0x80, true},
		{"two above", 0x82, 0x80, true},
		{"three above", 0x83, 0x80, false},
		{"00 is near 02", 0x00, 0x02, true},
		{"FF is near FD", 0xFF, 0xFD, true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			img := image.NewRGBA(image.Rect(0, 0, 1, 1))
			img.SetRGBA(0, 0, color.RGBA{R: tc.got, G: tc.got, B: tc.got, A: 255})
			want := color.RGBA{R: tc.want, G: tc.want, B: tc.want, A: 255}
			if got := hasPixelNear(img, want); got != tc.near {
				t.Errorf("hasPixelNear(%#02x, %#02x) = %v, want %v", tc.got, tc.want, got, tc.near)
			}
		})
	}
}
