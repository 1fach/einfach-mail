package components

import (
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
func Page(c *ui.Context, s PageSpec, body func()) ui.Element {
	p := theme.Of(c)
	return ui.Scroll(c.Key(s.ID)).Fill().Children(func() {
		ui.Column(c).
			WidthPercent(100).
			MaxWidth(pageColumnWidth).
			Margin(0, ui.Auto).
			Padding(theme.SpaceXXL).
			Gap(theme.SpaceL).
			Children(func() {
				ui.Column(c).Gap(theme.SpaceXS).Children(func() {
					ui.Text(c, s.Title).
						FontSize(theme.FontTitle).
						Bold().
						Role(ui.RoleHeading).
						Level(1)
					if s.Description != "" {
						ui.Text(c, s.Description).TextColor(p.TextMuted)
					}
				})
				if body != nil {
					body()
				}
			})
	})
}
