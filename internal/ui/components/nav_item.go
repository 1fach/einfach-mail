package components

import (
	"fmt"

	"github.com/egoist/mygo/ui"

	s "github.com/egoist/mygo/style"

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
	Label func() string
	// Icon leads the label. It is optional for a labeled item.
	Icon *ui.SVG
	// IconColor tints the icon, such as a folder's hue. The zero color keeps
	// the text color.
	IconColor s.Color
	// IconOnly shows only the icon, for the rail. The unread count is not
	// shown, because an icon-only item has no room for it.
	IconOnly bool
	// Destination makes the item a destination; Selected then says whether
	// it is the current one. An item that is not a destination is a plain
	// action, such as the pane toggle.
	Destination bool
	Selected    func() bool
	// UnreadCount is shown after the label when above 0. The accessible
	// name carries the exact number, as in "Inbox, 12 unread".
	UnreadCount func() int
	// Unavailable, when not empty, disables the item and is its tooltip.
	Unavailable func() string
	// Focus is an optional target owned by the caller, so it can focus the
	// item and read whether the item has focus.
	Focus *FocusTarget
	// OnClick runs when the item is activated by pointer or keyboard.
	OnClick func()
}

// accessibleLabel returns the name assistive technology reads: the label, plus
// the exact unread count when the item shows one.
func (n NavItemSpec) accessibleLabel() string {
	if unread := n.shownUnread(); unread > 0 {
		return fmt.Sprintf("%s, %d unread", get(n.Label), unread)
	}
	return get(n.Label)
}

// shownUnread is the unread count when the item shows one.
func (n NavItemSpec) shownUnread() int {
	if n.IconOnly {
		return 0
	}
	return max(get(n.UnreadCount), 0)
}

// tooltip says why the item is unavailable, or names an icon-only one.
func (n NavItemSpec) tooltip() string {
	if why := get(n.Unavailable); why != "" {
		return why
	}
	if n.IconOnly {
		return get(n.Label)
	}
	return ""
}

func (n NavItemSpec) current() bool { return n.Destination && get(n.Selected) }

func (n NavItemSpec) unavailable() bool { return get(n.Unavailable) != "" }

// unreadText returns the unread count as an item shows it: the number, "999+"
// above 999, or "" for none.
func unreadText(count int) string {
	if count <= 0 {
		return ""
	}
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
func NavItem(spec NavItemSpec) ui.Element {
	p := theme.Of()
	btn := ui.ButtonBase().Key(spec.ID).
		Label(spec.accessibleLabel).
		Tooltip(spec.tooltip).
		Disabled(spec.unavailable).
		Style(
			s.Height(theme.Length(navItemHeight)), s.Radius(theme.RadiusControl),
			s.Padding(0, theme.SpaceS), s.Gap(theme.SpaceM),
			s.Hover(s.Background(p.ListHover)),
			s.When(spec.current, steady(s.Background(p.ListActive))),
		)
	if spec.OnClick != nil {
		btn.OnClick(spec.OnClick)
	}
	spec.Focus.Bind(btn)
	currentPage(btn, spec.current)
	return btn.Children(func() {
		if spec.IconOnly {
			navItemIcon(spec, s.Margin(0, s.AutoMargin))
			return
		}
		ui.Show(spec.current, navItemPill)
		navItemIcon(spec, navIconTint(spec.IconColor))
		ui.Text(orZero(spec.Label)).Style(s.SingleLine(true), s.Grow(1))
		optionalText(func() string { return unreadText(spec.shownUnread()) },
			s.FontSize(theme.Caption), s.TextColor(p.TextMuted))
	})
}

func navItemIcon(spec NavItemSpec, look s.Attr) {
	if spec.Icon != nil {
		ui.Icon(spec.Icon).Style(s.FontSize(theme.Subtitle), look)
	}
}

// navIconTint colors an icon, or keeps the text color for the zero color.
func navIconTint(tint s.Color) s.Attr {
	if !tint.IsSet() {
		return s.Of()
	}
	return s.TextColor(tint)
}

// navItemPill draws the accent pill at the start of the current item.
func navItemPill() {
	ui.Box().PassThrough(true).Style(
		s.Position(s.Absolute), s.Left(0), s.Top(theme.Length((navItemHeight-navPillHeight)/2)),
		s.Width(navPillWidth), s.Height(theme.Length(navPillHeight)),
		s.Radius(theme.RadiusPill), s.Background(theme.Of().Primary),
	)
}
