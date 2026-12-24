package components

import (
	"slices"
	"testing"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"einfach-mail/internal/ui/icons"
	"einfach-mail/internal/ui/theme"
)

// hasInkNear reports whether a pixel of the area has the color, which a glyph
// or a letter of that color has at its stroke.
func hasInkNear(tt *ui.Tester, r ui.Rect, want s.Color) bool {
	img := tt.Image()
	for y := int(r.Y); y < int(r.Y+r.H); y++ {
		for x := int(r.X); x < int(r.X+r.W); x++ {
			if near(img.RGBAAt(x, y), want) {
				return true
			}
		}
	}
	return false
}

// textBounds is where the text is drawn, wherever it sits in the tree.
func textBounds(t *testing.T, tt *ui.Tester, text string) ui.Rect {
	t.Helper()
	r, ok := tt.Find(text)
	if !ok {
		t.Fatalf("no text %q; texts %q", text, tt.Texts())
	}
	return r
}

// inkWidth is how wide the ink in the area is, so that text which grows to
// fill its row can be told by its letters.
func inkWidth(tt *ui.Tester, r ui.Rect, bg s.Color) int {
	img := tt.Image()
	first, last := -1, -1
	for x := int(r.X); x < int(r.X+r.W); x++ {
		for y := int(r.Y); y < int(r.Y+r.H); y++ {
			if !near(img.RGBAAt(x, y), bg) {
				if first < 0 {
					first = x
				}
				last = x
				break
			}
		}
	}
	if first < 0 {
		return 0
	}
	return last - first + 1
}

// inkPixels counts the pixels of the area that are not the background.
func inkPixels(tt *ui.Tester, r ui.Rect, bg s.Color) int {
	img := tt.Image()
	n := 0
	for y := int(r.Y); y < int(r.Y+r.H); y++ {
		for x := int(r.X); x < int(r.X+r.W); x++ {
			if !near(img.RGBAAt(x, y), bg) {
				n++
			}
		}
	}
	return n
}

// sampleInkWidth is the ink width of text laid out alone in the style.
func sampleInkWidth(t *testing.T, text string, look ...s.Attr) int {
	t.Helper()
	view := func() {
		ui.Column().Style(s.Padding(theme.SpaceL)).Children(func() {
			ui.Text(text).Style(look...)
		})
	}
	tt := newTester(t, view, 600, 200)
	return inkWidth(tt, textBounds(t, tt, text), theme.Light().Content)
}

func TestAvatarIsADiscOnTheDesignToneWithItsInitials(t *testing.T) {
	forEachAppearance(t, func(t *testing.T, a appearance) {
		p := a.palette()
		const label = "Ada Lovelace"
		tone := p.Avatar[avatarTone(label)]
		view := func() {
			ui.Row().Style(s.Padding(theme.SpaceL)).Children(func() { Avatar(label, theme.AvatarLarge) })
		}
		tt := newTester(t, view, 200, 120, a.options())
		disc := mustRole(t, tt, ui.RoleImage, label).Bounds
		if !approx(disc.W, a.scaled(theme.AvatarLarge), 1) || !approx(disc.H, disc.W, 0.5) {
			t.Errorf("disc is %vx%v, want %v square", disc.W, disc.H, a.scaled(theme.AvatarLarge))
		}
		assertColor(t, "fill is the tone's", pixelAt(tt, disc.X+disc.W/2, disc.Y+4), tone.Fill)
		assertColor(t, "hairline border", pixelAt(tt, disc.X+disc.W/2, disc.Y), p.Divider.Over(tone.Fill))
		if !hasInkNear(tt, disc, tone.Ink) {
			t.Errorf("no initials in the tone's ink %+v", tone.Ink)
		}
		if corner := pixelAt(tt, disc.X, disc.Y); !near(corner, p.Content) {
			t.Errorf("corner = %+v, want the surface behind a round disc", corner)
		}
	})
}

