package components

import (
	"fmt"
	"slices"
	"strings"
	"testing"
	"unicode/utf8"

	"github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"einfach-mail/internal/ui/theme"
)

var recipientFixtures = []RecipientSuggestion{
	{DisplayName: "Claire Example", Address: "claire@example.test"},
	{DisplayName: "David Example", Address: "david@example.test"},
	{DisplayName: "Elena Example", Address: "elena@example.test"},
	{DisplayName: "", Address: "plain@example.test"},
	{DisplayName: "Finance Team", Address: "finance@example.test"},
	{DisplayName: "Rock Claire", Address: "rock@example.test"},
}

func suggestedAddresses(suggestions []RecipientSuggestion) []string {
	addresses := make([]string, 0, len(suggestions))
	for _, s := range suggestions {
		addresses = append(addresses, s.Address)
	}
	return addresses
}

func TestMatchRecipientSuggestions(t *testing.T) {
	t.Parallel()
	cases := []struct {
		name  string
		query string
		multi bool
		limit int
		want  []string
	}{
		{"empty query offers nothing", "", false, 6, nil},
		{"blank query offers nothing", "   ", false, 6, nil},
		{"display name prefix", "dav", false, 6, []string{"david@example.test"}},
		{"address prefix", "ele", false, 6, []string{"elena@example.test"}},
		{"case insensitive", "FINANCE", false, 6, []string{"finance@example.test"}},
		{"substring on the address", "example.test", false, 6, []string{
			"claire@example.test", "david@example.test", "elena@example.test", "plain@example.test", "finance@example.test", "rock@example.test",
		}},
		{"prefix matches rank before substring matches", "cla", false, 6, []string{"claire@example.test", "rock@example.test"}},
		{"matches a name with no address prefix", "team", false, 6, []string{"finance@example.test"}},
		{"matches an address with no display name", "plain", false, 6, []string{"plain@example.test"}},
		{"the limit caps the list", "example.test", false, 2, []string{"claire@example.test", "david@example.test"}},
		{"a zero limit offers nothing", "example.test", false, 0, nil},
		{"no match", "zzz", false, 6, nil},
		{"the query is trimmed", "  dav  ", false, 6, []string{"david@example.test"}},
		{"an exact sole match is already committed", "claire@example.test", false, 6, nil},
		{"an exact match ignoring case is committed", "CLAIRE@example.test", false, 6, nil},
		{"an exact match is committed in multi mode too", "claire@example.test", true, 6, nil},
		{"single mode searches the whole value", "alice@example.test, da", false, 6, nil},
		{"multi uses the token after the last comma", "alice@example.test, dav", true, 6, []string{"david@example.test"}},
		{"multi uses the token after the last semicolon", "alice@example.test; dav", true, 6, []string{"david@example.test"}},
		{"multi mixes delimiters", "a@example.test, b@example.test; ele", true, 6, []string{"elena@example.test"}},
		{"multi offers nothing for an empty trailing token", "claire@example.test, ", true, 6, nil},
		{"multi offers nothing right after a delimiter", "claire@example.test,", true, 6, nil},
		{"multi excludes addresses already entered", "claire@example.test, david@example.test, exa", true, 6, []string{
			"elena@example.test", "plain@example.test", "finance@example.test", "rock@example.test",
		}},
		{"multi excludes entered addresses ignoring case and padding", " CLAIRE@example.test ;  cla", true, 6, []string{"rock@example.test"}},
		{"multi without a delimiter uses the whole value", "dav", true, 6, []string{"david@example.test"}},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			got := suggestedAddresses(MatchRecipientSuggestions(tc.query, recipientFixtures, tc.multi, tc.limit))
			if !slices.Equal(got, tc.want) && !(len(got) == 0 && len(tc.want) == 0) {
				t.Fatalf("matches = %v, want %v", got, tc.want)
			}
		})
	}
}

