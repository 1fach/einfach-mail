package account

import (
	"strings"
	"testing"

	"github.com/egoist/mygo/ui"

	appaccount "einfach-mail/internal/application/account"
)

func TestPermissionReviewDisclosureNamesEveryRequestedScope(t *testing.T) {
	t.Parallel()
	for _, request := range []appaccount.PermissionRequest{
		appaccount.PermissionCurrent,
		appaccount.PermissionMailReadWrite,
		appaccount.PermissionCalendarReadWrite,
		appaccount.PermissionSendMail,
	} {
		text := PermissionReviewDisclosure(request)
		for _, scope := range []string{"User.Read", "Mail.ReadWrite", "Mail.Send", "MailboxSettings.Read", "Contacts.Read", "Calendars.ReadWrite", "offline_access"} {
			if !strings.Contains(text, scope) {
				t.Errorf("request %v: disclosure %q omits %s", request, text, scope)
			}
		}
	}
}

func TestPermissionReviewDisclosureExplainsMailboxSettingsRead(t *testing.T) {
	t.Parallel()
	text := PermissionReviewDisclosure(appaccount.PermissionCurrent)
	if !strings.Contains(text, "MailboxSettings.Read is used to read your mail category names and colors") {
		t.Fatalf("disclosure %q does not say what MailboxSettings.Read is for", text)
	}
}

func TestPermissionReviewDisclosureExplainsContactsRead(t *testing.T) {
	t.Parallel()
	text := PermissionReviewDisclosure(appaccount.PermissionCurrent)
	if !strings.Contains(text, "Contacts.Read is used to suggest email addresses while composing messages") {
		t.Fatalf("disclosure %q does not say what Contacts.Read is for", text)
	}
}

func TestSignInCardNamesContactsRead(t *testing.T) {
	t.Parallel()
	ui.TakeTurn(t)
	view := NewView(Options{
		Services:           Services{Workflow: appaccount.NewAccountWorkflow(&fakeProvider{}), SessionFactory: &fakeRemover{}},
		SkipInitialRestore: true,
	})
	tt := newTester(t, renderAccount(view), 1000, 900)
	if !tt.HasText("MailboxSettings.Read, Contacts.Read, Calendars.ReadWrite") || !tt.HasText("suggest email addresses while composing messages") {
		t.Fatal("the requested access card must name Contacts.Read and say what it is for")
	}
}

func TestSignInCardNamesMailboxSettingsRead(t *testing.T) {
	t.Parallel()
	ui.TakeTurn(t)
	view := NewView(Options{
		Services:           Services{Workflow: appaccount.NewAccountWorkflow(&fakeProvider{}), SessionFactory: &fakeRemover{}},
		SkipInitialRestore: true,
	})
	tt := newTester(t, renderAccount(view), 1000, 900)
	if !tt.HasText("MailboxSettings.Read") {
		t.Fatal("the requested access card must name MailboxSettings.Read")
	}
}
