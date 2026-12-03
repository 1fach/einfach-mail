package shared

import "fmt"

// Redacted is the placeholder printed instead of a private value.
const Redacted = "<redacted>"

// WriteFormatted writes text for every fmt verb and flag.
//
// Types that hold account identifiers, addresses, subjects, bodies, or other
// private values implement fmt.Formatter with this helper. fmt then never
// prints their unexported fields, whatever verb a caller uses (%v, %+v, %#v,
// %s, %q, %x, %d, ...).
func WriteFormatted(state fmt.State, text string) {
	fmt.Fprint(state, text)
}
