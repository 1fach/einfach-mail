package components

import (
	"github.com/egoist/mygo/ui"

	s "github.com/egoist/mygo/style"

	"einfach-mail/internal/ui/theme"
)

const (
	appRailDotSize float32 = 8
	// appRailDotRing is the diameter of the disc behind the dot, which cuts it
	// out of the tile.
	appRailDotRing       float32 = 12
	appRailDotTopInset   float32 = 5
	appRailDotRightInset float32 = 4
)

type AppRailItem struct {
	// ID is unique among the rail's items. The Focus of an ID never changes.
	ID string
	// Label is the item's accessible name and tooltip. No text is shown.
	Label    string
	Icon     *ui.SVG
	Selected bool
	// HasUnread shows a dot without a count. The count belongs elsewhere on the
	// screen.
	HasUnread bool
	// Unavailable, when not empty, disables the item and is its tooltip.
	Unavailable string
	Focus       *FocusTarget
	OnClick     func()
}

type AppRailSpec struct {
	ID          string
	Label       string
	Top, Bottom func() []AppRailItem
}

func AppRail(spec AppRailSpec) ui.Element {
	p := theme.Of()
	return ui.Column().Key(spec.ID).
		Style(
			s.Width(theme.Length(theme.AppRailWidth)), s.NoShrink(true),
			s.AlignSelf(s.Stretch), s.Align(s.Center),
			s.Padding(theme.SpaceS, 0), s.Gap(theme.SpaceXS),
			s.Background(p.Chrome),
		).
		Role(ui.RoleNavigation).
		Label(spec.Label).
		Children(func() {
			eachItem(spec.Top, AppRailItem.id, appRailItem)
			ui.Spacer()
			eachItem(spec.Bottom, AppRailItem.id, appRailItem)
			// A rule over the edge, not a border, so the tiles stay on whole
			// pixels.
			rightRule(p.Divider)
		})
}

func (i AppRailItem) id() string { return i.ID }

// accessibleName adds the unread state, so assistive technology hears what the
// dot shows.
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
		// An unavailable item stays in the Tab order with its tooltip as
		// description, so keyboard and screen reader users learn why it cannot
		// be used.
		AccessDisabled(unavailable).
		OnClick(func() {
			if now := item(); now.Unavailable == "" && now.OnClick != nil {
				now.OnClick()
			}
		}).
		Style(
			s.Width(theme.Length(theme.AppRailItemSize)), s.Height(theme.Length(theme.AppRailItemSize)),
			s.NoShrink(true), s.Padding(0), s.Radius(theme.RadiusRailItem),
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
			Style(s.FontSize(theme.Length(theme.IconM)), s.Margin(0, s.AutoMargin))
		ui.Show(func() bool { return item().HasUnread }, func() { appRailDot(selected) })
	})
}

// appRailDot is white on the selected tile, so it stays visible. A disc of the
// tile's own color under it cuts the dot out of the glyph.
func appRailDot(selected func() bool) {
	p := theme.Of()
	ui.Box().PassThrough(true).Style(
		s.Position(s.Absolute), s.Top(theme.Length(appRailDotTopInset)), s.Right(theme.Length(appRailDotRightInset)),
		s.Width(appRailDotRing), s.Height(appRailDotRing), s.Radius(theme.RadiusPill),
		s.Align(s.Center), s.Justify(s.Center),
		s.Background(p.Chrome), s.When(selected, s.Background(p.Primary)),
	).Children(func() {
		ui.Box().PassThrough(true).Style(
			s.Width(appRailDotSize), s.Height(appRailDotSize), s.Radius(theme.RadiusPill),
			s.Background(p.Primary), s.When(selected, s.Background(p.OnPrimary)),
		)
	})
}
