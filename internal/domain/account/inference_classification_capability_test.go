package account_test

import (
	"strings"
	"testing"

	"einfach-mail/internal/domain/account"
)

func TestSetInferenceClassificationIsItsOwnWriteAction(t *testing.T) {
	t.Parallel()
	if account.MailActionSetInferenceClassification == account.MailActionEmptyDeletedItems {
		t.Fatal("reclassifying must not share a capability with emptying Deleted Items")
	}
	if got := account.MailActionSetInferenceClassification.String(); got != "SetInferenceClassification" {
		t.Fatalf("String() = %q, want SetInferenceClassification", got)
	}
	only := account.NewMailCapabilities(account.MailActionSetInferenceClassification)
	if !only.Supports(account.MailActionSetInferenceClassification) || only.Supports(account.MailActionEmptyDeletedItems) {
		t.Fatalf("capabilities = %v; each action stands alone", only)
	}
	if only.IsReadOnly() {
		t.Fatal("an account that can reclassify messages is writable")
	}
	if !strings.Contains(only.String(), "SetInferenceClassification") {
		t.Fatalf("String() = %q does not list the action", only.String())
	}
	if !account.FullMailCapabilities().Supports(account.MailActionSetInferenceClassification) {
		t.Fatal("FullMailCapabilities omits reclassifying messages")
	}
	if account.NewMailCapabilities(account.MailActionSetInferenceClassification + 1).Supports(account.MailActionSetInferenceClassification + 1) {
		t.Fatal("an action past the defined set must stay unsupported")
	}
}
