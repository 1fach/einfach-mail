package mail_test

import (
	"fmt"
	"strings"

	nethtml "golang.org/x/net/html"
	"golang.org/x/net/html/atom"

	appmail "einfach-mail/internal/application/mail"
)

// renderedDocument is how a browser shows an HTML body, written without any of
// the draft parser's code: one entry per line, with its block, quotation depth,
// list position and formatted text. The fuzz test compares the raw document
// with the HTML a save would write, so the parser is not its own judge.
func renderedDocument(raw string) ([]string, error) {
	doc, err := nethtml.Parse(strings.NewReader(raw))
	if err != nil {
		return nil, err
	}
	var r oracleRenderer
	if body := findBody(doc); body != nil {
		r.flow(body, 0, "")
	}
	return r.lines, nil
}

func findBody(n *nethtml.Node) *nethtml.Node {
	if n.Type == nethtml.ElementNode && n.DataAtom == atom.Body {
		return n
	}
	for c := n.FirstChild; c != nil; c = c.NextSibling {
		if b := findBody(c); b != nil {
			return b
		}
	}
	return nil
}

type oracleRenderer struct{ lines []string }

func (r *oracleRenderer) flow(n *nethtml.Node, quotes int, lists string) {
	for c := n.FirstChild; c != nil; c = c.NextSibling {
		if c.Type != nethtml.ElementNode {
			continue
		}
		switch c.DataAtom {
		case atom.P, atom.H1, atom.H2, atom.H3, atom.H4, atom.H5, atom.H6:
			r.inline(children(c, nil), fmt.Sprintf("%s q%d %s", c.Data, quotes, lists))
		case atom.Ul, atom.Ol:
			r.list(c, quotes, lists)
		case atom.Pre:
			r.pre(c, quotes)
		case atom.Blockquote:
			r.flow(c, quotes+1, lists)
		}
	}
}

// list numbers every item, bullets included, so an item that moves to another
// list or parent shows up as a difference.
func (r *oracleRenderer) list(n *nethtml.Node, quotes int, lists string) {
	ordinal := 0
	for li := n.FirstChild; li != nil; li = li.NextSibling {
		if li.Type != nethtml.ElementNode || li.DataAtom != atom.Li {
			continue
		}
		ordinal++
		path := fmt.Sprintf("%s/%s%d", lists, n.Data, ordinal)
		var nested *nethtml.Node
		for c := li.FirstChild; c != nil && nested == nil; c = c.NextSibling {
			if c.Type == nethtml.ElementNode && (c.DataAtom == atom.Ul || c.DataAtom == atom.Ol) {
				nested = c
			}
		}
		r.inline(children(li, nested), fmt.Sprintf("li q%d %s", quotes, path))
		for c := nested; c != nil; c = c.NextSibling {
			if c.Type == nethtml.ElementNode && (c.DataAtom == atom.Ul || c.DataAtom == atom.Ol) {
				r.list(c, quotes, path)
			}
		}
	}
}

// pre shows its text line by line, with no line after a final newline. A
// carriage return shows as a space (CSS Text 3).
func (r *oracleRenderer) pre(n *nethtml.Node, quotes int) {
	var text strings.Builder
	var collect func(*nethtml.Node)
	collect = func(n *nethtml.Node) {
		for c := n.FirstChild; c != nil; c = c.NextSibling {
			if c.Type == nethtml.TextNode {
				text.WriteString(c.Data)
			}
			collect(c)
		}
	}
	collect(n)
	lines := strings.Split(strings.ReplaceAll(text.String(), "\r", " "), "\n")
	if len(lines) > 1 && lines[len(lines)-1] == "" {
		lines = lines[:len(lines)-1]
	}
	for _, line := range lines {
		r.lines = append(r.lines, fmt.Sprintf("pre q%d | %q", quotes, line))
	}
}

