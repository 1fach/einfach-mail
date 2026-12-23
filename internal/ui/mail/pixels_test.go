package mail

import (
	"bytes"
	"image"
	"image/color"
	"testing"
	"time"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	domainmail "einfach-mail/internal/domain/mail"
	domainshared "einfach-mail/internal/domain/shared"
	"einfach-mail/internal/ui/theme"
)

// hasColorIn reports whether any pixel of r is within tol of want on every
// channel.
func hasColorIn(tt *ui.Tester, r ui.Rect, want s.Color, tol int) bool {
	img := tt.Image()
	near := func(a, b uint8) bool {
		d := int(a) - int(b)
		if d < 0 {
			d = -d
		}
		return d <= tol
	}
	for y := int(r.Y); y < int(r.Y+r.H); y++ {
		for x := int(r.X); x < int(r.X+r.W); x++ {
			got := img.RGBAAt(x, y)
			if near(got.R, want.R) && near(got.G, want.G) && near(got.B, want.B) {
				return true
			}
		}
	}
	return false
}

func TestOnlyAnUnreadRowDrawsTheUnreadDot(t *testing.T) {
	h := newMailTestHarness(t, allMailCapabilities())
	none := domainshared.None[domainmail.FollowUpFlagStatus]()
	unread := makeTestMessage(h.inboxRef, "u1", "Alice", "alice@example.test", "Unread note", "Preview", h.now.Add(-time.Hour), domainmail.ReadStateUnread, none)
	read := makeTestMessage(h.inboxRef, "r1", "Bob", "bob@example.test", "Read note", "Preview", h.now.Add(-2*time.Hour), domainmail.ReadStateRead, none)
	for _, m := range []domainmail.Message{unread, read} {
		h.cache.SeedMessage(m, domainshared.None[domainmail.MessageBody]())
	}
	tt := newTester(t, h.renderShell, 1600, 900)
	t.Cleanup(h.view.Close)
	h.waitSynced(t, tt)

	p := theme.Light()
	leading := func(row string) ui.Rect {
		info, ok := tt.AccessNamed(row)
		if !ok {
			t.Fatalf("row %q is not shown; texts=%q", row, tt.Texts())
		}
		return ui.Rect{X: info.Bounds.X, Y: info.Bounds.Y, W: 28, H: info.Bounds.H}
	}
	if !hasColorIn(tt, leading("Alice <alice@example.test>. Unread note"), p.Primary, 6) {
		t.Error("the unread row draws no dot in the primary color")
	}
	if hasColorIn(tt, leading("Bob <bob@example.test>. Read note"), p.Primary, 6) {
		t.Error("a read row draws the unread dot")
	}
}

func TestFolderRowIconsAreTintedWithTheirHue(t *testing.T) {
	h := newMailTestHarness(t, allMailCapabilities())
	tt := newTester(t, h.renderShell, 1600, 900)
	t.Cleanup(h.view.Close)
	h.waitSynced(t, tt)

	p := theme.Light()
	for _, tc := range []struct {
		row  string
		want s.Color
	}{
		{"Drafts, 1 unread", p.Folder.Drafts},
		{"Sent Items", p.Folder.Sent},
		{"Junk Email, 2 unread", p.Folder.Junk},
		{"Deleted Items", p.Folder.Deleted},
		{"Projects, 1 unread", p.Folder.Custom},
	} {
		info, ok := accessNamed(tt, tc.row)
		if !ok {
			t.Fatalf("folder row %q is not shown", tc.row)
		}
		icon := ui.Rect{X: info.Bounds.X, Y: info.Bounds.Y, W: 44, H: info.Bounds.H}
		if !hasColorIn(tt, icon, tc.want, 10) {
			t.Errorf("%s: no icon pixel in its hue", tc.row)
		}
	}
}

func cropPixels(img *image.RGBA, r image.Rectangle) []byte {
	var buf bytes.Buffer
	for y := r.Min.Y; y < r.Max.Y; y++ {
		off := img.PixOffset(r.Min.X, y)
		buf.Write(img.Pix[off : off+4*r.Dx()])
	}
	return buf.Bytes()
}

func TestSyncGlyphTurnsWhileASyncRunsAndHoldsStillOtherwise(t *testing.T) {
	for _, running := range []bool{false, true} {
		h := newMailTestHarness(t, allMailCapabilities())
		tt := newTester(t, h.renderShell, 1600, 900)
		t.Cleanup(h.view.Close)
		h.waitSynced(t, tt)
		if running {
			h.view.commit(func() { h.view.syncStatus = syncSyncing })
		}
		tt.Frame()
		info, ok := tt.AccessByRole(ui.RoleButton, syncLabel)
		if !ok {
			t.Fatal("no Sync button")
		}
		b := info.Bounds
		area := image.Rect(int(b.X), int(b.Y), int(b.X+b.W), int(b.Y+b.H))
		before := cropPixels(tt.Image(), area)
		tt.Advance(250 * time.Millisecond)
		tt.Frame()
		after := cropPixels(tt.Image(), area)
		if changed := !bytes.Equal(before, after); changed != running {
			t.Errorf("syncing=%v: the Sync glyph changed between frames = %v", running, changed)
		}
	}
}

func TestKeyboardFocusOnABodyLinkShowsItsDestinationInThePill(t *testing.T) {
	_, tt := htmlLinksHarness(t, 3)
	for i := 0; i < 60 && !linkPillShown(tt, "site001.example.test"); i++ {
		tt.Key(0, ui.KeyTab)
	}
	if !linkPillShown(tt, "site001.example.test") {
		t.Fatalf("tabbing to the first link never shows its pill; texts=%q", tt.Texts())
	}
}

