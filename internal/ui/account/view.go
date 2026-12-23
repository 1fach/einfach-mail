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

// Build builds the standalone Accounts page.
func (v *View) Build() {
	components.Page(components.PageSpec{
		ID:          "account-page",
		Title:       "Accounts",
		Description: v.HeaderDescription,
	}, v.BuildBody)
}

// HeaderDescription returns the status line shown under the Accounts heading. A
// binding that calls it follows the view.
func (v *View) HeaderDescription() string {
	v.rev.Follow()
	return v.headerDescription()
}

// BuildBody builds the Accounts content without a page frame so a host such as
// Settings can embed it in its own scroll container.
func (v *View) BuildBody() {
	v.attach()
	v.buildStatusBanner()
	v.buildCacheRemovalError()
	ui.DynamicOn(components.Derive(&v.rev, v.shownAccount).Get, v.buildAccountDetails)
	ui.DynamicOn(components.Derive(&v.rev, v.primaryArea).Get, v.buildPrimaryArea)
	v.buildDiscoveryConfirmationDialog()
	v.buildEndpointConfirmationDialog()
}

func (v *View) buildStatusBanner() {
	ui.Show(live(v, func() bool { return v.statusBanner().ID != "" }), func() {
		components.InfoBar(live(v, v.statusBanner))
	})
}

// statusBanner describes the banner of the current status; the zero spec means
// there is none.
func (v *View) statusBanner() components.InfoBarSpec {
	banner := func(label, message string, tone theme.Tone, alert bool) components.InfoBarSpec {
		return components.InfoBarSpec{
			ID:              "account-status",
			Tone:            tone,
			Message:         message,
			Alert:           alert,
			AccessibleLabel: label,
		}
	}
	progress := func(label, message string) components.InfoBarSpec {
		return banner(label, message, theme.ToneInfo, false)
	}
	failure := func(message string) components.InfoBarSpec {
		return banner(message, message, theme.ToneError, true)
	}
	switch v.status.Kind {
	case StatusRestoring:
		return progress("Checking for a saved account", "Checking for a saved account…")
	case StatusDisconnected:
		return progress("Not connected", "No account is connected.")
	case StatusConnecting:
		return progress("Connecting to account", "Connecting to account…")
	case StatusCancellingConnect:
		return progress("Finishing account connection", "Finishing connection…")
	case StatusSigningOut:
		return progress("Removing saved sign-in", "Removing saved sign-in…")
	case StatusSignOutFailed:
		return failure(OperationErrorMessage(v.status.Error))
	case StatusReauthorizing:
		return progress("Reviewing Microsoft permissions", "Waiting for Microsoft permission review in your browser…")
	case StatusCancellingReauthorization:
		return progress("Finishing Microsoft permission review", "Finishing permission review…")
	case StatusReauthorizationFailed:
		return failure(ReauthorizationErrorMessage(v.status.Error))
	case StatusFailed:
		return failure(OperationErrorMessage(v.status.Error))
	default:
		return components.InfoBarSpec{}
	}
}

func (v *View) buildCacheRemovalError() {
	ui.Show(live(v, func() bool { return v.cacheRemovalError != nil }), func() {
		components.InfoBar(live(v, func() components.InfoBarSpec {
			message := CacheRemovalErrorMessage(v.cacheRemovalError)
			return components.InfoBarSpec{
				ID:              "account-cache-removal-error",
				Tone:            theme.ToneError,
				Message:         message,
				Alert:           true,
				AccessibleLabel: message,
			}
		}))
	})
}

