package components

import (
	"github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"einfach-mail/internal/ui/theme"
)

// pageColumnWidth is the page column: 40 rem of content plus 2 rem of page
// padding on each side.
const pageColumnWidth float32 = 704

// PageSpec describes a titled, scrolling, settings-style page.
type PageSpec struct {
	// ID keys the scroll viewport, so each page keeps its own scroll offset.
	ID string
	// Title is the page heading.
	Title string
	// Description is an optional line under the title that says what the
	// page is for.
	Description string
}

// Page builds a top-aligned page: a scrolling viewport around one centered
// column that holds the title, the optional description and body.
func Page(s PageSpec, body func()) ui.Element {
	p := theme.Of()
	return ui.ScrollView().Key(s.ID).Style(style.Width(style.Fill), style.Height(style.Fill)).Children(func() {
		ui.Column().
			Style(style.Width(style.Percent(100)), style.MaxWidth(pageColumnWidth), style.Margin(0, style.AutoMargin), style.Padding(theme.SpaceXXL), style.Gap(theme.SpaceL)).
			Children(func() {
				ui.Column().Style(style.Gap(theme.SpaceXS)).Children(func() {
					ui.Text(s.Title).
						Style(style.FontSize(theme.Title()), style.FontWeight(style.Bold)).
						Role(ui.RoleHeading).
						Level(1)
					if s.Description != "" {
						// TODO(mygo 1.0): .TextColor(p.TextMuted) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.TextColor(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
						ui.Text(s.Description).Style(style.TextColor(p.TextMuted))
					}
				})
				if body != nil {
					body()
				}
			})
	})
}
