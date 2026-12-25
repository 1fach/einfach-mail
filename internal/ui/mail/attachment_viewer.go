package mail

import (
	"context"
	"errors"
	"path"
	"strings"

	"github.com/egoist/mygo/ui"
	"github.com/egoist/mygo/ui/editor"

	appmail "einfach-mail/internal/application/mail"
	domainmail "einfach-mail/internal/domain/mail"
	domainshared "einfach-mail/internal/domain/shared"
	"einfach-mail/internal/ui/components"
	"einfach-mail/internal/ui/theme"
)

type viewerPhase int

const (
	viewerClosed viewerPhase = iota
	viewerLoading
	viewerReady
	viewerUnsupported
	viewerMismatch
	viewerFailed
)

const (
	viewerWidth        float32 = 1120
	viewerHeight       float32 = 740
	viewerWindowWidth          = 960
	viewerWindowHeight         = 740
)

// attachmentViewer is the Quick Look of one reader pane, on the attachment at
// index of that pane's list. It drops what it fetched as it closes or moves on,
// and the pane closes it when its message changes or its window closes.
type attachmentViewer struct {
	phase viewerPhase
	index int
	// gen guards fetch and decode results. Every open, step and close bumps
	// it, so a late result for another attachment is dropped.
	gen    uint64
	cancel context.CancelFunc
	// preview is set in viewerReady only.
	preview *shownPreview
	// note is the card's sentence in viewerUnsupported and viewerFailed.
	note string
	// window is the pop-out window, nil while the viewer is docked.
	window PopoutWindow
	frame  components.ModalFrame
	// hoveredLink is the destination of the Markdown link under the pointer.
	hoveredLink string
	// modeIndex is what the Rendered / Source and Table / Source switches
	// edit. It follows preview.showSource.
	modeIndex *ui.Signal[int]
}

// shownPreview is a decoded attachment and how the user looks at it.
type shownPreview struct {
	decodedPreview
	// source shows text and code, and the source of Markdown and tables.
	source *editor.State
	// zoom is 0 while the image fits the stage, and its scale otherwise.
	zoom         float32
	quarterTurns int
	showSource   bool
	// stage is the image's scroll view, whose size the zoom steps start from.
	stage ui.Element
}

// sourceLineHeight puts the lines of a source 21 px apart at its 13 px font.
const sourceLineHeight = 1.6

func newShownPreview(decoded decodedPreview, name string) *shownPreview {
	shown := &shownPreview{decodedPreview: decoded}
	if decoded.kind != domainmail.PreviewImage {
		buf := editor.NewBuffer(decoded.text)
		buf.SetLanguage(editor.LanguageFor(name))
		shown.source = &editor.State{
			Buffer: buf, ReadOnly: true, Label: "Attachment source",
			// Nothing here is edited, so no line stands out and no guide draws.
			NoActiveLine: true, NoIndentGuides: true, LineHeight: sourceLineHeight, GutterPadding: theme.SpaceL,
		}
	}
	// A table that did not parse has only its source to show.
	shown.showSource = decoded.kind == domainmail.PreviewTable && decoded.table == nil
	return shown
}

func (vw *attachmentViewer) open() bool { return vw.phase != viewerClosed }

func (vw *attachmentViewer) syncControls() { vw.modeIndex.Set(viewerModeIndex(vw.preview)) }

func (vw *attachmentViewer) stopFetch() {
	if cancel := vw.cancel; cancel != nil {
		vw.cancel = nil
		cancel()
	}
}

// stopWork cancels the fetch in flight, ignores its result and drops the
// decoded preview.
func (vw *attachmentViewer) stopWork() {
	vw.gen++
	vw.stopFetch()
	vw.preview = nil
}

func (vw *attachmentViewer) close() {
	vw.stopWork()
	vw.phase, vw.note, vw.hoveredLink = viewerClosed, "", ""
	vw.dock()
}

// dock lets go of the viewer's own window, which shows it over its pane again.
// dockHidden is true for a viewer window that would dock into the main reading
// pane while Mail is hidden, where nobody sees it.
func (v *View) dockHidden(pane *readerPane) bool { return v.hidden && pane == v.mainReader }

// dockViewer docks pane's viewer, unless that is into a hidden pane.
func (v *View) dockViewer(pane *readerPane) func() {
	return func() {
		if !v.dockHidden(pane) {
			pane.viewer.dock()
		}
	}
}

func (vw *attachmentViewer) dock() {
	if win := vw.window; win != nil {
		vw.window = nil
		win.Close()
	}
}

func viewerAttachment(pane *readerPane) (domainmail.Attachment, bool) {
	vw := &pane.viewer
	if !vw.open() || vw.index < 0 || vw.index >= len(pane.detail.attachments) {
		return domainmail.Attachment{}, false
	}
	return pane.detail.attachments[vw.index], true
}

