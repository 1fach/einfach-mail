package mail

import (
	"fmt"
	"strings"
	"testing"
	"unicode/utf8"
)

func TestHTMLTextLaysOutListsAndTables(t *testing.T) {
	t.Parallel()
	for name, tc := range map[string]struct{ in, want string }{
		"paragraphs keep one empty line":  {`<p>a</p><p>b</p>`, "a\n\nb"},
		"line break":                      {`<p>a<br>b</p>`, "a\nb"},
		"inline text runs on":             {`<p>a <b>b</b> <i>c</i></p>`, "a b c"},
		"white space collapses":           {"<p>  a \n\t b  </p>", "a b"},
		"bulleted list":                   {`<ul><li>one</li><li>two</li><li>three</li></ul>`, "- one\n- two\n- three"},
		"numbered list":                   {`<ol><li>one</li><li>two</li></ol>`, "1. one\n2. two"},
		"items on separate lines in html": {"<ul>\n<li>one</li>\n<li>two</li>\n</ul>", "- one\n- two"},
		"item with a paragraph":           {`<ul><li><p>one</p></li><li><p>two</p></li></ul>`, "- one\n- two"},
		"item with two paragraphs":        {`<ul><li><p>one</p><p>more</p></li><li>two</li></ul>`, "- one\n\n  more\n- two"},
		"item with a line break":          {`<ul><li>one<br>more</li></ul>`, "- one\n  more"},
		"empty item leaves no marker":     {`<ul><li></li><li>two</li></ul>`, "- two"},
		"nested list is indented": {
			`<ul><li>one<ul><li>a</li><li>b</li></ul></li><li>two</li></ul>`,
			"- one\n  - a\n  - b\n- two",
		},
		"nested numbered list": {
			`<ol><li>one<ol><li>a</li></ol></li><li>two<ul><li>b<ul><li>c</li></ul></li></ul></li></ol>`,
			"1. one\n   1. a\n2. two\n   - b\n     - c",
		},
		"text after a nested list": {
			`<ul><li>one<ul><li>a</li></ul>after</li></ul>`,
			"- one\n  - a\n  after",
		},
		"numbers of ten and more widen the indent": {
			"<ol>" + strings.Repeat("<li>x</li>", 9) + `<li>ten<ul><li>in</li></ul></li></ol>`,
			"1. x\n2. x\n3. x\n4. x\n5. x\n6. x\n7. x\n8. x\n9. x\n10. ten\n    - in",
		},
		"text after an item starts a new line": {`<ul><li>a</li>b</ul>`, "- a\n  b"},
		"numbered list from a start":           {`<ol start="5"><li>five</li><li>six</li></ol>`, "5. five\n6. six"},
		"numbered list from zero":              {`<ol start="0"><li>a</li><li>b</li></ol>`, "0. a\n1. b"},
		"a list that a paragraph splits keeps counting": {
			`<ol><li>a</li><li>b</li></ol><p>x</p><ol start="3"><li>c</li></ol>`,
			"1. a\n2. b\n\nx\n3. c",
		},
		"start that is not a number":     {`<ol start="x"><li>a</li></ol><ol start="-1"><li>b</li></ol><ol start="1000000"><li>c</li></ol>`, "1. a\n1. b\n1. c"},
		"start on a bulleted list":       {`<ul start="5"><li>a</li></ul>`, "- a"},
		"start only counts for its list": {`<ol start="7"><li>a<ol><li>b</li></ol></li><li>c</li></ol>`, "7. a\n   1. b\n8. c"},
		"cell that starts with a space":  {`<table><tr><td>a</td><td> b</td></tr></table>`, "a | b"},
		"list between paragraphs":        {`<p>intro</p><ul><li>x</li></ul><p>outro</p>`, "intro\n- x\n\noutro"},
		"item outside a list":            {`<li>one</li><li>two</li>`, "- one\n- two"},
		"list that is not closed":        {`<ul><li>one<li>two`, "- one\n- two"},
		"stray list end tags":            {`</ul></li>text</ol>`, "text"},
		"data table": {
			`<table><tr><th>Name</th><th>Amount</th></tr><tr><td>Ana</td><td>10</td></tr></table>`,
			"Name | Amount\nAna | 10",
		},
		"data table with sections and paragraphs in cells": {
			`<table><thead><tr><th><p>Name</p></th><th><p>Amount</p></th></tr></thead><tbody><tr><td><p>Ana</p></td><td><p>10</p></td></tr></tbody></table>`,
			"Name | Amount\nAna | 10",
		},
		"data table with three cells and an empty one": {
			`<table><tr><td>a</td><td></td><td>c</td></tr><tr><td>d</td><td>&nbsp;</td><td>f</td></tr></table>`,
			"a | c\nd | f",
		},
		"layout table with one cell per row": {
			`<table><tr><td>Hello</td></tr><tr><td>World</td></tr></table>`,
			"Hello\nWorld",
		},
		"layout table with a spacer cell": {
			`<table><tr><td>&nbsp;</td><td>Hello</td><td></td></tr></table>`,
			"Hello",
		},
		"layout table around a data table": {
			`<table><tr><td><p>Report</p><table><tr><td>a</td><td>b</td></tr><tr><td>c</td><td>d</td></tr></table><p>Bye</p></td></tr></table>`,
			"Report\n\na | b\nc | d\n\nBye",
		},
		"cells that run over several lines are not joined": {
			`<table><tr><td><p>Left</p><p>text</p></td><td>Right</td></tr></table>`,
			"Left\n\ntext\nRight",
		},
		"list in a cell is not joined": {
			`<table><tr><td><ul><li>a</li><li>b</li></ul></td><td>c</td></tr></table>`,
			"- a\n- b\nc",
		},
		"table inside a list item": {
			`<ul><li>one<table><tr><td>a</td><td>b</td></tr></table></li></ul>`,
			"- one\n  a | b",
		},
		"text in a row outside a cell": {
			`<table><tr>lost<td>a</td></tr></table>`,
			"lost | a",
		},
		"cells outside a row":               {`<table><td>a</td><td>b</td></table>`, "a | b"},
		"rows that are not closed":          {`<table><tr><td>a<td>b<tr><td>c<td>d`, "a | b\nc | d"},
		"table that is not closed":          {`<p>x</p><table><tr><td>a</td><td>b</td>`, "x\n\na | b"},
		"caption":                           {`<table><caption>Title</caption><tr><td>a</td><td>b</td></tr></table>`, "Title\na | b"},
		"definition list":                   {`<dl><dt>Term</dt><dd>Text</dd></dl>`, "Term\n\nText"},
		"empty":                             {``, ""},
		"only white space":                  {" \n\t ", ""},
		"entities and unicode":              {`<p>Tom &amp; Jerry — ö</p>`, "Tom & Jerry — ö"},
		"right to left text stays as it is": {`<ul><li dir="rtl">مرحبا</li></ul>`, "- مرحبا"},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			if got := htmlText(tc.in, 1<<20); got != tc.want {
				t.Errorf("htmlText(%q) =\n%q\nwant\n%q", tc.in, got, tc.want)
			}
		})
	}
}

