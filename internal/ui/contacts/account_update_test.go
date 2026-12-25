package contacts

import (
	"testing"

	appaccount "einfach-mail/internal/application/account"
	"einfach-mail/internal/application/applicationtest"
	domainaccount "einfach-mail/internal/domain/account"
)

func accountWith(t *testing.T, f *fixture, id string, caps domainaccount.Capabilities) appaccount.ConnectedAccount {
	t.Helper()
	profile, err := domainaccount.NewProfile(applicationtest.AccountID(id), domainaccount.Identity{
		DisplayName: "Ada Example", MailboxAddress: "ada@example.test",
	}, caps)
	if err != nil {
		t.Fatal(err)
	}
	return appaccount.ConnectedAccount{Profile: profile, ProviderKind: f.view.opts.Account.ProviderKind}
}

func TestAnAccountUpdateGivesTheViewTheNewCapabilitiesOfTheSameAccountOnly(t *testing.T) {
	f := newFixture(t, fixtureOptions{caps: capabilities(domainaccount.MailActionReadContacts)})
	if f.view.canSend() {
		t.Fatal("the account can send before the update")
	}
	sending := capabilities(domainaccount.MailActionReadContacts, domainaccount.MailActionSend)

	f.view.SetAccount(accountWith(t, f, "another-account", sending))
	if f.view.canSend() {
		t.Error("the view took an account with another identifier")
	}

	f.view.SetAccount(accountWith(t, f, "contacts-ui", sending))
	if !f.view.canSend() {
		t.Error("the view did not take the new capabilities")
	}
}
