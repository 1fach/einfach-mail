package transport_test

import (
	"errors"
	"net/url"
	"strings"
	"testing"
	"time"

	"einfach-mail/internal/domain/calendar"
	"einfach-mail/internal/domain/mail"
	"einfach-mail/internal/domain/shared"
	"einfach-mail/internal/domain/shared/redacttest"
	"einfach-mail/internal/providers/msgraph/transport"
)

func mustProdAuthority(t *testing.T) transport.Authority {
	t.Helper()
	ep, err := url.Parse("https://graph.microsoft.com/v1.0/me?$select=id")
	if err != nil {
		t.Fatalf("url.Parse: %v", err)
	}
	auth, err := transport.NewAuthorityFromProfileEndpoint(ep)
	if err != nil {
		t.Fatalf("NewAuthorityFromProfileEndpoint: %v", err)
	}
	return auth
}

func mustCalendarView(t *testing.T) calendar.ViewReference {
	t.Helper()
	account, err := shared.NewAccountID("account-synthetic")
	if err != nil {
		t.Fatal(err)
	}
	return calendar.NewViewReference(account, mustCalendarViewRange(t))
}

func mustCalendarViewRange(t *testing.T) calendar.ViewRange {
	t.Helper()
	startDate, err := calendar.NewDate(2030, time.January, 7)
	if err != nil {
		t.Fatalf("NewDate start: %v", err)
	}
	endDate, err := calendar.NewDate(2030, time.January, 14)
	if err != nil {
		t.Fatalf("NewDate end: %v", err)
	}
	vr, err := calendar.NewViewRange(startDate.MidnightUTC(), endDate.MidnightUTC(), startDate, endDate)
	if err != nil {
		t.Fatalf("NewViewRange: %v", err)
	}
	return vr
}

func TestAuthority_RejectsUnsafeOriginsAndOpaqueLinks(t *testing.T) {
	t.Parallel()

	prod := mustProdAuthority(t)

	for _, rawEP := range []string{
		"http://graph.microsoft.com/v1.0/me",
		"https://evil.example/v1.0/me",
		"https://graph.microsoft.com:8443/v1.0/me",
		"https://graph.microsoft.com/beta/me",
		"http://127.0.0.1:45879/v1.0/me",
	} {
		ep, _ := url.Parse(rawEP)
		if _, err := transport.NewAuthorityFromProfileEndpoint(ep); !errors.Is(err, transport.ErrUnsafeLink) {
			t.Fatalf("NewAuthorityFromProfileEndpoint(%q) err = %v, want ErrUnsafeLink", rawEP, err)
		}
	}

	for _, link := range []string{
		"https://example.test/v1.0/me/messages",
		"https://graph.microsoft.com/v1.0.evil/me",
		"https://graph.microsoft.com/v1.0/../beta/me",
		"https://graph.microsoft.com/v1.0/me#fragment",
		"https://user@graph.microsoft.com/v1.0/me",
		"http://graph.microsoft.com/v1.0/me",
		"https://graph.microsoft.com:444/v1.0/me",
	} {
		if _, err := prod.OpaqueLink(link); !errors.Is(err, transport.ErrUnsafeLink) {
			t.Fatalf("OpaqueLink(%q) err = %v, want ErrUnsafeLink", link, err)
		}
	}

	opaque := "https://graph.microsoft.com/v1.0/me/messages?$skiptoken=A%2FB%3D"
	got, err := prod.OpaqueLink(opaque)
	if err != nil {
		t.Fatalf("OpaqueLink valid: %v", err)
	}
	if got.Raw() != opaque {
		t.Fatalf("OpaqueLink normalized %q to %q", opaque, got.Raw())
	}
	redacttest.AssertHides(t, got, "skiptoken", "graph.microsoft.com")
}

