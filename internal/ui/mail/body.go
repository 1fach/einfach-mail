package mail

import (
	"fmt"
	"strings"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
	nethtml "golang.org/x/net/html"
	"golang.org/x/net/html/atom"

	appmail "einfach-mail/internal/application/mail"
	"einfach-mail/internal/ui/components"
	"einfach-mail/internal/ui/icons"
	"einfach-mail/internal/ui/theme"
)

const (
	textOnlyBlockedNotice     = "Showing text only. HTML, scripts, and remote images are blocked."
	sanitizedHTMLActiveNotice = "Showing sanitized HTML. Scripts and remote images are blocked."
)

type inlineStyle struct {
	bold          bool
	italic        bool
	underline     bool
	strikethrough bool
	code          bool
	href          string
}

type inlineRun struct {
	text  string
	style inlineStyle
}

type bodyBlockKind int

const (
	blockParagraph bodyBlockKind = iota
	blockHeading
	blockPreformatted
	blockQuote
	blockListItem
	blockRule
)

type bodyBlock struct {
	kind     bodyBlockKind
	level    int
	prefix   string
	runs     []inlineRun
	children []bodyBlock
	preText  string
}

func (v *View) buildMessageBody(body appmail.MessageBodyForDisplay) {
	switch body.Kind() {
	case appmail.DisplayPlainText:
		text, _ := body.PlainText()
		buildPlainTextBody(text)
	case appmail.DisplaySanitizedHTML:
		sanitized, _ := body.HTML()
		v.buildHTMLBody(sanitized)
	case appmail.DisplayPlainTextFallback:
		sanitized, _ := body.HTML()
		buildPlainTextFallbackBody(sanitized)
	case appmail.DisplayHTMLTooLarge:
		const message = "This message is too large to display safely."
		ui.Column().Key("mail-message-body-too-large").
			Style(s.Grow(1), s.MinHeight(0), s.Padding(theme.SpaceL)).
			Children(func() {
				components.InfoBar(components.Fixed(components.InfoBarSpec{
					ID:              "mail-body-too-large-status",
					Tone:            theme.ToneWarning,
					Message:         message,
					AccessibleLabel: message,
				}))
			})
	}
}

func buildPlainTextBody(text string) {
	ui.ScrollView().Key("mail-message-plain-body").Style(s.Grow(1), s.MinHeight(0)).Children(func() {
		ui.Column().Style(s.Padding(theme.SpaceL)).Selectable().Children(func() {
			ui.Text(text)
		})
	})
}

func buildPlainTextFallbackBody(sanitized appmail.SanitizedEmailHTML) {
	const notice = "Rich formatting was removed. Only the beginning of this message is shown as plain text."
	text := extractPreText(sanitized.HTML())
	ui.Column().Key("mail-message-html-fallback").Style(s.Grow(1), s.MinHeight(0), s.Padding(theme.SpaceL), s.Gap(theme.SpaceM)).Children(func() {
		components.InfoBar(components.Fixed(components.InfoBarSpec{
			ID:              "mail-message-html-fallback-status",
			Tone:            theme.ToneInfo,
			Message:         notice,
			AccessibleLabel: notice,
		}))
		ui.ScrollView().Key("mail-message-html-fallback-scroll").Style(s.Grow(1), s.MinHeight(0)).Children(func() {
			ui.Column().Selectable().Style(s.Padding(theme.SpaceM), s.Background(theme.Of().Muted), s.Radius(theme.RadiusControl)).Children(func() {
				ui.Text(text).Style(s.Font("monospace"))
			})
		})
	})
}

// buildHTMLBody builds an HTML body: the tools above it, and its text or, once
// the user has loaded it, the rendered document.
func (v *View) buildHTMLBody(sanitized appmail.SanitizedEmailHTML) {
	ui.Column().Key("mail-message-html-body").Style(s.Grow(1), s.MinHeight(0)).Children(func() {
		v.buildHTMLTools(sanitized)
		v.show(v.htmlRendered, v.buildRenderedHTML, func() {
			v.buildHTMLError()
			v.buildHTMLText(sanitized)
		})
	})
}

// htmlRendered reports whether the reader shows the rendered document.
func (v *View) htmlRendered() bool {
	return v.detail.htmlState == htmlViewLoaded && v.detail.richHTML != nil && v.htmlRenderer() != nil
}

