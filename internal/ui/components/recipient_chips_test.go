package components

import (
	"slices"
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

// withAtSign makes an address of what has an @ and no space, as a prefix such
// as "bob@e" is, the way the composer's parser takes one-label domains.
func withAtSign(address string) bool {
	return strings.Contains(address, "@") && !strings.ContainsAny(address, " \t")
}

func TestRecipientChipsEditsInsideTheTailLeaveTheTextAndTheCaretAsTheUserLeftThem(t *testing.T) {
	for _, tc := range []struct {
		name      string
		initial   string
		caret     int
		act       func(tt *ui.Tester)
		wantValue string
		wantCaret int
		afterLeft string
	}{
		{
			name: "typing", initial: "bob, carol@example.test,", caret: 3,
			act:       func(tt *ui.Tester) { typeEach(tt, "@x.test") },
			wantValue: "bob@x.test, carol@example.test,", wantCaret: 10,
			afterLeft: "bob@x.test, carol@example.test",
		},
		{
			name: "backspace", initial: "bob@example x, carol@example.test,", caret: 13,
			act:       func(tt *ui.Tester) { tt.Key(0, ui.KeyBackspace); tt.Key(0, ui.KeyBackspace) },
			wantValue: "bob@example, carol@example.test,", wantCaret: 11,
			afterLeft: "bob@example, carol@example.test",
		},
		{
			name: "delete", initial: "bob@ example.test, carol@example.test,", caret: 4,
			act:       func(tt *ui.Tester) { tt.Key(0, ui.KeyDelete) },
			wantValue: "bob@example.test, carol@example.test,", wantCaret: 4,
			afterLeft: "bob@example.test, carol@example.test",
		},
		{
			name: "a delimiter in the middle", initial: "bob@example.test carol@example.test", caret: 16,
			act:       func(tt *ui.Tester) { typeEach(tt, ",") },
			wantValue: "bob@example.test, carol@example.test", wantCaret: 17,
			afterLeft: "bob@example.test, carol@example.test",
		},
		{
			name: "a paste", initial: "bob, carol@example.test,", caret: 3,
			act: func(tt *ui.Tester) {
				tt.SetClipboard("@example.test, dave@example.test,")
				tt.Key(ui.Cmd, ui.KeyV)
			},
			wantValue: "bob@example.test, dave@example.test,, carol@example.test,", wantCaret: 3 + len("@example.test, dave@example.test,"),
			afterLeft: "bob@example.test, dave@example.test, carol@example.test",
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			app := newChipApp(tc.initial)
			app.valid = withAtSign
			tt := newTester(t, app.view, 700, 500)
			if err := tt.Click("To"); err != nil {
				t.Fatal(err)
			}
			app.input.SetTextSelection(tc.caret, tc.caret)
			tt.Frame()
			tc.act(tt)
			tt.Frame()
			if app.to != tc.wantValue {
				t.Fatalf("value = %q, want %q", app.to, tc.wantValue)
			}
			if !app.caretAt(tc.wantCaret) {
				t.Fatalf("selection = %s, want the caret at %d", app.selected(), tc.wantCaret)
			}
			if chips := removeButtons(tt); len(chips) != 0 {
				t.Fatalf("chips %v appeared while the text was edited", chips)
			}
			tt.Key(0, ui.KeyTab)
			tt.Frame()
			if app.to != tc.afterLeft {
				t.Fatalf("value after leaving = %q, want %q", app.to, tc.afterLeft)
			}
		})
	}
}

func TestRecipientChipsAPasteAtTheEndOfTheTailBecomesChips(t *testing.T) {
	app := newChipApp("")
	app.valid = withAtSign
	tt := newTester(t, app.view, 700, 500)
	if err := tt.Click("To"); err != nil {
		t.Fatal(err)
	}
	tt.SetClipboard("a@example.test, b@example.test, c@x")
	tt.Key(ui.Cmd, ui.KeyV)
	tt.Frame()
	for _, address := range []string{"a@example.test", "b@example.test"} {
		if _, ok := tt.Find("Remove " + address); !ok {
			t.Fatalf("no chip for %s", address)
		}
	}
	if want := "a@example.test, b@example.test, c@x"; app.to != want {
		t.Fatalf("value = %q, want %q", app.to, want)
	}
}

func typeEach(tt *ui.Tester, text string) {
	for _, r := range text {
		tt.Type(string(r))
	}
}

// removeButtons are the labels of the chips shown.
func removeButtons(tt *ui.Tester) []string {
	var chips []string
	for _, info := range tt.AccessAll() {
		if info.Role == ui.RoleButton && strings.HasPrefix(info.Name, "Remove ") {
			chips = append(chips, info.Name)
		}
	}
	return chips
}

func TestRecipientChipsAChosenSuggestionLeavesTheCaretAfterIt(t *testing.T) {
	app := newChipApp("bob, da")
	app.valid = withAtSign
	tt := newTester(t, app.view, 700, 500)
	if err := tt.Click("To"); err != nil {
		t.Fatal(err)
	}
	app.input.SetTextSelection(2, 2)
	tt.Frame()
	tt.Type("o")
	if err := tt.Click("David Example"); err != nil {
		t.Fatal(err)
	}
	tt.Frame()
	if want := "boob, david@example.test,"; app.to != want {
		t.Fatalf("value = %q, want %q", app.to, want)
	}
	if !app.caretAt(len(app.to)) {
		t.Fatalf("selection = %s, want the caret after the address", app.selected())
	}
}

