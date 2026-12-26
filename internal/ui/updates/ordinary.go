package updates

import (
	"strings"
	"unicode/utf8"

	"github.com/egoist/mygo/ui/markdown/parser"
)

// MyGo's Markdown view lays a document out in the first frame and again at each
// width, on the UI thread. Its cost grows faster than the text for a few
// shapes: a very long line, many backticks, brackets, entities or table bars
// in one block, and a block inside quotes or list items that lazy continuation
// lines keep open, so that each of its lines is laid out at the width of the
// deepest level. Notes within the size cap can take minutes that way. Ordinary
// notes are short lines of prose with a few links and lists at most a few
// levels deep, so only notes of that shape render as Markdown. The rest show as
// plain text, with lines cut at a length where text layout is quick, because
// it too is slow for one line of tens of thousands of bytes with no space in it.
const (
	maxNoteLine  = 500  // bytes in a line
	maxNoteMarks = 2500 // marks in all the notes, enough for the 20 releases MyGo joins
	maxNoteDepth = 4    // quotes and list items around a block
	// cutNoteLine is the longest piece of a line that shows as plain text. Text
	// layout takes less than a tenth of the time for pieces of this length than
	// for one line of 64 KiB.
	cutNoteLine = 250
)

// ordinaryNotes reports whether every line is at most maxNoteLine bytes, the
// notes hold at most maxNoteMarks marks, and no block of the notes, read as the
// Markdown view reads them, sits in more than maxNoteDepth quotes and list
// items. A mark is a backtick, bracket, ampersand or table bar.
func ordinaryNotes(text string) bool {
	marks := 0
	for line := range strings.SplitSeq(text, "\n") {
		if len(line) > maxNoteLine {
			return false
		}
		for i := 0; i < len(line); i++ {
			switch line[i] {
			case '`', '[', ']', '&', '|':
				marks++
			}
		}
		if marks > maxNoteMarks {
			return false
		}
	}
	// Parse reads the extensions the Markdown view reads by default.
	return withinNoteDepth(parser.Parse(text))
}

// withinNoteDepth reports whether blocks nest in at most maxNoteDepth quotes,
// list items and footnotes. A block holds its lazy continuation lines, so the
// depth of a block is that of the container it sits in.
func withinNoteDepth(doc *parser.Document) bool {
	depth := make([]int, doc.Len())
	for i := 1; i < doc.Len(); i++ {
		block := doc.Block(i)
		depth[i] = depth[block.Parent]
		switch block.Kind {
		case parser.Quote, parser.Item, parser.FootnoteDefinition:
			depth[i]++
		}
		if depth[i] > maxNoteDepth {
			return false
		}
	}
	return true
}

// cutLongLines breaks lines of more than maxNoteLine bytes into pieces of at
// most cutNoteLine bytes, at rune boundaries.
func cutLongLines(text string) string {
	if len(text) <= maxNoteLine {
		return text
	}
	var out strings.Builder
	out.Grow(len(text) + len(text)/cutNoteLine)
	for i, line := range strings.Split(text, "\n") {
		if i > 0 {
			out.WriteByte('\n')
		}
		if len(line) > maxNoteLine {
			for len(line) > cutNoteLine {
				cut := cutNoteLine
				for cut > 0 && !utf8.RuneStart(line[cut]) {
					cut--
				}
				out.WriteString(line[:cut])
				out.WriteByte('\n')
				line = line[cut:]
			}
		}
		out.WriteString(line)
	}
	return out.String()
}
