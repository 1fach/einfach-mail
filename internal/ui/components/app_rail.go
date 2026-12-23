package components

import (
	"github.com/egoist/mygo/style"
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

// TODO(mygo 1.0): ui.Handle is gone: an ui.Element lasts as long as the element; keep it with .Ref(&el)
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
func AppRail(s AppRailSpec) ui.Element {
	p := theme.Of()
	// TODO(mygo 1.0): Width reads ui.Current() itself in 1.0, where this call gave it a context taken elsewhere: call it while that window's view, handlers or effects run, or keep the context in a parameter of another type
	// TODO(mygo 1.0): .Background(p.Chrome) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.Background(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
	// TODO(mygo 1.0): .BorderColor(p.Divider) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.BorderColor(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
	// TODO(mygo 1.0): .Width is an attribute now: put s.Width(…) in the element's Style, given a signal or a function of the state
	return ui.Column().Key(s.ID).
		Width().
		Style(style.NoShrink(true), style.AlignSelf(style.Stretch), style.Align(style.Center), style.Padding(theme.SpaceS, 0, theme.SpaceS, 0), style.Gap(theme.SpaceXS), style.Background(p.Chrome), style.BorderColor(p.Divider), style.BorderWidth(0, 1, 0, 0)).
		Role(ui.RoleNavigation).
		Label(s.Label).
		Children(func() {
			for _, item := range s.Top {
				appRailItem(p, item)
			}
			ui.Box().Key("spacer").Style(style.Grow(1))
			for _, item := range s.Bottom {
				appRailItem(p, item)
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

func appRailItem(p theme.Palette, item AppRailItem) {
	size := theme.Scaled(theme.AppRailItemSize)
	btn := ui.ButtonBase().Key(item.ID).
		Label(item.accessibleName()).
		Style(style.Width(size), style.Height(size), style.NoShrink(true), style.Radius(appRailItemRadius), style.Padding(0))
	if item.Unavailable != "" {
		// An unavailable item stays in the Tab order and keeps its tooltip as
		// its description, so a keyboard or screen reader user can reach it
		// and hear why it cannot be used. It takes no action.
		btn.AccessDisabled(true).Description(item.Unavailable)
	}
	if item.Focus != nil {
		// TODO(mygo 1.0): Bind is gone: keep the element with .Ref(&el)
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
	// TODO(mygo 1.0): Pressed() is gone: style the press with s.Pressed(…), or use .OnPointer
	// TODO(mygo 1.0): Hovered() is gone: style the hover with s.Hover(…), or follow it with .OnHover(func(in bool) { … })
	switch {
	case item.Unavailable != "":
		glyph = p.TextDisabled
	case item.Selected:
		// TODO(mygo 1.0): .Background is an attribute now: put s.Background(…) in the element's Style, given a signal or a function of the state
		btn.Background(p.Primary)
		glyph = p.OnPrimary
	case btn.Pressed():
		// TODO(mygo 1.0): .Background is an attribute now: put s.Background(…) in the element's Style, given a signal or a function of the state
		btn.Background(p.Active)
		glyph = p.Text
	case btn.Hovered():
		// TODO(mygo 1.0): .Background is an attribute now: put s.Background(…) in the element's Style, given a signal or a function of the state
		btn.Background(p.ListHover)
		glyph = p.Text
	}
	if item.OnClick != nil && item.Unavailable == "" {
		btn.OnClick(item.OnClick)
	}
	btn.Children(func() {
		// TODO(mygo 1.0): .TextColor(glyph) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.TextColor(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
		ui.Icon(item.Icon).Style(style.FontSize(theme.Scaled(appRailGlyphSize)), style.TextColor(glyph), style.Margin(0, style.AutoMargin))
		if item.HasUnread {
			// On the selected tile the dot is white, ringed in the accent, so
			// it stays visible on the solid square.
			dot, ring := p.Primary, p.Chrome
			if item.Selected {
				dot, ring = p.OnPrimary, p.Primary
			}
			// TODO(mygo 1.0): .Background(dot) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.Background(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
			// TODO(mygo 1.0): .Border(ring) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.BorderWidth(func() … {…}), s.BorderColor(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
			ui.Box().
				Style(style.Position(style.Absolute), style.Top(theme.Scaled(5)), style.Right(theme.Scaled(5)), style.Width(appRailDotSize+2*appRailDotRing), style.Height(appRailDotSize+2*appRailDotRing), style.Radius(theme.RadiusPill), style.Background(dot), style.BorderWidth(appRailDotRing), style.BorderColor(ring)).
				PassThrough(true)
		}
	})
}
