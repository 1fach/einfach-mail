package mail_test

import (
	"fmt"
	"strings"
	"testing"
	"time"

	"einfach-mail/internal/application/applicationtest"
	appmail "einfach-mail/internal/application/mail"
	domainmail "einfach-mail/internal/domain/mail"
	domainshared "einfach-mail/internal/domain/shared"
)

func arrival(t *testing.T, name, display, address, subject string) appmail.NewInboxMessage {
	t.Helper()
	account := applicationtest.AccountID("mail")
	folder := applicationtest.FolderRef(account, "inbox")
	shownName := domainshared.None[string]()
	if display != "" {
		shownName = domainshared.Some(display)
	}
	origin := domainmail.NewMessageOrigin(domainshared.None[domainmail.Mailbox](), domainshared.None[domainmail.Mailbox]())
	if address != "" {
		from := applicationtest.Must(domainmail.NewMailbox(address, shownName))
		origin = domainmail.NewMessageOrigin(domainshared.Some(from), domainshared.None[domainmail.Mailbox]())
	}
	preview, _ := domainmail.PreviewFromUntrusted("PREVIEW-SECRET body text")
	metadata := domainmail.NewMessageMetadata(origin, time.Date(2030, 1, 7, 9, 0, 0, 0, time.UTC), domainmail.ReadStateUnread).
		WithPreview(domainshared.Some(preview))
	if subject != "" {
		metadata = metadata.WithSubject(domainshared.Some(subject))
	}
	return appmail.NewInboxMessage{Folder: folder, Message: domainmail.NewMessage(folder, applicationtest.MessageID(name), metadata)}
}

func TestBuildNewMailNotificationFallsBackToTheSenderRole(t *testing.T) {
	t.Parallel()
	folder := applicationtest.FolderRef(applicationtest.AccountID("mail"), "inbox")
	sender := applicationtest.Must(domainmail.NewMailbox("delegate@example.test", domainshared.Some("Delegate")))
	origin := domainmail.NewMessageOrigin(domainshared.None[domainmail.Mailbox](), domainshared.Some(sender))
	metadata := domainmail.NewMessageMetadata(origin, time.Date(2030, 1, 7, 9, 0, 0, 0, time.UTC), domainmail.ReadStateUnread).
		WithSubject(domainshared.Some("Subject"))
	arrived := appmail.NewInboxMessage{Folder: folder, Message: domainmail.NewMessage(folder, applicationtest.MessageID("a"), metadata)}
	n, ok := appmail.BuildNewMailNotification(applicationtest.AccountID("mail"), appmail.NotificationSenderAndSubject, []appmail.NewInboxMessage{arrived})
	if !ok || n.Title != "Delegate" {
		t.Fatalf("title = %q ok=%t, want the Sender mailbox when From is absent", n.Title, ok)
	}
}

func TestNotificationDetailZeroValueIsPrivate(t *testing.T) {
	t.Parallel()
	var mode appmail.NotificationDetail
	if mode != appmail.NotificationPrivate {
		t.Fatalf("zero NotificationDetail = %v, want NotificationPrivate", mode)
	}
}

func TestBuildNewMailNotificationOffAndEmptyShowNothing(t *testing.T) {
	t.Parallel()
	account := applicationtest.AccountID("mail")
	one := arrival(t, "a", "Ada", "ada@example.test", "Hi")
	if _, ok := appmail.BuildNewMailNotification(account, appmail.NotificationOff, []appmail.NewInboxMessage{one}); ok {
		t.Fatal("NotificationOff produced a notification")
	}
	for _, mode := range []appmail.NotificationDetail{appmail.NotificationPrivate, appmail.NotificationSenderAndSubject} {
		if _, ok := appmail.BuildNewMailNotification(account, mode, nil); ok {
			t.Fatalf("mode %v with no arrivals produced a notification", mode)
		}
	}
}