func TestHTMLTextNestingNeverGrowsTheOutputWithoutBound(t *testing.T) {
	t.Parallel()
	const depth = 50_000
	lists := strings.Repeat("<ul><li>x", depth)
	got := htmlText(lists, 1<<20)
	longest := 0
	for _, line := range strings.Split(got, "\n") {
		longest = max(longest, len(line))
	}
	if longest > maxListIndent+len("- x")+len("- ") {
		t.Errorf("a line is %d bytes long, the indent is not bounded", longest)
	}
	if strings.Count(got, "x") != depth {
		t.Errorf("text of %d items, want %d", strings.Count(got, "x"), depth)
	}

	tables := strings.Repeat("<table><tr><td>a</td><td>b</td><td>", depth) + "deep"
	if got := htmlText(tables, 1<<20); !strings.Contains(got, "deep") {
		t.Errorf("text of the innermost cell is lost: %.80q", got)
	}
}

func TestHTMLTextLaysOutOnlyTheFirstTablesOfANest(t *testing.T) {
	t.Parallel()
	// The ninth table is too deep to lay out, so its cells read as running text.
	// Every table that is laid out rewrites its rows once more, and the bound
	// keeps that rework from growing with the depth of the nest.
	const depth = maxTableNesting + 1
	var nest strings.Builder
	for level := 1; level <= depth; level++ {
		fmt.Fprintf(&nest, "<table><tr><td>A%d</td><td>", level)
	}
	nest.WriteString("B")
	nest.WriteString(strings.Repeat("</td></tr></table>", depth))

	const want = "A1 | A2 | A3 | A4 | A5 | A6 | A7 | A8 | A9B"
	if got := htmlText(nest.String(), 1<<20); got != want {
		t.Errorf("htmlText = %q\nwant %q", got, want)
	}
}

func TestHTMLTextCountsFromAStartThatIsBoundedInSizeAndIndent(t *testing.T) {
	t.Parallel()
	const items = 100_000
	long := htmlText(`<ol start="999999">`+strings.Repeat("<li>x</li>", items)+"</ol>", 1<<22)
	lines := strings.Split(long, "\n")
	if len(lines) != items || lines[0] != "999999. x" || lines[items-1] != "1099998. x" {
		t.Errorf("%d lines from %q to %q", len(lines), lines[0], lines[len(lines)-1])
	}
	if len(long) > items*len("1099998. x\n") {
		t.Errorf("text of %d bytes for %d items", len(long), items)
	}

	const depth = 50_000
	nested := htmlText(strings.Repeat(`<ol start="999999"><li>x`, depth), 1<<22)
	longest := 0
	for _, line := range strings.Split(nested, "\n") {
		longest = max(longest, len(line))
	}
	if limit := maxListIndent + len("999999. x"); longest > limit {
		t.Errorf("a line is %d bytes long, want at most %d", longest, limit)
	}
}

func TestHTMLTextStopsAtTheLimitOnACharacterBoundary(t *testing.T) {
	t.Parallel()
	got := htmlText(strings.Repeat("<p>ö ä ü</p>", 1000), 101)
	if len(got) > 101 || !utf8.ValidString(got) {
		t.Errorf("text of %d bytes, valid UTF-8 %v", len(got), utf8.ValidString(got))
	}
	if got == "" {
		t.Error("nothing was read")
	}
}

func FuzzHTMLTextStaysWithinItsLimit(f *testing.F) {
	for _, seed := range []string{
		`<ul><li>a<ul><li>b</li></ul></li></ul>`,
		`<table><tr><td>a</td><td>b</td></tr></table>`,
		`</td></tr></table></li></ul><td>x<tr>y`,
		`<table><tr><td><table><tr><td>a<td>b</table><td>c</table>`,
		`<ol><li><p>a</p></li><li><table><tr><td>b</table>c`,
	} {
		f.Add(seed)
	}
	f.Fuzz(func(t *testing.T, fragment string) {
		const limit = 4096
		got := htmlText(fragment, limit)
		if len(got) > limit {
			t.Fatalf("text of %d bytes over a limit of %d", len(got), limit)
		}
		if strings.HasPrefix(got, "\n") || strings.HasSuffix(got, "\n") || strings.Contains(got, "\n\n\n") {
			t.Fatalf("untidy text %q", got)
		}
	})
}
