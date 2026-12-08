package mail_test

import (
	"errors"
	"testing"

	"einfach-mail/internal/domain/mail"
	"einfach-mail/internal/domain/shared"
	"einfach-mail/internal/domain/shared/redacttest"
)

func TestFolderDeltaUpsertKeepsItsFields(t *testing.T) {
	t.Parallel()
	change, err := mail.NewFolderDeltaUpsertChange(
		folderID(t, "child"), shared.Some(folderID(t, "root")), "Projects", shared.Some(mail.UnreadCount(3)), true,
	)
	if err != nil {
		t.Fatal(err)
	}
	if change.IsRemoved() || !change.IsHidden() || change.DisplayName() != "Projects" {
		t.Errorf("change = %+v, want a hidden upsert named Projects", change)
	}
	if change.ID() != folderID(t, "child") {
		t.Errorf("ID() = %v", change.ID())
	}
	if parent, ok := change.ParentID().Get(); !ok || parent != folderID(t, "root") {
		t.Errorf("ParentID() = %v, %v", parent, ok)
	}
	if count, ok := change.UnreadCount().Get(); !ok || count != 3 {
		t.Errorf("UnreadCount() = %v, %v", count, ok)
	}
}

func TestFolderDeltaUpsertRejectsEmptyNameAndSelfParent(t *testing.T) {
	t.Parallel()
	id := folderID(t, "folder")
	if _, err := mail.NewFolderDeltaUpsertChange(id, shared.None[shared.FolderID](), "", shared.None[mail.UnreadCount](), false); !errors.Is(err, mail.ErrEmptyFolderDisplayName) {
		t.Errorf("empty name error = %v, want ErrEmptyFolderDisplayName", err)
	}
	if _, err := mail.NewFolderDeltaUpsertChange(id, shared.Some(id), "Name", shared.None[mail.UnreadCount](), false); !errors.Is(err, mail.ErrFolderSelfParent) {
		t.Errorf("self parent error = %v, want ErrFolderSelfParent", err)
	}
}

func TestFolderDeltaRemovalCarriesOnlyItsID(t *testing.T) {
	t.Parallel()
	change := mail.NewFolderDeltaRemovedChange(folderID(t, "gone"))
	if !change.IsRemoved() || change.ID() != folderID(t, "gone") {
		t.Errorf("change = %+v, want a removal of gone", change)
	}
	if change.ParentID().IsSome() || change.DisplayName() != "" || change.UnreadCount().IsSome() || change.IsHidden() {
		t.Errorf("removal carries fields: %+v", change)
	}
}

func TestFolderDeltaRoundCopiesItsChanges(t *testing.T) {
	t.Parallel()
	changes := []mail.FolderDeltaChange{mail.NewFolderDeltaRemovedChange(folderID(t, "a"))}
	round := mail.NewFolderDeltaRound(changes, mail.NewDeltaLink("next-link"), true)
	changes[0] = mail.NewFolderDeltaRemovedChange(folderID(t, "mutated"))

	got := round.Changes()
	if len(got) != 1 || got[0].ID() != folderID(t, "a") {
		t.Fatalf("Changes() = %v, want the constructor's copy", got)
	}
	got[0] = mail.NewFolderDeltaRemovedChange(folderID(t, "returned"))
	if round.Changes()[0].ID() != folderID(t, "a") {
		t.Error("Changes() exposes the round's own slice")
	}
	if round.NextLink().Value() != "next-link" || !round.IsInitial() {
		t.Errorf("round = %v, %v; want next-link and initial", round.NextLink().Value(), round.IsInitial())
	}
	if mail.NewFolderDeltaRound(nil, mail.NewDeltaLink("x"), false).IsInitial() {
		t.Error("a continuation round reports IsInitial")
	}
}

func TestFolderDeltaCursorKeepsLinkAndRoot(t *testing.T) {
	t.Parallel()
	cursor := mail.NewFolderDeltaCursor(mail.NewDeltaLink("delta-link"), folderID(t, "root"))
	if cursor.DeltaLink().Value() != "delta-link" || cursor.MailboxRoot() != folderID(t, "root") {
		t.Errorf("cursor = %v", cursor)
	}
}

func TestFolderDeltaValuesRedactNamesIDsAndLinks(t *testing.T) {
	t.Parallel()
	upsert, err := mail.NewFolderDeltaUpsertChange(
		folderID(t, "folder-id-marker"), shared.Some(folderID(t, "parent-id-marker")),
		"display-name-marker", shared.Some(mail.UnreadCount(1)), false,
	)
	if err != nil {
		t.Fatal(err)
	}
	removed := mail.NewFolderDeltaRemovedChange(folderID(t, "folder-id-marker"))
	round := mail.NewFolderDeltaRound([]mail.FolderDeltaChange{upsert, removed}, mail.NewDeltaLink("link-marker"), true)
	cursor := mail.NewFolderDeltaCursor(mail.NewDeltaLink("link-marker"), folderID(t, "root-id-marker"))
	markers := []string{"folder-id-marker", "parent-id-marker", "display-name-marker", "link-marker", "root-id-marker"}
	for _, value := range []any{upsert, removed, round, cursor, []mail.FolderDeltaChange{upsert}} {
		redacttest.AssertHides(t, value, markers...)
	}
}
