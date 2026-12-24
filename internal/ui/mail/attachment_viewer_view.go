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
	ui.Box().Key(key).
		Style(
			s.Width(theme.Length(size)), s.Height(theme.Length(size)), s.NoShrink(true),
			s.Radius(theme.RadiusControl), s.Background(tint.soft), s.TextColor(tint.ink),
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
				v.buildViewerContent(pane, panel.DragFrom, func() { v.buildOverlayButtons(pane) })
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
			v.buildViewerContent(pane, nil, func() {
				viewerIconButton("attachment-viewer-dock", dockBackLabel, icons.DockIn).OnClick(v.actIn(pane, pane.viewer.dock))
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
func (v *View) buildViewerContent(pane *readerPane, drag func(ui.Element), windowButtons func()) {
	ui.Column().Key("attachment-viewer-content").
		Style(s.Grow(1), s.Basis(0), s.MinHeight(0), s.Width(s.Fill)).
		Children(func() {
			v.buildViewerHeader(pane, drag, windowButtons)
			v.signInNotice(pane, "attachment-viewer-signin", func() bool { return true })
			ui.Column().Key("attachment-viewer-body").
				Style(s.Grow(1), s.Basis(0), s.MinHeight(0), s.Width(s.Fill), s.Background(theme.Of().Content)).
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
			s.BorderWidth(0, 0, 1, 0), s.BorderColor(p.Divider), s.Background(p.Card),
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
					Style(s.FontSize(theme.Body), s.FontWeight(s.Bold), s.TextColor(p.Text), s.SingleLine(true))
				ui.Text(live(v, func() string { return viewerMeta(pane) })).
					Key("attachment-viewer-meta").
					Style(mutedCaption, s.SingleLine(true))
			})
		})
		switchOn(v, func() domainmail.AttachmentPreviewKind { return viewerControlsKind(&pane.viewer) }, func(kind domainmail.AttachmentPreviewKind) {
			v.buildViewerFormatControls(pane, kind)
		})
		ui.Row().Style(s.Grow(1), s.Basis(0), s.MinWidth(0), s.Gap(theme.SpaceS), s.Align(s.Center), s.Justify(s.End)).Children(func() {
			v.show(func() bool { return len(pane.detail.attachments) > 1 }, func() { v.buildViewerPager(pane) })
			viewerButton("attachment-viewer-save", "Save as…", icons.Download).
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
		viewerIconButton("attachment-viewer-pop-out", popOutLabel, icons.PopOut).OnClick(v.actIn(pane, func() { v.popOutViewer(pane) }))
	}
	viewerIconButton("attachment-viewer-close", "Close preview", icons.Close).OnClick(v.actIn(pane, pane.viewer.close))
}

// viewerMeta is the type and size, then what the preview adds: an image's
// pixels, a table's rows and columns.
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
		viewerIconButton("attachment-viewer-find", "Find (Ctrl+F)", icons.Search).OnClick(v.actIn(pane, func() { v.findInViewerSource(pane) }))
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
	viewerPill("attachment-viewer-orientation", "Image size and rotation", func() {
		viewerIconButton("attachment-viewer-actual-size", "Actual size", icons.CornersOut).OnClick(v.actIn(pane, vw.toggleActualSize))
		viewerIconButton("attachment-viewer-rotate", "Rotate 90°", icons.Rotate).OnClick(v.actIn(pane, vw.rotate))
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
	viewerPill("attachment-viewer-zoom", "Zoom", func() {
		viewerIconButton("attachment-viewer-zoom-out", "Zoom out", icons.WindowMinimize).OnClick(zoomBy(1 / viewerZoomStep))
		ui.ButtonBase().Key("attachment-viewer-zoom-fit").
			Label("Fit to window").
			Style(viewerPlainButton, s.MinWidth(theme.Length(48))).
			OnClick(v.actIn(pane, func() { vw.setZoom(0) })).
			Children(func() {
				ui.Text(live(v, func() string { return zoomLabel(vw.zoom()) })).Style(s.FontSize(theme.Body), s.Margin(0, s.AutoMargin))
			})
		viewerIconButton("attachment-viewer-zoom-in", "Zoom in", icons.Plus).OnClick(zoomBy(viewerZoomStep))
	})
}

func zoomLabel(zoom float32) string {
	if zoom == 0 {
		return "Fit"
	}
	return strconv.Itoa(int(zoom*100+0.5)) + "%"
}

func (v *View) buildViewerPager(pane *readerPane) {
	vw := &pane.viewer
	viewerPill("attachment-viewer-pager", "Attachments", func() {
		viewerIconButton("attachment-viewer-previous", "Previous attachment", icons.ChevronLeft).
			Disabled(live(v, func() bool { return vw.index == 0 })).
			OnClick(v.actIn(pane, func() { v.stepViewer(pane, -1) }))
		ui.Text(live(v, func() string {
			return fmt.Sprintf("%d / %d", vw.index+1, len(pane.detail.attachments))
		})).Key("attachment-viewer-position").Style(s.FontSize(theme.Body), s.Padding(0, theme.SpaceXS))
		viewerIconButton("attachment-viewer-next", "Next attachment", icons.ChevronRight).
			Disabled(live(v, func() bool { return vw.index >= len(pane.detail.attachments)-1 })).
			OnClick(v.actIn(pane, func() { v.stepViewer(pane, 1) }))
	})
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
		buildTintTile("attachment-viewer-card-tile", tint, viewerCardTileSize)
		ui.Text(spec.note).Key("attachment-viewer-note").Style(s.FontSize(theme.Body), s.TextColor(theme.Of().TextMuted), s.TextAlign(s.Center))
		ui.Row().Style(s.Gap(theme.SpaceS)).Children(func() {
			save := viewerButton("attachment-viewer-card-save", "Save as…", icons.Download).
				Disabled(live(v, func() bool { return v.viewerSaveDisabled(pane) })).
				OnClick(v.actIn(pane, func() { v.saveViewerAttachment(pane) }))
			if spec.primarySave {
				save.Style(viewerPrimaryButton)
			}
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

func buildSourcePreview(sp *shownPreview) {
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
			ui.Box().Key("attachment-viewer-image-box").Style(s.Width(boxW), s.Height(boxH), s.NoShrink(true)).Children(func() {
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
	ui.ScrollView().Key("attachment-viewer-markdown").Style(s.Grow(1), s.Basis(0), s.MinHeight(0), s.Width(s.Fill), s.Background(theme.Of().Card)).Children(func() {
		ui.Column().Style(s.Padding(theme.SpaceXL, theme.SpaceXXL), s.MaxWidth(theme.Length(880)), s.Width(s.Fill), s.Margin(0, s.AutoMargin)).Children(func() {
			markdown.View(sp.text, opts)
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

func buildTablePreview(table *previewTable) {
	columns := make([]ui.TableColumn, len(table.header))
	for i, title := range table.header {
		columns[i] = ui.TableColumn{Title: title, ID: strconv.Itoa(i), MinWidth: 80}
	}
	ui.Table(table.rows, func(row previewTableRow) int { return row.index }, columns, func(row previewTableRow, col int) {
		ui.Text(row.cells[col]).Style(s.NoWrap(true), s.FontSize(theme.Body))
	}).
		RowLabel(func(row previewTableRow) string { return "Row " + strconv.Itoa(row.index+1) }).
		Label("Attachment table").
		Key("attachment-viewer-table").
		Style(s.Grow(1), s.Basis(0), s.MinHeight(0), s.Width(s.Fill), s.Background(theme.Of().Card))
}

var (
	viewerPlainButton = s.Of(
		s.Height(theme.Length(theme.ControlHeightSmall)), s.NoShrink(true), s.Padding(0, theme.SpaceS),
		s.Radius(theme.RadiusPill), s.Background(s.Transparent), s.TextColor(theme.Of().Text),
		s.Hover(s.Background(theme.Of().ListHover)),
		s.Pressed(s.Background(theme.Of().Active)),
		s.Disabled(s.Background(s.Transparent), s.TextColor(theme.Of().TextDisabled)),
	)
	viewerPrimaryButton = s.Of(
		s.Background(theme.Of().Primary), s.TextColor(theme.Of().OnPrimary), s.BorderColor(theme.Of().Primary),
		s.Hover(s.Background(theme.Of().PrimaryHover)),
		s.Pressed(s.Background(theme.Of().PrimaryPressed)),
		// Disabled, it reads as the plain button does: muted text on the card.
		s.Disabled(s.Background(theme.Of().Card), s.BorderColor(theme.Of().ControlBorder), s.TextColor(theme.Of().TextDisabled)),
	)
)

// viewerPill groups related controls on one rounded track.
func viewerPill(key, label string, children func()) {
	ui.Row().Key(key).Role(ui.RoleGroup).Label(label).
		Style(
			s.Height(theme.Length(theme.ControlHeight)), s.NoShrink(true), s.Align(s.Center), s.Gap(theme.SpaceXXS),
			s.Padding(0, theme.SpaceXXS), s.Radius(theme.RadiusPill),
			s.BorderWidth(1), s.BorderColor(theme.Of().Divider), s.Background(theme.Of().Card),
		).
		Children(children)
}

func viewerIconButton(key, label string, icon *ui.SVG) ui.Element {
	size := theme.Length(theme.ControlHeightSmall)
	return ui.ButtonBase().Key(key).
		Label(label).
		Tooltip(label).
		Style(viewerPlainButton, s.Width(size), s.Padding(0), s.TextColor(theme.Of().TextMuted), s.Hover(s.TextColor(theme.Of().Text))).
		Children(func() {
			ui.Icon(icon).Style(s.FontSize(theme.Length(16)), s.Margin(0, s.AutoMargin))
		})
}

func viewerButton(key, label string, icon *ui.SVG) ui.Element {
	return ui.ButtonBase().Key(key).
		Label(label).
		Style(
			s.Height(theme.Length(theme.ControlHeight)), s.NoShrink(true), s.Padding(0, theme.SpaceM),
			s.Gap(theme.SpaceXS), s.Align(s.Center), s.Radius(theme.RadiusControl),
			s.BorderWidth(1), s.BorderColor(theme.Of().ControlBorder), s.Background(theme.Of().Card), s.TextColor(theme.Of().Text),
			s.Hover(s.Background(theme.Of().ListHover)),
			s.Pressed(s.Background(theme.Of().Active)),
			s.Disabled(s.TextColor(theme.Of().TextDisabled)),
		).
		Children(func() {
			ui.Icon(icon).Style(s.FontSize(theme.Length(16)))
			ui.Text(label).Style(s.FontSize(theme.Body))
		})
}
