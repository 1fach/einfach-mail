package components

import (
	"strings"
	"testing"

	"github.com/egoist/mygo/ui"
)

func newChipApp(to string) *recipientApp {
	app := newRecipientApp()
	app.multi, app.inline = true, true
	app.to = to
	return app
}

func TestRecipientChipsShowEachAddressAsARemovableChip(t *testing.T) {
	app := newChipApp("claire@example.test, david@example.test")
	tt := newTester(t, app.view, 700, 500)
	for _, label := range []string{"Remove claire@example.test", "Remove david@example.test"} {
		if _, ok := tt.Find(label); !ok {
			t.Fatalf("no %q", label)
		}
	}
	if err := tt.Click("Remove claire@example.test"); err != nil {
		t.Fatal(err)
	}
	if app.to != "david@example.test" {
		t.Fatalf("value after removing the first chip = %q", app.to)
	}
}

func TestRecipientChipsKeepInvalidTextEditableInsteadOfDroppingIt(t *testing.T) {
	app := newChipApp("")
	tt := newTester(t, app.view, 700, 500)
	if err := tt.Click("To"); err != nil {
		t.Fatal(err)
	}
	tt.Type("claire@example.test, bad address, david@example.test,")
	for _, want := range []string{"claire@example.test", "bad address", "david@example.test"} {
		if !strings.Contains(app.to, want) {
			t.Fatalf("value %q lost %q", app.to, want)
		}
	}
	if _, ok := tt.Find("Remove david@example.test"); ok {
		t.Fatal("a recipient after invalid text became a chip, so the order would change")
	}
}

func TestRecipientChipsBackspaceAtTheStartRemovesTheLastChip(t *testing.T) {
	app := newChipApp("claire@example.test, david@example.test, ")
	tt := newTester(t, app.view, 700, 500)
	if err := tt.Click("To"); err != nil {
		t.Fatal(err)
	}
	tt.Key(0, ui.KeyBackspace)
	if app.to != "claire@example.test" {
		t.Fatalf("value = %q", app.to)
	}
}

func TestRecipientChipsChosenSuggestionBecomesAChip(t *testing.T) {
	app := newChipApp("")
	tt := newTester(t, app.view, 700, 500)
	if err := tt.Click("To"); err != nil {
		t.Fatal(err)
	}
	tt.Type("dav")
	if err := tt.Click("David Example"); err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(app.to, "david@example.test") {
		t.Fatalf("value = %q", app.to)
	}
	if _, ok := tt.Find("Remove david@example.test"); !ok {
		t.Fatal("no chip for the chosen suggestion")
	}
}

func TestRecipientChipsCannotBeRemovedWhileDisabled(t *testing.T) {
	app := newChipApp("claire@example.test, ")
	app.disabled = true
	tt := newTester(t, app.view, 700, 500)
	_ = tt.Click("Remove claire@example.test")
	if !strings.Contains(app.to, "claire@example.test") {
		t.Fatalf("value %q lost its recipient while disabled", app.to)
	}
}

func TestRecipientChipsBackspaceInsideTypedTextKeepsTheChips(t *testing.T) {
	app := newChipApp("claire@example.test, ")
	tt := newTester(t, app.view, 700, 500)
	if err := tt.Click("To"); err != nil {
		t.Fatal(err)
	}
	tt.Type("ab")
	tt.Key(0, ui.KeyBackspace)
	if app.to != "claire@example.test, a" {
		t.Fatalf("value = %q, want only the typed letter gone", app.to)
	}
}

func TestRecipientChipsLeaveRoomForTheTailInputOnTheirLine(t *testing.T) {
	app := newChipApp("claire@example.test, david@example.test")
	// The chips and the gap leave about 90 px at this width.
	tt := newTester(t, app.view, 460, 300)
	chip, ok := tt.AccessByRole(ui.RoleGroup, "david@example.test")
	if !ok {
		t.Fatal("no chip for david@example.test")
	}
	input, ok := tt.Find("To")
	if !ok {
		t.Fatal("no To input")
	}
	if input.Y >= chip.Bounds.Y+chip.Bounds.H {
		t.Fatalf("the input is at y=%v, under the chips that end at y=%v", input.Y, chip.Bounds.Y+chip.Bounds.H)
	}
}
