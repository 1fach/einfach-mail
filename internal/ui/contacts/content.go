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
	listPaneWidth    float32 = 320
	detailMinWidth   float32 = 360
	unsupportedTile  float32 = 56
	unsupportedWidth float32 = 360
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
		if size.Get().Width-mode().Width() >= listPaneWidth+detailMinWidth {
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
		v.buildNotice("contacts-loading", func() {
			ui.Row().Role(ui.RoleStatus).Label(loadingText).Style(s.Gap(theme.SpaceS), s.Align(s.Center)).Children(func() {
				ui.Spinner().Label(loadingText)
				ui.Text(loadingText).Style(s.TextColor(theme.Of().TextMuted))
			})
		})
	case screenFailed:
		v.buildNotice("contacts-failed", v.buildFailure)
	case screenUnsupported:
		v.buildNotice("contacts-unsupported", v.buildUnsupported)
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
	p := theme.Of()
	ui.Row().Key("contacts-strip").
		Style(
			s.MinHeight(theme.Length(theme.PaneHeaderHeight)), s.NoShrink(true), s.Align(s.Center), s.Gap(theme.SpaceS),
			s.Padding(0, theme.SpaceM, 0, theme.SpaceM), s.BorderColor(p.Divider), s.BorderWidth(0, 0, 1, 0),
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

// buildNotice centers one message under the strip.
func (v *View) buildNotice(key string, message func()) {
	ui.Column().Key(key).Style(paneStyle, s.Background(theme.Of().Card)).Children(func() {
		v.buildStrip(nil)
		ui.Column().Style(
			s.Grow(1), s.MinHeight(0), s.Align(s.Center), s.Justify(s.Center), s.Gap(theme.SpaceM),
			s.Padding(theme.SpaceL),
		).Children(message)
	})
}

func (v *View) buildFailure() {
	p := theme.Of()
	ui.Text(failedTitle).Role(ui.RoleHeading).Level(2).
		Style(s.FontSize(theme.Subhead), s.FontWeight(s.Bold), s.TextColor(p.Text))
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
			s.Radius(theme.RadiusL), s.Background(p.Muted), s.Align(s.Center), s.Justify(s.Center),
		).
		Children(func() {
			ui.Icon(icons.AddressBook).Style(s.FontSize(theme.Title), s.TextColor(p.TextMuted))
		})
	ui.Text(unsupportedTitle).Role(ui.RoleHeading).Level(2).
		Style(s.FontSize(theme.Subhead), s.FontWeight(s.Bold), s.TextColor(p.Text), s.TextAlign(s.Center))
	ui.Text(body).
		Style(s.MaxWidth(unsupportedWidth), s.TextColor(p.TextMuted), s.TextAlign(s.Center))
}
