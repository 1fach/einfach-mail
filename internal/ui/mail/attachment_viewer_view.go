package mail

import (
	"fmt"
	"strconv"
	"strings"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
	"github.com/egoist/mygo/ui/editor"
	"github.com/egoist/mygo/ui/markdown"

	domainmail "einfach-mail/internal/domain/mail"
	"einfach-mail/internal/ui/components"
	"einfach-mail/internal/ui/icons"
	"einfach-mail/internal/ui/theme"
)

const (
	viewerHeaderHeight float32 = 52
	viewerTileSize     float32 = 28
	viewerCardTileSize float32 = 48
	// viewerProseWidth is the width of the page a Markdown document is drawn on.
	viewerProseWidth float32 = 680
	viewerProseSize  float32 = 15
	// viewerTableRowHeight is the height of the header and of each row of a table.
	viewerTableRowHeight float32 = 36
	// viewerTableNumberWidth is the width of a numeric column, and
	// viewerTableTextMinWidth the least of a text column, which shares the rest.
	viewerTableNumberWidth  float32 = 180
	viewerTableTextMinWidth float32 = 120
	// viewerTablePadding is the space at each side of a header title and a cell.
	viewerTablePadding float32 = 16
)

// previewTint colors an attachment's tile by its type, the same on the row,
// the viewer's header and its cards.
type previewTint struct {
	icon      *ui.SVG
	ink, soft s.Color
}

func attachmentTint(att domainmail.Attachment) previewTint {
	return kindTint(attachmentPreviewKind(att))
}

// kindTint is the tint of an attachment whose preview kind is kind.
func kindTint(kind domainmail.AttachmentPreviewKind) previewTint {
	p := theme.Of()
	switch kind {
	case domainmail.PreviewImage:
		return previewTint{icons.Image, p.Info.Base, p.InfoSoft}
	case domainmail.PreviewMarkdown:
		return previewTint{icons.Drafts, p.Folder.Archive, p.Folder.Archive.Alpha(0.14)}
	case domainmail.PreviewText:
		return previewTint{icons.Code, p.Warning.Base, p.WarningSoft}
	case domainmail.PreviewTable:
		return previewTint{icons.Table, p.Success.Base, p.SuccessSoft}
	default:
		return previewTint{icons.Drafts, p.Danger.Base, p.DangerSoft}
	}
}

func buildTintTile(key string, tint previewTint, size float32) {
	radius := theme.RadiusXS
	if size >= viewerCardTileSize {
		radius = theme.RadiusM
	}
	ui.Box().Key(key).
		Style(
			s.Width(theme.Length(size)), s.Height(theme.Length(size)), s.NoShrink(true),
			s.Radius(radius), s.Background(tint.soft), s.TextColor(tint.ink),
			s.Align(s.Center), s.Justify(s.Center),
		).
		Children(func() {
			ui.Icon(tint.icon).Style(s.FontSize(theme.Length(size * 0.55)))
		})
}

// buildAttachmentViewer shows pane's viewer over the window that builds it,
// until it pops out into its own window. titleBar builds that window's title
// bar again over the scrim, nil when it has none, and windowShortcuts are the
// window's shortcuts, which the viewer passes on.
func (v *View) buildAttachmentViewer(pane *readerPane, titleBar func(), windowShortcuts []components.ModalShortcut) {
	var topInset func() float32
	if titleBar != nil {
		topInset = theme.Length(theme.TitleBarHeight)
	}
	v.show(func() bool { return pane.viewer.open() && pane.viewer.window == nil }, func() {
		components.Modal(&pane.viewer.frame, components.ModalSpec{
			ID:        "attachment-viewer",
			Label:     "Attachment preview",
			Width:     viewerWidth,
			Height:    viewerHeight,
			OnClose:   v.actIn(pane, pane.viewer.close),
			TopInset:  topInset,
			TitleBar:  titleBar,
			Shortcuts: append(v.viewerShortcuts(pane), windowShortcuts...),
			Content: func(panel components.ModalPanel) {
				v.buildViewerContent(pane, false, panel.DragFrom, func() { v.buildOverlayButtons(pane) })
			},
		})
	})
}

