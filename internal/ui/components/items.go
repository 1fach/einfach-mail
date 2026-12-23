package components

import (
	"github.com/egoist/mygo/ui"

	s "github.com/egoist/mygo/style"
)

func Fixed[T any](v T) func() T { return func() T { return v } }

func get[T any](f func() T) T {
	if f == nil {
		var zero T
		return zero
	}
	return f()
}

func orZero[T any](f func() T) func() T {
	return func() T { return get(f) }
}

// eachItem keeps a row while its item changes. The row reads the current item
// from the function it is given.
func eachItem[T any](items func() []T, id func(T) string, row func(item func() T)) {
	ui.ForStore(orZero(items), id, func(item *ui.Store[T]) { row(item.Get) })
}

// eachPlace keys rows by index, for lists of choices.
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

func firstID[T any](items func() []T, id func(T) string) *ui.Memo[string] {
	return ui.NewMemo(func() string {
		if all := get(items); len(all) > 0 {
			return id(all[0])
		}
		return ""
	})
}

// steady keeps a look unchanged under hover and press, such as that of the
// selected item.
func steady(attrs ...s.Attr) s.Attr {
	look := s.Of(attrs...)
	return s.Of(look, s.Hover(look), s.Pressed(look))
}

// follow is ui.Watch of a function of a spec, which need not read any signal.
func follow[T comparable](compute func() T, apply func(T)) {
	ui.Watch(ui.NewMemo(compute).Get, func(v, _ T) { apply(v) })
}

func currentPage(e ui.Element, current func() bool) {
	follow(current, func(on bool) {
		if on {
			e.Current(ui.CurrentPage)
		} else {
			e.Current(ui.CurrentNone)
		}
	})
}

func tooltipText(text string, shortcut Shortcut) string {
	if keys := shortcut.Text(); keys != "" {
		return text + " (" + keys + ")"
	}
	return text
}