func TestAuthority_PathSegmentEscapingAndWellKnownAliases(t *testing.T) {
	t.Parallel()

	prod := mustProdAuthority(t)

	deltaURL, err := prod.FolderMessageDeltaURL("folder/id with space")
	if err != nil {
		t.Fatalf("FolderMessageDeltaURL: %v", err)
	}
	if !strings.Contains(deltaURL.Raw(), "/v1.0/me/mailFolders/folder%2Fid%20with%20space/messages/delta") {
		t.Fatalf("unexpected delta URL: %q", deltaURL.Raw())
	}

	eventURL, err := prod.CalendarEventURL("event/id+1")
	if err != nil {
		t.Fatalf("CalendarEventURL: %v", err)
	}
	if !strings.HasSuffix(eventURL.Raw(), "/v1.0/me/events/event%2Fid+1") {
		t.Fatalf("unexpected event URL: %q", eventURL.Raw())
	}

	for _, tc := range []struct {
		kind  mail.FolderKind
		alias string
	}{
		{mail.FolderKindInbox, "inbox"},
		{mail.FolderKindSentItems, "sentitems"},
		{mail.FolderKindDrafts, "drafts"},
		{mail.FolderKindArchive, "archive"},
		{mail.FolderKindDeletedItems, "deleteditems"},
		{mail.FolderKindJunkEmail, "junkemail"},
	} {
		got, err := prod.WellKnownFolderURL(tc.kind)
		if err != nil {
			t.Fatalf("WellKnownFolderURL(%v): %v", tc.kind, err)
		}
		if !strings.Contains(got.Raw(), "/v1.0/me/mailFolders/"+tc.alias+"?") {
			t.Fatalf("WellKnownFolderURL(%v) = %q, missing alias %q", tc.kind, got.Raw(), tc.alias)
		}
	}
}

func TestAuthority_CalendarDeltaResetLink(t *testing.T) {
	t.Parallel()

	prod := mustProdAuthority(t)
	vr := mustCalendarView(t)

	valid := "https://graph.microsoft.com/v1.0/me/calendarView/delta?startDateTime=2030-01-07T00%3A00%3A00Z&endDateTime=2030-01-14T00%3A00%3A00Z&$deltatoken="
	got, err := prod.CalendarDeltaResetLink(vr, valid)
	if err != nil {
		t.Fatalf("valid CalendarDeltaResetLink failed: %v", err)
	}
	if got.Raw() != valid {
		t.Fatalf("got %q, want %q", got.Raw(), valid)
	}

	invalidLinks := []string{
		"https://example.test/v1.0/me/calendarView/delta?startDateTime=2030-01-07T00%3A00%3A00Z&endDateTime=2030-01-14T00%3A00%3A00Z&$deltatoken=",
		"http://graph.microsoft.com/v1.0/me/calendarView/delta?startDateTime=2030-01-07T00%3A00%3A00Z&endDateTime=2030-01-14T00%3A00%3A00Z&$deltatoken=",
		"https://graph.microsoft.com/v1.0/me/calendarView/delta?startDateTime=2030-01-07T00%3A00%3A00Z&endDateTime=2030-01-21T00%3A00%3A00Z&$deltatoken=",
		"https://graph.microsoft.com/v1.0/me/calendarView/delta?startDateTime=2030-01-07T00%3A00%3A00Z&endDateTime=2030-01-14T00%3A00%3A00Z",
		"https://graph.microsoft.com/v1.0/me/calendarView/delta?startDateTime=2030-01-07T00%3A00%3A00Z&endDateTime=2030-01-14T00%3A00%3A00Z&$deltatoken=expired",
		"https://graph.microsoft.com/v1.0/me/calendarView/delta?startDateTime=2030-01-07T00%3A00%3A00Z&endDateTime=2030-01-14T00%3A00%3A00Z&$deltatoken=&$deltatoken=",
		"https://graph.microsoft.com/v1.0/me/calendarView/delta?startDateTime=2030-01-07T00%3A00%3A00Z&endDateTime=2030-01-14T00%3A00%3A00Z&$deltatoken=&$top=50",
		"https://graph.microsoft.com/v1.0/me/calendarView/delta?startDateTime=2030-01-07T00%3A00%3A00Z%2&endDateTime=2030-01-14T00%3A00%3A00Z&$deltatoken=",
		"https://graph.microsoft.com/v1.0/me/calendarView/delta?startDateTime=2030-01-07T00%3A00%3A00Z&endDateTime=2030-01-14T00%3A00%3A00Z&$deltatoken",
		"https://graph.microsoft.com/v1.0/me/events/delta?startDateTime=2030-01-07T00%3A00%3A00Z&endDateTime=2030-01-14T00%3A00%3A00Z&$deltatoken=",
	}
	for _, link := range invalidLinks {
		if _, err := prod.CalendarDeltaResetLink(vr, link); !errors.Is(err, transport.ErrUnsafeLink) {
			t.Fatalf("CalendarDeltaResetLink(%q) err = %v, want ErrUnsafeLink", link, err)
		}
	}

	oversized := valid + strings.Repeat("x", transport.MaxCalendarDeltaURLBytes)
	if _, err := prod.CalendarDeltaResetLink(vr, oversized); !errors.Is(err, transport.ErrResponseTooLarge) {
		t.Fatalf("oversized CalendarDeltaResetLink err = %v, want ErrResponseTooLarge", err)
	}
}

