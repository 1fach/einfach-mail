package mail

import (
	"slices"
	"strings"
	"testing"

	"github.com/egoist/mygo/ui"

	domainaccount "einfach-mail/internal/domain/account"
)

func TestComposerRemovingAChipChangesOnlyItsRow(t *testing.T) {
	t.Parallel()
	ui.TakeTurn(t)
	h, tt := newComposerFormHarness(t)
	cs := h.view.composer
	cs.to.Set("anna@example.test, boris@example.test")
	cs.cc.Set("claire@example.test, david@example.test")
	cs.bcc.Set("erin@example.test, frank@example.test")
	tt.Frame()

	for _, row := range []struct {
		remove, to, cc, bcc string
	}{
		{"claire@example.test", "anna@example.test, boris@example.test", "david@example.test", "erin@example.test, frank@example.test"},
		{"erin@example.test", "anna@example.test, boris@example.test", "david@example.test", "frank@example.test"},
		{"boris@example.test", "anna@example.test", "david@example.test", "frank@example.test"},
	} {
		if err := tt.Click("Remove " + row.remove); err != nil {
			t.Fatalf("remove %s: %v", row.remove, err)
		}
		tt.Frame()
		if got := [3]string{cs.to.Peek(), cs.cc.Peek(), cs.bcc.Peek()}; got != [3]string{row.to, row.cc, row.bcc} {
			t.Fatalf("after removing %s: To, Cc, Bcc = %q", row.remove, got)
		}
	}
}

func TestComposerCcAndBccKeepTextThatDoesNotParse(t *testing.T) {
	t.Parallel()
	ui.TakeTurn(t)
	h, tt := newComposerFormHarness(t)
	cs := h.view.composer
	cs.cc.Set("not an address, david@example.test")
	cs.bcc.Set("erin@example.test, Frank <frank@example.test>, grace@example.test")
	tt.Frame()

	if _, ok := tt.Find("Remove david@example.test"); ok {
		t.Fatal("an address after text that does not parse became a chip")
	}
	if _, ok := tt.Find("Remove erin@example.test"); !ok {
		t.Fatal("the valid address before it did not")
	}
	if got := cs.cc.Peek(); got != "not an address, david@example.test" {
		t.Fatalf("Cc = %q, want the text as it was", got)
	}
	if got := cs.bcc.Peek(); got != "erin@example.test, Frank <frank@example.test>, grace@example.test" {
		t.Fatalf("Bcc = %q, want the text as it was", got)
	}
}

func TestComposerBccRowStaysWhenItsLastChipIsRemoved(t *testing.T) {
	t.Parallel()
	ui.TakeTurn(t)
	h, tt := newComposerFormHarness(t)
	// A draft's Bcc shows its row without the user asking for it.
	h.view.composer.bcc.Set("erin@example.test")
	tt.Frame()
	if err := tt.Click("Remove erin@example.test"); err != nil {
		t.Fatal(err)
	}
	tt.Frame()
	if _, ok := tt.AccessByRole(ui.RoleComboBox, "Bcc"); !ok {
		t.Fatal("the Bcc row closed with its last chip")
	}
	if got := h.view.composer.bcc.Peek(); got != "" {
		t.Fatalf("Bcc = %q after removing its only chip", got)
	}
}

