package components

import (
	"github.com/egoist/mygo/ui"

	s "github.com/egoist/mygo/style"

	"einfach-mail/internal/ui/theme"
)

// pageColumnWidth is the page column: 40 rem of content plus 2 rem of page
// padding on each side.
const pageColumnWidth float32 = 704

// PageSpec describes a titled, scrolling, settings-style page.
type PageSpec struct {
	// ID keys the scroll viewport.
	ID string
	// Title is the page heading.
	Title string
	// Description is an optional line under the title that says what the
	// page is for.
	Description func() string
}

// Page builds a top-aligned page: a scrolling viewport around one centered
// column that holds the title, the optional description and body.
func Page(spec PageSpec, body func()) ui.Element {
	return ui.ScrollView().Key(spec.ID).Style(s.Width(s.Fill), s.Height(s.Fill)).Children(func() {
		ui.Column().
			Style(
				s.Width(s.Fill), s.MaxWidth(pageColumnWidth), s.Margin(0, s.AutoMargin),
				s.Padding(theme.SpaceXXL), s.Gap(theme.SpaceL),
			).
			Children(func() {
				ui.Column().Style(s.Gap(theme.SpaceXS)).Children(func() {
					ui.Text(spec.Title).
						Role(ui.RoleHeading).
						Level(1).
						Style(s.FontSize(theme.Title), s.FontWeight(s.Bold))
					optionalText(spec.Description, s.TextColor(theme.Of().TextMuted))
				})
				if body != nil {
					body()
				}
			})
	})
}