func TestMatchRecipientSuggestionsKeepsTheCallersList(t *testing.T) {
	t.Parallel()
	list := slices.Clone(recipientFixtures)
	_ = MatchRecipientSuggestions("cla", list, false, 6)
	if !slices.Equal(list, recipientFixtures) {
		t.Fatal("matching reordered the caller's suggestions")
	}
}

func TestApplyRecipientSuggestion(t *testing.T) {
	t.Parallel()
	cases := []struct {
		name    string
		current string
		multi   bool
		want    string
	}{
		{"single replaces the whole value", "cla", false, "chosen@example.test"},
		{"single replaces a value with delimiters too", "a@example.test, cl", false, "chosen@example.test"},
		{"multi without a delimiter replaces the value", "cla", true, "chosen@example.test"},
		{"multi replaces only the trailing token", "alice@example.test, cl", true, "alice@example.test, chosen@example.test"},
		{"multi keeps the earlier recipients as typed", "alice@example.test,bob@example.test,cl", true, "alice@example.test,bob@example.test, chosen@example.test"},
		{"multi after a semicolon", "alice@example.test; cl", true, "alice@example.test; chosen@example.test"},
		{"multi with an empty trailing token", "alice@example.test, ", true, "alice@example.test, chosen@example.test"},
		{"multi mixing delimiters keeps both", "a@example.test, b@example.test; cl", true, "a@example.test, b@example.test; chosen@example.test"},
		{"multi of an empty value", "", true, "chosen@example.test"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			if got := ApplyRecipientSuggestion(tc.current, "chosen@example.test", tc.multi); got != tc.want {
				t.Fatalf("ApplyRecipientSuggestion(%q) = %q, want %q", tc.current, got, tc.want)
			}
		})
	}
}

type recipientApp struct {
	revision
	to, other string
	selection func() (start, end int)
	multi     bool
	inline    bool
	disabled  bool
	autoFocus bool
	list      []RecipientSuggestion
	// valid overrides which addresses are worth a chip.
	valid func(string) bool
	input *ui.TextInputElement
}

func (a *recipientApp) view() {
	ui.Column().Style(style.Gap(theme.SpaceS), style.Padding(theme.SpaceM)).Children(func() {
		to, other := ui.NewSignal(a.to), ui.NewSignal(a.other)
		ui.Watch(to.Get, func(v, _ string) { a.to = v })
		ui.Watch(other.Get, func(v, _ string) { a.other = v })
		input := RecipientInput(RecipientInputSpec{
			ID:          "to",
			Label:       "To",
			Placeholder: "name@example.test",
			Value:       to,
			Suggestions: Fixed(a.list),
			Multi:       a.multi,
			Inline:      a.inline,
			Valid:       a.validAddress,
			Disabled:    following(&a.revision, func() bool { return a.disabled }),
			AutoFocus:   a.autoFocus,
		})
		a.selection = input.TextSelection
		a.input = input
		ui.TextInput(other).Key("other").Label("Subject")
	})
}

func (a *recipientApp) validAddress(address string) bool {
	if a.valid != nil {
		return a.valid(address)
	}
	return !strings.Contains(address, "bad")
}

func (a *recipientApp) caretAt(pos int) bool {
	start, end := a.selection()
	return start == pos && end == pos
}

func (a *recipientApp) selected() string {
	start, end := a.selection()
	return fmt.Sprintf("%d-%d", start, end)
}

func newRecipientApp() *recipientApp {
	return &recipientApp{list: recipientFixtures}
}

