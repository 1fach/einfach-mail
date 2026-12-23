package mail

import (
	"fmt"
	"strings"

	mygostyle "github.com/egoist/mygo/style"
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

func (v *View) buildMessageBody(p theme.Palette) {
	body := v.detail.opened.Body()
	// TODO(mygo 1.0): this switch runs once, as the view is made: if it depends on state, use ui.Show, ui.For or ui.Dynamic
	switch body.Kind() {
	case appmail.DisplayPlainText:
		text, _ := body.PlainText()
		buildPlainTextBody(text)
	case appmail.DisplaySanitizedHTML:
		sanitized, _ := body.HTML()
		if v.detail.htmlState == htmlViewLoaded && v.detail.richHTML != nil && v.opts.HTMLRenderer != nil {
			v.buildRenderedHTMLBody(sanitized, p)
		} else {
			v.buildTextFirstHTMLBody(sanitized, p)
		}
	case appmail.DisplayPlainTextFallback:
		sanitized, _ := body.HTML()
		buildPlainTextFallbackBody(sanitized, p)
	case appmail.DisplayHTMLTooLarge:
		ui.Column().Key("mail-message-body-too-large").
			Style(mygostyle.Grow(1), mygostyle.MinHeight(0), mygostyle.Padding(theme.SpaceL)).
			Children(func() {
				components.InfoBar(components.InfoBarSpec{
					ID:              "mail-body-too-large-status",
					Tone:            theme.ToneWarning,
					Message:         "This message is too large to display safely.",
					AccessibleLabel: "This message is too large to display safely.",
				})
			})
	}
}

func buildPlainTextBody(text string) {
	ui.ScrollView().Key("mail-message-plain-body").Style(mygostyle.Grow(1), mygostyle.MinHeight(0)).Children(func() {
		ui.Column().Style(mygostyle.Padding(theme.SpaceL)).Selectable().Children(func() {
			ui.Text(text)
		})
	})
}

func buildPlainTextFallbackBody(sanitized appmail.SanitizedEmailHTML, p theme.Palette) {
	const notice = "Rich formatting was removed. Only the beginning of this message is shown as plain text."
	text := extractPreText(sanitized.HTML())
	ui.Column().Key("mail-message-html-fallback").Style(mygostyle.Grow(1), mygostyle.MinHeight(0), mygostyle.Padding(theme.SpaceL), mygostyle.Gap(theme.SpaceM)).Children(func() {
		components.InfoBar(components.InfoBarSpec{
			ID:              "mail-message-html-fallback-status",
			Tone:            theme.ToneInfo,
			Message:         notice,
			AccessibleLabel: notice,
		})
		ui.ScrollView().Key("mail-message-html-fallback-scroll").Style(mygostyle.Grow(1), mygostyle.MinHeight(0)).Children(func() {
			// TODO(mygo 1.0): .Background(p.Muted) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.Background(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
			ui.Column().Selectable().Style(mygostyle.Padding(theme.SpaceM), mygostyle.Background(p.Muted), mygostyle.Radius(theme.RadiusControl)).Children(func() {
				ui.Text(text).Style(mygostyle.Font("monospace"))
			})
		})
	})
}

// buildHTMLTools renders the calm tinted banner above an HTML body: the view
// notice, the view toggle button and the message links menu.
func (v *View) buildHTMLTools(

	p theme.Palette,
	notice string,
	sanitized appmail.SanitizedEmailHTML,
	toggle func(),
) {
	c := ui.Current()
	links := sanitized.ExternalLinks()
	// TODO(mygo 1.0): .Background(p.InfoSoft) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.Background(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
	ui.Row().Key("mail-message-html-tools").
		Style(mygostyle.Margin(theme.SpaceS, theme.SpaceM, 0, theme.SpaceM), mygostyle.Padding(theme.SpaceS, theme.SpaceM), mygostyle.Gap(theme.SpaceM), mygostyle.Align(mygostyle.Center), mygostyle.Background(p.InfoSoft), mygostyle.Radius(theme.RadiusControl)).
		Children(func() {
			// TODO(mygo 1.0): .TextColor(p.Info.Base) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.TextColor(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
			ui.Icon(icons.Info).Style(mygostyle.FontSize(theme.Body()), mygostyle.TextColor(p.Info.Base), mygostyle.NoShrink(true))
			// TODO(mygo 1.0): .TextColor(p.Text) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.TextColor(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
			ui.Text(notice).
				Role(ui.RoleStatus).
				Style(mygostyle.FontSize(theme.Caption()), mygostyle.TextColor(p.Text), mygostyle.Grow(1), mygostyle.MinWidth(0))
			toggle()
			if len(links) > 0 {
				// TODO(mygo 1.0): c.Services is gone: take c := ui.Current() before a goroutine starts and change signals in c.Post
				v.buildMessageLinksButton(links, sanitized.ExternalLinksOmitted(), c.Services())
			}
		})
}

func (v *View) buildTextFirstHTMLBody(sanitized appmail.SanitizedEmailHTML, p theme.Palette) {
	c := ui.Current()
	// TODO(mygo 1.0): c.Services is gone: take c := ui.Current() before a goroutine starts and change signals in c.Post
	svc := c.Services()
	blocks := parseSanitizedHTMLBlocks(sanitized.HTML())

	ui.Column().Key("mail-message-html-body").Style(mygostyle.Grow(1), mygostyle.MinHeight(0)).Children(func() {
		v.buildHTMLTools(p, textOnlyBlockedNotice, sanitized, func() {
			loading := v.detail.htmlState == htmlViewLoading
			label, tooltip := "Load HTML", "Render sanitized HTML (scripts and remote images stay blocked)"
			if loading {
				label = "Loading HTML…"
			}
			if !v.canLoadHTML() {
				tooltip = "HTML rendering is unavailable on this system."
			}
			dark := p.Dark
			ui.Button(label).Key("mail-message-toggle-html").
				Disabled(loading || !v.canLoadHTML()).
				Tooltip(tooltip).
				OnClick(v.bind(func() { v.loadOpenedMessageHTML(dark) }))
		})
		// TODO(mygo 1.0): this if runs once, as the view is made: if it depends on state, use ui.Show, ui.For or ui.Dynamic
		if v.detail.htmlState == htmlViewFailed && v.detail.htmlErr != "" {
			ui.Column().Key("mail-message-html-error-host").Style(mygostyle.Padding(theme.SpaceS, theme.SpaceL)).Children(func() {
				components.InfoBar(components.InfoBarSpec{
					ID:              "mail-message-html-error",
					Tone:            theme.ToneWarning,
					Message:         v.detail.htmlErr,
					Alert:           true,
					AccessibleLabel: v.detail.htmlErr,
				})
			})
		}

		ui.ScrollView().Key("mail-message-html-content-region").Style(mygostyle.Grow(1), mygostyle.MinHeight(0)).Children(func() {
			ui.Column().Style(mygostyle.Padding(theme.SpaceL), mygostyle.Gap(theme.SpaceS)).Selectable().Children(func() {
				// TODO(mygo 1.0): this if runs once, as the view is made: if it depends on state, use ui.Show, ui.For or ui.Dynamic
				if len(blocks) == 0 {
					// TODO(mygo 1.0): .TextColor(p.TextMuted) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.TextColor(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
					ui.Text("").Style(mygostyle.TextColor(p.TextMuted))
					return
				}
				renderBodyBlocks(blocks, p, svc, &v.hoveredLink, "root")
			})
		})
	})
}

func (v *View) buildRenderedHTMLBody(sanitized appmail.SanitizedEmailHTML, p theme.Palette) {
	if v.detail.htmlDark != p.Dark {
		v.syncOpenedHTMLTheme(p.Dark)
	}
	ui.Column().Key("mail-message-html-body").Style(mygostyle.Grow(1), mygostyle.MinHeight(0)).Children(func() {
		v.buildHTMLTools(p, sanitizedHTMLActiveNotice, sanitized, func() {
			ui.Button("Show text").Key("mail-message-toggle-html").
				Tooltip("Return to text-only view").
				OnClick(v.bind(v.showOpenedMessageText))
		})
		// TODO(mygo 1.0): this if runs once, as the view is made: if it depends on state, use ui.Show, ui.For or ui.Dynamic
		if nv := v.opts.HTMLRenderer.NativeView(); nv != nil {
			ui.WebView(nv).Key("mail-message-html-webview").Style(mygostyle.Grow(1), mygostyle.MinHeight(0)).Label("Rendered HTML message")
			return
		}
		ui.Column().Key("mail-message-html-webview-fallback").
			Style(mygostyle.Grow(1), mygostyle.MinHeight(0), mygostyle.Padding(theme.SpaceL)).Role(ui.RoleGroup).
			Label("Rendered HTML message").
			Children(func() {
				// TODO(mygo 1.0): .TextColor(p.TextMuted) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.TextColor(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
				ui.Text("HTML view active").Style(mygostyle.TextColor(p.TextMuted))
			})
	})
}

// maxLinkMenuLinks is how many links the menu lists; the application already
// caps them, so this only keeps the menu bounded if that ever changes.
const maxLinkMenuLinks = 100

// TODO(mygo 1.0): ui.Services is gone: take c := ui.Current() before a goroutine starts and change signals in c.Post
// buildMessageLinksButton is the Links menu: each distinct destination in body
// order, the host above the path cut in the middle. A choice opens the system
// browser after the app's own link policy and ui.SafeToOpen allow it again.
func (v *View) buildMessageLinksButton(

	links []appmail.ExternalMessageLink,
	omitted bool,
	svc ui.Services,
) {
	v.linksButtonBuilt = true
	opts := components.GlassMenuButtonOptions()
	opts.Open = &v.linksOpen
	ui.Button("Links").Key("mail-message-links").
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

// TODO(mygo 1.0): ui.Services is gone: take c := ui.Current() before a goroutine starts and change signals in c.Post
func openSafeMessageURL(svc ui.Services, rawURL string) {
	link, allowed := appmail.AllowedExternalMessageURL(rawURL)
	if !allowed || !ui.SafeToOpen(link.URL()) {
		return
	}
	svc.OpenURL(link.URL())
}

// TODO(mygo 1.0): ui.Services is gone: take c := ui.Current() before a goroutine starts and change signals in c.Post
func renderBodyBlocks(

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
			ui.Divider().Key(key)
		case blockPreformatted:
			// TODO(mygo 1.0): .Background(p.Muted) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.Background(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
			ui.Box().Key(key).
				Style(mygostyle.Padding(theme.SpaceM), mygostyle.Background(p.Muted), mygostyle.Radius(theme.RadiusControl)).
				Children(func() {
					ui.Text(blk.preText).Style(mygostyle.Font("monospace"), mygostyle.FontSize(theme.Caption()))
				})
		case blockQuote:
			// TODO(mygo 1.0): .BorderColor(p.Divider) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.BorderColor(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
			ui.Column().Key(key).
				Style(mygostyle.Padding(0, 0, 0, theme.SpaceM), mygostyle.BorderColor(p.Divider), mygostyle.Gap(theme.SpaceXS), mygostyle.BorderWidth(0, 0, 0, 2)).
				Children(func() {
					renderBodyBlocks(blk.children, p, svc, hover, key)
				})
		case blockListItem:
			ui.Row().Key(key).Style(mygostyle.Gap(theme.SpaceS), mygostyle.Align(mygostyle.Start)).Children(func() {
				// TODO(mygo 1.0): .TextColor(p.TextMuted) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.TextColor(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
				ui.Text(blk.prefix).Style(mygostyle.TextColor(p.TextMuted), mygostyle.NoShrink(true))
				ui.Column().Style(mygostyle.Grow(1), mygostyle.MinWidth(0), mygostyle.Gap(theme.SpaceXS)).Children(func() {
					if len(blk.runs) > 0 {
						renderInlineRuns(key+"-text", blk.runs, p, svc, hover)
					}
					if len(blk.children) > 0 {
						renderBodyBlocks(blk.children, p, svc, hover, key+"-sub")
					}
				})
			})
		case blockHeading:
			rt := renderInlineRuns(key, blk.runs, p, svc, hover)
			// TODO(mygo 1.0): .FontSize is an attribute now: put s.FontSize(…) in the element's Style, given a signal or a function of the state
			// TODO(mygo 1.0): .Bold is an attribute now: put s.FontWeight(s.Bold) in the element's Style, given a signal or a function of the state
			rt.Bold().FontSize(headingFontSize(blk.level)).Role(ui.RoleHeading).Level(blk.level)
		case blockParagraph:
			renderInlineRuns(key, blk.runs, p, svc, hover)
		}
	}
}