// buildViewerWindow shows the popped-out viewer. Its caption buttons close it,
// so it has no × of its own.
func (v *View) buildViewerWindow(controls PopoutWindowControls, pane *readerPane) {
	if v.isClosed() || pane.closed {
		return
	}
	v.attach()
	for _, sc := range v.viewerShortcuts(pane) {
		ui.Shortcut(sc.Mods, sc.Key, sc.Run)
	}
	ui.Column().Key("attachment-viewer-window").Style(paneStyle, s.Background(theme.Of().Card)).Children(func() {
		components.TitleBar(popoutTitleBar("attachment-viewer-title-bar", controls))
		v.show(pane.viewer.open, func() {
			v.buildViewerContent(pane, true, nil, func() {
				viewerWindowAction("attachment-viewer-dock", dockBackLabel, icons.DockIn, v.actIn(pane, v.dockViewer(pane)), live(v, func() bool { return v.dockHidden(pane) }))
			})
		})
	})
}

type viewerBodyKey struct {
	phase viewerPhase
	gen   uint64
}

// buildViewerContent's windowButtons end the header: what moves or closes the
// viewer where it shows.
func (v *View) buildViewerContent(pane *readerPane, standalone bool, drag func(ui.Element), windowButtons func()) {
	ui.Column().Key("attachment-viewer-content").
		Style(s.Grow(1), s.Basis(0), s.MinHeight(0), s.Width(s.Fill)).
		Children(func() {
			v.buildViewerHeader(pane, drag, windowButtons)
			v.failureNotice(pane, "attachment-viewer-failure", func(failure readerFailure) bool {
				if !standalone {
					return failure.viewer == nil
				}
				return failure.viewer != nil && pane.viewer.window == failure.viewer
			})
			ui.Column().Key("attachment-viewer-body").
				Style(s.Grow(1), s.Basis(0), s.MinHeight(0), s.Width(s.Fill), s.Background(theme.Of().Muted)).
				Children(func() {
					switchOn(v, func() viewerBodyKey { return viewerBodyKey{pane.viewer.phase, pane.viewer.gen} }, func(key viewerBodyKey) {
						v.buildViewerBody(pane, key)
					})
				})
		})
}

// viewerShortcuts work wherever the focus is in the viewer. A focused editor
// or switch uses the arrows first. A table leaves them, so they page from a
// focused row too.
func (v *View) viewerShortcuts(pane *readerPane) []components.ModalShortcut {
	return []components.ModalShortcut{
		{Key: ui.KeyLeft, Run: v.actIn(pane, func() { v.stepViewer(pane, -1) })},
		{Key: ui.KeyRight, Run: v.actIn(pane, func() { v.stepViewer(pane, 1) })},
		{Mods: ui.Cmd, Key: ui.KeyF, Run: v.actIn(pane, func() { v.findInViewerSource(pane) })},
	}
}

func (v *View) buildViewerHeader(pane *readerPane, drag func(ui.Element), windowButtons func()) {
	p := theme.Of()
	header := ui.Row().Key("attachment-viewer-header").
		Style(
			s.Height(theme.Length(viewerHeaderHeight)), s.NoShrink(true), s.Align(s.Center), s.Gap(theme.SpaceM),
			s.PaddingStart(theme.SpaceL), s.PaddingEnd(theme.SpaceM),
			s.BorderWidth(0, 0, 1, 0), s.BorderColor(p.Divider), s.Background(p.Glass.Toolbar),
			s.When(drag != nil, s.Cursor(s.CursorMove)),
		)
	header.Children(func() {
		ui.Row().Style(s.Grow(1), s.Basis(0), s.MinWidth(0), s.Gap(theme.SpaceS), s.Align(s.Center)).Children(func() {
			switchOn(v, func() int { return pane.viewer.index }, func(int) {
				if att, ok := viewerAttachment(pane); ok {
					buildTintTile("attachment-viewer-tile", attachmentTint(att), viewerTileSize)
				}
			})
			ui.Column().Style(s.MinWidth(0), s.Gap(theme.SpaceXXS)).Children(func() {
				ui.Text(live(v, func() string { att, _ := viewerAttachment(pane); return att.Name() })).
					Key("attachment-viewer-name").
					Style(s.FontSize(theme.Body), s.FontWeight(s.Semibold), s.TextColor(p.Text), s.SingleLine(true))
				ui.Text(live(v, func() string { return viewerMeta(pane) })).
					Key("attachment-viewer-meta").
					Style(s.FontSize(theme.Caption), s.TextColor(p.TextSubtle), s.SingleLine(true))
			})
		})
		switchOn(v, func() domainmail.AttachmentPreviewKind { return viewerControlsKind(&pane.viewer) }, func(kind domainmail.AttachmentPreviewKind) {
			v.buildViewerFormatControls(pane, kind)
		})
		ui.Row().Style(s.Grow(1), s.Basis(0), s.MinWidth(0), s.Gap(theme.SpaceS), s.Align(s.Center), s.Justify(s.End)).Children(func() {
			v.show(func() bool { return len(pane.detail.attachments) > 1 }, func() { v.buildViewerPager(pane) })
			viewerButton("attachment-viewer-save", "Save as…", icons.Download, false).
				Disabled(live(v, func() bool { return v.viewerSaveDisabled(pane) })).
				OnClick(v.actIn(pane, func() { v.saveViewerAttachment(pane) }))
			windowButtons()
		})
	})
	if drag != nil {
		drag(header)
	}
}

