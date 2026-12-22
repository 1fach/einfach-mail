package components

import (
	"strings"
	"testing"
	"unicode/utf8"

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
		{"user info is shown, not hidden, so a look-alike host cannot pass", "https://docs.example.test@evil.example.test/a",
			LinkPreview{Scheme: "https://", UserInfo: "docs.example.test@", Host: "evil.example.test", Path: "/a"}},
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
		"empty":                    "",
		"http":                     "http://docs.example.test/a",
		"javascript":               "javascript:alert(1)",
		"data":                     "data:text/html,hi",
		"file":                     "file:///etc/hosts",
		"relative":                 "/teams/plan",
		"https without a host":     "https:///a",
		"empty mailto":             "mailto:",
		"unicode host":             "https://exаmple.test/a",
		"space in the host":        "https://docs example.test/a",
		"control character":        "https://docs.example.test/a\x00b",
		"newline":                  "https://docs.example.test/\nx",
		"right-to-left override":   "https://docs.example.test/\u202Egpj.exe",
		"zero-width space in host": "https://docs\u200B.example.test/a",
		"mailto unicode address":   "mailto:fínance@example.test",
		"mailto bad escape":        "mailto:%zz@example.test",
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

func (a *linkPillApp) view(c *ui.Context) {
	p := theme.Install(c, false)
	ui.Column(c).Fill().Background(p.Content).Children(func() {
		ui.Text(c, "Message body")
		LinkStatusPill(c, "link", a.link)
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
		tt := ui.NewTesterWith(app.view, 700, 400, a.options())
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
	tt := ui.NewTester(app.view, 700, 400)
	scheme, host, path := mustRole(t, tt, ui.RoleText, "https://"), mustRole(t, tt, ui.RoleText, "docs.example.test"), mustRole(t, tt, ui.RoleText, "/teams/plan")
	if !(scheme.Bounds.X+scheme.Bounds.W <= host.Bounds.X+0.5 && host.Bounds.X+host.Bounds.W <= path.Bounds.X+0.5) {
		t.Errorf("parts are out of order: scheme %v host %v path %v", scheme.Bounds, host.Bounds, path.Bounds)
	}
}

func TestLinkStatusPillTextKeepsItsContrastOnTheFrostedFill(t *testing.T) {
	for _, dark := range []bool{false, true} {
		p := theme.For(dark)
		fill := p.Glass.Menu.Over(p.Content)
		if got := theme.ContrastRatio(p.TextSubtle, fill); got < 4.5 {
			t.Errorf("dark=%v: quiet text %.2f:1", dark, got)
		}
		if got := theme.ContrastRatio(p.Text, fill); got < 4.5 {
			t.Errorf("dark=%v: host %.2f:1", dark, got)
		}
	}
}

func TestLinkStatusPillShowsAMailtoAddressWithoutAScheme(t *testing.T) {
	app := newLinkPillApp(t, "mailto:finance@example.test?subject=Budget")
	tt := ui.NewTester(app.view, 700, 400)
	mustRole(t, tt, ui.RoleText, "finance@example.test")
	mustRole(t, tt, ui.RoleGroup, "Link destination mailto:finance@example.test?subject=Budget")
}
