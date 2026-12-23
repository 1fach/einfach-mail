package mail

import (
	"fmt"
	"strings"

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

func (v *View) buildMessageBody(c *ui.Context, p theme.Palette) {
	body := v.detail.opened.Body()
	switch body.Kind() {
	case appmail.DisplayPlainText:
		text, _ := body.PlainText()
		buildPlainTextBody(c, text)
	case appmail.DisplaySanitizedHTML:
		sanitized, _ := body.HTML()
		if v.detail.htmlState == htmlViewLoaded && v.detail.richHTML != nil && v.opts.HTMLRenderer != nil {
			v.buildRenderedHTMLBody(c, sanitized, p)
		} else {
			v.buildTextFirstHTMLBody(c, sanitized, p)
		}
	case appmail.DisplayPlainTextFallback:
		sanitized, _ := body.HTML()
		buildPlainTextFallbackBody(c, sanitized, p)
	case appmail.DisplayHTMLTooLarge:
		ui.Column(c.Key("mail-message-body-too-large")).
			Grow(1).
			MinHeight(0).
			Padding(theme.SpaceL).
			Children(func() {
				components.InfoBar(c, components.InfoBarSpec{
					ID:              "mail-body-too-large-status",
					Tone:            theme.ToneWarning,
					Message:         "This message is too large to display safely.",
					AccessibleLabel: "This message is too large to display safely.",
				})
			})
	}
}

func buildPlainTextBody(c *ui.Context, text string) {
	ui.Scroll(c.Key("mail-message-plain-body")).Grow(1).MinHeight(0).Children(func() {
		ui.Column(c).Padding(theme.SpaceL).Selectable().Children(func() {
			ui.Text(c, text)
		})
	})
}

func buildPlainTextFallbackBody(c *ui.Context, sanitized appmail.SanitizedEmailHTML, p theme.Palette) {
	const notice = "Rich formatting was removed. Only the beginning of this message is shown as plain text."
	text := extractPreText(sanitized.HTML())
	ui.Column(c.Key("mail-message-html-fallback")).Grow(1).MinHeight(0).Padding(theme.SpaceL).Gap(theme.SpaceM).Children(func() {
		components.InfoBar(c, components.InfoBarSpec{
			ID:              "mail-message-html-fallback-status",
			Tone:            theme.ToneInfo,
			Message:         notice,
			AccessibleLabel: notice,
		})
		ui.Scroll(c.Key("mail-message-html-fallback-scroll")).Grow(1).MinHeight(0).Children(func() {
			ui.Column(c).Selectable().Padding(theme.SpaceM).Background(p.Muted).Radius(theme.RadiusControl).Children(func() {
				ui.Text(c, text).Font("monospace")
			})
		})
	})
}

// buildHTMLTools renders the calm tinted banner above an HTML body: the view
// notice, the view toggle button and the message links menu.
func (v *View) buildHTMLTools(
	c *ui.Context,
	p theme.Palette,
	notice string,
	sanitized appmail.SanitizedEmailHTML,
	toggle func(),
) {
	links := sanitized.ExternalLinks()
	ui.Row(c.Key("mail-message-html-tools")).
		Margin(theme.SpaceS, theme.SpaceM, 0, theme.SpaceM).
		Padding(theme.SpaceS, theme.SpaceM).
		Gap(theme.SpaceM).
		AlignItems(ui.Center).
		Background(p.InfoSoft).
		Radius(theme.RadiusControl).
		Children(func() {
			ui.Icon(c, icons.Info).FontSize(theme.Body(c)).TextColor(p.Info.Base).Shrink(0)
			ui.Text(c, notice).
				Role(ui.RoleStatus).
				FontSize(theme.Caption(c)).
				TextColor(p.Text).
				Grow(1).
				MinWidth(0)
			toggle()
			if len(links) > 0 {
				v.buildMessageLinksButton(c, links, sanitized.ExternalLinksOmitted(), c.Services())
			}
		})
}

func (v *View) buildTextFirstHTMLBody(c *ui.Context, sanitized appmail.SanitizedEmailHTML, p theme.Palette) {
	svc := c.Services()
	blocks := parseSanitizedHTMLBlocks(sanitized.HTML())

	ui.Column(c.Key("mail-message-html-body")).Grow(1).MinHeight(0).Children(func() {
		v.buildHTMLTools(c, p, textOnlyBlockedNotice, sanitized, func() {
			loading := v.detail.htmlState == htmlViewLoading
			label, tooltip := "Load HTML", "Render sanitized HTML (scripts and remote images stay blocked)"
			if loading {
				label = "Loading HTML…"
			}
			if !v.canLoadHTML() {
				tooltip = "HTML rendering is unavailable on this system."
			}
			dark := p.Dark
			ui.Button(c.Key("mail-message-toggle-html"), label).
				Disabled(loading || !v.canLoadHTML()).
				Tooltip(tooltip).
				OnClick(v.bind(func() { v.loadOpenedMessageHTML(dark) }))
		})
		if v.detail.htmlState == htmlViewFailed && v.detail.htmlErr != "" {
			ui.Column(c.Key("mail-message-html-error-host")).Padding(theme.SpaceS, theme.SpaceL).Children(func() {
				components.InfoBar(c, components.InfoBarSpec{
					ID:              "mail-message-html-error",
					Tone:            theme.ToneWarning,
					Message:         v.detail.htmlErr,
					Alert:           true,
					AccessibleLabel: v.detail.htmlErr,
				})
			})
		}

		ui.Scroll(c.Key("mail-message-html-content-region")).Grow(1).MinHeight(0).Children(func() {
			ui.Column(c).Padding(theme.SpaceL).Gap(theme.SpaceS).Selectable().Children(func() {
				if len(blocks) == 0 {
					ui.Text(c, "").TextColor(p.TextMuted)
					return
				}
				renderBodyBlocks(c, blocks, p, svc, &v.hoveredLink, "root")
			})
		})
	})
}

func (v *View) buildRenderedHTMLBody(c *ui.Context, sanitized appmail.SanitizedEmailHTML, p theme.Palette) {
	if v.detail.htmlDark != p.Dark {
		v.syncOpenedHTMLTheme(p.Dark)
	}
	ui.Column(c.Key("mail-message-html-body")).Grow(1).MinHeight(0).Children(func() {
		v.buildHTMLTools(c, p, sanitizedHTMLActiveNotice, sanitized, func() {
			ui.Button(c.Key("mail-message-toggle-html"), "Show text").
				Tooltip("Return to text-only view").
				OnClick(v.bind(v.showOpenedMessageText))
		})
		if nv := v.opts.HTMLRenderer.NativeView(); nv != nil {
			ui.WebView(c.Key("mail-message-html-webview"), nv).Grow(1).MinHeight(0).Label("Rendered HTML message")
			return
		}
		ui.Column(c.Key("mail-message-html-webview-fallback")).
			Grow(1).
			MinHeight(0).
			Role(ui.RoleGroup).
			Label("Rendered HTML message").
			Padding(theme.SpaceL).
			Children(func() {
				ui.Text(c, "HTML view active").TextColor(p.TextMuted)
			})
	})
}

// maxLinkMenuLinks is how many links the menu lists; the application already
// caps them, so this only keeps the menu bounded if that ever changes.
const maxLinkMenuLinks = 100

// buildMessageLinksButton is the Links menu: each distinct destination in body
// order, the host above the path cut in the middle. A choice opens the system
// browser after the app's own link policy and ui.SafeToOpen allow it again.
func (v *View) buildMessageLinksButton(
	c *ui.Context,
	links []appmail.ExternalMessageLink,
	omitted bool,
	svc ui.Services,
) {
	v.linksButtonBuilt = true
	opts := components.GlassMenuButtonOptions(c)
	opts.Open = &v.linksOpen
	ui.Button(c.Key("mail-message-links"), "Links").
		Label("Message links").
		Tooltip("Message links").
		PopoverMenuButton(func(m *ui.Menu) {
			for i, link := range links {
				if i >= maxLinkMenuLinks {
					omitted = true
					break
				}
				host, rest := linkMenuLabels(link)
				item := m.Item(host).ID(fmt.Sprintf("link-%d", i))
				if rest != "" {
					item.Subtitle(rest)
				}
				if item.Chosen() {
					openSafeMessageURL(svc, link.URL())
				}
			}
			if omitted {
				m.Separator()
				m.Item("Additional links omitted.").Disabled(true)
			}
		}, opts)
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

func openSafeMessageURL(svc ui.Services, rawURL string) {
	link, allowed := appmail.AllowedExternalMessageURL(rawURL)
	if !allowed || !ui.SafeToOpen(link.URL()) {
		return
	}
	svc.OpenURL(link.URL())
}

func renderBodyBlocks(
	c *ui.Context,
	blocks []bodyBlock,
	p theme.Palette,
	svc ui.Services,
	hover *string,
	prefix string,
) {
	for i, blk := range blocks {
		key := fmt.Sprintf("%s-%d", prefix, i)
		switch blk.kind {
		case blockRule:
			ui.Divider(c.Key(key))
		case blockPreformatted:
			ui.Box(c.Key(key)).
				Padding(theme.SpaceM).
				Background(p.Muted).
				Radius(theme.RadiusControl).
				Children(func() {
					ui.Text(c, blk.preText).Font("monospace").FontSize(theme.Caption(c))
				})
		case blockQuote:
			ui.Column(c.Key(key)).
				PaddingLeft(theme.SpaceM).
				BorderWidth(0, 0, 0, 2).
				BorderColor(p.Divider).
				Gap(theme.SpaceXS).
				Children(func() {
					renderBodyBlocks(c, blk.children, p, svc, hover, key)
				})
		case blockListItem:
			ui.Row(c.Key(key)).Gap(theme.SpaceS).AlignItems(ui.Start).Children(func() {
				ui.Text(c, blk.prefix).TextColor(p.TextMuted).Shrink(0)
				ui.Column(c).Grow(1).MinWidth(0).Gap(theme.SpaceXS).Children(func() {
					if len(blk.runs) > 0 {
						renderInlineRuns(c, key+"-text", blk.runs, p, svc, hover)
					}
					if len(blk.children) > 0 {
						renderBodyBlocks(c, blk.children, p, svc, hover, key+"-sub")
					}
				})
			})
		case blockHeading:
			rt := renderInlineRuns(c, key, blk.runs, p, svc, hover)
			rt.Bold().FontSize(headingFontSize(c, blk.level)).Role(ui.RoleHeading).Level(blk.level)
		case blockParagraph:
			renderInlineRuns(c, key, blk.runs, p, svc, hover)
		}
	}
}

func headingFontSize(c *ui.Context, level int) float32 {
	switch level {
	case 1:
		return theme.Title(c)
	case 2:
		return theme.Subtitle(c)
	case 3:
		return theme.Scaled(c, 17)
	default:
		return theme.Body(c)
	}
}

func renderInlineRuns(
	c *ui.Context,
	key string,
	runs []inlineRun,
	p theme.Palette,
	svc ui.Services,
	hover *string,
) ui.Element {
	return ui.RichText(c.Key(key)).Children(func() {
		for i, run := range runs {
			if run.style.href != "" {
				href := run.style.href
				lnk := ui.Link(c.Key(fmt.Sprintf("%s-l-%d", key, i)), run.text, "").
					OnClick(func() { openSafeMessageURL(svc, href) })
				applyInlineStyle(lnk, run.style, p)
				if hover != nil && (lnk.Hovered() || lnk.Focused()) {
					*hover = href
				}
				continue
			}
			txt := ui.Text(c, run.text)
			applyInlineStyle(txt, run.style, p)
		}
	})
}

func applyInlineStyle(el ui.Element, st inlineStyle, p theme.Palette) {
	if st.bold {
		el.Bold()
	}
	if st.italic {
		el.Italic()
	}
	if st.underline {
		el.Underline()
	}
	if st.strikethrough {
		el.Strikethrough()
	}
	if st.code {
		el.Font("monospace").TextBackground(p.Muted)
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

func collapseInlineSpaces(s string) string {
	var b strings.Builder
	prevSpace := false
	for _, r := range s {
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
