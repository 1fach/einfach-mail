package mail

import (
	"github.com/egoist/mygo/ui"

	domainshared "einfach-mail/internal/domain/shared"
	"einfach-mail/internal/ui/components"
	"einfach-mail/internal/ui/icons"
)

// The view keeps one copy of the composer, so a popped-out composer and an
// inline one are the same draft. A popped-out reader owns its message, its
// rendered HTML and its link menu (a readerPane), because the main window keeps
// reading other messages.

const (
	popOutLabel   = "Pop out"
	dockBackLabel = "Dock back"

	composeWindowStateKey = "compose"
	readerWindowStateKey  = "reader"
	viewerWindowStateKey  = "attachment-viewer"

	updateInProgressReason = "Wait for the current mail change to finish."
	dockHiddenReason       = "Mail is not showing."
	openWindowFailed       = "Could not open a new window."
)

// closePopouts force-closes every pop-out window, so neither a window nor the
// message a reader shows outlives the view.
func (v *View) closePopouts() {
	v.closeComposerWindow()
	v.closePoppedReader()
}

// popoutTitleBar has the caption controls only, because the composer's header
// and the message's subject already name the window.
func popoutTitleBar(id string, controls PopoutWindowControls) components.TitleBarSpec {
	return components.TitleBarSpec{
		ID:         id,
		Maximized:  controls.IsMaximized,
		Buttons:    controls.CaptionButtons,
		OnMinimize: controls.Minimize,
		OnMaximize: controls.ToggleMaximize,
		OnRestore:  controls.ToggleMaximize,
		OnClose:    controls.Close,
	}
}

// popoutWindowOptions gives each kind of window one state key, so the host can
// bring back where the user left it.
func popoutWindowOptions(title, stateKey string) PopoutWindowOptions {
	return PopoutWindowOptions{
		Title:     title,
		StateKey:  stateKey,
		Width:     popoutWidth,
		Height:    popoutHeight,
		MinWidth:  popoutMinWidth,
		MinHeight: popoutMinHeight,
	}
}

// composerPoppedOut reports whether the reading pane shows the draft's
// placeholder, which lasts until the user opens another message there.
func (v *View) composerPoppedOut() bool {
	return v.composerWindow != nil && v.openMessageGen == v.composerPopGen
}

// focusOpenComposer never lets a second composer replace the open one, so the
// draft is not lost.
func (v *View) focusOpenComposer(from *readerPane) bool {
	if v.composer == nil {
		return false
	}
	if v.composerWindow != nil {
		v.composerWindow.Focus()
	} else if v.hidden {
		v.popOutComposerFrom(from)
	}
	return true
}

// showComposerWhereSeen moves a composer that opened while Mail is hidden into
// a window, the only place a person can see it.
func (v *View) showComposerWhereSeen(from *readerPane) {
	if !v.hidden {
		return
	}
	v.popOutComposerFrom(from)
	if v.composerWindow == nil {
		v.dropComposer()
	}
}

func (v *View) popOutComposer() { v.popOutComposerFrom(v.mainReader) }

func (v *View) popOutComposerFrom(from *readerPane) {
	cs := v.composer
	host := v.opts.PopoutHost
	if cs == nil || !cs.open || host == nil || v.composerWindow != nil || v.isClosed() {
		return
	}
	var win PopoutWindow
	opts := popoutWindowOptions(cs.title(v.pendingSend != nil), composeWindowStateKey)
	opts.Build = v.buildComposerWindow
	opts.OnCloseRequest = func() bool {
		allowed := false
		v.commit(func() { allowed = v.requestComposerWindowClose(win) })
		return allowed
	}
	opts.OnClosed = func() { v.commit(func() { v.composerWindowClosed(win) }) }
	win, _, err := host.OpenWindow(opts)
	if err != nil {
		v.failedIn(from, openWindowFailed)
		return
	}
	v.composerWindow = win
	v.composerPopGen = v.openMessageGen
}