func (v *View) buildOverlayButtons(pane *readerPane) {
	if v.opts.PopoutHost != nil {
		viewerWindowAction("attachment-viewer-pop-out", popOutLabel, icons.PopOut, v.actIn(pane, func() { v.popOutViewer(pane) }), nil)
	}
	closeViewer := v.actIn(pane, pane.viewer.close)
	ui.ButtonBase().Key("attachment-viewer-close").
		Label("Close preview").
		Tooltip("Close preview").
		Style(
			s.Width(theme.Length(theme.ControlHeightSmall)), s.Height(theme.Length(theme.ControlHeightSmall)), s.NoShrink(true),
			s.Radius(theme.RadiusPill), s.Background(theme.Of().ListHover), s.TextColor(theme.Of().TextMuted),
			s.Hover(s.Background(theme.Of().Active), s.TextColor(theme.Of().Text)),
			s.Pressed(s.Background(theme.Of().Active)),
			theme.QuickColors,
		).
		OnClick(closeViewer).
		Children(func() {
			ui.Icon(icons.Close).Style(s.FontSize(theme.IconS), s.Margin(0, s.AutoMargin))
		})
}

// viewerPill leaves the arrow keys to the viewer, which pages with them.
var viewerPill = components.GlassPillOptions{Plain: true}

// viewerWindowAction is the pill of one button that moves the viewer between
// the window it shows in and a window of its own.
func viewerWindowAction(id, label string, icon *ui.SVG, run func(), disabled func() bool) {
	components.GlassPillGroupWith(id+"-group", label, viewerPill, func() []components.GlassPillAction {
		action := components.GlassPillAction{ID: id, Label: label, Icon: icon, OnClick: run}
		if disabled != nil && disabled() {
			action.Disabled, action.Tooltip = true, dockHiddenReason
		}
		return []components.GlassPillAction{action}
	})
}

// viewerMeta is the type and size, then what the preview adds: an image's
// pixels, a table's rows and columns, a source's encoding.
func viewerMeta(pane *readerPane) string {
	att, ok := viewerAttachment(pane)
	if !ok {
		return ""
	}
	meta := formatOptionalByteSize(att.Size())
	if label := attachmentTypeLabel(att.Name()); label != "" {
		meta = label + " · " + meta
	}
	sp := pane.viewer.preview
	switch {
	case sp == nil:
	case sp.image != nil:
		w, h := sp.image.Size()
		meta += fmt.Sprintf(" · %d×%d", w, h)
	case sp.table != nil:
		meta += fmt.Sprintf(" · %d rows · %d cols", len(sp.table.rows), len(sp.table.header))
	}
	// Only text that passed the UTF-8 check is previewed as source, so the
	// encoding is known to be UTF-8 here.
	if viewerControlsKind(&pane.viewer) == domainmail.PreviewText {
		meta += " · UTF-8"
	}
	return meta
}

// viewerControlsKind is the kind whose controls the header shows, PreviewNone
// for none while nothing is ready.
func viewerControlsKind(vw *attachmentViewer) domainmail.AttachmentPreviewKind {
	sp := vw.preview
	if vw.phase != viewerReady || sp == nil {
		return domainmail.PreviewNone
	}
	if sp.kind == domainmail.PreviewTable && sp.table == nil {
		return domainmail.PreviewText
	}
	return sp.kind
}