// attachmentPreviewKind is PreviewNone for anything the app cannot fetch.
func attachmentPreviewKind(att domainmail.Attachment) domainmail.AttachmentPreviewKind {
	if att.Kind() != domainmail.AttachmentKindFile || att.IsTooLargeToDownload() {
		return domainmail.PreviewNone
	}
	return domainmail.PreviewKindFor(att.Name(), att.ContentType())
}

// openViewer shows the attachment at index of pane's list. A type the app does
// not preview, or one declared larger than its kind's cap, gets its card
// without a fetch.
func (v *View) openViewer(pane *readerPane, index int) {
	if pane.detail.kind != detailOpened || index < 0 || index >= len(pane.detail.attachments) {
		return
	}
	vw := &pane.viewer
	vw.stopWork()
	vw.index, vw.note, vw.hoveredLink = index, "", ""
	att := pane.detail.attachments[index]
	kind := attachmentPreviewKind(att)
	size, sized := att.Size().Get()
	switch {
	case kind == domainmail.PreviewNone:
		vw.phase, vw.note = viewerUnsupported, unsupportedNote(att)
	case sized && size > kind.MaxBytes():
		vw.phase, vw.note = viewerUnsupported, "This file is too large to preview."
	case v.workflow == nil || v.selectedFolder == nil:
		vw.phase, vw.note = viewerFailed, "The attachment could not be downloaded right now."
	default:
		v.startViewerFetch(pane, att)
	}
}

func unsupportedNote(att domainmail.Attachment) string {
	if att.Kind() != domainmail.AttachmentKindFile {
		return "This attachment can't be previewed in the app."
	}
	if att.IsTooLargeToDownload() {
		return "This attachment exceeds the 25 MiB download limit."
	}
	if ext := attachmentTypeLabel(att.Name()); ext != "" {
		return ext + " files aren't previewed in the app."
	}
	return "This file isn't previewed in the app."
}

// attachmentTypeLabel is the upper-case extension, such as PDF, or "". Markdown
// is spelled out. It reads the sanitized name, as PreviewKindFor does, so a
// trailing dot or space doesn't hide the extension.
func attachmentTypeLabel(name string) string {
	ext := strings.ToUpper(strings.TrimPrefix(path.Ext(domainmail.SanitizeAttachmentName(name)), "."))
	if ext == "MD" || ext == "MARKDOWN" {
		return "Markdown"
	}
	return ext
}

func (v *View) startViewerFetch(pane *readerPane, att domainmail.Attachment) {
	vw := &pane.viewer
	vw.phase = viewerLoading
	ctx, cancel := context.WithCancel(v.rootCtx)
	vw.cancel = cancel
	gen := vw.gen
	workflow, folder, msgID := v.workflow, v.readerFolder(pane), pane.detail.opened.Message().ID()
	go func() {
		var decoded decodedPreview
		loaded, err := workflow.LoadAttachmentPreview(ctx, folder, msgID, att)
		if err == nil {
			// A canceled preview is not decoded.
			err = ctx.Err()
		}
		if err == nil {
			decoded, err = decodePreview(loaded, att.Name())
		}
		v.postFor(pane, func() {
			if gen != pane.viewer.gen {
				return
			}
			pane.viewer.stopFetch()
			v.showLoadedPreview(pane, msgID, att, decoded, err)
		})
	}()
}

func (v *View) showLoadedPreview(pane *readerPane, msgID domainshared.MessageID, att domainmail.Attachment, decoded decodedPreview, err error) {
	vw := &pane.viewer
	switch {
	case err == nil:
		vw.phase, vw.preview = viewerReady, newShownPreview(decoded, att.Name())
	case errors.Is(err, domainmail.ErrAttachmentPreviewMismatch):
		vw.phase = viewerMismatch
		v.recordPreviewMismatch(msgID, att.ID().Value())
	case errors.Is(err, appmail.ErrAttachmentNotPreviewable):
		vw.phase, vw.note = viewerUnsupported, unsupportedNote(att)
	case errors.Is(err, domainmail.ErrAttachmentPreviewTooLarge):
		vw.phase, vw.note = viewerFailed, "This file is too large to preview."
	default:
		vw.phase, vw.note = viewerFailed, attachmentDownloadErrorMessage(err)
	}
}

// previewMismatchKey is an attachment of one message.
type previewMismatchKey struct {
	message    domainshared.MessageID
	attachment string
}

