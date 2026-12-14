package account_test

import (
	"strings"
	"testing"

	"einfach-mail/internal/domain/account"
)

func TestSetCategoriesIsItsOwnWriteAction(t *testing.T) {
	t.Parallel()
	if account.MailActionSetCategories == account.MailActionSetInferenceClassification {
		t.Fatal("categories must not share a capability with reclassifying messages")
	}
	if got := account.MailActionSetCategories.String(); got != "SetCategories" {
		t.Fatalf("String() = %q, want SetCategories", got)
	}
	only := account.NewMailCapabilities(account.MailActionSetCategories)
	if !only.Supports(account.MailActionSetCategories) || only.Supports(account.MailActionSetInferenceClassification) {
		t.Fatalf("capabilities = %v; each action stands alone", only)
	}
	if only.IsReadOnly() {
		t.Fatal("an account that can set categories is writable")
	}
	if !strings.Contains(only.String(), "SetCategories") {
		t.Fatalf("String() = %q does not list the action", only.String())
	}
	if !account.FullMailCapabilities().Supports(account.MailActionSetCategories) {
		t.Fatal("FullMailCapabilities omits setting categories")
	}
	if account.NewMailCapabilities(account.MailActionSendAttachments + 1).Supports(account.MailActionSendAttachments + 1) {
		t.Fatal("an action past the defined set must stay unsupported")
	}
}