func (v *View) buildViewerFormatControls(pane *readerPane, kind domainmail.AttachmentPreviewKind) {
	switch kind {
	case domainmail.PreviewImage:
		v.buildImageControls(pane)
	case domainmail.PreviewMarkdown:
		v.buildSourceSwitch(pane, "attachment-viewer-markdown-mode", "Markdown view", "Rendered")
	case domainmail.PreviewTable:
		v.buildSourceSwitch(pane, "attachment-viewer-table-mode", "Table view", "Table")
	case domainmail.PreviewText:
		viewerFindButton(v.actIn(pane, func() { v.findInViewerSource(pane) }))
	}
}

func (v *View) buildSourceSwitch(pane *readerPane, id, label, rendered string) {
	vw := &pane.viewer
	components.PillSegmented(components.PillSegmentedSpec{
		ID:       id,
		Label:    label,
		Selected: vw.modeIndex,
		Segments: components.Fixed([]components.PillSegment{{Label: rendered}, {Label: "Source"}}),
	}).OnChange(v.actIn(pane, func() { vw.setSource(vw.modeIndex.Peek() == 1) }))
}

func (v *View) buildImageControls(pane *readerPane) {
	vw := &pane.viewer
	v.buildImageZoomPill(pane)
	components.GlassPillGroupWith("attachment-viewer-orientation", "Image size and rotation", viewerPill, func() []components.GlassPillAction {
		return []components.GlassPillAction{
			{ID: "attachment-viewer-actual-size", Label: "Actual size", Icon: icons.CornersOut, OnClick: v.actIn(pane, vw.toggleActualSize)},
			{ID: "attachment-viewer-rotate", Label: "Rotate 90°", Icon: icons.Rotate, OnClick: v.actIn(pane, vw.rotate)},
		}
	})
}

func (v *View) buildImageZoomPill(pane *readerPane) {
	vw := &pane.viewer
	zoomBy := func(factor float32) func() {
		return v.actIn(pane, func() {
			sp := vw.preview
			if sp == nil || sp.image == nil {
				return
			}
			stage := sp.stage.Bounds()
			w, h := sp.image.Size()
			vw.zoomImage(fitScale(stage.W, stage.H, w, h, sp.quarterTurns), factor)
		})
	}
	zoomOut, zoomIn := zoomBy(1/viewerZoomStep), zoomBy(viewerZoomStep)
	fit := v.actIn(pane, func() { vw.setZoom(0) })
	components.GlassPillGroupWith("attachment-viewer-zoom", "Zoom", viewerPill, live(v, func() []components.GlassPillAction {
		return []components.GlassPillAction{
			{ID: "attachment-viewer-zoom-out", Label: "Zoom out", Icon: icons.WindowMinimize, OnClick: zoomOut},
			{ID: "attachment-viewer-zoom-fit", Label: "Fit to window", Text: zoomLabel(vw.zoom()), OnClick: fit},
			{ID: "attachment-viewer-zoom-in", Label: "Zoom in", Icon: icons.Plus, OnClick: zoomIn},
		}
	}))
}

func zoomLabel(zoom float32) string {
	if zoom == 0 {
		return "Fit"
	}
	return strconv.Itoa(int(zoom*100+0.5)) + "%"
}

func (v *View) buildViewerPager(pane *readerPane) {
	vw := &pane.viewer
	components.GlassPillGroupWith("attachment-viewer-pager", "Attachments", viewerPill, live(v, func() []components.GlassPillAction {
		return []components.GlassPillAction{
			{ID: "attachment-viewer-previous", Label: "Previous attachment", Icon: icons.ChevronLeft, Disabled: vw.index == 0, OnClick: v.actIn(pane, func() { v.stepViewer(pane, -1) })},
			{ID: "attachment-viewer-position", Text: fmt.Sprintf("%d / %d", vw.index+1, len(pane.detail.attachments)), Static: true},
			{ID: "attachment-viewer-next", Label: "Next attachment", Icon: icons.ChevronRight, Disabled: vw.index >= len(pane.detail.attachments)-1, OnClick: v.actIn(pane, func() { v.stepViewer(pane, 1) })},
		}
	}))
}

