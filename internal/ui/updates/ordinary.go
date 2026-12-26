package updates

import (
	"strings"
	"unicode/utf8"

	"github.com/egoist/mygo/ui/markdown/parser"
)

// MyGo's Markdown view lays a document out in the first frame and again at each
// width, on the UI thread. Its cost grows faster than the text for a few
// shapes: many inline objects, such as code spans, in one long paragraph, and a
// block inside quotes or list items that lazy continuation lines keep open, so
// that each of its lines is laid out at the width of the deepest level. Notes
// within the size cap can take minutes that way. Ordinary notes are short
// paragraphs and lists a few levels deep, so only notes of that shape render as
// Markdown. The rest show as plain text, with long lines cut where text layout
// is quick, because it too is slow for one line of tens of thousands of bytes
// with no space in it.
const (
	maxNoteBlock = 4096 // bytes of a paragraph, heading or table cell
	maxNoteDepth = 4    // quotes and list items around a block
	// A line of the plain text with more than maxPlainLine bytes is cut into
	// pieces of cutPlainLine. Text layout takes less than a tenth of the time for
	// pieces of this length than for one line of 64 KiB.
	maxPlainLine = 500
	cutPlainLine = 250
)

// noteDisplay is how the notes of the release in the window show: as Markdown,
// or as the plain text. It is decided once for a text of notes, as parsing 64 KiB
// is no work for each change of the window.
type noteDisplay struct {
	text     string
	markdown bool
	plain    string
}

func newNoteDisplay(text string) noteDisplay {
	if ordinaryNotes(text) {
		return noteDisplay{text: text, markdown: true}
	}
	return noteDisplay{text: text, plain: cutLongLines(text)}
}

// ordinaryNotes reports whether the notes, read as the Markdown view reads
// them, have no paragraph, heading or table cell of more than maxNoteBlock
// bytes and no block in more than maxNoteDepth quotes, list items and
// footnotes. A block holds its lazy continuation lines, so the depth of a block
// is that of the container it sits in, and its size counts them.
func ordinaryNotes(text string) bool {
	// Parse reads the extensions the Markdown view reads by default.
	doc := parser.Parse(text)
	depth := make([]int, doc.Len())
	for i := 1; i < doc.Len(); i++ {
		block := doc.Block(i)
		depth[i] = depth[block.Parent]
		switch block.Kind {
		case parser.Quote, parser.Item, parser.FootnoteDefinition:
			depth[i]++
		case parser.Paragraph, parser.Heading, parser.TableCell:
			if block.End-block.Start > maxNoteBlock {
				return false
			}
		}
		if depth[i] > maxNoteDepth {
			return false
		}
	}
	return true
}

// cutLongLines breaks lines of more than maxPlainLine bytes into pieces of at
// most cutPlainLine bytes, at rune boundaries.
func cutLongLines(text string) string {
	if len(text) <= maxPlainLine {
		return text
	}
	var out strings.Builder
	out.Grow(len(text) + len(text)/cutPlainLine)
	for i, line := range strings.Split(text, "\n") {
		if i > 0 {
			out.WriteByte('\n')
		}
		if len(line) > maxPlainLine {
			for len(line) > cutPlainLine {
				cut := cutPlainLine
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
