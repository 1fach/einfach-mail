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
		ws      *workspace.Workspace
		cleanup func()
	)
	if previewCfg.Enabled {
		ws = buildPreviewWorkspace(previewCfg, onVibrancyChange, htmlRenderer)
	} else {
		ws, cleanup, err = buildProductionWorkspace(productionOptions{
			LookupEnv:        os.LookupEnv,
			OnVibrancyChange: onVibrancyChange,
			HTMLRenderer:     htmlRenderer,
		})
		if err != nil {
			log.Fatal(err)
		}
	}

	mygo.App.OnWillQuit(func(_ *mygo.QuitEvent) {
		ws.Close()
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