func TestComposerBccButtonStaysAtTheEndOfTheCcRowWhenItsChipsWrap(t *testing.T) {
	t.Parallel()
	ui.TakeTurn(t)
	h, tt := newComposerFormHarness(t)
	var addresses []string
	for _, name := range []string{"ada", "ben", "cleo", "dan", "eve", "finn", "gus", "hana", "ivan", "jade", "kim", "lena"} {
		addresses = append(addresses, name+"@example.test")
	}
	h.view.composer.cc.Set(strings.Join(addresses, ", "))
	tt.Frame()

	first, _ := tt.AccessByRole(ui.RoleGroup, addresses[0])
	last, _ := tt.AccessByRole(ui.RoleGroup, addresses[len(addresses)-1])
	if last.Bounds.Y <= first.Bounds.Y {
		t.Fatalf("the chips did not wrap: first y=%v, last y=%v", first.Bounds.Y, last.Bounds.Y)
	}
	button, ok := tt.AccessByRole(ui.RoleButton, "Show Bcc")
	if !ok {
		t.Fatal("no Show Bcc button")
	}
	if button.Bounds.Y < first.Bounds.Y-20 || button.Bounds.Y+button.Bounds.H > last.Bounds.Y+last.Bounds.H+20 {
		t.Fatalf("the button at y=%v is outside the Cc row, chips from y=%v to %v", button.Bounds.Y, first.Bounds.Y, last.Bounds.Y+last.Bounds.H)
	}
	for _, address := range addresses {
		chip, _ := tt.AccessByRole(ui.RoleGroup, address)
		if chip.Bounds.Y == button.Bounds.Y && chip.Bounds.X+chip.Bounds.W > button.Bounds.X {
			t.Fatalf("the button overlaps the chip of %s", address)
		}
	}
}

func TestComposerShowsTheContactsNoticeOnce(t *testing.T) {
	t.Parallel()
	ui.TakeTurn(t)
	h, tt := newComposerFormHarness(t)
	h.view.commit(func() {
		h.view.contactsAccessDenied = true
		h.view.composer.bccShown = true
	})
	tt.Frame()
	got := 0
	for _, text := range tt.Texts() {
		if text == contactsDeniedNotice {
			got++
		}
	}
	if got != 1 {
		t.Fatalf("the notice shows %d times, want once", got)
	}
}

func TestComposerCcAndBccTakeSeveralRecipientsWithoutDraftSupport(t *testing.T) {
	t.Parallel()
	ui.TakeTurn(t)
	h := newMailTestHarness(t, mailCapabilitiesWithout(domainaccount.MailActionSaveDraft))
	tt := newTester(t, h.renderShell, 1280, 900)
	t.Cleanup(h.view.Close)
	h.view.commit(h.view.openNewComposer)
	tt.Frame()
	if h.view.draftWritesSupported() {
		t.Fatal("the account saves drafts")
	}

	h.view.composer.cc.Set("claire@example.test, david@example.test")
	h.view.composer.bcc.Set("erin@example.test")
	tt.Frame()
	for _, address := range []string{"claire@example.test", "david@example.test", "erin@example.test"} {
		if _, ok := tt.Find("Remove " + address); !ok {
			t.Fatalf("no chip for %s; texts=%q", address, tt.Texts())
		}
	}
	if !slices.Contains(tt.Texts(), ccBccNote(false)) {
		t.Fatalf("no %q; texts=%q", ccBccNote(false), tt.Texts())
	}
}

func TestComposerSuggestsContactsInCcAndBcc(t *testing.T) {
	h, tt := openContactsHarness(t, syntheticContacts(t))
	if err := tt.Click("New mail"); err != nil {
		t.Fatal(err)
	}
	h.view.commit(func() { h.view.composer.bccShown = true })
	tt.Frame()
	for _, row := range []string{"Cc", "Bcc"} {
		if err := tt.Click(row); err != nil {
			t.Fatalf("focus %s: %v", row, err)
		}
		tt.Type("ele")
		if !tt.HasText("Elena Example") {
			t.Fatalf("no suggestion in %s; texts=%q", row, tt.Texts())
		}
		if err := tt.Click("elena.alt@example.test"); err != nil {
			t.Fatalf("choose in %s: %v", row, err)
		}
	}
	cs := h.view.composer
	if cs.cc.Peek() != "elena.alt@example.test" || cs.bcc.Peek() != "elena.alt@example.test" {
		t.Fatalf("Cc = %q, Bcc = %q after choosing", cs.cc.Peek(), cs.bcc.Peek())
	}
}
