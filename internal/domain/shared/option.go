package shared

import "fmt"

// Option holds a value that may be absent. The zero Option is absent.
// An absent value differs from a present zero value such as "". Provider data
// and persisted markers rely on that.
type Option[T any] struct {
	value T
	ok    bool
}

func Some[T any](value T) Option[T] {
	return Option[T]{value: value, ok: true}
}

func None[T any]() Option[T] {
	return Option[T]{}
}

func (o Option[T]) Get() (T, bool) {
	return o.value, o.ok
}

func (o Option[T]) IsSome() bool {
	return o.ok
}

// Format passes verb on to the value, so a private value stays redacted by its
// own fmt.Formatter.
func (o Option[T]) Format(state fmt.State, verb rune) {
	if !o.ok {
		WriteFormatted(state, "None")
		return
	}
	fmt.Fprintf(state, "Some("+fmt.FormatString(state, verb)+")", o.value)
}
