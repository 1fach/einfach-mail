package account_test

import (
	"strings"
	"testing"

	"einfach-mail/internal/domain/account"
	"einfach-mail/internal/domain/mail"
	"einfach-mail/internal/domain/shared"
)

func TestPermanentDeleteIsItsOwnWriteAction(t *testing.T) {
	t.Parallel()
	if account.MailActionPermanentDelete == account.MailActionDelete {
		t.Fatal("permanent delete must not share a capability with move-to-Deleted-Items")
	}
	if got := account.MailActionPermanentDelete.String(); got != "PermanentDelete" {
		t.Fatalf("String() = %q, want PermanentDelete", got)
	}
	only := account.NewMailCapabilities(account.MailActionPermanentDelete)
	if !only.Supports(account.MailActionPermanentDelete) || only.Supports(account.MailActionDelete) {
		t.Fatalf("capabilities = %v; each action stands alone", only)
	}
	if only.IsReadOnly() {
		t.Fatal("an account that can permanently delete is writable")
	}
	if !strings.Contains(only.String(), "PermanentDelete") {
		t.Fatalf("String() = %q does not list the action", only.String())
	}
	if !account.FullMailCapabilities().Supports(account.MailActionPermanentDelete) {
		t.Fatal("FullMailCapabilities omits permanent delete")
	}
	// A move into Deleted Items is still only the delete write.
	if got := account.MailActionForMoveTo(shared.Some(mail.FolderKindDeletedItems)); got != account.MailActionDelete {
		t.Fatalf("move to Deleted Items needs %v", got)
	}
}
