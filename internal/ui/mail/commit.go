package mail

import (
	"slices"

	"github.com/egoist/mygo/ui"
)

// Follow lets a host read the view's accessors in its own bindings.
func (v *View) Follow() { v.rev.Follow() }

// commit is the one place the view's state changes, for handlers and posted
// results alike. A commit inside another is part of it. Call it on the main
// thread, outside any view body.
func (v *View) commit(change func()) {
	v.apply(change)
	if v.committing > 0 {
		return
	}
	v.announceFeedback()
	v.syncControls()
	v.trackRecovery()
	v.rev.Bump()
}

func (v *View) apply(change func()) {
	v.committing++
	defer func() { v.committing-- }()
	change()
}

// syncControls writes the state into the signals the controls edit. A user's
// edit commits at once, so the state is never behind a control.
func (v *View) syncControls() {
	v.search.input.Set(v.search.text)
	v.folderCreate.input.Set(v.folderCreate.name)
	v.folderRename.input.Set(v.folderRename.name)
	v.inboxTabIndex.Set(int(v.inboxTab))
	v.mainReader.viewer.syncControls()
	if v.popped != nil {
		v.popped.viewer.syncControls()
	}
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

// postUI commits a background result on the main thread and is safe from any
// goroutine. Without a PostUI hook the result waits until a window shows the
// view, so one that arrives while none does, or that a closing window never
// ran, is not lost. A result after Close is dropped.
func (v *View) postUI(change func()) {
	result := func() {
		if v.isClosed() {
			return
		}
		v.commit(func() {
			change()
			v.startDueSync()
		})
		v.publishUnread()
	}
	if v.opts.PostUI != nil {
		v.opts.PostUI(result)
		return
	}
	v.mu.Lock()
	defer v.mu.Unlock()
	if v.closed {
		return
	}
	v.results = append(v.results, result)
	v.postWaiting()
}

// postWaiting posts to every window, and the first to run takes all the
// results, so a window that is closing or not drawing holds none back. The
// caller holds v.mu.
func (v *View) postWaiting() {
	if len(v.results) == 0 {
		return
	}
	for _, window := range v.windows {
		window.context.Post(v.runResults)
	}
}

// runResults runs each waiting result once, in arrival order.
func (v *View) runResults() {
	v.mu.Lock()
	results := v.results
	v.results = nil
	v.mu.Unlock()
	for _, result := range results {
		result()
	}
}

// attachedWindow is one mount of the view's content. A window that shows two
// parts of the view is attached twice.
type attachedWindow struct{ context *ui.Context }

// attach makes the window now building one that results are posted to, for as
// long as that part shows.
func (v *View) attach() {
	mounted := &attachedWindow{context: ui.Current()}
	v.mu.Lock()
	defer v.mu.Unlock()
	v.windows = append(v.windows, mounted)
	v.postWaiting()
	ui.OnCleanup(func() {
		v.mu.Lock()
		defer v.mu.Unlock()
		v.windows = slices.DeleteFunc(v.windows, func(w *attachedWindow) bool { return w == mounted })
	})
}
