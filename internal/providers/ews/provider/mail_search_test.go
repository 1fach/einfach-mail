package provider_test

import (
	"context"
	"errors"
	"testing"

	"einfach-mail/internal/application/applicationtest"
	appmail "einfach-mail/internal/application/mail"
	appshared "einfach-mail/internal/application/shared"
	domainaccount "einfach-mail/internal/domain/account"
	domainmail "einfach-mail/internal/domain/mail"
	"einfach-mail/internal/domain/shared"
	"einfach-mail/internal/providers/ews/provider"
	"einfach-mail/internal/providers/ews/wire"
)

// Server search is built in a later change. Until then no Exchange version
// declares a capability for it, and the provider sends nothing.
func TestEWSDoesNotSearchTheServerYet(t *testing.T) {
	t.Parallel()
	for _, v := range []wire.Version{wire.Exchange2007SP1, wire.Exchange2010SP2, wire.Exchange2013, wire.Exchange2013SP1} {
		caps := provider.CapabilitiesForVersion(v).Mail()
		if caps.Supports(domainaccount.MailActionSearchServer) {
			t.Errorf("%v declares server search before it is implemented", v)
		}
	}
	accountID := applicationtest.AccountID("ews-search")
	query := applicationtest.Must(domainmail.ParseSearchQuery("synthetic"))
	_, err := (&provider.Provider{}).SearchMessages(context.Background(), applicationtest.FolderRef(accountID, "inbox"), query, shared.None[appmail.SearchCursor]())
	if !errors.Is(err, appshared.ErrUnsupportedOperation) {
		t.Fatalf("SearchMessages error = %v, want ErrUnsupportedOperation", err)
	}
}
