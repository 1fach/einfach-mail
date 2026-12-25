package mail

import (
	"bytes"
	"strconv"
	"strings"

	nethtml "golang.org/x/net/html"
	"golang.org/x/net/html/atom"
)

const (
	// maxListIndent bounds how far a nested list moves right. A deeper list
	// keeps this indent, so a body of nothing but nested lists cannot grow
	// without bound.
	maxListIndent = 16
	// maxTableNesting bounds the tables inside tables that are laid out as rows.
	// A deeper table is read as running text. Every row of an outer table is
	// laid out once more after its inner tables, so the bound also bounds that
	// rework.
	maxTableNesting = 8
	cellSeparator   = " | "
)

// blockElements start and end a line. Lists and tables are laid out apart.
var blockElements = map[atom.Atom]bool{
	atom.Blockquote: true, atom.Br: true, atom.Caption: true, atom.Dd: true, atom.Div: true,
	atom.Dl: true, atom.Dt: true, atom.H1: true, atom.H2: true, atom.H3: true, atom.H4: true,
	atom.H5: true, atom.H6: true, atom.Hr: true, atom.P: true, atom.Pre: true,
}

// htmlText returns the text of a cleaned HTML fragment as a plain text view or
// quote shows it, at most limit bytes. It reads the fragment as it comes and
// does not build a tree, so markup nested as deep as the sanitizer lets through
// costs no more than markup that is flat.
//
//   - A block starts a line. Two blocks in a row leave one empty line.
//   - A list item starts with "- ", or with its number in an ordered list, and
//     is the next line with no empty line between items. A nested list is
//     indented under its item, and a line the item goes on with is aligned
//     with its text.
//   - A table row is one line, its cells apart with " | ", when it has two
//     cells with text and none of them runs over more than one line. Cells that
//     are empty are left out. A row of any other kind, such as a layout table
//     with one cell per row, shows its cells one under the other with no
//     separator.
func htmlText(fragment string, limit int) string {
	var r textRenderer
	tokenizer := nethtml.NewTokenizer(strings.NewReader(fragment))
	for len(r.out) < limit {
		kind := tokenizer.Next()
		if kind == nethtml.ErrorToken {
			break
		}
		switch kind {
		case nethtml.TextToken:
			r.text(string(tokenizer.Text()))
		case nethtml.StartTagToken, nethtml.SelfClosingTagToken:
			name, hasAttributes := tokenizer.TagName()
			tag := atom.Lookup(name)
			if tag == atom.Ol {
				r.pushList(true, listStart(tokenizer, hasAttributes))
				continue
			}
			r.start(tag)
		case nethtml.EndTagToken:
			name, _ := tokenizer.TagName()
			r.end(atom.Lookup(name))
		}
	}
	for i := len(r.tables) - 1; i >= 0; i-- {
		r.endRow(&r.tables[i])
	}
	return tidyLines(boundedPrefix(string(r.out), limit))
}

// textRenderer holds what htmlText has written and the open lists and tables.
// The input is unbalanced markup, so every end tag may find nothing to close.
type textRenderer struct {
	out    []byte
	lists  []listLevel
	tables []tableLevel
	// marker is the bullet or number of an item that has no text yet. It is
	// written with the first text, so an item that opens with a paragraph keeps
	// its marker on the line of its text.
	marker string
	// loose stands for the list of an item that has no list around it.
	loose listLevel
}

type listLevel struct {
	ordered bool
	// next is the number of the next item of an ordered list.
	next int
	// indent is the columns before a marker, itemIndent those before the text of
	// the current item.
	indent, itemIndent int
}

type tableLevel struct {
	// inert is a table nested deeper than maxTableNesting.
	inert    bool
	rowOpen  bool
	rowStart int
	cells    []cellSpan
}

// cellSpan is the bytes of out a cell wrote. end is -1 while the cell is open.
type cellSpan struct{ start, end int }

