package components

import (
	"fmt"
	"image"
	"image/color"
	"strings"
	"testing"
	"unicode/utf8"

	"github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"einfach-mail/internal/ui/theme"
)

func TestFormatLinkPreviewSplitsSchemeHostAndPath(t *testing.T) {
	tests := []struct {
		name string
		raw  string
		want LinkPreview
	}{
		{"https with a path", "https://docs.example.test/teams/plan", LinkPreview{Scheme: "https://", Host: "docs.example.test", Path: "/teams/plan"}},
		{"bare host", "https://docs.example.test", LinkPreview{Scheme: "https://", Host: "docs.example.test"}},
		{"port stays with the host", "https://docs.example.test:8443/a", LinkPreview{Scheme: "https://", Host: "docs.example.test:8443", Path: "/a"}},
		{"query and fragment stay in the quiet part", "https://docs.example.test/a?view=1#top", LinkPreview{Scheme: "https://", Host: "docs.example.test", Path: "/a?view=1#top"}},
		{"upper-case scheme is still https", "HTTPS://docs.example.test/a", LinkPreview{Scheme: "https://", Host: "docs.example.test", Path: "/a"}},
		{"host is lower-cased", "https://Docs.Example.TEST/A", LinkPreview{Scheme: "https://", Host: "docs.example.test", Path: "/A"}},
		{"a host past the limit is cut at its start so its domain stays whole",
			"https://accounts.bank.example.test.secure-login-secure-login-evil.example.test/a",
			LinkPreview{Scheme: "https://", Host: "…est.secure-login-secure-login-evil.example.test", Path: "/a"}},
		{"mailto address", "mailto:finance@example.test", LinkPreview{Scheme: "mailto:", Host: "finance@example.test"}},
		{"mailto keeps its query quiet", "mailto:finance@example.test?subject=Budget", LinkPreview{Scheme: "mailto:", Host: "finance@example.test", Path: "?subject=Budget"}},
		{"mailto percent-encoding is decoded for the address", "mailto:finance%40example.test", LinkPreview{Scheme: "mailto:", Host: "finance@example.test"}},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			got, ok := FormatLinkPreview(tc.raw)
			if !ok || got != tc.want {
				t.Errorf("FormatLinkPreview(%q) = %+v, %v; want %+v", tc.raw, got, ok, tc.want)
			}
		})
	}
}

func TestFormatLinkPreviewRefusesDestinationsItCannotShowHonestly(t *testing.T) {
	for name, raw := range map[string]string{
		"empty":                     "",
		"http":                      "http://docs.example.test/a",
		"javascript":                "javascript:alert(1)",
		"data":                      "data:text/html,hi",
		"file":                      "file:///etc/hosts",
		"relative":                  "/teams/plan",
		"https without a host":      "https:///a",
		"user info":                 "https://docs.example.test@evil.example.test/a",
		"user info with a password": "https://name:secret@evil.example.test/a",
		"empty user info":           "https://@evil.example.test/a",
		"port without a host":       "https://:443/a",
		"empty port":                "https://docs.example.test:/a",
		"port out of range":         "https://docs.example.test:99999/a",
		"port zero":                 "https://docs.example.test:0/a",
		"empty mailto":              "mailto:",
		"unicode host":              "https://exаmple.test/a",
		"space in the host":         "https://docs example.test/a",
		"control character":         "https://docs.example.test/a\x00b",
		"newline":                   "https://docs.example.test/\nx",
		"right-to-left override":    "https://docs.example.test/\u202Egpj.exe",
		"zero-width space in host":  "https://docs\u200B.example.test/a",
		"mailto unicode address":    "mailto:fínance@example.test",
		"mailto bad escape":         "mailto:%zz@example.test",
	} {
		t.Run(name, func(t *testing.T) {
			if got, ok := FormatLinkPreview(raw); ok {
				t.Errorf("FormatLinkPreview(%q) = %+v, want it refused", raw, got)
			}
		})
	}
}