// contrastAt is the contrast between the drawn pixel at x, y and bg.
func contrastAt(img *image.RGBA, x, y int, bg color.RGBA) float64 {
	got := img.RGBAAt(x, y)
	return theme.ContrastRatio(s.RGB(got.R, got.G, got.B), s.RGB(bg.R, bg.G, bg.B))
}

// outlineContrast is above what the app's divider colour has against a pane,
// and well below what the outline of a control has.
const outlineContrast = 1.6

func TestFolderOptionsButtonsAreQuietUntilUsed(t *testing.T) {
	for name, dark := range map[string]bool{"light": false, "dark": true} {
		t.Run(name, func(t *testing.T) {
			h := newMailTestHarness(t, allMailCapabilities())
			tt := newTester(t, h.renderShell, 1600, 900, ui.TesterOptions{Dark: dark})
			t.Cleanup(h.view.Close)
			h.waitSynced(t, tt)

			const label = "Options for Sent Items"
			info, ok := accessNamed(tt, label)
			if !ok {
				t.Fatal("no options button")
			}
			b := info.Bounds
			left, top, right, bottom := int(b.X), int(b.Y), int(b.X+b.W), int(b.Y+b.H)
			midX, midY := (left+right)/2, (top+bottom)/2
			p := theme.Light()
			if dark {
				p = theme.Dark()
			}

			rest := tt.Image()
			pane := rest.RGBAAt(right+2, midY)
			for _, at := range []image.Point{{X: left, Y: midY}, {X: right - 1, Y: midY}, {X: midX, Y: top}, {X: midX, Y: bottom - 1}} {
				if got := contrastAt(rest, at.X, at.Y, pane); got > outlineContrast {
					t.Errorf("an edge at %v has contrast %.2f at rest, want no outline", at, got)
				}
			}
			glyph := 0.0
			for y := top; y < bottom; y++ {
				for x := left; x < right; x++ {
					glyph = max(glyph, contrastAt(rest, x, y, pane))
				}
			}
			if glyph < 3 {
				t.Errorf("the glyph has contrast %.2f, want at least 3", glyph)
			}

			inside := image.Pt(left+2, midY)
			if err := tt.Hover(label); err != nil {
				t.Fatal(err)
			}
			tt.Frame()
			hovered := tt.Image().RGBAAt(inside.X, inside.Y)
			if hovered == rest.RGBAAt(inside.X, inside.Y) {
				t.Error("hovering does not change the button")
			}
			if err := tt.Focus(label); err != nil {
				t.Fatal(err)
			}
			if !hasColorIn(tt, ui.Rect{X: b.X - 4, Y: b.Y - 4, W: b.W + 8, H: b.H + 8}, p.Ring, 6) {
				t.Error("the keyboard focus draws no ring")
			}

			tt.MoveTo(ui.Point{X: 1500, Y: 800})
			tt.Frame()
			closed := tt.Image().RGBAAt(inside.X, inside.Y)
			if err := tt.Click(label); err != nil {
				t.Fatal(err)
			}
			tt.MoveTo(ui.Point{X: 1500, Y: 800})
			tt.Frame()
			if len(shownMenu(tt)) == 0 {
				t.Fatal("no menu is open")
			}
			if tt.Image().RGBAAt(inside.X, inside.Y) == closed {
				t.Error("the button looks the same while its menu is open")
			}
		})
	}
}

func TestTheListAndReaderAreDividedByAQuietLine(t *testing.T) {
	for name, dark := range map[string]bool{"light": false, "dark": true} {
		t.Run(name, func(t *testing.T) {
			h := newMailTestHarness(t, allMailCapabilities())
			tt := newTester(t, h.renderShell, 1600, 900, ui.TesterOptions{Dark: dark})
			t.Cleanup(h.view.Close)
			h.waitSynced(t, tt)
			p := theme.Light()
			if dark {
				p = theme.Dark()
			}

			info, ok := tt.AccessByRole(ui.RoleSplitter, "Divider")
			if !ok {
				t.Fatal("no divider")
			}
			band := ui.Rect{X: info.Bounds.X - 2, Y: 600, W: info.Bounds.W + 4, H: 1}
			img := tt.Image()
			reader := img.RGBAAt(int(band.X+band.W)+4, int(band.Y))
			lines := 0
			for x := int(band.X); x < int(band.X+band.W); x++ {
				got := contrastAt(img, x, int(band.Y), reader)
				if got > outlineContrast {
					t.Errorf("x=%d has contrast %.2f against the reader, want the divider colour", x, got)
				}
				if got > 1.1 {
					lines++
				}
			}
			if lines == 0 {
				t.Error("no line divides the list from the reader")
			}

			from := ui.Point{X: info.Bounds.X + info.Bounds.W/2, Y: band.Y}
			tt.MoveTo(from)
			tt.Frame()
			if !hasColorIn(tt, band, p.Primary, 6) {
				t.Error("resting on the divider does not show it")
			}
			tt.PressButton(from, 0, 1)
			tt.MoveTo(ui.Point{X: from.X + 40, Y: from.Y})
			tt.Frame()
			moved := ui.Rect{X: band.X + 40, Y: band.Y, W: band.W, H: 1}
			if !hasColorIn(tt, moved, p.Primary, 6) {
				t.Error("dragging the divider does not show it")
			}
			tt.ReleaseButton(ui.Point{X: from.X + 40, Y: from.Y}, 0)
			tt.MoveTo(ui.Point{X: 1500, Y: 800})
			if err := tt.Focus("Divider"); err != nil {
				t.Fatal(err)
			}
			if !hasColorIn(tt, moved, p.Ring, 6) {
				t.Error("the keyboard focus on the divider draws no ring")
			}
		})
	}
}
