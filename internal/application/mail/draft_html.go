package mail

import (
	"errors"
	"html"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"unicode"
	"unicode/utf8"

	nethtml "golang.org/x/net/html"
	"golang.org/x/net/html/atom"

	domainmail "einfach-mail/internal/domain/mail"
)

// RichLineBreak breaks a line inside a paragraph, as Shift+Enter does in the
// editor. It is the editor's line separator, U+2028.
const RichLineBreak = '\u2028'

const (
	// MaxRichListIndent is the deepest a list item nests, from 0.
	MaxRichListIndent = 8
	// MaxRichQuoteDepth is the deepest quotations nest.
	MaxRichQuoteDepth = 8
	// maxRichHTMLDepth bounds the element nesting of draft HTML. Our own
	// drafts stay far below it.
	maxRichHTMLDepth = 64
)

var (
	// ErrRichTextNotSupported reports rich text that a draft cannot keep.
	ErrRichTextNotSupported = errors.New("the rich text has parts a draft cannot keep")
	// ErrRichTextLink reports a link that is not https or mailto.
	ErrRichTextLink = errors.New("a link in the rich text is not https or mailto")
)

// RichBlock is what kind of paragraph a RichParagraph is.
type RichBlock int

const (
	RichBody RichBlock = iota
	// RichHeading has a Level from 1 to 6.
	RichHeading
	// RichBullet and RichNumber are list items, and Level is their indent.
	RichBullet
	RichNumber
	// RichCode is one line of a block of code. Its text has no formatting.
	RichCode
)

// RichParagraph is one paragraph that both the composer's editor and a draft
// can hold in full.
type RichParagraph struct {
	Block      RichBlock
	Level      int
	QuoteDepth int
	Runs       []RichRun
}

// RichRun is text with one set of formats. RichLineBreak in Text breaks a line.
type RichRun struct {
	Text                                         string
	Bold, Italic, Underline, Strikethrough, Code bool
	// Link is an https or mailto URL, or "".
	Link string
}

func (r RichRun) sameFormat(other RichRun) bool {
	r.Text, other.Text = "", ""
	return r == other
}

// NewRichDraftBody writes the paragraphs as draft HTML with a plain-text
// companion. Equal paragraphs always give the same body, so a draft that was not
// changed compares equal to the one that was loaded. It returns
// ErrRichTextNotSupported or ErrRichTextLink for paragraphs a draft cannot keep,
// and domainmail.ErrOutgoingBodyTooLarge for a body over the size bound.
func NewRichDraftBody(paragraphs []RichParagraph) (domainmail.OutgoingBody, error) {
	normal, err := normalizeRichParagraphs(paragraphs)
	if err != nil {
		return domainmail.OutgoingBody{}, err
	}
	return domainmail.NewHTMLOutgoingBody(writeRichHTML(normal), richPlainText(normal))
}

// ParseRichDraftHTML reads draft HTML as the server returned it, before any
// sanitizing, and returns its paragraphs. It returns ErrDraftNotEditable unless
// the editor can show all of it: only the tags and attributes our own writer
// uses, around the wrapper the servers add. Anything else, such as styles,
// classes, spans, images, tables, comments, other attributes or links that are
// not https or mailto, refuses the draft, because saving it again would drop
// that part. A body that shows nothing at all has no paragraphs.
func ParseRichDraftHTML(raw string) ([]RichParagraph, error) {
	if len(raw) > domainmail.MaxOutgoingHTMLBytes || !utf8.ValidString(raw) {
		return nil, ErrDraftNotEditable
	}
	doc, err := nethtml.Parse(strings.NewReader(raw))
	if err != nil {
		return nil, ErrDraftNotEditable
	}
	var p richParser
	if !p.document(doc) {
		return nil, ErrDraftNotEditable
	}
	if len(p.paragraphs) == 0 {
		return nil, nil
	}
	normal, err := normalizeRichParagraphs(p.paragraphs)
	if err != nil {
		return nil, ErrDraftNotEditable
	}
	return normal, nil
}

