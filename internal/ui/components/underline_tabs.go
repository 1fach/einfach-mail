package components

import (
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
func UnderlineTabs(c *ui.Context, s UnderlineTabsSpec) ui.Element {
	p := theme.Of(c)
	chosen := s.Selected
	if chosen == nil {
		chosen = new(int)
	}
	tabs := ui.TabsBase(c.Key(s.ID), chosen, len(s.Tabs))
	tabs.List.
		Label(s.Label).
		AlignItems(ui.End).
		Gap(underlineTabGap).
		Children(func() {
			for i, tab := range s.Tabs {
				underlineTab(c, p, tabs, i, tab, *chosen == i)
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

func underlineTab(c *ui.Context, p theme.Palette, tabs ui.TabsParts, i int, tab UnderlineTab, selected bool) {
	el := tabs.Tab(i).
		Label(tab.Label).
		Height(theme.Scaled(c, theme.ControlHeight)).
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
		ui.Column(c).Fill().AlignItems(ui.Stretch).Justify(ui.SpaceBetween).PaddingTop(theme.SpaceS - theme.SpaceXXS).Children(func() {
			ui.Row(c).AlignItems(ui.Center).Justify(ui.Center).Gap(theme.SpaceXS + theme.SpaceXXS).Children(func() {
				text := ui.Text(c, tab.Label).SingleLine().FontSize(theme.Body(c)).TextColor(ink)
				if selected {
					text.Bold()
				}
				if tab.HasUnread {
					ui.Box(c).
						Size(underlineDotSize, underlineDotSize).
						Radius(theme.RadiusPill).
						Background(p.Primary).
						PassThrough()
				}
			})
			bar := ui.Box(c).Height(underlineBarHeight).Radius(theme.RadiusPill)
			if selected {
				bar.Background(p.Primary)
			}
		})
	})
}
