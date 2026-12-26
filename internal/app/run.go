package app

import (
	"os"
	"sync"

	"github.com/egoist/mygo"
	"github.com/egoist/mygo/ui"

	"einfach-mail/internal/ui/theme"
	"einfach-mail/internal/ui/workspace"
)

func vibrancyFor(translucent bool) mygo.Vibrancy {
	if translucent {
		return mygo.VibrancyMica
	}
	return mygo.VibrancyNone
}

func windowDimensions(cfg previewConfig) (width, height int, stateKey string) {
	if cfg.HasWindowSize {
		return cfg.WindowWidth, cfg.WindowHeight, ""
	}
	return defaultWindowWidth, defaultWindowHeight, "main"
}

// windowControls takes getWin because the main window exists only once the
// desktop is ready.
func windowControls(getWin func() *mygo.Window, maximized *maximizeState, buttons *windowButtonsState) workspace.WindowControls {
	return workspace.WindowControls{
		Buttons: buttons.Get,
		Minimize: func() {
			if win := getWin(); win != nil {
				win.Minimize()
			}
		},
		ToggleMaximize: func() {
			if win := getWin(); win != nil {
				win.ToggleMaximize()
			}
		},
		IsMaximized: maximized.Get,
		Focus: func() {
			if win := getWin(); win != nil {
				if win.IsMinimized() {
					win.Restore()
				}
				win.Focus()
			}
		},
		Close: func() {
			if win := getWin(); win != nil {
				win.Close()
			}
		},
	}
}

// mainWindowOptions hides the system title bar, because the workspace draws its
// own.
func mainWindowOptions(width, height int, stateKey string, translucent bool, content mygo.Content) mygo.WindowOptions {
	return mygo.WindowOptions{
		Title:             "Einfach Mail",
		Width:             width,
		Height:            height,
		MinWidth:          minWindowWidth,
		MinHeight:         minWindowHeight,
		StateKey:          stateKey,
		Vibrancy:          vibrancyFor(translucent),
		TitleBarStyle:     mygo.TitleBarHidden,
		HideWindowButtons: true,
		TitleBarHeight:    int(theme.TitleBarHeight),
		Content:           content,
	}
}

// mainWindowCloseSource is the part of *mygo.Window that main-window close
// confirmation needs, so tests can drive OnClose without a desktop.
type mainWindowCloseSource interface {
	OnClose(fn func(e *mygo.CloseEvent)) (off func())
	Update(fn func())
}

// guardMainWindowClose prevents closing the main window while an unsaved
// message would be lost, and asks the workspace to confirm once. A quit
// (Ctrl+C, SIGTERM, App.Quit) is never prevented.
func guardMainWindowClose(win mainWindowCloseSource, ws *workspace.Workspace) {
	win.OnClose(func(e *mygo.CloseEvent) {
		if e.Quitting || !ws.ShouldConfirmWindowClose() {
			return
		}
		e.PreventDefault()
		win.Update(ws.AskWindowClose)
	})
}

func openMail(win *mygo.Window, ws *workspace.Workspace) {
	if win == nil {
		return
	}
	if win.IsMinimized() {
		win.Restore()
	}
	win.Show()
	win.Update(func() { ws.NavigateTo(workspace.DestinationMail) })
}

// Run blocks until the desktop event loop exits.
func Run() error {
	// Before MyGo starts, so its updater diagnostics are redacted too.
	installDiagnosticLog(os.LookupEnv)

	previewCfg, err := parsePreviewConfig(os.LookupEnv)
	if err != nil {
		return err
	}

	if !previewCfg.Enabled && !mygo.App.RequestSingleInstanceLock() {
		return nil
	}

	var (
		winMu   sync.Mutex
		mainWin *mygo.Window
	)
	getWin := func() *mygo.Window {
		winMu.Lock()
		defer winMu.Unlock()
		return mainWin
	}
	maximized := newMaximizeState()
	buttons := newWindowButtonsState()
	var (
		ws              *workspace.Workspace
		cleanup         func()
		notifier        *desktopNotifier
		attachmentFiles *desktopAttachmentFiles
		updates         *desktopUpdates
	)
	popouts := newDesktopPopoutHost(
		getWin,
		func() { ws.Settings().State().Install() },
		func() bool { return ws.Settings().State().Settings().TranslucentNav },
		mygo.Theme,
		!previewCfg.HasWindowSize,
	)
	onVibrancyChange := func(enabled bool) {
		if win := getWin(); win != nil {
			win.SetVibrancy(vibrancyFor(enabled))
		}
		popouts.setVibrancy(enabled)
	}

	htmlRenderer := newDesktopHTMLRenderer(getWin)

	if previewCfg.Enabled {
		ws = buildPreviewWorkspace(previewCfg, onVibrancyChange, htmlRenderer, windowControls(getWin, maximized, buttons), popouts)
	} else {
		notifier = newDesktopNotifier(func() { openMail(getWin(), ws) })
		attachmentFiles = newDesktopAttachmentFiles(getWin)
		updates = &desktopUpdates{main: getWin}
		ws, cleanup, err = buildProductionWorkspace(productionOptions{
			LookupEnv:        os.LookupEnv,
			OnVibrancyChange: onVibrancyChange,
			HTMLRenderer:     htmlRenderer,
			Notifier:         notifier,
			AttachmentFiles:  attachmentFiles,
			Updates:          updates,
			WindowControls:   windowControls(getWin, maximized, buttons),
			PopoutHost:       popouts,
		})
		if err != nil {
			return err
		}
	}

	if updates != nil {
		mygo.App.OnBeforeQuit(updates.beforeQuit)
	}

	// A quit closes the pop-out windows whatever they hold, so none vetoes it.
	mygo.App.OnBeforeQuit(func(_ *mygo.QuitEvent) { popouts.setQuitting(true) })
	mygo.App.OnQuitCanceled(func() { popouts.setQuitting(false) })
	mygo.App.OnWillQuit(func(_ *mygo.QuitEvent) {
		popouts.quit()
		ws.Close()
		popouts.closeAll()
		if notifier != nil {
			notifier.close()
		}
		if attachmentFiles != nil {
			attachmentFiles.close()
		}
		htmlRenderer.Close()
		if cleanup != nil {
			cleanup()
		}
	})
	mygo.App.OnSecondInstance(func(_ []string, _ string) {
		if win := getWin(); win != nil {
			win.Focus()
		}
	})

	width, height, stateKey := windowDimensions(previewCfg)
	initialTranslucent := ws.Settings().State().Settings().TranslucentNav

	mygo.App.WhenReady(func() {
		if notifier != nil {
			notifier.markReady()
			ws.Settings().State().SetNotificationsSupported(notifier.Supported())
		}
		if attachmentFiles != nil {
			attachmentFiles.markReady()
		}
		win := openFollowingDesktop(buttons, mygo.Theme, func() *mygo.Window {
			return mygo.NewWindow(mainWindowOptions(width, height, stateKey, initialTranslucent, ui.View(ws.Build)))
		})
		maximized.follow(win)
		guardMainWindowClose(win, ws)
		popouts.closeWithMain(win)
		winMu.Lock()
		mainWin = win
		winMu.Unlock()
	})

	return mygo.App.Run()
}
