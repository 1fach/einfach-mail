package account

import (
	"errors"
	"fmt"

	"github.com/egoist/mygo/ui"

	appaccount "einfach-mail/internal/application/account"
	appshared "einfach-mail/internal/application/shared"
	"einfach-mail/internal/ui/components"
	"einfach-mail/internal/ui/theme"
)

var (
	mailIcon = ui.MustParseSVG([]byte(
		`<svg xmlns="http://www.w3.org/2000/svg" viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="2" stroke-linecap="round" stroke-linejoin="round">` +
			`<rect width="20" height="16" x="2" y="4" rx="2"/><path d="m22 7-8.97 5.7a1.94 1.94 0 0 1-2.06 0L2 7"/>` +
			`</svg>`,
	))
	serverIcon = ui.MustParseSVG([]byte(
		`<svg xmlns="http://www.w3.org/2000/svg" viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="2" stroke-linecap="round" stroke-linejoin="round">` +
			`<rect width="20" height="8" x="2" y="2" rx="2" ry="2"/><rect width="20" height="8" x="2" y="14" rx="2" ry="2"/>` +
			`<line x1="6" x2="6.01" y1="6" y2="6"/><line x1="6" x2="6.01" y1="18" y2="18"/>` +
			`</svg>`,
	))
	permissionsIcon = ui.MustParseSVG([]byte(
		`<svg xmlns="http://www.w3.org/2000/svg" viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="2" stroke-linecap="round" stroke-linejoin="round">` +
			`<path d="M12 22s8-4 8-10V5l-8-3-8 3v7c0 6 8 10 8 10"/>` +
			`</svg>`,
	))
)

var ewsAuthSchemes = []struct {
	scheme appaccount.EwsAuthScheme
	label  string
}{
	{appaccount.EwsAuthNTLM, "NTLM"},
	{appaccount.EwsAuthBasic, "Basic"},
	{appaccount.EwsAuthBearer, "Bearer"},
}

// Build renders the standalone Accounts page.
func (v *View) Build(c *ui.Context, _ components.NavigationMode) {
	v.captureServices(c)
	v.flushUpdates()

	components.Page(c, components.PageSpec{
		ID:          "account-page",
		Title:       "Accounts",
		Description: v.headerDescription(),
	}, func() { v.buildBody(c) })
}

// HeaderDescription returns the status line shown under the Accounts heading.
// It applies queued background updates first so a host that reads it before
// BuildBody still sees current state.
func (v *View) HeaderDescription() string {
	v.flushUpdates()
	return v.headerDescription()
}

// BuildBody renders the Accounts content without a page frame so a host such
// as Settings can embed it in its own scroll container.
func (v *View) BuildBody(c *ui.Context) {
	v.captureServices(c)
	v.flushUpdates()
	v.buildBody(c)
}

func (v *View) buildBody(c *ui.Context) {
	v.buildStatusBanner(c)
	if v.cacheRemovalError != nil {
		components.InfoBar(c, components.InfoBarSpec{
			ID:              "account-cache-removal-error",
			Tone:            theme.ToneError,
			Message:         CacheRemovalErrorMessage(v.cacheRemovalError),
			Alert:           true,
			AccessibleLabel: CacheRemovalErrorMessage(v.cacheRemovalError),
		})
	}
	v.buildAccountDetails(c)
	v.buildPrimaryArea(c)
	v.buildDiscoveryConfirmationModal(c)
}

func (v *View) buildStatusBanner(c *ui.Context) {
	label, message, tone, alert, show := v.statusBannerSpec()
	if !show {
		return
	}
	components.InfoBar(c, components.InfoBarSpec{
		ID:              "account-status",
		Tone:            tone,
		Message:         message,
		Alert:           alert,
		AccessibleLabel: label,
	})
}

