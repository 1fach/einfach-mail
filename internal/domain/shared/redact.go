package shared

import "fmt"

const Redacted = "<redacted>"

// WriteFormatted writes text for every fmt verb and flag.
//
// Types that hold private values implement fmt.Formatter with it, so that no
// verb prints their unexported fields.
func WriteFormatted(state fmt.State, text string) {
	fmt.Fprint(state, text)
}
