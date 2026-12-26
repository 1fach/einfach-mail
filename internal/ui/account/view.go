package account

import (
	"errors"
	"fmt"
	"strings"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	appaccount "einfach-mail/internal/application/account"
	appshared "einfach-mail/internal/application/shared"
	"einfach-mail/internal/ui/components"

	"einfach-mail/internal/ui/theme"
)

var ewsAuthSchemes = []struct {
	scheme appaccount.EwsAuthScheme
	label  string
}{
	{appaccount.EwsAuthBasic, "Basic"},
	{appaccount.EwsAuthNTLM, "NTLM"},
	{appaccount.EwsAuthBearer, "Bearer"},
}

func (v *View) Build() {
	components.Page(components.PageSpec{
		ID:          "account-page",
		Title:       "Accounts",
		Description: v.HeaderDescription,
	}, v.BuildBody)
}

// HeaderDescription follows the view when a binding calls it.
func (v *View) HeaderDescription() string {
	v.rev.Follow()
	return v.headerDescription()
}

// BuildBody builds the Accounts content without a page frame so a host such as
// Settings can embed it in its own scroll container.
func (v *View) BuildBody() {
	v.attach()
	// The body goes when Settings closes or shows another section. Nothing it
	// asked is left to open later.
	ui.OnCleanup(v.DeclineRemoval)
	ui.DynamicOn(components.Derive(&v.rev, v.shownAccount).Get, v.buildAccountDetails)
	ui.DynamicOn(components.Derive(&v.rev, v.primaryArea).Get, v.buildPrimaryArea)
	v.buildDiscoveryConfirmationDialog()
	v.buildEndpointConfirmationDialog()
	v.buildRemovalDialog()
}

func (v *View) shownAccount() *appaccount.ConnectedAccount {
	if _, ok := v.status.connectedAccount(); !ok {
		return nil
	}
	return v.status.Account
}

func (v *View) buildAccountDetails(acc *appaccount.ConnectedAccount) {
	if acc == nil {
		return
	}
	caps := acc.Profile.Capabilities()
	components.InsetGroup(components.InsetGroupSpec{
		ID:    "connected-account",
		Label: acc.Profile.Label(),
		Glass: true,
		Rows: live(v, func() []components.InsetRow {
			rows := []components.InsetRow{{ID: "identity", Build: func() { v.buildAccountRow(acc) }}}
			rows = append(rows, v.noticeRows(v.accountNotices)...)
			if limitedAccess(caps) {
				rows = append(rows, noteRow("access", MailAccessSummary(caps.Mail())+" "+CalendarActionsSummary(caps.Calendar())))
			}
			return rows
		}),
	})
	ui.Show(live(v, v.canReviewPermissions), v.buildPermissionReviewCard)
}

// noteRow is a caption under the account, for what the person must know or do.
func noteRow(id, text string) components.InsetRow {
	return components.InsetRow{ID: id, Build: func() {
		ui.Column().Key("row").Style(s.Padding(theme.SpaceS+2, theme.SpaceL)).Children(func() { cardCaption(text) })
	}}
}

// canReviewPermissions is for every account that can review its permissions.
// The app does not know which scopes were granted, so it cannot tell when one is
// missing, and the card is where a person turns one on.
func (v *View) canReviewPermissions() bool {
	profile, ok := v.status.connectedProfile()
	return ok &&
		(v.status.Kind == StatusConnected || v.status.Kind == StatusReauthorizationFailed ||
			v.status.Kind == StatusReauthorizing || v.status.Kind == StatusCancellingReauthorization) &&
		profile.Capabilities().CanReviewWritePermission()
}

func (v *View) signOutLabel() string {
	switch v.status.Kind {
	case StatusConnected, StatusReauthorizationFailed:
		if v.pendingPermissionReview == nil {
			return "Sign out"
		}
		return ""
	case StatusSignOutFailed:
		return "Retry sign out"
	case StatusFailed:
		if v.status.SavedCredentialState != CredentialMayExist {
			return ""
		}
		if errorsIsIdentityLock(v.status.Error) {
			return ""
		}
		return "Remove saved sign-in"
	default:
		return ""
	}
}

func errorsIsIdentityLock(err error) bool {
	return errors.Is(err, appaccount.ErrSavedAccountIdentityUnavailable) ||
		errors.Is(err, appshared.ErrAccountMismatch)
}

