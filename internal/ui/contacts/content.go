package contacts

import (
	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	appaccount "einfach-mail/internal/application/account"
	"einfach-mail/internal/ui/components"
	"einfach-mail/internal/ui/icons"
	"einfach-mail/internal/ui/theme"
)

const (
	listPaneWidth            = theme.ListWidth
	detailMinWidth   float32 = 360
	unsupportedTile  float32 = 56
	unsupportedGlyph float32 = 28
	unsupportedWidth float32 = 420
)

var paneStyle = s.Of(s.Width(s.Fill), s.Height(s.Fill), s.MinWidth(0), s.MinHeight(0))

// screen is what the content shows. The panes of one screen stay while the
// state under them changes, so a selection keeps the list's scroll.
type screen int

const (
	screenLoading screen = iota
	screenFailed
	screenUnsupported
	// screenSplit shows the list and the contact side by side.
	screenSplit
	// screenList and screenDetail are the one pane of a narrow window.
	screenList
	screenDetail
)

func (v *View) BuildContent(mode func() components.NavigationMode) {
	v.attach()
	v.navMode = mode
	size := ui.Current().Size()
	current := func() screen {
		switch v.state {
		case contactsLoading:
			return screenLoading
		case contactsFailed:
			return screenFailed
		case contactsUnsupported:
			return screenUnsupported
		}
		if size.Get().Width-mode().Width() >= theme.Scaled(listPaneWidth)+theme.Scaled(detailMinWidth) {
			return screenSplit
		}
		if _, ok := v.selected(); ok && v.compactDetail {
			return screenDetail
		}
		return screenList
	}
	ui.Column().Key("contacts-content").Style(paneStyle).Children(func() {
		switchOn(v, current, v.buildScreen)
	})
}

func (v *View) buildScreen(current screen) {
	switch current {
	case screenLoading:
		v.buildNotice("contacts-loading", nil, func() {
			ui.Row().Role(ui.RoleStatus).Label(loadingText).Style(s.Gap(theme.SpaceS), s.Align(s.Center)).Children(func() {
				ui.Spinner().Label(loadingText)
				ui.Text(loadingText).Style(s.TextColor(theme.Of().TextMuted))
			})
		})
	case screenFailed:
		v.buildNotice("contacts-failed", nil, v.buildFailure)
	case screenUnsupported:
		// The design has no strip here. The sidebar toggle stays within reach
		// where the sidebar is hidden or a drawer.
		v.buildNotice("contacts-unsupported", func() bool { return v.navMode() != components.NavExpanded }, v.buildUnsupported)
	case screenSplit:
		ui.Row().Key("contacts-split").Style(paneStyle).Children(func() {
			v.buildListPane(true)
			v.buildDetailPane(false)
		})
	case screenList:
		v.buildListPane(false)
	case screenDetail:
		v.buildDetailPane(true)
	}
}

// buildStrip is the 52 px header over a first pane. It keeps the sidebar toggle
// within reach in a narrow window, where the sidebar is a drawer.
func (v *View) buildStrip(inner func()) {
	ui.Row().Key("contacts-strip").
		Style(
			s.MinHeight(theme.Length(theme.PaneHeaderHeight)), s.NoShrink(true), s.Align(s.Center), s.Gap(theme.SpaceXS),
			s.Padding(0, theme.SpaceS),
		).
		Children(func() {
			if v.opts.BuildSidebarToggle != nil {
				v.opts.BuildSidebarToggle()
			}
			if inner != nil {
				inner()
			}
		})
}

// buildNotice centers one message under the strip. A nil withStrip always
// builds the strip.
func (v *View) buildNotice(key string, withStrip func() bool, message func()) {
	ui.Column().Key(key).Style(paneStyle, s.Background(theme.Of().Card)).Children(func() {
		if withStrip == nil {
			v.buildStrip(nil)
		} else {
			ui.Show(withStrip, func() { v.buildStrip(nil) })
		}
		ui.Column().Style(
			s.Grow(1), s.MinHeight(0), s.Align(s.Center), s.Justify(s.Center), s.Gap(theme.SpaceM),
			s.Padding(theme.SpaceL),
		).Children(message)
	})
}

func (v *View) buildFailure() {
	p := theme.Of()
	ui.Text(failedTitle).Role(ui.RoleHeading).Level(2).
		Style(s.FontSize(theme.Subhead), s.FontWeight(s.Semibold), s.TextColor(p.Text))
	ui.Button(retryLabel).Key("contacts-retry").OnClick(v.act(v.retry))
}

func (v *View) buildUnsupported() {
	p := theme.Of()
	body := unsupportedBody
	if v.opts.Account.ProviderKind == appaccount.ProviderExchangeEws {
		body = unsupportedExchangeBody
	}
	ui.Row().Key("contacts-unsupported-tile").
		Style(
			s.Width(theme.Length(unsupportedTile)), s.Height(theme.Length(unsupportedTile)), s.NoShrink(true),
			s.Radius(theme.RadiusL), s.Background(p.Active), s.BorderWidth(1), s.BorderColor(p.Divider),
			s.Align(s.Center), s.Justify(s.Center),
		).
		Children(func() {
			ui.Icon(icons.AddressBook).Style(s.FontSize(theme.Length(unsupportedGlyph)), s.TextColor(p.TextSubtle))
		})
	ui.Text(unsupportedTitle).Role(ui.RoleHeading).Level(2).
		Style(s.FontSize(theme.Subhead), s.FontWeight(s.Semibold), s.TextColor(p.Text), s.TextAlign(s.Center))
	ui.Text(body).
		Style(s.MaxWidth(unsupportedWidth), s.TextColor(p.TextSubtle), s.TextAlign(s.Center), s.LineHeight(theme.LineBody))
}