// canonicalDraftBody returns body as the composer writes it, and the paragraphs
// of an HTML body. HTML that shows nothing, such as a server's empty wrapper,
// is empty plain text, as it was before rich text drafts. Other HTML must parse
// as a draft the editor can show, or it is ErrDraftNotEditable.
func canonicalDraftBody(body domainmail.OutgoingBody) (domainmail.OutgoingBody, []RichParagraph, error) {
	if !body.IsHTML() {
		return body, nil, nil
	}
	paragraphs, err := ParseRichDraftHTML(body.HTML())
	if err != nil {
		return domainmail.OutgoingBody{}, nil, err
	}
	if len(paragraphs) == 0 {
		return domainmail.NewPlainOutgoingBody(""), nil, nil
	}
	canonical, err := NewRichDraftBody(paragraphs)
	if err != nil {
		return domainmail.OutgoingBody{}, nil, ErrDraftNotEditable
	}
	return canonical, paragraphs, nil
}

// normalizeRichParagraphs checks the paragraphs and puts them in one form:
// non-breaking spaces become spaces, links take their checked form, empty runs
// go, and neighbouring runs with the same formats join. No paragraphs is one
// empty paragraph, as the editor always has one.
func normalizeRichParagraphs(paragraphs []RichParagraph) ([]RichParagraph, error) {
	if len(paragraphs) == 0 {
		return []RichParagraph{{}}, nil
	}
	out := make([]RichParagraph, 0, len(paragraphs))
	for _, paragraph := range paragraphs {
		normal, err := normalizeRichParagraph(paragraph)
		if err != nil {
			return nil, err
		}
		out = append(out, normal)
	}
	return out, nil
}

func normalizeRichParagraph(p RichParagraph) (RichParagraph, error) {
	if !validRichShape(p) {
		return RichParagraph{}, ErrRichTextNotSupported
	}
	var runs runJoiner
	for _, run := range p.Runs {
		run.Text = strings.ReplaceAll(run.Text, "\u00a0", " ")
		if !validRichText(run.Text, p.Block == RichCode) {
			return RichParagraph{}, ErrRichTextNotSupported
		}
		if p.Block == RichCode && (!run.sameFormat(RichRun{}) || strings.ContainsRune(run.Text, RichLineBreak)) {
			return RichParagraph{}, ErrRichTextNotSupported
		}
		if run.Link != "" {
			link, ok := AllowedExternalMessageURL(run.Link)
			if !ok {
				return RichParagraph{}, ErrRichTextLink
			}
			run.Link = link.URL()
		}
		runs.add(run)
	}
	p.Runs = runs.done()
	return p, nil
}

// runJoiner joins neighbouring runs with the same formats and drops empty
// ones. It builds the text of the last run in place, so joining many runs
// stays linear.
type runJoiner struct {
	runs []RichRun
	last strings.Builder
}

func (j *runJoiner) add(run RichRun) {
	if run.Text == "" {
		return
	}
	if n := len(j.runs); n > 0 && j.runs[n-1].sameFormat(run) {
		j.last.WriteString(run.Text)
		return
	}
	j.closeLast()
	j.last.WriteString(run.Text)
	j.runs = append(j.runs, run)
}

func (j *runJoiner) closeLast() {
	if n := len(j.runs); n > 0 {
		j.runs[n-1].Text = j.last.String()
		j.last.Reset()
	}
}

// done returns the joined runs, or nil when there are none.
func (j *runJoiner) done() []RichRun {
	j.closeLast()
	return j.runs
}

func validRichShape(p RichParagraph) bool {
	if p.QuoteDepth < 0 || p.QuoteDepth > MaxRichQuoteDepth {
		return false
	}
	switch p.Block {
	case RichBody, RichCode:
		return p.Level == 0
	case RichHeading:
		return p.Level >= 1 && p.Level <= 6
	case RichBullet, RichNumber:
		return p.Level >= 0 && p.Level <= MaxRichListIndent
	default:
		return false
	}
}

// validRichText refuses control characters, which HTML cannot carry or folds
// into spaces, except a tab in code, the placeholder of an inline object, and
// the paragraph separator, which the parser refuses in server text.
func validRichText(text string, code bool) bool {
	if !utf8.ValidString(text) {
		return false
	}
	for _, r := range text {
		switch {
		case r == '\t' && code:
		case unicode.IsControl(r), r == '\uFFFC', r == paragraphSeparator:
			return false
		}
	}
	return true
}

const paragraphSeparator = '\u2029'