func (v *View) buildPermissionDisclosure() {
	ui.Column().Key("permission-review-disclosure").
		Role(ui.RoleAlert).
		Style(s.Gap(theme.SpaceM), s.Padding(theme.SpaceM, theme.SpaceL)).
		Children(func() {
			ui.Text(live(v, func() string {
				if v.pendingPermissionReview == nil {
					return ""
				}
				return PermissionReviewDisclosure(*v.pendingPermissionReview)
			}))
			ui.Row().Style(s.Gap(theme.SpaceS), s.Justify(s.End)).Children(func() {
				ui.Button("Cancel").Key("cancel-permission-review").
					Disabled(live(v, func() bool { return v.busy })).
					OnClick(v.CancelPermissionReview)
				ui.PrimaryButton("Continue to Microsoft").Key("continue-permission-review").
					Disabled(live(v, func() bool { return v.busy || v.workspaceOpening })).
					OnClick(v.ContinuePermissionReview)
			})
		})
}

type areaKind int

const (
	areaNone areaKind = iota
	areaProgress
	areaConnecting
	areaRestoreRetry
	areaProviders
	areaExchangeForm
)

// primaryArea is built anew when its value changes, and otherwise keeps its
// elements and focus.
type primaryArea struct {
	kind     areaKind
	progress string
	// provider and cancelling describe a connection that runs. Cancel stops
	// waiting for the browser, and then nothing can be pressed until it ends.
	provider   appaccount.ProviderKind
	cancelling bool
	// formSession tells one opening of the Exchange Server form from another.
	formSession uint64
}

func (v *View) primaryArea() primaryArea {
	switch v.status.Kind {
	case StatusRestoring:
		return primaryArea{kind: areaProgress, progress: "Checking for a saved account…"}
	case StatusSigningOut:
		if v.status.Account != nil {
			return primaryArea{}
		}
		return primaryArea{kind: areaProgress, progress: "Removing saved sign-in…"}
	case StatusCancellingConnect:
		return primaryArea{kind: areaConnecting, provider: v.status.Provider, cancelling: true}
	case StatusConnecting:
		return primaryArea{kind: areaConnecting, provider: v.status.Provider}
	case StatusFailed:
		if v.status.SavedCredentialState == CredentialMayExist {
			return primaryArea{kind: areaRestoreRetry}
		}
		return v.disconnectedArea()
	case StatusDisconnected:
		return v.disconnectedArea()
	default:
		return primaryArea{}
	}
}

func (v *View) disconnectedArea() primaryArea {
	if v.ewsForm != nil {
		return primaryArea{kind: areaExchangeForm, formSession: v.ewsForm.secretSession}
	}
	return primaryArea{kind: areaProviders}
}

func (v *View) buildPrimaryArea(area primaryArea) {
	switch area.kind {
	case areaProgress:
		buildProgressCard(area.progress)
	case areaConnecting:
		v.buildConnectingCard(area)
	case areaRestoreRetry:
		v.buildRestoreCard()
	case areaProviders:
		v.buildProviders()
	case areaExchangeForm:
		v.buildProviderStack("ews-form-area", func() { v.buildEwsFormCard(v.ewsForm) })
	}
}

// buildProgressCard is a card that only says what the app is doing.
func buildProgressCard(message string) {
	components.InsetGroup(components.InsetGroupSpec{
		ID:    "account-progress",
		Label: message,
		Glass: true,
		Rows: components.Fixed([]components.InsetRow{{ID: "progress", Build: func() {
			ui.Column().Key("row").Style(s.Padding(theme.SpaceM, theme.SpaceL)).Children(func() {
				components.StatusLine(components.Fixed(progress("progress", message).spec()))
			})
		}}}),
	})
}

// buildConnectingCard is the card of the provider being signed in to, with the
// ring and Cancel in the place of its button. The other provider stays hidden
// until the attempt ends.
func (v *View) buildConnectingCard(area primaryArea) {
	title, tile, id := "Microsoft 365", microsoftTile, "microsoft365-provider"
	if area.provider == appaccount.ProviderExchangeEws {
		title, tile, id = "Exchange Server", exchangeTile, "exchange-ews-provider"
	}
	subtitle := "Connecting to account…"
	if area.cancelling {
		subtitle = "Finishing sign-in…"
	}
	v.buildProviderCard(providerCardSpec{
		id: id, title: title, subtitle: subtitle, tile: tile, running: true,
		action: func() {
			ui.Spinner().Label("In progress").Style(
				s.Width(theme.Length(theme.IconS)), s.Height(theme.Length(theme.IconS)),
				s.TextColor(theme.Of().TextSubtle), s.Margin(0, theme.SpaceM, 0, 0),
			)
			if !area.cancelling {
				ui.Button("Cancel").Key("cancel-sign-in").
					Label("Cancel sign-in").
					Style(components.QuietPill()...).
					OnClick(v.CancelConnect)
			}
		},
	})
}