// buildHTMLTools renders the calm tinted banner above an HTML body: the view
// notice, the view toggle button and the message links menu.
func (v *View) buildHTMLTools(sanitized appmail.SanitizedEmailHTML) {
	p := theme.Of()
	ui.Row().Key("mail-message-html-tools").
		Style(s.Margin(theme.SpaceS, theme.SpaceM, 0, theme.SpaceM), s.Padding(theme.SpaceS, theme.SpaceM), s.Gap(theme.SpaceM), s.Align(s.Center), s.Background(p.InfoSoft), s.Radius(theme.RadiusControl)).
		Children(func() {
			ui.Icon(icons.Info).Style(s.FontSize(theme.Body), s.TextColor(p.Info.Base), s.NoShrink(true))
			ui.Text(live(v, func() string {
				if v.htmlRendered() {
					return sanitizedHTMLActiveNotice
				}
				return textOnlyBlockedNotice
			})).
				Role(ui.RoleStatus).
				Style(s.FontSize(theme.Caption), s.TextColor(p.Text), s.Grow(1), s.MinWidth(0))
			v.buildHTMLToggle()
			if links := sanitized.ExternalLinks(); len(links) > 0 {
				v.buildMessageLinksButton(links, sanitized.ExternalLinksOmitted())
			}
		})
}

// buildHTMLToggle is the button between the text and the rendered document.
func (v *View) buildHTMLToggle() {
	ui.Button(live(v, func() string {
		switch {
		case v.htmlRendered():
			return "Show text"
		case v.detail.htmlState == htmlViewLoading:
			return "Loading HTML…"
		default:
			return "Load HTML"
		}
	})).Key("mail-message-toggle-html").
		Disabled(live(v, func() bool {
			return !v.htmlRendered() && (v.detail.htmlState == htmlViewLoading || !v.canLoadHTML())
		})).
		Tooltip(live(v, func() string {
			switch {
			case v.htmlRendered():
				return "Return to text-only view"
			case !v.canLoadHTML():
				return "HTML rendering is unavailable on this system."
			default:
				return "Render sanitized HTML (scripts and remote images stay blocked)"
			}
		})).
		OnClick(v.act(func() {
			if v.htmlRendered() {
				v.showOpenedMessageText()
				return
			}
			v.loadOpenedMessageHTML(theme.IsDark())
		}))
}

func (v *View) buildHTMLError() {
	failed := func() bool { return v.detail.htmlState == htmlViewFailed && v.detail.htmlErr != "" }
	v.show(failed, func() {
		ui.Column().Key("mail-message-html-error-host").Style(s.Padding(theme.SpaceS, theme.SpaceL)).Children(func() {
			v.notice(func() (components.InfoBarSpec, bool) {
				return components.InfoBarSpec{
					ID:              "mail-message-html-error",
					Tone:            theme.ToneWarning,
					Message:         v.detail.htmlErr,
					Alert:           true,
					AccessibleLabel: v.detail.htmlErr,
				}, failed()
			})
		})
	})
}

func (v *View) buildHTMLText(sanitized appmail.SanitizedEmailHTML) {
	blocks := parseSanitizedHTMLBlocks(sanitized.HTML())
	ui.ScrollView().Key("mail-message-html-content-region").Style(s.Grow(1), s.MinHeight(0)).Children(func() {
		ui.Column().Style(s.Padding(theme.SpaceL), s.Gap(theme.SpaceS)).Selectable().Children(func() {
			if len(blocks) == 0 {
				ui.Text("").Style(mutedText)
				return
			}
			v.renderBodyBlocks(blocks, "root")
		})
	})
}

// buildRenderedHTML shows the web view the document was loaded into, and loads
// the document again for each change between the light and the dark theme.
func (v *View) buildRenderedHTML() {
	reload := v.act(func() {
		if v.htmlRendered() {
			v.syncOpenedHTMLTheme(theme.IsDark())
		}
	})
	outdated := live(v, func() bool { return v.htmlRendered() && v.detail.htmlDark != theme.IsDark() })
	ui.Watch(outdated, func(now, _ bool) {
		if now {
			reload()
		}
	})
	if nv := v.htmlRenderer().NativeView(); nv != nil {
		ui.WebView(nv).Key("mail-message-html-webview").Style(s.Grow(1), s.MinHeight(0)).Label("Rendered HTML message")
		return
	}
	ui.Column().Key("mail-message-html-webview-fallback").
		Style(s.Grow(1), s.MinHeight(0), s.Padding(theme.SpaceL)).Role(ui.RoleGroup).
		Label("Rendered HTML message").
		Children(func() {
			ui.Text("HTML view active").Style(mutedText)
		})
}