func TestRecipientInputSuggestsWhileTypingAndChoosesByClick(t *testing.T) {
	app := newRecipientApp()
	tt := newTester(t, app.view, 700, 500)
	if err := tt.Click("To"); err != nil {
		t.Fatal(err)
	}
	if tt.HasText("Claire Example") {
		t.Fatal("an empty field must not open a suggestion list")
	}
	tt.Type("cla")
	if app.to != "cla" || !tt.HasText("Claire Example") || !tt.HasText("claire@example.test") || !tt.HasText("Rock Claire") {
		t.Fatalf("typed %q; texts %q", app.to, tt.Texts())
	}
	if tt.HasText("David Example") {
		t.Fatal("a non-matching contact was suggested")
	}
	if err := tt.Click("Claire Example"); err != nil {
		t.Fatal(err)
	}
	if app.to != "claire@example.test" {
		t.Fatalf("value after choosing = %q", app.to)
	}
	tt.Frame()
	if tt.HasText("Claire Example") {
		t.Fatalf("the list stayed open after a choice; texts %q", tt.Texts())
	}
}

func TestRecipientInputChoosesWithTheKeyboard(t *testing.T) {
	app := newRecipientApp()
	tt := newTester(t, app.view, 700, 500)
	if err := tt.Click("To"); err != nil {
		t.Fatal(err)
	}
	tt.Type("cla")
	tt.Key(0, ui.KeyDown)
	tt.Key(0, ui.KeyEnter)
	if app.to != "rock@example.test" {
		t.Fatalf("value = %q, want the second suggestion", app.to)
	}
}

func TestRecipientInputKeepsArbitraryTypedAddresses(t *testing.T) {
	app := newRecipientApp()
	tt := newTester(t, app.view, 700, 500)
	if err := tt.Click("To"); err != nil {
		t.Fatal(err)
	}
	tt.Type("someone.else@other.test")
	tt.Key(0, ui.KeyEnter)
	if app.to != "someone.else@other.test" {
		t.Fatalf("value = %q, an address that is no contact must stay as typed", app.to)
	}
}

func TestRecipientInputMultiReplacesOnlyTheTrailingToken(t *testing.T) {
	app := newRecipientApp()
	app.multi = true
	app.to = "alice@example.test, "
	tt := newTester(t, app.view, 700, 500)
	if err := tt.Click("To"); err != nil {
		t.Fatal(err)
	}
	tt.Key(ui.Ctrl, ui.KeyEnd)
	tt.Type("dav")
	if app.to != "alice@example.test, dav" || !tt.HasText("David Example") {
		t.Fatalf("value %q; texts %q", app.to, tt.Texts())
	}
	if err := tt.Click("David Example"); err != nil {
		t.Fatal(err)
	}
	if app.to != "alice@example.test, david@example.test" {
		t.Fatalf("value after choosing = %q", app.to)
	}
}

func TestRecipientInputDoesNotCoverTheNextFieldWhenNothingMatches(t *testing.T) {
	app := newRecipientApp()
	tt := newTester(t, app.view, 700, 500)
	if err := tt.Click("To"); err != nil {
		t.Fatal(err)
	}
	if err := tt.Click("Subject"); err != nil {
		t.Fatalf("the next field is covered: %v", err)
	}
	tt.Type("Hello")
	if app.other != "Hello" {
		t.Fatalf("subject = %q", app.other)
	}
}

func TestRecipientInputIsANamedComboBoxThatCanBeDisabled(t *testing.T) {
	app := newRecipientApp()
	tt := newTester(t, app.view, 700, 500)
	info, ok := tt.AccessByRole(ui.RoleComboBox, "To")
	if !ok {
		t.Fatalf("no combo box named To; texts %q", tt.Texts())
	}
	if info.Disabled {
		t.Fatal("the field starts enabled")
	}
	app.disabled = true
	app.commit(tt)
	info, _ = tt.AccessByRole(ui.RoleComboBox, "To")
	if !info.Disabled {
		t.Fatal("a disabled spec must disable the field")
	}
}

