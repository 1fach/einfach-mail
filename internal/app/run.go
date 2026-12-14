package app

import (
	"os"
	"sync"

	"github.com/egoist/mygo"
	"github.com/egoist/mygo/ui"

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
	onVibrancyChange := func(enabled bool) {
		if win := getWin(); win != nil {
			win.SetVibrancy(vibrancyFor(enabled))
		}
	}

	htmlRenderer := newDesktopHTMLRenderer(getWin)

	var (
		ws              *workspace.Workspace
		cleanup         func()
		notifier        *desktopNotifier
		attachmentFiles *desktopAttachmentFiles
	)
	if previewCfg.Enabled {
		ws = buildPreviewWorkspace(previewCfg, onVibrancyChange, htmlRenderer)
	} else {
		notifier = newDesktopNotifier(func() { openMail(getWin(), ws) })
		attachmentFiles = newDesktopAttachmentFiles(getWin)
		ws, cleanup, err = buildProductionWorkspace(productionOptions{
			LookupEnv:        os.LookupEnv,
			OnVibrancyChange: onVibrancyChange,
			HTMLRenderer:     htmlRenderer,
			Notifier:         notifier,
			AttachmentFiles:  attachmentFiles,
		})
		if err != nil {
			return err
		}
	}

	mygo.App.OnWillQuit(func(_ *mygo.QuitEvent) {
		ws.Close()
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
		win := mygo.NewWindow(mygo.WindowOptions{
			Title:     "Einfach Mail",
			Width:     width,
			Height:    height,
			MinWidth:  minWindowWidth,
			MinHeight: minWindowHeight,
			StateKey:  stateKey,
			Vibrancy:  vibrancyFor(initialTranslucent),
			Content:   ui.View(ws.Build),
		})
		winMu.Lock()
		mainWin = win
		winMu.Unlock()
	})

	return mygo.App.Run()
}