// maxLinkMenuLinks is how many links the menu lists; the application already
// caps them, so this only keeps the menu bounded if that ever changes.
const maxLinkMenuLinks = 100

// buildMessageLinksButton is the Links menu: each distinct destination in body
// order, the host above the path cut in the middle. A choice opens the system
// browser after the app's own link policy and ui.SafeToOpen allow it again.
func (v *View) buildMessageLinksButton(links []appmail.ExternalMessageLink, omitted bool) {
	if len(links) > maxLinkMenuLinks {
		links, omitted = links[:maxLinkMenuLinks], true
	}
	window := ui.Current()
	ui.Button("Links").Key("mail-message-links").
		Label("Message links").
		Tooltip("Message links").
		PopoverMenuButton(components.GlassMenu(func(m *ui.Menu) {
			for i, link := range links {
				host, rest := linkMenuLabels(link)
				item := m.Item(host).ID(fmt.Sprintf("link-%d", i)).
					OnClick(func() { openSafeMessageURL(window, link.URL()) })
				if rest != "" {
					item.Subtitle(rest)
				}
			}
			if omitted {
				m.Separator()
				m.Item("Additional links omitted.").Disabled(true)
			}
		}), ui.PopoverMenuButtonOptions{Open: v.linksOpen})
}

// linkMenuLabels splits a link for its menu row: the host or address on top,
// and below it the path cut in the middle, or "Email address" for a mailto.
func linkMenuLabels(link appmail.ExternalMessageLink) (host, rest string) {
	preview, ok := components.FormatLinkPreview(link.URL())
	if !ok {
		return link.Host(), ""
	}
	if preview.Scheme == "mailto:" {
		return preview.Host, "Email address"
	}
	return preview.Host, preview.Path
}

func openSafeMessageURL(window *ui.Context, rawURL string) {
	link, allowed := appmail.AllowedExternalMessageURL(rawURL)
	if !allowed || !ui.SafeToOpen(link.URL()) {
		return
	}
	window.OpenURL(link.URL())
}

func (v *View) renderBodyBlocks(blocks []bodyBlock, prefix string) {
	p := theme.Of()
	for i, blk := range blocks {
		key := fmt.Sprintf("%s-%d", prefix, i)
		switch blk.kind {
		case blockRule:
			ui.Divider().Key(key)
		case blockPreformatted:
			ui.Box().Key(key).
				Style(s.Padding(theme.SpaceM), s.Background(p.Muted), s.Radius(theme.RadiusControl)).
				Children(func() {
					ui.Text(blk.preText).Style(s.Font("monospace"), s.FontSize(theme.Caption))
				})
		case blockQuote:
			ui.Column().Key(key).
				Style(s.Padding(0, 0, 0, theme.SpaceM), s.BorderColor(p.Divider), s.Gap(theme.SpaceXS), s.BorderWidth(0, 0, 0, 2)).
				Children(func() {
					v.renderBodyBlocks(blk.children, key)
				})
		case blockListItem:
			ui.Row().Key(key).Style(s.Gap(theme.SpaceS), s.Align(s.Start)).Children(func() {
				ui.Text(blk.prefix).Style(mutedText, s.NoShrink(true))
				ui.Column().Style(s.Grow(1), s.MinWidth(0), s.Gap(theme.SpaceXS)).Children(func() {
					if len(blk.runs) > 0 {
						v.renderInlineRuns(key+"-text", blk.runs)
					}
					if len(blk.children) > 0 {
						v.renderBodyBlocks(blk.children, key+"-sub")
					}
				})
			})
		case blockHeading:
			v.renderInlineRuns(key, blk.runs).
				Style(s.FontWeight(s.Bold), s.FontSize(headingFontSize(blk.level))).
				Role(ui.RoleHeading).Level(blk.level)
		case blockParagraph:
			v.renderInlineRuns(key, blk.runs)
		}
	}
}