// shownAccount is the account whose details are on screen, or nil.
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
	profile := acc.Profile
	label := profile.Label()
	caps := profile.Capabilities()

	signOut := func() {
		ui.Show(live(v, func() bool { return v.signOutLabel() != "" }), func() {
			dangerButton("sign-out", live(v, v.signOutLabel)).
				Disabled(live(v, func() bool { return v.workspaceOpening || v.busy })).
				OnClick(v.RequestSignOut)
		})
	}
	textRow := func(id, text string) components.InsetRow {
		return components.InsetRow{ID: id, Build: func() {
			components.PreferenceRow(components.PreferenceRowSpec{ID: "row", Title: text})
		}}
	}
	rows := []components.InsetRow{
		{ID: "identity", Build: func() {
			components.PreferenceRow(components.PreferenceRowSpec{
				ID:          "row",
				Title:       label,
				Description: live(v, func() string { return v.connectedAccountDescription(*acc) }),
				Leading:     func() { ui.Avatar(label, nil) },
				Trailing:    signOut,
			})
		}},
		textRow("provider", "Provider: "+providerLabel(acc.ProviderKind)),
		textRow("mail-access", MailAccessSummary(caps.Mail())),
		textRow("calendar-access", CalendarActionsSummary(caps.Calendar())),
		{ID: "sign-out-note", Build: func() {
			components.PreferenceRow(components.PreferenceRowSpec{
				ID:          "row",
				Description: components.Fixed("Signing out removes the saved sign-in and encrypted account cache from this device."),
			})
		}},
	}
	components.InsetGroup(components.InsetGroupSpec{
		ID:    "connected-account",
		Label: label,
		Rows:  components.Fixed(rows),
	})
	ui.Show(live(v, v.canReviewPermissions), v.buildPermissionReviewCard)
}

func (v *View) canReviewPermissions() bool {
	profile, ok := v.status.connectedProfile()
	return ok &&
		(v.status.Kind == StatusConnected || v.status.Kind == StatusReauthorizationFailed) &&
		profile.Capabilities().CanReviewWritePermission()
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
	header := components.InsetRow{ID: "header", Build: func() {
		components.PreferenceRow(components.PreferenceRowSpec{
			ID:      "row",
			Title:   "Permissions",
			Leading: func() { ui.Icon(icons.Shield).Style(s.FontSize(theme.Subtitle)) },
			Trailing: func() {
				ui.Show(live(v, func() bool { return v.pendingPermissionReview == nil }), func() {
					ui.Button("Review sign-in permissions").Key("review-app-permissions").
						Disabled(live(v, func() bool { return v.workspaceOpening || v.busy })).
						OnClick(func() { v.PreparePermissionReview(appaccount.PermissionCurrent) })
				})
			},
		})
	}}
	review := components.InsetRow{ID: "review", Build: v.buildPermissionDisclosure}
	components.InsetGroup(components.InsetGroupSpec{
		ID:    "account-permissions",
		Label: "Permissions",
		Rows: live(v, func() []components.InsetRow {
			if v.pendingPermissionReview == nil {
				return []components.InsetRow{header}
			}
			return []components.InsetRow{header, review}
		}),
	})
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
			ui.Row().Style(s.Gap(theme.SpaceS)).Children(func() {
				ui.PrimaryButton("Continue to Microsoft").Key("continue-permission-review").
					Disabled(live(v, func() bool { return v.busy || v.workspaceOpening })).
					OnClick(v.ContinuePermissionReview)
				ui.Button("Cancel").Key("cancel-permission-review").
					Disabled(live(v, func() bool { return v.busy })).
					OnClick(v.CancelPermissionReview)
			})
		})
}

type areaKind int

const (
	areaNone areaKind = iota
	areaProgress
	areaCancelSignIn
	areaCancelReview
	areaRestoreRetry
	areaProviders
	areaExchangeForm
)

// primaryArea identifies what stands below the account details. It is built
// anew when this value changes, and otherwise keeps its elements and focus.
type primaryArea struct {
	kind areaKind
	// progress is the text of an areaProgress.
	progress string
	// formSession tells one opening of the Exchange Server form from another.
	formSession uint64
}