// hasSeparator reports a line or paragraph separator in server text. The editor
// reads a line separator as its own line break, which the writer sends as
// <br>, so keeping one from the server would add a line on save.
func hasSeparator(text string) bool {
	return strings.ContainsRune(text, RichLineBreak) || strings.ContainsRune(text, paragraphSeparator)
}

func richPlainText(paragraphs []RichParagraph) string {
	lines := make([]string, 0, len(paragraphs))
	for _, p := range paragraphs {
		var line strings.Builder
		for _, run := range p.Runs {
			line.WriteString(run.Text)
		}
		lines = append(lines, strings.ReplaceAll(line.String(), string(RichLineBreak), "\n"))
	}
	return strings.Join(lines, "\n")
}

// writeRichHTML writes paragraphs as an HTML fragment that ParseRichDraftHTML
// reads back to the same paragraphs. A paragraph of a quotation goes in as many
// blockquotes as its depth, list items in nested lists, and lines of code in one
// pre for each run of them.
func writeRichHTML(paragraphs []RichParagraph) string {
	w := richWriter{}
	for _, p := range paragraphs {
		w.paragraph(p)
	}
	w.closeCode()
	w.closeLists(0)
	w.quote(0)
	return w.b.String()
}

type richWriter struct {
	b      strings.Builder
	quotes int
	// lists holds the tags of the open lists, outermost first. Each has an li
	// open.
	lists []string
	// code is true inside a pre, and codeEmpty when its last line is empty.
	code, codeEmpty bool
}

func (w *richWriter) paragraph(p RichParagraph) {
	if p.QuoteDepth != w.quotes {
		w.closeCode()
		w.closeLists(0)
		w.quote(p.QuoteDepth)
	}
	switch p.Block {
	case RichBullet, RichNumber:
		w.closeCode()
		w.listItem(p)
	case RichCode:
		w.closeLists(0)
		if w.code {
			w.b.WriteByte('\n')
		} else {
			w.b.WriteString("<pre><code>")
			w.code = true
		}
		text := ""
		if len(p.Runs) > 0 {
			text = p.Runs[0].Text
		}
		w.b.WriteString(html.EscapeString(text))
		w.codeEmpty = text == ""
	default:
		w.closeCode()
		w.closeLists(0)
		tag := "p"
		if p.Block == RichHeading {
			tag = "h" + strconv.Itoa(p.Level)
		}
		w.b.WriteString("<" + tag + ">")
		writeRichInline(&w.b, p.Runs)
		w.b.WriteString("</" + tag + ">")
	}
}

func (w *richWriter) quote(depth int) {
	for ; w.quotes > depth; w.quotes-- {
		w.b.WriteString("</blockquote>")
	}
	for ; w.quotes < depth; w.quotes++ {
		w.b.WriteString("<blockquote>")
	}
}

// listItem opens the item at its depth. A deeper item than the open lists
// allow opens an empty item for each level it skips, as the editor can indent
// an item past its parent.
func (w *richWriter) listItem(p RichParagraph) {
	tag := "ul"
	if p.Block == RichNumber {
		tag = "ol"
	}
	depth := p.Level + 1
	if len(w.lists) >= depth && w.lists[depth-1] != tag {
		w.closeLists(depth - 1)
	}
	if len(w.lists) >= depth {
		w.closeLists(depth)
		w.b.WriteString("</li>")
	} else {
		for len(w.lists) < depth {
			w.b.WriteString("<" + tag + ">")
			w.lists = append(w.lists, tag)
			if len(w.lists) < depth {
				w.b.WriteString("<li>")
			}
		}
	}
	w.b.WriteString("<li>")
	writeRichInline(&w.b, p.Runs)
}

func (w *richWriter) closeLists(depth int) {
	for len(w.lists) > depth {
		w.b.WriteString("</li></" + w.lists[len(w.lists)-1] + ">")
		w.lists = w.lists[:len(w.lists)-1]
	}
}

// closeCode ends the open pre. A browser shows no line after the last newline
// of a pre, so an empty last line needs one more.
func (w *richWriter) closeCode() {
	if !w.code {
		return
	}
	if w.codeEmpty {
		w.b.WriteByte('\n')
	}
	w.b.WriteString("</code></pre>")
	w.code, w.codeEmpty = false, false
}

