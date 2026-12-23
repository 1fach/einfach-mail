package mail

import (
	"github.com/egoist/mygo/ui"

	domainmail "einfach-mail/internal/domain/mail"
	domainshared "einfach-mail/internal/domain/shared"
	"einfach-mail/internal/ui/components"
	"einfach-mail/internal/ui/icons"
)

// The view keeps one copy of the composer, so a popped-out composer and an
// inline one are the same draft. A popped-out reader owns its message, its
// rendered HTML and its link menu (a readerSurface), because the main window
// keeps reading other messages.

const (
	popOutLabel   = "Pop out"
	dockBackLabel = "Dock back"
)

type poppedReaderState struct {
	readerSurface
	msgID    domainshared.MessageID
	window   PopoutWindow
	renderer HTMLRenderer
	closed   bool
}

// closePopouts force-closes every pop-out window, so neither a window nor the
// message a reader shows outlives the view.
func (v *View) closePopouts() {
	v.closeComposerWindow()
	v.closePoppedReader()
}

func (v *View) dialogsOpen() bool {
	return v.messagePicker.open || v.categoryPicker.open || v.permanentDelete.confirmOpen
}

// popoutTitleBar has the caption controls only, because the composer's header
// and the message's subject already name the window.
func popoutTitleBar(id string, controls PopoutWindowControls) components.TitleBarSpec {
	return components.TitleBarSpec{
		ID:         id,
		Maximized:  controls.IsMaximized,
		OnMinimize: controls.Minimize,
		OnMaximize: controls.ToggleMaximize,
		OnRestore:  controls.ToggleMaximize,
		OnClose:    controls.Close,
	}
}

func popoutWindowOptions(title string) PopoutWindowOptions {
	return PopoutWindowOptions{
		Title:     title,
		Width:     popoutWidth,
		Height:    popoutHeight,
		MinWidth:  popoutMinWidth,
		MinHeight: popoutMinHeight,
	}
}

// composerPoppedOut reports whether the reading pane shows the draft's
// placeholder, which lasts until the user opens another message there.
func (v *View) composerPoppedOut() bool {
	return v.surface == nil && v.composerWindow != nil && v.openMessageGen == v.composerPopGen
}

// focusOpenComposer never lets a second composer replace the open one, so the
// draft is not lost.
func (v *View) focusOpenComposer() bool {
	if v.composer == nil {
		return false
	}
	if v.composerWindow != nil {
		v.composerWindow.Focus()
	}
	return true
}

func (v *View) popOutComposer() {
	cs := v.composer
	host := v.opts.PopoutHost
	if cs == nil || !cs.open || host == nil || v.composerWindow != nil || v.isClosed() {
		return
	}
	var win PopoutWindow
	opts := popoutWindowOptions(cs.title(v.pendingSend != nil))
	opts.Build = v.buildComposerWindow
	opts.OnCloseRequest = func() bool {
		allowed := false
		v.commit(func() { allowed = v.requestComposerWindowClose() })
		return allowed
	}
	opts.OnClosed = func() { v.commit(func() { v.composerWindowClosed(win) }) }
	win, _, err := host.OpenWindow(opts)
	if err != nil {
		v.notify(components.StatusToastSpec{Kind: components.StatusError, Message: "Could not open a new window."})
		return
	}
	v.composerWindow = win
	v.composerPopGen = v.openMessageGen
}

func (v *View) dockComposer() {
	v.closeComposerWindow()
}

// closeComposerWindow closes the composer's window without asking.
func (v *View) closeComposerWindow() {
	win := v.composerWindow
	if win == nil {
		return
	}
	v.composerWindow = nil
	win.Close()
}

// dropComposer skips the checks of closeComposer, because its caller has
// already decided.
func (v *View) dropComposer() {
	if v.composer != nil {
		v.composer.open = false
	}
	v.composer = nil
	v.closeComposerWindow()
}

