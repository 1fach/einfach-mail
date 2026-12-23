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
func (v *View) Build(_ components.NavigationMode) {
	v.captureServices()
	v.flushUpdates()

	components.Page(components.PageSpec{
		ID:          "account-page",
		Title:       "Accounts",
		Description: v.headerDescription(),
	}, func() { v.buildBody() })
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
func (v *View) BuildBody() {
	v.captureServices()
	v.flushUpdates()
	v.buildBody()
}

func (v *View) buildBody() {
	v.buildStatusBanner()
	if v.cacheRemovalError != nil {
		components.InfoBar(components.InfoBarSpec{
			ID:              "account-cache-removal-error",
			Tone:            theme.ToneError,
			Message:         CacheRemovalErrorMessage(v.cacheRemovalError),
			Alert:           true,
			AccessibleLabel: CacheRemovalErrorMessage(v.cacheRemovalError),
		})
	}
	v.buildAccountDetails()
	v.buildPrimaryArea()
	v.buildDiscoveryConfirmationModal()
	v.buildEndpointConfirmationModal()
}

func (v *View) buildStatusBanner() {
	label, message, tone, alert, show := v.statusBannerSpec()
	if !show {
		return
	}
	components.InfoBar(components.InfoBarSpec{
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

func (v *View) buildAccountDetails() {
	acc, ok := v.status.connectedAccount()
	if !ok {
		return
	}
	p := theme.Of()
	profile := acc.Profile
	label := profile.Label()
	caps := profile.Capabilities()

	var trailing func()
	if signOutText := v.signOutLabel(); signOutText != "" {
		trailing = func() {
			// TODO(mygo 1.0): Bind is gone: keep the element with .Ref(&el)
			dangerButton("sign-out", signOutText, p).
				Bind(&v.signOutFocus).
				Disabled(v.workspaceOpening || v.busy).
				OnClick(v.RequestSignOut)
		}
	}
	textRow := func(id, text string) components.InsetRow {
		return components.InsetRow{ID: id, Build: func() {
			components.PreferenceRow(components.PreferenceRowSpec{ID: "row", Title: text})
		}}
	}
	components.InsetGroup(components.InsetGroupSpec{
		ID:    "connected-account",
		Label: label,
		Rows: []components.InsetRow{
			{ID: "identity", Build: func() {
				components.PreferenceRow(components.PreferenceRowSpec{
					ID:          "row",
					Title:       label,
					Description: v.connectedAccountDescription(acc),
					Leading:     func() { ui.Avatar(label, nil) },
					Trailing:    trailing,
				})
			}},
			textRow("provider", "Provider: "+providerLabel(acc.ProviderKind)),
			textRow("mail-access", MailAccessSummary(caps.Mail())),
			textRow("calendar-access", CalendarActionsSummary(caps.Calendar())),
			{ID: "sign-out-note", Build: func() {
				components.PreferenceRow(components.PreferenceRowSpec{
					ID:          "row",
					Description: "Signing out removes the saved sign-in and encrypted account cache from this device.",
				})
			}},
		},
	})

	canReview := (v.status.Kind == StatusConnected || v.status.Kind == StatusReauthorizationFailed) &&
		caps.CanReviewWritePermission()
	if canReview {
		v.buildPermissionReviewCard()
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

func (v *View) buildPermissionReviewCard() {
	header := func() {
		components.PreferenceRow(components.PreferenceRowSpec{
			ID:      "row",
			Title:   "Permissions",
			Leading: func() { ui.Icon(icons.Shield).Style(s.FontSize(theme.Subtitle())) },
			Trailing: func() {
				if v.pendingPermissionReview != nil {
					return
				}
				ui.Button("Review sign-in permissions").Key("review-app-permissions").
					Disabled(v.workspaceOpening || v.busy).
					OnClick(func() { v.PreparePermissionReview(appaccount.PermissionCurrent) })
			},
		})
	}
	rows := []components.InsetRow{{ID: "header", Build: header}}
	// TODO(mygo 1.0): this if runs once, as the view is made: if it depends on state, use ui.Show, ui.For or ui.Dynamic
	if v.pendingPermissionReview != nil {
		req := *v.pendingPermissionReview
		rows = append(rows, components.InsetRow{ID: "review", Build: func() {
			ui.Column().Key("permission-review-disclosure").
				Role(ui.RoleAlert).
				Style(s.Gap(theme.SpaceM), s.Padding(theme.SpaceM, theme.SpaceL)).
				Children(func() {
					ui.Text(PermissionReviewDisclosure(req))
					ui.Row().Style(s.Gap(theme.SpaceS)).Children(func() {
						ui.PrimaryButton("Continue to Microsoft").Key("continue-permission-review").
							Disabled(v.busy || v.workspaceOpening).
							OnClick(v.ContinuePermissionReview)
						ui.Button("Cancel").Key("cancel-permission-review").
							Disabled(v.busy).
							OnClick(v.CancelPermissionReview)
					})
				})
		}})
	}
	components.InsetGroup(components.InsetGroupSpec{ID: "account-permissions", Label: "Permissions", Rows: rows})
}

func (v *View) buildPrimaryArea() {
	// TODO(mygo 1.0): this switch runs once, as the view is made: if it depends on state, use ui.Show, ui.For or ui.Dynamic
	switch v.status.Kind {
	case StatusRestoring:
		buildProgressIndicator("Checking account…")
	case StatusSigningOut:
		buildProgressIndicator("Signing out…")
	case StatusCancellingConnect:
		buildProgressIndicator("Finishing sign-in…")
	case StatusCancellingReauthorization:
		buildProgressIndicator("Finishing permission review…")
	case StatusConnecting:
		ui.Row().Children(func() {
			ui.Button("Cancel sign-in").Key("cancel-sign-in").OnClick(v.CancelConnect)
		})
	case StatusReauthorizing:
		ui.Row().Children(func() {
			ui.Button("Cancel permission review").Key("cancel-permission-update").OnClick(v.CancelReauthorization)
		})
	case StatusFailed:
		if v.status.SavedCredentialState == CredentialMayExist {
			v.buildRestoreRetryRow()
			return
		}
		v.buildDisconnectedOptions()
	case StatusDisconnected:
		v.buildDisconnectedOptions()
	}
}

func (v *View) buildRestoreRetryRow() {
	p := theme.Of()
	ui.Row().Style(s.Gap(theme.SpaceS)).Children(func() {
		// TODO(mygo 1.0): Bind is gone: keep the element with .Ref(&el)
		ui.PrimaryButton("Retry account restore").Key("retry-account-restore").
			Bind(&v.retryFocus).
			Disabled(v.busy).
			OnClick(v.StartRestore)
		if label := v.signOutLabel(); label != "" {
			dangerButton("remove-saved-sign-in", label, p).
				Bind(&v.signOutFocus).
				Disabled(v.busy).
				OnClick(v.RequestSignOut)
		}
	})
}

func (v *View) buildDisconnectedOptions() {
	if v.ewsForm != nil {
		v.buildEwsFormCard(v.ewsForm)
		return
	}
	ui.Column().Key("account-providers").Style(s.Gap(theme.SpaceL)).Children(func() {
		v.buildMicrosoft365Card()
		v.buildExchangeEwsCard()
	})
}

func (v *View) buildMicrosoft365Card() {
	var trailing func()
	// TODO(mygo 1.0): this if runs once, as the view is made: if it depends on state, use ui.Show, ui.For or ui.Dynamic
	if v.services.Microsoft365SetupIssue == SetupIssueNone {
		trailing = func() {
			// TODO(mygo 1.0): Bind is gone: keep the element with .Ref(&el)
			ui.PrimaryButton("Connect Microsoft 365 account").Key("connect-account").
				Bind(&v.connectM365Focus).
				Disabled(v.busy || v.services.Workflow == nil).
				OnClick(v.ConnectMicrosoft365)
		}
	}
	components.InsetGroup(components.InsetGroupSpec{
		ID:    "microsoft365-provider",
		Label: "Microsoft 365",
		Rows: []components.InsetRow{{ID: "provider", Build: func() {
			components.PreferenceRow(components.PreferenceRowSpec{
				ID:          "row",
				Title:       "Microsoft 365",
				Description: "Connect a Microsoft 365 or personal Microsoft account with Microsoft Graph through the system browser.",
				Leading:     func() { ui.Icon(icons.Envelope).Style(s.FontSize(theme.Subtitle())) },
				Trailing:    trailing,
			})
		}}},
	})
	if v.services.Microsoft365SetupIssue != SetupIssueNone {
		components.InfoBar(components.InfoBarSpec{
			ID:      "microsoft365-setup-status",
			Tone:    theme.ToneWarning,
			Message: v.services.Microsoft365SetupIssue.Message(),
		})
		return
	}
	components.InsetGroup(components.InsetGroupSpec{
		ID:    "account-requested-access",
		Label: "Requested access",
		Rows: []components.InsetRow{
			{ID: "header", Build: func() {
				components.PreferenceRow(components.PreferenceRowSpec{
					ID:      "row",
					Title:   "Requested access",
					Leading: func() { ui.Icon(icons.Shield).Style(s.FontSize(theme.Subtitle())) },
				})
			}},
			{ID: "scopes", Build: func() {
				ui.Column().Key("scopes").Style(s.Padding(theme.SpaceM, theme.SpaceL)).Children(func() {
					ui.Text("Sign-in requests User.Read, Mail.ReadWrite, Mail.Send, MailboxSettings.Read, Contacts.Read, Calendars.ReadWrite, and offline_access " +
						"so reading, sending, deleting, and managing mail and calendar events work right away. " +
						"MailboxSettings.Read only reads your mail category names and colors. " +
						"Contacts.Read is used to suggest email addresses while composing messages, and reads only contact names and email addresses.")
				})
			}},
		},
	})
}

func (v *View) buildExchangeEwsCard() {
	components.InsetGroup(components.InsetGroupSpec{
		ID:    "exchange-ews-provider",
		Label: "Exchange Server",
		Rows: []components.InsetRow{{ID: "provider", Build: func() {
			components.PreferenceRow(components.PreferenceRowSpec{
				ID:          "row",
				Title:       "Exchange Server",
				Description: "Connect to an on-premises Exchange Server with EWS. Enter your mailbox and, optionally, your mail server; the EWS endpoint is discovered for you.",
				Leading:     func() { ui.Icon(icons.Server).Style(s.FontSize(theme.Subtitle())) },
				Trailing: func() {
					// TODO(mygo 1.0): Bind is gone: keep the element with .Ref(&el)
					ui.Button("Connect Exchange Server…").Key("connect-exchange-ews").
						Bind(&v.connectEwsFocus).
						Disabled(v.busy || v.services.Workflow == nil).
						OnClick(v.OpenEwsForm)
				},
			})
		}}},
	})
}

func (v *View) buildEwsFormCard(f *EwsFormState) {
	inputsDisabled := v.busy ||
		v.status.Kind == StatusConnecting ||
		v.status.Kind == StatusCancellingConnect ||
		f.DiscoveryStatus.isBusy() ||
		f.DiscoveryStatus.isConfirming()

	ui.Form(func() {
		components.InsetGroup(components.InsetGroupSpec{
			ID:    "exchange-ews-form",
			Label: "Exchange Server",
			Rows: []components.InsetRow{
				{ID: "header", Build: func() {
					components.PreferenceRow(components.PreferenceRowSpec{
						ID:          "row",
						Title:       "Exchange Server",
						Description: "Enter your mailbox details and, if you know it, your mail server hostname, such as mail.example.com. Discovery only sends your sign-in credentials if the HTTPS server requests authentication, and asks before contacting or connecting to another host.",
						Leading:     func() { ui.Icon(icons.Server).Style(s.FontSize(theme.Subtitle())) },
					})
				}},
				{ID: "mailbox", Build: func() { v.buildEwsFieldRow(func() { v.buildEwsMailboxField(f, inputsDisabled) }) }},
				{ID: "auth-scheme", Build: func() { v.buildEwsFieldRow(func() { v.buildEwsAuthScheme(f, inputsDisabled) }) }},
				{ID: "username", Build: func() { v.buildEwsFieldRow(func() { v.buildEwsUsernameField(f, inputsDisabled) }) }},
				{ID: "password", Build: func() { v.buildEwsFieldRow(func() { v.buildEwsPasswordField(f, inputsDisabled) }) }},
				{ID: "mail-server", Build: func() { v.buildEwsFieldRow(func() { v.buildEwsMailServerField(f, inputsDisabled) }) }},
				{ID: "advanced", Build: func() { v.buildEwsFieldRow(func() { v.buildEwsAdvanced(f, inputsDisabled) }) }},
			},
		})
		v.buildEwsDiscoveryFeedback(f)
		v.buildEwsFormActions(f, inputsDisabled)
	}).Key("ews-form")

}

// buildEwsFieldRow pads one field of the Exchange Server form as a row of its
// inset group.
func (v *View) buildEwsFieldRow(build func()) {
	ui.Column().Key("field").Style(s.Padding(theme.SpaceM, theme.SpaceL), s.Gap(theme.SpaceS)).Children(build)
}

func (v *View) buildEwsMailboxField(f *EwsFormState, disabled bool) {
	ui.Field("Mailbox address", func() {
		// TODO(mygo 1.0): ui.TextInput takes a signal in 1.0, not a pointer: keep f.MailboxAddress in a *ui.Signal and pass it
		ui.TextInput(&f.MailboxAddress).
			Placeholder("name@example.com").
			OnChange(f.mailboxEdited).Key("ews-mailbox").
			Label("Mailbox address").
			Disabled(disabled)

	})
}

// buildEwsAuthScheme builds the Auth scheme choice as a pill segmented control
// on its own row, Basic first.
func (v *View) buildEwsAuthScheme(f *EwsFormState, disabled bool) {
	chosen := ewsAuthIndex(f.AuthScheme)
	segments := make([]components.PillSegment, len(ewsAuthSchemes))
	for i, opt := range ewsAuthSchemes {
		segments[i] = components.PillSegment{Label: opt.label, Disabled: disabled}
	}
	ui.Field("Auth scheme", func() {
		components.PillSegmented(components.PillSegmentedSpec{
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

func (v *View) buildEwsUsernameField(f *EwsFormState, disabled bool) {
	ui.Field("Username", func() {
		// TODO(mygo 1.0): ui.TextInput takes a signal in 1.0, not a pointer: keep f.Username in a *ui.Signal and pass it
		ui.TextInput(&f.Username).
			Placeholder("name@example.com or DOMAIN\\username").
			OnChange(f.usernameEdited).Key("ews-username").
			Label("Username").
			Disabled(disabled)

	})
}

func (v *View) buildEwsPasswordField(f *EwsFormState, disabled bool) {
	ui.Field("Password", func() {
		// TODO(mygo 1.0): ui.TextInput takes a signal in 1.0, not a pointer: keep f.Password in a *ui.Signal and pass it
		ui.TextInput(&f.Password).
			Password(true).Key(fmt.Sprintf("ews-password-%d", f.secretSession)).
			Label("Password").
			Disabled(disabled)
	})
}

func (v *View) buildEwsMailServerField(f *EwsFormState, disabled bool) {
	ui.Field("Mail server (optional)", func() {
		// TODO(mygo 1.0): ui.TextInput takes a signal in 1.0, not a pointer: keep f.MailServer in a *ui.Signal and pass it
		ui.TextInput(&f.MailServer).
			Placeholder("mail.example.com").
			OnChange(f.discoveryInputEdited).Key("ews-mail-server").
			Label("Mail server (optional)").
			Disabled(disabled)

	})
	// TODO(mygo 1.0): this if runs once, as the view is made: if it depends on state, use ui.Show, ui.For or ui.Dynamic
	if hint := mailServerHint(f.MailServer); hint != "" {
		// TODO(mygo 1.0): .TextColor(theme.Of().TextMuted) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.TextColor(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
		ui.Text(hint).Key("ews-mail-server-hint").
			Style(s.FontSize(theme.Caption()), s.TextColor(theme.Of().TextMuted))
	}
}

func (v *View) buildEwsAdvanced(f *EwsFormState, disabled bool) {
	// TODO(mygo 1.0): ui.Collapsible takes a signal in 1.0, not a pointer: keep f.AdvancedOpen in a *ui.Signal and pass it
	ui.Collapsible("Advanced", &f.AdvancedOpen, func() {
		ui.Column().Style(s.Gap(theme.SpaceS)).Children(func() {
			// TODO(mygo 1.0): this if runs once, as the view is made: if it depends on state, use ui.Show, ui.For or ui.Dynamic
			if f.DiscoveredEndpoint != "" {
				// TODO(mygo 1.0): .TextColor(theme.Of().TextMuted) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.TextColor(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
				ui.Text("Last discovered EWS endpoint: "+f.DiscoveredEndpoint).Key("ews-discovered-endpoint").
					Style(s.FontSize(theme.Caption()), s.TextColor(theme.Of().TextMuted))
			}
			ui.Field("EWS endpoint (optional)", func() {
				// TODO(mygo 1.0): ui.TextInput takes a signal in 1.0, not a pointer: keep f.ManualEndpoint in a *ui.Signal and pass it
				ui.TextInput(&f.ManualEndpoint).
					Placeholder("https://mail.example.com/EWS/Exchange.asmx").
					OnChange(f.discoveryInputEdited).Key("ews-endpoint").
					Label("EWS endpoint (optional)").
					Disabled(disabled)

			})
			// TODO(mygo 1.0): .TextColor(theme.Of().TextMuted) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.TextColor(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
			ui.Text("Leave this blank for automatic discovery. Enter a full HTTPS EWS URL only when Autodiscover is unavailable.").Key("ews-endpoint-help").
				Style(s.FontSize(theme.Caption()), s.TextColor(theme.Of().TextMuted))
		})
	}).Key("ews-advanced")

}

func (v *View) buildEwsFormActions(f *EwsFormState, disabled bool) {
	label := "Connect"
	if v.status.Kind == StatusConnecting || f.DiscoveryStatus == DiscoverySearching {
		label = "Connecting…"
	}
	ui.Row().Style(s.Gap(theme.SpaceS), s.Justify(s.End)).Children(func() {
		// TODO(mygo 1.0): Bind is gone: keep the element with .Ref(&el)
		ui.Button("Cancel").Key("cancel-ews-form").
			Bind(&v.ewsCancelFocus).
			Disabled(v.status.Kind == StatusCancellingConnect).
			OnClick(v.CancelEwsForm)
		ui.PrimaryButton(label).Key("submit-ews-connection").
			Bind(&v.ewsSubmitFocus).
			Disabled(disabled).
			OnClick(v.ConnectEws)
	})
}

func (v *View) buildEwsDiscoveryFeedback(f *EwsFormState) {
	switch f.DiscoveryStatus {
	case DiscoverySearching:
		components.InfoBar(components.InfoBarSpec{
			ID:      "ews-discovery-status",
			Tone:    theme.ToneInfo,
			Message: "Searching for an EWS endpoint…",
		})
	case DiscoveryCancelling:
		components.InfoBar(components.InfoBarSpec{
			ID:      "ews-discovery-status",
			Tone:    theme.ToneInfo,
			Message: "Cancelling discovery…",
		})
	case DiscoveryFailed:
		msg := f.DiscoveryError
		if msg == "" {
			msg = OperationErrorMessage(appaccount.ErrAutodiscoverFailed)
		}
		components.InfoBar(components.InfoBarSpec{
			ID:      "ews-discovery-status",
			Tone:    theme.ToneWarning,
			Message: msg,
		})
	}
}

func (v *View) buildDiscoveryConfirmationModal() {
	if v.ewsForm == nil || v.ewsForm.DiscoveryStatus != DiscoveryConfirmation || v.ewsForm.Confirmation == nil {
		return
	}
	conf := *v.ewsForm.Confirmation
	open := true
	// TODO(mygo 1.0): ui.Modal takes a signal in 1.0, not a pointer: keep open in a *ui.Signal and pass it
	// TODO(mygo 1.0): ui.Modal is gone: use ui.Dialog(open, func(panel ui.Element) { … })
	modal := ui.Modal(&open, func() {
		ui.Text("Confirm Autodiscover destination").
			Style(s.FontSize(theme.Subtitle()), s.FontWeight(s.Bold)).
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
		ui.Text(prompt)
		ui.Row().Style(s.Gap(theme.SpaceS), s.Justify(s.End)).Children(func() {
			// TODO(mygo 1.0): Bind is gone: keep the element with .Ref(&el)
			ui.Button("Cancel").Key("cancel-ews-discovery").
				Bind(&v.cancelConfirmFocus).
				OnClick(v.CancelEwsDiscovery)
			ui.PrimaryButton("Approve").Key("continue-ews-discovery").
				Bind(&v.approveFocus).
				AutoFocus().
				OnClick(v.ApproveEwsDiscovery)
		})
	}).Key("ews-autodiscover-modal")

	// TODO(mygo 1.0): Dismissed() is gone: overlays close by their open signal
	if modal.Dismissed() {
		v.CancelEwsDiscovery()
	}
}

func (v *View) buildEndpointConfirmationModal() {
	f := v.ewsForm
	if f == nil || f.DiscoveryStatus != DiscoveryConfirmEndpoint || f.PendingEndpoint == "" {
		return
	}
	open := true
	// TODO(mygo 1.0): ui.Modal takes a signal in 1.0, not a pointer: keep open in a *ui.Signal and pass it
	// TODO(mygo 1.0): ui.Modal is gone: use ui.Dialog(open, func(panel ui.Element) { … })
	modal := ui.Modal(&open, func() {
		ui.Text("Confirm Exchange Server endpoint").
			Style(s.FontSize(theme.Subtitle()), s.FontWeight(s.Bold)).
			Role(ui.RoleHeading).
			Level(2)
		mailbox := strings.TrimSpace(f.MailboxAddress)
		prompt := fmt.Sprintf("Allow Einfach Mail to connect to %s with %s and your sign-in credentials?", f.PendingEndpoint, mailbox)
		if f.AuthScheme == appaccount.EwsAuthBearer {
			prompt = fmt.Sprintf("Allow Einfach Mail to connect to %s for %s?", f.PendingEndpoint, mailbox)
		}
		ui.Text(prompt)
		ui.Row().Style(s.Gap(theme.SpaceS), s.Justify(s.End)).Children(func() {
			ui.Button("Cancel").Key("cancel-ews-endpoint-confirm").
				AutoFocus().
				OnClick(v.CancelEwsEndpointConfirmation)
			ui.PrimaryButton("Connect").Key("confirm-ews-endpoint").
				OnClick(v.ApproveEwsEndpointConfirmation)
		})
	}).Key("ews-endpoint-confirm-modal")

	// TODO(mygo 1.0): Dismissed() is gone: overlays close by their open signal
	if modal.Dismissed() {
		v.CancelEwsEndpointConfirmation()
	}
}

func buildProgressIndicator(label string) {
	ui.Row().Key("account-progress").
		Style(s.Gap(theme.SpaceS), s.Align(s.Center)).
		Role(ui.RoleStatus).
		Label(label).
		Children(func() {
			ui.Spinner().Label(label)
			ui.Text(label)
		})
}

func dangerButton(key, label string, p theme.Palette) ui.Element {
	// TODO(mygo 1.0): .Background(p.Danger.Base) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.Background(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
	// TODO(mygo 1.0): .TextColor(p.Danger.OnBase) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.TextColor(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
	// TODO(mygo 1.0): .Border(p.Danger.Base) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.BorderWidth(func() … {…}), s.BorderColor(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
	return ui.Button(label).Key(key).
		Style(s.Background(p.Danger.Base), s.TextColor(p.Danger.OnBase), s.BorderWidth(1), s.BorderColor(p.Danger.Base))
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
