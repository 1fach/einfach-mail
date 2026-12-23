package workspace

import (
	"context"
	"strings"
	"testing"

	"github.com/egoist/mygo/ui"

	appshared "einfach-mail/internal/application/shared"
	uiaccount "einfach-mail/internal/ui/account"
	uimail "einfach-mail/internal/ui/mail"
)

// realMailFactory builds the production Mail view over the session, as the
// composition root does.
func realMailFactory(args FeatureViewArgs) FeaturePane {
	return uimail.NewView(uimail.Options{
		Account:           args.Account,
		Workflow:          args.Session.Mail(),
		RequestPermission: args.RequestPermission,
		PostUI:            args.PostUI,
	})
}

// typeSignature types text into the signature field, once the saved signature
// is loaded: the field takes no text before.
func typeSignature(t *testing.T, tt *ui.Tester, text string) {
	t.Helper()
	waitWorkspaceUntil(t, tt, func() bool {
		field, ok := tt.AccessByRole(ui.RoleTextField, "Signature")
		return ok && !field.Disabled
	}, "signature field to edit")
	if err := tt.Click("Signature"); err != nil {
		t.Fatalf("focus signature field: %v", err)
	}
	tt.Type(text)
}

func TestSettingsAccountsEditsTheSignatureOfTheOpenSession(t *testing.T) {
	w, _, _, _ := newConnectedTestWorkspace(t, false)
	tt := newTester(t, w.Build, 1280, 800)

	closeSettingsToMail(t, tt)
	waitWorkspaceUntil(t, tt, func() bool { return w.Destination() == DestinationMail && w.Session() != nil }, "Mail open")
	if err := tt.Click("Settings"); err != nil {
		t.Fatalf("open Settings: %v", err)
	}
	waitWorkspaceUntil(t, tt, func() bool { return tt.HasText("Email signature") }, "signature editor in Settings > Accounts")

	typeSignature(t, tt, "Synthetic Sender")
	clickScrolling(t, tt, "Save signature")
	waitWorkspaceUntil(t, tt, func() bool {
		sig, err := w.Session().Mail().LoadSignature(context.Background())
		return err == nil && sig.Text() == "Synthetic Sender"
	}, "signature stored through the session")
}

func TestSettingsLaunchOpensTheSessionAndEditsTheSignatureBeforeMail(t *testing.T) {
	w, opener, _, _ := newConnectedTestWorkspace(t, false)
	var mailPanes int
	w.mailFactory = func(args FeatureViewArgs) FeaturePane {
		mailPanes++
		return realMailFactory(args)
	}
	tt := newTester(t, w.Build, 1280, 800)

	if w.Destination() != DestinationSettings {
		t.Fatalf("launch destination = %v, want Settings", w.Destination())
	}
	waitWorkspaceUntil(t, tt, func() bool { return tt.HasText("Email signature") }, "signature editor on launch")
	if opener.openCalls.Load() != 1 || w.Session() == nil {
		t.Fatalf("OpenSession calls = %d, session open = %v, want one open and a session", opener.openCalls.Load(), w.Session() != nil)
	}
	if mailPanes != 0 || w.activePane != nil {
		t.Fatalf("Settings opened a Mail pane (%d built); the session must open alone", mailPanes)
	}
	if tt.HasText("Open Mail once to edit your signature.") {
		t.Fatal("the Open Mail hint is gone and must not show")
	}

	typeSignature(t, tt, "Synthetic Sender")
	clickScrolling(t, tt, "Save signature")
	session := w.Session()
	waitWorkspaceUntil(t, tt, func() bool {
		sig, err := session.Mail().LoadSignature(context.Background())
		return err == nil && sig.Text() == "Synthetic Sender"
	}, "signature stored")

	// Opening Mail reuses the same session and its new composer carries the signature.
	closeSettingsToMail(t, tt)
	waitWorkspaceUntil(t, tt, func() bool { return w.Destination() == DestinationMail && mailPanes == 1 }, "Mail open")
	if w.Session() != session || opener.openCalls.Load() != 1 {
		t.Fatalf("Settings then Mail opened %d sessions, want one shared session", opener.openCalls.Load())
	}
	waitWorkspaceUntil(t, tt, func() bool {
		return tt.Click("New mail") == nil
	}, "composer open")
	waitWorkspaceUntil(t, tt, func() bool {
		for _, node := range tt.AccessAll() {
			if strings.HasPrefix(node.Value, "\n\n-- \nSynthetic Sender") {
				return true
			}
		}
		return false
	}, "signature inserted into the new composer body")
}

func TestSettingsLaunchWithUnavailableCacheShowsTheErrorStateOnce(t *testing.T) {
	w, opener, _, _ := newConnectedTestWorkspace(t, false)
	opener.mu.Lock()
	opener.openErr = appshared.ErrCacheMissingEncryptionKey
	opener.mu.Unlock()
	tt := newTester(t, w.Build, 1280, 800)

	msg := uiaccount.CacheOpenErrorMessage(appshared.ErrCacheMissingEncryptionKey)
	waitWorkspaceUntil(t, tt, func() bool { return tt.HasText(msg) }, "cache error on launch")
	for range 5 {
		tt.Frame()
	}
	if opener.openCalls.Load() != 1 {
		t.Fatalf("OpenSession calls = %d, want one attempt and no retry loop", opener.openCalls.Load())
	}
	if tt.HasText("Email signature") || tt.HasText("Open Mail once to edit your signature.") {
		t.Fatalf("with no cache there is no signature card and no hint; texts=%q", tt.Texts())
	}
}
