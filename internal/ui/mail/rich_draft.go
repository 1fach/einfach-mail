package mail

import (
	"github.com/egoist/mygo/ui/richtext"

	appmail "einfach-mail/internal/application/mail"
)

// draftRichParagraphs maps the editor's text to what a draft keeps. It reports
// false for what a draft cannot keep: images and other inline objects,
// checklists, tables, alignment, fonts, sizes, colors, weights other than bold,
// tags, and paragraphs indented outside a list. The language of a block of code
// is not shown, and is left out.
func draftRichParagraphs(text richtext.Text) ([]appmail.RichParagraph, bool) {
	var out []appmail.RichParagraph
	for _, p := range text.Paragraphs() {
		paragraph, ok := draftRichParagraph(p.Style)
		if !ok {
			return nil, false
		}
		for _, run := range p.Runs {
			r, ok := draftRichRun(run)
			if !ok {
				return nil, false
			}
			paragraph.Runs = append(paragraph.Runs, r)
		}
		out = append(out, paragraph)
	}
	return out, true
}

func draftRichParagraph(st richtext.ParagraphStyle) (appmail.RichParagraph, bool) {
	if st.Row != richtext.NoRow || st.Align != richtext.AlignStart || st.List == richtext.Tasks {
		return appmail.RichParagraph{}, false
	}
	var p appmail.RichParagraph
	if st.Quote {
		p.QuoteDepth = max(1, st.QuoteDepth)
	}
	switch {
	case st.List != richtext.NoList:
		if st.Heading > 0 || st.CodeBlock {
			return appmail.RichParagraph{}, false
		}
		p.Block, p.Level = appmail.RichBullet, st.Indent
		if st.List == richtext.Numbers {
			p.Block = appmail.RichNumber
		}
		return p, true
	case st.Indent > 0 || (st.CodeBlock && st.Heading > 0):
		return appmail.RichParagraph{}, false
	case st.CodeBlock:
		p.Block = appmail.RichCode
	case st.Heading > 0:
		p.Block, p.Level = appmail.RichHeading, st.Heading
	}
	return p, true
}

func draftRichRun(run richtext.Run) (appmail.RichRun, bool) {
	a := run.Attributes
	if a.Font != "" || a.Size != 0 || a.Color.A > 0 || a.Background.A > 0 || a.Tag != "" || a.Attachment != nil {
		return appmail.RichRun{}, false
	}
	switch a.Weight {
	case 0, 400, 700:
	default:
		return appmail.RichRun{}, false
	}
	return appmail.RichRun{
		Text:          run.Text,
		Bold:          a.Weight == 700,
		Italic:        a.Italic,
		Underline:     a.Underline,
		Strikethrough: a.Strikethrough,
		Code:          a.Code,
		Link:          a.Link,
	}, true
}

// draftEditorText is the editor's text of a draft's paragraphs.
func draftEditorText(paragraphs []appmail.RichParagraph) richtext.Text {
	out := make([]richtext.Paragraph, 0, len(paragraphs))
	for _, p := range paragraphs {
		var st richtext.ParagraphStyle
		switch p.Block {
		case appmail.RichHeading:
			st.Heading = p.Level
		case appmail.RichBullet:
			st.List, st.Indent = richtext.Bullets, p.Level
		case appmail.RichNumber:
			st.List, st.Indent = richtext.Numbers, p.Level
		case appmail.RichCode:
			st.CodeBlock = true
		}
		if p.QuoteDepth > 0 {
			st.Quote, st.QuoteDepth = true, p.QuoteDepth
		}
		runs := make([]richtext.Run, 0, len(p.Runs))
		for _, r := range p.Runs {
			a := richtext.Attributes{
				Italic:        r.Italic,
				Underline:     r.Underline,
				Strikethrough: r.Strikethrough,
				Code:          r.Code,
				Link:          r.Link,
			}
			if r.Bold {
				a.Weight = 700
			}
			runs = append(runs, richtext.Run{Text: r.Text, Attributes: a})
		}
		out = append(out, richtext.Paragraph{Style: st, Runs: runs})
	}
	return richtext.TextOf(out...)
}