func (r *textRenderer) start(tag atom.Atom) {
	switch tag {
	case atom.Ul:
		r.pushList(false, 1)
	case atom.Li:
		r.ensureLineStart()
		r.startItem()
	case atom.Table:
		r.lineBreak()
		r.pushTable()
	case atom.Tr:
		if table := r.activeTable(); table != nil {
			r.endRow(table)
			r.ensureLineStart()
			table.rowOpen, table.rowStart = true, len(r.out)
			return
		}
		r.ensureLineStart()
	case atom.Td, atom.Th:
		if table := r.activeTable(); table != nil {
			r.startCell(table)
		}
	default:
		if blockElements[tag] {
			r.lineBreak()
		}
	}
}

func (r *textRenderer) end(tag atom.Atom) {
	switch tag {
	case atom.Ul, atom.Ol:
		r.ensureLineStart()
		if len(r.lists) > 0 {
			r.lists = r.lists[:len(r.lists)-1]
		}
	case atom.Li:
		r.ensureLineStart()
		r.marker = ""
	case atom.Table:
		if len(r.tables) == 0 {
			r.lineBreak()
			return
		}
		r.endRow(&r.tables[len(r.tables)-1])
		r.tables = r.tables[:len(r.tables)-1]
		r.lineBreak()
	case atom.Tr:
		if table := r.activeTable(); table != nil {
			r.endRow(table)
			return
		}
		r.ensureLineStart()
	case atom.Td, atom.Th:
		if table := r.activeTable(); table != nil {
			r.closeCell(table)
		}
	default:
		if blockElements[tag] {
			r.lineBreak()
		}
	}
}

func (r *textRenderer) text(raw string) {
	text := collapseSpace(raw)
	if r.atLineStart() || r.endsWithSpace() {
		text = strings.TrimLeft(text, " ")
	}
	if text == "" {
		return
	}
	if table := r.activeTable(); table != nil && table.rowOpen && !table.cellOpen() {
		if strings.TrimSpace(text) == "" {
			return
		}
		// Text a row holds outside a cell is a cell of its own.
		r.startCell(table)
	}
	switch {
	case r.marker != "":
		r.out = append(r.out, r.marker...)
		r.marker = ""
	case r.atLineStart():
		r.out = append(r.out, strings.Repeat(" ", r.continuationIndent())...)
	}
	r.out = append(r.out, text...)
}

func (r *textRenderer) atLineStart() bool {
	return len(r.out) == 0 || r.out[len(r.out)-1] == '\n'
}

func (r *textRenderer) endsWithSpace() bool {
	return len(r.out) > 0 && r.out[len(r.out)-1] == ' '
}

// ensureLineStart ends the line that is open, if any.
func (r *textRenderer) ensureLineStart() {
	if !r.atLineStart() {
		r.out = append(r.out, '\n')
	}
}

// lineBreak ends the line that is open and leaves an empty one, unless an item
// waits for its text: then the break would only separate the marker from it.
func (r *textRenderer) lineBreak() {
	if r.marker == "" {
		r.out = append(r.out, '\n')
	}
}

// pushList opens a list. first is the number of its first item, which only an
// ordered list shows.
func (r *textRenderer) pushList(ordered bool, first int) {
	r.ensureLineStart()
	indent := 0
	if n := len(r.lists); n > 0 {
		indent = min(r.lists[n-1].itemIndent, maxListIndent)
	}
	r.lists = append(r.lists, listLevel{ordered: ordered, next: first, indent: indent, itemIndent: indent})
}

func (r *textRenderer) startItem() {
	level := &r.loose
	if n := len(r.lists); n > 0 {
		level = &r.lists[n-1]
	}
	mark := "- "
	if level.ordered {
		mark = strconv.Itoa(level.next) + ". "
		level.next++
	}
	level.itemIndent = level.indent + len(mark)
	r.marker = strings.Repeat(" ", level.indent) + mark
}

// continuationIndent is the columns a line that goes on inside a list item
// starts with, so it lines up with the text of the item.
func (r *textRenderer) continuationIndent() int {
	if n := len(r.lists); n > 0 {
		return r.lists[n-1].itemIndent
	}
	return 0
}

