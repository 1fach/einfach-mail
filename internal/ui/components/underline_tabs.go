package components

import (
	"github.com/egoist/mygo/ui"

	s "github.com/egoist/mygo/style"

	"einfach-mail/internal/ui/theme"
)

const (
	// underlineBarHeight is the thickness of the accent bar under the chosen
	// tab and underlineTabGap the room between two tabs.
	underlineBarHeight float32 = 3
	underlineTabGap    float32 = 20
	// underlineDotSize is the diameter of the unread dot.
	underlineDotSize float32 = 6
)

// UnderlineTab is one tab of an [UnderlineTabsSpec].
type UnderlineTab struct {
	// Label is the tab's text and its accessible name.
	Label string
	// HasUnread shows a quiet dot after the label: something in this tab is
	// new. Say what in Description.
	HasUnread bool
	// Description is read after the name, such as "3 unread". With an unread
	// dot and no description, the tab says "Has unread items", so the dot is
	// never silent.
	Description string
	Disabled    bool
}

// UnderlineTabsSpec describes a list filter: text on the pane with an accent
// underline on the chosen tab. It filters which items a list shows. For a
// choice of how the same content is drawn, use a [PillSegmented].
type UnderlineTabsSpec struct {
	// ID is unique among siblings and keys the tabs.
	ID string
	// Label names the tab list for assistive technology.
	Label string
	// Selected is the index of the chosen tab. The control writes a new
	// choice to it, so keep it in app state.
	Selected *ui.Signal[int]
	Tabs     func() []UnderlineTab
}

// UnderlineTabs builds the tab list and returns it, so its OnChange reports a
// new choice of the user. A click chooses a tab, and the arrows, Home and End
// move the choice while one has the keyboard focus. The tabs are one stop of
// Tab.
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
	chosen := s.Of(s.TextColor(p.Text), s.FontWeight(s.Bold))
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
			// The label sits above the bar, which runs the full width of the tab.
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