func TestMatchRecipientSuggestionsRanksANamePrefixBeforeAnAddressSubstring(t *testing.T) {
	t.Parallel()
	list := []RecipientSuggestion{
		{DisplayName: "Zed Example", Address: "x.dav@example.test"},
		{DisplayName: "David Example", Address: "b@example.test"},
	}
	got := suggestedAddresses(MatchRecipientSuggestions("dav", list, false, 6))
	if want := []string{"b@example.test", "x.dav@example.test"}; !slices.Equal(got, want) {
		t.Fatalf("matches = %v, want %v", got, want)
	}
}

func TestRecipientInputShowsItsPlaceholderWhileEmpty(t *testing.T) {
	app := newRecipientApp()
	tt := newTester(t, app.view, 700, 500)
	info, ok := tt.AccessByRole(ui.RoleComboBox, "To")
	if !ok || info.Placeholder != "name@example.test" {
		t.Fatalf("placeholder = %q (found %v), want name@example.test", info.Placeholder, ok)
	}
}

func TestRecipientInputTakesTypingAtOnceOnlyWhenAutoFocused(t *testing.T) {
	for _, autoFocus := range []bool{true, false} {
		app := newRecipientApp()
		app.autoFocus = autoFocus
		tt := newTester(t, app.view, 700, 500)
		tt.Type("abc@example.test")
		if got := app.to != ""; got != autoFocus {
			t.Fatalf("autoFocus = %v but the field holds %q after typing", autoFocus, app.to)
		}
	}
}

func TestRecipientInputListsAContactWithoutANameAsItsAddressAlone(t *testing.T) {
	app := newRecipientApp()
	tt := newTester(t, app.view, 700, 500)
	if err := tt.Click("To"); err != nil {
		t.Fatal(err)
	}
	tt.Type("plain")
	if !tt.HasText("plain@example.test") {
		t.Fatalf("the nameless contact is not listed; texts %q", tt.Texts())
	}
	if slices.Contains(tt.Texts(), "") {
		t.Fatalf("a nameless contact left an empty name line; texts %q", tt.Texts())
	}
}

func TestRecipientInputAnnouncesAListOfSuggestions(t *testing.T) {
	app := newRecipientApp()
	tt := newTester(t, app.view, 700, 500)
	info, ok := tt.AccessByRole(ui.RoleComboBox, "To")
	if !ok || info.AutoComplete != ui.AutoCompleteList {
		t.Fatalf("AutoComplete = %d (found %v), want ui.AutoCompleteList", info.AutoComplete, ok)
	}
}

func TestRecipientInputSuggestsNothingWhileDisabled(t *testing.T) {
	app := newRecipientApp()
	tt := newTester(t, app.view, 700, 500)
	if err := tt.Click("To"); err != nil {
		t.Fatal(err)
	}
	tt.Type("dav")
	if !tt.HasText("David Example") {
		t.Fatalf("the enabled field must list the match; texts %q", tt.Texts())
	}
	app.disabled = true
	app.commit(tt)
	if tt.HasText("David Example") {
		t.Fatalf("a field disabled while its list was open kept listing; texts %q", tt.Texts())
	}
	if app.to != "dav" {
		t.Fatalf("a disabled field changed its value to %q", app.to)
	}
}

func TestRecipientInputClickChoiceMovesCaretToEnd(t *testing.T) {
	app := newRecipientApp()
	tt := newTester(t, app.view, 700, 500)
	if err := tt.Click("To"); err != nil {
		t.Fatal(err)
	}
	tt.Type("cla")
	if err := tt.Click("Claire Example"); err != nil {
		t.Fatal(err)
	}
	wantPos := utf8.RuneCountInString("claire@example.test")
	if app.to != "claire@example.test" || !app.caretAt(wantPos) {
		t.Fatalf("after click: value=%q selection=%s, want value=%q pos=%d",
			app.to, app.selected(), "claire@example.test", wantPos)
	}
	tt.Type("!")
	if app.to != "claire@example.test!" {
		t.Fatalf("value after typing = %q, want %q", app.to, "claire@example.test!")
	}
}

