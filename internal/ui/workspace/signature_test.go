package workspace

import (
	"context"
	"testing"

	"github.com/egoist/mygo/ui"
)

func TestSettingsAccountsEditsTheSignatureOfTheOpenSession(t *testing.T) {
	w, _, _, _ := newConnectedTestWorkspace(t, false)
	tt := ui.NewTester(w.Build, 1280, 800)

	if err := tt.Click("Mail"); err != nil {
		t.Fatalf("open Mail: %v", err)
	}
	waitWorkspaceUntil(t, tt, func() bool { return w.Destination() == DestinationMail && w.Session() != nil }, "Mail open")
	if err := tt.Click("Settings"); err != nil {
		t.Fatalf("open Settings: %v", err)
	}
	waitWorkspaceUntil(t, tt, func() bool { return tt.HasText("Email signature") }, "signature editor in Settings > Accounts")

	if err := tt.Click("Signature"); err != nil {
		t.Fatalf("focus signature field: %v", err)
	}
	tt.Type("Synthetic Sender")
	if err := tt.Click("Save signature"); err != nil {
		t.Fatalf("save signature: %v", err)
	}
	waitWorkspaceUntil(t, tt, func() bool {
		sig, err := w.Session().Mail().LoadSignature(context.Background())
		return err == nil && sig.Text() == "Synthetic Sender"
	}, "signature stored through the session")
}

func TestSettingsAccountsWithoutASessionExplainsHowToEditTheSignature(t *testing.T) {
	w, _, _, _ := newConnectedTestWorkspace(t, false)
	tt := ui.NewTester(w.Build, 1280, 800)

	if w.Session() != nil {
		t.Fatal("test needs a workspace without an open session")
	}
	if !tt.HasText("Open Mail once to edit your signature.") {
		t.Fatalf("expected the signature hint; texts=%q", tt.Texts())
	}
	if tt.HasText("Save signature") {
		t.Fatal("the signature can be saved before any cache is open")
	}
}
