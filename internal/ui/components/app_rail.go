package components

import (
	"github.com/egoist/mygo/ui"

	"einfach-mail/internal/ui/theme"
)

const (
	// appRailItemRadius rounds a rail destination into a soft square.
	appRailItemRadius float32 = 10
	// appRailGlyphSize is the size of a rail glyph at the usual text size.
	appRailGlyphSize float32 = 20
	// appRailDotSize is the diameter of the unread dot and appRailDotRing the
	// width of the chrome-colored ring that separates it from the tile.
	appRailDotSize float32 = 8
	appRailDotRing float32 = 2
)

// AppRailItem is one destination or action on the [AppRail].
type AppRailItem struct {
	// ID is unique among the rail's items and keys the item.
	ID string
	// Label is the item's accessible name and tooltip: the rail shows only
	// icons.
	Label string
	Icon  *ui.SVG
	// Selected marks the current destination, which is drawn as a solid
	// accent square with a white glyph.
	Selected bool
	// HasUnread shows a quiet dot on the item. It says there is something
	// new; the exact count belongs elsewhere on the screen.
	HasUnread bool
	// Unavailable, when not empty, disables the item and is its tooltip.
	Unavailable string
	// Focus is an optional handle owned by the caller, so it can focus the
	// item and read whether the item has focus.
	Focus *ui.Handle
	// OnClick runs when the item is activated by pointer or keyboard.
	OnClick func()
}

// AppRailSpec describes the vertical rail of application destinations.
type AppRailSpec struct {
	// ID keys the rail.
	ID string
	// Label names the navigation landmark for assistive technology.
	Label string
	// Top items sit at the top of the rail and Bottom items at its bottom,
	// such as Settings.
	Top, Bottom []AppRailItem
}

// AppRail builds the 56 px rail on the chrome surface with a hairline at its
// right edge. It is a navigation landmark. Each item is an icon-only tile whose
// name and tooltip carry the label.
func AppRail(c *ui.Context, s AppRailSpec) ui.Element {
	p := theme.Of(c)
	return ui.Column(c.Key(s.ID)).
		Width(theme.Scaled(c, theme.AppRailWidth)).
		Shrink(0).
		AlignSelf(ui.Stretch).
		AlignItems(ui.Center).
		PaddingY(theme.SpaceS).
		Gap(theme.SpaceXS).
		Background(p.Chrome).
		BorderWidth(0, 1, 0, 0).
		BorderColor(p.Divider).
		Role(ui.RoleNavigation).
		Label(s.Label).
		Children(func() {
			for _, item := range s.Top {
				appRailItem(c, p, item)
			}
			ui.Box(c.Key("spacer")).Grow(1)
			for _, item := range s.Bottom {
				appRailItem(c, p, item)
			}
		})
}

// accessibleName is the label, plus a note when the item shows the unread dot,
// so assistive technology hears what the dot shows.
func (i AppRailItem) accessibleName() string {
	if i.HasUnread {
		return i.Label + ", unread"
	}
	return i.Label
}

func appRailItem(c *ui.Context, p theme.Palette, item AppRailItem) {
	size := theme.Scaled(c, theme.AppRailItemSize)
	btn := ui.ButtonBase(c.Key(item.ID)).
		Label(item.accessibleName()).
		Size(size, size).
		Shrink(0).
		Radius(appRailItemRadius).
		Padding(0)
	if item.Unavailable != "" {
		// An unavailable item stays in the Tab order and keeps its tooltip as
		// its description, so a keyboard or screen reader user can reach it
		// and hear why it cannot be used. It takes no action.
		btn.AccessDisabled(true).Description(item.Unavailable)
	}
	if item.Focus != nil {
		btn.Bind(item.Focus)
	}
	if item.Selected {
		btn.Current(ui.CurrentPage)
	}
	tooltip := item.Label
	if item.Unavailable != "" {
		tooltip = item.Unavailable
	}
	btn.Tooltip(tooltip)

	glyph := p.TextMuted
	switch {
	case item.Unavailable != "":
		glyph = p.TextDisabled
	case item.Selected:
		btn.Background(p.Primary)
		glyph = p.OnPrimary
	case btn.Pressed():
		btn.Background(p.Active)
		glyph = p.Text
	case btn.Hovered():
		btn.Background(p.ListHover)
		glyph = p.Text
	}
	if item.OnClick != nil && item.Unavailable == "" {
		btn.OnClick(item.OnClick)
	}
	btn.Children(func() {
		ui.Icon(c, item.Icon).FontSize(theme.Scaled(c, appRailGlyphSize)).TextColor(glyph).Margin(0, ui.Auto)
		if item.HasUnread {
			// On the selected tile the dot is white, ringed in the accent, so
			// it stays visible on the solid square.
			dot, ring := p.Primary, p.Chrome
			if item.Selected {
				dot, ring = p.OnPrimary, p.Primary
			}
			ui.Box(c).
				Absolute().
				Top(theme.Scaled(c, 5)).
				Right(theme.Scaled(c, 5)).
				Size(appRailDotSize+2*appRailDotRing, appRailDotSize+2*appRailDotRing).
				Radius(theme.RadiusPill).
				Background(dot).
				Border(appRailDotRing, ring).
				PassThrough()
		}
	})
}
