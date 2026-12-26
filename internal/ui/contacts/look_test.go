package contacts

import (
	"math"
	"testing"

	"github.com/egoist/mygo/ui"

	"einfach-mail/internal/ui/theme"
)

func near(t *testing.T, what string, got, want, slack float32) {
	t.Helper()
	if math.Abs(float64(got-want)) > float64(slack) {
		t.Errorf("%s is %.1f, want %.0f", what, got, want)
	}
}

// The sidebar keeps the same 12 px from its sides as Mail's folder list, so
// the row and the letters sit in line with it.
func TestTheSidebarRowAndLettersSit12PixelsFromTheSidebarSides(t *testing.T) {
	f := newFixture(t, fixtureOptions{contacts: sampleContacts(t), width: 1440, height: 900})
	f.loaded(t)
	row, ok := f.tt.AccessByRole(ui.RoleButton, "All contacts, 6")
	if !ok {
		t.Fatalf("no All contacts row; texts %q", f.tt.Texts())
	}
	near(t, "the All contacts row's left edge", row.Bounds.X, 12, 0.5)
	near(t, "its distance from the right edge", theme.SidebarWidth-(row.Bounds.X+row.Bounds.W), 12, 0.5)
	near(t, "the row's distance from the top", row.Bounds.Y, 16, 0.5)
	letter := f.button(t, "Jump to A").Bounds
	near(t, "the first letter's left edge", letter.X, 12, 0.5)
}

// The card of addresses is 664 wide where the window is wide enough, and the
// New mail button on it is as tall as a plain control.
func TestTheContactCardIs664WideAndNewMailIs32Tall(t *testing.T) {
	f := newFixture(t, fixtureOptions{contacts: sampleContacts(t), width: 1440, height: 900})
	f.loaded(t)
	card, ok := f.tt.AccessByRole(ui.RoleGroup, addressesLabel)
	if !ok {
		t.Fatalf("no address card; texts %q", f.tt.Texts())
	}
	near(t, "the address card's width", card.Bounds.W, 664, 0.5)
	mail := f.button(t, "New mail").Bounds
	near(t, "New mail's height", mail.H, 32, 0.5)
	if mail.X < card.Bounds.X || mail.X+mail.W > card.Bounds.X+card.Bounds.W {
		t.Errorf("New mail spans %.1f to %.1f, outside the card's %.1f to %.1f", mail.X, mail.X+mail.W, card.Bounds.X, card.Bounds.X+card.Bounds.W)
	}
}
