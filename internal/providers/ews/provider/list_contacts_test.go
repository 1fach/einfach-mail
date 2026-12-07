package provider_test

import (
	"errors"
	"sync"
	"testing"

	appaccount "einfach-mail/internal/application/account"
	appshared "einfach-mail/internal/application/shared"
	domainaccount "einfach-mail/internal/domain/account"
	"einfach-mail/internal/providers/ews/provider"
	"einfach-mail/internal/providers/ews/wire"
)

// Contacts are read through Microsoft Graph here. EWS contacts sync is out of
// scope, so the action stays hidden on every Exchange version.
func TestCapabilitiesForVersion_NeverOffersReadingContacts(t *testing.T) {
	t.Parallel()
	versions := []wire.Version{wire.Exchange2007SP1 - 1, wire.MaxVersion + 1}
	for v := wire.Exchange2007SP1; v <= wire.MaxVersion; v++ {
		versions = append(versions, v)
	}
	for _, v := range versions {
		if provider.CapabilitiesForVersion(v).Mail().Supports(domainaccount.MailActionReadContacts) {
			t.Errorf("version %v must not support ReadContacts", v)
		}
	}
}

func TestListContactsIsUnsupportedAndNeverReachesTheServer(t *testing.T) {
	t.Parallel()
	for _, prof := range []serverProfile{profile2007SP1, profile2010RTM, profile2013RTM, profile2016} {
		t.Run(prof.name, func(t *testing.T) {
			t.Parallel()
			var mu sync.Mutex
			var actions []string
			var srv *syntheticEWS
			base := defaultBootstrapHandler(&srv)
			srv = newSyntheticEWS(t, prof, false, func(action, reqVersion, body string) (int, string) {
				mu.Lock()
				actions = append(actions, action)
				mu.Unlock()
				return base(action, reqVersion, body)
			})
			prov, _, _, accountID := connectSyntheticProvider(t, srv, appaccount.EwsAuthBasic)
			mu.Lock()
			before := len(actions)
			mu.Unlock()

			contacts, err := prov.ListContacts(t.Context(), accountID)
			if contacts != nil || !errors.Is(err, appshared.ErrUnsupportedOperation) {
				t.Fatalf("ListContacts = (%v, %v), want (nil, ErrUnsupportedOperation)", contacts, err)
			}

			mu.Lock()
			defer mu.Unlock()
			if len(actions) != before {
				t.Fatalf("an unsupported contacts read sent requests to the server: %v", actions[before:])
			}
		})
	}
}