func (v *View) primaryArea() primaryArea {
	switch v.status.Kind {
	case StatusRestoring:
		return primaryArea{kind: areaProgress, progress: "Checking account…"}
	case StatusSigningOut:
		return primaryArea{kind: areaProgress, progress: "Signing out…"}
	case StatusCancellingConnect:
		return primaryArea{kind: areaProgress, progress: "Finishing sign-in…"}
	case StatusCancellingReauthorization:
		return primaryArea{kind: areaProgress, progress: "Finishing permission review…"}
	case StatusConnecting:
		return primaryArea{kind: areaCancelSignIn}
	case StatusReauthorizing:
		return primaryArea{kind: areaCancelReview}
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
		buildProgressIndicator(area.progress)
	case areaCancelSignIn:
		ui.Row().Children(func() {
			ui.Button("Cancel sign-in").Key("cancel-sign-in").OnClick(v.CancelConnect)
		})
	case areaCancelReview:
		ui.Row().Children(func() {
			ui.Button("Cancel permission review").Key("cancel-permission-update").OnClick(v.CancelReauthorization)
		})
	case areaRestoreRetry:
		v.buildRestoreRetryRow()
	case areaProviders:
		v.buildProviders()
	case areaExchangeForm:
		v.buildEwsFormCard(v.ewsForm)
	}
}

func (v *View) buildRestoreRetryRow() {
	busy := live(v, func() bool { return v.busy })
	ui.Row().Style(s.Gap(theme.SpaceS)).Children(func() {
		ui.PrimaryButton("Retry account restore").Key("retry-account-restore").
			Disabled(busy).
			OnClick(v.StartRestore)
		ui.Show(live(v, func() bool { return v.signOutLabel() != "" }), func() {
			dangerButton("remove-saved-sign-in", live(v, v.signOutLabel)).
				Disabled(busy).
				OnClick(v.RequestSignOut)
		})
	})
}

func (v *View) buildProviders() {
	ui.Column().Key("account-providers").Style(s.Gap(theme.SpaceL)).Children(func() {
		v.buildMicrosoft365Card()
		v.buildExchangeEwsCard()
	})
}

// connectUnavailable reports whether a new sign-in cannot be started now.
func (v *View) connectUnavailable() bool { return v.busy || v.services.Workflow == nil }

