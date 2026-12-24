package components

import (
	"github.com/egoist/mygo/ui"

	s "github.com/egoist/mygo/style"

	"einfach-mail/internal/ui/theme"
)

// pageColumnWidth is 40 rem of content plus 2 rem of padding on each side.
const pageColumnWidth float32 = 704

type PageSpec struct {
	ID          string
	Title       string
	Description func() string
}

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
						Style(s.FontSize(theme.Title), s.FontWeight(s.Semibold))
					optionalText(spec.Description, s.TextColor(theme.Of().TextMuted))
				})
				if body != nil {
					body()
				}
			})
	})
}