func (v *View) buildViewerBody(pane *readerPane, key viewerBodyKey) {
	switch key.phase {
	case viewerLoading:
		v.buildViewerLoading(pane)
	case viewerReady:
		if sp := pane.viewer.preview; sp != nil {
			v.buildViewerPreview(pane, sp)
		}
	case viewerUnsupported:
		v.buildViewerCard(pane, viewerCardSpec{note: pane.viewer.note, primarySave: true})
	case viewerMismatch:
		p := theme.Of()
		v.buildViewerCard(pane, viewerCardSpec{
			tint: &previewTint{icons.ShieldWarning, p.Warning.Base, p.WarningSoft},
			note: "This file's contents don't match its type and can't be previewed.",
		})
	case viewerFailed:
		v.buildViewerCard(pane, viewerCardSpec{note: pane.viewer.note, retry: true})
	}
}

var viewerCentered = s.Of(s.Grow(1), s.Basis(0), s.MinHeight(0), s.Width(s.Fill), s.Align(s.Center), s.Justify(s.Center), s.Gap(theme.SpaceS), s.Padding(theme.SpaceXL))

func (v *View) buildViewerLoading(pane *readerPane) {
	ui.Column().Key("attachment-viewer-loading").Style(viewerCentered).Role(ui.RoleStatus).Children(func() {
		ui.Spinner()
		ui.Text("Loading attachment…").Style(mutedText)
		ui.Button("Cancel").Key("attachment-viewer-cancel").OnClick(v.actIn(pane, pane.viewer.close))
	})
}

type viewerCardSpec struct {
	// tint replaces the attachment's own.
	tint        *previewTint
	note        string
	primarySave bool
	retry       bool
}

func (v *View) buildViewerCard(pane *readerPane, spec viewerCardSpec) {
	att, ok := viewerAttachment(pane)
	if !ok {
		return
	}
	tint := attachmentTint(att)
	if spec.tint != nil {
		tint = *spec.tint
	}
	ui.Column().Key("attachment-viewer-card").Style(viewerCentered).Children(func() {
		p := theme.Of()
		buildTintTile("attachment-viewer-card-tile", tint, viewerCardTileSize)
		ui.Column().Style(s.Align(s.Center), s.Gap(theme.SpaceXXS), s.MaxWidth(s.Fill)).Children(func() {
			ui.Text(att.Name()).Key("attachment-viewer-card-name").
				Style(s.FontSize(theme.BodyLarge), s.FontWeight(s.Semibold), s.TextColor(p.Text), s.TextAlign(s.Center))
			ui.Text(viewerMeta(pane)).Key("attachment-viewer-card-meta").
				Style(s.FontSize(theme.Label), s.TextColor(p.TextSubtle), s.TextAlign(s.Center))
		})
		ui.Text(spec.note).Key("attachment-viewer-note").Style(s.FontSize(theme.Body), s.TextColor(theme.Of().TextMuted), s.TextAlign(s.Center))
		ui.Row().Style(s.Gap(theme.SpaceS)).Children(func() {
			viewerButton("attachment-viewer-card-save", "Save as…", icons.Download, spec.primarySave).
				Disabled(live(v, func() bool { return v.viewerSaveDisabled(pane) })).
				OnClick(v.actIn(pane, func() { v.saveViewerAttachment(pane) }))
			if spec.retry {
				ui.Button("Retry").Key("attachment-viewer-retry").OnClick(v.actIn(pane, func() { v.openViewer(pane, pane.viewer.index) }))
			}
		})
	})
}

func (v *View) buildViewerPreview(pane *readerPane, sp *shownPreview) {
	switch sp.kind {
	case domainmail.PreviewImage:
		v.buildImagePreview(pane, sp)
	case domainmail.PreviewText:
		buildSourcePreview(sp)
	case domainmail.PreviewMarkdown:
		v.show(func() bool { return sp.showSource }, func() { buildSourcePreview(sp) }, func() { v.buildMarkdownPreview(pane, sp) })
	case domainmail.PreviewTable:
		v.show(func() bool { return sp.showSource }, func() { buildSourcePreview(sp) }, func() { buildTablePreview(sp.table) })
	}
}

