package account_test

import (
	"errors"
	"testing"

	"einfach-mail/internal/domain/account"
	"einfach-mail/internal/domain/mail"
	"einfach-mail/internal/domain/shared"
	"einfach-mail/internal/domain/shared/redacttest"
)

func accountID(t *testing.T, value string) shared.AccountID {
	t.Helper()
	id, err := shared.NewAccountID(value)
	if err != nil {
		t.Fatal(err)
	}
	return id
}

func newProfile(t *testing.T, identity account.Identity, capabilities account.Capabilities) account.Profile {
	t.Helper()
	profile, err := account.NewProfile(accountID(t, "account-id"), identity, capabilities)
	if err != nil {
		t.Fatalf("NewProfile(%+v): %v", identity, err)
	}
	return profile
}

func TestProfilePrefersDisplayNameForTheLabel(t *testing.T) {
	t.Parallel()
	profile := newProfile(t, account.Identity{
		DisplayName:       "  Ada Example  ",
		MailboxAddress:    "ada@example.test",
		UserPrincipalName: "ada@tenant.example.test",
	}, account.FullAccessCapabilities())

	if profile.Label() != "Ada Example" || profile.DisplayName() != "Ada Example" {
		t.Errorf("Label() = %q", profile.Label())
	}
	if box, _ := profile.Mailbox().Get(); box.Address() != "ada@example.test" {
		t.Errorf("mailbox = %q", box.Address())
	}
	if profile.UserPrincipalName() != "ada@tenant.example.test" {
		t.Errorf("UserPrincipalName() = %q", profile.UserPrincipalName())
	}
	if profile.ID() != accountID(t, "account-id") {
		t.Error("profile lost its ID")
	}
}

func TestProfileFallsBackToMailboxThenUserPrincipalName(t *testing.T) {
	t.Parallel()
	mailboxProfile := newProfile(t, account.Identity{
		MailboxAddress:    " ada@example.test ",
		UserPrincipalName: "ada@tenant.example.test",
	}, account.FullAccessCapabilities())
	upnProfile := newProfile(t, account.Identity{
		DisplayName:       "\t",
		UserPrincipalName: "ada@tenant.example.test",
	}, account.FullAccessCapabilities())

	if mailboxProfile.Label() != "ada@example.test" {
		t.Errorf("mailbox label = %q", mailboxProfile.Label())
	}
	if upnProfile.Label() != "ada@tenant.example.test" || upnProfile.Mailbox().IsSome() {
		t.Errorf("UPN label = %q", upnProfile.Label())
	}
}

func TestProfileRejectsMissingUserFacingIdentity(t *testing.T) {
	t.Parallel()
	identities := []account.Identity{
		{},
		{DisplayName: "  "},
		{DisplayName: " ", MailboxAddress: "\n", UserPrincipalName: "\u00A0"},
	}
	for _, identity := range identities {
		_, err := account.NewProfile(accountID(t, "account-id"), identity, account.FullAccessCapabilities())
		if !errors.Is(err, account.ErrMissingAccountLabel) {
			t.Errorf("NewProfile(%+v) error = %v", identity, err)
		}
	}
}

func TestProfileFormattingRedactsIdentityValues(t *testing.T) {
	t.Parallel()
	profile, err := account.NewProfile(accountID(t, "account-id-marker"), account.Identity{
		DisplayName:       "account-display-marker",
		MailboxAddress:    "mailbox-address-marker@example.test",
		UserPrincipalName: "user-principal-marker@example.test",
	}, account.FullAccessCapabilities())
	if err != nil {
		t.Fatal(err)
	}
	redacttest.AssertHides(t, profile,
		"account-id-marker", "account-display-marker", "mailbox-address-marker", "user-principal-marker")
}