func TestBuildNewMailNotificationPrivateHidesSenderSubjectAndBody(t *testing.T) {
	t.Parallel()
	account := applicationtest.AccountID("mail")
	one := arrival(t, "a", "Ada Lovelace", "ada@example.test", "Quarterly SECRET-SUBJECT")
	two := arrival(t, "b", "Bob", "bob@example.test", "Other SECRET-SUBJECT")

	n, ok := appmail.BuildNewMailNotification(account, appmail.NotificationPrivate, []appmail.NewInboxMessage{one})
	if !ok || n.Title != "New mail" || n.Body != "You have a new message in Inbox." || n.Count != 1 {
		t.Fatalf("single private notification = %+v ok=%t", n, ok)
	}
	n, ok = appmail.BuildNewMailNotification(account, appmail.NotificationPrivate, []appmail.NewInboxMessage{one, two})
	if !ok || n.Title != "New mail" || n.Body != "You have 2 new messages in Inbox." || n.Count != 2 {
		t.Fatalf("multi private notification = %+v ok=%t", n, ok)
	}
	for _, text := range []string{n.Title, n.Body} {
		for _, leak := range []string{"Ada", "Bob", "example.test", "SECRET", "PREVIEW"} {
			if strings.Contains(text, leak) {
				t.Fatalf("private text %q leaks %q", text, leak)
			}
		}
	}
}

func TestBuildNewMailNotificationSenderAndSubject(t *testing.T) {
	t.Parallel()
	account := applicationtest.AccountID("mail")
	mode := appmail.NotificationSenderAndSubject
	tests := []struct {
		name      string
		arrived   []appmail.NewInboxMessage
		wantTitle string
		wantBody  string
	}{
		{"display name and subject", []appmail.NewInboxMessage{arrival(t, "a", "Ada", "ada@example.test", "Lunch?")}, "Ada", "Lunch?"},
		{"address when no display name", []appmail.NewInboxMessage{arrival(t, "a", "", "ada@example.test", "Lunch?")}, "ada@example.test", "Lunch?"},
		{"no sender", []appmail.NewInboxMessage{arrival(t, "a", "", "", "Lunch?")}, "New mail", "Lunch?"},
		{"no subject", []appmail.NewInboxMessage{arrival(t, "a", "Ada", "ada@example.test", "")}, "Ada", "(No subject)"},
		{"blank after sanitizing", []appmail.NewInboxMessage{arrival(t, "a", "‮\u0007", "ada@example.test", "\n\t ")}, "ada@example.test", "(No subject)"},
		{"controls and bidi stripped", []appmail.NewInboxMessage{arrival(t, "a", "A‮da⁦\u0000", "ada@example.test", "Re:\r\n  hello‏؜ \u0007world")}, "Ada", "Re: hello world"},
		{"markup brackets stripped", []appmail.NewInboxMessage{arrival(t, "a", "Ada", "ada@example.test", "<b>bold</b> <img src=x>")}, "Ada", "bbold/b img src=x"},
		{
			"coalesced",
			[]appmail.NewInboxMessage{arrival(t, "a", "Ada", "ada@example.test", "One"), arrival(t, "b", "Bob", "bob@example.test", "Two"), arrival(t, "c", "Cy", "cy@example.test", "Three")},
			"New mail", "You have 3 new messages in Inbox.",
		},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			t.Parallel()
			n, ok := appmail.BuildNewMailNotification(account, mode, test.arrived)
			if !ok || n.Title != test.wantTitle || n.Body != test.wantBody || n.Count != len(test.arrived) {
				t.Fatalf("notification = %q / %q count %d ok=%t, want %q / %q", n.Title, n.Body, n.Count, ok, test.wantTitle, test.wantBody)
			}
			if strings.Contains(n.Title+n.Body, "PREVIEW") {
				t.Fatal("notification includes the message preview")
			}
		})
	}
}

