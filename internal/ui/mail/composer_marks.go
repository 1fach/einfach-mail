package mail

import (
	"unicode/utf8"

	"github.com/egoist/mygo/ui"
	"github.com/egoist/mygo/ui/richtext"
)

// typedMark is a mark the design lets a person type at the start of a body
// paragraph, finished with a space, to make that paragraph a block.
type typedMark struct {
	text string
	set  func(*richtext.ParagraphStyle)
}

// typedMarks are the only four. No other character typed in a message is ever
// taken for formatting.
var typedMarks = []typedMark{
	{"- ", func(s *richtext.ParagraphStyle) { s.List = richtext.Bullets }},
	{"1. ", func(s *richtext.ParagraphStyle) { s.List = richtext.Numbers }},
	{"> ", func(s *richtext.ParagraphStyle) { s.Quote = true }},
	{"# ", func(s *richtext.ParagraphStyle) { s.Heading = composerHeadingLevel }},
}

// markState is what the conversion of a typed mark needs between two edits.
type markState struct {
	// text is the document after the last edit, to tell the edit that typed a
	// space from one that did something else with the same result.
	text richtext.Text
	// convertedVersion is the document's version just after a conversion, and
	// convertedAt where its paragraph starts: while both hold, Backspace takes
	// the conversion back.
	convertedVersion uint64
	convertedAt      int
}

// afterEdit runs after each edit the person makes in the message. Where the
// edit typed the space that finishes a mark at the start of a body paragraph,
// the paragraph becomes its block, as a step of undo of its own, so that
// Ctrl+Z brings the typed mark back as text.
func (cs *composerState) afterEdit(convert bool) {
	text := ui.Untrack(cs.doc.Text)
	prev := cs.marks.text
	cs.marks.text = text
	if !convert {
		return
	}
	anchor, caret := cs.doc.Selection()
	if anchor != caret {
		return
	}
	for _, mark := range typedMarks {
		if start, ok := typedMarkStart(text, caret, mark); ok && onlySpaceTyped(prev, text, caret) {
			cs.convertMark(mark, start, caret)
			return
		}
	}
}

// typedMarkStart is where the paragraph starts when mark ends at caret and
// opens a body paragraph.
func typedMarkStart(text richtext.Text, caret int, mark typedMark) (int, bool) {
	n := utf8.RuneCountInString(mark.text)
	start := caret - n
	if start < 0 || text.Slice(start, caret).String() != mark.text {
		return 0, false
	}
	if start > 0 && text.Slice(start-1, start).String() != "\n" {
		return 0, false
	}
	style := text.ParagraphStyleAt(start)
	style.ID = ""
	return start, style == richtext.ParagraphStyle{}
}

// onlySpaceTyped is true when text is prev with one space more before caret.
// A paste, a composition that commits, an undo and a deletion are not.
func onlySpaceTyped(prev, text richtext.Text, caret int) bool {
	return text.Len() == prev.Len()+1 && text.Slice(caret-1, caret).String() == " " && text.Delete(caret-1, caret).Equal(prev)
}

func (cs *composerState) convertMark(mark typedMark, start, caret int) {
	cs.doc.Edit(func(e *richtext.Edit) {
		e.ReplaceString(start, caret, "", richtext.Attributes{})
		e.FormatParagraphs(start, start, mark.set)
		e.Select(start, start)
	})
	cs.marks.text = ui.Untrack(cs.doc.Text)
	cs.marks.convertedVersion = ui.Untrack(cs.doc.Version)
	cs.marks.convertedAt = start
}

// undoConversion takes a conversion back when Backspace comes right after it,
// so that the typed mark returns instead of vanishing. It reports whether it
// did.
func (cs *composerState) undoConversion() bool {
	m := &cs.marks
	if m.convertedVersion == 0 || ui.Untrack(cs.doc.Version) != m.convertedVersion {
		return false
	}
	anchor, caret := cs.doc.Selection()
	if anchor != caret || caret != m.convertedAt {
		return false
	}
	*m = markState{}
	cs.doc.Undo()
	m.text = ui.Untrack(cs.doc.Text)
	return true
}
