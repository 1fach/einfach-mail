package components

import (
	"github.com/egoist/mygo/ui"

	s "github.com/egoist/mygo/style"

	"einfach-mail/internal/ui/theme"
)

const (
	underlineBarHeight float32 = 3
	underlineTabGap    float32 = 20
	underlineDotSize   float32 = 6
)

type UnderlineTab struct {
	Label string
	// HasUnread shows a dot. Say what is unread in Description.
	HasUnread bool
	// Without a Description an unread tab says "Has unread items", so the dot
	// is never silent.
	Description string
	Disabled    bool
}

// UnderlineTabsSpec describes a list filter. To switch how the same content is
// drawn, use [PillSegmented].
type UnderlineTabsSpec struct {
	ID    string
	Label string
	// Selected is written by the control, so keep it in app state.
	Selected *ui.Signal[int]
	Tabs     func() []UnderlineTab
}

// UnderlineTabs returns the list, so its OnChange reports the user's choice.
// Arrows, Home and End move the choice, and the tabs are one tab stop.
func UnderlineTabs(spec UnderlineTabsSpec) ui.Element {
	chosen := orFirst(spec.Selected)
	parts := ui.TabsBase(chosen)
	return parts.List.Key(spec.ID).
		Label(spec.Label).
		Style(s.Align(s.End), s.Gap(underlineTabGap)).
		Children(func() {
			eachPlace(spec.Tabs, func(i int, tab func() UnderlineTab) {
				underlineTab(parts.Tab(), tab, func() bool { return chosen.Get() == i })
			})
		})
}

func (t UnderlineTab) description() string {
	if t.Description == "" && t.HasUnread {
		return "Has unread items"
	}
	return t.Description
}

func underlineTab(el ui.Element, tab func() UnderlineTab, selected func() bool) {
	p := theme.Of()
	disabled := func() bool { return tab().Disabled }
	chosen := s.Of(s.TextColor(p.Text), s.FontWeight(s.Semibold))
	el.
		Label(func() string { return tab().Label }).
		Description(func() string { return tab().description() }).
		Disabled(disabled).
		Style(
			s.Height(theme.Length(theme.ControlHeight)), s.Padding(0, theme.SpaceXXS),
			s.TextColor(p.TextMuted), s.Hover(s.TextColor(p.Text)),
			s.When(selected, chosen),
			s.When(disabled, steady(s.TextColor(p.TextDisabled))),
		).
		Children(func() {
			ui.Column().
				Style(
					s.Width(s.Fill), s.Height(s.Fill), s.Align(s.Stretch), s.Justify(s.SpaceBetween),
					s.PaddingTop(theme.SpaceS-theme.SpaceXXS),
				).
				Children(func() {
					underlineLabel(tab)
					ui.Box().Style(
						s.Height(underlineBarHeight), s.Radius(theme.RadiusPill),
						s.When(selected, s.Background(p.Primary)),
					)
				})
		})
}

func underlineLabel(tab func() UnderlineTab) {
	ui.Row().
		Style(s.Align(s.Center), s.Justify(s.Center), s.Gap(theme.SpaceXS+theme.SpaceXXS)).
		Children(func() {
			ui.Text(func() string { return tab().Label }).Style(s.SingleLine(true), s.FontSize(theme.Body))
			ui.Show(func() bool { return tab().HasUnread }, func() {
				ui.Box().PassThrough(true).Style(
					s.Width(underlineDotSize), s.Height(underlineDotSize),
					s.Radius(theme.RadiusPill), s.Background(theme.Of().Primary),
				)
			})
		})
}
