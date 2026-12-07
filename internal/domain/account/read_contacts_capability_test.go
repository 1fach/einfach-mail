package account_test

import (
	"testing"

	"einfach-mail/internal/domain/account"
)

func TestReadContactsIsAReadCapability(t *testing.T) {
	t.Parallel()
	if got := account.MailActionReadContacts.String(); got != "ReadContacts" {
		t.Fatalf("String() = %q, want ReadContacts", got)
	}
	if account.NewMailCapabilities().Supports(account.MailActionReadContacts) {
		t.Fatal("the zero capability set reads contacts")
	}
	only := account.NewMailCapabilities(account.MailActionReadContacts)
	if !only.Supports(account.MailActionReadContacts) || only.Supports(account.MailActionSearchServer) || only.Supports(account.MailActionSend) {
		t.Fatalf("capabilities = %v; each action stands alone", only)
	}
	if !only.IsReadOnly() {
		t.Fatal("reading contacts is a read: a set holding only it must stay read-only")
	}
	both := account.NewMailCapabilities(account.MailActionReadContacts, account.MailActionSearchServer)
	if !both.IsReadOnly() {
		t.Fatal("contacts and server search together are still reads")
	}
	if account.NewMailCapabilities(account.MailActionReadContacts, account.MailActionSend).IsReadOnly() {
		t.Fatal("a write beside the contacts read makes the account writable")
	}
	if !account.FullMailCapabilities().Supports(account.MailActionReadContacts) {
		t.Fatal("FullMailCapabilities omits reading contacts")
	}
	if got := only.String(); got != "MailCapabilities[ReadContacts]" {
		t.Fatalf("String() = %q, want the contacts action listed", got)
	}
}
