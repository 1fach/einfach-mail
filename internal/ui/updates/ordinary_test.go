package updates

import (
	"strings"
	"testing"
	"unicode/utf8"

	"github.com/egoist/mygo/ui"

	domainupdates "einfach-mail/internal/domain/updates"
)

// Each hostile input took minutes in MyGo's Markdown view within the size cap
// of the notes. They are sizes of the cap, so none of these tests lays one out.
func TestOrdinaryNotesDecidesWhichPathNotesTake(t *testing.T) {
	t.Parallel()
	for name, tc := range map[string]struct {
		notes    string
		markdown bool
	}{
		"release notes":         {syntheticNotes, true},
		"several releases":      {strings.Repeat(syntheticNotes+"\n\n", 12), true},
		"empty":                 {"", true},
		"line at the cap":       {strings.Repeat("a", maxNoteLine), true},
		"nested list":           {"* a\n  * b\n    * c\n      * d\n", true},
		"line over the cap":     {strings.Repeat("a", maxNoteLine+1), false},
		"marks at the cap":      {strings.Repeat(strings.Repeat("`", 500)+"\n", maxNoteMarks/500), true},
		"marks over the cap":    {strings.Repeat(strings.Repeat("`", 500)+"\n", maxNoteMarks/500) + "`", false},
		"quotes then a word":    {strings.Repeat("> ", 40) + strings.Repeat("a", 8192), false},
		"one long quote":        {strings.Repeat(">", 65526) + " x", false},
		"quotes by line":        {strings.Repeat(strings.Repeat(">", 400)+"\n", 5), false},
		"unclosed code spans":   {strings.Repeat("`a ", 21845), false},
		"code spans by line":    {strings.Repeat("`a `a `a `a `a `a `a `a `a `a\n", 1000), false},
		"brackets on one line":  {strings.Repeat("[", 32768) + strings.Repeat("]", 32768), false},
		"brackets by line":      {strings.Repeat(strings.Repeat("[", 400)+"\n", 80) + strings.Repeat(strings.Repeat("]", 400)+"\n", 80), false},
		"one long word":         {strings.Repeat("a", domainupdates.MaxReleaseNotesBytes), false},
		"entities":              {strings.Repeat("&amp;&lt;&#35;", 4500), false},
		"table bars":            {strings.Repeat("|"+strings.Repeat("b|", 240)+"\n", 120), false},
		"deeply nested lists":   {strings.Repeat("- - - - - - - - x\n", 3500), false},
		"deeply nested numbers": {strings.Repeat("1. 1. 1. 1. 1. x\n", 3500), false},
	} {
		if got := ordinaryNotes(tc.notes); got != tc.markdown {
			t.Errorf("%s: ordinaryNotes = %v, want %v", name, got, tc.markdown)
		}
	}
}

func TestWindowShowsOrdinaryNotesAsMarkdownAndTheRestAsPlainText(t *testing.T) {
	t.Parallel()
	ui.TakeTurn(t)
	for name, tc := range map[string]struct {
		notes    string
		markdown bool
	}{
		"ordinary":       {"### Heading\n\n* **a** item\n", true},
		"long line":      {"### Heading\n\n" + strings.Repeat("a", maxNoteLine+1), false},
		"many backticks": {"### Heading\n\n" + strings.Repeat(strings.Repeat("`a ", 160)+"\n", 7), false},
	} {
		tt := notesTester(t, notesController(t, domainupdates.SanitizeReleaseNotes(tc.notes)))
		if got := !tt.HasText("### Heading") && tt.HasText("Heading"); got != tc.markdown {
			t.Errorf("%s: rendered as Markdown = %v, want %v; texts=%q", name, got, tc.markdown, tt.Texts())
		}
	}
}

func TestCutLongLinesLeavesOrdinaryLinesAndBoundsTheRest(t *testing.T) {
	t.Parallel()
	ordinary := "### Heading\n\n" + strings.Repeat("a", maxNoteLine) + "\n* item\n"
	if got := cutLongLines(ordinary); got != ordinary {
		t.Fatal("a line within the cap was changed")
	}
	long := strings.Repeat("漢", domainupdates.MaxReleaseNotesBytes/3) + "\nshort\n" + strings.Repeat("b", 3*cutNoteLine+7)
	got := cutLongLines(long)
	for _, line := range strings.Split(got, "\n") {
		if len(line) > cutNoteLine || !utf8.ValidString(line) {
			t.Fatalf("a piece of %d bytes, valid=%v", len(line), utf8.ValidString(line))
		}
	}
	if strings.ReplaceAll(got, "\n", "") != strings.ReplaceAll(long, "\n", "") {
		t.Fatal("cutting lines changed the text")
	}
}
