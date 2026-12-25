package workspace

import (
	"context"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/egoist/mygo/ui"

	appaccount "einfach-mail/internal/application/account"
	"einfach-mail/internal/application/applicationtest"
	domainaccount "einfach-mail/internal/domain/account"
	domaincalendar "einfach-mail/internal/domain/calendar"
	domainmail "einfach-mail/internal/domain/mail"
	domainshared "einfach-mail/internal/domain/shared"
	uicalendar "einfach-mail/internal/ui/calendar"
	uimail "einfach-mail/internal/ui/mail"
	uisettings "einfach-mail/internal/ui/settings"
)

type heldProvider struct {
	*previewProvider
	draft   domainmail.VersionedServerDraft
	release chan struct{}
}

func (p heldProvider) LoadVersionedEvent(_ context.Context, event domaincalendar.Occurrence) (domaincalendar.VersionedEvent, error) {
	<-p.release
	version, err := domaincalendar.NewEventVersion("v1")
	return domaincalendar.NewVersionedEvent(event, version), err
}

func (p heldProvider) LoadServerDraft(context.Context, domainshared.AccountID, domainshared.MessageID) (domainmail.VersionedServerDraft, error) {
	<-p.release
	return p.draft, nil
}

const heldDraftRow = "Ada Example <ada@example.test>. Held draft"

// newPaneWorkspace holds back the draft and the event's version until release
// is called.
func newPaneWorkspace(t *testing.T, dest Destination, width, height float32) (*Workspace, *ui.Tester, func()) {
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
		applicationtest.FolderRef(id, "projects"), domainshared.None[domainmail.FolderReference](), "Projects")))
	draftsFolder := applicationtest.FolderRef(id, "drafts")
	draft := mustPreviewMessage(draftsFolder, "held-draft", "ada@example.test", "Ada Example", now,
		domainmail.ReadStateRead, false, "Held draft", "Synthetic draft")
	draft = domainmail.NewMessage(draft.Folder(), draft.ID(), draft.Metadata().WithIsDraft(domainshared.Some(true)))
	messages[draftsFolder] = []domainmail.Message{draft}
	content := applicationtest.Must(domainmail.NewDraftContent(
		[]domainmail.Recipient{applicationtest.Must(domainmail.ParseRecipient("bob@example.test"))}, nil, nil,
		"Held draft", domainmail.NewPlainOutgoingBody("Synthetic draft"), domainshared.None[domainmail.Recipient]()))
	release := make(chan struct{})
	releaseDraft := sync.OnceFunc(func() { close(release) })
	t.Cleanup(releaseDraft)
	provider := heldProvider{
		previewProvider: &previewProvider{account: account, restores: true, seededAt: now, folders: folders, bodies: bodies},
		draft: applicationtest.Must(domainmail.NewVersionedServerDraft(
			id, draft.ID(), applicationtest.Must(domainmail.NewDraftVersion("v1")), content)),
		release: release,
	}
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
				Covered:            args.Covered,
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
	return w, tt, releaseDraft
}

func openDrawerAt(t *testing.T, tt *ui.Tester, clicks ...string) {
	t.Helper()
	clickEach(t, tt, append([]string{"Open navigation"}, clicks...)...)
}

// rightClickPrefix makes a step of clickEach a right-click, which opens the
// control's context menu.
const rightClickPrefix = "right-click "

// clickEach waits for a control the pane is still loading.
func clickEach(t *testing.T, tt *ui.Tester, labels ...string) {
	t.Helper()
	for _, step := range labels {
		label, secondary := strings.CutPrefix(step, rightClickPrefix)
		var err error
		waitWorkspaceUntil(t, tt, func() bool {
			// A menu item stays disabled while the folder it picked loads.
			if item, ok := tt.AccessByRole(ui.RoleMenuItem, label); ok && item.Disabled {
				return false
			}
			if secondary {
				err = tt.RightClick(label)
			} else {
				err = tt.Click(label)
			}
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
	_, tt, _ := newPaneWorkspace(t, DestinationMail, 640, 720)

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
		{"new folder", DestinationMail, []string{rightClickPrefix + "Projects", "New folder…"}, "Folder name"},
		{"rename folder", DestinationMail, []string{rightClickPrefix + "Projects", "Rename…"}, "Folder name"},
		{"new event", DestinationCalendar, []string{"New event"}, "Title"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			ui.TakeTurn(t)
			_, tt, _ := newPaneWorkspace(t, tc.dest, 640, 720)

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

// MyGo's AutoFocus ignores an open modal, so a composer that is made while the
// dialog or the drawer covers it must not ask for the focus. Resizing the
// window makes it anew under the Settings dialog.
func TestComposerRemadeUnderSettingsLeavesTheKeyboardThere(t *testing.T) {
	t.Parallel()
	ui.TakeTurn(t)
	_, tt, _ := newPaneWorkspace(t, DestinationMail, 1280, 800)
	clickEach(t, tt, "New mail", "Subject")
	tt.Key(ui.Cmd, ui.KeyComma)
	clickEach(t, tt, "Close settings")
	tt.Frame()
	if !tt.Focused("Subject") {
		t.Fatal("closing Settings did not return the focus to Subject")
	}
	tt.Key(ui.Cmd, ui.KeyComma)
	typeSignature(t, tt, "Synthetic ")

	tt.Resize(640, 800)
	tt.Frame()
	tt.Type("Sender")

	requireFieldValue(t, tt, "Signature", "Synthetic Sender")
}

func TestDraftArrivingUnderTheDrawerLeavesTheKeyboardThere(t *testing.T) {
	t.Parallel()
	ui.TakeTurn(t)
	_, tt, releaseDraft := newPaneWorkspace(t, DestinationMail, 640, 720)
	openDrawerAt(t, tt, "Drafts")
	tt.Key(0, ui.KeyEscape)
	clickEach(t, tt, heldDraftRow, "Edit draft")
	openDrawerAt(t, tt)

	releaseDraft()
	waitWorkspaceUntil(t, tt, func() bool { return tt.HasText("Discard draft") }, "the draft's composer")
	tt.Frame()

	if !tt.Focused("Close navigation") {
		t.Error("the drawer lost the focus to the composer it covers")
	}
}

// A press outside the drawer, with no menu open, closes it.
func TestPressOutsideTheDrawerClosesItWhenNoMenuIsOpen(t *testing.T) {
	t.Parallel()
	ui.TakeTurn(t)
	_, tt, _ := newPaneWorkspace(t, DestinationMail, 640, 720)

	openDrawerAt(t, tt)
	if _, open := tt.AccessByRole(ui.RoleNavigation, "Expanded navigation"); !open {
		t.Fatal("the drawer did not open")
	}
	tt.ClickAt(ui.Point{X: 630, Y: 700})
	requireDrawerClosed(t, tt)
}