// writeRichInline writes runs so a browser shows every space and line: a space
// that HTML would fold away (at the start or end of a line, or after another
// space) is a non-breaking space, and an empty last line, which a browser
// drops after a final <br>, gets one more <br>.
func writeRichInline(b *strings.Builder, runs []RichRun) {
	if len(runs) == 0 {
		b.WriteString("<br>")
		return
	}
	var text []rune
	for _, run := range runs {
		text = append(text, []rune(run.Text)...)
	}
	keep := keptSpaces(text)
	at := 0
	for i := 0; i < len(runs); {
		link := runs[i].Link
		end := i + 1
		for link != "" && end < len(runs) && runs[end].Link == link {
			end++
		}
		if link != "" {
			b.WriteString(`<a href="` + html.EscapeString(link) + `">`)
		}
		for _, run := range runs[i:end] {
			at = writeRichRun(b, run, keep, at)
		}
		if link != "" {
			b.WriteString("</a>")
		}
		i = end
	}
	if text[len(text)-1] == RichLineBreak {
		b.WriteString("<br>")
	}
}

func writeRichRun(b *strings.Builder, run RichRun, keep []bool, at int) int {
	var tags []string
	for _, f := range []struct {
		on  bool
		tag string
	}{{run.Bold, "b"}, {run.Italic, "i"}, {run.Underline, "u"}, {run.Strikethrough, "s"}, {run.Code, "code"}} {
		if f.on {
			tags = append(tags, f.tag)
			b.WriteString("<" + f.tag + ">")
		}
	}
	for _, r := range run.Text {
		switch {
		case r == RichLineBreak:
			b.WriteString("<br>")
		case keep[at]:
			b.WriteString("&nbsp;")
		default:
			writeEscaped(b, r)
		}
		at++
	}
	for _, tag := range slices.Backward(tags) {
		b.WriteString("</" + tag + ">")
	}
	return at
}

// writeEscaped writes r as html.EscapeString would.
func writeEscaped(b *strings.Builder, r rune) {
	switch r {
	case '&':
		b.WriteString("&amp;")
	case '<':
		b.WriteString("&lt;")
	case '>':
		b.WriteString("&gt;")
	case '"':
		b.WriteString("&#34;")
	case '\'':
		b.WriteString("&#39;")
	default:
		b.WriteRune(r)
	}
}

// keptSpaces marks the spaces of text that HTML would fold or trim.
func keptSpaces(text []rune) []bool {
	keep := make([]bool, len(text))
	for i, r := range text {
		if r != ' ' {
			continue
		}
		lineStart := i == 0 || text[i-1] == RichLineBreak
		lineEnd := i == len(text)-1 || text[i+1] == RichLineBreak
		keep[i] = lineStart || lineEnd || text[i-1] == ' '
	}
	return keep
}

// richParser reads the tree of draft HTML. Each method reports whether the
// part it read is one the editor can show.
type richParser struct {
	paragraphs []RichParagraph
}

var charsetToken = regexp.MustCompile(`^[A-Za-z0-9_.:-]{1,40}$`)

// document accepts what Graph and Exchange wrap around a body: a doctype, the
// html, head and body elements without attributes, and meta elements that only
// name the character set.
func (p *richParser) document(doc *nethtml.Node) bool {
	for c := doc.FirstChild; c != nil; c = c.NextSibling {
		switch {
		case c.Type == nethtml.DoctypeNode:
			if !strings.EqualFold(c.Data, "html") || len(c.Attr) > 0 {
				return false
			}
		case isElement(c, atom.Html) && len(c.Attr) == 0:
			if !p.root(c) {
				return false
			}
		default:
			return false
		}
	}
	return true
}

func (p *richParser) root(n *nethtml.Node) bool {
	for c := n.FirstChild; c != nil; c = c.NextSibling {
		switch {
		case isBlank(c):
		case isElement(c, atom.Head) && len(c.Attr) == 0:
			if !headIsHarmless(c) {
				return false
			}
		case isElement(c, atom.Body) && len(c.Attr) == 0:
			if !p.flow(c, 0, 1) {
				return false
			}
		default:
			return false
		}
	}
	return true
}