func TestFormatLinkPreviewCutsALongPathInTheMiddleKeepingItsEnd(t *testing.T) {
	const limit = linkPreviewMaxPath
	exact := "/" + strings.Repeat("a", limit-1)
	over := "/" + strings.Repeat("a", limit)
	long := "/teams/finance/planning/2027/q1/review/" + strings.Repeat("x", 40) + "/budget-review-notes?view=comments"

	got, _ := FormatLinkPreview("https://docs.example.test" + exact)
	if got.Path != exact {
		t.Errorf("a path of exactly %d characters was cut: %q", limit, got.Path)
	}
	got, _ = FormatLinkPreview("https://docs.example.test" + over)
	if n := utf8.RuneCountInString(got.Path); n != limit || !strings.Contains(got.Path, "…") {
		t.Errorf("a path one past the limit = %q (%d characters), want %d with an ellipsis", got.Path, n, limit)
	}
	got, _ = FormatLinkPreview("https://docs.example.test" + long)
	if !strings.HasPrefix(got.Path, "/teams/") || !strings.HasSuffix(got.Path, "review-notes?view=comments") || !strings.Contains(got.Path, "…") {
		t.Errorf("long path = %q, want its start and its last segment around an ellipsis", got.Path)
	}
	if got.Host != "docs.example.test" {
		t.Errorf("host = %q: the host is never cut", got.Host)
	}
}

type linkPillApp struct{ link LinkPreview }

func (a *linkPillApp) view() {
	p := theme.Of()
	ui.Column().Style(style.Width(style.Fill), style.Height(style.Fill), style.Background(p.Content)).Children(func() {
		ui.Text("Message body")
		LinkStatusPill("link", Fixed(a.link))
	})
}

func newLinkPillApp(t *testing.T, raw string) *linkPillApp {
	t.Helper()
	link, ok := FormatLinkPreview(raw)
	if !ok {
		t.Fatalf("test link %q is refused", raw)
	}
	return &linkPillApp{link: link}
}

func TestLinkStatusPillIsAFrostedPillAtTheBottomLeft(t *testing.T) {
	forEachAppearance(t, func(t *testing.T, a appearance) {
		p := a.palette()
		app := newLinkPillApp(t, "https://docs.example.test/teams/plan")
		tt := newTester(t, app.view, 700, 400, a.options())
		pill := mustRole(t, tt, ui.RoleGroup, "Link destination https://docs.example.test/teams/plan").Bounds

		if !approx(pill.X, linkPillInset, 1) || !approx(400-(pill.Y+pill.H), linkPillInset, 1) {
			t.Errorf("pill at %v, want %v px from the left and bottom edges", pill, float32(linkPillInset))
		}
		if !approx(pill.H, a.scaled(linkPillHeight), 1) {
			t.Errorf("pill height = %v, want %v", pill.H, a.scaled(linkPillHeight))
		}
		assertColor(t, "frosted fill", pixelAt(tt, pill.X+pill.W/2, pill.Y+3), p.Glass.Menu.Over(p.Content))
	})
}

func TestLinkStatusPillShowsTheHostApartFromTheQuietParts(t *testing.T) {
	app := newLinkPillApp(t, "https://docs.example.test/teams/plan")
	tt := newTester(t, app.view, 700, 400)
	scheme, host, path := mustRole(t, tt, ui.RoleText, "https://"), mustRole(t, tt, ui.RoleText, "docs.example.test"), mustRole(t, tt, ui.RoleText, "/teams/plan")
	if !(scheme.Bounds.X+scheme.Bounds.W <= host.Bounds.X+0.5 && host.Bounds.X+host.Bounds.W <= path.Bounds.X+0.5) {
		t.Errorf("parts are out of order: scheme %v host %v path %v", scheme.Bounds, host.Bounds, path.Bounds)
	}
}

func TestLinkStatusPillEdgeIsVisibleOverTheReadingPane(t *testing.T) {
	forEachAppearance(t, func(t *testing.T, a appearance) {
		p := a.palette()
		app := newLinkPillApp(t, "https://docs.example.test/teams/plan")
		tt := newTester(t, app.view, 700, 400, a.options())
		pill := mustRole(t, tt, ui.RoleGroup, "Link destination https://docs.example.test/teams/plan").Bounds
		fill := p.Glass.Menu.Over(p.Content)

		edge := pixelAt(tt, pill.X, pill.Y+pill.H/2)
		assertColor(t, "pill edge", edge, p.Glass.Edge.Over(fill))
		if edge == pixelAt(tt, pill.X+pill.W/2, pill.Y+3) {
			t.Errorf("the pill edge %v is the fill: it has no visible edge", edge)
		}
	})
}

// widthOf returns the drawn width of the text with the given name when the
// pill is built in a window w px wide.
func widthOf(t *testing.T, a appearance, raw string, w float32, name string) float32 {
	t.Helper()
	tt := newTester(t, newLinkPillApp(t, raw).view, w, 400, a.options())
	return mustRole(t, tt, ui.RoleText, name).Bounds.W
}