func headingFontSize(level int) func() float32 {
	switch level {
	case 1:
		return theme.Title
	case 2:
		return theme.Subtitle
	case 3:
		return theme.Length(17)
	default:
		return theme.Body
	}
}

func (v *View) renderInlineRuns(key string, runs []inlineRun) ui.Element {
	window := ui.Current()
	links := make(map[string][]ui.Element)
	text := ui.RichText(func() {
		for i, run := range runs {
			if href := run.style.href; href != "" {
				link := ui.Link(run.text, "").Key(fmt.Sprintf("%s-l-%d", key, i)).
					OnClick(func() { openSafeMessageURL(window, href) })
				applyInlineStyle(link, run.style)
				links[href] = append(links[href], link)
				continue
			}
			applyInlineStyle(ui.Text(run.text), run.style)
		}
	}).Key(key)
	for href, runs := range links {
		for _, link := range runs {
			v.previewLink(link, href)
		}
	}
	return text
}

// previewLink names the link's destination while the pointer or the keyboard
// focus is on it. A run of text reports neither, but a preview card opens for
// both, so an empty one stands in.
func (v *View) previewLink(link ui.Element, href string) {
	shown := ui.NewSignal(false)
	ui.PreviewCardBase(link, func(panel ui.Element) {
		panel.Style(s.Width(0), s.Height(0))
	}, ui.PreviewCardOptions{Delay: -1, CloseDelay: -1, Open: shown})
	enter := v.act(func() { v.previewedLinks = append(v.previewedLinks, href) })
	leave := v.act(func() { v.stopPreviewing(href) })
	ui.Watch(shown.Get, func(now, before bool) {
		switch {
		case now:
			enter()
		case before:
			leave()
		}
	})
	ui.OnCleanup(v.here(func() { v.stopPreviewing(href) }))
}

func applyInlineStyle(el ui.Element, st inlineStyle) {
	if st.bold {
		el.Style(s.FontWeight(s.Bold))
	}
	if st.italic {
		el.Style(s.Italic(true))
	}
	if st.underline {
		el.Style(s.Underline(true))
	}
	if st.strikethrough {
		el.Style(s.Strikethrough(true))
	}
	if st.code {
		el.Style(s.Font("monospace"), s.TextBackground(theme.Of().Muted))
	}
}

func parseSanitizedHTMLBlocks(fragment string) []bodyBlock {
	doc, err := nethtml.Parse(strings.NewReader("<html><body>" + fragment + "</body></html>"))
	if err != nil {
		return nil
	}
	bodyNode := findBodyNode(doc)
	if bodyNode == nil {
		return nil
	}
	var blocks []bodyBlock
	var inlineBuf []inlineRun
	flushInline := func() {
		trimmed := trimInlineRuns(inlineBuf)
		if len(trimmed) > 0 {
			blocks = append(blocks, bodyBlock{kind: blockParagraph, runs: trimmed})
		}
		inlineBuf = nil
	}
	for child := bodyNode.FirstChild; child != nil; child = child.NextSibling {
		if isBlockElement(child) {
			flushInline()
			blocks = append(blocks, parseBlockNode(child)...)
		} else {
			collectInlineRuns(child, inlineStyle{}, &inlineBuf)
		}
	}
	flushInline()
	return blocks
}

func findBodyNode(n *nethtml.Node) *nethtml.Node {
	if n.Type == nethtml.ElementNode && n.DataAtom == atom.Body {
		return n
	}
	for c := n.FirstChild; c != nil; c = c.NextSibling {
		if found := findBodyNode(c); found != nil {
			return found
		}
	}
	return nil
}

func isBlockElement(n *nethtml.Node) bool {
	if n.Type != nethtml.ElementNode {
		return false
	}
	switch n.DataAtom {
	case atom.P, atom.Div, atom.H1, atom.H2, atom.H3, atom.H4, atom.H5, atom.H6,
		atom.Blockquote, atom.Pre, atom.Ul, atom.Ol, atom.Li, atom.Hr,
		atom.Table, atom.Thead, atom.Tbody, atom.Tfoot, atom.Tr, atom.Dl, atom.Dt, atom.Dd:
		return true
	default:
		return false
	}
}