func TestProfileRetainsReadOnlyMailCapabilities(t *testing.T) {
	t.Parallel()
	profile := newProfile(t, account.Identity{MailboxAddress: "ada@example.test"}, account.ReadOnlyMailCapabilities())
	capabilities := profile.Capabilities()
	if !capabilities.Mail().IsReadOnly() || capabilities.CanReviewWritePermission() {
		t.Error("read-only capabilities allow writes or permission review")
	}
	if capabilities.Calendar() != (account.CalendarCapabilities{}) {
		t.Errorf("calendar = %v, want unavailable", capabilities.Calendar())
	}
}

func TestMailCapabilitiesOnlyIncludeTheRequestedActions(t *testing.T) {
	t.Parallel()
	capabilities := account.NewMailCapabilities(account.MailActionSetReadState)
	if capabilities.IsReadOnly() || !capabilities.Supports(account.MailActionSetReadState) {
		t.Error("requested action is missing")
	}
	for action := account.MailActionSetFollowUpFlagStatus; action <= account.MailActionMoveFolder; action++ {
		if capabilities.Supports(action) {
			t.Errorf("unrequested %v is supported", action)
		}
	}
	combined := account.NewCapabilities(capabilities, account.ViewOnlyCalendarCapabilities())
	if combined.CanReviewWritePermission() {
		t.Error("NewCapabilities enabled permission review")
	}
}

func TestMailCapabilitiesIgnoreUndefinedActions(t *testing.T) {
	t.Parallel()
	capabilities := account.NewMailCapabilities(account.MailAction(0), account.MailAction(99), account.MailAction(-1))
	if !capabilities.IsReadOnly() || capabilities.Supports(account.MailAction(0)) {
		t.Error("an undefined action was recorded")
	}
	if !account.NewMailCapabilities().IsReadOnly() {
		t.Error("an empty set is not read-only")
	}
}

func TestFullMailAccessIncludesMarkFolderReadButNotUnimplementedActions(t *testing.T) {
	t.Parallel()
	capabilities := account.FullMailCapabilities()
	if !capabilities.Supports(account.MailActionMarkFolderRead) {
		t.Error("full access lacks MarkFolderRead")
	}
	for _, action := range []account.MailAction{
		account.MailActionReplyAll,
		account.MailActionForward,
		account.MailActionCreateFolder,
		account.MailActionRenameFolder,
		account.MailActionMoveFolder,
		account.MailActionDeleteFolder,
		account.MailActionEmptyFolder,
	} {
		if capabilities.Supports(action) {
			t.Errorf("full access enables unimplemented %v", action)
		}
	}
}

func TestFolderDeleteAndEmptyAreDistinctWriteCapabilities(t *testing.T) {
	t.Parallel()
	actions := []struct {
		action account.MailAction
		name   string
	}{
		{account.MailActionDeleteFolder, "DeleteFolder"},
		{account.MailActionEmptyFolder, "EmptyFolder"},
	}
	for _, tc := range actions {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			capabilities := account.NewMailCapabilities(tc.action)
			if !capabilities.Supports(tc.action) || capabilities.IsReadOnly() {
				t.Errorf("%v is not a supported write action", tc.action)
			}
			if capabilities.Supports(account.MailActionEmptyDeletedItems) {
				t.Errorf("%v enabled EmptyDeletedItems", tc.action)
			}
			if got := tc.action.String(); got != tc.name {
				t.Errorf("String() = %q, want %q", got, tc.name)
			}
			if got, want := capabilities.String(), "MailCapabilities["+tc.name+"]"; got != want {
				t.Errorf("capabilities String() = %q, want %q", got, want)
			}
		})
	}
	only := account.NewMailCapabilities(account.MailActionDeleteFolder)
	if only.Supports(account.MailActionEmptyFolder) {
		t.Error("DeleteFolder enabled EmptyFolder")
	}
	if account.MailActionEmptyFolder+1 != account.MailAction(27) ||
		account.NewMailCapabilities(account.MailActionEmptyFolder+1).Supports(account.MailActionEmptyFolder+1) {
		t.Error("an action past EmptyFolder is recorded")
	}
}

