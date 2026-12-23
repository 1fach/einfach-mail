package contacts

import (
	"github.com/egoist/mygo/ui"
)

// Follow reruns the calling binding at each change of the view's state, so a
// host can read the view's accessors.
func (v *View) Follow() { v.rev.Follow() }

// commit is the only place view state changes, for handlers and posted results
// alike. Call it on the main thread, outside any view body.
func (v *View) commit(change func()) {
	change()
	v.search.Set(v.query)
	v.rev.Bump()
}

// live makes read a function for a binding, which follows the view.
func live[T any](v *View, read func() T) func() T {
	return func() T {
		v.rev.Follow()
		return read()
	}
}

// derive is live for a value that changes less often than the state: what reads
// it runs again only when the value differs.
func derive[T comparable](v *View, read func() T) *ui.Memo[T] {
	return ui.NewMemo(live(v, read))
}

func (v *View) show(cond func() bool, then func(), otherwise ...func()) {
	ui.Show(derive(v, cond), then, otherwise...)
}

// switchOn builds the content anew each time key changes.
func switchOn[K comparable](v *View, key func() K, build func(K)) {
	ui.DynamicOn(derive(v, key).Get, build)
}

// act returns a handler that commits change. A nil change stays nil.
func (v *View) act(change func()) func() {
	if change == nil {
		return nil
	}
	return func() { v.commit(change) }
}

// leaving is act for an action of the navigation. The drawer that may hold the
// navigation closes first, so it does not cover the list the action changes.
func (v *View) leaving(change func()) func() {
	return func() {
		if v.opts.CloseDrawer != nil {
			v.opts.CloseDrawer()
		}
		v.commit(change)
	}
}

// postUI commits a background result on the main thread and is safe from any
// goroutine. Without a PostUI hook the result waits until a window shows the
// view, so one that arrives before the first build is not lost. A result after
// Close is dropped.
func (v *View) postUI(change func()) {
	result := func() {
		if v.isClosed() {
			return
		}
		v.commit(change)
	}
	if v.opts.PostUI != nil {
		v.opts.PostUI(result)
		return
	}
	v.mu.Lock()
	if v.closed {
		v.mu.Unlock()
		return
	}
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

// attach makes the window now building one that results are posted to.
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

func (v *View) isClosed() bool {
	v.mu.Lock()
	defer v.mu.Unlock()
	return v.closed
}
