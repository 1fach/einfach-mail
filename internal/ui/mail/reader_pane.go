package mail

import (
	"slices"

	"github.com/egoist/mygo/ui"

	domainmail "einfach-mail/internal/domain/mail"
	domainshared "einfach-mail/internal/domain/shared"
)

// readerPane is the state of one place that reads a message: the reading pane
// or a pop-out reader window. The reading pane (View.mainReader) never changes
// identity. A popped-out reader keeps its own message, rendered HTML and link
// menu, because the main window keeps reading other messages. Code that reads
// or writes a message's state takes the pane explicitly.
type readerPane struct {
	detail messageDetailState
	// openHTMLGen and openAttachGen guard the results of HTML and attachment
	// work for the message the pane shows.
	openHTMLGen           uint64
	openAttachGen         uint64
	confirmOpenAttach     bool
	confirmOpenAttachPath string
	// linksOpen and previewedLinks end with the body they belong to.
	// previewedLinks are the destinations of the body links under the pointer
	// and with the keyboard focus, the last one reached last.
	linksOpen      *ui.Signal[bool]
	previewedLinks []string
	// renderer is the pane's own web view, nil when the pane has none.
	renderer HTMLRenderer
	// viewer previews the pane's attachments. It closes with the message.
	viewer attachmentViewer
	// recipientsOpen is which To, Cc and Bcc lines of the message are open.
	recipientsOpen recipientsOpen

	// isPopout, msgID, window and closed describe a pop-out reader window.
	isPopout bool
	msgID    domainshared.MessageID
	window   PopoutWindow
	closed   bool
}

func newReaderPane(renderer HTMLRenderer, isPopout bool) *readerPane {
	return &readerPane{
		linksOpen: ui.NewSignal(false),
		renderer:  renderer,
		viewer:    attachmentViewer{modeIndex: ui.NewSignal(0)},
		isPopout:  isPopout,
	}
}

// selectedMessageID is the message the pane shows or is opening.
func (p *readerPane) selectedMessageID() (domainshared.MessageID, bool) {
	switch p.detail.kind {
	case detailLoading, detailFailed:
		return p.detail.messageID, true
	case detailOpened:
		return p.detail.opened.Message().ID(), true
	default:
		return domainshared.MessageID{}, false
	}
}

// firstAttachmentOf is the first attachment of the message id while the pane
// shows it with its attachments loaded. The list alone does not know their names.
func (p *readerPane) firstAttachmentOf(id domainshared.MessageID) (domainmail.Attachment, bool) {
	d := p.detail
	if d.kind != detailOpened || d.opened.Message().ID() != id || d.attachState != attachLoaded || len(d.attachments) == 0 {
		return domainmail.Attachment{}, false
	}
	return d.attachments[0], true
}

// reset drops the rendered HTML and attachment state, so neither outlives the
// message it belongs to.
func (p *readerPane) reset(next messageDetailState) {
	p.openHTMLGen++
	p.openAttachGen++
	p.confirmOpenAttach = false
	p.confirmOpenAttachPath = ""
	p.clearRenderer()
	p.forgetLinks()
	p.viewer.close()
	p.recipientsOpen = recipientsOpen{}
	p.detail = next
}

func (p *readerPane) forgetLinks() {
	p.previewedLinks = nil
	p.linksOpen.Set(false)
}

func (p *readerPane) previewedLink() string {
	if len(p.previewedLinks) == 0 {
		return ""
	}
	return p.previewedLinks[len(p.previewedLinks)-1]
}

func (p *readerPane) stopPreviewing(href string) {
	if i := slices.Index(p.previewedLinks, href); i >= 0 {
		p.previewedLinks = slices.Delete(p.previewedLinks, i, i+1)
	}
}

func (p *readerPane) clearRenderer() {
	if p.renderer != nil {
		p.renderer.Clear()
	}
}

// releaseStaleHTML keeps the renderer's document when a newer load or the
// rendered view now owns it.
func (p *readerPane) releaseStaleHTML() {
	if p.detail.htmlState != htmlViewLoading && p.detail.htmlState != htmlViewLoaded {
		p.clearRenderer()
	}
}

// showText returns to the text view and drops the rendered HTML.
func (p *readerPane) showText() {
	p.openHTMLGen++
	p.clearRenderer()
	p.detail.htmlState = htmlViewText
	p.detail.richHTML = nil
	p.detail.htmlErr = ""
}

// htmlRendered is true while the pane's web view shows the message.
func (p *readerPane) htmlRendered() bool {
	return p.detail.htmlState == htmlViewLoaded && p.detail.richHTML != nil && p.renderer != nil
}

// canLoadHTML is true when the pane has a web view that can render.
func (p *readerPane) canLoadHTML() bool {
	return p.renderer != nil && p.renderer.Available()
}

// isDraft is true only when the server says so. An unknown flag keeps the
// ordinary message commands.
func (p *readerPane) isDraft() bool {
	if p.detail.kind != detailOpened {
		return false
	}
	isDraft, known := p.detail.opened.Message().Metadata().IsDraft().Get()
	return known && isDraft
}

// postFor posts a background result for pane. A window that has closed since
// drops it.
func (v *View) postFor(pane *readerPane, change func()) {
	v.postUI(func() {
		if !pane.closed {
			change()
		}
	})
}

// actIn is act for a control in pane's window. A window that has closed runs
// nothing.
func (v *View) actIn(pane *readerPane, change func()) func() {
	if change == nil {
		return nil
	}
	return v.act(func() {
		if !pane.closed {
			change()
		}
	})
}

// messageDialogOpen reports whether a Move, Copy, Categories or permanent
// delete dialog is open. They share one dialogPane, so a second one would pull
// the first into the other window.
func (v *View) messageDialogOpen() bool {
	return v.messagePicker.open || v.categoryPicker.open || v.permanentDelete.confirmOpen
}

// readerFolder is the folder of the pane's own message for a pop-out reader,
// because the main window may have moved on.
func (v *View) readerFolder(pane *readerPane) domainmail.FolderReference {
	if pane.isPopout {
		return pane.detail.opened.Message().Folder()
	}
	return *v.selectedFolder
}

// clearDetailOf is for after the server confirmed that id left the folder. It
// leaves the reading pane alone when it shows another message.
func (v *View) clearDetailOf(id domainshared.MessageID) {
	if current, ok := v.mainReader.selectedMessageID(); ok && current != id {
		return
	}
	v.mainReader.reset(messageDetailState{kind: detailEmpty})
}
