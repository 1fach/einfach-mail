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

// The reading column's measure, type and rhythm, from the design.
const (
	readerBodyMaxWidth = 600
	readerBodyBottom   = 28
	readerParagraphGap = 14
	readerListGap      = 10
	readerBulletSize   = 5
	readerBulletTop    = 10
	bulletPrefix       = "•"
)

var readerBodyText = s.Of(s.FontSize(theme.BodyLarge), s.LineHeight(theme.LineReading))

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

func (v *View) buildMessageBody(pane *readerPane, body appmail.MessageBodyForDisplay) {
	switch body.Kind() {
	case appmail.DisplayPlainText:
		text, _ := body.PlainText()
		buildPlainTextBody(text)
	case appmail.DisplaySanitizedHTML:
		sanitized, _ := body.HTML()
		v.buildHTMLBody(pane, sanitized)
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
		ui.Column().Style(s.MaxWidth(readerBodyMaxWidth), s.Padding(0, 0, readerBodyBottom, 0)).Selectable().Children(func() {
			ui.Text(text).Style(readerBodyText)
		})
	})
}

func buildPlainTextFallbackBody(sanitized appmail.SanitizedEmailHTML) {
	const notice = "Rich formatting was removed. Only the beginning of this message is shown as plain text."
	text := extractPreText(sanitized.HTML())
	ui.Column().Key("mail-message-html-fallback").Style(s.Grow(1), s.MinHeight(0), s.Gap(theme.SpaceM)).Children(func() {
		components.InfoBar(components.Fixed(components.InfoBarSpec{
			ID:              "mail-message-html-fallback-status",
			Tone:            theme.ToneInfo,
			Message:         notice,
			AccessibleLabel: notice,
		}))
		ui.ScrollView().Key("mail-message-html-fallback-scroll").Style(s.Grow(1), s.MinHeight(0)).Children(func() {
			ui.Column().Selectable().Style(s.Padding(theme.SpaceM), s.Margin(0, 0, readerBodyBottom, 0), s.Background(theme.Of().Muted), s.Radius(theme.RadiusControl)).Children(func() {
				ui.Text(text).Style(s.Font("monospace"))
			})
		})
	})
}

func (v *View) buildHTMLBody(pane *readerPane, sanitized appmail.SanitizedEmailHTML) {
	ui.Column().Key("mail-message-html-body").Style(s.Grow(1), s.MinHeight(0)).Children(func() {
		v.show(pane.htmlRendered, func() { v.buildRenderedHTML(pane) }, func() {
			v.buildHTMLError(pane)
			v.buildHTMLText(pane, sanitized)
		})
	})
}

// buildHTMLTools is the notice above the attachments and the body: what the
// view shows, the switch between the text and the HTML, and the message's links.
func (v *View) buildHTMLTools(pane *readerPane, sanitized appmail.SanitizedEmailHTML) {
	p := theme.Of()
	ui.Row().Key("mail-message-html-tools").
		Style(
			s.NoShrink(true), s.Padding(htmlToolsPadTop, htmlToolsPadEnd, htmlToolsPadTop, htmlToolsPadStart), s.Gap(theme.SpaceM),
			s.Align(s.Center), s.Background(p.Glass.Banner), s.BorderWidth(1), s.BorderColor(p.Glass.Rim),
			s.Radius(theme.RadiusBanner),
		).
		Children(func() {
			ui.Row().Style(s.Gap(htmlToolsLeadGap), s.Align(s.Center), s.Grow(1), s.MinWidth(0)).Children(func() {
				ui.Icon(icons.Shield).Style(s.FontSize(theme.Length(theme.IconS)), s.TextColor(p.Info.Base), s.NoShrink(true))
				ui.Text(live(v, func() string {
					if pane.htmlRendered() {
						return sanitizedHTMLActiveNotice
					}
					return textOnlyBlockedNotice
				})).
					Role(ui.RoleStatus).
					Style(s.FontSize(theme.Label), s.TextColor(p.Text), s.Grow(1), s.MinWidth(0))
			})
			v.buildHTMLToggle(pane)
			if links := sanitized.ExternalLinks(); len(links) > 0 {
				v.buildMessageLinksButton(pane, links, sanitized.ExternalLinksOmitted())
			}
		})
}

// The notice's paddings and the height of its buttons, from the design.
const (
	htmlToolsPadTop    = 8
	htmlToolsPadEnd    = 8
	htmlToolsPadStart  = 12
	htmlToolsLeadGap   = 10
	htmlToolButtonH    = 28
	htmlToolButtonPadX = 10
)