func headIsHarmless(head *nethtml.Node) bool {
	for c := head.FirstChild; c != nil; c = c.NextSibling {
		if !isBlank(c) && !(isElement(c, atom.Meta) && charsetMeta(c)) {
			return false
		}
	}
	return true
}

// charsetMeta accepts <meta charset="x">, <meta http-equiv="Content-Type"
// content="text/html; charset=x"> and <meta content="text/html; charset=x">.
func charsetMeta(n *nethtml.Node) bool {
	attrs := map[string]string{}
	for _, a := range n.Attr {
		if a.Namespace != "" {
			return false
		}
		attrs[a.Key] = a.Val
	}
	if charset, ok := attrs["charset"]; ok {
		return len(attrs) == 1 && charsetToken.MatchString(charset)
	}
	content, ok := attrs["content"]
	if !ok {
		return false
	}
	want := 1
	if equiv, ok := attrs["http-equiv"]; ok {
		if !strings.EqualFold(equiv, "Content-Type") {
			return false
		}
		want = 2
	}
	if len(attrs) != want {
		return false
	}
	mediaType, charset, ok := strings.Cut(content, ";")
	if !ok || !strings.EqualFold(strings.TrimSpace(mediaType), "text/html") {
		return false
	}
	name, value, ok := strings.Cut(strings.TrimSpace(charset), "=")
	return ok && strings.EqualFold(strings.TrimSpace(name), "charset") && charsetToken.MatchString(strings.TrimSpace(value))
}

// flow reads the blocks of the body or a blockquote. Text between them may only
// be whitespace. Two neighbouring lists of one kind, pres or blockquotes are
// refused, because the editor would join them into one. A list that follows
// another list and opens with a skipped level is refused too, because the
// writer would nest it in the list before.
func (p *richParser) flow(n *nethtml.Node, quotes, depth int) bool {
	if depth > maxRichHTMLDepth {
		return false
	}
	var previous atom.Atom
	for c := n.FirstChild; c != nil; c = c.NextSibling {
		if isBlank(c) {
			continue
		}
		if c.Type != nethtml.ElementNode || len(c.Attr) > 0 {
			return false
		}
		if c.DataAtom == previous && joinsNeighbour(c.DataAtom) {
			return false
		}
		afterList := previous == atom.Ul || previous == atom.Ol
		previous = c.DataAtom
		ok := false
		switch c.DataAtom {
		case atom.P:
			ok = p.textBlock(c, RichBody, 0, quotes, depth+1)
		case atom.H1, atom.H2, atom.H3, atom.H4, atom.H5, atom.H6:
			ok = p.textBlock(c, RichHeading, int(c.Data[1]-'0'), quotes, depth+1)
		case atom.Ul, atom.Ol:
			skipped, listOK := p.list(c, 0, quotes, depth+1)
			ok = listOK && !(skipped && afterList)
		case atom.Pre:
			ok = p.code(c, quotes, depth+1)
		case atom.Blockquote:
			before := len(p.paragraphs)
			ok = quotes < MaxRichQuoteDepth && p.flow(c, quotes+1, depth+1) && len(p.paragraphs) > before
		}
		if !ok {
			return false
		}
	}
	return true
}

func joinsNeighbour(a atom.Atom) bool {
	return a == atom.Ul || a == atom.Ol || a == atom.Pre || a == atom.Blockquote
}

func (p *richParser) textBlock(n *nethtml.Node, block RichBlock, level, quotes, depth int) bool {
	runs, shown, ok := inlineRuns(n.FirstChild, nil, depth)
	if !ok || !shown {
		return false
	}
	p.paragraphs = append(p.paragraphs, RichParagraph{Block: block, Level: level, QuoteDepth: quotes, Runs: runs})
	return true
}