func TestRecipientInputKeyboardChoiceMovesCaretToEnd(t *testing.T) {
	app := newRecipientApp()
	tt := newTester(t, app.view, 700, 500)
	if err := tt.Click("To"); err != nil {
		t.Fatal(err)
	}
	tt.Type("cla")
	tt.Key(0, ui.KeyDown)
	tt.Key(0, ui.KeyEnter)
	wantPos := utf8.RuneCountInString("rock@example.test")
	if app.to != "rock@example.test" || !app.caretAt(wantPos) {
		t.Fatalf("after keyboard choice: value=%q selection=%s, want value=%q pos=%d",
			app.to, app.selected(), "rock@example.test", wantPos)
	}
	tt.Type("!")
	if app.to != "rock@example.test!" {
		t.Fatalf("value after typing = %q, want %q", app.to, "rock@example.test!")
	}
}

func TestRecipientInputMultiContinuesTypingAfterChoiceWithoutManualEnd(t *testing.T) {
	app := newRecipientApp()
	app.multi = true
	tt := newTester(t, app.view, 700, 500)
	if err := tt.Click("To"); err != nil {
		t.Fatal(err)
	}
	tt.Type("cla")
	if err := tt.Click("Claire Example"); err != nil {
		t.Fatal(err)
	}
	tt.Type(", dav")
	tt.Key(0, ui.KeyEnter)
	want := "claire@example.test, david@example.test"
	wantPos := utf8.RuneCountInString(want)
	if app.to != want || !app.caretAt(wantPos) {
		t.Fatalf("multi chained choice: value=%q selection=%s, want value=%q pos=%d",
			app.to, app.selected(), want, wantPos)
	}
}

func TestRecipientInputPrefixCollisionPopupStaysClosedAfterChoice(t *testing.T) {
	app := newRecipientApp()
	app.list = []RecipientSuggestion{
		{DisplayName: "Claire Example", Address: "claire@example.test"},
		{DisplayName: "Claire Org", Address: "claire@example.test.org"},
	}
	tt := newTester(t, app.view, 700, 500)
	if err := tt.Click("To"); err != nil {
		t.Fatal(err)
	}
	tt.Type("cla")
	if !tt.HasText("Claire Example") || !tt.HasText("Claire Org") {
		t.Fatalf("expected both prefix-colliding suggestions; texts %q", tt.Texts())
	}
	if err := tt.Click("Claire Example"); err != nil {
		t.Fatal(err)
	}
	if app.to != "claire@example.test" {
		t.Fatalf("value after choosing = %q, want %q", app.to, "claire@example.test")
	}
	tt.Frame()
	tt.Frame()
	if tt.HasText("Claire Example") || tt.HasText("Claire Org") {
		t.Fatalf("popup reopened or stayed open after choosing; texts %q", tt.Texts())
	}
}

func TestRecipientInputMidStringCaretOnEqualAddressMovesCaretToEnd(t *testing.T) {
	app := newRecipientApp()
	app.list = []RecipientSuggestion{
		{DisplayName: "Claire Example", Address: "claire@example.test"},
		{DisplayName: "Claire Org", Address: "claire@example.test.org"},
	}
	tt := newTester(t, app.view, 700, 500)
	if err := tt.Click("To"); err != nil {
		t.Fatal(err)
	}
	tt.Type("claire@example.test")
	if !tt.HasText("Claire Example") || !tt.HasText("Claire Org") {
		t.Fatalf("expected prefix-colliding suggestions while text matches shorter address; texts %q", tt.Texts())
	}
	tt.Key(0, ui.KeyLeft)
	wantEnd := utf8.RuneCountInString("claire@example.test")
	if !app.caretAt(wantEnd - 1) {
		t.Fatalf("selection after KeyLeft = %s, want the caret at %d", app.selected(), wantEnd-1)
	}
	if err := tt.Click("Claire Example"); err != nil {
		t.Fatal(err)
	}
	if app.to != "claire@example.test" || !app.caretAt(wantEnd) {
		t.Fatalf("after clicking equal address: value=%q selection=%s, want value=%q pos=%d",
			app.to, app.selected(), "claire@example.test", wantEnd)
	}
	tt.Type("!")
	if app.to != "claire@example.test!" {
		t.Fatalf("value after typing = %q, want %q", app.to, "claire@example.test!")
	}
}

