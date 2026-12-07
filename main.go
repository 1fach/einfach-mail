package main

import (
	"log"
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

func main() {
	previewCfg, err := parsePreviewConfig(os.LookupEnv)
	if err != nil {
		log.Fatal(err)
	}

	if !previewCfg.Enabled && !mygo.App.RequestSingleInstanceLock() {
		return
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
		ws       *workspace.Workspace
		cleanup  func()
		notifier *desktopNotifier
	)
	if previewCfg.Enabled {
		ws = buildPreviewWorkspace(previewCfg, onVibrancyChange, htmlRenderer)
	} else {
		notifier = newDesktopNotifier(func() { openMail(getWin(), ws) })
		ws, cleanup, err = buildProductionWorkspace(productionOptions{
			LookupEnv:        os.LookupEnv,
			OnVibrancyChange: onVibrancyChange,
			HTMLRenderer:     htmlRenderer,
			Notifier:         notifier,
		})
		if err != nil {
			log.Fatal(err)
		}
	}

	mygo.App.OnWillQuit(func(_ *mygo.QuitEvent) {
		ws.Close()
		if notifier != nil {
			notifier.close()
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

	if err := mygo.App.Run(); err != nil {
		log.Fatal(err)
	}
}