// buildSourcePreview draws the source on the card, its line numbers all quiet
// and a hairline between them and the text. MyGo's editor has no fill for the
// gutter, so that stays the card's.
func buildSourcePreview(sp *shownPreview) {
	p := theme.Of()
	code := editor.DefaultTheme(p.UITheme())
	code.Background, code.Text = p.Card, p.Text
	code.LineNumber, code.ActiveLineNumber, code.GutterBorder = p.TextSubtle, p.TextSubtle, p.Divider
	sp.source.Theme = code
	editor.View(sp.source).Key("attachment-viewer-source").
		Style(s.Grow(1), s.Basis(0), s.MinHeight(0), s.Width(s.Fill), s.Background(theme.Of().Card))
}

// fitScale shrinks an image, turned by quarterTurns, to fit the stage, and
// never enlarges it.
func fitScale(stageW, stageH float32, w, h, quarterTurns int) float32 {
	if quarterTurns%2 == 1 {
		w, h = h, w
	}
	if w <= 0 || h <= 0 || stageW <= 0 || stageH <= 0 {
		return 1
	}
	return min(1, stageW/float32(w), stageH/float32(h))
}

func (v *View) buildImagePreview(pane *readerPane, sp *shownPreview) {
	att, _ := viewerAttachment(pane)
	w, h := sp.image.Size()
	pad := theme.Length(theme.SpaceXL)
	stage := ui.ScrollView().Key("attachment-viewer-stage").
		Style(s.Grow(1), s.Basis(0), s.MinHeight(0), s.Width(s.Fill), s.Overflow(s.ScrollBoth))
	sp.stage = stage
	room := stage.Size()
	// scale reads the stage's size, so the image fits it again as it resizes.
	scale := live(v, func() float32 {
		if sp.zoom != 0 {
			return sp.zoom
		}
		size, inset := room.Get(), 2*pad()
		return fitScale(size.Width-inset, size.Height-inset, w, h, sp.quarterTurns)
	})
	turned := live(v, func() bool { return sp.quarterTurns%2 == 1 })
	boxW := func() float32 {
		if turned() {
			return float32(h) * scale()
		}
		return float32(w) * scale()
	}
	boxH := func() float32 {
		if turned() {
			return float32(w) * scale()
		}
		return float32(h) * scale()
	}
	stage.Children(func() {
		ui.Box().Style(s.MinWidth(s.Percent(100)), s.MinHeight(s.Percent(100)), s.Align(s.Center), s.Justify(s.Center), s.Padding(pad)).Children(func() {
			ui.Box().Key("attachment-viewer-image-box").Style(
				s.Width(boxW), s.Height(boxH), s.NoShrink(true),
				s.Shadow(
					s.BoxShadow{Y: 8, Blur: 24, Color: theme.Of().ShadowKey},
					s.BoxShadow{Y: 1, Blur: 3, Color: theme.Of().ShadowAmbient},
				),
			).Children(func() {
				ui.Image(sp.image).Key("attachment-viewer-image").Label(att.Name()).Style(
					s.Position(s.Absolute),
					s.Width(func() float32 { return float32(w) * scale() }),
					s.Height(func() float32 { return float32(h) * scale() }),
					s.Left(func() float32 { return (boxW() - float32(w)*scale()) / 2 }),
					s.Top(func() float32 { return (boxH() - float32(h)*scale()) / 2 }),
					s.Rotate(live(v, func() float32 { return 90 * float32(sp.quarterTurns) })),
				)
			})
		})
	})
}

// attachmentMarkdownOptions draw an untrusted document inertly. With no HTML
// builder, HTML shows as its source, and with no image loader, images show as
// their descriptions. A link within the document scrolls to its heading. Every
// other link is the app's to decide, and only links its policy allows open, in
// the system browser.
func attachmentMarkdownOptions(window *ui.Context) *markdown.Options {
	return &markdown.Options{
		OnLink: func(url string) bool {
			if strings.HasPrefix(url, "#") {
				return false
			}
			openSafeMessageURL(window, url)
			return true
		},
	}
}

