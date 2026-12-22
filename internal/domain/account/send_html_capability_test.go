package account_test

import (
	"testing"

	"einfach-mail/internal/domain/account"
)

func TestSendHTMLIsAWriteCapability(t *testing.T) {
	t.Parallel()
	if got := account.MailActionSendHTML.String(); got != "SendHTML" {
		t.Fatalf("String() = %q, want SendHTML", got)
	}
	if got := uint(account.MailActionSendHTML); got != 24 {
		t.Fatalf("MailActionSendHTML = %d, want bit 24", got)
	}
	if account.NewMailCapabilities().Supports(account.MailActionSendHTML) {
		t.Fatal("the zero capability set sends HTML")
	}
	only := account.NewMailCapabilities(account.MailActionSendHTML)
	if !only.Supports(account.MailActionSendHTML) || only.Supports(account.MailActionSend) || only.Supports(account.MailActionSendAttachments) {
		t.Fatalf("capabilities = %v; sending HTML grants neither send nor attachments", only)
	}
	if only.IsReadOnly() {
		t.Fatal("sending HTML writes to the mailbox: a set holding it is not read-only")
	}
	if !account.FullMailCapabilities().Supports(account.MailActionSendHTML) {
		t.Fatal("FullMailCapabilities omits sending HTML")
	}
	if got := only.String(); got != "MailCapabilities[SendHTML]" {
		t.Fatalf("String() = %q, want MailCapabilities[SendHTML]", got)
	}
	if account.NewMailCapabilities(account.MailActionEmptyFolder + 1).Supports(account.MailActionEmptyFolder + 1) {
		t.Fatal("an action past the defined set must stay unsupported")
	}
}