func parseBlockNode(n *nethtml.Node) []bodyBlock {
	switch n.DataAtom {
	case atom.Hr:
		return []bodyBlock{{kind: blockRule}}
	case atom.Pre:
		txt := strings.TrimRight(collectPlainText(n), "\n")
		if txt == "" {
			return nil
		}
		return []bodyBlock{{kind: blockPreformatted, preText: txt}}
	case atom.Blockquote:
		children := parseContainerChildren(n)
		if len(children) == 0 {
			return nil
		}
		return []bodyBlock{{kind: blockQuote, children: children}}
	case atom.Ul, atom.Ol:
		return parseListNode(n, n.DataAtom == atom.Ol)
	case atom.H1, atom.H2, atom.H3, atom.H4, atom.H5, atom.H6:
		runs := trimInlineRuns(collectAllInline(n))
		if len(runs) == 0 {
			return nil
		}
		return []bodyBlock{{kind: blockHeading, level: headingLevel(n.DataAtom), runs: runs}}
	case atom.Table:
		return parseContainerChildren(n)
	case atom.Tr:
		return parseTableRow(n)
	default:
		return parseContainerChildren(n)
	}
}

func parseContainerChildren(n *nethtml.Node) []bodyBlock {
	var blocks []bodyBlock
	var inlineBuf []inlineRun
	flush := func() {
		trimmed := trimInlineRuns(inlineBuf)
		if len(trimmed) > 0 {
			blocks = append(blocks, bodyBlock{kind: blockParagraph, runs: trimmed})
		}
		inlineBuf = nil
	}
	for c := n.FirstChild; c != nil; c = c.NextSibling {
		if isBlockElement(c) {
			flush()
			blocks = append(blocks, parseBlockNode(c)...)
		} else {
			collectInlineRuns(c, inlineStyle{}, &inlineBuf)
		}
	}
	flush()
	return blocks
}

func parseListNode(n *nethtml.Node, ordered bool) []bodyBlock {
	var items []bodyBlock
	idx := 1
	for c := n.FirstChild; c != nil; c = c.NextSibling {
		if c.Type != nethtml.ElementNode || c.DataAtom != atom.Li {
			continue
		}
		prefix := "•"
		if ordered {
			prefix = fmt.Sprintf("%d.", idx)
			idx++
		}
		var subBlocks []bodyBlock
		var inlineBuf []inlineRun
		for gc := c.FirstChild; gc != nil; gc = gc.NextSibling {
			if isBlockElement(gc) {
				subBlocks = append(subBlocks, parseBlockNode(gc)...)
			} else {
				collectInlineRuns(gc, inlineStyle{}, &inlineBuf)
			}
		}
		runs := trimInlineRuns(inlineBuf)
		if len(runs) > 0 || len(subBlocks) > 0 {
			items = append(items, bodyBlock{
				kind:     blockListItem,
				prefix:   prefix,
				runs:     runs,
				children: subBlocks,
			})
		}
	}
	return items
}

// parseTableRow joins short cells into one "a  |  b" line. A row whose
// cells hold block content is a layout row, so each cell renders as its
// own vertical blocks instead.
func parseTableRow(tr *nethtml.Node) []bodyBlock {
	if nodeContainsBlockElement(tr) {
		var blocks []bodyBlock
		for c := tr.FirstChild; c != nil; c = c.NextSibling {
			if c.Type == nethtml.ElementNode && (c.DataAtom == atom.Td || c.DataAtom == atom.Th) {
				blocks = append(blocks, parseContainerChildren(c)...)
			}
		}
		return blocks
	}
	var runs []inlineRun
	firstCell := true
	for c := tr.FirstChild; c != nil; c = c.NextSibling {
		if c.Type != nethtml.ElementNode || (c.DataAtom != atom.Td && c.DataAtom != atom.Th) {
			continue
		}
		cellRuns := trimInlineRuns(collectAllInline(c))
		if len(cellRuns) == 0 {
			continue
		}
		if !firstCell {
			runs = append(runs, inlineRun{text: "  |  "})
		}
		firstCell = false
		if c.DataAtom == atom.Th {
			for i := range cellRuns {
				cellRuns[i].style.bold = true
			}
		}
		runs = append(runs, cellRuns...)
	}
	if len(runs) == 0 {
		return nil
	}
	return []bodyBlock{{kind: blockParagraph, runs: runs}}
}

