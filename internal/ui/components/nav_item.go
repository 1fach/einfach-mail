package components

import (
	"fmt"

	"github.com/egoist/mygo/ui"

	"einfach-mail/internal/ui/theme"
)

const (
	navItemHeight float32 = 36
	navPillWidth  float32 = 3
	navPillHeight float32 = 16
	// maxShownUnread is the largest unread count shown in full; a larger
	// count shows as "999+".
	maxShownUnread = 999
)

// NavItemSpec describes one destination or action in the navigation pane.
type NavItemSpec struct {
	// ID is unique among the items of a pane. It keys the item's state.
	ID string
	// Label names the item. It is its text, and for an icon-only item its
	// accessible name and tooltip.
	Label string
	// Icon leads the label. It is optional for a labeled item.
	Icon *ui.SVG
	// IconColor tints the icon, such as a folder's hue. The zero color keeps
	// the text color.
	IconColor ui.Color
	// IconOnly shows only the icon, for the rail. The unread count is not
	// shown, because an icon-only item has no room for it.
	IconOnly bool
	// Destination makes the item a destination; Selected then says whether
	// it is the current one. An item that is not a destination is a plain
	// action, such as the pane toggle.
	Destination bool
	Selected    bool
	// UnreadCount is shown after the label when above 0. The accessible
	// name carries the exact number, as in "Inbox, 12 unread".
	UnreadCount int
	// Unavailable, when not empty, disables the item and is its tooltip.
	Unavailable string
	// Focus is an optional handle owned by the caller, so it can focus the
	// item and read whether the item has focus.
	Focus *ui.Handle
	// OnClick runs when the item is activated by pointer or keyboard.
	OnClick func()
}

// accessibleLabel returns the name assistive technology reads: the label, plus
// the exact unread count when the item shows one.
func (s NavItemSpec) accessibleLabel() string {
	if s.shownUnread() == 0 {
		return s.Label
	}
	return fmt.Sprintf("%s, %d unread", s.Label, s.UnreadCount)
}

// shownUnread is the unread count when the item shows one.
func (s NavItemSpec) shownUnread() int {
	if s.IconOnly || s.UnreadCount <= 0 {
		return 0
	}
	return s.UnreadCount
}

// unreadText returns the unread count as an item shows it: the number, or
// "999+" above 999.
func unreadText(count int) string {
	if count > maxShownUnread {
		return "999+"
	}
	return fmt.Sprint(count)
}

// NavItem builds a navigation item. The selected item gets a filled surface
// and, when labeled, a short accent pill; an icon-only item shows selection
// with the fill alone. The pill ignores the pointer, so clicks reach the
// button beneath it. A selected destination reports itself as the current
// page to assistive technology.
func NavItem(c *ui.Context, s NavItemSpec) ui.Element {
	p := theme.Of(c)
	btn := ui.ButtonBase(c.Key(s.ID)).
		Label(s.accessibleLabel()).
		Height(theme.Scaled(c, navItemHeight)).
		Radius(theme.RadiusControl).
		PaddingX(theme.SpaceS).
		Gap(theme.SpaceM).
		Disabled(s.Unavailable != "")
	if s.Focus != nil {
		btn.Bind(s.Focus)
	}
	if s.Destination && s.Selected {
		btn.Current(ui.CurrentPage)
	}
	switch {
	case s.Unavailable != "":
		btn.Tooltip(s.Unavailable)
	case s.IconOnly:
		btn.Tooltip(s.Label)
	}
	switch {
	case s.Destination && s.Selected:
		btn.Background(p.ListActive)
	case btn.Hovered():
		btn.Background(p.ListHover)
	}
	if s.OnClick != nil {
		btn.OnClick(s.OnClick)
	}
	return btn.Children(func() { navItemContent(c, s, p) })
}

func navItemContent(c *ui.Context, s NavItemSpec, p theme.Palette) {
	current := s.Destination && s.Selected
	if current && !s.IconOnly {
		ui.Box(c).
			Absolute().
			Left(0).
			Top(theme.Scaled(c, navItemHeight-navPillHeight)/2).
			Size(navPillWidth, theme.Scaled(c, navPillHeight)).
			Radius(theme.RadiusPill).
			Background(p.Primary).
			PassThrough()
	}
	if s.IconOnly {
		if s.Icon != nil {
			ui.Icon(c, s.Icon).FontSize(theme.Subtitle(c)).Margin(0, ui.Auto)
		}
		return
	}
	if s.Icon != nil {
		icon := ui.Icon(c, s.Icon).FontSize(theme.Subtitle(c))
		if s.IconColor != (ui.Color{}) {
			icon.TextColor(s.IconColor)
		}
	}
	ui.Text(c, s.Label).SingleLine().Grow(1)
	if n := s.shownUnread(); n > 0 {
		ui.Text(c, unreadText(n)).FontSize(theme.Caption(c)).TextColor(p.TextMuted)
	}
}