func (v *View) buildMarkdownPreview(pane *readerPane, sp *shownPreview) {
	opts := attachmentMarkdownOptions(ui.Current())
	// A link's tip shows the theme's text. While it shows, the link's
	// destination shows in the status pill too.
	opts.Preview = func(dest string) func(tip ui.Element) {
		return func(ui.Element) {
			v.postFor(pane, func() { pane.viewer.hoveredLink = dest })
			ui.OnCleanup(func() {
				v.postFor(pane, func() {
					if pane.viewer.hoveredLink == dest {
						pane.viewer.hoveredLink = ""
					}
				})
			})
		}
	}
	p := theme.Of()
	ui.ScrollView().Key("attachment-viewer-markdown").Style(s.Grow(1), s.Basis(0), s.MinHeight(0), s.Width(s.Fill), s.Background(p.Muted)).Children(func() {
		ui.Column().Style(s.Padding(theme.SpaceXL), s.Width(s.Fill)).Children(func() {
			ui.Column().Key("attachment-viewer-markdown-card").Style(
				s.Width(s.Fill), s.MaxWidth(theme.Length(viewerProseWidth)), s.Margin(0, s.AutoMargin),
				s.Padding(36, 48, 40, 48), s.Background(p.Card),
				s.BorderWidth(1), s.BorderColor(p.Divider), s.Radius(theme.RadiusCard),
			).Children(func() {
				// The page reads as 15 px prose, 1.6 lines apart, with headings of
				// weight 600, and it is drawn again as the text size changes.
				switchOn(v, theme.Scale, func(scale float32) {
					opts.Theme = &markdown.Theme{
						FontSize:   viewerProseSize * scale,
						LineHeight: theme.LineReading,
						Headings: [6]markdown.HeadingStyle{
							{Size: 24 / viewerProseSize, Weight: s.Semibold},
							{Size: 17 / viewerProseSize, Weight: s.Semibold},
						},
					}
					markdown.View(sp.text, opts)
				})
			})
		})
	})
	link := func() (components.LinkPreview, bool) { return components.FormatLinkPreview(pane.viewer.hoveredLink) }
	v.show(func() bool { _, ok := link(); return ok }, func() {
		components.LinkStatusPill("attachment-viewer-link-status", live(v, func() components.LinkPreview {
			preview, _ := link()
			return preview
		}))
	})
}

// buildTablePreview draws a table on the card. MyGo gives the header no fill
// and draws the line under it in the strong border color (ui/table.go,
// tableLineStyle, which reads the global palette), so the sunken fill goes
// behind the table and a hairline over that line, at the header's height.
func buildTablePreview(table *previewTable) {
	c := ui.Current()
	tableTheme := func() *ui.Theme {
		scoped := *c.Theme()
		scoped.Spacing = viewerTableRowHeight / 8
		return &scoped
	}
	p := theme.Of()
	ui.Column().Style(s.Grow(1), s.Basis(0), s.MinHeight(0), s.Width(s.Fill), s.Background(p.Card)).Children(func() {
		ui.Box().Key("attachment-viewer-table-head").Style(
			s.Position(s.Absolute), s.Top(0), s.Left(0), s.Right(0), s.Height(viewerTableRowHeight), s.Background(p.Muted),
		)
		// The header is 8 units of the theme's Spacing high (ui/table_layout.go,
		// ContentSize), so the table sits in the window's theme with the unit that
		// makes it 36. A function gives it, so it follows the appearance. The scope
		// paints the theme's background unless told otherwise, which would hide the
		// header's fill.
		ui.Themed(tableTheme).Style(s.Grow(1), s.Basis(0), s.MinHeight(0), s.Width(s.Fill), s.Background(s.Transparent)).Children(func() {
			buildTable(table)
		})
		// The hairline is translucent, so the card goes under it to hide MyGo's line.
		for _, fill := range []s.Color{p.Card, p.Divider} {
			ui.Box().Style(
				s.Position(s.Absolute), s.Top(viewerTableRowHeight), s.Left(0), s.Right(0), s.Height(1), s.Background(fill),
			)
		}
	})
}

// viewerTableCellInset is what the cell's text adds to MyGo's cell padding to
// make the design's 16 px. The table's theme scales that padding of 10 by the
// row height over MyGo's 32.
const viewerTableCellInset float32 = viewerTablePadding - 10*viewerTableRowHeight/32