func TestAvatarToneFollowsTheNameAndNotTheCase(t *testing.T) {
	if avatarTone("Ada Lovelace") != avatarTone("ada lovelace") {
		t.Error("the same name in another case changed tone")
	}
	seen := map[int]bool{}
	for _, name := range []string{"Ada", "Grace", "Linus", "Margaret", "Dennis", "Barbara", "Ken", "Edsger"} {
		tone := avatarTone(name)
		if tone < 0 || tone >= theme.AvatarToneCount {
			t.Fatalf("%s has tone %d outside the palette", name, tone)
		}
		seen[tone] = true
	}
	if len(seen) < 3 {
		t.Errorf("eight names share %d tones, want them spread", len(seen))
	}
}

func TestAvatarInitialsFollowTheDesignSizes(t *testing.T) {
	for size, want := range map[float32]float32{22: 10, 28: 11, 32: 12, 40: 14, 64: 22} {
		if got := avatarInitialsSize(size); got != want {
			t.Errorf("initials of a %v px avatar are %v px, want %v", size, got, want)
		}
	}
	for label, want := range map[string]string{"Ada Lovelace": "AL", "grace": "G", "  ": "?", "Mary Ann Smith": "MS", "42 apples": "4A"} {
		if got := avatarInitials(label); got != want {
			t.Errorf("initials of %q = %q, want %q", label, got, want)
		}
	}
}

// captionGlyphs draws the caption glyphs as the design does, in the same
// 46 by 44 cells at the right edge as the real buttons.
func captionGlyphs(t *testing.T, a appearance, glyphs ...*ui.SVG) *ui.Tester {
	p := a.palette()
	view := func() {
		ui.Row().Style(s.Position(s.Absolute), s.Top(0), s.Right(0)).Children(func() {
			for _, glyph := range glyphs {
				ui.Row().Style(
					s.Width(theme.Length(theme.CaptionButtonWidth)), s.Height(theme.Length(theme.TitleBarHeight)),
					s.Align(s.Center), s.Background(p.Chrome),
				).Children(func() {
					ui.Icon(glyph).Style(s.FontSize(theme.Length(11)), s.TextColor(p.Text), s.Margin(0, s.AutoMargin))
				})
			}
		})
	}
	return newTester(t, view, 900, 300, a.options())
}

func TestTitleBarCaptionGlyphsAreTheDesignDrawingsAt11Px(t *testing.T) {
	forEachAppearance(t, func(t *testing.T, a appearance) {
		// Cells are whole pixels only at the usual text size.
		if a.scale != 1 {
			return
		}
		for _, tc := range []struct {
			maximized bool
			names     []string
			glyphs    []*ui.SVG
		}{
			{false, []string{"Minimize", "Maximize", "Close"}, []*ui.SVG{icons.WindowMinimize, icons.WindowMaximize, icons.WindowClose}},
			{true, []string{"Minimize", "Restore", "Close"}, []*ui.SVG{icons.WindowMinimize, icons.WindowRestore, icons.WindowClose}},
		} {
			app := newTitleBarApp(tc.maximized)
			tt := newTester(t, app.view, 900, 300, a.options())
			want := captionGlyphs(t, a, tc.glyphs...)
			for i, name := range tc.names {
				button := mustRole(t, tt, ui.RoleButton, name).Bounds
				// The bar's hairline runs over the bottom row of pixels.
				button.H--
				cell := ui.Rect{X: 900 - a.scaled(theme.CaptionButtonWidth)*float32(len(tc.names)-i), Y: 0, W: button.W, H: button.H}
				if !slices.Equal(glyphPixels(tt, button), glyphPixels(want, cell)) {
					t.Errorf("maximized=%v: the %s glyph is not the design drawing at 11 px", tc.maximized, name)
				}
			}
		}
	})
}

