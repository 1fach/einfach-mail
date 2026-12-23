package account

import (
	"github.com/egoist/mygo/ui"

	appaccount "einfach-mail/internal/application/account"
)

// Follow makes the binding that calls it run again at each change of the view's
// state, so that a host can read the view's accessors in its own bindings.
func (v *View) Follow() { v.rev.Follow() }

// commit is where the view's state changes, for handlers and posted results
// alike: it applies change, brings the controls in line with the new state and
// tells the bindings. Call it on the main thread, outside any view body.
func (v *View) commit(change func()) {
	change()
	var destination *appaccount.ExchangeEwsDiscoveryConfirmation
	var endpoint string
	if f := v.ewsForm; f != nil {
		f.syncInputs()
		switch f.DiscoveryStatus {
		case DiscoveryConfirmation:
			destination = f.Confirmation
		case DiscoveryConfirmEndpoint:
			endpoint = f.PendingEndpoint
		}
	}
	v.destinationPrompt.Set(destination)
	v.endpointPrompt.Set(endpoint)
	v.rev.Bump()
}

// live makes read a function for a binding, which follows the view.
func live[T any](v *View, read func() T) func() T {
	return func() T {
		v.rev.Follow()
		return read()
	}
}

// postUI commits a background result on the main thread. It is safe from any
// goroutine. Without a PostUI hook the result waits in the view until a window
// shows it, so one that arrives before the first build, or that a closing
// window never ran, is not lost.
func (v *View) postUI(change func()) {
	result := func() { v.commit(change) }
	if v.hooks.PostUI != nil {
		v.hooks.PostUI(result)
		return
	}
	v.mu.Lock()
	v.results = append(v.results, result)
	window := v.window
	v.mu.Unlock()
	if window != nil {
		window.Post(v.runResults)
	}
}

// runResults runs what waits, in arrival order, each result once.
func (v *View) runResults() {
	v.mu.Lock()
	results := v.results
	v.results = nil
	v.mu.Unlock()
	for _, result := range results {
		result()
	}
}

// attach makes the window now building the view the one that results are
// posted to.
func (v *View) attach() {
	window := ui.Current()
	v.mu.Lock()
	v.window = window
	waiting := len(v.results) > 0
	v.mu.Unlock()
	if waiting {
		window.Post(v.runResults)
	}
}
