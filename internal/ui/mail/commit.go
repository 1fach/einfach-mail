package mail

import (
	"slices"

	"github.com/egoist/mygo/ui"
)

// Follow makes the binding that calls it run again at each change of the view's
// state, so that a host can read the view's accessors in its own bindings.
func (v *View) Follow() { v.rev.Follow() }

// commit is where the view's state changes, for handlers and posted results
// alike: it applies change, settles what follows from it, brings the controls in
// line with the new state and tells the bindings of every window. A commit
// inside another is part of it. Call it on the main thread, outside any view
// body.
func (v *View) commit(change func()) {
	v.apply(change)
	if v.committing > 0 {
		return
	}
	v.announceFeedback()
	if v.dialogSurface != nil && !v.dialogsOpen() {
		v.dialogSurface = nil
	}
	v.syncControls()
	v.rev.Bump()
}

func (v *View) apply(change func()) {
	v.committing++
	defer func() { v.committing-- }()
	change()
}

// syncControls writes the state into the signals the controls edit. An edit of
// the user commits at once, so the state is never behind a control.
func (v *View) syncControls() {
	v.search.input.Set(v.search.text)
	v.folderCreate.input.Set(v.folderCreate.name)
	v.folderRename.input.Set(v.folderRename.name)
	v.inboxTabIndex.Set(int(v.inboxTab))
}

// live makes read a function for a binding, which follows the view and reads
// the surface that is building now.
func live[T any](v *View, read func() T) func() T {
	pr := v.surface
	return func() T {
		v.rev.Follow()
		var value T
		v.at(pr, func() { value = read() })
		return value
	}
}

// derive is live for a value that changes less often than the state: what reads
// it runs again only when the value differs.
func derive[T comparable](v *View, read func() T) *ui.Memo[T] {
	return ui.NewMemo(live(v, read))
}

// here makes build act on the surface that is building now, for content that is
// built later, as that of ui.Show is.
func (v *View) here(build func()) func() {
	pr := v.surface
	return func() { v.at(pr, build) }
}

// show builds then while cond holds, and otherwise, if given, while it does not.
func (v *View) show(cond func() bool, then func(), otherwise ...func()) {
	for i, build := range otherwise {
		otherwise[i] = v.here(build)
	}
	ui.Show(derive(v, cond), v.here(then), otherwise...)
}

// switchOn builds the content for what key gives, anew when that changes.
func switchOn[K comparable](v *View, key func() K, build func(K)) {
	pr := v.surface
	ui.DynamicOn(derive(v, key).Get, func(k K) { v.at(pr, func() { build(k) }) })
}

// act makes change a handler: it commits change on the surface that is building
// now. A nil change stays nil.
func (v *View) act(change func()) func() {
	if change == nil {
		return nil
	}
	pr := v.surface
	return func() { v.commit(func() { v.runOn(pr, change) }) }
}

// postUI commits a background result on the main thread. It is safe from any
// goroutine. Without a PostUI hook the result waits in the view until a window
// shows it, the main one or a pop-out, so one that arrives while none does, or
// that a closing window never ran, is not lost. A result after Close is dropped.
func (v *View) postUI(change func()) {
	result := func() {
		if v.isClosed() {
			return
		}
		v.commit(change)
		v.publishUnread()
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
	window := v.postingWindow()
	v.mu.Unlock()
	if window != nil {
		window.Post(v.runResults)
	}
}

// postingWindow is the window results are posted to: the one attached last. The
// caller holds v.mu.
func (v *View) postingWindow() *ui.Context {
	if len(v.windows) == 0 {
		return nil
	}
	return v.windows[len(v.windows)-1].context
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

// attachedWindow is one mount of the view's content in a window. A window that
// shows two parts of the view is attached twice.
type attachedWindow struct{ context *ui.Context }

// attach makes the window now building part of the view one that results can be
// posted to, for as long as that part shows.
func (v *View) attach() {
	mounted := &attachedWindow{context: ui.Current()}
	v.mu.Lock()
	v.windows = append(v.windows, mounted)
	v.mu.Unlock()
	v.postWaiting()
	ui.OnCleanup(func() {
		v.mu.Lock()
		v.windows = slices.DeleteFunc(v.windows, func(w *attachedWindow) bool { return w == mounted })
		v.mu.Unlock()
		// The window that goes may never run what was posted to it.
		v.postWaiting()
	})
}

// postWaiting posts the results that wait, if any, to a window that shows.
func (v *View) postWaiting() {
	v.mu.Lock()
	waiting := len(v.results) > 0
	window := v.postingWindow()
	v.mu.Unlock()
	if waiting && window != nil {
		window.Post(v.runResults)
	}
}