// narrowPanes are the pane widths, at each text scale, where a long link no
// longer fits beside its host.
var narrowPanes = []struct {
	scale float32
	panes []float32
}{
	{1, []float32{300, 360, 420}},
	{1.5, []float32{300, 360, 420, 520}},
}

func TestLinkStatusPillKeepsTheHostWholeWhileThePathYields(t *testing.T) {
	const host = "docs.example.test"
	long := "https://" + host + "/teams/finance/planning/2027/q1/review/budget-review-notes?view=comments"
	link, _ := FormatLinkPreview(long)
	for _, dark := range []bool{false, true} {
		for _, group := range narrowPanes {
			a := appearance{dark: dark, scale: group.scale}
			wide := newTester(t, newLinkPillApp(t, long).view, 1800, 400, a.options())
			wideHost := mustRole(t, wide, ui.RoleText, host).Bounds
			widePath := mustRole(t, wide, ui.RoleText, link.Path).Bounds
			wideScheme := mustRole(t, wide, ui.RoleText, "https://").Bounds
			for _, pane := range group.panes {
				name := fmt.Sprintf("dark=%v %vx in %v px", dark, group.scale, pane)
				tt := newTester(t, newLinkPillApp(t, long).view, pane, 400, a.options())
				got := mustRole(t, tt, ui.RoleText, host).Bounds

				// Not one pixel of the host may be given up: it is as wide as
				// the whole host and draws the same pixels.
				if got.W < wideHost.W {
					t.Errorf("%s: host drawn %v px wide, want its natural %v", name, got.W, wideHost.W)
				}
				if got.X != wideHost.X || got.Y != wideHost.Y {
					t.Errorf("%s: host at %v, want %v", name, got, wideHost)
				}
				if !samePixels(tt.Image(), wide.Image(), wideHost) {
					t.Errorf("%s: the host is not drawn whole", name)
				}
				if s := mustRole(t, tt, ui.RoleText, "https://").Bounds; s.W < wideScheme.W {
					t.Errorf("%s: scheme drawn %v px wide, want its natural %v", name, s.W, wideScheme.W)
				}
				if p := mustRole(t, tt, ui.RoleText, link.Path).Bounds; p.W >= widePath.W {
					t.Errorf("%s: path drawn %v px wide, want it cut from its %v", name, p.W, widePath.W)
				}
			}
		}
	}
}

// samePixels reports whether two frames draw the same pixels in r.
func samePixels(a, b *image.RGBA, r ui.Rect) bool {
	for y := int(r.Y); y < int(r.Y+r.H); y++ {
		for x := int(r.X); x < int(r.X+r.W); x++ {
			if a.RGBAAt(x, y) != b.RGBAAt(x, y) {
				return false
			}
		}
	}
	return true
}

func TestLinkStatusPillKeepsTheTrailingDomainOfAStuffedHostVisible(t *testing.T) {
	raw := "https://accounts.bank.example.test.secure-login-secure-login-secure-login-evil.example.test/a"
	link, ok := FormatLinkPreview(raw)
	if !ok || !strings.HasPrefix(link.Host, "…") || !strings.HasSuffix(link.Host, "-evil.example.test") {
		t.Fatalf("host = %q (%v), want it cut at its start behind an ellipsis, keeping evil.example.test", link.Host, ok)
	}
	natural := widthOf(t, appearance{scale: 1}, raw, 1600, link.Host)
	if got := widthOf(t, appearance{scale: 1}, raw, 700, link.Host); !approx(got, natural, 0.5) {
		t.Errorf("stuffed host drawn %v px wide in a 700 px pane, want its natural %v so its domain stays visible", got, natural)
	}
}

func TestLinkStatusPillShowsAMailtoDestination(t *testing.T) {
	app := newLinkPillApp(t, "mailto:finance@example.test?subject=Budget")
	tt := newTester(t, app.view, 700, 400)
	mustRole(t, tt, ui.RoleText, "finance@example.test")
	mustRole(t, tt, ui.RoleGroup, "Link destination mailto:finance@example.test?subject=Budget")
}

