package mail_test

import (
	"errors"
	"testing"

	"einfach-mail/internal/domain/mail"
	"einfach-mail/internal/domain/shared"
	"einfach-mail/internal/domain/shared/redacttest"
)

func TestMailboxRequiresANonEmptyAddress(t *testing.T) {
	t.Parallel()
	for _, address := range []string{"", " \t\n", "\u00A0\u3000"} {
		if _, err := mail.NewMailbox(address, shared.None[string]()); !errors.Is(err, mail.ErrEmptyMailboxAddress) {
			t.Errorf("NewMailbox(%q) error = %v, want ErrEmptyMailboxAddress", address, err)
		}
	}
}

func TestMailboxKeepsAddressAndDisplayNameExactly(t *testing.T) {
	t.Parallel()
	box, err := mail.NewMailbox(" ada@example.test ", shared.Some(""))
	if err != nil {
		t.Fatal(err)
	}
	if box.Address() != " ada@example.test " {
		t.Errorf("Address() = %q", box.Address())
	}
	if name, ok := box.DisplayName().Get(); !ok || name != "" {
		t.Errorf("DisplayName() = %q, %v; want present empty name", name, ok)
	}
}

func TestMailboxFormattingRedactsAddressAndDisplayName(t *testing.T) {
	t.Parallel()
	box, err := mail.NewMailbox("mailbox-address-marker@example.test", shared.Some("mailbox-display-marker"))
	if err != nil {
		t.Fatal(err)
	}
	redacttest.AssertHides(t, box, "mailbox-address-marker", "mailbox-display-marker")
}

func TestFolderRejectsParentFromAnotherAccount(t *testing.T) {
	t.Parallel()
	reference := folderReference(t, "account-1", "folder-1")
	parent := folderReference(t, "account-2", "folder-2")
	_, err := mail.NewFolder(reference, shared.Some(parent), "Child")
	if !errors.Is(err, mail.ErrFolderParentAccountMismatch) {
		t.Errorf("error = %v, want ErrFolderParentAccountMismatch", err)
	}
}

func TestFolderRejectsItselfAsParent(t *testing.T) {
	t.Parallel()
	reference := folderReference(t, "account-1", "folder-1")
	_, err := mail.NewFolder(reference, shared.Some(reference), "Folder")
	if !errors.Is(err, mail.ErrFolderSelfParent) {
		t.Errorf("error = %v, want ErrFolderSelfParent", err)
	}
}

func TestFolderAcceptsADistinctParentFromTheSameAccount(t *testing.T) {
	t.Parallel()
	reference := folderReference(t, "account-1", "folder-1")
	parent := folderReference(t, "account-1", "folder-2")
	folder, err := mail.NewFolder(reference, shared.Some(parent), "Child")
	if err != nil {
		t.Fatal(err)
	}
	if got, _ := folder.Parent().Get(); got != parent || folder.Reference() != reference {
		t.Error("folder did not keep its reference and parent")
	}
}

func TestFolderStartsWithoutAKindOrUnreadCount(t *testing.T) {
	t.Parallel()
	folder, err := mail.NewFolder(folderReference(t, "account-1", "folder-1"), shared.None[mail.FolderReference](), "Folder")
	if err != nil {
		t.Fatal(err)
	}
	if folder.Kind().IsSome() || folder.UnreadCount().IsSome() {
		t.Error("new folder has a kind or unread count")
	}
}

func TestFolderBuildersSetAndClearTheKindAndUnreadCount(t *testing.T) {
	t.Parallel()
	folder, err := mail.NewFolder(folderReference(t, "account-1", "folder-1"), shared.None[mail.FolderReference](), "Folder")
	if err != nil {
		t.Fatal(err)
	}
	folder = folder.WithKind(shared.Some(mail.FolderKindInbox)).WithUnreadCount(shared.Some(mail.UnreadCount(12)))
	if kind, _ := folder.Kind().Get(); kind != mail.FolderKindInbox {
		t.Errorf("Kind() = %v", kind)
	}
	if count, _ := folder.UnreadCount().Get(); count != 12 {
		t.Errorf("UnreadCount() = %v", count)
	}
	cleared := folder.WithKind(shared.None[mail.FolderKind]()).WithUnreadCount(shared.None[mail.UnreadCount]())
	if cleared.Kind().IsSome() || cleared.UnreadCount().IsSome() {
		t.Error("builders did not clear kind and unread count")
	}
}

func TestFolderDisplayNameRejectsEmptyOrControlCharacters(t *testing.T) {
	t.Parallel()
	if _, err := mail.NewFolderDisplayName(""); !errors.Is(err, mail.ErrEmptyFolderDisplayName) {
		t.Errorf("empty name error = %v", err)
	}
	for _, name := range []string{"Synthetic\nProjects", "Tab\tName", "Del\u007f", "C1\u0085"} {
		if _, err := mail.NewFolderDisplayName(name); !errors.Is(err, mail.ErrFolderDisplayNameControlCharacter) {
			t.Errorf("NewFolderDisplayName(%q) error = %v", name, err)
		}
	}
	name, err := mail.NewFolderDisplayName("  Synthetic Projects  ")
	if err != nil || name.Value() != "  Synthetic Projects  " {
		t.Errorf("padded name = %q, %v; want it kept exactly", name.Value(), err)
	}
	redacttest.AssertHides(t, name, "Synthetic Projects")
}

