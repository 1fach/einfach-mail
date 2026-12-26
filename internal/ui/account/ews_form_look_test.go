package account

import (
	"math"
	"testing"

	"github.com/egoist/mygo/ui"

	appaccount "einfach-mail/internal/application/account"
)

func openTallEwsForm(t *testing.T) *ui.Tester {
	t.Helper()
	view := NewView(Options{
		Services: Services{
			Workflow:       appaccount.NewAccountWorkflow(&fakeProvider{}),
			SessionFactory: &fakeRemover{},
		},
		SkipInitialRestore: true,
	})
	tt := newTester(t, renderAccount(view), 1000, 1300)
	if err := tt.Click("Connect Exchange Server…"); err != nil {
		t.Fatalf("open EWS form: %v", err)
	}
	tt.Frame()
	return tt
}

func boundsOf(t *testing.T, tt *ui.Tester, role ui.AccessRole, name string) ui.Rect {
	t.Helper()
	node, ok := tt.AccessByRole(role, name)
	if !ok {
		t.Fatalf("no %q on screen", name)
	}
	return node.Bounds
}

func near(t *testing.T, what string, got, want float32) {
	t.Helper()
	within(t, what, got, want, 0.6)
}

// fontSlack is how far the Advanced row may be from the design's 36 px in a
// font whose line is not the design's: the row is as tall as its label's line.
const fontSlack = 3

// within allows the difference between the font of the design and the one the
// tests draw with.
func within(t *testing.T, what string, got, want, slack float32) {
	t.Helper()
	if math.Abs(float64(got-want)) > float64(slack) {
		t.Errorf("%s is %.1f px, want %.0f", what, got, want)
	}
}

// The numbers are the design's, not the code's: fields sit 14 px apart, the
// Advanced row is 36 tall with the Server URL 14 below it, and the buttons are
// 32 tall and level.
func TestTheExchangeFormKeepsTheDesignsSpacing(t *testing.T) {
	tt := openTallEwsForm(t)
	mailbox := boundsOf(t, tt, ui.RoleTextField, "Mailbox address")
	authLabel := boundsOf(t, tt, ui.RoleText, "Auth scheme")
	near(t, "mailbox input to the Auth scheme label", authLabel.Y-(mailbox.Y+mailbox.H), 14)

	username := boundsOf(t, tt, ui.RoleTextField, "Username")
	mailServerLabel := boundsOf(t, tt, ui.RoleText, "Mail server")
	near(t, "username input to the Mail server label", mailServerLabel.Y-(username.Y+username.H), 14)

	server := boundsOf(t, tt, ui.RoleTextField, "Mail server (optional)")
	cancel := boundsOf(t, tt, ui.RoleButton, "Cancel")
	within(t, "mail server input to the buttons while Advanced is closed", cancel.Y-(server.Y+server.H), 14+36+14, fontSlack)

	if err := tt.Click("Advanced"); err != nil {
		t.Fatal(err)
	}
	settleAdvanced(tt)
	urlLabel := boundsOf(t, tt, ui.RoleText, "Server URL")
	within(t, "mail server input to the Server URL label", urlLabel.Y-(server.Y+server.H), 14+36+14, fontSlack)

	url := boundsOf(t, tt, ui.RoleTextField, "Server URL (optional)")
	help := boundsOf(t, tt, ui.RoleText, "Only needed if your server can't be found automatically.")
	near(t, "Server URL input to its help", help.Y-(url.Y+url.H), 6)

	cancel = boundsOf(t, tt, ui.RoleButton, "Cancel")
	connect := boundsOf(t, tt, ui.RoleButton, "Connect")
	near(t, "the help to the buttons", cancel.Y-(help.Y+help.H), 14)
	near(t, "Cancel height", cancel.H, 32)
	near(t, "Connect height", connect.H, 32)
	near(t, "Connect against Cancel", connect.Y, cancel.Y)
}
