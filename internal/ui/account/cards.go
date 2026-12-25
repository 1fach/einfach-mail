package account

import (
	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	appaccount "einfach-mail/internal/application/account"
	domainaccount "einfach-mail/internal/domain/account"
	"einfach-mail/internal/ui/components"
	"einfach-mail/internal/ui/icons"
	"einfach-mail/internal/ui/theme"
)

// Metrics of the account cards in device-independent pixels at the usual text
// size.
const (
	cardRowMinHeight  float32 = 52
	cardTextMinWidth  float32 = 160
	providerBadgeSize float32 = 20
	inputHeight       float32 = 38
	inputRadius       float32 = 10
	fieldGap          float32 = 6
	// formGap is the space between the fields of the Exchange form.
	formGap          float32 = 14
	authSegmentWidth float32 = 96
	tileOpacity      float32 = 0.14
	// advancedIndent is the left padding MyGo gives the panel of a disclosure,
	// which the Exchange form takes back so its fields line up.
	advancedIndent float32 = 22
	// The design's Advanced row is 36 tall and the Server URL field starts 14
	// below it, as every field does. MyGo's disclosure is advancedRowRest short
	// of the row, and its panel pads 4 px above and below. The closed row takes
	// the rest, and the open panel takes back the padding.
	advancedRowRest   float32 = 2
	advancedPanelPad  float32 = 4
	advancedPanelLead float32 = formGap + advancedRowRest - advancedPanelPad
	advancedPanelTail float32 = advancedPanelPad
)

// buildCardRow is one row of an account card: a leading mark, text that wraps
// before it pushes the trailing control out, and the control.
func buildCardRow(padding float32, leading, text, trailing func()) {
	ui.Row().Key("row").
		Style(
			s.MinHeight(theme.Length(cardRowMinHeight)), s.Align(s.Center), s.Gap(theme.SpaceM),
			s.Padding(padding, theme.SpaceL),
		).
		Children(func() {
			if leading != nil {
				leading()
			}
			ui.Column().Style(s.Grow(1), s.Shrink(1), s.MinWidth(cardTextMinWidth), s.Gap(1)).Children(text)
			if trailing != nil {
				ui.Row().Style(s.NoShrink(true), s.Align(s.Center)).Children(trailing)
			}
		})
}

func cardTitle(text string) ui.Element {
	return ui.Text(text).Style(s.FontWeight(s.Semibold), s.TextColor(theme.Of().Text))
}

func cardCaption(text string) ui.Element {
	return ui.Text(text).Style(s.FontSize(theme.Caption), s.TextColor(theme.Of().TextSubtle))
}

// quietPill is the look of a secondary action beside a row, such as Sign out.
func quietPill() []s.Attr {
	p := theme.Of()
	return []s.Attr{
		s.Height(theme.Length(theme.ControlHeight)), s.Padding(0, theme.SpaceL), s.Radius(theme.RadiusPill),
		s.Background(p.Card), s.BorderWidth(1), s.BorderColor(p.HairlineStrong),
		s.FontWeight(s.Medium), s.TextColor(p.Text),
		s.Shadow(s.BoxShadow{Y: 1, Blur: 2, Color: p.ShadowAmbient}),
		s.Hover(s.Background(p.ListHover)),
		theme.QuickColors,
	}
}

// providerBadgeLabel is the short name of a provider, or empty for one with
// no name to show.
func providerBadgeLabel(kind appaccount.ProviderKind) string {
	switch kind {
	case appaccount.ProviderMicrosoftGraph:
		return "Microsoft 365"
	case appaccount.ProviderExchangeEws:
		return "Exchange Server"
	default:
		return ""
	}
}

func buildProviderBadge(label string) {
	p := theme.Of()
	ui.Row().Key("provider-badge").
		Style(
			s.Height(theme.Length(providerBadgeSize)), s.NoShrink(true), s.Align(s.Center),
			s.Padding(0, theme.SpaceS), s.Radius(theme.RadiusPill), s.Background(p.Active),
		).
		Children(func() {
			ui.Text(label).Style(s.FontSize(theme.Micro), s.FontWeight(s.Medium), s.TextColor(p.TextMuted), s.SingleLine(true))
		})
}

// accountAddress is the address the account signs in with, or empty when the
// label already is it.
func accountAddress(acc appaccount.ConnectedAccount) string {
	profile := acc.Profile
	address := profile.UserPrincipalName()
	if mailbox, ok := profile.Mailbox().Get(); ok {
		address = mailbox.Address()
	}
	if address == profile.Label() {
		return ""
	}
	return address
}

// limitedAccess is an account that cannot write to its mail or its calendar,
// which the person may need to fix.
func limitedAccess(caps domainaccount.Capabilities) bool {
	return caps.Mail().IsReadOnly() || caps.Calendar().IsReadOnly()
}