func TestFolderKindResolutionStartsUnresolved(t *testing.T) {
	t.Parallel()
	var resolution mail.FolderKindResolution
	if !resolution.HasUnresolved() {
		t.Error("new resolution has no unresolved kind")
	}
	for _, kind := range mail.FolderKinds() {
		if !resolution.Status(kind).IsUnresolved() {
			t.Errorf("%v is not unresolved", kind)
		}
	}
}

func TestConfirmedAbsenceIsDistinctFromAnUnresolvedKind(t *testing.T) {
	t.Parallel()
	var resolution mail.FolderKindResolution
	resolution.ConfirmAbsent(mail.FolderKindArchive)
	if resolution.Status(mail.FolderKindArchive) != mail.AbsentFolderKind() {
		t.Error("Archive is not absent")
	}
	if !resolution.Status(mail.FolderKindInbox).IsUnresolved() {
		t.Error("Inbox is not unresolved")
	}
	if !resolution.HasUnresolved() {
		t.Error("resolution has no unresolved kind")
	}
}

func TestAFolderKeepsOnlyTheFirstKindInAResolution(t *testing.T) {
	t.Parallel()
	var resolution mail.FolderKindResolution
	sharedFolder := folderID(t, "shared-folder")
	if !resolution.Assign(mail.FolderKindInbox, sharedFolder) {
		t.Fatal("first assignment failed")
	}
	if resolution.Assign(mail.FolderKindArchive, sharedFolder) {
		t.Fatal("a second kind took an assigned folder")
	}
	if resolution.Status(mail.FolderKindInbox) != mail.AssignedFolderKind(sharedFolder) {
		t.Error("Inbox lost its folder")
	}
	if !resolution.Status(mail.FolderKindArchive).IsAbsent() {
		t.Error("Archive is not absent")
	}
	if count := countAssignments(&resolution); count != 1 {
		t.Errorf("assignments = %d, want 1", count)
	}
}

func TestAKindKeepsItsFirstFolderAssignment(t *testing.T) {
	t.Parallel()
	var resolution mail.FolderKindResolution
	first := folderID(t, "first-folder")
	if !resolution.Assign(mail.FolderKindInbox, first) {
		t.Fatal("first assignment failed")
	}
	if resolution.Assign(mail.FolderKindInbox, folderID(t, "second-folder")) {
		t.Fatal("a kind was reassigned")
	}
	if resolution.Status(mail.FolderKindInbox) != mail.AssignedFolderKind(first) {
		t.Error("Inbox lost its first folder")
	}
}

func TestEveryKindCanNameItsOwnFolder(t *testing.T) {
	t.Parallel()
	var resolution mail.FolderKindResolution
	for index, kind := range mail.FolderKinds() {
		if !resolution.Assign(kind, folderID(t, "folder-"+string(rune('0'+index)))) {
			t.Errorf("assigning %v failed", kind)
		}
	}
	if count := countAssignments(&resolution); count != 6 {
		t.Errorf("assignments = %d, want 6", count)
	}
	if resolution.HasUnresolved() {
		t.Error("resolution still has an unresolved kind")
	}
}

func TestFolderKindResolutionIteratesInStableOrderAndIgnoresUndefinedKinds(t *testing.T) {
	t.Parallel()
	var resolution mail.FolderKindResolution
	if resolution.Assign(mail.FolderKind(0), folderID(t, "f")) || resolution.Assign(mail.FolderKind(99), folderID(t, "f")) {
		t.Error("an undefined kind was assigned")
	}
	resolution.ConfirmAbsent(mail.FolderKind(0))
	if !resolution.Status(mail.FolderKind(99)).IsUnresolved() {
		t.Error("an undefined kind has a status")
	}
	var kinds []mail.FolderKind
	for kind := range resolution.Outcomes() {
		kinds = append(kinds, kind)
	}
	want := mail.FolderKinds()
	if len(kinds) != len(want) {
		t.Fatalf("Outcomes() yielded %v", kinds)
	}
	for index := range want {
		if kinds[index] != want[index] {
			t.Fatalf("Outcomes() order = %v, want %v", kinds, want)
		}
	}
}

func TestFolderKindResolutionFormattingRedactsFolderIDs(t *testing.T) {
	t.Parallel()
	var resolution mail.FolderKindResolution
	resolution.Assign(mail.FolderKindInbox, folderID(t, "inbox-folder-marker"))
	redacttest.AssertHides(t, resolution, "inbox-folder-marker")
	redacttest.AssertHides(t, &resolution, "inbox-folder-marker")
}

func countAssignments(resolution *mail.FolderKindResolution) int {
	count := 0
	for range resolution.Assignments() {
		count++
	}
	return count
}
