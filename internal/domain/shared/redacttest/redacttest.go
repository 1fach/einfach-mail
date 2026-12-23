// Package redacttest checks that domain values keep private text out of fmt output.
package redacttest

import (
	"fmt"
	"strings"
	"testing"
)

var verbs = []string{"%v", "%+v", "%#v", "%s", "%q", "%x", "%d"}

func Format(value any) string {
	var builder strings.Builder
	for _, verb := range verbs {
		builder.WriteString(fmt.Sprintf(verb, value))
		builder.WriteByte('\n')
	}
	return builder.String()
}

func AssertHides(t *testing.T, value any, markers ...string) {
	t.Helper()
	output := Format(value)
	for _, marker := range markers {
		if strings.Contains(output, marker) {
			t.Errorf("fmt output of %T included %q:\n%s", value, marker, output)
		}
	}
}
