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

// windowControls wires the title bar's caption buttons to the main window,
// which exists only once the desktop is ready.
func windowControls(getWin func() *mygo.Window) workspace.WindowControls {
	return workspace.WindowControls{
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
		IsMaximized: func() bool {
			win := getWin()
			return win != nil && win.IsMaximized()
		},
		Close: func() {
			if win := getWin(); win != nil {
				win.Close()
			}
		},
	}
}

// mainWindowOptions describes the main window: the workspace draws its own
// title bar and caption buttons, so the window hides the system's.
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

// redrawOnMaximize redraws win when it is maximized, restored or unminimized,
// so the title bar's Maximize and Restore glyph follows the window.
func redrawOnMaximize(win *mygo.Window) {
	win.OnMaximize(win.Invalidate)
	win.OnUnmaximize(win.Invalidate)
	win.OnRestore(win.Invalidate)
}

// openMail brings win forward and shows Mail, for a click on a notification.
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

// Run composes the application, enforces the single-instance lock, and blocks
// until the desktop event loop exits.
func Run() error {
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
	var (
		ws              *workspace.Workspace
		cleanup         func()
		notifier        *desktopNotifier
		attachmentFiles *desktopAttachmentFiles
	)
	// The composer and reader pop-out windows share the main window's
	// appearance, text size and translucent navigation setting.
	popouts := newDesktopPopoutHost(
		getWin,
		func(c *ui.Context) { ws.Settings().State().Apply(c) },
		func() bool { return ws.Settings().State().Settings().TranslucentNav },
	)
	onVibrancyChange := func(enabled bool) {
		if win := getWin(); win != nil {
			win.SetVibrancy(vibrancyFor(enabled))
		}
		popouts.setVibrancy(enabled)
	}

	htmlRenderer := newDesktopHTMLRenderer(getWin)

	if previewCfg.Enabled {
		ws = buildPreviewWorkspace(previewCfg, onVibrancyChange, htmlRenderer, windowControls(getWin), popouts)
	} else {
		notifier = newDesktopNotifier(func() { openMail(getWin(), ws) })
		attachmentFiles = newDesktopAttachmentFiles(getWin)
		ws, cleanup, err = buildProductionWorkspace(productionOptions{
			LookupEnv:        os.LookupEnv,
			OnVibrancyChange: onVibrancyChange,
			HTMLRenderer:     htmlRenderer,
			Notifier:         notifier,
			AttachmentFiles:  attachmentFiles,
			WindowControls:   windowControls(getWin),
			PopoutHost:       popouts,
		})
		if err != nil {
			return err
		}
	}

	// A quit closes the pop-out windows whatever they hold, so none vetoes it.
	mygo.App.OnBeforeQuit(func(_ *mygo.QuitEvent) { popouts.quit() })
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
		win := mygo.NewWindow(mainWindowOptions(width, height, stateKey, initialTranslucent, ui.View(ws.Build)))
		redrawOnMaximize(win)
		popouts.closeWithMain(win)
		winMu.Lock()
		mainWin = win
		winMu.Unlock()
	})

	return mygo.App.Run()
}