func (v *View) buildHTMLToggle(pane *readerPane) {
	p := theme.Of()
	label := live(v, func() string {
		switch {
		case pane.htmlRendered():
			return "Show text"
		case pane.detail.htmlState == htmlViewLoading:
			return "Loading HTML…"
		default:
			return "Load HTML"
		}
	})
	disabled := live(v, func() bool {
		return !pane.htmlRendered() && (pane.detail.htmlState == htmlViewLoading || !pane.canLoadHTML())
	})
	ui.ButtonBase().Key("mail-message-toggle-html").
		Label(label).
		Disabled(disabled).
		Tooltip(live(v, func() string {
			switch {
			case pane.htmlRendered():
				return "Return to text-only view"
			case !pane.canLoadHTML():
				return "HTML rendering is unavailable on this system."
			default:
				return "Render sanitized HTML (scripts and remote images stay blocked)"
			}
		})).
		OnClick(v.actIn(pane, func() {
			if pane.htmlRendered() {
				pane.showText()
				return
			}
			v.loadOpenedMessageHTML(pane, theme.IsDark())
		})).
		Style(
			s.Height(theme.Length(htmlToolButtonH)), s.NoShrink(true), s.Padding(0, htmlToolButtonPadX), s.Align(s.Center),
			s.Radius(theme.RadiusXS), s.Background(p.Card), s.BorderWidth(1), s.BorderColor(p.Divider),
			s.Hover(s.Background(p.ListHover.Over(p.Card))), s.Pressed(s.Background(p.Active.Over(p.Card))),
			theme.QuickColors,
		).
		Children(func() {
			ui.Text(label).Style(
				s.SingleLine(true), s.FontSize(theme.Label), s.FontWeight(s.Semibold),
				s.Dynamic(func() s.Attr {
					if disabled() {
						return s.TextColor(p.TextDisabled)
					}
					return s.TextColor(p.TextAccent)
				}),
			)
		})
}

func (v *View) buildHTMLError(pane *readerPane) {
	failed := func() bool { return pane.detail.htmlState == htmlViewFailed && pane.detail.htmlErr != "" }
	v.show(failed, func() {
		ui.Column().Key("mail-message-html-error-host").Style(s.Padding(theme.SpaceS, theme.SpaceL)).Children(func() {
			v.notice(func() (components.InfoBarSpec, bool) {
				return components.InfoBarSpec{
					ID:              "mail-message-html-error",
					Tone:            theme.ToneWarning,
					Message:         pane.detail.htmlErr,
					Alert:           true,
					AccessibleLabel: pane.detail.htmlErr,
				}, failed()
			})
		})
	})
}

func (v *View) buildHTMLText(pane *readerPane, sanitized appmail.SanitizedEmailHTML) {
	blocks := parseSanitizedHTMLBlocks(sanitized.HTML())
	ui.ScrollView().Key("mail-message-html-content-region").Style(s.Grow(1), s.MinHeight(0)).Children(func() {
		ui.Column().Style(s.MaxWidth(readerBodyMaxWidth), s.Gap(readerParagraphGap), s.Padding(0, 0, readerBodyBottom, 0)).Selectable().Children(func() {
			if len(blocks) == 0 {
				ui.Text("").Style(mutedText)
				return
			}
			v.renderBodyBlocks(pane, blocks, "root")
		})
	})
}

func (v *View) buildRenderedHTML(pane *readerPane) {
	reload := v.actIn(pane, func() {
		if pane.htmlRendered() {
			v.syncOpenedHTMLTheme(pane, theme.IsDark())
		}
	})
	outdated := live(v, func() bool { return pane.htmlRendered() && pane.detail.htmlDark != theme.IsDark() })
	ui.Watch(outdated, func(now, _ bool) {
		if now {
			reload()
		}
	})
	if nv := pane.renderer.NativeView(); nv != nil {
		ui.WebView(nv).Key("mail-message-html-webview").Style(s.Grow(1), s.MinHeight(0), s.Margin(0, 0, readerBodyBottom, 0)).Label("Rendered HTML message")
		return
	}
	ui.Column().Key("mail-message-html-webview-fallback").
		Style(s.Grow(1), s.MinHeight(0), s.Padding(theme.SpaceL)).Role(ui.RoleGroup).
		Label("Rendered HTML message").
		Children(func() {
			ui.Text("HTML view active").Style(mutedText)
		})
}

// maxLinkMenuLinks only bounds the menu if the application's own link cap ever
// changes.
const maxLinkMenuLinks = 100

