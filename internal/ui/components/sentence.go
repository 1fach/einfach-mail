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
// the one sentence the runs make.
func Sentence(runs ...Run) ui.Element {
	var whole strings.Builder
	for _, r := range runs {
		whole.WriteString(r.Text)
	}
	return ui.RichText(func() {
		for _, r := range runs {
			run := ui.Text(r.Text)
			if r.Strong {
				run.Style(s.FontWeight(s.Semibold))
			}
		}
	}).Label(whole.String())
}