// isInk reports whether a pixel is text, not the pill fill behind it, in light
// and dark alike.
func isInk(got color.RGBA, fill style.Color) bool {
	diff := func(a, b uint8) int {
		if a > b {
			return int(a - b)
		}
		return int(b - a)
	}
	return diff(got.R, fill.R)+diff(got.G, fill.G)+diff(got.B, fill.B) > 150
}

// inkNear reports whether a pixel or the one on either side of it is text.
// Glyphs sit at fractions of a pixel, so the same text drawn at another place
// can put the edge of a stroke one pixel over.
func inkNear(img *image.RGBA, x, y int, fill style.Color) bool {
	return isInk(img.RGBAAt(x-1, y), fill) || isInk(img.RGBAAt(x, y), fill) || isInk(img.RGBAAt(x+1, y), fill)
}

// tailInkMatch returns the share of the text pixels in the last tail px of the
// host drawn in a wide pane that the host drawn in a pane of the given width
// draws as well, at the best shift of the whole image. Text at the end of the
// host matches; any other text there does not.
func tailInkMatch(t *testing.T, a appearance, raw, host string, pane float32, tail float32) float32 {
	t.Helper()
	p := a.palette()
	fill := p.Glass.Menu.Over(p.Content)
	whole := newTester(t, newLinkPillApp(t, raw).view, 1800, 400, a.options())
	narrow := newTester(t, newLinkPillApp(t, raw).view, pane, 400, a.options())
	w, n := mustRole(t, whole, ui.RoleText, host).Bounds, mustRole(t, narrow, ui.RoleText, host).Bounds
	wi, ni := whole.Image(), narrow.Image()
	var best float32
	for shift := -6; shift <= 6; shift++ {
		ink, hit := 0, 0
		for dy := 0; dy < int(w.H); dy++ {
			for dx := 1; dx <= int(tail); dx++ {
				if !isInk(wi.RGBAAt(int(w.X+w.W)-dx, int(w.Y)+dy), fill) {
					continue
				}
				ink++
				if inkNear(ni, int(n.X+n.W)-dx+shift, int(n.Y)+dy, fill) {
					hit++
				}
			}
		}
		best = max(best, float32(hit)/float32(ink))
	}
	return best
}

func TestLinkStatusPillCutsAHostThatCannotFitAtItsStartInANarrowPane(t *testing.T) {
	raw := "https://accounts.bank.example.test.secure-login-secure-login-secure-login-evil.example.test/teams/finance/planning/2027/q1/review"
	link, ok := FormatLinkPreview(raw)
	if !ok {
		t.Fatal("link refused")
	}
	for _, dark := range []bool{false, true} {
		for _, tc := range []struct {
			scale float32
			pane  float32
		}{{1, 300}, {1, 360}, {1.5, 300}, {1.5, 420}} {
			a := appearance{dark: dark, scale: tc.scale}
			name := fmt.Sprintf("dark=%v %vx in %v px", dark, tc.scale, tc.pane)
			tail := widthOf(t, a, "https://evil.example.test/a", 1800, "evil.example.test")
			tt := newTester(t, newLinkPillApp(t, raw).view, tc.pane, 400, a.options())
			pill := mustRole(t, tt, ui.RoleGroup, "Link destination "+link.String()).Bounds
			host := mustRole(t, tt, ui.RoleText, link.Host).Bounds
			if host.X+host.W > pill.X+pill.W {
				t.Errorf("%s: host ends at %v, past the pill's end %v", name, host.X+host.W, pill.X+pill.W)
			}
			if got := tailInkMatch(t, a, raw, link.Host, tc.pane, tail); got < 0.99 {
				t.Errorf("%s: only %.0f%% of the host's last %v px match the end of the real host, want its trailing domain drawn whole", name, got*100, tail)
			}
		}
	}
}

func TestLinkStatusPillFollowsTheLinkUnderThePointer(t *testing.T) {
	first, _ := FormatLinkPreview("https://docs.example.test/plan")
	second, _ := FormatLinkPreview("mailto:finance@example.test")
	link := ui.NewSignal(first)
	tt := newTester(t, func() { LinkStatusPill("link", link.Get) }, 700, 400)
	mustRole(t, tt, ui.RoleGroup, "Link destination https://docs.example.test/plan")
	link.Set(second)
	tt.Frame()
	mustRole(t, tt, ui.RoleGroup, "Link destination mailto:finance@example.test")
	if tt.HasText("/plan") || tt.HasText("docs.example.test") {
		t.Errorf("texts %q keep parts of the link before", tt.Texts())
	}
}