// list reads a ul or ol whose children are li elements. An li holds its own
// line first, then the lists nested in it. An li with no line of its own but a
// nested list is a level the editor skipped, and adds no paragraph. skipped
// reports that the list opens with such a level.
func (p *richParser) list(n *nethtml.Node, indent, quotes, depth int) (skipped, ok bool) {
	if indent > MaxRichListIndent || depth > maxRichHTMLDepth {
		return false, false
	}
	block := RichBullet
	if n.DataAtom == atom.Ol {
		block = RichNumber
	}
	items := 0
	for li := n.FirstChild; li != nil; li = li.NextSibling {
		if isBlank(li) {
			continue
		}
		if !isElement(li, atom.Li) || len(li.Attr) > 0 {
			return false, false
		}
		items++
		nested := li.FirstChild
		for nested != nil && !isElement(nested, atom.Ul) && !isElement(nested, atom.Ol) {
			nested = nested.NextSibling
		}
		runs, shown, ok := inlineRuns(li.FirstChild, nested, depth+1)
		switch {
		case !ok:
			return false, false
		case shown:
			p.paragraphs = append(p.paragraphs, RichParagraph{Block: block, Level: indent, QuoteDepth: quotes, Runs: runs})
		case items > 1 || nested == nil || nested.DataAtom != n.DataAtom:
			// The writer opens a skipped level only as the first item of a new
			// list, with the tag of the item under it.
			return false, false
		default:
			skipped = true
		}
		if !p.nestedLists(nested, indent+1, quotes, depth+2) {
			return false, false
		}
	}
	return skipped, items > 0
}

// nestedLists reads the lists that end an li, from first on. Only lists may
// follow the item's line. Two neighbours of one kind are refused, and so is a
// list after another that opens with a skipped level, as in flow.
func (p *richParser) nestedLists(first *nethtml.Node, indent, quotes, depth int) bool {
	var previous atom.Atom
	for c := first; c != nil; c = c.NextSibling {
		if isBlank(c) {
			continue
		}
		if (!isElement(c, atom.Ul) && !isElement(c, atom.Ol)) || len(c.Attr) > 0 || c.DataAtom == previous {
			return false
		}
		afterList := previous != 0
		previous = c.DataAtom
		if skipped, ok := p.list(c, indent, quotes, depth); !ok || (skipped && afterList) {
			return false
		}
	}
	return true
}

// code reads a pre, with or without one code element in it, as lines of code.
// A browser shows no line after the last newline, so a final newline ends the
// last line instead of starting one.
func (p *richParser) code(n *nethtml.Node, quotes, depth int) bool {
	holder := n
	if c := n.FirstChild; c != nil && c.NextSibling == nil && isElement(c, atom.Code) && len(c.Attr) == 0 {
		holder = c
	}
	var text strings.Builder
	for c := holder.FirstChild; c != nil; c = c.NextSibling {
		if c.Type != nethtml.TextNode || hasSeparator(c.Data) {
			return false
		}
		text.WriteString(c.Data)
	}
	if text.Len() == 0 || depth > maxRichHTMLDepth {
		return false
	}
	lines := strings.Split(strings.NewReplacer("\r\n", "\n", "\r", "\n").Replace(text.String()), "\n")
	if len(lines) > 1 && lines[len(lines)-1] == "" {
		lines = lines[:len(lines)-1]
	}
	for _, line := range lines {
		paragraph := RichParagraph{Block: RichCode, QuoteDepth: quotes}
		if line != "" {
			paragraph.Runs = []RichRun{{Text: line}}
		}
		p.paragraphs = append(p.paragraphs, paragraph)
	}
	return true
}

// inlineRuns reads the nodes from first up to stop as the lines of one
// paragraph. It folds whitespace and trims it at the ends of lines as a browser
// does, keeps non-breaking spaces as spaces, and drops the empty line after a
// final <br>, which a browser does not show. shown is false when the nodes show
// no line at all.
func inlineRuns(first, stop *nethtml.Node, depth int) (runs []RichRun, shown, ok bool) {
	var lines lineCollector
	for c := first; c != stop; c = c.NextSibling {
		if !appendInline(&lines, c, RichRun{}, depth) {
			return nil, false, false
		}
	}
	runs, shown = lines.done()
	return runs, shown, true
}

// richAtom is a piece of text in one format.
type richAtom struct {
	text   string
	format RichRun
}

// lineCollector lays out inline content line by line as it arrives, so it
// keeps only the open line and the joined runs.
type lineCollector struct {
	runs runJoiner
	// line holds the open line, and breakFormat the format of the break
	// before it.
	line        []richAtom
	breakFormat RichRun
	closed      int
	// pieces counts the text nodes and breaks read.
	pieces int
}

func (c *lineCollector) text(format RichRun, text string) {
	c.line = append(c.line, richAtom{text: text, format: format})
	c.pieces++
}