func TestAuthority_MessageDeltaResetLink(t *testing.T) {
	t.Parallel()

	prod := mustProdAuthority(t)
	valid := "https://graph.microsoft.com/v1.0/me/mailFolders/folder/messages/delta?$deltatoken=&$select=" + transport.MessageSelect
	got, err := prod.MessageDeltaResetLink("folder", valid)
	if err != nil || got.Raw() != valid {
		t.Fatalf("valid MessageDeltaResetLink failed: %q err=%v", got.Raw(), err)
	}

	for _, bad := range []string{
		"https://example.test/v1.0/me/mailFolders/folder/messages/delta?$deltatoken=&$select=" + transport.MessageSelect,
		"https://graph.microsoft.com/v1.0/me/mailFolders/other/messages/delta?$deltatoken=&$select=" + transport.MessageSelect,
		"https://graph.microsoft.com/v1.0/me/mailFolders/folder/messages/delta?$deltatoken=expired&$select=" + transport.MessageSelect,
		"https://graph.microsoft.com/v1.0/me/mailFolders/folder/messages/delta?$deltatoken=&$select=id,subject,from,sender,receivedDateTime,isRead,flag",
		"https://graph.microsoft.com/v1.0/me/mailFolders/folder/messages/delta?$deltatoken=&$select=" + transport.MessageSelect + "&$top=50",
	} {
		if _, err := prod.MessageDeltaResetLink("folder", bad); !errors.Is(err, transport.ErrUnsafeLink) {
			t.Fatalf("MessageDeltaResetLink(%q) err = %v, want ErrUnsafeLink", bad, err)
		}
	}
}