func children(n, stop *nethtml.Node) []*nethtml.Node {
	var out []*nethtml.Node
	for c := n.FirstChild; c != stop; c = c.NextSibling {
		out = append(out, c)
	}
	return out
}

type oracleChar struct {
	r      rune
	format string
	brk    bool
}

// inline lays out inline content as CSS white-space: normal does. A run of
// whitespace is one space in the format of its first character, spaces at the
// start and end of a line go, a no-break space is a visible space, and a final
// <br> adds no line. A block that shows no line at all adds nothing.
func (r *oracleRenderer) inline(nodes []*nethtml.Node, key string) {
	var chars []oracleChar
	for _, n := range nodes {
		chars = appendOracleInline(chars, n, "")
	}
	lines := [][]oracleChar{nil}
	for _, c := range chars {
		if c.brk {
			lines = append(lines, nil)
			continue
		}
		lines[len(lines)-1] = append(lines[len(lines)-1], c)
	}
	for i := range lines {
		lines[i] = collapseOracleLine(lines[i])
	}
	if len(lines) == 1 && len(lines[0]) == 0 {
		return
	}
	if len(lines[len(lines)-1]) == 0 {
		lines = lines[:len(lines)-1]
	}
	for _, line := range lines {
		r.lines = append(r.lines, key+" | "+oracleSegments(line))
	}
}

func appendOracleInline(chars []oracleChar, n *nethtml.Node, format string) []oracleChar {
	switch n.Type {
	case nethtml.TextNode:
		for _, c := range n.Data {
			chars = append(chars, oracleChar{r: c, format: format})
		}
		return chars
	case nethtml.ElementNode:
	default:
		return chars
	}
	switch n.DataAtom {
	case atom.Br:
		return append(chars, oracleChar{brk: true})
	case atom.B, atom.Strong:
		format = addOracleFormat(format, "bold")
	case atom.I, atom.Em:
		format = addOracleFormat(format, "italic")
	case atom.U:
		format = addOracleFormat(format, "underline")
	case atom.S, atom.Strike, atom.Del:
		format = addOracleFormat(format, "strike")
	case atom.Code:
		format = addOracleFormat(format, "code")
	case atom.A:
		// Link cleanup is shared with the reader and checked there, so the
		// target is compared in its checked form.
		for _, a := range n.Attr {
			if link, ok := appmail.AllowedExternalMessageURL(a.Val); ok && a.Key == "href" {
				format = addOracleFormat(format, "link="+link.URL())
			}
		}
	}
	for c := n.FirstChild; c != nil; c = c.NextSibling {
		chars = appendOracleInline(chars, c, format)
	}
	return chars
}

// addOracleFormat keeps formats sorted so nesting order does not matter.
func addOracleFormat(format, add string) string {
	parts := strings.Fields(format)
	for _, p := range parts {
		if p == add {
			return format
		}
	}
	parts = append(parts, add)
	for i := len(parts) - 1; i > 0 && parts[i] < parts[i-1]; i-- {
		parts[i], parts[i-1] = parts[i-1], parts[i]
	}
	return strings.Join(parts, " ")
}

func collapseOracleLine(line []oracleChar) []oracleChar {
	var out []oracleChar
	space := true
	for _, c := range line {
		if strings.ContainsRune(" \t\n\r\f", c.r) {
			if !space {
				out = append(out, oracleChar{r: ' ', format: c.format})
				space = true
			}
			continue
		}
		space = false
		if c.r == '\u00a0' {
			c.r = ' '
		}
		out = append(out, c)
	}
	if n := len(out); n > 0 && out[n-1].r == ' ' && space {
		out = out[:n-1]
	}
	return out
}

func oracleSegments(line []oracleChar) string {
	var b strings.Builder
	format := "\x00"
	for _, c := range line {
		if c.format != format {
			format = c.format
			fmt.Fprintf(&b, "[%s]", format)
		}
		b.WriteRune(c.r)
	}
	return b.String()
}
