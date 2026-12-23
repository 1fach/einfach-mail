package components

import (
	"github.com/egoist/mygo/ui"

	s "github.com/egoist/mygo/style"

	"einfach-mail/internal/ui/theme"
)

const (
	// appRailItemRadius rounds a rail destination into a soft square.
	appRailItemRadius float32 = 10
	// appRailGlyphSize is the size of a rail glyph at the usual text size.
	appRailGlyphSize float32 = 20
	// appRailDotSize is the diameter of the unread dot, appRailDotRing the
	// width of the chrome-colored ring that separates it from the tile and
	// appRailDotInset its distance from the tile's corner.
	appRailDotSize  float32 = 8
	appRailDotRing  float32 = 2
	appRailDotInset float32 = 5
)

// AppRailItem is one destination or action on the [AppRail].
type AppRailItem struct {
	// ID is unique among the rail's items and keys the item. The Focus of an
	// ID never changes.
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
	// Focus is an optional target owned by the caller, so it can focus the
	// item and read whether the item has focus.
	Focus *FocusTarget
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
	Top, Bottom func() []AppRailItem
}

// AppRail builds the 56 px rail on the chrome surface with a hairline at its
// right edge. It is a navigation landmark. Each item is an icon-only tile whose
// name and tooltip carry the label.
func AppRail(spec AppRailSpec) ui.Element {
	p := theme.Of()
	return ui.Column().Key(spec.ID).
		Style(
			s.Width(theme.Length(theme.AppRailWidth)), s.NoShrink(true),
			s.AlignSelf(s.Stretch), s.Align(s.Center),
			s.Padding(theme.SpaceS, 0), s.Gap(theme.SpaceXS),
			s.Background(p.Chrome), s.BorderWidth(0, 1, 0, 0), s.BorderColor(p.Divider),
		).
		Role(ui.RoleNavigation).
		Label(spec.Label).
		Children(func() {
			eachItem(spec.Top, AppRailItem.id, appRailItem)
			ui.Spacer()
			eachItem(spec.Bottom, AppRailItem.id, appRailItem)
		})
}

func (i AppRailItem) id() string { return i.ID }

// accessibleName is the label, plus a note when the item shows the unread dot,
// so assistive technology hears what the dot shows.
func (i AppRailItem) accessibleName() string {
	if i.HasUnread {
		return i.Label + ", unread"
	}
	return i.Label
}

func (i AppRailItem) tooltip() string {
	if i.Unavailable != "" {
		return i.Unavailable
	}
	return i.Label
}

func appRailItem(item func() AppRailItem) {
	p := theme.Of()
	fixed := ui.Untrack(item)
	selected := func() bool { return item().Selected }
	unavailable := func() bool { return item().Unavailable != "" }
	btn := ui.ButtonBase().Key(fixed.ID).
		Label(func() string { return item().accessibleName() }).
		Tooltip(func() string { return item().tooltip() }).
		// An unavailable item stays in the Tab order and keeps its tooltip as
		// its description, so a keyboard or screen reader user can reach it
		// and hear why it cannot be used. It takes no action.
		AccessDisabled(unavailable).
		OnClick(func() {
			if now := item(); now.Unavailable == "" && now.OnClick != nil {
				now.OnClick()
			}
		}).
		Style(
			s.Width(theme.Length(theme.AppRailItemSize)), s.Height(theme.Length(theme.AppRailItemSize)),
			s.NoShrink(true), s.Padding(0), s.Radius(appRailItemRadius),
			s.TextColor(p.TextMuted),
			s.Hover(s.Background(p.ListHover), s.TextColor(p.Text)),
			s.Pressed(s.Background(p.Active), s.TextColor(p.Text)),
			s.When(selected, steady(s.Background(p.Primary), s.TextColor(p.OnPrimary))),
			s.When(unavailable, steady(s.Background(s.Transparent), s.TextColor(p.TextDisabled))),
		)
	fixed.Focus.Bind(btn)
	currentPage(btn, selected)
	btn.Children(func() {
		ui.Icon(func() *ui.SVG { return item().Icon }).
			Style(s.FontSize(theme.Length(appRailGlyphSize)), s.Margin(0, s.AutoMargin))
		ui.Show(func() bool { return item().HasUnread }, func() { appRailDot(selected) })
	})
}

// appRailDot draws the unread dot. On the selected tile it is white, ringed in
// the accent, so it stays visible on the solid square.
func appRailDot(selected func() bool) {
	const size = appRailDotSize + 2*appRailDotRing
	p := theme.Of()
	ui.Box().PassThrough(true).Style(
		s.Position(s.Absolute), s.Top(theme.Length(appRailDotInset)), s.Right(theme.Length(appRailDotInset)),
		s.Width(size), s.Height(size), s.Radius(theme.RadiusPill),
		s.Background(p.Primary), s.BorderWidth(appRailDotRing), s.BorderColor(p.Chrome),
		s.When(selected, s.Background(p.OnPrimary), s.BorderColor(p.Primary)),
	)
}
