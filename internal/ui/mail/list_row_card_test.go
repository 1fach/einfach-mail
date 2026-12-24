package mail

import (
	"image/color"
	"testing"
	"time"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	domainmail "einfach-mail/internal/domain/mail"
	domainshared "einfach-mail/internal/domain/shared"
	"einfach-mail/internal/ui/theme"
)

// twoRowHarness lists two read messages and opens the first, so the first row
// is selected and the second is not.
func twoRowHarness(t *testing.T) (selected, other ui.Rect, tt *ui.Tester) {
	t.Helper()
	h := newMailTestHarness(t, allMailCapabilities())
	none := domainshared.None[domainmail.FollowUpFlagStatus]()
	first := makeTestMessage(h.inboxRef, "c1", "Alice", "alice@example.test", "First note", "Preview", h.now.Add(-time.Hour), domainmail.ReadStateRead, none)
	second := makeTestMessage(h.inboxRef, "c2", "Bob", "bob@example.test", "Second note", "Preview", h.now.Add(-2*time.Hour), domainmail.ReadStateRead, none)
	for _, m := range []domainmail.Message{first, second} {
		h.cache.SeedMessage(m, domainshared.Some(domainmail.NewMessageBody(domainmail.BodyTypeText, "Body")))
	}
	tt = newTester(t, h.renderShell, 1600, 900)
	t.Cleanup(h.view.Close)
	h.waitSynced(t, tt)
	click(t, tt, "Alice <alice@example.test>. First note")
	waitMailUntil(t, tt, func() bool { return h.view.mainReader.detail.kind == detailOpened }, "the first message")
	tt.Frame()
	return mustAccessNamed(t, tt, "Alice <alice@example.test>. First note").Bounds,
		mustAccessNamed(t, tt, "Bob <bob@example.test>. Second note").Bounds, tt
}

// A selected message row is a card: the accent rim on its edge and the soft
// shadow under it. A row at rest has neither.
func TestSelectedMessageRowDrawsRimAndShadowAndRestingRowDoesNot(t *testing.T) {
	selected, other, tt := twoRowHarness(t)
	p := theme.Light()
	img := tt.Image()
	midX := func(r ui.Rect) int { return int(r.X + r.W/2) }
	apart := func(got color.RGBA, want s.Color) int {
		return absByte(got.R, want.R) + absByte(got.G, want.G) + absByte(got.B, want.B)
	}

	if h := selected.H; h < 72 || h > 75 {
		t.Errorf("the row is %v px tall, want about 73", h)
	}
	rimWant := p.Primary.Alpha(0.22).Over(p.ListActive.Over(p.List))
	if rim := img.RGBAAt(midX(selected), int(selected.Y)+1); apart(rim, rimWant) > 12 {
		t.Errorf("the selected row's top edge is %v, want the accent rim %v", rim, rimWant)
	}
	if rest := img.RGBAAt(midX(other), int(other.Y+other.H)-1); apart(rest, p.List) > 3 {
		t.Errorf("the resting row's bottom edge is %v, want the plain list %v", rest, p.List)
	}

	// The shadow falls in the gap under the selected row and not under a resting one.
	if below := img.RGBAAt(midX(selected), int(selected.Y+selected.H)+1); apart(below, p.List) < 8 {
		t.Errorf("no shadow under the selected row: %v is the plain list", below)
	}
	if under := img.RGBAAt(midX(other), int(other.Y+other.H)+1); apart(under, p.List) > 3 {
		t.Errorf("a shadow under the resting row: %v", under)
	}
}

// The sender avatar wears a 1 px divider ring, so the edge of the disc is
// darker than its fill. The avatar starts 17 px in: the row's rim and 16 px of
// padding.
func TestMessageRowAvatarHasAOnePixelDividerRing(t *testing.T) {
	selected, _, tt := twoRowHarness(t)
	img := tt.Image()
	fill := theme.Light().Avatar[avatarToneIndex("alice@example.test")].Fill
	y := int(selected.Y) + 11 + 20
	sum := func(c color.RGBA) int { return int(c.R) + int(c.G) + int(c.B) }
	want := int(fill.R) + int(fill.G) + int(fill.B)

	if got := sum(img.RGBAAt(int(selected.X)+21, y)); absInt(got-want) > 3 {
		t.Fatalf("the avatar's inside sums to %d, want its fill %d", got, want)
	}
	if got := sum(img.RGBAAt(int(selected.X)+17, y)); got > want-15 {
		t.Errorf("the avatar's edge sums to %d against a fill of %d, want a darker divider ring", got, want)
	}
}

func absInt(n int) int {
	if n < 0 {
		return -n
	}
	return n
}
