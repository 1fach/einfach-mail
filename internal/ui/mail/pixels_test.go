package mail

import (
	"bytes"
	"image"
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