// buildRestoreCard says why the saved sign-in could not be restored, and offers
// Retry and, unless the app cannot tell whose sign-in it is, Remove.
func (v *View) buildRestoreCard() {
	busy := live(v, func() bool { return v.busy })
	notices := func() []notice {
		v.rev.Follow()
		var found []notice
		if v.status.Kind == StatusFailed {
			found = append(found, failure("restore", OperationErrorMessage(v.status.Error)))
		}
		if v.cacheRemovalError != nil {
			found = append(found, failure("cache-removal", CacheRemovalErrorMessage(v.cacheRemovalError)))
		}
		return found
	}
	components.InsetGroup(components.InsetGroupSpec{
		ID:    "account-restore",
		Label: "Saved sign-in",
		Glass: true,
		Rows: components.Fixed([]components.InsetRow{{ID: "restore", Build: func() {
			ui.Column().Key("row").Style(s.Padding(theme.SpaceM, theme.SpaceL), s.Gap(theme.SpaceM)).Children(func() {
				ui.Column().Style(s.Gap(theme.SpaceS)).Children(func() {
					v.buildNoticeLines(notices)
				})
				ui.Row().Style(s.Gap(theme.SpaceS), s.Justify(s.End)).Children(func() {
					ui.Show(live(v, func() bool { return v.signOutLabel() != "" }), func() {
						components.DialogCancelButton("Remove saved sign-in").Key("remove-saved-sign-in").
							Style(dangerText()).
							Disabled(busy).
							OnClick(v.AskSignOut)
					})
					components.DialogPrimaryButton("Retry").Key("retry-account-restore").
						Label("Retry account restore").
						Disabled(busy).
						OnClick(v.StartRestore)
				})
			})
		}}}),
	})
}

func (v *View) buildProviders() {
	v.buildProviderStack("account-providers", v.buildExchangeEwsCard)
}

// buildProviderStack keeps the Microsoft 365 card first. Exchange Server
// follows, as a card or its form.
func (v *View) buildProviderStack(key string, exchange func()) {
	ui.Column().Key(key).Style(s.Gap(theme.SpaceL)).Children(func() {
		v.buildMicrosoft365Card()
		exchange()
	})
}

func (v *View) connectUnavailable() bool { return v.busy || v.services.Workflow == nil }

func (v *View) ewsTextInput(value *ui.Signal[string], store func(text string)) *ui.TextInputElement {
	input := ui.TextInput(value)
	input.Style(inputLook())
	input.OnChange(func() { v.commit(func() { store(value.Peek()) }) })
	return input
}

func (v *View) buildEwsMailboxField(f *EwsFormState, disabled func() bool) {
	labelledField("Mailbox address", "", func() {
		v.ewsTextInput(f.inputs.mailbox, func(text string) {
			f.MailboxAddress = text
			f.mailboxEdited()
		}).
			Placeholder("name@example.com").
			Key("ews-mailbox").
			Label("Mailbox address").
			Disabled(disabled)
	})
}

func (v *View) buildEwsAuthScheme(f *EwsFormState, disabled func() bool) {
	labelledField("Auth scheme", "", func() {
		components.PillSegmented(components.PillSegmentedSpec{
			ID:           "ews-auth-scheme",
			Label:        "Auth scheme",
			Hug:          true,
			Roomy:        true,
			SegmentWidth: authSegmentWidth,
			Selected:     f.inputs.authScheme,
			Segments: func() []components.PillSegment {
				off := disabled()
				segments := make([]components.PillSegment, len(ewsAuthSchemes))
				for i, opt := range ewsAuthSchemes {
					segments[i] = components.PillSegment{Label: opt.label, Disabled: off}
				}
				return segments
			},
		}).OnChange(func() {
			v.commit(func() { v.chooseEwsAuthScheme(f, ewsAuthSchemes[f.inputs.authScheme.Peek()].scheme) })
		})
	})
}

func ewsAuthIndex(scheme appaccount.EwsAuthScheme) int {
	for i, opt := range ewsAuthSchemes {
		if opt.scheme == scheme {
			return i
		}
	}
	return 0
}

func (v *View) buildEwsUsernameField(f *EwsFormState, disabled func() bool) {
	labelledField("Username", "", func() {
		v.ewsTextInput(f.inputs.username, func(text string) {
			f.Username = text
			f.usernameEdited()
		}).
			Placeholder("name@example.com or DOMAIN\\username").
			Key("ews-username").
			Label("Username").
			Disabled(disabled)
	})
}