func headingFontSize(level int) float32 {
	switch level {
	case 1:
		return theme.Title()
	case 2:
		return theme.Subtitle()
	case 3:
		return theme.Scaled(17)
	default:
		return theme.Body()
	}
}

// TODO(mygo 1.0): ui.Services is gone: take c := ui.Current() before a goroutine starts and change signals in c.Post
func renderInlineRuns(

	key string,
	runs []inlineRun,
	p theme.Palette,
	svc ui.Services,
	hover *string,
) ui.Element {
	return ui.RichText(func() {
		for i, run := range runs {
			if run.style.href != "" {
				href := run.style.href
				lnk := ui.Link(run.text, "").Key(fmt.Sprintf("%s-l-%d", key, i)).
					OnClick(func() { openSafeMessageURL(svc, href) })
				applyInlineStyle(lnk, run.style, p)
				// TODO(mygo 1.0): Hovered() is gone: style the hover with s.Hover(…), or follow it with .OnHover(func(in bool) { … })
				if hover != nil && (lnk.Hovered() || lnk.Focused()) {
					*hover = href
				}
				continue
			}
			txt := ui.Text(run.text)
			applyInlineStyle(txt, run.style, p)
		}
	}).Key(key)
}

func applyInlineStyle(el ui.Element, st inlineStyle, p theme.Palette) {
	if st.bold {
		// TODO(mygo 1.0): .Bold is an attribute now: put s.FontWeight(s.Bold) in the element's Style, given a signal or a function of the state
		el.Bold()
	}
	if st.italic {
		// TODO(mygo 1.0): .Italic is an attribute now: put s.Italic(true) in the element's Style, given a signal or a function of the state
		el.Italic()
	}
	if st.underline {
		// TODO(mygo 1.0): .Underline is an attribute now: put s.Underline(true) in the element's Style, given a signal or a function of the state
		el.Underline()
	}
	if st.strikethrough {
		// TODO(mygo 1.0): .Strikethrough is an attribute now: put s.Strikethrough(true) in the element's Style, given a signal or a function of the state
		el.Strikethrough()
	}
	if st.code {
		// TODO(mygo 1.0): .TextBackground is an attribute now: put s.TextBackground(…) in the element's Style, given a signal or a function of the state
		// TODO(mygo 1.0): .Font is an attribute now: put s.Font(…) in the element's Style, given a signal or a function of the state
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
