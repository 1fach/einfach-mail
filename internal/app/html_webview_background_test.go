package app

import "testing"

// The web view paints the pane color behind a message before the document
// loads, so it must match the pane in both appearances.
func TestHTMLOuterBackgroundIsThePaneColor(t *testing.T) {
	for _, tc := range []struct {
		dark bool
		want string
	}{
		{false, "#FFFFFF"},
		{true, "#1F2125"},
	} {
		if got := htmlOuterBackgroundHex(tc.dark); got != tc.want {
			t.Errorf("htmlOuterBackgroundHex(%v) = %s, want %s", tc.dark, got, tc.want)
		}
	}
}
