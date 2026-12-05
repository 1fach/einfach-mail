package account_test

import (
	"testing"

	"einfach-mail/internal/domain/account"
)

func TestMailActionSearchServerIsAReadCapability(t *testing.T) {
	t.Parallel()

	if got := account.MailActionSearchServer.String(); got != "SearchServer" {
		t.Fatalf("String() = %q, want SearchServer", got)
	}
	if account.NewMailCapabilities().Supports(account.MailActionSearchServer) {
		t.Fatal("the zero capability set supports server search")
	}
	caps := account.NewMailCapabilities(account.MailActionSearchServer)
	if !caps.Supports(account.MailActionSearchServer) {
		t.Fatal("a set built with MailActionSearchServer does not support it")
	}
	if !caps.IsReadOnly() {
		t.Fatal("server search is a read: a set holding only it must stay read-only")
	}
	if caps.Supports(account.MailActionSend) {
		t.Fatal("server search bled into another action")
	}
}

func TestNoShippedCapabilitySetDeclaresServerSearchYet(t *testing.T) {
	t.Parallel()

	if account.FullMailCapabilities().Supports(account.MailActionSearchServer) {
		t.Fatal("FullMailCapabilities declares server search before a provider implements it")
	}
}
