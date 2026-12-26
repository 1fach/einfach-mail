package app

import (
	"context"
	"errors"

	"github.com/egoist/mygo"
	"github.com/egoist/mygo/ui"

	appaccount "einfach-mail/internal/application/account"
	appupdates "einfach-mail/internal/application/updates"
	domainupdates "einfach-mail/internal/domain/updates"
	persistsettings "einfach-mail/internal/persistence/settings"
	"einfach-mail/internal/ui/components"
	uimail "einfach-mail/internal/ui/mail"
	uiupdates "einfach-mail/internal/ui/updates"
	"einfach-mail/internal/ui/workspace"
)

type desktopUpdates struct {
	controller  *uiupdates.Controller
	workspace   *workspace.Workspace
	sessions    *appaccount.AccountSessionFactory
	main        func() *mygo.Window
	window      *mygo.Window
	restart     *desktopRestartReservation
	draftPrompt []uimail.ComposerEdit
}

func (d *desktopUpdates) connect(ws *workspace.Workspace, sessions *appaccount.AccountSessionFactory) error {
	d.workspace, d.sessions = ws, sessions
	backend := newDesktopUpdaterWith(nativeMyGoUpdater{quit: observeQuitEarly()}, builtWithMyGoUpdates)
	options := appupdates.Options{Backend: backend, RestartGuard: d}
	if backend.Eligibility().CanSelfUpdate() {
		store, err := persistsettings.NewUpdatePreferencesStore()
		if err == nil {
			options.PreferencesStore = store
		} else {
			options.PreferencesStore = unavailableUpdatePreferences{}
		}
	}
	window := uiupdates.WindowActions{Show: d.show, Close: d.close, BusyForRestart: sessions.BusyForRestart}
	controller, err := uiupdates.New(options, window)
	if errors.Is(err, appupdates.ErrPreferencesUnavailable) {
		options.PreferencesStore = unavailableUpdatePreferences{}
		controller, err = uiupdates.New(options, window)
	}
	if err != nil {
		return err
	}
	d.controller = controller
	ws.SetUpdates(controller)
	return nil
}

// Without readable preferences, leave automatic checks off and refuse to
// overwrite a skip or automatic-check choice that could not be read.
type unavailableUpdatePreferences struct{}

func (unavailableUpdatePreferences) Load(context.Context) (domainupdates.Preferences, error) {
	return domainupdates.Preferences{}, nil
}

func (unavailableUpdatePreferences) Save(context.Context, domainupdates.Preferences) error {
	return appupdates.ErrPreferencesUnavailable
}

func (d *desktopUpdates) show() {
	if d.window != nil {
		if d.window.IsMinimized() {
			d.window.Restore()
		}
		d.window.Focus()
		return
	}
	main := d.main()
	if main == nil {
		return
	}
	d.open(main)
}

func (d *desktopUpdates) open(main *mygo.Window) {
	var win *mygo.Window
	maximized, buttons := newMaximizeState(), newWindowButtonsState()
	chrome := updateTitleBar(func() *mygo.Window { return win }, maximized, buttons)
	content := ui.View(func() {
		d.workspace.Settings().State().Install()
		d.controller.BuildWindow(chrome)
	})
	opts := mainWindowOptions(520, 440, "", false, content)
	opts.Title, opts.MinWidth, opts.MinHeight = "Einfach Mail Update", 400, 360
	opts.Parent = main
	win = openFollowingDesktop(buttons, mygo.Theme, func() *mygo.Window { return mygo.NewWindow(opts) })
	maximized.follow(win)
	d.window = win
	win.OnClosed(func() {
		d.window = nil
		d.controller.CancelDownload()
	})
}

func updateTitleBar(win func() *mygo.Window, maximized *maximizeState, buttons *windowButtonsState) components.TitleBarSpec {
	controls := windowControls(win, maximized, buttons)
	return components.TitleBarSpec{
		ID: "update-title-bar", Buttons: controls.Buttons, Maximized: controls.IsMaximized,
		OnMinimize: controls.Minimize, OnMaximize: controls.ToggleMaximize,
		OnRestore: controls.ToggleMaximize, OnClose: controls.Close,
	}
}

func (d *desktopUpdates) close() {
	if d.window != nil {
		d.window.Close()
	}
}