func (v *View) buildAccountRow(acc *appaccount.ConnectedAccount) {
	label := acc.Profile.Label()
	address := accountAddress(*acc)
	buildCardRow(theme.SpaceM,
		func() { components.Avatar(label, theme.AvatarLarge) },
		func() {
			ui.Row().Style(s.Align(s.Center), s.Gap(theme.SpaceS)).Children(func() {
				cardTitle(label).Style(s.SingleLine(true), s.MinWidth(0))
				if badge := providerBadgeLabel(acc.ProviderKind); badge != "" {
					buildProviderBadge(badge)
				}
			})
			if address != "" {
				cardCaption(address).Style(s.SingleLine(true))
			}
		},
		func() {
			ui.Show(live(v, func() bool { return v.signOutLabel() != "" }), func() {
				ui.Button(live(v, v.signOutLabel)).Key("sign-out").
					Style(quietPill()...).
					Disabled(live(v, func() bool { return v.workspaceOpening || v.busy })).
					OnClick(v.AskSignOut)
			})
		})
}

func (v *View) buildProviderCard(spec providerCardSpec) {
	components.InsetGroup(components.InsetGroupSpec{
		ID:    spec.id,
		Label: spec.title,
		Glass: true,
		Rows: live(v, func() []components.InsetRow {
			rows := []components.InsetRow{{ID: "provider", Build: func() {
				buildCardRow(theme.SpaceS+2, spec.tile, func() {
					cardTitle(spec.title)
					caption := cardCaption(spec.subtitle)
					if spec.running {
						caption.Role(ui.RoleStatus)
					}
				}, spec.action)
			}}}
			if spec.notices != nil {
				rows = append(rows, v.noticeRows(spec.notices)...)
			}
			return rows
		}),
	})
}

type providerCardSpec struct {
	id, title, subtitle string
	tile, action        func()
	// notices is what the card says about its last attempt.
	notices func() []notice
	// running makes the subtitle a status, for work that goes on and ends.
	running bool
}

func microsoftTile() {
	p := theme.Of()
	components.IconTile(icons.Envelope, p.AccentSoft, p.Folder.Inbox)
}

func exchangeTile() {
	p := theme.Of()
	components.IconTile(icons.Server, p.Folder.Archive.Alpha(tileOpacity), p.Folder.Archive)
}

func (v *View) buildMicrosoft365Card() {
	var action func()
	if v.services.Microsoft365SetupIssue == SetupIssueNone {
		action = func() {
			ui.Button("Sign in").Key("connect-account").
				Label("Sign in to Microsoft 365").
				Style(quietPill()...).
				Disabled(live(v, v.connectUnavailable)).
				OnClick(v.ConnectMicrosoft365)
		}
	}
	v.buildProviderCard(providerCardSpec{
		id: "microsoft365-provider", title: "Microsoft 365", subtitle: "Work, school or Outlook.com",
		tile: microsoftTile, action: action,
		notices: func() []notice { return v.providerNotices(appaccount.ProviderMicrosoftGraph) },
	})
}

func (v *View) buildExchangeEwsCard() {
	v.buildProviderCard(providerCardSpec{
		id: "exchange-ews-provider", title: "Exchange Server", subtitle: "Your organization's own server",
		tile:    exchangeTile,
		notices: func() []notice { return v.providerNotices(appaccount.ProviderExchangeEws) },
		action: func() {
			ui.Button("Connect").Key("connect-exchange-ews").
				Label("Connect Exchange Server…").
				Style(quietPill()...).
				Disabled(live(v, v.connectUnavailable)).
				OnClick(v.OpenEwsForm)
		},
	})
}

func (v *View) buildPermissionReviewCard() {
	header := components.InsetRow{ID: "header", Build: func() {
		buildCardRow(theme.SpaceS+2, func() {
			p := theme.Of()
			components.IconTile(icons.Shield, p.AccentSoft, p.Folder.Inbox)
		}, func() { cardTitle("Permissions").Style(s.FontWeight(s.Medium)) }, func() {
			ui.Show(live(v, v.canStartPermissionReview), func() {
				ui.Button("Review").Key("review-app-permissions").
					Label("Review sign-in permissions").
					Tooltip("Review sign-in permissions").
					Style(quietPill()...).
					Disabled(live(v, func() bool { return v.workspaceOpening || v.busy })).
					OnClick(func() { v.PreparePermissionReview(appaccount.PermissionCurrent) })
			})
		})
	}}
	review := components.InsetRow{ID: "review", Build: v.buildPermissionDisclosure}
	components.InsetGroup(components.InsetGroupSpec{
		ID:    "account-permissions",
		Label: "Permissions",
		Glass: true,
		Rows: live(v, func() []components.InsetRow {
			rows := []components.InsetRow{header}
			if v.status.Kind == StatusReauthorizing || v.status.Kind == StatusCancellingReauthorization {
				return append(rows, components.InsetRow{ID: "waiting", Build: v.buildReviewWaitingRow})
			}
			rows = append(rows, v.noticeRows(v.permissionNotices)...)
			if v.pendingPermissionReview != nil {
				rows = append(rows, review)
			}
			return rows
		}),
	})
}

// canStartPermissionReview is false while a review is asked for or runs, so
// Review is not there to press twice.
func (v *View) canStartPermissionReview() bool {
	return v.pendingPermissionReview == nil &&
		(v.status.Kind == StatusConnected || v.status.Kind == StatusReauthorizationFailed)
}

