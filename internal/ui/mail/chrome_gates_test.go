package mail

import (
	"slices"
	"testing"
	"time"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	domainaccount "einfach-mail/internal/domain/account"
	domainmail "einfach-mail/internal/domain/mail"
	domainshared "einfach-mail/internal/domain/shared"
	"einfach-mail/internal/ui/theme"
)

// The keyboard reaches a folder's menu: Shift+F10 on the focused row.
func TestShiftF10OnAFolderRowOpensItsMenu(t *testing.T) {
	h := newMailTestHarness(t, allMailCapabilities())
	tt := newTester(t, h.renderShell, 1600, 900)
	t.Cleanup(h.view.Close)
	h.waitSynced(t, tt)

	if err := tt.Focus("Inbox"); err != nil {
		t.Fatalf("focus the Inbox row: %v", err)
	}
	tt.Key(ui.Shift, ui.KeyF10)
	tt.Frame()
	items := shownMenu(tt)
	for _, want := range []string{newFolderLabel, markAllReadLabel} {
		if !slices.Contains(items, want) {
			t.Errorf("the folder menu from the keyboard is %q, want %q in it", items, want)
		}
	}
}

// The Folders heading offers New folder only to an account that can create one.
func TestFoldersHeadingMenuFollowsTheCreateFolderCapability(t *testing.T) {
	for _, tc := range []struct {
		name string
		caps domainaccount.Capabilities
		want bool
	}{
		{"with the capability", allMailCapabilities(), true},
		{"without the capability", mailCapabilitiesWithout(domainaccount.MailActionCreateFolder), false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			h := newMailTestHarness(t, tc.caps)
			tt := newTester(t, h.renderShell, 1600, 900)
			t.Cleanup(h.view.Close)
			h.waitSynced(t, tt)

			if err := tt.RightClick("Folders"); err != nil {
				t.Fatalf("right-click the Folders heading: %v", err)
			}
			tt.Frame()
			if items := shownMenu(tt); slices.Contains(items, newFolderLabel) != tc.want {
				t.Errorf("the Folders heading menu is %q, want %q shown: %v", items, newFolderLabel, tc.want)
			}
		})
	}
}

// A flagged message wears its flag in the danger color, a completed one in the
// success color, and neither wears the warning color.
func TestMessageRowFlagIsDangerRedAndCompleteIsGreen(t *testing.T) {
	h := newMailTestHarness(t, allMailCapabilities())
	flagged := makeTestMessage(h.inboxRef, "f1", "Alice", "alice@example.test", "Flagged note", "Preview", h.now.Add(-time.Hour), domainmail.ReadStateRead, domainshared.Some(domainmail.FollowUpFlagged))
	done := makeTestMessage(h.inboxRef, "f2", "Bob", "bob@example.test", "Done note", "Preview", h.now.Add(-2*time.Hour), domainmail.ReadStateRead, domainshared.Some(domainmail.FollowUpComplete))
	for _, m := range []domainmail.Message{flagged, done} {
		h.cache.SeedMessage(m, domainshared.None[domainmail.MessageBody]())
	}
	tt := newTester(t, h.renderShell, 1600, 900)
	t.Cleanup(h.view.Close)
	h.waitSynced(t, tt)

	p := theme.Light()
	// The flag sits at the right end of the sender line, left of the time.
	flagArea := func(label string) ui.Rect {
		row := mustAccessNamed(t, tt, label).Bounds
		return ui.Rect{X: row.X + row.W - 90, Y: row.Y + 8, W: 90, H: 24}
	}
	red := flagArea("Alice <alice@example.test>. Flagged note")
	if !hasColorIn(tt, red, p.Danger.Base, 40) {
		t.Error("the flagged row draws no danger-colored flag")
	}
	if hasColorIn(tt, red, p.Warning.Base, 20) {
		t.Error("the flagged row draws a warning-colored flag")
	}
	green := flagArea("Bob <bob@example.test>. Done note")
	if !hasColorIn(tt, green, p.Success.Base, 40) {
		t.Error("the completed row draws no success-colored flag")
	}
}

// The Links button wears the selected tint while its menu is open.
func TestLinksButtonIsTintedWhileItsMenuIsOpen(t *testing.T) {
	t.Parallel()
	ui.TakeTurn(t)
	_, tt := readingHarness(t)

	button := mustAccessNamed(t, tt, "Message links").Bounds
	x, y := int(button.X)+4, int(button.Y+button.H/2)
	before := tt.Image().RGBAAt(x, y)
	// The keyboard opens it, so the pointer does not hover the button.
	if err := tt.Focus("Message links"); err != nil {
		t.Fatal(err)
	}
	tt.Key(0, ui.KeyEnter)
	tt.Advance(theme.MotionQuick.Duration)
	if len(menuEntries(tt)) == 0 {
		t.Fatal("the links menu did not open")
	}
	got := tt.Image().RGBAAt(x, y)
	want := theme.Light().ListActive.Over(s.Color{R: before.R, G: before.G, B: before.B, A: 255})
	if absByte(got.R, want.R)+absByte(got.G, want.G)+absByte(got.B, want.B) > 6 {
		t.Errorf("the open Links button is %v over %v, want the list-active tint %v", got, before, want)
	}
}
