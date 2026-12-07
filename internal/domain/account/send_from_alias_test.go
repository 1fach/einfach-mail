package account_test

import (
	"slices"
	"strings"
	"testing"

	"einfach-mail/internal/domain/account"
	"einfach-mail/internal/domain/mail"
	"einfach-mail/internal/domain/shared/redacttest"
)

func senderAddresses(list []mail.Recipient) []string {
	out := make([]string, 0, len(list))
	for _, sender := range list {
		out = append(out, sender.Value())
	}
	return out
}

func TestSendFromAliasIsItsOwnMailAction(t *testing.T) {
	t.Parallel()
	only := account.NewMailCapabilities(account.MailActionSendFromAlias)
	if !only.Supports(account.MailActionSendFromAlias) || only.Supports(account.MailActionSend) {
		t.Errorf("capabilities = %v, want only SendFromAlias", only)
	}
	if account.MailActionSendFromAlias.String() != "SendFromAlias" {
		t.Errorf("name = %q", account.MailActionSendFromAlias)
	}
	if !strings.Contains(only.String(), "SendFromAlias") {
		t.Errorf("capability listing %q omits SendFromAlias", only)
	}
	if !account.FullMailCapabilities().Supports(account.MailActionSendFromAlias) {
		t.Error("full mail capabilities omit SendFromAlias")
	}
	if account.ReadOnlyMailCapabilities().Mail().Supports(account.MailActionSendFromAlias) {
		t.Error("read-only capabilities allow SendFromAlias")
	}
	if account.NewMailCapabilities(account.MailActionSend).Supports(account.MailActionSendFromAlias) {
		t.Error("Send implies SendFromAlias")
	}
}

func TestProfileVerifiedSendersListPrimaryThenDistinctAliases(t *testing.T) {
	t.Parallel()
	profile := newProfile(t, account.Identity{
		MailboxAddress: "ada@example.test",
		Aliases: []string{
			" billing@example.test ", "ADA@example.test", "Billing@Example.test",
			"not an address", "", "support@example.test", "Ada Example <named@example.test>",
		},
	}, account.FullAccessCapabilities())

	if got, want := senderAddresses(profile.SenderAliases()), []string{"billing@example.test", "support@example.test"}; !slices.Equal(got, want) {
		t.Errorf("SenderAliases() = %q, want %q", got, want)
	}
	if got, want := senderAddresses(profile.VerifiedSenders()), []string{"ada@example.test", "billing@example.test", "support@example.test"}; !slices.Equal(got, want) {
		t.Errorf("VerifiedSenders() = %q, want %q", got, want)
	}
}

func TestProfileWithoutAliasesHasOnlyThePrimarySender(t *testing.T) {
	t.Parallel()
	profile := newProfile(t, account.Identity{MailboxAddress: "ada@example.test"}, account.FullAccessCapabilities())
	if len(profile.SenderAliases()) != 0 {
		t.Errorf("SenderAliases() = %q", senderAddresses(profile.SenderAliases()))
	}
	if got := senderAddresses(profile.VerifiedSenders()); !slices.Equal(got, []string{"ada@example.test"}) {
		t.Errorf("VerifiedSenders() = %q", got)
	}
}

func TestProfileWithoutAMailboxVerifiesNoSender(t *testing.T) {
	t.Parallel()
	profile := newProfile(t, account.Identity{
		DisplayName:       "Ada Example",
		UserPrincipalName: "ada@tenant.example.test",
		Aliases:           []string{"billing@example.test"},
	}, account.FullAccessCapabilities())
	if got := profile.VerifiedSenders(); len(got) != 0 {
		t.Errorf("VerifiedSenders() = %q, want none without a primary address", senderAddresses(got))
	}
}

func TestProfileSenderListsAreCopies(t *testing.T) {
	t.Parallel()
	aliases := []string{"billing@example.test"}
	profile := newProfile(t, account.Identity{MailboxAddress: "ada@example.test", Aliases: aliases}, account.FullAccessCapabilities())
	aliases[0] = "changed@example.test"
	other, err := mail.ParseRecipient("changed@example.test")
	if err != nil {
		t.Fatal(err)
	}
	profile.VerifiedSenders()[1] = other
	profile.SenderAliases()[0] = other
	if got := senderAddresses(profile.VerifiedSenders()); !slices.Equal(got, []string{"ada@example.test", "billing@example.test"}) {
		t.Errorf("VerifiedSenders() = %q after caller edits", got)
	}
}

func TestProfileFormattingRedactsAliases(t *testing.T) {
	t.Parallel()
	profile := newProfile(t, account.Identity{
		MailboxAddress: "ada@example.test",
		Aliases:        []string{"alias-marker@example.test"},
	}, account.FullAccessCapabilities())
	redacttest.AssertHides(t, profile, "alias-marker")
}