// buildReviewWaitingRow says that Microsoft holds the review, with Cancel while
// the browser can still be left. After Cancel the line says it is finishing and
// nothing can be pressed.
func (v *View) buildReviewWaitingRow() {
	ui.Row().Key("row").Style(s.Align(s.Center), s.Gap(theme.SpaceM), s.Padding(theme.SpaceM, theme.SpaceL)).Children(func() {
		ui.Column().Style(s.Grow(1), s.Shrink(1), s.MinWidth(0)).Children(func() {
			components.StatusLine(func() components.StatusLineSpec {
				if notices := v.permissionNotices(); len(notices) > 0 {
					return notices[0].spec()
				}
				return components.StatusLineSpec{ID: "status"}
			})
		})
		ui.Show(live(v, func() bool { return v.status.Kind == StatusReauthorizing }), func() {
			ui.Button("Cancel").Key("cancel-permission-update").
				Label("Cancel permission review").
				Style(quietPill()...).
				OnClick(v.CancelReauthorization)
		})
	})
}

func (v *View) buildEwsFormCard(f *EwsFormState) {
	disabled := live(v, func() bool { return v.ewsInputsDisabled(f) })
	ui.Form(func() {
		components.InsetGroup(components.InsetGroupSpec{
			ID:    "exchange-ews-form",
			Label: "Exchange Server",
			Glass: true,
			Rows: components.Fixed([]components.InsetRow{
				{ID: "header", Build: func() {
					buildCardRow(theme.SpaceS+2, exchangeTile, func() { cardTitle("Exchange Server") }, nil)
				}},
				{ID: "fields", Build: func() { v.buildEwsFields(f, disabled) }},
			}),
		})
	}).Key("ews-form")
}

func (v *View) buildEwsFields(f *EwsFormState, disabled func() bool) {
	ui.Column().Key("field").Style(s.Padding(theme.SpaceL), s.Gap(formGap), s.NoShrink(true)).Children(func() {
		v.buildEwsMailboxField(f, disabled)
		v.buildEwsAuthScheme(f, disabled)
		ui.Row().Style(s.Width(s.Fill), s.Gap(theme.SpaceM), s.NoShrink(true)).Children(func() {
			ui.Column().Style(s.Grow(1), s.Basis(0), s.MinWidth(0)).Children(func() { v.buildEwsUsernameField(f, disabled) })
			ui.Column().Style(s.Grow(1), s.Basis(0), s.MinWidth(0)).Children(func() { v.buildEwsPasswordField(f, disabled) })
		})
		v.buildEwsMailServerField(f, disabled)
		v.buildEwsAdvanced(f, disabled)
		v.buildEwsFormNotice(f)
		v.buildEwsFormActions(f, disabled)
	})
}

// labelledField puts the label above its input, as the design does.
func labelledField(label, optional string, build func()) {
	p := theme.Of()
	ui.Column().Style(s.Width(s.Fill), s.Gap(fieldGap), s.NoShrink(true)).Children(func() {
		ui.Row().Style(s.Gap(theme.SpaceXS), s.NoShrink(true)).Children(func() {
			ui.Text(label).Style(s.FontSize(theme.Label), s.FontWeight(s.Medium), s.TextColor(p.TextMuted))
			if optional != "" {
				ui.Text(optional).Style(s.FontSize(theme.Label), s.TextColor(p.TextSubtle))
			}
		})
		build()
	})
}

// inputLook is the white input of the Exchange form.
func inputLook() s.Attr {
	p := theme.Of()
	return s.Of(
		s.Width(s.Fill), s.Height(theme.Length(inputHeight)), s.Background(p.Input),
		s.BorderWidth(1), s.BorderColor(p.ControlBorder), s.Radius(inputRadius), s.Padding(0, theme.SpaceM),
	)
}

func (v *View) ewsInputsDisabled(f *EwsFormState) bool {
	return v.busy ||
		v.status.Kind == StatusConnecting ||
		v.status.Kind == StatusCancellingConnect ||
		f.DiscoveryStatus.isBusy() ||
		f.DiscoveryStatus.isConfirming()
}

func (v *View) buildEwsFormActions(f *EwsFormState, disabled func() bool) {
	label := live(v, func() string {
		if v.status.Kind == StatusConnecting || f.DiscoveryStatus == DiscoverySearching {
			return "Connecting…"
		}
		return "Connect"
	})
	ui.Row().Style(s.Gap(theme.SpaceS), s.Justify(s.End), s.Align(s.Center)).Children(func() {
		components.DialogCancelButton("Cancel").Key("cancel-ews-form").
			OnClick(v.CancelEwsForm)
		// The design pads Connect by 20 inside its border, MyGo draws it outside.
		components.PaneAction(components.PaneActionSpec{
			ID:       "submit-ews-connection",
			Label:    label,
			Compact:  true,
			Disabled: disabled,
			OnClick:  v.ConnectEws,
		}).Style(s.Padding(0, theme.Space5-1))
	})
}