func TestTitleBarTitleIs13PxSemibold(t *testing.T) {
	app := newTitleBarApp(false)
	tt := newTester(t, app.view, 900, 300)
	got := inkWidth(tt, textBounds(t, tt, "Mail"), theme.Light().Chrome)
	want := sampleInkWidth(t, "Mail", s.FontSize(theme.Label), s.FontWeight(s.Semibold), s.TextColor(theme.Light().Text))
	if got != want {
		t.Errorf("the title's letters are %d px wide, want %d, those of 13 px Semibold", got, want)
	}
}

func TestTitleBarHairlineIsAnOverlayAndTheButtonsKeepWholePixels(t *testing.T) {
	forEachAppearance(t, func(t *testing.T, a appearance) {
		p := a.palette()
		app := newTitleBarApp(false)
		tt := newTester(t, app.view, 900, 300, a.options())
		bar := mustRole(t, tt, ui.RoleBanner, "Window title bar").Bounds
		assertColor(t, "bottom hairline", pixelAt(tt, 450, bar.H-1), p.Divider.Over(p.Chrome))
		assertColor(t, "below the bar", pixelAt(tt, 450, bar.H+4), p.Content)
		for _, name := range []string{"Minimize", "Maximize", "Close"} {
			b := mustRole(t, tt, ui.RoleButton, name).Bounds
			if b.Y != 0 || !approx(b.H, bar.H, 0) {
				t.Errorf("%s spans y %v to %v, want the bar's whole %v px", name, b.Y, b.Y+b.H, bar.H)
			}
		}
	})
}

func TestAppRailTilesSitOnWholePixels(t *testing.T) {
	app := &railApp{selected: "mail"}
	tt := newTester(t, app.view, 600, 400)
	for _, name := range []string{"Mail", "Calendar", "Address Book", "Settings"} {
		b := mustRole(t, tt, ui.RoleButton, name).Bounds
		if b.X != 8 || b.W != theme.AppRailItemSize {
			t.Errorf("%s tile is at x %v, %v wide, want x 8 and %v wide", name, b.X, b.W, theme.AppRailItemSize)
		}
	}
}

func TestAppRailTileCornersAreRounded10Px(t *testing.T) {
	app := &railApp{selected: "mail"}
	p := theme.Light()
	tt := newTester(t, app.view, 600, 400)
	b := mustRole(t, tt, ui.RoleButton, "Mail").Bounds
	assertColor(t, "the tile's corner is cut", pixelAt(tt, b.X, b.Y), p.Chrome)
	assertColor(t, "the tile inside the corner", pixelAt(tt, b.X+b.W/2, b.Y+3), p.Primary)
	assertColor(t, "a point on the 10 px arc", pixelAt(tt, b.X+3, b.Y+3), p.Primary)
}

func TestAppRailUnreadDotIsCutOutOfTheTileByARingWithNoHalo(t *testing.T) {
	forEachAppearance(t, func(t *testing.T, a appearance) {
		p := a.palette()
		for _, selected := range []bool{false, true} {
			id := "calendar"
			if selected {
				id = "mail"
			}
			app := &railApp{unread: true, selected: id}
			tt := newTester(t, app.view, 600, 400, a.options())
			mail := mustRole(t, tt, ui.RoleButton, "Mail, unread").Bounds
			// The ring is 12 px wide, 5 px under the tile's top and 4 px from its
			// right edge.
			cx, cy := mail.X+mail.W-a.scaled(4)-6, mail.Y+a.scaled(5)+6
			ring, dot := p.Chrome, p.Primary
			tile := p.Chrome
			if selected {
				ring, dot, tile = p.Primary, p.OnPrimary, p.Primary
			}
			assertColor(t, "dot", pixelAt(tt, cx, cy), dot)
			assertColor(t, "ring beside the dot", pixelAt(tt, cx+5, cy), ring)
			assertColor(t, "ring above the dot", pixelAt(tt, cx, cy-5), ring)
			// The ring's outermost pixels and the one beyond them are the bare
			// tile. A border drawn around the dot leaves a faint halo on the
			// edge of the ring.
			for _, out := range []float32{6, 7} {
				assertColor(t, "tile left of the ring", pixelAt(tt, cx-a.scaled(out), cy), tile)
			}
			for _, out := range []float32{5, 6} {
				assertColor(t, "tile below the ring", pixelAt(tt, cx, cy+a.scaled(out)), tile)
			}
		}
	})
}