// Enter and a field left by Tab turn the leading addresses into chips, which
// shortens the tail. The caret has to follow, or the next key lands inside a
// later address.
func TestRecipientChipsEnterLeavesTheCaretAtTheEndOfTheCutTail(t *testing.T) {
	app := newChipApp("bob, dan, carol@example.test")
	app.valid = withAtSign
	tt := newTester(t, app.view, 700, 500)
	if err := tt.Click("To"); err != nil {
		t.Fatal(err)
	}
	app.input.SetTextSelection(len("bob"), len("bob"))
	tt.Frame()
	typeEach(tt, "@example.test")
	tt.Key(0, ui.KeyEnter)
	tt.Frame()
	if _, ok := tt.Find("Remove bob@example.test"); !ok {
		t.Fatal("Enter did not make a chip of the address in front of the caret")
	}
	typeEach(tt, "Z")
	if want := "bob@example.test, dan, carol@example.testZ"; app.to != want {
		t.Fatalf("value = %q, want %q", app.to, want)
	}
}

func TestRecipientChipsLeavingTheFieldPutsTheCaretAtTheEndOfTheCutTail(t *testing.T) {
	app := newChipApp("bob, dan, carol@example.test")
	app.valid = withAtSign
	tt := newTester(t, app.view, 700, 500)
	if err := tt.Click("To"); err != nil {
		t.Fatal(err)
	}
	app.input.SetTextSelection(len("bob"), len("bob"))
	tt.Frame()
	typeEach(tt, "@example.test")
	tt.Key(0, ui.KeyTab)
	tt.Frame()
	if !tt.Focused("Subject") {
		t.Fatal("making the chips took the focus back from the next field")
	}
	// The focus may come back with the caret as it was left, as when the
	// window is switched, so the caret is checked while the field is left.
	tail := "dan, carol@example.test"
	if !app.caretAt(len(tail)) {
		t.Fatalf("selection = %s after leaving, want the caret at %d, after the tail", app.selected(), len(tail))
	}

	tt.Key(ui.Shift, ui.KeyTab)
	tt.Frame()
	typeEach(tt, "Z")
	// MyGo selects the whole text of a field entered by Tab, so the key either
	// replaces the tail or follows it, and is never typed inside an address.
	if got := app.to; got != "bob@example.test, Z" && got != "bob@example.test, "+tail+"Z" {
		t.Fatalf("value = %q after coming back and typing", got)
	}
}

func TestRecipientChipsADelimiterOnePlaceBeforeTheEndMakesNoChip(t *testing.T) {
	app := newChipApp("")
	app.valid = withAtSign
	tt := newTester(t, app.view, 700, 500)
	if err := tt.Click("To"); err != nil {
		t.Fatal(err)
	}
	typeEach(tt, "b@example.test")
	tt.Key(0, ui.KeyLeft)
	typeEach(tt, ",")
	if want := "b@example.tes,t"; app.to != want {
		t.Fatalf("value = %q, want %q", app.to, want)
	}
	if chips := removeButtons(tt); len(chips) != 0 {
		t.Fatalf("chips %v appeared with the caret before the last character", chips)
	}
}

func TestRecipientChipsATailWithNonASCIITextStillMakesChipsAtTheEnd(t *testing.T) {
	app := newChipApp("")
	app.valid = withAtSign
	tt := newTester(t, app.view, 700, 500)
	if err := tt.Click("To"); err != nil {
		t.Fatal(err)
	}
	typeEach(tt, "zoë@example.test,")
	if _, ok := tt.Find("Remove zoë@example.test"); !ok {
		t.Fatalf("no chip for the address with a non-ASCII name; value %q", app.to)
	}
}

// Undo and redo are the editor's, so they must not bring back text that is a
// chip by now: that would show the address twice.
func TestRecipientChipsUndoAndRedoNeverAddACopyOfAChip(t *testing.T) {
	for _, tc := range []struct {
		name  string
		start func(tt *ui.Tester)
	}{
		{"a delimiter", func(tt *ui.Tester) { typeEach(tt, "carol@example.test,") }},
		{"Enter", func(tt *ui.Tester) { typeEach(tt, "carol@example.test"); tt.Key(0, ui.KeyEnter) }},
		{"the focus leaving", func(tt *ui.Tester) {
			typeEach(tt, "carol@example.test")
			tt.Key(0, ui.KeyTab)
			tt.Key(ui.Shift, ui.KeyTab)
		}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			app := newChipApp("")
			app.valid = withAtSign
			tt := newTester(t, app.view, 700, 500)
			if err := tt.Click("To"); err != nil {
				t.Fatal(err)
			}
			tc.start(tt)
			tt.Frame()
			steps := []struct {
				name string
				do   func()
			}{
				{"made", func() {}},
				{"undo", func() { tt.Key(ui.Cmd, ui.KeyZ) }},
				{"undo again", func() { tt.Key(ui.Cmd, ui.KeyZ) }},
				{"redo", func() { tt.Key(ui.Cmd|ui.Shift, ui.KeyZ) }},
				{"redo again", func() { tt.Key(ui.Cmd|ui.Shift, ui.KeyZ) }},
			}
			for _, step := range steps {
				step.do()
				tt.Frame()
				if app.to != "carol@example.test" {
					t.Fatalf("after %s the value is %q", step.name, app.to)
				}
				if chips := removeButtons(tt); !slices.Equal(chips, []string{"Remove carol@example.test"}) {
					t.Fatalf("after %s the chips are %v", step.name, chips)
				}
			}
		})
	}
}