func buildTable(table *previewTable) {
	p := theme.Of()
	columns := make([]ui.TableColumn, len(table.header))
	for i := range table.header {
		// The title is drawn below, as MyGo's is 14 px. Fixed columns have no
		// resize grip, which the design does not draw.
		columns[i] = ui.TableColumn{ID: strconv.Itoa(i), Fixed: true, MinWidth: viewerTableTextMinWidth}
		if table.numeric[i] {
			columns[i].Width, columns[i].MinWidth, columns[i].Align = viewerTableNumberWidth, 0, s.End
		}
	}
	tb := ui.Table(table.rows, func(row previewTableRow) int { return row.index }, columns, func(row previewTableRow, col int) {
		cell := ui.Text(row.cells[col]).Style(
			s.SingleLine(true), s.FontSize(theme.Label), s.Padding(0, viewerTableCellInset), s.TextColor(p.Text),
		).TooltipTruncated()
		if table.numeric[col] {
			cell.Style(s.Font("monospace"))
		}
	}).
		HeaderCell(func(cell ui.Element, col int) {
			title := table.header[col]
			// MyGo's own, empty title sits before this one, so there is no gap.
			cell.Label(title).Style(s.Padding(0, viewerTablePadding), s.Gap(0))
			ui.Text(title).Style(
				s.SingleLine(true), s.FontSize(theme.Caption), s.FontWeight(s.Semibold), s.TextColor(p.TextMuted),
			).AccessHidden(true).TooltipTruncated()
		}).
		RowHeight(viewerTableRowHeight).
		RowLabel(func(row previewTableRow) string { return "Row " + strconv.Itoa(row.index+1) }).
		Label("Attachment table")
	tb.Rows.Style(s.Background(p.Card))
	tb.Rows.RowStyle(s.Of(s.Background(p.Card), s.BorderWidth(0, 0, 1, 0), s.BorderColor(p.Divider), s.Radius(0)))
	tb.Key("attachment-viewer-table").Style(s.Grow(1), s.Basis(0), s.MinHeight(0), s.Width(s.Fill))
}

var (
	viewerPrimaryButton = s.Of(
		s.Background(theme.Of().Primary), s.TextColor(theme.Of().OnPrimary), s.BorderColor(theme.Of().Primary),
		s.Hover(s.Background(theme.Of().PrimaryHover)),
		s.Pressed(s.Background(theme.Of().PrimaryPressed)),
		theme.QuickColors,
		// Disabled, it reads as the plain button does: muted text on the card.
		s.Disabled(s.Background(theme.Of().Card), s.BorderColor(theme.Of().ControlBorder), s.TextColor(theme.Of().TextDisabled)),
	)
)

// viewerFindButton is the 32 px circle with a hairline that finds in the source.
func viewerFindButton(find func()) ui.Element {
	p := theme.Of()
	size := theme.Length(theme.ControlHeight)
	return ui.ButtonBase().Key("attachment-viewer-find").
		Label("Find (Ctrl+F)").
		Tooltip("Find (Ctrl+F)").
		Style(
			s.Width(size), s.Height(size), s.NoShrink(true), s.Radius(theme.RadiusPill),
			s.BorderWidth(1), s.BorderColor(p.HairlineStrong), s.Background(p.Card), s.TextColor(p.TextMuted),
			s.Hover(s.Background(p.ListHover), s.TextColor(p.Text)),
			s.Pressed(s.Background(p.Active)),
			theme.QuickColors,
		).
		OnClick(find).
		Children(func() {
			ui.Icon(icons.Search).Style(s.FontSize(theme.IconS), s.Margin(0, s.AutoMargin))
		})
}

func viewerButton(key, label string, icon *ui.SVG, primary bool) ui.Element {
	p := theme.Of()
	glyph := p.TextMuted
	if primary {
		glyph = p.OnPrimary
	}
	btn := ui.ButtonBase().Key(key).
		Label(label).
		Style(
			s.Height(theme.Length(theme.ControlHeight)), s.NoShrink(true), s.Padding(0, theme.SpaceM),
			s.Gap(theme.SpaceS), s.Align(s.Center), s.Radius(theme.RadiusControl),
			s.BorderWidth(1), s.BorderColor(p.HairlineStrong), s.Background(p.Card), s.TextColor(p.Text),
			s.Shadow(s.BoxShadow{Y: 1, Blur: 2, Color: p.ShadowAmbient}),
			s.Hover(s.Background(p.ListHover)),
			s.Pressed(s.Background(p.Active)),
			theme.QuickColors,
			s.Disabled(s.TextColor(p.TextDisabled)),
		).
		Children(func() {
			ui.Icon(icon).Style(s.FontSize(theme.IconS), s.TextColor(glyph))
			ui.Text(label).Style(s.FontSize(theme.Body), s.FontWeight(s.Medium))
		})
	if primary {
		btn.Style(viewerPrimaryButton)
	}
	return btn
}
