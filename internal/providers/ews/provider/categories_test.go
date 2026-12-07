package provider_test

import (
	"errors"
	"sync"
	"testing"

	appaccount "einfach-mail/internal/application/account"
	appshared "einfach-mail/internal/application/shared"
	domainaccount "einfach-mail/internal/domain/account"
	domainmail "einfach-mail/internal/domain/mail"
	domainshared "einfach-mail/internal/domain/shared"
	"einfach-mail/internal/providers/ews/provider"
	"einfach-mail/internal/providers/ews/wire"
)

// Categories are a Microsoft Graph feature here. EWS has no safe, tested
// equivalent, so the action stays hidden on every Exchange version.
func TestCapabilitiesForVersion_NeverOffersCategories(t *testing.T) {
	t.Parallel()
	versions := []wire.Version{wire.Exchange2007SP1 - 1, wire.MaxVersion + 1}
	for v := wire.Exchange2007SP1; v <= wire.MaxVersion; v++ {
		versions = append(versions, v)
	}
	for _, v := range versions {
		if provider.CapabilitiesForVersion(v).Mail().Supports(domainaccount.MailActionSetCategories) {
			t.Errorf("version %v must not support SetCategories", v)
		}
	}
}

func TestCategoriesAreUnsupportedAndNeverReachTheServer(t *testing.T) {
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
			fid, _ := domainshared.NewFolderID("inbox-id")
			mid, _ := domainshared.NewMessageID("m1")
			name, err := domainmail.ParseCategoryName("Red")
			if err != nil {
				t.Fatal(err)
			}

			catalog, err := prov.ListMasterCategories(t.Context(), accountID)
			if catalog != nil || !errors.Is(err, appshared.ErrUnsupportedOperation) {
				t.Fatalf("ListMasterCategories = (%v, %v), want (nil, ErrUnsupportedOperation)", catalog, err)
			}
			got, err := prov.SetMessageCategories(t.Context(), domainmail.NewFolderReference(accountID, fid), mid, []domainmail.CategoryName{name})
			if got != nil || !errors.Is(err, appshared.ErrUnsupportedOperation) {
				t.Fatalf("SetMessageCategories = (%v, %v), want (nil, ErrUnsupportedOperation)", got, err)
			}

			mu.Lock()
			defer mu.Unlock()
			if len(actions) != before {
				t.Fatalf("unsupported category calls sent requests to the server: %v", actions[before:])
			}
		})
	}
}