func (v *View) buildMicrosoft365Card() {
	var trailing func()
	if v.services.Microsoft365SetupIssue == SetupIssueNone {
		trailing = func() {
			ui.PrimaryButton("Connect Microsoft 365 account").Key("connect-account").
				Disabled(live(v, v.connectUnavailable)).
				OnClick(v.ConnectMicrosoft365)
		}
	}
	components.InsetGroup(components.InsetGroupSpec{
		ID:    "microsoft365-provider",
		Label: "Microsoft 365",
		Rows: components.Fixed([]components.InsetRow{{ID: "provider", Build: func() {
			components.PreferenceRow(components.PreferenceRowSpec{
				ID:          "row",
				Title:       "Microsoft 365",
				Description: components.Fixed("Connect a Microsoft 365 or personal Microsoft account with Microsoft Graph through the system browser."),
				Leading:     func() { ui.Icon(icons.Envelope).Style(s.FontSize(theme.Subtitle)) },
				Trailing:    trailing,
			})
		}}}),
	})
	if v.services.Microsoft365SetupIssue != SetupIssueNone {
		components.InfoBar(components.Fixed(components.InfoBarSpec{
			ID:      "microsoft365-setup-status",
			Tone:    theme.ToneWarning,
			Message: v.services.Microsoft365SetupIssue.Message(),
		}))
		return
	}
	components.InsetGroup(components.InsetGroupSpec{
		ID:    "account-requested-access",
		Label: "Requested access",
		Rows: components.Fixed([]components.InsetRow{
			{ID: "header", Build: func() {
				components.PreferenceRow(components.PreferenceRowSpec{
					ID:      "row",
					Title:   "Requested access",
					Leading: func() { ui.Icon(icons.Shield).Style(s.FontSize(theme.Subtitle)) },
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
		}),
	})
}

func (v *View) buildExchangeEwsCard() {
	components.InsetGroup(components.InsetGroupSpec{
		ID:    "exchange-ews-provider",
		Label: "Exchange Server",
		Rows: components.Fixed([]components.InsetRow{{ID: "provider", Build: func() {
			components.PreferenceRow(components.PreferenceRowSpec{
				ID:          "row",
				Title:       "Exchange Server",
				Description: components.Fixed("Connect to an on-premises Exchange Server with EWS. Enter your mailbox and, optionally, your mail server; the EWS endpoint is discovered for you."),
				Leading:     func() { ui.Icon(icons.Server).Style(s.FontSize(theme.Subtitle)) },
				Trailing: func() {
					ui.Button("Connect Exchange Server…").Key("connect-exchange-ews").
						Disabled(live(v, v.connectUnavailable)).
						OnClick(v.OpenEwsForm)
				},
			})
		}}}),
	})
}

func (v *View) ewsInputsDisabled(f *EwsFormState) bool {
	return v.busy ||
		v.status.Kind == StatusConnecting ||
		v.status.Kind == StatusCancellingConnect ||
		f.DiscoveryStatus.isBusy() ||
		f.DiscoveryStatus.isConfirming()
}

func (v *View) buildEwsFormCard(f *EwsFormState) {
	disabled := live(v, func() bool { return v.ewsInputsDisabled(f) })
	field := func(id string, build func()) components.InsetRow {
		return components.InsetRow{ID: id, Build: func() { buildEwsFieldRow(build) }}
	}
	rows := []components.InsetRow{
		{ID: "header", Build: func() {
			components.PreferenceRow(components.PreferenceRowSpec{
				ID:          "row",
				Title:       "Exchange Server",
				Description: components.Fixed("Enter your mailbox details and, if you know it, your mail server hostname, such as mail.example.com. Discovery only sends your sign-in credentials if the HTTPS server requests authentication, and asks before contacting or connecting to another host."),
				Leading:     func() { ui.Icon(icons.Server).Style(s.FontSize(theme.Subtitle)) },
			})
		}},
		field("mailbox", func() { v.buildEwsMailboxField(f, disabled) }),
		field("auth-scheme", func() { v.buildEwsAuthScheme(f, disabled) }),
		field("username", func() { v.buildEwsUsernameField(f, disabled) }),
		field("password", func() { v.buildEwsPasswordField(f, disabled) }),
		field("mail-server", func() { v.buildEwsMailServerField(f, disabled) }),
		field("advanced", func() { v.buildEwsAdvanced(f, disabled) }),
	}
	ui.Form(func() {
		components.InsetGroup(components.InsetGroupSpec{
			ID:    "exchange-ews-form",
			Label: "Exchange Server",
			Rows:  components.Fixed(rows),
		})
		v.buildEwsDiscoveryFeedback(f)
		v.buildEwsFormActions(f, disabled)
	}).Key("ews-form")
}

// buildEwsFieldRow pads one field of the Exchange Server form as a row of its
// inset group.
func buildEwsFieldRow(build func()) {
	ui.Column().Key("field").Style(s.Padding(theme.SpaceM, theme.SpaceL), s.Gap(theme.SpaceS)).Children(build)
}

// ewsTextInput builds a text input of the form, which copies each edit of the
// user into the form's state with store.
func (v *View) ewsTextInput(value *ui.Signal[string], store func(text string)) *ui.TextInputElement {
	input := ui.TextInput(value)
	input.OnChange(func() { v.commit(func() { store(value.Peek()) }) })
	return input
}

func (v *View) buildEwsMailboxField(f *EwsFormState, disabled func() bool) {
	ui.Field("Mailbox address", func() {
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

// buildEwsAuthScheme builds the Auth scheme choice as a pill segmented control
// on its own row, Basic first.
func (v *View) buildEwsAuthScheme(f *EwsFormState, disabled func() bool) {
	ui.Field("Auth scheme", func() {
		components.PillSegmented(components.PillSegmentedSpec{
			ID:       "ews-auth-scheme",
			Label:    "Auth scheme",
			Selected: f.inputs.authScheme,
			Segments: func() []components.PillSegment {
				off := disabled()
				segments := make([]components.PillSegment, len(ewsAuthSchemes))
				for i, opt := range ewsAuthSchemes {
					segments[i] = components.PillSegment{Label: opt.label, Disabled: off}
				}
				return segments
			},
		}).OnChange(func() {
			v.commit(func() { f.AuthScheme = ewsAuthSchemes[f.inputs.authScheme.Peek()].scheme })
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
	ui.Field("Username", func() {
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
	ui.Field("Password", func() {
		v.ewsTextInput(f.inputs.password, func(text string) { f.Password = text }).
			Password(true).
			Key(fmt.Sprintf("ews-password-%d", f.secretSession)).
			Label("Password").
			Disabled(disabled)
	})
}

func (v *View) buildEwsMailServerField(f *EwsFormState, disabled func() bool) {
	ui.Field("Mail server (optional)", func() {
		v.ewsTextInput(f.inputs.mailServer, func(text string) {
			f.MailServer = text
			f.discoveryInputEdited()
		}).
			Placeholder("mail.example.com").
			Key("ews-mail-server").
			Label("Mail server (optional)").
			Disabled(disabled)
	})
	hint := live(v, func() string { return mailServerHint(f.MailServer) })
	ui.Show(func() bool { return hint() != "" }, func() {
		ui.Text(hint).Key("ews-mail-server-hint").
			Style(s.FontSize(theme.Caption), s.TextColor(theme.Of().TextMuted))
	})
}

func (v *View) buildEwsAdvanced(f *EwsFormState, disabled func() bool) {
	muted := s.Of(s.FontSize(theme.Caption), s.TextColor(theme.Of().TextMuted))
	ui.Collapsible("Advanced", f.inputs.advancedOpen, func() {
		ui.Column().Style(s.Gap(theme.SpaceS)).Children(func() {
			ui.Show(live(v, func() bool { return f.DiscoveredEndpoint != "" }), func() {
				ui.Text(live(v, func() string { return "Last discovered EWS endpoint: " + f.DiscoveredEndpoint })).
					Key("ews-discovered-endpoint").
					Style(muted)
			})
			ui.Field("EWS endpoint (optional)", func() {
				v.ewsTextInput(f.inputs.manualEndpoint, func(text string) {
					f.ManualEndpoint = text
					f.discoveryInputEdited()
				}).
					Placeholder("https://mail.example.com/EWS/Exchange.asmx").
					Key("ews-endpoint").
					Label("EWS endpoint (optional)").
					Disabled(disabled)
			})
			ui.Text("Leave this blank for automatic discovery. Enter a full HTTPS EWS URL only when Autodiscover is unavailable.").Key("ews-endpoint-help").
				Style(muted)
		})
	}).Key("ews-advanced").OnChange(func() {
		v.commit(func() { f.AdvancedOpen = f.inputs.advancedOpen.Peek() })
	})
}

func (v *View) buildEwsFormActions(f *EwsFormState, disabled func() bool) {
	label := live(v, func() string {
		if v.status.Kind == StatusConnecting || f.DiscoveryStatus == DiscoverySearching {
			return "Connecting…"
		}
		return "Connect"
	})
	ui.Row().Style(s.Gap(theme.SpaceS), s.Justify(s.End)).Children(func() {
		ui.Button("Cancel").Key("cancel-ews-form").
			Disabled(live(v, func() bool { return v.status.Kind == StatusCancellingConnect })).
			OnClick(v.CancelEwsForm)
		ui.PrimaryButton(label).Key("submit-ews-connection").
			Disabled(disabled).
			OnClick(v.ConnectEws)
	})
}

// discoveryNotice describes the progress or failure of discovery; the zero spec
// means there is nothing to say.
func discoveryNotice(f *EwsFormState) components.InfoBarSpec {
	notice := func(tone theme.Tone, message string) components.InfoBarSpec {
		return components.InfoBarSpec{ID: "ews-discovery-status", Tone: tone, Message: message}
	}
	switch f.DiscoveryStatus {
	case DiscoverySearching:
		return notice(theme.ToneInfo, "Searching for an EWS endpoint…")
	case DiscoveryCancelling:
		return notice(theme.ToneInfo, "Cancelling discovery…")
	case DiscoveryFailed:
		message := f.DiscoveryError
		if message == "" {
			message = OperationErrorMessage(appaccount.ErrAutodiscoverFailed)
		}
		return notice(theme.ToneWarning, message)
	default:
		return components.InfoBarSpec{}
	}
}

func (v *View) buildEwsDiscoveryFeedback(f *EwsFormState) {
	notice := live(v, func() components.InfoBarSpec { return discoveryNotice(f) })
	ui.Show(func() bool { return notice().ID != "" }, func() {
		components.InfoBar(notice)
	})
}

// buildDiscoveryConfirmationDialog asks before Autodiscover contacts another
// destination. Escape or a press outside declines.
func (v *View) buildDiscoveryConfirmationDialog() {
	ui.DialogFor(v.destinationPrompt, func(conf *appaccount.ExchangeEwsDiscoveryConfirmation, panel ui.Element) {
		panel.Key("ews-autodiscover-modal")
		dialogHeading("Confirm Autodiscover destination")
		prompt := fmt.Sprintf("Send %s to %s to continue Autodiscover?", conf.MailboxAddress(), conf.Destination())
		if conf.SendsCredentials() {
			prompt = fmt.Sprintf(
				"Allow Autodiscover to contact %s with %s and your sign-in credentials if requested?",
				conf.Destination(),
				conf.MailboxAddress(),
			)
		}
		ui.Text(prompt)
		dialogButtons(func() {
			ui.Button("Cancel").Key("cancel-ews-discovery").
				OnClick(v.CancelEwsDiscovery)
			ui.PrimaryButton("Approve").Key("continue-ews-discovery").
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

// buildEndpointConfirmationDialog asks before connecting to a discovered
// endpoint on an unapproved origin. Enter, Escape or a press outside declines.
func (v *View) buildEndpointConfirmationDialog() {
	ui.DialogFor(v.endpointPrompt, func(endpoint string, panel ui.Element) {
		f := v.ewsForm
		panel.Key("ews-endpoint-confirm-modal")
		dialogHeading("Confirm Exchange Server endpoint")
		mailbox := strings.TrimSpace(f.MailboxAddress)
		prompt := fmt.Sprintf("Allow Einfach Mail to connect to %s with %s and your sign-in credentials?", endpoint, mailbox)
		if f.AuthScheme == appaccount.EwsAuthBearer {
			prompt = fmt.Sprintf("Allow Einfach Mail to connect to %s for %s?", endpoint, mailbox)
		}
		ui.Text(prompt)
		dialogButtons(func() {
			ui.Button("Cancel").Key("cancel-ews-endpoint-confirm").
				AutoFocus().
				OnClick(v.CancelEwsEndpointConfirmation)
			ui.PrimaryButton("Connect").Key("confirm-ews-endpoint").
				OnClick(v.ApproveEwsEndpointConfirmation)
		})
	})
	ui.Watch(v.endpointPrompt.Get, func(shown, _ string) {
		if shown == "" {
			v.CancelEwsEndpointConfirmation()
		}
	})
}

func dialogHeading(title string) {
	ui.Text(title).
		Style(s.FontSize(theme.Subtitle), s.FontWeight(s.Bold)).
		Role(ui.RoleHeading).
		Level(2)
}

func dialogButtons(build func()) {
	ui.Row().Style(s.Gap(theme.SpaceS), s.Justify(s.End)).Children(build)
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

// dangerButton is a filled danger button, which keeps its fill while hovered or
// pressed.
func dangerButton(key string, label func() string) ui.Element {
	p := theme.Of()
	fill := s.Background(p.Danger.Base)
	return ui.Button(label).Key(key).
		Style(fill, s.TextColor(p.Danger.OnBase), s.BorderWidth(1), s.BorderColor(p.Danger.Base), s.Hover(fill), s.Pressed(fill))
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
