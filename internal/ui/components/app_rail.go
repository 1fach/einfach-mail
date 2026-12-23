package components

import (
	"github.com/egoist/mygo/ui"

	s "github.com/egoist/mygo/style"

	"einfach-mail/internal/ui/theme"
)

const (
	appRailItemRadius float32 = 10
	appRailGlyphSize  float32 = 20
	appRailDotSize    float32 = 8
	appRailDotRing    float32 = 2
	appRailDotInset   float32 = 5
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

// appRailDot is white on the selected tile, so it stays visible.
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
