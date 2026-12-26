package updates

import (
	"strings"
	"unicode/utf8"
)

// MyGo's Markdown view lays a document out in the first frame, on the UI
// thread. Its cost grows faster than the text for a few shapes: a very long
// line, and many backticks, brackets, quote marks, entities, table bars or
// nested list markers in one block. Notes within the size cap can take minutes
// that way. Ordinary notes are short lines of prose with a few links, so only
// notes of that shape render as Markdown. The rest show as plain text, with
// lines cut at the same length, because text layout is also slow for one line
// of tens of thousands of bytes with no space in it.
const (
	maxNoteLine  = 500  // bytes in a line
	maxNoteMarks = 1000 // marks in all the notes
	// cutNoteLine is the longest piece of a line that shows as plain text. Text
	// layout takes less than a tenth of the time for pieces of this length than
	// for one line of 64 KiB.
	cutNoteLine = 250
)

// ordinaryNotes reports whether every line is at most maxNoteLine bytes and
// the notes hold at most maxNoteMarks marks. A mark is a backtick, bracket,
// quote mark, ampersand or table bar, or a quote mark, bullet or number that
// opens a line.
func ordinaryNotes(text string) bool {
	marks := 0
	for line := range strings.SplitSeq(text, "\n") {
		if len(line) > maxNoteLine {
			return false
		}
		opening := true
		for i := 0; i < len(line); i++ {
			c := line[i]
			if opening && strings.IndexByte(" \t>-+*0123456789.)", c) >= 0 {
				if c != ' ' && c != '\t' {
					marks++
				}
				continue
			}
			opening = false
			switch c {
			case '`', '[', ']', '>', '&', '|':
				marks++
			}
		}
		if marks > maxNoteMarks {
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
