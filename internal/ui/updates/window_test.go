package updates

import (
	"strings"
	"testing"
	"time"

	"github.com/egoist/mygo/ui"

	domainshared "einfach-mail/internal/domain/shared"
	domainupdates "einfach-mail/internal/domain/updates"
	"einfach-mail/internal/ui/components"
	"einfach-mail/internal/ui/theme"
)

const syntheticNotes = "### Features\n\n" +
	"* **mail:** keep the **draft** ([abc1234](https://example.test/commit/abc1234)), refs [#12](https://example.test/issues/12)\n" +
	"* **calendar:** show the week\n\n" +
	"### Bug Fixes\n\n" +
	"* **mail:** repair the list\n"

// Each link stands alone, so a click at the start of its text lands on it.
const linkNotes = "[plain web](http://example.test/plain)\n\n" +
	"[mail me](mailto:someone@example.test)\n\n" +
	"[script link](javascript:alert(1))\n\n" +
	"[local file](file:///tmp/notes)\n\n" +
	"[relative](docs/guide.md)\n\n" +
	"[anchor](#release-notes)\n\n" +
	"* [first fix](https://example.test/commit/abc1234) kept\n\n" +
	"[safe guide](https://example.test/guide)\n"

func notesController(t *testing.T, notes domainupdates.ReleaseNotes) *Controller {
	t.Helper()
	current, _ := domainupdates.ParseVersion("1.0.0")
	next, _ := domainupdates.ParseVersion("2.0.0")
	release, err := domainupdates.NewAvailableUpdate(current, next, notes, domainshared.None[time.Time]())
	if err != nil {
		t.Fatal(err)
	}
	c := &Controller{}
	c.showRelease(release)
	return c
}

func notesTester(t *testing.T, c *Controller) *ui.Tester {
	t.Helper()
	tt := ui.NewTester(func() {
		theme.Install(components.Fixed(theme.AppearanceSystem), components.Fixed(false))
		c.BuildWindow(components.TitleBarSpec{})
	}, 520, 440)
	t.Cleanup(func() {
		tt.Close()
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

func clickLink(t *testing.T, tt *ui.Tester, text string) {
	t.Helper()
	r, ok := tt.Find(text)
	if !ok {
		t.Fatalf("no %q on screen; texts=%q", text, tt.Texts())
	}
	tt.ClickAt(ui.Point{X: r.X + 4, Y: r.Y + r.H/2})
	tt.Frame()
}

func TestReleaseNotesRenderHeadingsAndListsWithoutMarkdownSyntax(t *testing.T) {
	t.Parallel()
	ui.TakeTurn(t)
	tt := notesTester(t, notesController(t, domainupdates.SanitizeReleaseNotes(syntheticNotes)))
	all := strings.Join(tt.Texts(), "\n")
	for _, want := range []string{"Features", "Bug Fixes", "mail:", "keep the", "draft", "show the week", "abc1234", "#12"} {
		if !strings.Contains(all, want) {
			t.Fatalf("missing %q; texts=%q", want, tt.Texts())
		}
	}
	for _, syntax := range []string{"###", "**", "](", "https://example.test/commit"} {
		if strings.Contains(all, syntax) {
			t.Fatalf("Markdown syntax %q shows; texts=%q", syntax, tt.Texts())
		}
	}
	if _, ok := tt.AccessByRole(ui.RoleList, ""); !ok {
		t.Fatal("the bullets are not a list")
	}
	if _, ok := tt.AccessByRole(ui.RoleListItem, ""); !ok {
		t.Fatal("the bullets are not list items")
	}
}

func TestReleaseNotesOpenOnlyHTTPSLinks(t *testing.T) {
	t.Parallel()
	ui.TakeTurn(t)
	tt := notesTester(t, notesController(t, domainupdates.SanitizeReleaseNotes(linkNotes)))
	for _, link := range []string{"plain web", "mail me", "script link", "local file", "relative", "anchor"} {
		clickLink(t, tt, link)
	}
	if got := tt.OpenedURLs(); len(got) != 0 {
		t.Fatalf("opened %q, want none of the non-https links", got)
	}
	clickLink(t, tt, "first fix kept")
	clickLink(t, tt, "safe guide")
	want := []string{"https://example.test/commit/abc1234", "https://example.test/guide"}
	if got := tt.OpenedURLs(); strings.Join(got, " ") != strings.Join(want, " ") {
		t.Fatalf("opened %q, want %q", got, want)
	}
}

func TestNotesLinkAllowedAcceptsOnlyPlainHTTPS(t *testing.T) {
	t.Parallel()
	for link, want := range map[string]bool{
		"https://example.test/a?b=c#d":       true,
		"HTTPS://example.test/":              true,
		"":                                   false,
		"http://example.test":                false,
		"mailto:a@example.test":              false,
		"file:///etc/passwd":                 false,
		"javascript:alert(1)":                false,
		"//example.test/x":                   false,
		"docs/guide.md":                      false,
		"#top":                               false,
		"https:":                             false,
		"https:///path":                      false,
		"https://user:secret@example.test/":  false,
		"https://example.test/\nx":           false,
		"https://example.test\\@other.test/": false,
	} {
		if got := notesLinkAllowed(link); got != want {
			t.Errorf("notesLinkAllowed(%q) = %v, want %v", link, got, want)
		}
	}
}

func TestReleaseNotesLoadNoImagesAndKeepTheirMessages(t *testing.T) {
	t.Parallel()
	ui.TakeTurn(t)
	if opts := notesMarkdownOptions(nil); opts.LoadImage != nil || opts.HTML != nil {
		t.Fatal("the notes' Markdown has an image loader or an HTML builder")
	}
	c := notesController(t, domainupdates.ReleaseNotes{})
	tt := notesTester(t, c)
	if !tt.HasText("No release notes were provided.") || tt.HasText("Release notes were shortened.") {
		t.Fatalf("empty notes show %q", tt.Texts())
	}
	long := domainupdates.SanitizeReleaseNotes("### Big\n\n" + strings.Repeat("* a line of synthetic text\n", domainupdates.MaxReleaseNotesBytes/10))
	if !long.Truncated() {
		t.Fatal("synthetic notes were not shortened")
	}
	c.commit(func() { c.showRelease(notesController(t, long).noteRelease) })
	tt.Frame()
	if tt.HasText("No release notes were provided.") || !tt.HasText("Release notes were shortened.") || !tt.HasText("Big") {
		t.Fatalf("shortened notes show %q", tt.Texts())
	}
	if _, ok := tt.AccessByRole(ui.RoleScroll, "Release notes"); !ok {
		t.Fatal("the release notes lost their label")
	}
}
