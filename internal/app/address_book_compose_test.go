//go:build !race

package app

import (
	"testing"

	"github.com/egoist/mygo/ui"

	"einfach-mail/internal/ui/workspace"
)

// This test is left out of the race build. Moving from the Address Book to Mail
// makes the MyGo Tester print the new pane with %#v, which copies the Mail view
// while its first sync holds the view's mutex on another goroutine. The race
// detector reports that copy, which the app never makes.
func TestAddressBookNewMailOpensMailComposerWithRecipient(t *testing.T) {
	ws := buildPreviewWorkspace(previewConfig{
		Enabled:            true,
		Scenario:           workspace.PreviewFullAccess,
		InitialDestination: workspace.DestinationAddressBook,
		Now:                testNow,
	}, func(bool) {}, &previewHTMLRenderer{}, workspace.WindowControls{}, nil)

	tt := newTester(t, ws.Build, defaultWindowWidth, defaultWindowHeight, ui.TesterOptions{Now: testNow})
	waitUntil(t, tt, func() bool { return tt.HasText("Elena Example") }, "Address Book contacts rendered")
	clickWhenReady(t, tt, "Elena Example")
	clickWhenReady(t, tt, "New mail")
	waitUntil(t, tt, func() bool {
		return ws.Destination() == workspace.DestinationMail && tt.HasText("New message")
	}, "Mail composer opened")

	to, ok := tt.AccessByRole(ui.RoleComboBox, "To")
	if !ok {
		t.Fatalf("missing To field; texts=%q", tt.Texts())
	}
	if to.Value != "elena@example.test" {
		t.Errorf("To = %q, want the contact's primary address", to.Value)
	}
	waitUntil(t, tt, func() bool { return tt.Focused("Subject") }, "Subject focused")
}
