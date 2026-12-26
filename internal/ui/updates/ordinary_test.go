package updates

import (
	"strings"
	"testing"
	"unicode/utf8"

	"github.com/egoist/mygo/ui"

	domainupdates "einfach-mail/internal/domain/updates"
)

// release is what a release of the project looks like: bullets with a bold
// scope, a commit link and an issue link.
func release() string {
	return "### Features\n\n" + strings.Repeat("* **mail:** keep the draft ([abc1234](https://example.test/commit/abc1234)), refs [#12](https://example.test/issues/12)\n", 20)
}

// quoted and nested are blocks that lazy continuation lines keep open.
func quoted(depth int) string { return strings.Repeat("> ", depth) + "fix it\n" }

func nested(depth int) string {
	var b strings.Builder
	for i := 0; i < depth; i++ {
		b.WriteString(strings.Repeat("  ", i) + "- x\n")
	}
	return b.String()
}

// Each hostile input took seconds or minutes in MyGo's Markdown view within the
// size cap of the notes. This decides on the text alone and lays out none of
// them.
func TestOrdinaryNotesDecidesWhichPathNotesTake(t *testing.T) {
	t.Parallel()
	continued := strings.Repeat(strings.Repeat("fix the list ", 37)+"\n", 130)
	twenty := strings.Repeat(release()+"\n", 20)
	if len(twenty) > domainupdates.MaxReleaseNotesBytes {
		t.Fatalf("twenty releases are %d bytes, past the cap", len(twenty))
	}
	atCap := strings.Repeat("a", maxNoteBlock)
	for name, tc := range map[string]struct {
		notes    string
		markdown bool
	}{
		"release notes":                     {syntheticNotes, true},
		"twenty releases":                   {twenty, true},
		"empty":                             {"", true},
		"a paragraph at the cap":            {atCap, true},
		"a paragraph over the cap":          {atCap + "a", false},
		"a heading over the cap":            {"# " + atCap, false},
		"a table cell over the cap":         {"| a |\n| - |\n| " + atCap + "a |\n", false},
		"a code block of 60 KB":             {"```\n" + strings.Repeat("a", 60000) + "\n```\n", true},
		"many paragraphs at the cap":        {strings.Repeat(atCap+"\n\n", 14), true},
		"quotes at the depth":               {quoted(maxNoteDepth) + "fix it\n", true},
		"lists at the depth":                {nested(maxNoteDepth), true},
		"quotes past the depth":             {quoted(maxNoteDepth+1) + "lazy\n", false},
		"lists past the depth":              {nested(maxNoteDepth + 1), false},
		"quotes in lists":                   {"- a\n  - b\n    > > > x\n", false},
		"nested bullets by line":            {strings.Repeat("- - - - - - - - x\n", 3500), false},
		"nested numbers by line":            {strings.Repeat("1. 1. 1. 1. 1. x\n", 3500), false},
		"quotes by line":                    {strings.Repeat(strings.Repeat(">", 400)+"\n", 5), false},
		"one long quote":                    {strings.Repeat(">", 65526) + " x", false},
		"lazy lines in 30 quotes":           {quoted(30) + continued, false},
		"lazy lines in 20 quotes":           {quoted(20) + strings.Repeat(strings.Repeat("a", 490)+"\n", 130), false},
		"lazy lines in 100 items":           {nested(100) + strings.Repeat("w", 300) + "\n" + strings.Repeat(strings.Repeat("a", 490)+"\n", 200), false},
		"code spans among lazy lines":       {strings.Repeat(strings.Repeat("`a", 250)+"\n", 5) + strings.Repeat(strings.Repeat("a", 490)+"\n", 100), false},
		"a code span in each of 1000 lines": {strings.Repeat("`a`"+strings.Repeat("b ", 240)+"\n", 1000), false},
		"quotes then a word":                {strings.Repeat("> ", 40) + strings.Repeat("a", 8192), false},
		"unclosed code spans":               {strings.Repeat("`a ", 21845), false},
		"code spans by line":                {strings.Repeat("`a `a `a `a `a `a `a `a `a `a\n", 1000), false},
		"brackets on one line":              {strings.Repeat("[", 32768) + strings.Repeat("]", 32768), false},
		"brackets by line":                  {strings.Repeat(strings.Repeat("[", 400)+"\n", 80) + strings.Repeat(strings.Repeat("]", 400)+"\n", 80), false},
		"one long word":                     {strings.Repeat("a", domainupdates.MaxReleaseNotesBytes), false},
		"entities":                          {strings.Repeat("&amp;&lt;&#35;", 4500), false},
	} {
		if got := ordinaryNotes(tc.notes); got != tc.markdown {
			t.Errorf("%s: ordinaryNotes = %v, want %v", name, got, tc.markdown)
		}
	}
}

