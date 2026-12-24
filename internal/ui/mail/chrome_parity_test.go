package mail

import (
	"slices"
	"testing"
	"time"

	"github.com/egoist/mygo/ui"

	"einfach-mail/internal/application/applicationtest"
	domainmail "einfach-mail/internal/domain/mail"
	domainshared "einfach-mail/internal/domain/shared"
	"einfach-mail/internal/ui/theme"
)

func textTop(t *testing.T, tt *ui.Tester, text string) float32 {
	t.Helper()
	r, ok := tt.Find(text)
	if !ok {
		t.Fatalf("no text %q; texts %q", text, tt.Texts())
	}
	return r.Y
}

func TestSidebarListsWellKnownFoldersThenTheFoldersHeadingAboveTheCustomOnes(t *testing.T) {
	h := newMailTestHarness(t, allMailCapabilities())
	tt := newTester(t, h.renderShell, 1600, 900)
	t.Cleanup(h.view.Close)
	h.waitSynced(t, tt)

	deleted, heading, projects := textTop(t, tt, "Deleted Items"), textTop(t, tt, "Folders"), textTop(t, tt, "Projects")
	if !(deleted < heading && heading < projects) {
		t.Errorf("Deleted Items at %v, the Folders heading at %v, Projects at %v, want the heading between", deleted, heading, projects)
	}
	for _, label := range []string{"Review mail permissions…", "Options for Projects", "Options for Inbox"} {
		if _, ok := accessNamed(tt, label); ok {
			t.Errorf("the sidebar still offers %q", label)
		}
	}
	if _, ok := tt.AccessByRole(ui.RoleButton, newFolderLabel); ok {
		t.Error("the sidebar still has a New folder button")
	}
}

func TestSidebarHasNoFoldersHeadingWithoutCustomFolders(t *testing.T) {
	h := newMailTestHarness(t, allMailCapabilities())
	h.provider.Folders = slices.DeleteFunc(slices.Clone(h.provider.Folders), func(f domainmail.Folder) bool {
		_, wellKnown := f.Kind().Get()
		return !wellKnown
	})
	h.cache.SeedFolders(h.provider.Folders...)
	tt := newTester(t, h.renderShell, 1600, 900)
	t.Cleanup(h.view.Close)
	h.waitSynced(t, tt)

	if tt.HasText("Folders") {
		t.Fatalf("a Folders heading is shown with no custom folder; texts %q", tt.Texts())
	}
}

func TestFolderHeadingMenuOffersNewFolderOnly(t *testing.T) {
	h := newMailTestHarness(t, allMailCapabilities())
	tt := newTester(t, h.renderShell, 1600, 900)
	t.Cleanup(h.view.Close)
	h.waitSynced(t, tt)

	if got := openFolderMenu(t, tt, "Folders"); !slices.Equal(got, []string{newFolderLabel}) {
		t.Errorf("the Folders heading menu = %q, want only %q", got, newFolderLabel)
	}
}

func TestMessageRowIsACardInsideTheListWithAnUnreadDotOnItsEdge(t *testing.T) {
	h := newMailTestHarness(t, allMailCapabilities())
	none := domainshared.None[domainmail.FollowUpFlagStatus]()
	unread := makeTestMessage(h.inboxRef, "u1", "Alice", "alice@example.test", "Unread note", "Preview", h.now.Add(-time.Hour), domainmail.ReadStateUnread, none)
	h.cache.SeedMessage(unread, domainshared.None[domainmail.MessageBody]())
	tt := newTester(t, h.renderShell, 1600, 900)
	t.Cleanup(h.view.Close)
	h.waitSynced(t, tt)

	list, ok := tt.AccessByRole(ui.RoleGroup, "Message list")
	if !ok {
		t.Fatalf("no message list; texts %q", tt.Texts())
	}
	row := mustAccessNamed(t, tt, "Alice <alice@example.test>. Unread note").Bounds
	if want := list.Bounds.W - 1 - 2*theme.SpaceS; row.W != want {
		t.Errorf("the row is %v wide in a list %v wide, want %v: 8 px of list padding each side and its edge", row.W, list.Bounds.W, want)
	}
	// The dot is 7 px, 5 px in from the row's left edge and 22 px down.
	dot := ui.Rect{X: row.X + 5, Y: row.Y + 22, W: 7, H: 7}
	if !hasColorIn(tt, dot, theme.Light().Primary, 6) {
		t.Error("the unread dot is not at 5, 22 of the row")
	}
	if hasColorIn(tt, ui.Rect{X: row.X + 14, Y: row.Y + 22, W: 10, H: 7}, theme.Light().Primary, 6) {
		t.Error("the unread dot is wider than 7 px or sits further in")
	}
}