func TestMoveActionIsDeleteOnlyForDeletedItems(t *testing.T) {
	t.Parallel()
	if got := account.MailActionForMoveTo(shared.Some(mail.FolderKindDeletedItems)); got != account.MailActionDelete {
		t.Errorf("DeletedItems needs %v", got)
	}
	for _, kind := range []mail.FolderKind{
		mail.FolderKindInbox,
		mail.FolderKindSentItems,
		mail.FolderKindDrafts,
		mail.FolderKindArchive,
		mail.FolderKindJunkEmail,
	} {
		if got := account.MailActionForMoveTo(shared.Some(kind)); got != account.MailActionMove {
			t.Errorf("%v needs %v", kind, got)
		}
	}
	if got := account.MailActionForMoveTo(shared.None[mail.FolderKind]()); got != account.MailActionMove {
		t.Errorf("an ordinary folder needs %v", got)
	}
}

func TestCalendarCapabilitiesDistinguishUnavailableAndViewOnly(t *testing.T) {
	t.Parallel()
	var unavailable account.CalendarCapabilities
	if unavailable.Supports(account.CalendarActionViewEvents) || unavailable.IsReadOnly() {
		t.Error("unavailable calendar can view events or is read-only")
	}
	viewOnly := account.ViewOnlyCalendarCapabilities()
	if !viewOnly.Supports(account.CalendarActionViewEvents) || !viewOnly.IsReadOnly() {
		t.Error("view-only calendar cannot view events")
	}
	for _, action := range []account.CalendarAction{
		account.CalendarActionCreateEvent,
		account.CalendarActionUpdateEvent,
		account.CalendarActionDeleteEvent,
	} {
		if viewOnly.Supports(action) {
			t.Errorf("view-only calendar supports %v", action)
		}
	}
}

func TestEveryCalendarWriteCapabilityAlsoEnablesEventViewing(t *testing.T) {
	t.Parallel()
	for _, action := range []account.CalendarAction{
		account.CalendarActionCreateEvent,
		account.CalendarActionUpdateEvent,
		account.CalendarActionDeleteEvent,
	} {
		capabilities := account.NewCalendarCapabilities(action)
		if !capabilities.Supports(account.CalendarActionViewEvents) || !capabilities.Supports(action) {
			t.Errorf("%v did not enable viewing", action)
		}
		if capabilities.IsReadOnly() {
			t.Errorf("%v is read-only", action)
		}
	}
	if account.NewCalendarCapabilities(account.CalendarAction(0)) != (account.CalendarCapabilities{}) {
		t.Error("an undefined calendar action was recorded")
	}
}

func TestFullAccessIncludesAllImplementedActionsAndPermissionReview(t *testing.T) {
	t.Parallel()
	capabilities := account.FullAccessCapabilities()
	for _, action := range []account.MailAction{
		account.MailActionSetReadState,
		account.MailActionSetFollowUpFlagStatus,
		account.MailActionSend,
		account.MailActionReply,
		account.MailActionMove,
		account.MailActionDelete,
		account.MailActionSetJunkStatus,
		account.MailActionCopy,
		account.MailActionMarkFolderRead,
	} {
		if !capabilities.Mail().Supports(action) {
			t.Errorf("full access lacks %v", action)
		}
	}
	if !capabilities.CanReviewWritePermission() {
		t.Error("full access lacks permission review")
	}
	if capabilities.Calendar() != account.FullCalendarCapabilities() {
		t.Errorf("calendar = %v", capabilities.Calendar())
	}
	for action := account.CalendarActionViewEvents; action <= account.CalendarActionDeleteEvent; action++ {
		if !capabilities.Calendar().Supports(action) {
			t.Errorf("full access lacks %v", action)
		}
	}
}

func TestErrorMessageAndNames(t *testing.T) {
	t.Parallel()
	if got := account.ErrMissingAccountLabel.Error(); got != "account profile has no display name or address" {
		t.Errorf("message = %q", got)
	}
	if got := account.MailActionMarkFolderRead.String(); got != "MarkFolderRead" {
		t.Errorf("name = %q", got)
	}
	if got := account.CalendarActionDeleteEvent.String(); got != "DeleteEvent" {
		t.Errorf("name = %q", got)
	}
	if got := account.ViewOnlyCalendarCapabilities().String(); got != "CalendarCapabilities[ViewEvents]" {
		t.Errorf("String() = %q", got)
	}
}