func (r *textRenderer) pushTable() {
	r.tables = append(r.tables, tableLevel{inert: len(r.tables) >= maxTableNesting})
}

// activeTable is the table a row or cell belongs to, or nil outside a table and
// inside one that is too deep to lay out.
func (r *textRenderer) activeTable() *tableLevel {
	if n := len(r.tables); n > 0 && !r.tables[n-1].inert {
		return &r.tables[n-1]
	}
	return nil
}

func (t *tableLevel) cellOpen() bool {
	return len(t.cells) > 0 && t.cells[len(t.cells)-1].end < 0
}

func (r *textRenderer) startCell(table *tableLevel) {
	if !table.rowOpen {
		r.ensureLineStart()
		table.rowOpen, table.rowStart = true, len(r.out)
	}
	r.closeCell(table)
	table.cells = append(table.cells, cellSpan{start: len(r.out), end: -1})
}

func (r *textRenderer) closeCell(table *tableLevel) {
	if table.cellOpen() {
		table.cells[len(table.cells)-1].end = len(r.out)
	}
}

// endRow lays out the row that is open. Cells are written one after the other
// as they come, because whether they share a line depends on all of them.
func (r *textRenderer) endRow(table *tableLevel) {
	if !table.rowOpen {
		return
	}
	r.closeCell(table)
	table.rowOpen = false
	cells := table.cells
	table.cells = table.cells[:0]

	filled, multiline := r.measureRow(cells)
	if filled < 2 {
		// Nothing to join. The row stays as written, so a table that lays out a
		// whole page is not copied.
		r.ensureLineStart()
		return
	}
	separator := cellSeparator
	if multiline {
		separator = "\n"
	}
	var row []byte
	for _, cell := range cells {
		text := trimCell(r.out[cell.start:cell.end], len(row) == 0)
		if len(text) == 0 {
			continue
		}
		if len(row) > 0 {
			row = append(row, separator...)
		}
		row = append(row, text...)
	}
	r.out = append(append(r.out[:table.rowStart], row...), '\n')
}

// measureRow counts the cells of a row that hold text, and reports whether one
// of them runs over more than one line.
func (r *textRenderer) measureRow(cells []cellSpan) (filled int, multiline bool) {
	for _, cell := range cells {
		text := bytes.Trim(r.out[cell.start:cell.end], " \n")
		if len(text) == 0 {
			continue
		}
		filled++
		multiline = multiline || bytes.IndexByte(text, '\n') >= 0
	}
	return filled, multiline
}

// trimCell drops the line breaks and spaces around the text of a cell. The
// indentation of a line that follows a line break stays. So does the
// indentation of the first cell of a row, which starts a line of the result.
func trimCell(cell []byte, first bool) []byte {
	cell = bytes.TrimRight(cell, " \n")
	if first || (len(cell) > 0 && cell[0] == '\n') {
		return bytes.TrimLeft(cell, "\n")
	}
	return bytes.TrimLeft(cell, " ")
}

// listStart is the number an ol starts at: its start attribute when it is a
// number of the form the sanitizers let through, else 1.
func listStart(tokenizer *nethtml.Tokenizer, hasAttributes bool) int {
	for more := hasAttributes; more; {
		var key, value []byte
		key, value, more = tokenizer.TagAttr()
		if string(key) != "start" || !listStartPattern.Match(value) {
			continue
		}
		if number, err := strconv.Atoi(string(value)); err == nil {
			return number
		}
	}
	return 1
}

// tidyLines drops the spaces that end a line, the empty lines at the start and
// end, and every empty line that follows an empty line.
func tidyLines(text string) string {
	lines := strings.Split(text, "\n")
	kept := lines[:0]
	for _, line := range lines {
		line = strings.TrimRight(line, " ")
		if line != "" || (len(kept) > 0 && kept[len(kept)-1] != "") {
			kept = append(kept, line)
		}
	}
	return strings.TrimRight(strings.Join(kept, "\n"), "\n")
}