func TestMessageRowTagNamesTheFirstAttachmentOnlyWhileTheMessageIsOpen(t *testing.T) {
	h := newMailTestHarness(t, allMailCapabilities())
	msg := makeMessageWithHasAttachments(h.inboxRef, "with-att", "With Files", domainshared.Some(true), h.now)
	h.cache.SeedMessage(msg, domainshared.Some(domainmail.NewMessageBody(domainmail.BodyTypeText, "has files")))
	id := applicationtest.Must(domainmail.NewAttachmentID("att-1"))
	report := applicationtest.Must(domainmail.NewAttachment(id, "report.pdf", "application/pdf", domainshared.Some(int64(2048)), domainmail.AttachmentKindFile, false))
	h.provider.AttachmentsByMessage = map[domainshared.MessageID][]domainmail.Attachment{msg.ID(): {report}}
	tt := newTester(t, h.renderShell, 1600, 900)
	t.Cleanup(h.view.Close)
	h.waitSynced(t, tt)

	rowTag := func() bool { return slices.Contains(tt.Texts(), attachmentTagFallback) }
	if !rowTag() {
		t.Fatalf("a row that is not open shows no %q tag; texts %q", attachmentTagFallback, tt.Texts())
	}
	if tt.HasText("report.pdf") {
		t.Fatal("a row that is not open names an attachment it has not loaded")
	}
	if err := tt.Click("Bob <bob@example.test>. With Files"); err != nil {
		t.Fatal(err)
	}
	waitMailUntil(t, tt, func() bool { return !rowTag() }, "the row naming its attachment")
	// The tag follows the preview in the row.
	texts := tt.Texts()
	if n := slices.Index(texts, "preview"); n < 0 || n+1 >= len(texts) || texts[n+1] != "report.pdf" {
		t.Errorf("the open row does not name its attachment under the preview; texts %q", texts)
	}
}

func TestListHeaderHasTheSearchPillBetweenTwoSquareButtons(t *testing.T) {
	h := newMailTestHarness(t, allMailCapabilities())
	tt := newTester(t, h.renderShell, 1600, 900)
	t.Cleanup(h.view.Close)
	h.waitSynced(t, tt)

	sync := mustAccessNamed(t, tt, syncLabel).Bounds
	if sync.W != 36 || sync.H != 36 {
		t.Errorf("the sync button is %vx%v, want 36 square", sync.W, sync.H)
	}
	search, ok := tt.AccessByRole(ui.RoleSearch, searchLandmark)
	if !ok {
		t.Fatalf("no search; texts %q", tt.Texts())
	}
	if search.Bounds.H != searchPillHeight {
		t.Errorf("the search pill is %v high, want %v", search.Bounds.H, searchPillHeight)
	}
	if !tt.HasText("Ctrl+F") {
		t.Errorf("the search shortcut is not shown; texts %q", tt.Texts())
	}
}

func mustAccessNamed(t *testing.T, tt *ui.Tester, name string) ui.AccessInfo {
	t.Helper()
	info, ok := accessNamed(tt, name)
	if !ok {
		t.Fatalf("no element named %q; texts %q", name, tt.Texts())
	}
	return info
}

// attachmentRect is the attachment's name where the reading pane draws it. A
// list row names the first attachment of the message that is open as well, and
// Find returns that one first.
func attachmentRect(tt *ui.Tester, name string) (ui.Rect, bool) {
	if info, ok := accessNamed(tt, "Preview "+name); ok {
		return info.Bounds, true
	}
	return tt.Find(name)
}

// readerHeadingShown reports whether the reading pane shows subject as its
// heading.
func readerHeadingShown(tt *ui.Tester, subject string) bool {
	_, ok := tt.AccessByRole(ui.RoleHeading, subject)
	return ok
}

// attachmentMenuOf right-clicks the attachment's chip and returns the labels of
// its menu, then closes it.
func attachmentMenuOf(t *testing.T, tt *ui.Tester, name string) []string {
	t.Helper()
	if err := tt.RightClick("Preview " + name); err != nil {
		t.Fatalf("right-click %s: %v", name, err)
	}
	tt.Frame()
	labels := shownMenu(tt)
	tt.Key(0, ui.KeyEscape)
	tt.Frame()
	return labels
}

// attachmentMenuItem finds an item of the attachment's menu, then closes it.
func attachmentMenuItem(t *testing.T, tt *ui.Tester, name, item string) (ui.AccessInfo, bool) {
	t.Helper()
	if err := tt.RightClick("Preview " + name); err != nil {
		t.Fatalf("right-click %s: %v", name, err)
	}
	tt.Frame()
	info, ok := tt.AccessByRole(ui.RoleMenuItem, item)
	tt.Key(0, ui.KeyEscape)
	tt.Frame()
	return info, ok
}

// chooseAttachmentMenuItem runs a command from the attachment's menu.
func chooseAttachmentMenuItem(t *testing.T, tt *ui.Tester, name, item string) {
	t.Helper()
	if err := tt.RightClick("Preview " + name); err != nil {
		t.Fatalf("right-click %s: %v", name, err)
	}
	if err := chooseMenuItem(tt, item); err != nil {
		t.Fatalf("choose %s: %v", item, err)
	}
}