func (v *View) dockComposer() {
	if v.hidden {
		return
	}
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

// SetComposerDockedHandler lets the workspace tell the user where the message
// went when Mail is out of sight. Set it before mounting the pane.
func (v *View) SetComposerDockedHandler(handler func()) {
	v.commit(func() { v.onComposerDocked = handler })
}

func (v *View) requestComposerWindowClose(win PopoutWindow) bool {
	if win == nil || v.composerWindow != win {
		return true
	}
	cs := v.composer
	if (cs != nil && cs.inFlight) || v.draftBusy {
		return false
	}
	// The window is going away, so it is not closed again from closeComposer.
	v.composerWindow = nil
	if v.HasUnsavedComposer() {
		if v.hidden {
			cs.hiddenFocus = cs.lastFocus
		}
		if v.onComposerDocked != nil {
			v.onComposerDocked()
		}
		return true
	}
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
	main := v.mainReader
	return v.popped != nil && main.detail.kind == detailOpened &&
		main.detail.opened.Message().ID() == v.popped.msgID
}

// readerWindowAction is nil without an opened message, and in the reading pane
// without a window host.
func (v *View) readerWindowAction(pane *readerPane) *components.GlassPillAction {
	if pane.detail.kind != detailOpened {
		return nil
	}
	if pane.isPopout {
		action := &components.GlassPillAction{ID: "reader-dock-back", Label: dockBackLabel, Icon: icons.DockIn, OnClick: v.actIn(pane, v.dockReader)}
		switch {
		case v.hidden:
			action.Disabled, action.Tooltip = true, dockHiddenReason
		case v.dockWaitsForUpdate(pane):
			action.Disabled, action.Tooltip = true, updateInProgressReason
		}
		return action
	}
	if v.opts.PopoutHost == nil {
		return nil
	}
	return &components.GlassPillAction{ID: "reader-pop-out", Label: popOutLabel, Icon: icons.PopOut, OnClick: v.actIn(pane, v.popOutReader)}
}

// popOutReader keeps one message out at a time: popping out another closes the
// first.
func (v *View) popOutReader() {
	host, main := v.opts.PopoutHost, v.mainReader
	if host == nil || v.isClosed() || main.detail.kind != detailOpened {
		return
	}
	msg := main.detail.opened.Message()
	pane := newReaderPane(nil, true)
	pane.msgID = msg.ID()
	// The window starts on the text view: its web view is its own and empty.
	pane.detail = main.detail
	pane.detail.htmlState = htmlViewText
	pane.detail.richHTML = nil
	pane.detail.htmlErr = ""
	pane.detail.attachSaveActive, pane.detail.attachSaveID = false, ""
	if !pane.detail.failure.signIn || pane.detail.failure.viewer != nil {
		pane.detail.failure = readerFailure{}
	}

	v.closePoppedReader()
	title, ok := msg.Metadata().Subject().Get()
	if !ok || title == "" {
		title = "(No subject)"
	}
	opts := popoutWindowOptions(title, readerWindowStateKey)
	opts.Build = func(controls PopoutWindowControls) { v.buildReaderWindow(controls, pane) }
	opts.OnClosed = func() { v.commit(func() { v.detachPoppedReader(pane) }) }
	win, renderer, err := host.OpenWindow(opts)
	if err != nil {
		v.notify(components.StatusToastSpec{Kind: components.StatusError, Message: openWindowFailed})
		return
	}
	pane.window, pane.renderer = win, renderer
	v.popped = pane
	// The reading pane shows a placeholder now, so it drops its own rendered view.
	main.showText()
}

// dockSwitchesFolder is true when docking pane back must first select the
// folder of its message, because the reading pane shows another message from
// another folder.
func (v *View) dockSwitchesFolder(pane *readerPane) bool {
	if id, ok := v.mainReader.selectedMessageID(); ok && id == pane.msgID {
		return false
	}
	folder := pane.detail.opened.Message().Folder()
	return v.selectedFolder == nil || *v.selectedFolder != folder
}

// dockWaitsForUpdate is true while a mail change blocks the folder switch that
// docking pane back needs. Docking then would close the window and leave the
// message in neither window.
func (v *View) dockWaitsForUpdate(pane *readerPane) bool {
	return v.messageUpdateInProgress() && v.dockSwitchesFolder(pane)
}

func (v *View) dockReader() {
	pane := v.popped
	if pane == nil || v.hidden || v.dockWaitsForUpdate(pane) {
		return
	}
	restored := pane.detail
	if !restored.failure.signIn || restored.failure.viewer != nil {
		restored.failure = readerFailure{}
	}
	v.closePoppedReader()
	if id, ok := v.mainReader.selectedMessageID(); !ok || id != pane.msgID {
		restored.htmlState, restored.richHTML, restored.htmlErr = htmlViewText, nil, ""
		// The save, if one is still running, belongs to the window that closed.
		restored.attachSaveActive, restored.attachSaveID = false, ""
		folder := restored.opened.Message().Folder()
		if v.selectedFolder != nil && *v.selectedFolder == folder {
			v.mainReader.reset(restored)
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
	pane := v.popped
	if pane == nil {
		return
	}
	v.detachPoppedReader(pane)
	if pane.window != nil {
		pane.window.Close()
	}
}

// detachPoppedReader is for a reader window that is closing or gone. Its
// dialogs go with it.
func (v *View) detachPoppedReader(pane *readerPane) {
	pane.closed = true
	pane.viewer.close()
	for _, st := range v.writeStatuses() {
		if st.reader == pane {
			*st = messageWriteStatus{}
		}
	}
	if v.popped == pane {
		v.popped = nil
	}
	if v.dialogPane == pane {
		v.dialogPane = v.mainReader
		v.messagePicker.open = false
		v.categoryPicker.open = false
		v.permanentDelete.confirmOpen = false
	}
}

func (v *View) buildReaderWindow(controls PopoutWindowControls, pane *readerPane) {
	if v.isClosed() || pane.closed {
		return
	}
	v.attach()
	clock := v.viewClock()
	ui.Column().Key("mail-reader-window").Style(paneStyle).Children(func() {
		components.TitleBar(popoutTitleBar("reader-title-bar", controls))
		v.show(func() bool { return !pane.closed }, func() { v.buildMessageReaderPane(pane, clock, false) })
	})
	v.buildMessagePickerModal(pane)
	v.buildCategoryPickerModal(pane)
	v.buildPermanentDeleteDialog(pane)
	v.buildOpenAttachmentConfirmDialog(pane)
	v.buildAttachmentViewer(pane, func() { components.TitleBar(popoutTitleBar("attachment-viewer-reader-title-bar", controls)) }, nil)
}