func TestBuildNewMailNotificationCapsLengthWithEllipsis(t *testing.T) {
	t.Parallel()
	account := applicationtest.AccountID("mail")
	long := arrival(t, "a", strings.Repeat("é", 150), "ada@example.test", strings.Repeat("s", 300))
	n, _ := appmail.BuildNewMailNotification(account, appmail.NotificationSenderAndSubject, []appmail.NewInboxMessage{long})
	if got := []rune(n.Title); len(got) != 100 || got[99] != '…' {
		t.Fatalf("title = %d runes ending %q, want 100 ending …", len(got), string(got[len(got)-1]))
	}
	if got := []rune(n.Body); len(got) != 160 || got[159] != '…' {
		t.Fatalf("body = %d runes ending %q, want 160 ending …", len(got), string(got[len(got)-1]))
	}
	exact := arrival(t, "b", strings.Repeat("x", 100), "ada@example.test", strings.Repeat("y", 160))
	n, _ = appmail.BuildNewMailNotification(account, appmail.NotificationSenderAndSubject, []appmail.NewInboxMessage{exact})
	if strings.Contains(n.Title, "…") || strings.Contains(n.Body, "…") {
		t.Fatal("text at the cap was truncated")
	}
}

func TestBuildNewMailNotificationIDIsOpaqueAndDeterministic(t *testing.T) {
	t.Parallel()
	account := applicationtest.AccountID("mail")
	a := arrival(t, "a", "Ada", "ada@example.test", "Hi")
	b := arrival(t, "b", "Bob", "bob@example.test", "Hi")
	first, _ := appmail.BuildNewMailNotification(account, appmail.NotificationPrivate, []appmail.NewInboxMessage{a, b})
	reordered, _ := appmail.BuildNewMailNotification(account, appmail.NotificationSenderAndSubject, []appmail.NewInboxMessage{b, a})
	if first.ID != reordered.ID {
		t.Fatalf("ID depends on order or mode: %q vs %q", first.ID, reordered.ID)
	}
	single, _ := appmail.BuildNewMailNotification(account, appmail.NotificationPrivate, []appmail.NewInboxMessage{a})
	otherAccount, _ := appmail.BuildNewMailNotification(applicationtest.AccountID("other"), appmail.NotificationPrivate, []appmail.NewInboxMessage{a, b})
	if first.ID == single.ID || first.ID == otherAccount.ID {
		t.Fatal("ID does not distinguish arrival sets and accounts")
	}
	if !strings.HasPrefix(first.ID, "new-mail-") || len(first.ID) != len("new-mail-")+16 {
		t.Fatalf("ID = %q, want new-mail-<16 hex>", first.ID)
	}
	for _, leak := range []string{"message-", "account-", "example"} {
		if strings.Contains(first.ID, leak) {
			t.Fatalf("ID %q leaks %q", first.ID, leak)
		}
	}
}

func TestNewMailTypesFormatRedacted(t *testing.T) {
	t.Parallel()
	a := arrival(t, "a", "Ada", "ada@example.test", "SECRET-SUBJECT")
	n, _ := appmail.BuildNewMailNotification(applicationtest.AccountID("mail"), appmail.NotificationSenderAndSubject, []appmail.NewInboxMessage{a})
	report := appmail.SyncReport{FolderCount: 2, PageCount: 3, NewInboxMessages: []appmail.NewInboxMessage{a}}
	for _, verb := range []string{"%v", "%+v", "%#v", "%s"} {
		for _, value := range []any{a, n, report} {
			text := fmt.Sprintf(verb, value)
			for _, leak := range []string{"SECRET", "Ada", "example.test"} {
				if strings.Contains(text, leak) {
					t.Fatalf("%s of %T leaks %q: %s", verb, value, leak, text)
				}
			}
		}
	}
	if got := fmt.Sprintf("%+v", report); got != "SyncReport{folder_count: 2, page_count: 3, new_inbox_messages: 1}" {
		t.Fatalf("SyncReport format = %q", got)
	}
	if got := fmt.Sprint(a); got != "NewInboxMessage(<redacted>)" {
		t.Fatalf("NewInboxMessage format = %q", got)
	}
	if got := fmt.Sprint(n); !strings.HasPrefix(got, "NewMailNotification{id: new-mail-") || !strings.Contains(got, "count: 1") {
		t.Fatalf("NewMailNotification format = %q", got)
	}
}
