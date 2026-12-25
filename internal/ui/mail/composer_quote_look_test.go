package mail

import (
	"image"
	"math"
	"testing"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"einfach-mail/internal/ui/theme"
)

// inkOf is the color of the strongest pixel of text inside r: the one farthest
// from the color around it.
func inkOf(img *image.RGBA, r ui.Rect) (red, green, blue uint8) {
	background := img.RGBAAt(int(r.X)-2, int(r.Y)-2)
	farthest := -1
	var ink [3]uint8
	for y := int(r.Y); y < int(r.Y+r.H); y++ {
		for x := int(r.X); x < int(r.X+r.W); x++ {
			px := img.RGBAAt(x, y)
			distance := absDiff(px.R, background.R) + absDiff(px.G, background.G) + absDiff(px.B, background.B)
			if distance > farthest {
				farthest, ink = distance, [3]uint8{px.R, px.G, px.B}
			}
		}
	}
	return ink[0], ink[1], ink[2]
}

func absDiff(a, b uint8) int { return int(math.Abs(float64(a) - float64(b))) }

func TestTheLineLooksAsTheFrameDrawsIt(t *testing.T) {
	h := newQuoteHarness(t, "Hello first")
	openQuoted(t, h, "Reply", composerReply)
	light := theme.Light()

	composer, ok := h.tt.AccessByRole(ui.RoleGroup, "Composer")
	if !ok {
		t.Fatal("no composer")
	}
	line, found := h.tt.Find(replyQuoteAddedText)
	if !found {
		t.Fatalf("the line is not on screen; texts=%q", h.tt.Texts())
	}
	field := bodyBounds(t, h)
	send, ok := h.tt.AccessByRole(ui.RoleButton, "Send")
	if !ok {
		t.Fatal("no Send button")
	}

	// Size: the same text at the label size of the theme alone is as high.
	alone := newTester(t, func() {
		installTheme()
		ui.Text(replyQuoteAddedText).Style(s.FontSize(theme.Label))
	}, 600, 100)
	reference, _ := alone.Find(replyQuoteAddedText)
	if math.Abs(float64(line.H-reference.H)) > 0.5 {
		t.Errorf("the line is %.1f high, want %.1f of the label size", line.H, reference.H)
	}

	// Padding: 24 from the left of the composer, 8 under the message, 20 to Send.
	if got := line.X - composer.Bounds.X; math.Abs(float64(got-theme.SpaceXL)) > 0.5 {
		t.Errorf("the line starts %.1f from the left of the composer, want %.1f", got, theme.SpaceXL)
	}
	if got := line.Y - (field.Y + field.H); math.Abs(float64(got-theme.SpaceS)) > 1 {
		t.Errorf("the line starts %.1f under the message, want %.1f", got, theme.SpaceS)
	}
	if got := send.Bounds.Y - (line.Y + line.H); math.Abs(float64(got-20)) > 1.5 {
		t.Errorf("the line ends %.1f above the footer button, want 20", got)
	}

	// Color: the subtle text color, not the muted or the main one.
	r, g, b := inkOf(h.tt.Image(), line)
	want := light.TextSubtle
	if absDiff(r, want.R)+absDiff(g, want.G)+absDiff(b, want.B) > 12 {
		t.Errorf("the ink of the line is (%d, %d, %d), want the subtle text color (%d, %d, %d)", r, g, b, want.R, want.G, want.B)
	}
}