// requestComposerWindowClose is vetoed by a send or a draft write in flight, as
// closing the inline composer is.
func (v *View) requestComposerWindowClose() bool {
	cs := v.composer
	if cs != nil && cs.inFlight {
		return false
	}
	// The window is going away, so it is not closed again from closeComposer.
	v.composerWindow = nil
	v.closeComposer()
	return true
}

func (v *View) composerWindowClosed(win PopoutWindow) {
	if v.composerWindow == win {
		v.composerWindow = nil
	}
}

// buildComposerWindow waits until the view has let go of the inline composer,
// because the composer shows in one window at a time.
func (v *View) buildComposerWindow(controls PopoutWindowControls) {
	if v.isClosed() {
		return
	}
	v.attach()
	ui.Column().Key("mail-composer-window").Style(paneStyle).Children(func() {
		components.TitleBar(popoutTitleBar("composer-title-bar", controls))
		v.show(func() bool { return v.composerWindow != nil }, func() {
			v.buildComposerPane(false)
		})
	})
	v.show(func() bool { return v.composerWindow != nil }, v.buildComposerDialogs)
}

func (v *View) readerPoppedOut() bool {
	return v.surface == nil && v.popped != nil && v.detail.kind == detailOpened &&
		v.detail.opened.Message().ID() == v.popped.msgID
}

// readerWindowAction is nil without an opened message, and in the reading pane
// without a window host.
func (v *View) readerWindowAction() *components.GlassPillAction {
	if v.detail.kind != detailOpened {
		return nil
	}
	if v.surface != nil {
		return &components.GlassPillAction{ID: "reader-dock-back", Label: dockBackLabel, Icon: icons.DockIn, OnClick: v.onMain(v.dockReader)}
	}
	if v.opts.PopoutHost == nil {
		return nil
	}
	return &components.GlassPillAction{ID: "reader-pop-out", Label: popOutLabel, Icon: icons.PopOut, OnClick: v.act(v.popOutReader)}
}

// popOutReader keeps one message out at a time: popping out another closes the
// first.
func (v *View) popOutReader() {
	host := v.opts.PopoutHost
	if host == nil || v.surface != nil || v.isClosed() || v.detail.kind != detailOpened {
		return
	}
	msg := v.detail.opened.Message()
	pr := &poppedReaderState{readerSurface: newReaderSurface(), msgID: msg.ID()}
	// The window starts on the text view: its web view is its own and empty.
	pr.detail = v.detail
	pr.detail.htmlState = htmlViewText
	pr.detail.richHTML = nil
	pr.detail.htmlErr = ""
	pr.detail.attachSaveActive = false

	v.closePoppedReader()
	title, ok := msg.Metadata().Subject().Get()
	if !ok || title == "" {
		title = "(No subject)"
	}
	opts := popoutWindowOptions(title)
	opts.Build = func(controls PopoutWindowControls) { v.buildReaderWindow(controls, pr) }
	opts.OnClosed = func() { v.commit(func() { v.detachPoppedReader(pr) }) }
	win, renderer, err := host.OpenWindow(opts)
	if err != nil {
		v.notify(components.StatusToastSpec{Kind: components.StatusError, Message: "Could not open a new window."})
		return
	}
	pr.window, pr.renderer = win, renderer
	v.popped = pr
	// The reading pane shows a placeholder now, so it drops its own rendered view.
	v.showOpenedMessageText()
}

func (v *View) dockReader() {
	pr := v.popped
	if pr == nil {
		return
	}
	restored := pr.detail
	v.closePoppedReader()
	if id, ok := v.selectedMessageID(); !ok || id != pr.msgID {
		restored.htmlState, restored.richHTML, restored.htmlErr = htmlViewText, nil, ""
		folder := restored.opened.Message().Folder()
		if v.selectedFolder != nil && *v.selectedFolder == folder {
			v.resetDetail(restored)
		} else {
			// The main window moved to another folder, where this message is not
			// listed and its commands would all be off. Go back to its folder and
			// open it once that list has loaded.
			v.selectFolder(folder)
			if v.selectedFolder != nil && *v.selectedFolder == folder {
				v.dockRestore = &restored
			}
		}
	}
	v.compactPane = compactPaneReader
}

