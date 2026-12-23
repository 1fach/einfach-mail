package components

import (
	"github.com/egoist/mygo/ui"

	s "github.com/egoist/mygo/style"
)

// Fixed returns a function that always gives v, for a spec field that takes a
// function but does not change where it is used.
func Fixed[T any](v T) func() T { return func() T { return v } }

// get returns what f gives now, or the zero value for a nil f, the field of a
// spec its caller left out.
func get[T any](f func() T) T {
	if f == nil {
		var zero T
		return zero
	}
	return f()
}

// orZero returns f, or a function giving the zero value for a nil f.
func orZero[T any](f func() T) func() T {
	return func() T { return get(f) }
}

// eachItem builds one row for each item, known by its id. A row stays while its
// item changes, and reads the item as it is now from the function it is given.
func eachItem[T any](items func() []T, id func(T) string, row func(item func() T)) {
	ui.ForStore(orZero(items), id, func(item *ui.Store[T]) { row(item.Get) })
}

// eachPlace builds one row for each place in a list of choices, which are known
// by their index. Its row reads the item now at that place.
func eachPlace[T any](items func() []T, row func(i int, item func() T)) {
	places := func() []int {
		all := make([]int, len(get(items)))
		for i := range all {
			all[i] = i
		}
		return all
	}
	ui.For(places, func(i int) int { return i }, func(i int) {
		row(i, func() T {
			if all := get(items); i < len(all) {
				return all[i]
			}
			var gone T
			return gone
		})
	})
}

// firstID returns a memo of the id of the first item, "" for none.
func firstID[T any](items func() []T, id func(T) string) *ui.Memo[string] {
	return ui.NewMemo(func() string {
		if all := get(items); len(all) > 0 {
			return id(all[0])
		}
		return ""
	})
}

// steady is attrs at rest, under the pointer and while pressed: a look, such as
// that of the selected item, that hover does not change.
func steady(attrs ...s.Attr) s.Attr {
	look := s.Of(attrs...)
	return s.Of(look, s.Hover(look), s.Pressed(look))
}

// follow is ui.Watch of a function of a spec, which need not read any signal.
func follow[T comparable](compute func() T, apply func(T)) {
	ui.Watch(ui.NewMemo(compute).Get, func(v, _ T) { apply(v) })
}

// currentPage tells assistive technology that e is the current page while
// current holds.
func currentPage(e ui.Element, current func() bool) {
	follow(current, func(on bool) {
		if on {
			e.Current(ui.CurrentPage)
		} else {
			e.Current(ui.CurrentNone)
		}
	})
}

// tooltipText adds a shortcut to a tooltip: "Reply (Ctrl+R)".
func tooltipText(text string, shortcut Shortcut) string {
	if keys := shortcut.Text(); keys != "" {
		return text + " (" + keys + ")"
	}
	return text
}
