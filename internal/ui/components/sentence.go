package components

import (
	"strings"

	"github.com/egoist/mygo/ui"

	s "github.com/egoist/mygo/style"
)

// Run is a piece of a [Sentence].
type Run struct {
	Text string
	// Strong sets the piece in semibold, so a name in the sentence stands out.
	Strong bool
}

func Plain(text string) Run  { return Run{Text: text} }
func Strong(text string) Run { return Run{Text: text, Strong: true} }

// Sentence is one wrapped paragraph made of runs. A screen reader reads it as
// the one sentence the runs make. A line breaks between any two characters, so
// a name too long for a line is cut where the line ends and never gets a hyphen
// it does not have.
func Sentence(runs ...Run) ui.Element {
	var whole strings.Builder
	for _, r := range runs {
		whole.WriteString(r.Text)
	}
	return ui.RichText(func() {
		for _, r := range runs {
			if !r.Strong {
				ui.Text(r.Text)
				continue
			}
			// A box of its own, so that a name too long for a line breaks inside
			// the box between characters and the words around it stay whole.
			ui.Box().Children(func() {
				ui.Text(r.Text).Style(s.FontWeight(s.Semibold), s.BreakAll(true))
			})
		}
	}).Label(whole.String())
}