func (v *View) buildEwsPasswordField(f *EwsFormState, disabled func() bool) {
	labelledField("Password", "", func() {
		v.ewsTextInput(f.inputs.password, func(text string) { f.Password = text }).
			Password(true).
			Key(fmt.Sprintf("ews-password-%d", f.secretSession)).
			Label("Password").
			Disabled(disabled)
	})
}

func (v *View) buildEwsMailServerField(f *EwsFormState, disabled func() bool) {
	refused := live(v, func() bool { return f.MailServerError != "" })
	hint := live(v, func() string { return mailServerHint(f.MailServer) })
	labelledField("Mail server", "(optional)", func() {
		v.ewsTextInput(f.inputs.mailServer, func(text string) {
			f.MailServer = text
			f.mailServerEdited()
		}).
			Placeholder("mail.example.com").
			Key("ews-mail-server").
			Label("Mail server (optional)").
			Style(s.When(refused, s.BorderColor(theme.Of().Danger.Base))).
			Disabled(disabled)
		ui.Show(func() bool { return !refused() && hint() != "" }, func() {
			ui.Text(hint).Key("ews-mail-server-hint").
				Style(s.FontSize(theme.Caption), s.TextColor(theme.Of().TextSubtle))
		})
		ui.Show(refused, func() {
			ui.Text(live(v, func() string { return f.MailServerError })).Key("ews-mail-server-error").
				Role(ui.RoleAlert).
				Style(s.FontSize(theme.Caption), dangerText())
		})
	})
}

func (v *View) buildEwsAdvanced(f *EwsFormState, disabled func() bool) {
	muted := s.Of(s.FontSize(theme.Caption), s.TextColor(theme.Of().TextSubtle))
	ui.Collapsible("Advanced", f.inputs.advancedOpen, func() {
		ui.Column().Style(s.Gap(fieldGap), s.Margin(advancedPanelLead, 0, -advancedPanelTail, -advancedIndent)).Children(func() {
			ui.Show(live(v, func() bool { return f.DiscoveredEndpoint != "" }), func() {
				ui.Text(live(v, func() string { return "Server found: " + f.DiscoveredEndpoint })).
					Key("ews-discovered-endpoint").
					Style(muted)
			})
			labelledField("Server URL", "(optional)", func() {
				v.ewsTextInput(f.inputs.manualEndpoint, func(text string) {
					f.ManualEndpoint = text
					f.discoveryInputEdited()
				}).
					Placeholder("https://mail.example.com/EWS/Exchange.asmx").
					Key("ews-endpoint").
					Label("Server URL (optional)").
					Disabled(disabled)
			})
			ui.Text("Only needed if your server can't be found automatically.").Key("ews-endpoint-help").
				Style(muted)
		})
	}).Key("ews-advanced").
		Style(
			s.BorderWidth(1, 0, 0, 0), s.BorderColor(theme.Of().Divider),
			s.Padding(theme.SpaceS, 0, advancedRowRest, 0),
			// An open panel brings its own space below, so the row's rest stays
			// for the closed row only.
			s.When(f.inputs.advancedOpen.Get, s.PaddingBottom(0)),
		).
		OnChange(func() {
			v.commit(func() { f.AdvancedOpen = f.inputs.advancedOpen.Peek() })
		})
}

// buildEwsFormNotice says in the form what the search found or why the server
// refused, above the buttons.
func (v *View) buildEwsFormNotice(f *EwsFormState) {
	read := func() []notice { return v.formNotice(f) }
	ui.Show(func() bool { return len(read()) > 0 }, func() {
		components.StatusLine(func() components.StatusLineSpec {
			if notices := read(); len(notices) > 0 {
				return notices[0].spec()
			}
			return components.StatusLineSpec{ID: "status"}
		})
	})
}

// discoveryRuns is the question before Autodiscover contacts another
// destination. The destination is strong so a lookalike stands out.
func discoveryRuns(conf *appaccount.ExchangeEwsDiscoveryConfirmation) []components.Run {
	mailbox, destination := conf.MailboxAddress(), conf.Destination()
	if conf.SendsCredentials() {
		return []components.Run{
			components.Plain("Allow Autodiscover to contact "), components.Strong(destination),
			components.Plain(" with " + mailbox + " and your sign-in credentials if requested?"),
		}
	}
	return []components.Run{
		components.Plain("Send " + mailbox + " to "), components.Strong(destination),
		components.Plain(" to continue Autodiscover?"),
	}
}

