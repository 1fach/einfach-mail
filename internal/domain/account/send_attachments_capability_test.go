package account_test

import (
	"testing"

	"einfach-mail/internal/domain/account"
)

func TestSendAttachmentsIsAWriteCapability(t *testing.T) {
	t.Parallel()
	if got := account.MailActionSendAttachments.String(); got != "SendAttachments" {
		t.Fatalf("String() = %q, want SendAttachments", got)
	}
	if account.NewMailCapabilities().Supports(account.MailActionSendAttachments) {
		t.Fatal("the zero capability set sends attachments")
	}
	only := account.NewMailCapabilities(account.MailActionSendAttachments)
	if !only.Supports(account.MailActionSendAttachments) || only.Supports(account.MailActionSend) || only.Supports(account.MailActionSaveDraft) {
		t.Fatalf("capabilities = %v; sending attachments grants neither send nor save draft", only)
	}
	if only.IsReadOnly() {
		t.Fatal("sending attachments writes to the mailbox: a set holding it is not read-only")
	}
	if !account.FullMailCapabilities().Supports(account.MailActionSendAttachments) {
		t.Fatal("FullMailCapabilities omits sending attachments")
	}
	if got := only.String(); got != "MailCapabilities[SendAttachments]" {
		t.Fatalf("String() = %q, want MailCapabilities[SendAttachments]", got)
	}
	if account.NewMailCapabilities(account.MailActionSendAttachments + 1).Supports(account.MailActionSendAttachments + 1) {
		t.Fatal("an action past SendAttachments must stay unsupported")
	}
}
