package account

import (
	"errors"
	"strings"

	appaccount "einfach-mail/internal/application/account"
	appshared "einfach-mail/internal/application/shared"
	domainaccount "einfach-mail/internal/domain/account"
)

// SetupIssue describes a configuration issue that prevents Microsoft 365 sign-in.
type SetupIssue int

// Supported Microsoft 365 setup issues.
const (
	SetupIssueNone SetupIssue = iota
	SetupIssueMissingClientID
	SetupIssueInvalidClientID
	SetupIssueMissingCallbackPort
	SetupIssueInvalidCallbackPort
	SetupIssueExchangeSettingsUnavailable
)

// Message returns a user-safe explanation of the setup issue.
func (i SetupIssue) Message() string {
	switch i {
	case SetupIssueMissingClientID:
		return "Account sign-in is not configured. Set EINFACH_MAIL_ENTRA_CLIENT_ID to a Microsoft public client app ID."
	case SetupIssueInvalidClientID:
		return "The Microsoft public client app ID is invalid. Check EINFACH_MAIL_ENTRA_CLIENT_ID."
	case SetupIssueMissingCallbackPort:
		return "Sign-in needs a registered loopback port. Set EINFACH_MAIL_ENTRA_CALLBACK_PORT to the port registered for http://127.0.0.1."
	case SetupIssueInvalidCallbackPort:
		return "The OAuth callback port must be a nonzero TCP port registered for http://127.0.0.1."
	case SetupIssueExchangeSettingsUnavailable:
		return "Exchange account settings are unavailable. Check the Linux configuration directory and try again."
	default:
		return ""
	}
}

// OperationErrorMessage maps an account workflow error to user-safe copy.
func OperationErrorMessage(err error) string {
	switch {
	case errors.Is(err, appaccount.ErrSignInCancelled):
		return "Sign-in was cancelled."
	case errors.Is(err, appshared.ErrAccessDenied):
		return "The server denied access. Check the account details and your organization's policies."
	case errors.Is(err, appaccount.ErrInvalidConnectionDetails):
		return "The Exchange endpoint or sign-in details are invalid. Check them and try again."
	case errors.Is(err, appaccount.ErrInvalidDiscoverySeed):
		return "Enter a valid mail server hostname or HTTPS URL, or leave it blank."
	case errors.Is(err, appaccount.ErrAutodiscoverAuthRequired):
		return "This server requires your username and password for Autodiscover. Check them above and try again, or enter the HTTPS EWS endpoint under Advanced."
	case errors.Is(err, appaccount.ErrAutodiscoverFailed):
		return "Autodiscover could not find an EWS endpoint. Expand Advanced to enter the HTTPS EWS endpoint manually."
	case errors.Is(err, appaccount.ErrAccessTokenRejected):
		return "The server rejected the saved sign-in. Connect your account again."
	case errors.Is(err, appaccount.ErrSignInExpired):
		return "The saved sign-in has expired. Connect your account again."
	case errors.Is(err, appshared.ErrCredentialStoreUnavailable):
		return "Linux Secret Service is unavailable. Unlock your keyring and try again."
	case errors.Is(err, appaccount.ErrProfileUnavailable):
		return "The server did not return the account details needed to identify this account."
	case errors.Is(err, appshared.ErrServiceUnavailable):
		return "The account service is unavailable. Check your connection and try again."
	case errors.Is(err, appaccount.ErrSignInFailed):
		return "Sign-in could not be completed. Try again."
	case errors.Is(err, appaccount.ErrAccountAlreadyConnected):
		return "An account is already connected."
	case errors.Is(err, appaccount.ErrAccountNotConnected):
		return "No account is connected."
	case errors.Is(err, appshared.ErrAccountMismatch):
		return "The server returned a different account. Restore the expected account before replacing this saved sign-in."
	case errors.Is(err, appaccount.ErrSavedAccountIdentityUnavailable):
		return "The saved sign-in has no verified account identity. Retry restore before removing it or signing in with another account."
	case errors.Is(err, appshared.ErrOperationInProgress):
		return "An account operation is already running. Wait for it to finish and try again."
	default:
		return "The account operation failed. Try again."
	}
}

// ReauthorizationErrorMessage maps a permission-review error to user-safe copy.
func ReauthorizationErrorMessage(err error) string {
	switch {
	case errors.Is(err, appaccount.ErrSignInCancelled):
		return "Permission review was cancelled."
	case errors.Is(err, appshared.ErrAccountMismatch):
		return "Microsoft returned a different account. Your saved sign-in was not changed."
	default:
		return OperationErrorMessage(err)
	}
}

// CacheOpenErrorMessage maps a session cache-open error to user-safe copy.
func CacheOpenErrorMessage(err error) string {
	switch {
	case errors.Is(err, appshared.ErrCacheInUse):
		return "Another Einfach Mail operation is opening or using this account cache. Wait for it to finish, or close the other account view and try again."
	case errors.Is(err, appshared.ErrCacheMissingEncryptionKey):
		return "The encrypted account cache key is missing. Remove the local cache before syncing again."
	case errors.Is(err, appshared.ErrCacheUnavailable):
		return "The encrypted account cache could not be opened. Check that the cache files are accessible and your Linux keyring is unlocked, then try again."
	default:
		return "The account cache could not be opened. Try again."
	}
}

