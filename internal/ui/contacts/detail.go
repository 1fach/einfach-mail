package contacts

import (
	"strconv"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	domainmail "einfach-mail/internal/domain/mail"
	"einfach-mail/internal/ui/components"
	"einfach-mail/internal/ui/icons"
	"einfach-mail/internal/ui/theme"
)

const (
	detailPadding float32 = 40
	// detailCardWidth is the widest the card of addresses grows to. The padding
	// around it comes on top.
	detailCardWidth float32 = 664
	addressRowSize  float32 = 52
	addressIconSize float32 = 18
	copyButtonSize  float32 = 32
	primaryPillSize float32 = 20
	primaryTextSize float32 = 11
	identityGap     float32 = 20
)

// buildDetailPane shows the selected contact on an opaque card. A narrow window
// shows it alone, under a strip that leads back to the list.
func (v *View) buildDetailPane(alone bool) {
	ui.Column().Key("contacts-detail").
		Role(ui.RoleGroup).
		Label("Contact").
		Style(s.Grow(1), s.MinWidth(0), s.Height(s.Fill), s.Background(theme.Of().Card)).
		Children(func() {
			if alone {
				v.buildStrip(v.buildBackButton)
			}
			ui.ScrollView().Key("contacts-detail-scroll").Style(s.Grow(1), s.MinHeight(0)).Children(func() {
				switchOn(v, func() string { return v.selectedID }, v.buildContact)
			})
		})
}

func (v *View) buildBackButton() {
	back := ui.Button("").Key("contacts-back").
		Label(backLabel).
		Tooltip(backLabel).
		OnClick(v.act(v.closeDetail)).
		Style(s.Gap(theme.SpaceXS)).
		Children(func() {
			ui.Icon(icons.ChevronLeft).Style(s.FontSize(theme.Body))
			ui.Text(backLabel).Style(s.SingleLine(true))
		})
	v.backFocus.Bind(back)
}

func (v *View) buildContact(id string) {
	if id == "" {
		return
	}
	c := v.contact(id)
	name := label(c)
	p := theme.Of()

	ui.Column().Key("contact-"+id).
		Style(
			s.Width(s.Fill), s.MaxWidth(detailCardWidth+2*detailPadding),
			s.Padding(detailPadding), s.Gap(theme.SpaceXL), s.Align(s.Start),
		).
		Children(func() {
			ui.Row().Style(s.Width(s.Fill), s.Align(s.Center), s.Gap(theme.Length(identityGap))).Children(func() {
				components.Avatar(name, theme.AvatarXL)
				ui.Text(name).Role(ui.RoleHeading).Level(2).
					Style(s.FontSize(theme.Title), s.FontWeight(s.Semibold), s.TextColor(p.Text), s.Grow(1), s.MinWidth(0))
			})
			v.buildNewMailButton(primaryAddress(c))
			v.buildAddresses(c.Addresses())
		})
}

func (v *View) buildNewMailButton(address string) {
	// The design pads the button by 16 inside its border, MyGo draws it outside.
	components.PaneAction(components.PaneActionSpec{
		ID:       "contact-new-mail",
		Compact:  true,
		Label:    components.Fixed(newMailLabel),
		Icon:     icons.Compose,
		Disabled: func() bool { return !v.canCompose() },
		OnClick:  func() { v.compose(address) },
	}).Style(s.Padding(0, theme.SpaceL-1)).Tooltip(func() string {
		if v.canCompose() {
			return ""
		}
		return cantSendReason
	})
}

// buildAddresses lists every address in the provider's order, the first marked
// Primary. It adds no count and no note that the contact is read only.
func (v *View) buildAddresses(addresses []domainmail.Recipient) {
	p := theme.Of()
	ui.Column().Key("contact-addresses-section").Style(s.Width(s.Fill), s.Gap(theme.SpaceS)).Children(func() {
		ui.Text(addressesLabel).Role(ui.RoleHeading).Level(3).
			Style(s.FontSize(theme.Caption), s.FontWeight(s.Semibold), s.TextColor(p.TextSubtle))
		ui.Column().Key("contact-addresses").
			Role(ui.RoleGroup).
			Label(addressesLabel).
			Style(
				s.Width(s.Fill), s.Background(p.Muted), s.BorderWidth(1), s.BorderColor(p.Divider),
				s.Radius(theme.RadiusCard), s.Overflow(s.Clip),
			).
			Children(func() {
				for i, address := range addresses {
					v.buildAddressRow(i, address.Value())
				}
			})
	})
}

func (v *View) buildAddressRow(index int, address string) {
	p := theme.Of()
	ui.Row().Key("contact-address-"+strconv.Itoa(index)).
		Style(
			s.MinHeight(theme.Length(addressRowSize)), s.Align(s.Center), s.Gap(theme.SpaceM),
			s.Padding(theme.SpaceXS, theme.SpaceS, theme.SpaceXS, theme.SpaceL),
			s.BorderColor(p.Divider), s.When(func() bool { return index > 0 }, s.BorderWidth(1, 0, 0, 0)),
		).
		Children(func() {
			ui.Icon(icons.Envelope).Style(s.FontSize(theme.Length(addressIconSize)), s.TextColor(p.TextMuted), s.NoShrink(true))
			ui.Row().Style(s.Grow(1), s.MinWidth(0), s.Align(s.Center), s.Gap(theme.SpaceM)).Children(func() {
				ui.Text(address).Style(s.MinWidth(0), s.TextColor(p.Text))
				if index == 0 {
					v.buildPrimaryPill()
				}
			})
			size := theme.Length(copyButtonSize)
			ui.ButtonBase().Key("contact-copy-"+strconv.Itoa(index)).
				Label(copyLabel).
				Tooltip(copyLabel).
				Description(address).
				OnClick(func() { v.copyAddress(address) }).
				Style(
					s.Width(size), s.Height(size), s.NoShrink(true), s.Padding(0), s.Align(s.Center), s.Justify(s.Center),
					s.Radius(theme.RadiusControl), s.TextColor(p.TextMuted),
					s.Hover(s.Background(p.ListHover), s.TextColor(p.Text)),
					theme.QuickColors,
				).
				Children(func() {
					ui.Icon(icons.Copy).Style(s.FontSize(theme.Length(addressIconSize)))
				})
		})
}

func (v *View) buildPrimaryPill() {
	p := theme.Of()
	ui.Row().Key("contact-primary-pill").
		Style(
			s.Height(theme.Length(primaryPillSize)), s.NoShrink(true), s.Padding(0, theme.SpaceS, 0, theme.SpaceS),
			s.Align(s.Center), s.Radius(theme.RadiusPill), s.Background(p.AccentSoft),
		).
		Children(func() {
			ui.Text(primaryLabel).Style(s.FontSize(theme.Length(primaryTextSize)), s.FontWeight(s.Semibold), s.TextColor(p.TextAccent), s.SingleLine(true))
		})
}
