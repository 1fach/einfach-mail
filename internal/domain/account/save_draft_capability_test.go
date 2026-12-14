package account_test

import (
	"testing"

	"einfach-mail/internal/domain/account"
)

func TestSaveDraftIsAWriteCapability(t *testing.T) {
	t.Parallel()
	if got := account.MailActionSaveDraft.String(); got != "SaveDraft" {
		t.Fatalf("String() = %q, want SaveDraft", got)
	}
	if account.NewMailCapabilities().Supports(account.MailActionSaveDraft) {
		t.Fatal("the zero capability set saves drafts")
	}
	only := account.NewMailCapabilities(account.MailActionSaveDraft)
	if !only.Supports(account.MailActionSaveDraft) || only.Supports(account.MailActionSend) || only.Supports(account.MailActionSendFromAlias) {
		t.Fatalf("capabilities = %v; saving a draft grants neither send nor alias send", only)
	}
	if only.IsReadOnly() {
		t.Fatal("saving a draft writes to the mailbox: a set holding it is not read-only")
	}
	if !account.FullMailCapabilities().Supports(account.MailActionSaveDraft) {
		t.Fatal("FullMailCapabilities omits saving drafts")
	}
	if got := only.String(); got != "MailCapabilities[SaveDraft]" {
		t.Fatalf("String() = %q, want the draft action listed", got)
	}
	if account.NewMailCapabilities(account.MailActionSendAttachments + 1).Supports(account.MailActionSendAttachments + 1) {
		t.Fatal("an action past SendAttachments is valid")
	}
}
