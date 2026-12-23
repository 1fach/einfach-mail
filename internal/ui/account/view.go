package account

import (
	"errors"
	"fmt"
	"strings"

	"github.com/egoist/mygo/ui"

	appaccount "einfach-mail/internal/application/account"
	appshared "einfach-mail/internal/application/shared"
	"einfach-mail/internal/ui/components"
	"einfach-mail/internal/ui/icons"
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
	v.buildEndpointConfirmationModal(c)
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

	var trailing func()
	if signOutText := v.signOutLabel(); signOutText != "" {
		trailing = func() {
			dangerButton(c, "sign-out", signOutText, p).
				Bind(&v.signOutFocus).
				Disabled(v.workspaceOpening || v.busy).
				OnClick(v.RequestSignOut)
		}
	}
	textRow := func(id, text string) components.InsetRow {
		return components.InsetRow{ID: id, Build: func() {
			components.PreferenceRow(c, components.PreferenceRowSpec{ID: "row", Title: text})
		}}
	}
	components.InsetGroup(c, components.InsetGroupSpec{
		ID:    "connected-account",
		Label: label,
		Rows: []components.InsetRow{
			{ID: "identity", Build: func() {
				components.PreferenceRow(c, components.PreferenceRowSpec{
					ID:          "row",
					Title:       label,
					Description: v.connectedAccountDescription(acc),
					Leading:     func() { ui.Avatar(c, label, nil) },
					Trailing:    trailing,
				})
			}},
			textRow("provider", "Provider: "+providerLabel(acc.ProviderKind)),
			textRow("mail-access", MailAccessSummary(caps.Mail())),
			textRow("calendar-access", CalendarActionsSummary(caps.Calendar())),
			{ID: "sign-out-note", Build: func() {
				components.PreferenceRow(c, components.PreferenceRowSpec{
					ID:          "row",
					Description: "Signing out removes the saved sign-in and encrypted account cache from this device.",
				})
			}},
		},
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
	header := func() {
		components.PreferenceRow(c, components.PreferenceRowSpec{
			ID:      "row",
			Title:   "Permissions",
			Leading: func() { ui.Icon(c, icons.Shield).FontSize(theme.Subtitle(c)) },
			Trailing: func() {
				if v.pendingPermissionReview != nil {
					return
				}
				ui.Button(c.Key("review-app-permissions"), "Review sign-in permissions").
					Disabled(v.workspaceOpening || v.busy).
					OnClick(func() { v.PreparePermissionReview(appaccount.PermissionCurrent) })
			},
		})
	}
	rows := []components.InsetRow{{ID: "header", Build: header}}
	if v.pendingPermissionReview != nil {
		req := *v.pendingPermissionReview
		rows = append(rows, components.InsetRow{ID: "review", Build: func() {
			ui.Column(c.Key("permission-review-disclosure")).
				Role(ui.RoleAlert).
				Gap(theme.SpaceM).
				Padding(theme.SpaceM, theme.SpaceL).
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
		}})
	}
	components.InsetGroup(c, components.InsetGroupSpec{ID: "account-permissions", Label: "Permissions", Rows: rows})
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
	components.InsetGroup(c, components.InsetGroupSpec{
		ID:    "microsoft365-provider",
		Label: "Microsoft 365",
		Rows: []components.InsetRow{{ID: "provider", Build: func() {
			components.PreferenceRow(c, components.PreferenceRowSpec{
				ID:          "row",
				Title:       "Microsoft 365",
				Description: "Connect a Microsoft 365 or personal Microsoft account with Microsoft Graph through the system browser.",
				Leading:     func() { ui.Icon(c, icons.Envelope).FontSize(theme.Subtitle(c)) },
				Trailing:    trailing,
			})
		}}},
	})
	if v.services.Microsoft365SetupIssue != SetupIssueNone {
		components.InfoBar(c, components.InfoBarSpec{
			ID:      "microsoft365-setup-status",
			Tone:    theme.ToneWarning,
			Message: v.services.Microsoft365SetupIssue.Message(),
		})
		return
	}
	components.InsetGroup(c, components.InsetGroupSpec{
		ID:    "account-requested-access",
		Label: "Requested access",
		Rows: []components.InsetRow{
			{ID: "header", Build: func() {
				components.PreferenceRow(c, components.PreferenceRowSpec{
					ID:      "row",
					Title:   "Requested access",
					Leading: func() { ui.Icon(c, icons.Shield).FontSize(theme.Subtitle(c)) },
				})
			}},
			{ID: "scopes", Build: func() {
				ui.Column(c.Key("scopes")).Padding(theme.SpaceM, theme.SpaceL).Children(func() {
					ui.Text(c, "Sign-in requests User.Read, Mail.ReadWrite, Mail.Send, MailboxSettings.Read, Contacts.Read, Calendars.ReadWrite, and offline_access "+
						"so reading, sending, deleting, and managing mail and calendar events work right away. "+
						"MailboxSettings.Read only reads your mail category names and colors. "+
						"Contacts.Read is used to suggest email addresses while composing messages, and reads only contact names and email addresses.")
				})
			}},
		},
	})
}

func (v *View) buildExchangeEwsCard(c *ui.Context) {
	components.InsetGroup(c, components.InsetGroupSpec{
		ID:    "exchange-ews-provider",
		Label: "Exchange Server",
		Rows: []components.InsetRow{{ID: "provider", Build: func() {
			components.PreferenceRow(c, components.PreferenceRowSpec{
				ID:          "row",
				Title:       "Exchange Server",
				Description: "Connect to an on-premises Exchange Server with EWS. Enter your mailbox and, optionally, your mail server; the EWS endpoint is discovered for you.",
				Leading:     func() { ui.Icon(c, icons.Server).FontSize(theme.Subtitle(c)) },
				Trailing: func() {
					ui.Button(c.Key("connect-exchange-ews"), "Connect Exchange Server…").
						Bind(&v.connectEwsFocus).
						Disabled(v.busy || v.services.Workflow == nil).
						OnClick(v.OpenEwsForm)
				},
			})
		}}},
	})
}

func (v *View) buildEwsFormCard(c *ui.Context, f *EwsFormState) {
	inputsDisabled := v.busy ||
		v.status.Kind == StatusConnecting ||
		v.status.Kind == StatusCancellingConnect ||
		f.DiscoveryStatus.isBusy() ||
		f.DiscoveryStatus.isConfirming()

	ui.Form(c.Key("ews-form"), func() {
		components.InsetGroup(c, components.InsetGroupSpec{
			ID:    "exchange-ews-form",
			Label: "Exchange Server",
			Rows: []components.InsetRow{
				{ID: "header", Build: func() {
					components.PreferenceRow(c, components.PreferenceRowSpec{
						ID:          "row",
						Title:       "Exchange Server",
						Description: "Enter your mailbox details and, if you know it, your mail server hostname, such as mail.example.com. Discovery only sends your sign-in credentials if the HTTPS server requests authentication, and asks before contacting or connecting to another host.",
						Leading:     func() { ui.Icon(c, icons.Server).FontSize(theme.Subtitle(c)) },
					})
				}},
				{ID: "mailbox", Build: func() { v.buildEwsFieldRow(c, func() { v.buildEwsMailboxField(c, f, inputsDisabled) }) }},
				{ID: "auth-scheme", Build: func() { v.buildEwsFieldRow(c, func() { v.buildEwsAuthScheme(c, f, inputsDisabled) }) }},
				{ID: "username", Build: func() { v.buildEwsFieldRow(c, func() { v.buildEwsUsernameField(c, f, inputsDisabled) }) }},
				{ID: "password", Build: func() { v.buildEwsFieldRow(c, func() { v.buildEwsPasswordField(c, f, inputsDisabled) }) }},
				{ID: "mail-server", Build: func() { v.buildEwsFieldRow(c, func() { v.buildEwsMailServerField(c, f, inputsDisabled) }) }},
				{ID: "advanced", Build: func() { v.buildEwsFieldRow(c, func() { v.buildEwsAdvanced(c, f, inputsDisabled) }) }},
			},
		})
		v.buildEwsDiscoveryFeedback(c, f)
		v.buildEwsFormActions(c, f, inputsDisabled)
	})
}

// buildEwsFieldRow pads one field of the Exchange Server form as a row of its
// inset group.
func (v *View) buildEwsFieldRow(c *ui.Context, build func()) {
	ui.Column(c.Key("field")).Padding(theme.SpaceM, theme.SpaceL).Gap(theme.SpaceS).Children(build)
}

func (v *View) buildEwsMailboxField(c *ui.Context, f *EwsFormState, disabled bool) {
	ui.Field(c, "Mailbox address", func() {
		ui.TextInput(c.Key("ews-mailbox"), &f.MailboxAddress).
			Placeholder("name@example.com").
			Label("Mailbox address").
			Disabled(disabled).
			OnChange(f.mailboxEdited)
	})
}

// buildEwsAuthScheme builds the Auth scheme choice as a pill segmented control
// on its own row, Basic first.
func (v *View) buildEwsAuthScheme(c *ui.Context, f *EwsFormState, disabled bool) {
	chosen := ewsAuthIndex(f.AuthScheme)
	segments := make([]components.PillSegment, len(ewsAuthSchemes))
	for i, opt := range ewsAuthSchemes {
		segments[i] = components.PillSegment{Label: opt.label, Disabled: disabled}
	}
	ui.Field(c, "Auth scheme", func() {
		components.PillSegmented(c, components.PillSegmentedSpec{
			ID:       "ews-auth-scheme",
			Label:    "Auth scheme",
			Selected: &chosen,
			Segments: segments,
		}).OnChange(func() { f.AuthScheme = ewsAuthSchemes[chosen].scheme })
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

func (v *View) buildEwsUsernameField(c *ui.Context, f *EwsFormState, disabled bool) {
	ui.Field(c, "Username", func() {
		ui.TextInput(c.Key("ews-username"), &f.Username).
			Placeholder("name@example.com or DOMAIN\\username").
			Label("Username").
			Disabled(disabled).
			OnChange(f.usernameEdited)
	})
}

func (v *View) buildEwsPasswordField(c *ui.Context, f *EwsFormState, disabled bool) {
	ui.Field(c, "Password", func() {
		ui.TextInput(c.Key(fmt.Sprintf("ews-password-%d", f.secretSession)), &f.Password).
			Password().
			Label("Password").
			Disabled(disabled)
	})
}

func (v *View) buildEwsMailServerField(c *ui.Context, f *EwsFormState, disabled bool) {
	ui.Field(c, "Mail server (optional)", func() {
		ui.TextInput(c.Key("ews-mail-server"), &f.MailServer).
			Placeholder("mail.example.com").
			Label("Mail server (optional)").
			Disabled(disabled).
			OnChange(f.discoveryInputEdited)
	})
	if hint := mailServerHint(f.MailServer); hint != "" {
		ui.Text(c.Key("ews-mail-server-hint"), hint).
			FontSize(theme.Caption(c)).
			TextColor(theme.Of(c).TextMuted)
	}
}

func (v *View) buildEwsAdvanced(c *ui.Context, f *EwsFormState, disabled bool) {
	ui.Collapsible(c.Key("ews-advanced"), "Advanced", &f.AdvancedOpen, func() {
		ui.Column(c).Gap(theme.SpaceS).Children(func() {
			if f.DiscoveredEndpoint != "" {
				ui.Text(c.Key("ews-discovered-endpoint"), "Last discovered EWS endpoint: "+f.DiscoveredEndpoint).
					FontSize(theme.Caption(c)).
					TextColor(theme.Of(c).TextMuted)
			}
			ui.Field(c, "EWS endpoint (optional)", func() {
				ui.TextInput(c.Key("ews-endpoint"), &f.ManualEndpoint).
					Placeholder("https://mail.example.com/EWS/Exchange.asmx").
					Label("EWS endpoint (optional)").
					Disabled(disabled).
					OnChange(f.discoveryInputEdited)
			})
			ui.Text(c.Key("ews-endpoint-help"), "Leave this blank for automatic discovery. Enter a full HTTPS EWS URL only when Autodiscover is unavailable.").
				FontSize(theme.Caption(c)).
				TextColor(theme.Of(c).TextMuted)
		})
	})
}

func (v *View) buildEwsFormActions(c *ui.Context, f *EwsFormState, disabled bool) {
	label := "Connect"
	if v.status.Kind == StatusConnecting || f.DiscoveryStatus == DiscoverySearching {
		label = "Connecting…"
	}
	ui.Row(c).Gap(theme.SpaceS).Justify(ui.End).Children(func() {
		ui.Button(c.Key("cancel-ews-form"), "Cancel").
			Bind(&v.ewsCancelFocus).
			Disabled(v.status.Kind == StatusCancellingConnect).
			OnClick(v.CancelEwsForm)
		ui.PrimaryButton(c.Key("submit-ews-connection"), label).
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
	case DiscoveryFailed:
		msg := f.DiscoveryError
		if msg == "" {
			msg = OperationErrorMessage(appaccount.ErrAutodiscoverFailed)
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

func (v *View) buildEndpointConfirmationModal(c *ui.Context) {
	f := v.ewsForm
	if f == nil || f.DiscoveryStatus != DiscoveryConfirmEndpoint || f.PendingEndpoint == "" {
		return
	}
	open := true
	modal := ui.Modal(c.Key("ews-endpoint-confirm-modal"), &open, func() {
		ui.Text(c, "Confirm Exchange Server endpoint").
			FontSize(theme.Subtitle(c)).
			Bold().
			Role(ui.RoleHeading).
			Level(2)
		mailbox := strings.TrimSpace(f.MailboxAddress)
		prompt := fmt.Sprintf("Allow Einfach Mail to connect to %s with %s and your sign-in credentials?", f.PendingEndpoint, mailbox)
		if f.AuthScheme == appaccount.EwsAuthBearer {
			prompt = fmt.Sprintf("Allow Einfach Mail to connect to %s for %s?", f.PendingEndpoint, mailbox)
		}
		ui.Text(c, prompt)
		ui.Row(c).Gap(theme.SpaceS).Justify(ui.End).Children(func() {
			ui.Button(c.Key("cancel-ews-endpoint-confirm"), "Cancel").
				AutoFocus().
				OnClick(v.CancelEwsEndpointConfirmation)
			ui.PrimaryButton(c.Key("confirm-ews-endpoint"), "Connect").
				OnClick(v.ApproveEwsEndpointConfirmation)
		})
	})
	if modal.Dismissed() {
		v.CancelEwsEndpointConfirmation()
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
