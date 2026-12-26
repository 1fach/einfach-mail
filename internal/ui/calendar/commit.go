package calendar

import "github.com/egoist/mygo/ui"

// Follow reruns the calling binding at each change of the view's state, so a
// host can read the view's accessors.
func (v *View) Follow() { v.rev.Follow() }

// commit is the only place view state changes, for handlers and posted results
// alike. A nested commit ends with the outer one. Call it on the main thread,
// outside any view body.
func (v *View) commit(change func()) {
	v.committing++
	change()
	v.committing--
	if v.committing > 0 {
		return
	}
	v.announceFeedback()
	v.syncControls()
	v.rev.Bump()
	if v.regionHeld && !v.periodHeld() {
		region := v.heldRegion
		v.regionHeld = false
		v.commit(func() { v.followRegion(region) })
	}
}

// syncControls leaves a signal that already agrees alone, so typing is never
// disturbed.
func (v *View) syncControls() {
	v.periodChoice.Set(int(v.period.Kind()))
	v.syncCalendarBoxes()
	v.syncComposer()
	v.syncResponder()
}

func live[T any](v *View, read func() T) func() T {
	return func() T {
		v.rev.Follow()
		return read()
	}
}

// postUI commits a background result on the main thread and is safe from any
// goroutine. Without the PostUI option the result waits until a window shows
// the view, so one that arrives before the first build is not lost.
func (v *View) postUI(change func()) {
	result := func() { v.commit(change) }
	if v.postUIFn != nil {
		v.postUIFn(result)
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
