package account

import (
	"github.com/egoist/mygo/ui"

	appaccount "einfach-mail/internal/application/account"
)

// Follow reruns the calling binding at each change of the view's state, so a
// host can read the view's accessors.
func (v *View) Follow() { v.rev.Follow() }

// commit is the only place view state changes, for handlers and posted results
// alike. Call it on the main thread, outside any view body.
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
	if v.removal != (removalPrompt{}) && v.signOutLabel() == "" {
		v.removal = removalPrompt{}
	}
	v.destinationPrompt.Set(destination)
	v.endpointPrompt.Set(endpoint)
	v.removalPrompt.Set(v.removal)
	v.rev.Bump()
}

func live[T any](v *View, read func() T) func() T {
	return func() T {
		v.rev.Follow()
		return read()
	}
}

// postUI commits a background result on the main thread and is safe from any
// goroutine. Without a PostUI hook the result waits until a window shows the
// view, so one that arrives before the first build, or that a closing window
// never ran, is not lost.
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

func (v *View) runResults() {
	v.mu.Lock()
	results := v.results
	v.results = nil
	v.mu.Unlock()
	for _, result := range results {
		result()
	}
}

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