func TestAuthority_FolderDeltaURLs(t *testing.T) {
	t.Parallel()

	prod := mustProdAuthority(t)

	start, err := prod.FolderDeltaURL()
	if err != nil || start.Raw() != "https://graph.microsoft.com/v1.0/me/mailFolders/delta" {
		t.Fatalf("FolderDeltaURL = (%q, %v)", start.Raw(), err)
	}
	unread, err := prod.FolderUnreadURL("id/with space")
	if err != nil || unread.Raw() != "https://graph.microsoft.com/v1.0/me/mailFolders/id%2Fwith%20space?$select=unreadItemCount" {
		t.Fatalf("FolderUnreadURL = (%q, %v)", unread.Raw(), err)
	}
	if _, err := prod.FolderUnreadURL(""); !errors.Is(err, transport.ErrInvalidRecord) {
		t.Fatalf("FolderUnreadURL(empty) error = %v, want ErrInvalidRecord", err)
	}

	const base = "https://graph.microsoft.com/v1.0/me/mailFolders/delta"
	for _, raw := range []string{
		base + "?$skiptoken=abc",
		base + "?$deltatoken=abc",
	} {
		link, err := prod.FolderDeltaContinuationURL(raw)
		if err != nil || link.Raw() != raw {
			t.Fatalf("FolderDeltaContinuationURL(%q) = (%q, %v), want the link unchanged", raw, link.Raw(), err)
		}
	}

	for _, raw := range []string{
		"",
		base,
		base + "?",
		"https://evil.example/v1.0/me/mailFolders/delta?$deltatoken=abc",
		"https://graph.microsoft.com.evil.example/v1.0/me/mailFolders/delta?$deltatoken=abc",
		"http://graph.microsoft.com/v1.0/me/mailFolders/delta?$deltatoken=abc",
		"https://graph.microsoft.com:8443/v1.0/me/mailFolders/delta?$deltatoken=abc",
		"https://user@graph.microsoft.com/v1.0/me/mailFolders/delta?$deltatoken=abc",
		"https://graph.microsoft.com/beta/me/mailFolders/delta?$deltatoken=abc",
		"https://graph.microsoft.com/v1.0/me/mailFolders/delta/?$deltatoken=abc",
		"https://graph.microsoft.com/v1.0/me/mailFolders?$deltatoken=abc",
		"https://graph.microsoft.com/v1.0/me/mailFolders/inbox/messages/delta?$deltatoken=abc",
		"https://graph.microsoft.com/v1.0/me/mailFolders/x/../delta?$deltatoken=abc",
		base + "?$deltatoken=abc#fragment",
	} {
		if _, err := prod.FolderDeltaContinuationURL(raw); !errors.Is(err, transport.ErrUnsafeLink) {
			t.Fatalf("FolderDeltaContinuationURL(%q) error = %v, want ErrUnsafeLink", raw, err)
		}
	}

	oversized := base + "?$deltatoken=" + strings.Repeat("a", transport.MaxFolderDeltaURLBytes)
	if _, err := prod.FolderDeltaContinuationURL(oversized); !errors.Is(err, transport.ErrResponseTooLarge) {
		t.Fatalf("oversized link error = %v, want ErrResponseTooLarge", err)
	}
	atLimit := base + "?$deltatoken=" + strings.Repeat("a", transport.MaxFolderDeltaURLBytes-len(base)-len("?$deltatoken="))
	if _, err := prod.FolderDeltaContinuationURL(atLimit); err != nil {
		t.Fatalf("link of exactly the cap error = %v, want accepted", err)
	}
}

func TestAuthority_MessageContentURLSelectsBodyAndRecipients(t *testing.T) {
	t.Parallel()

	got, err := mustProdAuthority(t).MessageContentURL("message-1")
	want := "https://graph.microsoft.com/v1.0/me/messages/message-1?$select=body%2CtoRecipients%2CccRecipients%2CbccRecipients"
	if err != nil || got.Raw() != want {
		t.Fatalf("MessageContentURL = (%q, %v), want %q", got.Raw(), err, want)
	}
}

// Recipients are read when a message opens. The sync $select must stay as it
// is, because a change makes every stored delta link and reset link stale.
func TestMessageSyncSelectCarriesNoRecipientsAndTheResetLinkRefusesTheContentSelect(t *testing.T) {
	t.Parallel()

	for _, field := range []string{"toRecipients", "ccRecipients", "bccRecipients", "body,"} {
		if strings.Contains(transport.MessageSelect, field) {
			t.Errorf("MessageSelect = %q must not contain %q", transport.MessageSelect, field)
		}
	}
	const wantSelect = "id,subject,from,sender,receivedDateTime,isRead,flag,bodyPreview,hasAttachments,importance,inferenceClassification,categories,isDraft"
	if transport.MessageSelect != wantSelect {
		t.Errorf("MessageSelect = %q, want %q", transport.MessageSelect, wantSelect)
	}
	prod := mustProdAuthority(t)
	base := "https://graph.microsoft.com/v1.0/me/mailFolders/folder/messages/delta?$deltatoken=&$select="
	if _, err := prod.MessageDeltaResetLink("folder", base+transport.MessageSelect); err != nil {
		t.Errorf("reset link with the sync select: %v", err)
	}
	if _, err := prod.MessageDeltaResetLink("folder", base+transport.MessageSelect+",toRecipients,ccRecipients"); !errors.Is(err, transport.ErrUnsafeLink) {
		t.Errorf("reset link with recipients added: err = %v, want ErrUnsafeLink", err)
	}
	if _, err := prod.MessageDeltaResetLink("folder", base+transport.MessageContentSelect); !errors.Is(err, transport.ErrUnsafeLink) {
		t.Errorf("reset link with the content select: err = %v, want ErrUnsafeLink", err)
	}
}
