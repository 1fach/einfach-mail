package mail

import (
	"github.com/egoist/mygo/ui"
	"github.com/egoist/mygo/ui/richtext"
)

// The room of a list and of a quote, in pixels at the design's text size: 12
// around the block and 4 between its items. It is how the page looks and is
// never part of the message.
const (
	composerBlockGap float32 = 12
	composerItemGap  float32 = 4
)

// blockSpace tells the editor how much room to add above a paragraph so that a
// list or a quote has block above and below it and item between its items. The
// editor's theme already puts body between two body paragraphs, and a quote
// counts as one of them. The answer for the whole text is made once for each
// text, as the editor asks for each paragraph in view, and kept through a
// letter typed or deleted, which cannot change it.
type blockSpace struct {
	doc         *richtext.Document
	block, item float32
	// body is the room the theme leaves between two body paragraphs.
	body  float32
	text  richtext.Text
	above []float32
	// measures counts how often the room of the whole text was worked out.
	measures int
}

func newBlockSpace(doc *richtext.Document, scale, body float32) *blockSpace {
	return &blockSpace{doc: doc, block: composerBlockGap * scale, item: composerItemGap * scale, body: body}
}

// Above is the room to add above paragraph p.
func (s *blockSpace) Above(p int) float32 {
	text := ui.Untrack(s.doc.Text)
	switch {
	case s.above != nil && text.Same(s.text):
	case s.above != nil && oneLetterEdit(s.text, text, ui.Untrack(s.caret)):
		s.text = text
	default:
		s.measure(text)
	}
	if p < 0 || p >= len(s.above) {
		return 0
	}
	return s.above[p]
}

func (s *blockSpace) caret() int {
	_, caret := s.doc.Selection()
	return caret
}

// oneLetterEdit is true when text is old with one letter more or less in a
// paragraph that keeps its style.
func oneLetterEdit(old, text richtext.Text, caret int) bool {
	step := text.Len() - old.Len()
	return (step == 1 || step == -1) && text.ParagraphCount() == old.ParagraphCount() &&
		text.ParagraphStyleAt(caret) == old.ParagraphStyleAt(caret)
}

func (s *blockSpace) measure(text richtext.Text) {
	s.measures++
	s.text = text
	s.above = make([]float32, 0, text.ParagraphCount())
	var prev richtext.ParagraphStyle
	// The styles are read in place, which costs a fifth of what reading the
	// paragraphs with their runs does. The text comes back as it was.
	text.FormatParagraphs(0, text.Len(), func(style *richtext.ParagraphStyle) {
		above := float32(0)
		if len(s.above) > 0 {
			above = s.between(prev, *style)
		}
		s.above = append(s.above, above)
		prev = *style
	})
}

// between is the room to add between two paragraphs, over what the theme has.
func (s *blockSpace) between(prev, cur richtext.ParagraphStyle) float32 {
	a, b := blockOf(prev), blockOf(cur)
	if a == noBlock && b == noBlock {
		return 0
	}
	want := s.block
	if a == b {
		want = s.item
	}
	themed := float32(0)
	if bodyLike(prev) && bodyLike(cur) {
		themed = s.body
	}
	return want - themed
}

type blockKind uint8

const (
	noBlock blockKind = iota
	listBlock
	quoteBlock
)

func blockOf(style richtext.ParagraphStyle) blockKind {
	switch {
	case style.List != richtext.NoList:
		return listBlock
	case style.Quote:
		return quoteBlock
	}
	return noBlock
}

// bodyLike is a paragraph the editor's theme spaces as a body paragraph.
func bodyLike(style richtext.ParagraphStyle) bool {
	return style.Heading == 0 && style.List == richtext.NoList && !style.CodeBlock && style.Row == richtext.NoRow
}