func (v *View) statusBannerSpec() (label, message string, tone theme.Tone, alert, show bool) {
	switch v.status.Kind {
	case StatusRestoring:
		return "Checking for a saved account", "Checking for a saved account…", theme.ToneInfo, false, true
	case StatusDisconnected:
		return "Not connected", "No account is connected.", theme.ToneInfo, false, true
	case StatusConnecting:
		return "Connecting to account", "Connecting to account…", theme.ToneInfo, false, true
	case StatusCancellingConnect:
		return "Finishing account connection", "Finishing connection…", theme.ToneInfo, false, true
	case StatusSigningOut:
		return "Removing saved sign-in", "Removing saved sign-in…", theme.ToneInfo, false, true
	case StatusSignOutFailed:
		msg := OperationErrorMessage(v.status.Error)
		return msg, msg, theme.ToneError, true, true
	case StatusReauthorizing:
		return "Reviewing Microsoft permissions", "Waiting for Microsoft permission review in your browser…", theme.ToneInfo, false, true
	case StatusCancellingReauthorization:
		return "Finishing Microsoft permission review", "Finishing permission review…", theme.ToneInfo, false, true
	case StatusReauthorizationFailed:
		msg := ReauthorizationErrorMessage(v.status.Error)
		return msg, msg, theme.ToneError, true, true
	case StatusFailed:
		msg := OperationErrorMessage(v.status.Error)
		return msg, msg, theme.ToneError, true, true
	default:
		return "", "", theme.ToneInfo, false, false
	}
}

func (v *View) buildAccountDetails(c *ui.Context) {
	acc, ok := v.status.connectedAccount()
	if !ok {
		return
	}
	p := theme.Of(c)
	profile := acc.Profile
	label := profile.Label()
	caps := profile.Capabilities()

	var rows []func()
	rows = append(rows,
		func() { ui.Text(c, "Provider: "+providerLabel(acc.ProviderKind)) },
		func() { ui.Text(c, MailAccessSummary(caps.Mail())) },
		func() { ui.Text(c, CalendarActionsSummary(caps.Calendar())) },
		func() {
			ui.Text(c, "Signing out removes the saved sign-in and encrypted account cache from this device.").
				FontSize(theme.Caption(c)).
				TextColor(p.TextMuted)
		},
	)

	var trailing func()
	if signOutText := v.signOutLabel(); signOutText != "" {
		trailing = func() {
			dangerButton(c, "sign-out", signOutText, p).
				Bind(&v.signOutFocus).
				Disabled(v.workspaceOpening || v.busy).
				OnClick(v.RequestSignOut)
		}
	}

	components.SettingsCard(c, components.SettingsCardSpec{
		ID:          "connected-account",
		Title:       label,
		Description: v.connectedAccountDescription(acc),
		Leading:     func() { ui.Avatar(c, label, nil) },
		Trailing:    trailing,
		Rows:        rows,
	})

	canReview := (v.status.Kind == StatusConnected || v.status.Kind == StatusReauthorizationFailed) &&
		caps.CanReviewWritePermission()
	if canReview {
		v.buildPermissionReviewCard(c)
	}
}

