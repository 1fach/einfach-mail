package shared

import "fmt"

// Option holds a value that may be absent.
//
// It keeps "absent" distinct from a present zero value such as an empty
// string, which provider data and persisted markers rely on. The zero Option
// is absent.
type Option[T any] struct {
	value T
	ok    bool
}

// Some returns a present value.
func Some[T any](value T) Option[T] {
	return Option[T]{value: value, ok: true}
}

// None returns an absent value.
func None[T any]() Option[T] {
	return Option[T]{}
}

// Get returns the value and whether it is present.
func (o Option[T]) Get() (T, bool) {
	return o.value, o.ok
}

// IsSome reports whether the value is present.
func (o Option[T]) IsSome() bool {
	return o.ok
}

// Format prints "None", or "Some(...)" with the value formatted by the same verb.
//
// A private value keeps its own redaction because it is formatted through its
// own fmt.Formatter.
func (o Option[T]) Format(state fmt.State, verb rune) {
	if !o.ok {
		WriteFormatted(state, "None")
		return
	}
	fmt.Fprintf(state, "Some("+fmt.FormatString(state, verb)+")", o.value)
}
