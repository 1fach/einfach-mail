package workspace

import (
	"context"
	"slices"
	"testing"

	"github.com/egoist/mygo/ui"

	uimail "einfach-mail/internal/ui/mail"
)

func TestPreviewMailComposerOffersTheFromPicker(t *testing.T) {
	w := NewPreviewWorkspace(PreviewOptions{
		Scenario:           PreviewFullAccess,
		InitialDestination: DestinationMail,
		MailViewFactory: func(args FeatureViewArgs) FeaturePane {
			return uimail.NewView(uimail.Options{
				Account:           args.Account,
				Workflow:          args.Session.Mail(),
				RequestPermission: args.RequestPermission,
				PostUI:            args.PostUI,
			})
		},
	})
	tt := ui.NewTester(w.Build, 1600, 900)
	waitWorkspaceUntil(t, tt, func() bool { return tt.HasText("New mail") }, "mail view")
	if err := tt.Click("New mail"); err != nil {
		t.Fatalf("open composer: %v", err)
	}
	tt.Frame()
	if !slices.Contains(tt.Texts(), "From") || !tt.HasText("preview@example.test") {
		t.Fatalf("preview composer has no From picker defaulting to the primary address; texts=%q", tt.Texts())
	}
	if err := tt.Click("preview@example.test"); err != nil {
		t.Fatalf("open the From picker: %v", err)
	}
	for _, alias := range []string{"billing@example.test", "support@example.test"} {
		if !slices.Contains(tt.Texts(), alias) {
			t.Errorf("From picker does not offer the preview alias %q; texts=%q", alias, tt.Texts())
		}
	}
}

func TestPreviewProviderVerifiesTheAccountsOwnAddresses(t *testing.T) {
	provider := &previewProvider{account: previewAccount(PreviewFullAccess)}
	senders, err := provider.VerifiedSenders(context.Background(), provider.account.Profile.ID())
	if err != nil {
		t.Fatal(err)
	}
	var got []string
	for _, sender := range senders {
		got = append(got, sender.Value())
	}
	want := []string{"preview@example.test", "billing@example.test", "support@example.test"}
	if !slices.Equal(got, want) {
		t.Errorf("VerifiedSenders = %q, want %q", got, want)
	}
}