func (v *View) connectedAccountDescription(acc appaccount.ConnectedAccount) string {
	profile := acc.Profile
	var parts []string
	if v.status.Kind == StatusConnected {
		parts = append(parts, "Connected")
	}
	if mailbox, ok := profile.Mailbox().Get(); ok {
		parts = append(parts, "Mailbox: "+mailbox.Address())
	}
	if upn := profile.UserPrincipalName(); upn != "" && upn != profile.Label() {
		parts = append(parts, "Sign-in: "+upn)
	}
	if len(parts) == 0 {
		return ""
	}
	desc := parts[0]
	for _, p := range parts[1:] {
		desc += " · " + p
	}
	return desc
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

func (v *View) buildPermissionReviewCard(c *ui.Context) {
	if v.pendingPermissionReview == nil {
		components.SettingsCard(c, components.SettingsCardSpec{
			ID:      "account-permissions",
			Title:   "Permissions",
			Leading: func() { ui.Icon(c, permissionsIcon).FontSize(theme.Subtitle(c)) },
			Trailing: func() {
				ui.Button(c.Key("review-app-permissions"), "Review sign-in permissions").
					Disabled(v.workspaceOpening || v.busy).
					OnClick(func() { v.PreparePermissionReview(appaccount.PermissionCurrent) })
			},
		})
		return
	}
	req := *v.pendingPermissionReview
	components.SettingsCard(c, components.SettingsCardSpec{
		ID:      "account-permissions",
		Title:   "Permissions",
		Leading: func() { ui.Icon(c, permissionsIcon).FontSize(theme.Subtitle(c)) },
		Rows: []func(){
			func() {
				ui.Column(c.Key("permission-review-disclosure")).
					Role(ui.RoleAlert).
					Gap(theme.SpaceM).
					Children(func() {
						ui.Text(c, PermissionReviewDisclosure(req))
						ui.Row(c).Gap(theme.SpaceS).Children(func() {
							ui.PrimaryButton(c.Key("continue-permission-review"), "Continue to Microsoft").
								Disabled(v.busy || v.workspaceOpening).
								OnClick(v.ContinuePermissionReview)
							ui.Button(c.Key("cancel-permission-review"), "Cancel").
								Disabled(v.busy).
								OnClick(v.CancelPermissionReview)
						})
					})
			},
		},
	})
}

func (v *View) buildPrimaryArea(c *ui.Context) {
	switch v.status.Kind {
	case StatusRestoring:
		buildProgressIndicator(c, "Checking account…")
	case StatusSigningOut:
		buildProgressIndicator(c, "Signing out…")
	case StatusCancellingConnect:
		buildProgressIndicator(c, "Finishing sign-in…")
	case StatusCancellingReauthorization:
		buildProgressIndicator(c, "Finishing permission review…")
	case StatusConnecting:
		ui.Row(c).Children(func() {
			ui.Button(c.Key("cancel-sign-in"), "Cancel sign-in").OnClick(v.CancelConnect)
		})
	case StatusReauthorizing:
		ui.Row(c).Children(func() {
			ui.Button(c.Key("cancel-permission-update"), "Cancel permission review").OnClick(v.CancelReauthorization)
		})
	case StatusFailed:
		if v.status.SavedCredentialState == CredentialMayExist {
			v.buildRestoreRetryRow(c)
			return
		}
		v.buildDisconnectedOptions(c)
	case StatusDisconnected:
		v.buildDisconnectedOptions(c)
	}
}

func (v *View) buildRestoreRetryRow(c *ui.Context) {
	p := theme.Of(c)
	ui.Row(c).Gap(theme.SpaceS).Children(func() {
		ui.PrimaryButton(c.Key("retry-account-restore"), "Retry account restore").
			Bind(&v.retryFocus).
			Disabled(v.busy).
			OnClick(v.StartRestore)
		if label := v.signOutLabel(); label != "" {
			dangerButton(c, "remove-saved-sign-in", label, p).
				Bind(&v.signOutFocus).
				Disabled(v.busy).
				OnClick(v.RequestSignOut)
		}
	})
}

func (v *View) buildDisconnectedOptions(c *ui.Context) {
	if v.ewsForm != nil {
		v.buildEwsFormCard(c, v.ewsForm)
		return
	}
	ui.Column(c.Key("account-providers")).Gap(theme.SpaceL).Children(func() {
		v.buildMicrosoft365Card(c)
		v.buildExchangeEwsCard(c)
	})
}

func (v *View) buildMicrosoft365Card(c *ui.Context) {
	var trailing func()
	if v.services.Microsoft365SetupIssue == SetupIssueNone {
		trailing = func() {
			ui.PrimaryButton(c.Key("connect-account"), "Connect Microsoft 365 account").
				Bind(&v.connectM365Focus).
				Disabled(v.busy || v.services.Workflow == nil).
				OnClick(v.ConnectMicrosoft365)
		}
	}
	components.SettingsCard(c, components.SettingsCardSpec{
		ID:          "microsoft365-provider",
		Title:       "Microsoft 365",
		Description: "Connect a Microsoft 365 or personal Microsoft account with Microsoft Graph through the system browser.",
		Leading:     func() { ui.Icon(c, mailIcon).FontSize(theme.Subtitle(c)) },
		Trailing:    trailing,
	})
	if v.services.Microsoft365SetupIssue != SetupIssueNone {
		components.InfoBar(c, components.InfoBarSpec{
			ID:      "microsoft365-setup-status",
			Tone:    theme.ToneWarning,
			Message: v.services.Microsoft365SetupIssue.Message(),
		})
		return
	}
	components.SettingsCard(c, components.SettingsCardSpec{
		ID:      "account-requested-access",
		Title:   "Requested access",
		Leading: func() { ui.Icon(c, permissionsIcon).FontSize(theme.Subtitle(c)) },
		Rows: []func(){
			func() {
				ui.Text(c, "Sign-in requests User.Read, Mail.ReadWrite, Mail.Send, Calendars.ReadWrite, and offline_access "+
					"so reading, sending, deleting, and managing mail and calendar events work right away.")
			},
		},
	})
}

func (v *View) buildExchangeEwsCard(c *ui.Context) {
	components.SettingsCard(c, components.SettingsCardSpec{
		ID:          "exchange-ews-provider",
		Title:       "Exchange Server",
		Description: "Connect to an on-premises Exchange Server with EWS. Enter an HTTPS endpoint or discover one from your mailbox.",
		Leading:     func() { ui.Icon(c, serverIcon).FontSize(theme.Subtitle(c)) },
		Trailing: func() {
			ui.Button(c.Key("connect-exchange-ews"), "Connect Exchange Server…").
				Bind(&v.connectEwsFocus).
				Disabled(v.busy || v.services.Workflow == nil).
				OnClick(v.OpenEwsForm)
		},
	})
}

func (v *View) buildEwsFormCard(c *ui.Context, f *EwsFormState) {
	inputsDisabled := v.busy ||
		v.status.Kind == StatusConnecting ||
		v.status.Kind == StatusCancellingConnect ||
		f.DiscoveryStatus.isBusy() ||
		f.DiscoveryStatus == DiscoveryConfirmation

	components.SettingsCard(c, components.SettingsCardSpec{
		ID:          "exchange-ews-form",
		Title:       "Exchange Server",
		Description: "Enter your server's HTTPS EWS address or discover it from your mailbox. Discovery only sends your sign-in credentials if the HTTPS server requests authentication, and asks before sending them to another host.",
		Leading:     func() { ui.Icon(c, serverIcon).FontSize(theme.Subtitle(c)) },
		Rows: []func(){
			func() {
				ui.Form(c.Key("ews-form"), func() {
					v.buildEwsIdentityFields(c, f, inputsDisabled)
					v.buildEwsEndpointFields(c, f, inputsDisabled)
					v.buildEwsFormActions(c, inputsDisabled)
				})
			},
		},
	})
}

func (v *View) buildEwsIdentityFields(c *ui.Context, f *EwsFormState, disabled bool) {
	ui.Field(c, "Mailbox address", func() {
		ui.TextInput(c.Key("ews-mailbox"), &f.MailboxAddress).
			Placeholder("name@example.com").
			Label("Mailbox address").
			Disabled(disabled).
			OnChange(f.mailboxEdited)
	})
	ui.Field(c, "Auth scheme", func() {
		ui.RadioGroup(c.Key("ews-auth-scheme"), func() {
			for _, opt := range ewsAuthSchemes {
				ui.Radio(c.Key(opt.label), &f.AuthScheme, opt.scheme, opt.label).
					Disabled(disabled)
			}
		}).Row().Wrap().Gap(theme.SpaceM).Label("Auth scheme")
	})
	ui.Field(c, "Username", func() {
		ui.TextInput(c.Key("ews-username"), &f.Username).
			Placeholder("name@example.com or DOMAIN\\username").
			Label("Username").
			Disabled(disabled).
			OnChange(f.usernameEdited)
	})
	ui.Field(c, "Password", func() {
		ui.TextInput(c.Key(fmt.Sprintf("ews-password-%d", f.secretSession)), &f.Password).
			Password().
			Label("Password").
			Disabled(disabled)
	})
}

func (v *View) buildEwsEndpointFields(c *ui.Context, f *EwsFormState, disabled bool) {
	ui.Field(c, "Exchange homepage (optional)", func() {
		ui.TextInput(c.Key("ews-discovery-seed"), &f.DiscoverySeed).
			Placeholder("https://mail.example.com").
			Label("Exchange homepage (optional)").
			Disabled(disabled)
	})
	if hint := discoverySeedHint(f.DiscoverySeed); hint != "" {
		ui.Text(c.Key("ews-discovery-seed-hint"), hint).
			FontSize(theme.Caption(c)).
			TextColor(theme.Of(c).TextMuted)
	}
	ui.Field(c, "EWS endpoint", func() {
		ui.TextInput(c.Key("ews-endpoint"), &f.Endpoint).
			Placeholder("https://mail.example/EWS/Exchange.asmx").
			Label("EWS endpoint").
			Disabled(disabled)
	})
	ui.Column(c).Gap(theme.SpaceS).Children(func() {
		ui.Row(c).Gap(theme.SpaceS).Children(func() {
			label := "Discover endpoint"
			if f.DiscoveryStatus.isBusy() {
				label = "Discovering…"
			}
			ui.Button(c.Key("discover-ews-endpoint"), label).
				Bind(&v.discoverFocus).
				Disabled(disabled || !f.DiscoveryStatus.allowsStart()).
				OnClick(v.StartEwsDiscovery)
		})
		v.buildEwsDiscoveryFeedback(c, f)
	})
}

func (v *View) buildEwsFormActions(c *ui.Context, disabled bool) {
	ui.Row(c).Gap(theme.SpaceS).Justify(ui.End).Children(func() {
		ui.Button(c.Key("cancel-ews-form"), "Cancel").
			Bind(&v.ewsCancelFocus).
			Disabled(v.status.Kind == StatusCancellingConnect).
			OnClick(v.CancelEwsForm)
		ui.PrimaryButton(c.Key("submit-ews-connection"), "Connect").
			Bind(&v.ewsSubmitFocus).
			Disabled(disabled).
			OnClick(v.ConnectEws)
	})
}

func (v *View) buildEwsDiscoveryFeedback(c *ui.Context, f *EwsFormState) {
	switch f.DiscoveryStatus {
	case DiscoverySearching:
		components.InfoBar(c, components.InfoBarSpec{
			ID:      "ews-discovery-status",
			Tone:    theme.ToneInfo,
			Message: "Searching for an EWS endpoint…",
		})
	case DiscoveryCancelling:
		components.InfoBar(c, components.InfoBarSpec{
			ID:      "ews-discovery-status",
			Tone:    theme.ToneInfo,
			Message: "Cancelling discovery…",
		})
	case DiscoveryFound:
		components.InfoBar(c, components.InfoBarSpec{
			ID:      "ews-discovery-status",
			Tone:    theme.ToneSuccess,
			Message: "Endpoint found. Review it before connecting.",
		})
	case DiscoveryFailed:
		msg := f.DiscoveryError
		if msg == "" {
			msg = "Autodiscover could not find an endpoint. Enter the HTTPS EWS address manually."
		}
		components.InfoBar(c, components.InfoBarSpec{
			ID:      "ews-discovery-status",
			Tone:    theme.ToneWarning,
			Message: msg,
		})
	}
}

func (v *View) buildDiscoveryConfirmationModal(c *ui.Context) {
	if v.ewsForm == nil || v.ewsForm.DiscoveryStatus != DiscoveryConfirmation || v.ewsForm.Confirmation == nil {
		return
	}
	conf := *v.ewsForm.Confirmation
	open := true
	modal := ui.Modal(c.Key("ews-autodiscover-modal"), &open, func() {
		ui.Text(c, "Confirm Autodiscover destination").
			FontSize(theme.Subtitle(c)).
			Bold().
			Role(ui.RoleHeading).
			Level(2)
		prompt := fmt.Sprintf("Send %s to %s to continue Autodiscover?", conf.MailboxAddress(), conf.Destination())
		if conf.SendsCredentials() {
			prompt = fmt.Sprintf(
				"Allow Autodiscover to contact %s with %s and your sign-in credentials if requested?",
				conf.Destination(),
				conf.MailboxAddress(),
			)
		}
		ui.Text(c, prompt)
		ui.Row(c).Gap(theme.SpaceS).Justify(ui.End).Children(func() {
			ui.Button(c.Key("cancel-ews-discovery"), "Cancel").
				Bind(&v.cancelConfirmFocus).
				OnClick(v.CancelEwsDiscovery)
			ui.PrimaryButton(c.Key("continue-ews-discovery"), "Approve").
				Bind(&v.approveFocus).
				AutoFocus().
				OnClick(v.ApproveEwsDiscovery)
		})
	})
	if modal.Dismissed() {
		v.CancelEwsDiscovery()
	}
}

func buildProgressIndicator(c *ui.Context, label string) {
	ui.Row(c.Key("account-progress")).
		Gap(theme.SpaceS).
		AlignItems(ui.Center).
		Role(ui.RoleStatus).
		Label(label).
		Children(func() {
			ui.Spinner(c).Label(label)
			ui.Text(c, label)
		})
}

func dangerButton(c *ui.Context, key, label string, p theme.Palette) ui.Element {
	return ui.Button(c.Key(key), label).
		Background(p.Danger.Base).
		TextColor(p.Danger.OnBase).
		Border(1, p.Danger.Base)
}

func (v *View) headerDescription() string {
	if v.ewsForm != nil {
		return "Complete or cancel the Exchange Server connection below."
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
