package account_test

import (
	"strings"
	"testing"

	"einfach-mail/internal/domain/account"
)

func TestEmptyDeletedItemsIsItsOwnWriteAction(t *testing.T) {
	t.Parallel()
	if account.MailActionEmptyDeletedItems == account.MailActionPermanentDelete {
		t.Fatal("emptying a folder must not share a capability with deleting one message")
	}
	if got := account.MailActionEmptyDeletedItems.String(); got != "EmptyDeletedItems" {
		t.Fatalf("String() = %q, want EmptyDeletedItems", got)
	}
	only := account.NewMailCapabilities(account.MailActionEmptyDeletedItems)
	if !only.Supports(account.MailActionEmptyDeletedItems) || only.Supports(account.MailActionPermanentDelete) {
		t.Fatalf("capabilities = %v; each action stands alone", only)
	}
	if only.IsReadOnly() {
		t.Fatal("an account that can empty Deleted Items is writable")
	}
	if !strings.Contains(only.String(), "EmptyDeletedItems") {
		t.Fatalf("String() = %q does not list the action", only.String())
	}
	if !account.FullMailCapabilities().Supports(account.MailActionEmptyDeletedItems) {
		t.Fatal("FullMailCapabilities omits emptying Deleted Items")
	}
}