// buildMessageLinksButton checks a chosen link against the app's link policy
// and ui.SafeToOpen again before it opens the system browser.
func (v *View) buildMessageLinksButton(pane *readerPane, links []appmail.ExternalMessageLink, omitted bool) {
	if len(links) > maxLinkMenuLinks {
		links, omitted = links[:maxLinkMenuLinks], true
	}
	p := theme.Of()
	window := ui.Current()
	ui.Button("Links").Key("mail-message-links").
		Label("Message links").
		Tooltip("Message links").
		Style(
			s.Height(theme.Length(htmlToolButtonH)), s.NoShrink(true), s.Padding(0, htmlToolButtonPadX),
			s.Radius(theme.RadiusXS), s.Background(s.Transparent), s.BorderWidth(0),
			s.FontSize(theme.Label), s.FontWeight(s.Medium), s.TextColor(p.TextAccent),
			s.Hover(s.Background(p.ListHover)), s.When(pane.linksOpen.Get, s.Background(p.ListActive)),
			theme.QuickColors,
		).
		PopoverMenuButton(components.GlassMenu(func(m *ui.Menu) {
			m.Style(s.MinWidth(theme.Scaled(linkMenuWidth)))
			m.ItemStyle(s.MinHeight(theme.Scaled(linkMenuRowHeight)))
			for i, link := range links {
				host, rest := linkMenuLabels(link)
				icon := icons.Link
				if strings.HasPrefix(link.URL(), "mailto:") {
					icon = icons.Envelope
				}
				components.MenuItem(m, components.MenuItemSpec{
					Label: host, Subtitle: rest, StrongLabel: true, Icon: icon,
					OnClick: func() { openSafeMessageURL(window, link.URL()) },
				}).ID(fmt.Sprintf("link-%d", i))
			}
			if omitted {
				m.Separator()
				m.Item("Additional links omitted.").Disabled(true)
			}
		}), ui.PopoverMenuButtonOptions{Open: pane.linksOpen})
}

// The Links menu is wider and its rows taller than a command menu's, because
// each names a host and a path.
const (
	linkMenuWidth     = 360
	linkMenuRowHeight = 44
)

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

func (v *View) renderBodyBlocks(pane *readerPane, blocks []bodyBlock, prefix string) {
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
					v.renderBodyBlocks(pane, blk.children, key)
				})
		case blockListItem:
			ui.Row().Key(key).Style(s.Gap(readerListGap), s.Align(s.Start)).Children(func() {
				buildListMarker(blk.prefix)
				ui.Column().Style(s.Grow(1), s.MinWidth(0), s.Gap(theme.SpaceXS)).Children(func() {
					if len(blk.runs) > 0 {
						v.renderInlineRuns(pane, key+"-text", blk.runs)
					}
					if len(blk.children) > 0 {
						v.renderBodyBlocks(pane, blk.children, key+"-sub")
					}
				})
			})
		case blockHeading:
			v.renderInlineRuns(pane, key, blk.runs).
				Style(s.FontWeight(s.Semibold), s.FontSize(headingFontSize(blk.level))).
				Role(ui.RoleHeading).Level(blk.level)
		case blockParagraph:
			v.renderInlineRuns(pane, key, blk.runs)
		}
	}
}

// buildListMarker draws a bullet as a small dot, and a number as text.
func buildListMarker(prefix string) {
	subtle := theme.Of().TextSubtle
	if prefix != bulletPrefix {
		ui.Text(prefix).Style(s.TextColor(subtle), s.NoShrink(true))
		return
	}
	ui.Box().Style(
		s.Width(readerBulletSize), s.Height(readerBulletSize), s.NoShrink(true), s.Radius(theme.RadiusPill),
		s.Background(subtle), s.Margin(readerBulletTop, 0, 0, 0),
	)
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

func (v *View) renderInlineRuns(pane *readerPane, key string, runs []inlineRun) ui.Element {
	window := ui.Current()
	links := make(map[string][]ui.Element)
	text := ui.RichText(func() {
		for i, run := range runs {
			if href := run.style.href; href != "" {
				link := ui.Link(run.text, "").Key(fmt.Sprintf("%s-l-%d", key, i)).
					Style(s.Underline(true), s.TextColor(theme.Of().TextAccent)).
					OnClick(func() { openSafeMessageURL(window, href) })
				applyInlineStyle(link, run.style)
				links[href] = append(links[href], link)
				continue
			}
			applyInlineStyle(ui.Text(run.text), run.style)
		}
	}).Key(key).Style(readerBodyText)
	for href, runs := range links {
		for _, link := range runs {
			v.previewLink(pane, link, href)
		}
	}
	return text
}

// previewLink names the link's destination while the pointer or the keyboard
// focus is on it. A run of text reports neither, but a preview card opens for
// both, so an empty one stands in.
func (v *View) previewLink(pane *readerPane, link ui.Element, href string) {
	shown := ui.NewSignal(false)
	ui.PreviewCardBase(link, func(panel ui.Element) {
		panel.Style(s.Width(0), s.Height(0))
	}, ui.PreviewCardOptions{Delay: -1, CloseDelay: -1, Open: shown})
	enter := v.actIn(pane, func() { pane.previewedLinks = append(pane.previewedLinks, href) })
	leave := v.actIn(pane, func() { pane.stopPreviewing(href) })
	ui.Watch(shown.Get, func(now, before bool) {
		switch {
		case now:
			enter()
		case before:
			leave()
		}
	})
	ui.OnCleanup(func() { pane.stopPreviewing(href) })
}

func applyInlineStyle(el ui.Element, st inlineStyle) {
	if st.bold {
		el.Style(s.FontWeight(s.Semibold))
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
		prefix := bulletPrefix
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

// parseTableRow joins short cells into one line. A row whose cells hold block
// content is a layout row, so each cell renders as its own blocks.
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
