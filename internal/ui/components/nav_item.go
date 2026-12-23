package components

import (
	"fmt"

	"github.com/egoist/mygo/ui"

	s "github.com/egoist/mygo/style"

	"einfach-mail/internal/ui/theme"
)

const (
	navItemHeight  float32 = 36
	navPillWidth   float32 = 3
	navPillHeight  float32 = 16
	maxShownUnread         = 999
)

type NavItemSpec struct {
	ID    string
	Label func() string
	// Icon is optional only for a labeled item.
	Icon *ui.SVG
	// IconColor's zero value keeps the text color.
	IconColor s.Color
	IconOnly  bool
	// Destination makes Selected say whether this is the current destination.
	// Other items are plain actions.
	Destination bool
	Selected    func() bool
	UnreadCount func() int
	// CountIsTotal makes UnreadCount a plain total, such as the contacts of the
	// address book. Assistive technology reads it without "unread".
	CountIsTotal bool
	// Unavailable, when not empty, disables the item and is its tooltip.
	Unavailable func() string
	Focus       *FocusTarget
	OnClick     func()
}

func (n NavItemSpec) accessibleLabel() string {
	if count := n.shownUnread(); count > 0 {
		if n.CountIsTotal {
			return fmt.Sprintf("%s, %d", get(n.Label), count)
		}
		return fmt.Sprintf("%s, %d unread", get(n.Label), count)
	}
	return get(n.Label)
}

func (n NavItemSpec) shownUnread() int {
	if n.IconOnly {
		return 0
	}
	return max(get(n.UnreadCount), 0)
}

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

func unreadText(count int) string {
	if count <= 0 {
		return ""
	}
	if count > maxShownUnread {
		return "999+"
	}
	return fmt.Sprint(count)
}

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

func navIconTint(tint s.Color) s.Attr {
	if !tint.IsSet() {
		return s.Of()
	}
	return s.TextColor(tint)
}

func navItemPill() {
	ui.Box().PassThrough(true).Style(
		s.Position(s.Absolute), s.Left(0), s.Top(theme.Length((navItemHeight-navPillHeight)/2)),
		s.Width(navPillWidth), s.Height(theme.Length(navPillHeight)),
		s.Radius(theme.RadiusPill), s.Background(theme.Of().Primary),
	)
}