func (c *lineCollector) lineBreak(format RichRun) {
	c.closeLine(foldLine(c.line))
	c.line, c.breakFormat = c.line[:0], format
	c.pieces++
}

func (c *lineCollector) closeLine(folded []richAtom) {
	if c.closed > 0 {
		c.runs.add(withText(c.breakFormat, string(RichLineBreak)))
	}
	for _, a := range folded {
		c.runs.add(withText(a.format, a.text))
	}
	c.closed++
}

// done ends the last line, unless it is the empty line after a final break.
func (c *lineCollector) done() (runs []RichRun, shown bool) {
	last := foldLine(c.line)
	if len(last) == 0 && c.closed == 0 {
		return nil, false
	}
	if len(last) > 0 {
		c.closeLine(last)
	}
	return c.runs.done(), true
}

func withText(format RichRun, text string) RichRun {
	format.Text = text
	return format
}

func appendInline(lines *lineCollector, n *nethtml.Node, format RichRun, depth int) bool {
	if depth > maxRichHTMLDepth {
		return false
	}
	switch n.Type {
	case nethtml.TextNode:
		if hasSeparator(n.Data) {
			return false
		}
		lines.text(format, n.Data)
		return true
	case nethtml.ElementNode:
	default:
		return false
	}
	if n.DataAtom == atom.Br {
		if len(n.Attr) > 0 || n.FirstChild != nil {
			return false
		}
		lines.lineBreak(format)
		return true
	}
	if !applyInlineTag(n, &format) {
		return false
	}
	before := lines.pieces
	for c := n.FirstChild; c != nil; c = c.NextSibling {
		if !appendInline(lines, c, format, depth+1) {
			return false
		}
	}
	// An element with nothing in it shows nothing, and our writer never
	// writes one.
	return lines.pieces > before
}

// applyInlineTag adds the format of an inline element. Only a carries an
// attribute, its href, and only an https or mailto one.
func applyInlineTag(n *nethtml.Node, format *RichRun) bool {
	if n.DataAtom == atom.A {
		if len(n.Attr) != 1 || n.Attr[0].Key != "href" || n.Attr[0].Namespace != "" || format.Link != "" {
			return false
		}
		link, ok := AllowedExternalMessageURL(n.Attr[0].Val)
		if !ok {
			return false
		}
		format.Link = link.URL()
		return true
	}
	if len(n.Attr) > 0 {
		return false
	}
	switch n.DataAtom {
	case atom.B, atom.Strong:
		format.Bold = true
	case atom.I, atom.Em:
		format.Italic = true
	case atom.U:
		format.Underline = true
	case atom.S, atom.Strike, atom.Del:
		format.Strikethrough = true
	case atom.Code:
		format.Code = true
	default:
		return false
	}
	return true
}

// foldLine folds each run of HTML whitespace into one space, drops it at the
// start and end of the line, and then reads non-breaking spaces as spaces.
func foldLine(line []richAtom) []richAtom {
	var out []richAtom
	space := true
	for _, a := range line {
		var b strings.Builder
		for _, r := range a.text {
			if isHTMLSpace(r) {
				if !space {
					b.WriteByte(' ')
					space = true
				}
				continue
			}
			b.WriteRune(r)
			space = false
		}
		if b.Len() > 0 {
			out = append(out, richAtom{text: b.String(), format: a.format})
		}
	}
	for len(out) > 0 {
		last := &out[len(out)-1]
		last.text = strings.TrimSuffix(last.text, " ")
		if last.text != "" {
			break
		}
		out = out[:len(out)-1]
	}
	for i := range out {
		out[i].text = strings.ReplaceAll(out[i].text, "\u00a0", " ")
	}
	return out
}

func isHTMLSpace(r rune) bool {
	return r == ' ' || r == '\t' || r == '\n' || r == '\r' || r == '\f'
}

func isElement(n *nethtml.Node, a atom.Atom) bool {
	return n.Type == nethtml.ElementNode && n.DataAtom == a && n.Namespace == ""
}

// isBlank is text of HTML whitespace only, which shows nothing between
// blocks.
func isBlank(n *nethtml.Node) bool {
	return n.Type == nethtml.TextNode && strings.TrimFunc(n.Data, isHTMLSpace) == ""
}