func TestAllDayEventWritesAreTheirOwnCalendarCapability(t *testing.T) {
	t.Parallel()
	full := account.FullCalendarCapabilities()
	if !full.Supports(account.CalendarActionWriteAllDayEvents) {
		t.Error("full calendar capabilities must include all-day event writes")
	}
	timed := account.TimedCalendarCapabilities()
	if timed.Supports(account.CalendarActionWriteAllDayEvents) {
		t.Error("timed-only calendar capabilities must not include all-day event writes")
	}
	for _, action := range []account.CalendarAction{
		account.CalendarActionViewEvents,
		account.CalendarActionCreateEvent,
		account.CalendarActionUpdateEvent,
		account.CalendarActionDeleteEvent,
	} {
		if !timed.Supports(action) {
			t.Errorf("timed-only calendar capabilities must still support %v", action)
		}
	}
	if account.ViewOnlyCalendarCapabilities().Supports(account.CalendarActionWriteAllDayEvents) {
		t.Error("view-only calendar supports all-day event writes")
	}
	allDayOnly := account.NewCalendarCapabilities(account.CalendarActionWriteAllDayEvents)
	if !allDayOnly.Supports(account.CalendarActionViewEvents) || allDayOnly.IsReadOnly() {
		t.Error("an all-day write must also enable viewing and count as a write")
	}
}

func TestEventReminderOnlineMeetingAndRecurringWritesAreTheirOwnCalendarCapabilities(t *testing.T) {
	t.Parallel()
	for _, action := range []account.CalendarAction{
		account.CalendarActionWriteEventReminders,
		account.CalendarActionWriteOnlineMeetings,
		account.CalendarActionWriteRecurringEvents,
		account.CalendarActionWriteMeetingInvites,
	} {
		if !account.FullCalendarCapabilities().Supports(action) {
			t.Errorf("full calendar capabilities lack %v", action)
		}
		if account.TimedCalendarCapabilities().Supports(action) {
			t.Errorf("timed-only calendar capabilities include %v", action)
		}
		if account.ViewOnlyCalendarCapabilities().Supports(action) {
			t.Errorf("view-only calendar capabilities include %v", action)
		}
		only := account.NewCalendarCapabilities(action)
		if !only.Supports(account.CalendarActionViewEvents) || only.IsReadOnly() {
			t.Errorf("%v alone must enable viewing and count as a write", action)
		}
		if only.Supports(account.CalendarActionCreateEvent) || only.Supports(account.CalendarActionUpdateEvent) {
			t.Errorf("%v alone must not enable creating or updating", action)
		}
	}
	if got := account.CalendarActionWriteEventReminders.String(); got != "WriteEventReminders" {
		t.Errorf("name = %q", got)
	}
	if got := account.CalendarActionWriteOnlineMeetings.String(); got != "WriteOnlineMeetings" {
		t.Errorf("name = %q", got)
	}
	if got := account.CalendarActionWriteRecurringEvents.String(); got != "WriteRecurringEvents" {
		t.Errorf("name = %q", got)
	}
	if got := account.CalendarActionWriteMeetingInvites.String(); got != "WriteMeetingInvites" {
		t.Errorf("name = %q", got)
	}
	want := "CalendarCapabilities[ViewEvents CreateEvent UpdateEvent DeleteEvent WriteAllDayEvents " +
		"WriteEventReminders WriteOnlineMeetings WriteRecurringEvents WriteMeetingInvites]"
	if got := account.FullCalendarCapabilities().String(); got != want {
		t.Errorf("String() = %q, want %q", got, want)
	}
	if account.NewCalendarCapabilities(account.CalendarActionWriteMeetingInvites + 1).Supports(
		account.CalendarActionWriteMeetingInvites + 1) {
		t.Error("an action outside the defined set must be ignored")
	}
}
