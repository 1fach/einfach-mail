package components

import (
	"fmt"

	"github.com/egoist/mygo/style"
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

// TODO(mygo 1.0): ui.Handle is gone: an ui.Element lasts as long as the element; keep it with .Ref(&el)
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
	IconColor style.Color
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
func NavItem(s NavItemSpec) ui.Element {
	p := theme.Of()
	btn := ui.ButtonBase().Key(s.ID).
		Label(s.accessibleLabel()).
		Style(style.Height(theme.Scaled(navItemHeight)), style.Radius(theme.RadiusControl), style.Padding(0, theme.SpaceS, 0, theme.SpaceS), style.Gap(theme.SpaceM)).
		Disabled(s.Unavailable != "")
	if s.Focus != nil {
		// TODO(mygo 1.0): Bind is gone: keep the element with .Ref(&el)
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
	// TODO(mygo 1.0): Hovered() is gone: style the hover with s.Hover(…), or follow it with .OnHover(func(in bool) { … })
	switch {
	case s.Destination && s.Selected:
		// TODO(mygo 1.0): .Background is an attribute now: put s.Background(…) in the element's Style, given a signal or a function of the state
		btn.Background(p.ListActive)
	case btn.Hovered():
		// TODO(mygo 1.0): .Background is an attribute now: put s.Background(…) in the element's Style, given a signal or a function of the state
		btn.Background(p.ListHover)
	}
	if s.OnClick != nil {
		btn.OnClick(s.OnClick)
	}
	return btn.Children(func() { navItemContent(s, p) })
}

func navItemContent(s NavItemSpec, p theme.Palette) {
	current := s.Destination && s.Selected
	if current && !s.IconOnly {
		// TODO(mygo 1.0): .Background(p.Primary) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.Background(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
		ui.Box().
			Style(style.Position(style.Absolute), style.Left(0), style.Top(theme.Scaled(navItemHeight-navPillHeight)/2), style.Width(navPillWidth), style.Height(theme.Scaled(navPillHeight)), style.Radius(theme.RadiusPill), style.Background(p.Primary)).
			PassThrough(true)
	}
	if s.IconOnly {
		if s.Icon != nil {
			ui.Icon(s.Icon).Style(style.FontSize(theme.Subtitle()), style.Margin(0, style.AutoMargin))
		}
		return
	}
	if s.Icon != nil {
		icon := ui.Icon(s.Icon).Style(style.FontSize(theme.Subtitle()))
		if s.IconColor != (style.Color{}) {
			// TODO(mygo 1.0): .TextColor is an attribute now: put s.TextColor(…) in the element's Style, given a signal or a function of the state
			icon.TextColor(s.IconColor)
		}
	}
	ui.Text(s.Label).Style(style.SingleLine(true), style.Grow(1))
	if n := s.shownUnread(); n > 0 {
		// TODO(mygo 1.0): .TextColor(p.TextMuted) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.TextColor(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
		ui.Text(unreadText(n)).Style(style.FontSize(theme.Caption()), style.TextColor(p.TextMuted))
	}
}