// endpointRuns is the question before connecting to an endpoint on an unapproved
// origin. The endpoint is strong so a lookalike stands out.
func endpointRuns(endpoint, mailbox string, scheme appaccount.EwsAuthScheme) []components.Run {
	lead := []components.Run{components.Plain("Allow Einfach Mail to connect to "), components.Strong(endpoint)}
	if scheme == appaccount.EwsAuthBearer {
		return append(lead, components.Plain(" for "+mailbox+"?"))
	}
	return append(lead, components.Plain(" with "+mailbox+" and your sign-in credentials?"))
}

// buildDiscoveryConfirmationDialog asks before Autodiscover contacts another
// destination. Escape or a press outside declines.
func (v *View) buildDiscoveryConfirmationDialog() {
	ui.DialogFor(v.destinationPrompt, func(conf *appaccount.ExchangeEwsDiscoveryConfirmation, panel ui.Element) {
		components.ConfirmPanel(panel).Key("ews-autodiscover-modal")
		components.DialogHeading("Confirm Autodiscover destination")
		components.Sentence(discoveryRuns(conf)...).Style(components.DialogBodyLook())
		components.DialogButtons(func() {
			components.DialogCancelButton("Cancel").Key("cancel-ews-discovery").
				OnClick(v.CancelEwsDiscovery)
			components.DialogPrimaryButton("Approve").Key("continue-ews-discovery").
				AutoFocus().
				OnClick(v.ApproveEwsDiscovery)
		})
	})
	// A no-op unless the dialog was dismissed while the state still waits.
	ui.Watch(v.destinationPrompt.Get, func(shown, _ *appaccount.ExchangeEwsDiscoveryConfirmation) {
		if shown == nil {
			v.CancelEwsDiscovery()
		}
	})
}

// buildEndpointConfirmationDialog asks before connecting to an endpoint on an
// unapproved origin. Enter, Escape or a press outside declines.
func (v *View) buildEndpointConfirmationDialog() {
	ui.DialogFor(v.endpointPrompt, func(endpoint string, panel ui.Element) {
		f := v.ewsForm
		components.ConfirmPanel(panel).Key("ews-endpoint-confirm-modal")
		components.DialogHeading("Confirm Exchange Server endpoint")
		mailbox := strings.TrimSpace(f.MailboxAddress)
		components.Sentence(endpointRuns(endpoint, mailbox, f.AuthScheme)...).Style(components.DialogBodyLook())
		components.DialogButtons(func() {
			components.DialogCancelButton("Cancel").Key("cancel-ews-endpoint-confirm").
				AutoFocus().
				OnClick(v.CancelEwsEndpointConfirmation)
			components.DialogPrimaryButton("Connect").Key("confirm-ews-endpoint").
				OnClick(v.ApproveEwsEndpointConfirmation)
		})
	})
	ui.Watch(v.endpointPrompt.Get, func(shown, _ string) {
		if shown == "" {
			v.CancelEwsEndpointConfirmation()
		}
	})
}

// dangerText is the look of an action that removes something: the red text of
// the app's danger color on a normal button.
func dangerText() s.Attr {
	return s.TextColor(theme.Of().Danger.Base)
}

func (v *View) headerDescription() string {
	if v.ewsForm != nil {
		return "Fill in the Exchange Server form below, or sign in with Microsoft 365."
	}
	switch v.status.Kind {
	case StatusFailed:
		if v.status.SavedCredentialState == CredentialMayExist {
			if errorsIsIdentityLock(v.status.Error) {
				return "Retry account restore before removing or replacing the saved sign-in."
			}
			return "Restore or remove the saved sign-in before connecting another account."
		}
	case StatusRestoring:
		return "Checking for a saved account."
	case StatusConnecting:
		return "Connection is in progress. Cancel it below if needed."
	case StatusCancellingConnect:
		return "Connection cancellation is finishing. Wait before starting another sign-in."
	case StatusSigningOut:
		if v.status.Account != nil {
			return "Sign-out is in progress. Account details remain visible until it finishes."
		}
		return "Saved sign-in removal is in progress. Wait before connecting another account."
	case StatusSignOutFailed:
		return "Sign-out needs attention. Retry it below."
	case StatusConnected, StatusReauthorizing, StatusCancellingReauthorization, StatusReauthorizationFailed:
		return "Manage the active account, review permissions, or sign out."
	}
	return "Choose Microsoft 365 or Exchange Server to connect an account."
}