// recordPreviewMismatch keeps Open… away from the attachment in both windows,
// for a save still running and for one that already finished.
func (v *View) recordPreviewMismatch(msgID domainshared.MessageID, attID string) {
	if v.previewMismatches == nil {
		v.previewMismatches = make(map[previewMismatchKey]bool)
	}
	v.previewMismatches[previewMismatchKey{msgID, attID}] = true
	for _, pane := range []*readerPane{v.mainReader, v.popped} {
		if pane == nil {
			continue
		}
		if id, ok := pane.selectedMessageID(); !ok || id != msgID {
			continue
		}
		if saved, ok := pane.detail.savedAttachments[attID]; ok {
			saved.policy = domainmail.OpenPolicyBlocked
			pane.detail.savedAttachments[attID] = saved
		}
	}
}

func (v *View) stepViewer(pane *readerPane, delta int) {
	if next := pane.viewer.index + delta; pane.viewer.open() && next >= 0 && next < len(pane.detail.attachments) {
		v.openViewer(pane, next)
	}
}

func (v *View) saveViewerAttachment(pane *readerPane) {
	if att, ok := viewerAttachment(pane); ok {
		v.startSaveAttachment(pane, att)
	}
}

func (v *View) viewerSaveDisabled(pane *readerPane) bool {
	att, ok := viewerAttachment(pane)
	return !ok || v.opts.AttachmentFiles == nil || pane.detail.attachSaveActive ||
		att.Kind() != domainmail.AttachmentKindFile || att.IsTooLargeToDownload()
}

// popOutViewer moves the preview, already decoded, into a window of its own.
func (v *View) popOutViewer(pane *readerPane) {
	host := v.opts.PopoutHost
	vw := &pane.viewer
	att, ok := viewerAttachment(pane)
	if host == nil || !ok || vw.window != nil || v.isClosed() {
		return
	}
	var win PopoutWindow
	opts := PopoutWindowOptions{
		Title:     att.Name(),
		StateKey:  viewerWindowStateKey,
		Width:     viewerWindowWidth,
		Height:    viewerWindowHeight,
		MinWidth:  popoutMinWidth,
		MinHeight: popoutMinHeight,
		Build:     func(controls PopoutWindowControls) { v.buildViewerWindow(controls, pane) },
		// Closing the window by its caption closes the viewer. Dock back has
		// let go of the window first.
		OnClosed: func() {
			v.commit(func() {
				if pane.viewer.window == win {
					pane.viewer.window = nil
					pane.viewer.close()
				}
			})
		},
	}
	win, _, err := host.OpenWindow(opts)
	if err != nil {
		v.notify(components.StatusToastSpec{Kind: components.StatusError, Message: "Could not open a new window."})
		return
	}
	vw.window = win
}

// Image zoom steps, from the fitted scale up or down.
const (
	viewerZoomStep = 1.25
	viewerZoomMin  = 0.1
	viewerZoomMax  = 8
)

func (vw *attachmentViewer) zoomImage(fitScale, factor float32) {
	sp := vw.preview
	if sp == nil || sp.kind != domainmail.PreviewImage {
		return
	}
	scale := sp.zoom
	if scale == 0 {
		scale = fitScale
	}
	sp.zoom = min(max(scale*factor, viewerZoomMin), viewerZoomMax)
}

func (vw *attachmentViewer) setZoom(zoom float32) {
	if sp := vw.preview; sp != nil {
		sp.zoom = zoom
	}
}

func (vw *attachmentViewer) zoom() float32 {
	if sp := vw.preview; sp != nil {
		return sp.zoom
	}
	return 0
}

// toggleActualSize goes between the image's own size and fitting it.
func (vw *attachmentViewer) toggleActualSize() {
	if vw.zoom() == 1 {
		vw.setZoom(0)
		return
	}
	vw.setZoom(1)
}

func (vw *attachmentViewer) rotate() {
	if sp := vw.preview; sp != nil {
		sp.quarterTurns = (sp.quarterTurns + 1) % 4
	}
}

func viewerModeIndex(sp *shownPreview) int {
	if sp != nil && sp.showSource {
		return 1
	}
	return 0
}

func (vw *attachmentViewer) setSource(show bool) {
	sp := vw.preview
	if sp == nil || (sp.kind == domainmail.PreviewTable && sp.table == nil) {
		return
	}
	sp.showSource = show
}

func (v *View) findInViewerSource(pane *readerPane) {
	sp := pane.viewer.preview
	if sp == nil || sp.source == nil {
		return
	}
	find, ok := editor.CommandNamed("find")
	if !ok {
		return
	}
	if sp.kind == domainmail.PreviewText || sp.showSource {
		sp.source.Run(find)
		return
	}
	// The source editor mounts with this commit, so the find bar opens after.
	sp.showSource = true
	v.postFor(pane, func() { sp.source.Run(find) })
}
