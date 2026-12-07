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

// Focused and Other is a Microsoft Graph feature here. EWS has no safe, tested
// equivalent, so the action stays hidden on every Exchange version.
func TestCapabilitiesForVersion_NeverOffersFocusedAndOther(t *testing.T) {
	t.Parallel()
	for v := wire.Exchange2007SP1; v <= wire.MaxVersion; v++ {
		if provider.CapabilitiesForVersion(v).Mail().Supports(domainaccount.MailActionSetInferenceClassification) {
			t.Errorf("version %v must not support SetInferenceClassification", v)
		}
	}
	for _, v := range []wire.Version{wire.Exchange2007SP1 - 1, wire.MaxVersion + 1} {
		if provider.CapabilitiesForVersion(v).Mail().Supports(domainaccount.MailActionSetInferenceClassification) {
			t.Errorf("out-of-range version %v must not support SetInferenceClassification", v)
		}
	}
}

func TestInferenceClassificationWritesAreUnsupportedAndNeverReachTheServer(t *testing.T) {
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
			sender, err := domainmail.ParseRecipient("sender@example.test")
			if err != nil {
				t.Fatal(err)
			}
			override, err := domainmail.NewSenderClassificationOverride(sender, domainshared.None[string](), domainmail.InferenceClassificationOther)
			if err != nil {
				t.Fatal(err)
			}

			got, err := prov.SetMessageInferenceClassification(t.Context(), domainmail.NewFolderReference(accountID, fid), mid, domainmail.InferenceClassificationOther)
			if got != 0 || !errors.Is(err, appshared.ErrUnsupportedOperation) {
				t.Fatalf("SetMessageInferenceClassification = (%v, %v), want (0, ErrUnsupportedOperation)", got, err)
			}
			got, err = prov.SetSenderInferenceClassificationOverride(t.Context(), accountID, override)
			if got != 0 || !errors.Is(err, appshared.ErrUnsupportedOperation) {
				t.Fatalf("SetSenderInferenceClassificationOverride = (%v, %v), want (0, ErrUnsupportedOperation)", got, err)
			}

			mu.Lock()
			defer mu.Unlock()
			if len(actions) != before {
				t.Fatalf("unsupported writes sent requests to the server: %v", actions[before:])
			}
		})
	}
}