func TestShowReleaseDecidesOncePerTextOfNotes(t *testing.T) {
	t.Parallel()
	c := notesController(t, domainupdates.SanitizeReleaseNotes(syntheticNotes))
	if !c.notes.markdown {
		t.Fatal("ordinary notes did not take the Markdown path")
	}
	// Another change of the window shows the same release again.
	c.notes.markdown = false
	c.showRelease(c.noteRelease)
	if c.notes.markdown {
		t.Fatal("the same text of notes was decided again")
	}
	c.showRelease(notesController(t, domainupdates.SanitizeReleaseNotes(syntheticNotes+"* more\n")).noteRelease)
	if !c.notes.markdown {
		t.Fatal("a new text of notes was not decided")
	}
	c.showRelease(notesController(t, domainupdates.SanitizeReleaseNotes(strings.Repeat("a", maxNoteBlock+1))).noteRelease)
	if c.notes.markdown || strings.ReplaceAll(c.notes.plain, "\n", "") != c.notes.text {
		t.Fatal("hostile notes did not take the plain path")
	}
}

func TestWindowShowsOrdinaryNotesAsMarkdownAndTheRestAsPlainText(t *testing.T) {
	t.Parallel()
	ui.TakeTurn(t)
	for name, tc := range map[string]struct {
		notes    string
		markdown bool
	}{
		"ordinary":             {"### Heading\n\n* **a** item\n", true},
		"long paragraph":       {"### Heading\n\n" + strings.Repeat("a", maxNoteBlock+1), false},
		"lazy lines in quotes": {"### Heading\n\n" + quoted(maxNoteDepth+1) + "lazy line\n", false},
	} {
		tt := notesTester(t, notesController(t, domainupdates.SanitizeReleaseNotes(tc.notes)))
		if got := !tt.HasText("### Heading") && tt.HasText("Heading"); got != tc.markdown {
			t.Errorf("%s: rendered as Markdown = %v, want %v; texts=%q", name, got, tc.markdown, tt.Texts())
		}
	}
}

func TestCutLongLinesLeavesOrdinaryLinesAndBoundsTheRest(t *testing.T) {
	t.Parallel()
	ordinary := "### Heading\n\n" + strings.Repeat("a", maxPlainLine) + "\n* item\n"
	if got := cutLongLines(ordinary); got != ordinary {
		t.Fatal("a line within the cap was changed")
	}
	long := strings.Repeat("漢", domainupdates.MaxReleaseNotesBytes/3) + "\nshort\n" + strings.Repeat("b", 3*cutPlainLine+7)
	got := cutLongLines(long)
	for _, line := range strings.Split(got, "\n") {
		if len(line) > cutPlainLine || !utf8.ValidString(line) {
			t.Fatalf("a piece of %d bytes, valid=%v", len(line), utf8.ValidString(line))
		}
	}
	if strings.ReplaceAll(got, "\n", "") != strings.ReplaceAll(long, "\n", "") {
		t.Fatal("cutting lines changed the text")
	}
}