func TestNavItemSelectedLabelAndCountAreSemiboldAndAccented(t *testing.T) {
	forEachAppearance(t, func(t *testing.T, a appearance) {
		p := a.palette()
		selected := &navApp{selected: "inbox", unread: 12}
		resting := &navApp{selected: "drafts", unread: 12}
		on := newTester(t, selected.view, 320, 240, a.options())
		off := newTester(t, resting.view, 320, 240, a.options())

		selectedFill := p.ListActive.Over(p.Content)
		onLabel := textBounds(t, on, "Inbox")
		if got, rest := inkWidth(on, onLabel, selectedFill), inkWidth(off, textBounds(t, off, "Inbox"), p.Content); got <= rest {
			t.Errorf("the selected label's letters are %d px wide and the resting one's %d, want the selected one in Semibold", got, rest)
		}
		onCount := textBounds(t, on, "12")
		offCount := textBounds(t, off, "12")
		if got, rest := inkPixels(on, onCount, selectedFill), inkPixels(off, offCount, p.Content); got <= rest {
			t.Errorf("the selected count draws %d ink pixels and the resting one %d, want the selected one Semibold", got, rest)
		}
		if !hasInkNear(on, onCount, p.TextAccent) {
			t.Errorf("the selected count has no accent ink %+v", p.TextAccent)
		}
		if !hasInkNear(off, offCount, p.TextSubtle) {
			t.Errorf("the resting count has no subtle ink %+v", p.TextSubtle)
		}
	})
}

func TestNavItemLayoutIsTheDesignRow(t *testing.T) {
	app := &navApp{selected: "inbox", unread: 7}
	tt := newTester(t, app.view, 320, 240)
	row := mustAccess(t, tt, "Inbox, 7 unread").Bounds
	label := textBounds(t, tt, "Inbox")
	count := textBounds(t, tt, "7")
	// 12 px of padding, an 18 px glyph and a 10 px gap come before the label.
	if want := row.X + 12 + 18 + 10; !approx(label.X, want, 0.6) {
		t.Errorf("the label starts at %v, want %v", label.X, want)
	}
	if want := row.X + row.W - 10; !approx(count.X+count.W, want, 0.6) {
		t.Errorf("the count ends at %v, want %v: 10 px of end padding", count.X+count.W, want)
	}
}

func TestNavItemGlyphIsMutedUnlessItHasItsOwnHue(t *testing.T) {
	forEachAppearance(t, func(t *testing.T, a appearance) {
		p := a.palette()
		view := func() {
			ui.Column().Style(s.Width(280), s.Padding(theme.SpaceS)).Children(func() {
				NavItem(NavItemSpec{ID: "plain", Label: Fixed("Plain"), Icon: icons.Folder})
				NavItem(NavItemSpec{ID: "hued", Label: Fixed("Hued"), Icon: icons.Folder, IconColor: p.Folder.Drafts})
			})
		}
		tt := newTester(t, view, 320, 160, a.options())
		plain := mustAccess(t, tt, "Plain").Bounds
		hued := mustAccess(t, tt, "Hued").Bounds
		glyph := func(r ui.Rect) ui.Rect { return ui.Rect{X: r.X + 12, Y: r.Y, W: 18, H: r.H} }
		if !hasInkNear(tt, glyph(plain), p.TextMuted) {
			t.Errorf("an untinted glyph is not in the muted text color %+v", p.TextMuted)
		}
		if !hasInkNear(tt, glyph(hued), p.Folder.Drafts) {
			t.Errorf("a tinted glyph is not in its hue %+v", p.Folder.Drafts)
		}
	})
}
