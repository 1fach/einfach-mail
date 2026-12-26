package app

import (
	"slices"
	"sync"
	"sync/atomic"

	"github.com/egoist/mygo"

	appshared "einfach-mail/internal/application/shared"
	appupdates "einfach-mail/internal/application/updates"
	domainupdates "einfach-mail/internal/domain/updates"
	uimail "einfach-mail/internal/ui/mail"
)

type desktopRestartReservation struct {
	writes   *appshared.Reservation
	drafts   []uimail.ComposerEdit
	released atomic.Bool
}

func (r *desktopRestartReservation) Release() {
	r.writes.Release()
	r.released.Store(true)
}

func (d *desktopUpdates) ReserveRestart(discardDraft bool) (appupdates.RestartReservation, domainupdates.RestartBlocker) {
	writes, err := d.sessions.ReserveRestart()
	if err != nil {
		return nil, domainupdates.RestartBlockedByActiveWrite
	}
	drafts := d.workspace.UnsavedComposerEdits()
	if len(drafts) != 0 && (!discardDraft || !slices.EqualFunc(drafts, d.draftPrompt, uimail.ComposerEdit.Equal)) {
		d.draftPrompt = drafts
		writes.Release()
		return nil, domainupdates.RestartNeedsDraftConfirmation
	}
	d.draftPrompt = nil
	d.restart = &desktopRestartReservation{writes: writes, drafts: drafts}
	return d.restart, domainupdates.RestartAllowed
}

// Relaunch queues a quit. A different window can receive input between the
// request and OnBeforeQuit, so check again while all composers still exist.
func (d *desktopUpdates) beforeQuit(event *mygo.QuitEvent) {
	restart := d.restart
	if event.SessionEnding || restart == nil || restart.released.Load() {
		return
	}
	drafts := d.workspace.UnsavedComposerEdits()
	if len(drafts) == 0 || slices.EqualFunc(drafts, restart.drafts, uimail.ComposerEdit.Equal) {
		return
	}
	event.PreventDefault()
	d.draftPrompt = drafts
	if d.controller != nil {
		d.controller.PromptRestartAgain()
	}
}

// The relaunch probe can run inside a nested event loop. Observe the start of
// quit before later handlers have a chance to enter one.
type earlyQuitObserver struct {
	mu       sync.Mutex
	listener func(*mygo.QuitEvent)
}

func observeQuitEarly() *earlyQuitObserver {
	observer := &earlyQuitObserver{}
	mygo.App.OnBeforeQuit(observer.onBeforeQuit)
	return observer
}

func (o *earlyQuitObserver) onBeforeQuit(event *mygo.QuitEvent) {
	o.mu.Lock()
	listener := o.listener
	o.mu.Unlock()
	if listener != nil {
		listener(event)
	}
}

func (o *earlyQuitObserver) listen(fn func(*mygo.QuitEvent)) (off func()) {
	o.mu.Lock()
	o.listener = fn
	o.mu.Unlock()
	return func() {
		o.mu.Lock()
		o.listener = nil
		o.mu.Unlock()
	}
}