func (v *View) poppedReaderMatches(id domainshared.MessageID) bool {
	return v.popped != nil && v.popped.msgID == id
}

func (v *View) closePoppedReader() {
	pr := v.popped
	if pr == nil {
		return
	}
	v.detachPoppedReader(pr)
	if pr.window != nil {
		pr.window.Close()
	}
}

// detachPoppedReader is for a reader window that is closing or gone.
func (v *View) detachPoppedReader(pr *poppedReaderState) {
	pr.closed = true
	if v.popped == pr {
		v.popped = nil
	}
	if v.dialogSurface == pr {
		v.dialogSurface = nil
		v.messagePicker.open = false
		v.categoryPicker.open = false
		v.permanentDelete.confirmOpen = false
	}
}

func (v *View) buildReaderWindow(controls PopoutWindowControls, pr *poppedReaderState) {
	if v.isClosed() || pr.closed {
		return
	}
	v.attach()
	clock := v.viewClock()
	v.at(pr, func() {
		ui.Column().Key("mail-reader-window").Style(paneStyle).Children(func() {
			components.TitleBar(popoutTitleBar("reader-title-bar", controls))
			v.show(func() bool { return !pr.closed }, func() { v.buildMessageReaderPane(clock, false) })
		})
		v.buildMessagePickerModal()
		v.buildCategoryPickerModal()
		v.buildPermanentDeleteDialog()
		v.buildOpenAttachmentConfirmDialog()
	})
}

// at runs fn with the view pointed at pr's surface, or for nil at the reading
// pane's, so the reader code uses the message, HTML and link menu of fn's
// window.
func (v *View) at(pr *poppedReaderState, fn func()) {
	if v.surface == pr {
		fn()
		return
	}
	surface, state := v.surface, v.readerSurface
	defer func() { v.surface, v.readerSurface = surface, state }()
	v.surface, v.readerSurface = pr, v.mainSurface
	if pr != nil {
		v.readerSurface = &pr.readerSurface
	}
	fn()
}

// runOn runs fn on pr's surface as at does. A closed reader runs nothing, and a
// dialog the action opens shows in that reader's window.
func (v *View) runOn(pr *poppedReaderState, fn func()) {
	if pr == nil || v.surface == pr {
		v.at(pr, fn)
		return
	}
	if pr.closed {
		return
	}
	dialogsBefore := v.dialogsOpen()
	v.at(pr, fn)
	if !dialogsBefore && v.dialogsOpen() && v.dialogSurface == nil && !pr.closed {
		v.dialogSurface = pr
	}
}

// onMain makes change act on the reading pane, whichever window its control is
// in.
func (v *View) onMain(change func()) func() {
	return func() { v.commit(func() { v.at(nil, change) }) }
}

func (v *View) showsDialogs() bool { return v.dialogSurface == v.surface }

func (v *View) htmlRenderer() HTMLRenderer {
	if v.surface != nil {
		return v.surface.renderer
	}
	return v.opts.HTMLRenderer
}

// surfacePoster posts background results for the surface that is acting now. A
// result for a window that has closed is dropped.
func (v *View) surfacePoster() func(func()) {
	pr := v.surface
	if pr == nil {
		return v.postUI
	}
	return func(fn func()) { v.postUI(func() { v.runOn(pr, fn) }) }
}

// readerFolder is, for a pop-out reader, the folder of its own message, because
// the main window may have moved on.
func (v *View) readerFolder() domainmail.FolderReference {
	if v.surface != nil {
		return v.detail.opened.Message().Folder()
	}
	return *v.selectedFolder
}

// clearDetailOf is for after the server confirmed that id left the folder. It
// leaves a pane that shows another message alone.
func (v *View) clearDetailOf(id domainshared.MessageID) {
	if current, ok := v.selectedMessageID(); ok && current != id {
		return
	}
	v.resetDetail(messageDetailState{kind: detailEmpty})
}