// nodeContainsBlockElement reports whether n has a block element at any
// depth.
func nodeContainsBlockElement(n *nethtml.Node) bool {
	for c := n.FirstChild; c != nil; c = c.NextSibling {
		if c.Type != nethtml.ElementNode {
			continue
		}
		if isBlockElement(c) || nodeContainsBlockElement(c) {
			return true
		}
	}
	return false
}

func headingLevel(a atom.Atom) int {
	switch a {
	case atom.H1:
		return 1
	case atom.H2:
		return 2
	case atom.H3:
		return 3
	case atom.H4:
		return 4
	case atom.H5:
		return 5
	default:
		return 6
	}
}

func collectAllInline(n *nethtml.Node) []inlineRun {
	var runs []inlineRun
	for c := n.FirstChild; c != nil; c = c.NextSibling {
		collectInlineRuns(c, inlineStyle{}, &runs)
	}
	return runs
}

func collectInlineRuns(n *nethtml.Node, st inlineStyle, out *[]inlineRun) {
	switch n.Type {
	case nethtml.TextNode:
		collapsed := collapseInlineSpaces(n.Data)
		if collapsed != "" {
			*out = append(*out, inlineRun{text: collapsed, style: st})
		}
	case nethtml.ElementNode:
		if n.DataAtom == atom.Br {
			*out = append(*out, inlineRun{text: "\n", style: st})
			return
		}
		nextStyle := st
		switch n.DataAtom {
		case atom.B, atom.Strong:
			nextStyle.bold = true
		case atom.I, atom.Em:
			nextStyle.italic = true
		case atom.U, atom.Ins:
			nextStyle.underline = true
		case atom.Del, atom.S:
			nextStyle.strikethrough = true
		case atom.Code, atom.Kbd:
			nextStyle.code = true
		case atom.A:
			for _, attr := range n.Attr {
				if attr.Key == "href" {
					if link, ok := appmail.AllowedExternalMessageURL(attr.Val); ok && ui.SafeToOpen(link.URL()) {
						nextStyle.href = link.URL()
					}
					break
				}
			}
		case atom.Img, atom.Script, atom.Style, atom.Iframe, atom.Object, atom.Embed, atom.Svg:
			return
		}
		for c := n.FirstChild; c != nil; c = c.NextSibling {
			collectInlineRuns(c, nextStyle, out)
		}
	}
}

func trimInlineRuns(runs []inlineRun) []inlineRun {
	if len(runs) == 0 {
		return nil
	}
	out := make([]inlineRun, 0, len(runs))
	for _, r := range runs {
		if r.text != "" {
			out = append(out, r)
		}
	}
	if len(out) == 0 {
		return nil
	}
	out[0].text = strings.TrimLeft(out[0].text, " \t")
	out[len(out)-1].text = strings.TrimRight(out[len(out)-1].text, " \t")
	var final []inlineRun
	for _, r := range out {
		if r.text != "" {
			final = append(final, r)
		}
	}
	return final
}

func collapseInlineSpaces(text string) string {
	var b strings.Builder
	prevSpace := false
	for _, r := range text {
		if r == ' ' || r == '\t' || r == '\r' || r == '\n' {
			if !prevSpace {
				b.WriteByte(' ')
				prevSpace = true
			}
			continue
		}
		prevSpace = false
		b.WriteRune(r)
	}
	return b.String()
}

func collectPlainText(n *nethtml.Node) string {
	var b strings.Builder
	var walk func(*nethtml.Node)
	walk = func(node *nethtml.Node) {
		if node.Type == nethtml.TextNode {
			b.WriteString(node.Data)
			return
		}
		if node.Type == nethtml.ElementNode && node.DataAtom == atom.Br {
			b.WriteByte('\n')
			return
		}
		for c := node.FirstChild; c != nil; c = c.NextSibling {
			walk(c)
		}
	}
	walk(n)
	return b.String()
}

func extractPreText(fragment string) string {
	doc, err := nethtml.Parse(strings.NewReader("<html><body>" + fragment + "</body></html>"))
	if err != nil {
		return ""
	}
	body := findBodyNode(doc)
	if body == nil {
		return ""
	}
	return strings.TrimSpace(collectPlainText(body))
}
