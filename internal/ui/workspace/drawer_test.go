package workspace

import (
	"context"
	"testing"
	"time"

	"github.com/egoist/mygo/ui"

	appaccount "einfach-mail/internal/application/account"
	"einfach-mail/internal/application/applicationtest"
	domainaccount "einfach-mail/internal/domain/account"
	domainmail "einfach-mail/internal/domain/mail"
	domainshared "einfach-mail/internal/domain/shared"
	uicalendar "einfach-mail/internal/ui/calendar"
	uimail "einfach-mail/internal/ui/mail"
	uisettings "einfach-mail/internal/ui/settings"
)

// newPaneWorkspace shows the production Mail or Calendar view, over synthetic
// mail that has a folder of its own, for an account that may manage folders.
func newPaneWorkspace(t *testing.T, dest Destination, width, height float32) (*Workspace, *ui.Tester) {
	t.Helper()
	actions := []domainaccount.MailAction{
		domainaccount.MailActionSend, domainaccount.MailActionSaveDraft,
		domainaccount.MailActionCreateFolder, domainaccount.MailActionRenameFolder,
	}
	account := previewAccount(PreviewFullAccess)
	id := account.Profile.ID()
	profile, err := domainaccount.NewProfile(id, domainaccount.Identity{
		DisplayName:       "Synthetic Account",
		MailboxAddress:    "preview@example.test",
		UserPrincipalName: "preview@example.test",
	}, domainaccount.NewCapabilities(
		domainaccount.NewMailCapabilities(actions...), domainaccount.FullCalendarCapabilities(),
	))
	if err != nil {
		t.Fatal(err)
	}
	account.Profile = profile
	now := time.Now().UTC()
	folders, messages, bodies := previewSeedMail(id, now)
	folders = append(folders, applicationtest.Must(domainmail.NewFolder(
		applicationtest.FolderRef(id, "folder-projects"), domainshared.None[domainmail.FolderReference](), "Projects")))
	provider := &previewProvider{account: account, restores: true, seededAt: now, folders: folders, bodies: bodies}
	sessions := appaccount.NewAccountSessionFactory(provider, &previewCacheFactory{
		accountID: id,
		cache:     newPreviewSessionCache(id, now, folders, messages, bodies),
	})
	workflow := appaccount.NewAccountWorkflow(provider)
	if _, _, err := workflow.RestoreAccount(context.Background()); err != nil {
		t.Fatal(err)
	}
	w := NewWorkspace(Options{
		Workflow:           workflow,
		SessionFactory:     sessions,
		SettingsStore:      uisettings.NewMemoryStore(uisettings.AppearanceSettings{}),
		SkipInitialRestore: true,
		MailViewFactory: func(args FeatureViewArgs) FeaturePane {
			return uimail.NewView(uimail.Options{
				Account:            args.Account,
				Workflow:           args.Session.Mail(),
				PostUI:             args.PostUI,
				BuildSidebarToggle: args.BuildSidebarToggle,
				CloseDrawer:        args.CloseDrawer,
			})
		},
		CalendarViewFactory: func(args FeatureViewArgs) FeaturePane {
			return uicalendar.NewView(uicalendar.Options{
				Account:            args.Account,
				Workflow:           args.Session.Calendar(),
				PostUI:             args.PostUI,
				BuildSidebarToggle: args.BuildSidebarToggle,
				CloseDrawer:        args.CloseDrawer,
			})
		},
	})
	t.Cleanup(w.Close)
	w.Account().SetConnectedAccountForPreview(account)
	if w.session, err = sessions.OpenSession(context.Background(), id); err != nil {
		t.Fatal(err)
	}
	w.NavigateTo(dest)
	tt := newTester(t, w.Build, width, height)
	ready := "Q4 release checklist"
	if dest == DestinationCalendar {
		ready = "Week grid"
	}
	waitWorkspaceUntil(t, tt, func() bool { return tt.HasText(ready) }, ready)
	return w, tt
}

// openDrawerAt opens the compact drawer and clicks each control in it, waiting
// for a control that the pane is still loading.
func openDrawerAt(t *testing.T, tt *ui.Tester, clicks ...string) {
	t.Helper()
	for _, label := range append([]string{"Open navigation"}, clicks...) {
		var err error
		waitWorkspaceUntil(t, tt, func() bool {
			err = tt.Click(label)
			return err == nil
		}, "click "+label)
	}
}

func requireDrawerClosed(t *testing.T, tt *ui.Tester) {
	t.Helper()
	tt.Frame()
	if _, open := tt.AccessByRole(ui.RoleNavigation, "Expanded navigation"); open {
		t.Error("the drawer is still open over what it opened")
	}
}

// requireFieldValue reads a text field, or a recipient field that suggests
// contacts, which is a combo box.
func requireFieldValue(t *testing.T, tt *ui.Tester, label, want string) {
	t.Helper()
	tt.Frame()
	for _, node := range tt.AccessAll() {
		if node.Name == label && (node.Role == ui.RoleTextField || node.Role == ui.RoleComboBox) {
			if node.Value != want {
				t.Errorf("%s = %q, want %q", label, node.Value, want)
			}
			return
		}
	}
	t.Errorf("%s is not shown", label)
}

func TestNewMailFromTheDrawerClosesItAndTypesIntoTo(t *testing.T) {
	t.Parallel()
	ui.TakeTurn(t)
	_, tt := newPaneWorkspace(t, DestinationMail, 640, 720)

	openDrawerAt(t, tt, "New mail")

	requireDrawerClosed(t, tt)
	if !tt.Focused("To") {
		t.Error("To does not have the focus")
	}
	tt.Type("bob@example.test")
	requireFieldValue(t, tt, "To", "bob@example.test")
}

// A dialog opened from the drawer must have it closed: a press in the dialog
// is one outside the drawer, which then closes and takes the focus.
func TestDialogFromTheDrawerKeepsTheKeyboardWhenPressed(t *testing.T) {
	t.Parallel()
	for _, tc := range []struct {
		name   string
		dest   Destination
		clicks []string
		field  string
	}{
		{"new folder", DestinationMail, []string{"New folder…"}, "Folder name"},
		{"rename folder", DestinationMail, []string{"Options for Projects", "Rename…"}, "Folder name"},
		{"new event", DestinationCalendar, []string{"New event…"}, "Title"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			ui.TakeTurn(t)
			_, tt := newPaneWorkspace(t, tc.dest, 640, 720)

			openDrawerAt(t, tt, tc.clicks...)

			requireDrawerClosed(t, tt)
			field, ok := tt.AccessByRole(ui.RoleTextField, tc.field)
			if !ok || !tt.Focused(tc.field) {
				t.Fatalf("%s is not focused (shown %t)", tc.field, ok)
			}
			tt.ClickAt(center(field.Bounds))
			tt.Key(ui.Cmd, ui.KeyA)
			tt.Type("typed")
			requireFieldValue(t, tt, tc.field, "typed")
		})
	}
}