func TestRecipientInputUndoRestoresTypedTextBeforeChoice(t *testing.T) {
	app := newRecipientApp()
	tt := newTester(t, app.view, 700, 500)
	if err := tt.Click("To"); err != nil {
		t.Fatal(err)
	}
	tt.Type("cla")
	if err := tt.Click("Claire Example"); err != nil {
		t.Fatal(err)
	}
	if app.to != "claire@example.test" {
		t.Fatalf("value after choosing = %q, want %q", app.to, "claire@example.test")
	}
	tt.Key(ui.Cmd, ui.KeyZ)
	if app.to != "cla" {
		t.Fatalf("value after Undo = %q, want %q", app.to, "cla")
	}
}

func TestRecipientInputChoiceShorterThanTypedQueryReplacesWholeValue(t *testing.T) {
	app := newRecipientApp()
	app.list = []RecipientSuggestion{
		{DisplayName: "Alexander Example Extended Name", Address: "a@example.test"},
	}
	tt := newTester(t, app.view, 700, 500)
	if err := tt.Click("To"); err != nil {
		t.Fatal(err)
	}
	tt.Type("Alexander Example Extended")
	if err := tt.Click("Alexander Example Extended Name"); err != nil {
		t.Fatal(err)
	}
	wantPos := utf8.RuneCountInString("a@example.test")
	if app.to != "a@example.test" || !app.caretAt(wantPos) {
		t.Fatalf("after choosing shorter address: value=%q selection=%s, want value=%q pos=%d",
			app.to, app.selected(), "a@example.test", wantPos)
	}
	tt.Type(".")
	if app.to != "a@example.test." {
		t.Fatalf("value after typing = %q, want %q", app.to, "a@example.test.")
	}
}

func TestRecipientInputChoiceKeepsRecipientsEditedAfterTheListOpened(t *testing.T) {
	app := newRecipientApp()
	app.multi = true
	app.to = "a@example.test, dav"
	tt := newTester(t, app.view, 700, 500)
	if err := tt.Click("To"); err != nil {
		t.Fatal(err)
	}
	tt.Key(ui.Ctrl, ui.KeyEnd)
	tt.Type("i")
	if !tt.HasText("David Example") {
		t.Fatalf("no suggestion for the last recipient; texts %q", tt.Texts())
	}
	// The match stays the same while the text before it changes.
	tt.Key(0, ui.KeyHome)
	tt.Type("b")
	if err := tt.Click("David Example"); err != nil {
		t.Fatal(err)
	}
	if want := "ba@example.test, david@example.test"; app.to != want {
		t.Errorf("value after choosing = %q, want %q", app.to, want)
	}
}

func TestRecipientInputListsSuggestionsThatArriveWhileTyping(t *testing.T) {
	value, contacts := ui.NewSignal(""), ui.NewSignal(0)
	tt := newTester(t, func() {
		RecipientInput(RecipientInputSpec{ID: "to", Label: "To", Value: value, AutoFocus: true, Suggestions: func() []RecipientSuggestion {
			return recipientFixtures[:contacts.Get()]
		}})
	}, 700, 500)
	tt.Type("cla")
	if tt.HasText("Claire Example") {
		t.Fatal("a contact is listed before it is known")
	}
	contacts.Set(len(recipientFixtures))
	tt.Frame()
	if !tt.HasText("Claire Example") {
		t.Errorf("texts %q, want the contacts that arrived", tt.Texts())
	}
}
