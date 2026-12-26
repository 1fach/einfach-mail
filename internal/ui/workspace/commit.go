package workspace

import "github.com/egoist/mygo/ui"

// commit is the only place workspace state changes, for handlers and posted
// results alike. Bindings run once the handler or the posted function returns.
// Call it on the main thread, outside any view body.
func (w *Workspace) commit(change func()) {
	change()
	w.windowCloseOpen.Set(w.windowClosePrompt)
	w.rev.Bump()
}

// follow reruns the calling binding at each change of the workspace, the
// account, the mounted pane or the ones kept hidden.
func (w *Workspace) follow() {
	w.rev.Follow()
	w.accountView.Follow()
	if w.activePane != nil {
		w.activePane.Follow()
	}
	w.eachKept(func(_ Destination, kept *keptPane) { kept.pane.Follow() })
}

func live[T any](w *Workspace, read func() T) func() T {
	return func() T {
		w.follow()
		return read()
	}
}

// derive is live for a value that changes less often than the state: what reads
// it runs again only when the value differs.
func derive[T comparable](w *Workspace, read func() T) *ui.Memo[T] {
	return ui.NewMemo(live(w, read))
}

type result struct {
	run func()
	// discard releases what the result holds when it never runs, because the
	// workspace closed first. It is optional.
	discard func()
}

// postUI runs fn on the main thread, outside any view body. It is safe from any
// goroutine. Without the PostUI option fn waits in the workspace until a window
// shows it, and it is dropped once the workspace is closed.
func (w *Workspace) postUI(fn func()) { w.post(result{run: fn}) }

func (w *Workspace) post(r result) {
	if w.postUIFn != nil {
		w.postUIFn(r.run)
		return
	}
	w.mu.Lock()
	closed, window := w.closed, w.window
	if !closed {
		w.results = append(w.results, r)
	}
	w.mu.Unlock()
	switch {
	case closed && r.discard != nil:
		r.discard()
	case !closed && window != nil:
		window.Post(w.runResults)
	}
}

func (w *Workspace) runResults() {
	for _, r := range w.takeResults() {
		r.run()
	}
}

func (w *Workspace) takeResults() []result {
	w.mu.Lock()
	defer w.mu.Unlock()
	results := w.results
	w.results = nil
	return results
}

func (w *Workspace) discardResults() {
	w.mu.Lock()
	w.closed = true
	w.mu.Unlock()
	for _, r := range w.takeResults() {
		if r.discard != nil {
			r.discard()
		}
	}
}

func (w *Workspace) isClosed() bool {
	w.mu.Lock()
	defer w.mu.Unlock()
	return w.closed
}

func (w *Workspace) attach() {
	window := ui.Current()
	w.mu.Lock()
	w.window = window
	waiting := len(w.results) > 0
	w.mu.Unlock()
	if waiting {
		window.Post(w.runResults)
	}
}