// CacheRemovalErrorMessage maps a sign-out cache removal error to user-safe copy.
func CacheRemovalErrorMessage(err error) string {
	switch {
	case errors.Is(err, appshared.ErrCacheInUse):
		return "Another Einfach Mail operation is opening or using this account cache. Wait for it to finish, or close the other account view and try again."
	case errors.Is(err, appshared.ErrOperationInProgress):
		return "A mail or calendar operation is still active. Wait for it to finish, then try signing out again."
	case errors.Is(err, appaccount.ErrPendingMailSend):
		return "A previous send needs review. Open Mail, check Sent Items, and resolve it before signing out."
	case errors.Is(err, appaccount.ErrPendingCalendarEventCreation):
		return "A calendar event may already exist on the calendar server. Open Calendar and resolve the saved operation before signing out."
	case errors.Is(err, appshared.ErrCacheMissingEncryptionKey):
		return "The encrypted account cache key is missing. Remove the local cache before syncing again."
	case errors.Is(err, appshared.ErrCacheInvalidData), errors.Is(err, appshared.ErrCacheAccountMismatch):
		return "The account cache could not be verified for removal. Your account is still signed in."
	case errors.Is(err, appshared.ErrCacheUnavailable):
		return "The encrypted cache could not be read or removed. Check that the cache files are accessible and your Linux keyring is unlocked, then try again."
	default:
		return "The account cache could not be removed. Your account is still signed in."
	}
}

// PermissionReviewDisclosure explains the requested Microsoft Graph permission scopes.
func PermissionReviewDisclosure(request appaccount.PermissionRequest) string {
	const fullScopeSummary = "Microsoft will review the delegated permissions: User.Read, Mail.ReadWrite, Mail.Send, MailboxSettings.Read, Contacts.Read, Calendars.ReadWrite, and offline_access."
	switch request {
	case appaccount.PermissionCurrent:
		return fullScopeSummary + " MailboxSettings.Read is used to read your mail category names and colors. " +
			"Contacts.Read is used to suggest email addresses while composing messages. " +
			"Continue opens Microsoft in your system browser."
	case appaccount.PermissionMailReadWrite:
		return fullScopeSummary + " Mail.ReadWrite is used to set read state, update or clear follow-up flags, move messages between folders, manage mail folders, and delete selected messages. " +
			"This permission review does not repeat the failed action. Continue opens Microsoft in your system browser."
	case appaccount.PermissionCalendarReadWrite:
		return fullScopeSummary + " Calendars.ReadWrite is used to create, read, update, and delete supported calendar events. " +
			"This permission review does not repeat the failed action. Continue opens Microsoft in your system browser. Reopen Calendar and retry the event after review."
	case appaccount.PermissionSendMail:
		return fullScopeSummary + " Mail.Send is used to send mail, replies, reply-alls, and forwards as this account. " +
			"This permission review does not send the message automatically. Continue opens Microsoft in your system browser."
	default:
		return "Review the requested Microsoft account permissions in your system browser."
	}
}

// MailAccessSummary formats the account's declared mail capabilities.
func MailAccessSummary(capabilities domainaccount.MailCapabilities) string {
	actions := []string{"read messages"}
	for _, entry := range []struct {
		action domainaccount.MailAction
		label  string
	}{
		{domainaccount.MailActionSetReadState, "mark read or unread"},
		{domainaccount.MailActionSetFollowUpFlagStatus, "set or clear follow-up flags"},
		{domainaccount.MailActionSend, "send"},
		{domainaccount.MailActionReply, "reply"},
		{domainaccount.MailActionReplyAll, "reply all"},
		{domainaccount.MailActionForward, "forward"},
		{domainaccount.MailActionMove, "move or archive"},
		{domainaccount.MailActionDelete, "delete"},
	} {
		if capabilities.Supports(entry.action) {
			actions = append(actions, entry.label)
		}
	}
	return "Mail actions: " + strings.Join(actions, ", ") + "."
}

// CalendarActionsSummary formats the account's declared calendar capabilities.
func CalendarActionsSummary(capabilities domainaccount.CalendarCapabilities) string {
	var actions []string
	for _, entry := range []struct {
		action domainaccount.CalendarAction
		label  string
	}{
		{domainaccount.CalendarActionViewEvents, "view events"},
		{domainaccount.CalendarActionCreateEvent, "create events"},
		{domainaccount.CalendarActionUpdateEvent, "update events"},
		{domainaccount.CalendarActionDeleteEvent, "delete events"},
		{domainaccount.CalendarActionWriteAllDayEvents, "write all-day events"},
		{domainaccount.CalendarActionWriteEventReminders, "write event reminders"},
		{domainaccount.CalendarActionWriteOnlineMeetings, "write online meetings"},
	} {
		if capabilities.Supports(entry.action) {
			actions = append(actions, entry.label)
		}
	}
	if len(actions) == 0 {
		return "Calendar actions: unavailable."
	}
	return "Calendar actions: " + strings.Join(actions, ", ") + "."
}

func providerLabel(kind appaccount.ProviderKind) string {
	switch kind {
	case appaccount.ProviderMicrosoftGraph:
		return "Microsoft Graph (Microsoft 365)"
	case appaccount.ProviderExchangeEws:
		return "Exchange Web Services (Exchange Server)"
	default:
		return "Other provider"
	}
}

// mailServerHint previews where discovery will go first for the entered mail
// server, or says what the field accepts. It is empty for a blank field.
func mailServerHint(raw string) string {
	if strings.TrimSpace(raw) == "" {
		return ""
	}
	if host, ok := appaccount.ExchangeEwsDiscoverySeedHost(raw); ok {
		return "Autodiscover will contact " + host + " first."
	}
	return "Enter a mail server hostname such as mail.example.com, or an HTTPS URL."
}
