package mail

import (
	"strconv"
	"strings"

	"github.com/egoist/mygo/ui/richtext"
)

// plainPartOf is the message as plain text: what goes out beside the HTML of a
// formatted message and what "Send as plain text" leaves. A message with no
// formatting is its text as it is. A formatted one carries its structure as
// marks, so that nothing a person wrote is lost.
func plainPartOf(text richtext.Text) string {
	if !hasRichFormatting(text) {
		return cleanRichPlainText(text)
	}
	return richPlainText(text)
}

// richPlainText writes lists as "- " and "1. " items nested by two spaces a
// level, quotes with "> " for each level and a link's address after its text
// when the address differs from it.
func richPlainText(text richtext.Text) string {
	var lines []string
	var counts []int
	for _, paragraph := range text.Paragraphs() {
		style := paragraph.Style
		counts = numberItems(counts, style)
		prefix, rest := lineMarks(style, counts)
		body := strings.Split(paragraphPlainText(paragraph.Runs), "\n")
		for i, line := range body {
			if i == 0 {
				lines = append(lines, prefix+line)
			} else {
				lines = append(lines, rest+line)
			}
		}
	}
	return strings.Join(lines, "\n")
}

// numberItems counts the numbered items of each level that sit next to each
// other. A paragraph that is not an item ends every count, an item ends the
// counts of the levels below it, and a bullet ends the count of its level.
func numberItems(counts []int, style richtext.ParagraphStyle) []int {
	if style.List == richtext.NoList {
		return counts[:0]
	}
	level := style.Indent
	for len(counts) <= level {
		counts = append(counts, 0)
	}
	counts = counts[:level+1]
	if style.List == richtext.Numbers {
		counts[level]++
	} else {
		counts[level] = 0
	}
	return counts
}

// lineMarks is what starts the first line of a paragraph and what starts the
// lines after a soft break in it.
func lineMarks(style richtext.ParagraphStyle, counts []int) (first, rest string) {
	quote := ""
	if style.Quote {
		quote = strings.Repeat("> ", max(1, style.QuoteDepth))
	}
	var marker string
	switch style.List {
	case richtext.Bullets:
		marker = "- "
	case richtext.Numbers:
		marker = strconv.Itoa(counts[style.Indent]) + ". "
	case richtext.Tasks:
		marker = "- [ ] "
		if style.Checked {
			marker = "- [x] "
		}
	default:
		return quote, quote
	}
	indent := strings.Repeat("  ", style.Indent)
	return quote + indent + marker, quote + indent + strings.Repeat(" ", len(marker))
}

// paragraphPlainText is the text of the runs of a paragraph, its soft breaks
// as newlines and its inline objects left out. A link's address follows the
// last of its runs, unless the text is the address.
func paragraphPlainText(runs []richtext.Run) string {
	var out, label strings.Builder
	link := ""
	endLink := func() {
		if link != "" && !isLinkText(label.String(), link) {
			out.WriteString(" (" + link + ")")
		}
		label.Reset()
		link = ""
	}
	for _, run := range runs {
		if run.Attributes.Link != link {
			endLink()
			link = run.Attributes.Link
		}
		piece := strings.ReplaceAll(run.Text, "\uFFFC", "")
		piece = strings.ReplaceAll(piece, string(richtext.LineSeparator), "\n")
		out.WriteString(piece)
		label.WriteString(piece)
	}
	endLink()
	return out.String()
}

// isLinkText is true when text already tells the address of a link: the
// address itself, or the address of a mail link without its scheme.
func isLinkText(text, link string) bool {
	text = strings.TrimSpace(text)
	return text == link || text == strings.TrimPrefix(link, "mailto:")
}
