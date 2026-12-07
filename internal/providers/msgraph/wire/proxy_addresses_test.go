package wire_test

import (
	"slices"
	"testing"

	"einfach-mail/internal/domain/account"
	"einfach-mail/internal/providers/msgraph/wire"
)

func aliasAddresses(profile account.Profile) []string {
	var out []string
	for _, alias := range profile.SenderAliases() {
		out = append(out, alias.Value())
	}
	return out
}

func TestDecodeUserProfileKeepsOnlySMTPProxyAddresses(t *testing.T) {
	t.Parallel()
	profile, err := wire.DecodeUserProfile([]byte(`{
		"id":"acc-1","displayName":"Ada Example","mail":"ada@example.test","userPrincipalName":"ada.upn@example.test",
		"proxyAddresses":[
			"SMTP:ada@example.test","smtp:billing@example.test","Smtp:support@example.test","  smtp:  spaced@example.test  ",
			"smtp:BILLING@example.test","SIP:ada@example.test","X500:/o=Example/cn=ada","X400:c=US;a=;p=Example;o=Exchange",
			"SPO:SPO_00000000-0000-0000-0000-000000000000@SPO_00000000-0000-0000-0000-000000000000",
			"smtp:","smtp:not an address","","billing@example.test"
		]}`))
	if err != nil {
		t.Fatal(err)
	}
	want := []string{"billing@example.test", "support@example.test", "spaced@example.test"}
	if got := aliasAddresses(profile); !slices.Equal(got, want) {
		t.Errorf("aliases = %q, want %q", got, want)
	}
	senders := profile.VerifiedSenders()
	if len(senders) != 4 || senders[0].Value() != "ada@example.test" {
		t.Errorf("verified senders = %v, want the mailbox first then the aliases", len(senders))
	}
}

func TestDecodeUserProfileWithoutProxyAddressesHasNoAliases(t *testing.T) {
	t.Parallel()
	for name, payload := range map[string]string{
		"absent": `{"id":"acc-1","mail":"ada@example.test"}`,
		"null":   `{"id":"acc-1","mail":"ada@example.test","proxyAddresses":null}`,
		"empty":  `{"id":"acc-1","mail":"ada@example.test","proxyAddresses":[]}`,
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			profile, err := wire.DecodeUserProfile([]byte(payload))
			if err != nil {
				t.Fatal(err)
			}
			if got := profile.SenderAliases(); len(got) != 0 {
				t.Errorf("aliases = %d, want none", len(got))
			}
		})
	}
}

func TestGraphAccountsSupportSendingFromAliases(t *testing.T) {
	t.Parallel()
	if !wire.GraphAccountCapabilities().Mail().Supports(account.MailActionSendFromAlias) {
		t.Error("Graph accounts do not declare SendFromAlias")
	}
}
