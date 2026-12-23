package components

import (
	"github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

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
	Selected *int
	Tabs     []UnderlineTab
}

// UnderlineTabs builds the tab list and returns it, so its Changed reports a new
// choice. A click chooses a tab, and the arrows, Home and End move the choice
// while one has the keyboard focus. The tabs are one stop of Tab.
func UnderlineTabs(s UnderlineTabsSpec) ui.Element {
	p := theme.Of()
	chosen := s.Selected
	if chosen == nil {
		chosen = new(int)
	}
	tabs := ui.TabsBase(chosen).Key(s.ID)
	// TODO(mygo 1.0): .Gap is an attribute now: put s.Gap(…) in the element's Style, given a signal or a function of the state
	// TODO(mygo 1.0): .AlignItems is an attribute now: put s.Align(…) in the element's Style, given a signal or a function of the state
	tabs.List.
		Label(s.Label).
		AlignItems(style.End).
		Gap(underlineTabGap).
		Children(func() {
			for i, tab := range s.Tabs {
				underlineTab(p, tabs, i, tab, *chosen == i)
			}
		})
	return tabs.List
}

func (t UnderlineTab) description() string {
	if t.Description == "" && t.HasUnread {
		return "Has unread items"
	}
	return t.Description
}

func underlineTab(p theme.Palette, tabs ui.TabsParts, i int, tab UnderlineTab, selected bool) {
	// TODO(mygo 1.0): .Tab() takes no index in 1.0: the first call makes tab 0, the next tab 1, so call it in their order (it was i)
	el := tabs.Tab().
		Label(tab.Label).
		Height(theme.Scaled(theme.ControlHeight)).
		PaddingX(theme.SpaceXXS).
		Disabled(tab.Disabled)
	if d := tab.description(); d != "" {
		el.Description(d)
	}

	ink := p.TextMuted
	switch {
	case tab.Disabled:
		ink = p.TextDisabled
	case selected, el.Hovered():
		ink = p.Text
	}
	el.Children(func() {
		// The label sits above the bar, which runs the full width of the tab.
		ui.Column().Style(style.Width(style.Fill), style.Height(style.Fill), style.Align(style.Stretch), style.Justify(style.SpaceBetween), style.Padding(theme.SpaceS-theme.SpaceXXS, 0, 0, 0)).Children(func() {
			ui.Row().Style(style.Align(style.Center), style.Justify(style.Center), style.Gap(theme.SpaceXS+theme.SpaceXXS)).Children(func() {
				// TODO(mygo 1.0): .TextColor(ink) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.TextColor(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
				text := ui.Text(tab.Label).Style(style.SingleLine(true), style.FontSize(theme.Body()), style.TextColor(ink))
				if selected {
					// TODO(mygo 1.0): .Bold is an attribute now: put s.FontWeight(s.Bold) in the element's Style, given a signal or a function of the state
					text.Bold()
				}
				if tab.HasUnread {
					// TODO(mygo 1.0): .Background(p.Primary) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.Background(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
					ui.Box().
						Style(style.Width(underlineDotSize), style.Height(underlineDotSize), style.Radius(theme.RadiusPill), style.Background(p.Primary)).
						PassThrough(true)
				}
			})
			bar := ui.Box().Style(style.Height(underlineBarHeight), style.Radius(theme.RadiusPill))
			if selected {
				// TODO(mygo 1.0): .Background is an attribute now: put s.Background(…) in the element's Style, given a signal or a function of the state
				bar.Background(p.Primary)
			}
		})
	})
}
