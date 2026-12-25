package account

import (
	"errors"
	"strings"

	appaccount "einfach-mail/internal/application/account"
	appshared "einfach-mail/internal/application/shared"
	domainaccount "einfach-mail/internal/domain/account"
)

type SetupIssue int

const (
	SetupIssueNone SetupIssue = iota
	SetupIssueMissingClientID
	SetupIssueInvalidClientID
	SetupIssueMissingCallbackPort
	SetupIssueInvalidCallbackPort
	SetupIssueExchangeSettingsUnavailable
)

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

// OperationErrorMessage returns copy that is safe to show the user.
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
		return "This server needs your username and password to find your account. Check them, or enter the server URL under Advanced."
	case errors.Is(err, appaccount.ErrAutodiscoverFailed):
		return "Your Exchange server could not be found. Enter its URL under Advanced."
	case errors.Is(err, appaccount.ErrAccessTokenRejected):
		return "The server rejected the saved sign-in. Remove it, then sign in again."
	case errors.Is(err, appaccount.ErrSignInExpired):
		return "The saved sign-in has expired. Remove it, then sign in again."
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
		return "The saved sign-in could not be verified. Retry before removing it or using another account."
	case errors.Is(err, appshared.ErrOperationInProgress):
		return "An account operation is already running. Wait for it to finish and try again."
	default:
		return "The account operation failed. Try again."
	}
}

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

const newerCacheMessage = "A newer version of Einfach Mail updated the local cache. Update the app to use it."

func CacheOpenErrorMessage(err error) string {
	switch {
	case errors.Is(err, appshared.ErrCacheInUse):
		return "This account is busy. Wait a moment and try again."
	case errors.Is(err, appshared.ErrCacheMissingEncryptionKey):
		return "The encrypted account cache key is missing. Remove the local cache before syncing again."
	case errors.Is(err, appshared.ErrCacheNewerSchema):
		return newerCacheMessage
	case errors.Is(err, appshared.ErrCacheUnavailable):
		return "The saved mail could not be opened. Unlock your keyring and try again."
	default:
		return "The account cache could not be opened. Try again."
	}
}

func CacheRemovalErrorMessage(err error) string {
	switch {
	case errors.Is(err, appshared.ErrCacheInUse):
		return "This account is busy. Wait a moment and try again."
	case errors.Is(err, appshared.ErrOperationInProgress):
		return "A mail or calendar operation is still active. Wait for it to finish, then try signing out again."
	case errors.Is(err, appaccount.ErrPendingMailSend):
		return "A previous send needs review. Open Mail, check Sent Items, and resolve it before signing out."
	case errors.Is(err, appaccount.ErrPendingCalendarEventCreation):
		return "A new event may already exist. Open Calendar and check its status before signing out."
	case errors.Is(err, appshared.ErrCacheMissingEncryptionKey):
		return "The encrypted account cache key is missing. Remove the local cache before syncing again."
	case errors.Is(err, appshared.ErrCacheNewerSchema):
		return newerCacheMessage
	case errors.Is(err, appshared.ErrCacheInvalidData), errors.Is(err, appshared.ErrCacheAccountMismatch):
		return "The account cache could not be verified for removal. Your account is still signed in."
	case errors.Is(err, appshared.ErrCacheUnavailable):
		return "The saved mail could not be removed. Unlock your keyring and try again."
	default:
		return "The account cache could not be removed. Your account is still signed in."
	}
}

func PermissionReviewDisclosure(request appaccount.PermissionRequest) string {
	const review = "Microsoft will ask you to review this app's access in your browser."
	switch request {
	case appaccount.PermissionMailReadWrite, appaccount.PermissionCalendarReadWrite:
		return review + " Then try your change again."
	case appaccount.PermissionSendMail:
		return review + " Your message is not sent until you press Send again."
	default:
		return review
	}
}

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

func mailServerHint(raw string) string {
	if strings.TrimSpace(raw) == "" {
		return ""
	}
	if host, ok := appaccount.ExchangeEwsDiscoverySeedHost(raw); ok {
		return "Autodiscover will contact " + host + " first."
	}
	return "Enter a mail server hostname such as mail.example.com, or an HTTPS URL."
}
