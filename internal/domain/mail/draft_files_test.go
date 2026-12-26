package mail_test

import (
	"errors"
	"slices"
	"strings"
	"testing"
	"time"

	"einfach-mail/internal/domain/mail"
	"einfach-mail/internal/domain/shared"
)

func fileOf(t *testing.T, id, name string, size int64, kind mail.AttachmentKind, inline bool) mail.Attachment {
	t.Helper()
	attachmentID, err := mail.NewAttachmentID(id)
	if err != nil {
		t.Fatal(err)
	}
	file, err := mail.NewAttachment(attachmentID, name, "text/plain", shared.Some(size), kind, inline)
	if err != nil {
		t.Fatal(err)
	}
	return file
}

func plainFile(t *testing.T, id, name string, size int64) mail.Attachment {
	t.Helper()
	return fileOf(t, id, name, size, mail.AttachmentKindFile, false)
}

func outgoing(t *testing.T, name string, size int) mail.OutgoingAttachment {
	t.Helper()
	file, err := mail.NewOutgoingAttachment(name, "text/plain", []byte(strings.Repeat("x", size)))
	if err != nil {
		t.Fatal(err)
	}
	return file
}

func draftWithFiles(t *testing.T, files ...mail.Attachment) mail.VersionedServerDraft {
	t.Helper()
	draft, err := mail.NewVersionedServerDraft(accountID(t, "acct"), messageID(t, "draft"), draftVersion(t, "v1"),
		draftContent(t, []string{"bob@example.test"}, "s", "b"))
	if err != nil {
		t.Fatal(err)
	}
	draft, err = draft.WithAttachments(files)
	if err != nil {
		t.Fatalf("WithAttachments() error = %v", err)
	}
	return draft
}

func TestWithAttachmentsRefusesWhatTheComposerCannotKeep(t *testing.T) {
	t.Parallel()
	base, err := mail.NewVersionedServerDraft(accountID(t, "acct"), messageID(t, "draft"), draftVersion(t, "v1"),
		draftContent(t, []string{"bob@example.test"}, "s", "b"))
	if err != nil {
		t.Fatal(err)
	}
	unknownSize, err := mail.NewAttachment(mustAttachmentID(t, "u"), "u.txt", "text/plain", shared.None[int64](), mail.AttachmentKindFile, false)
	if err != nil {
		t.Fatal(err)
	}
	many := make([]mail.Attachment, 0, mail.MaxOutgoingAttachments+1)
	for i := 0; i <= mail.MaxOutgoingAttachments; i++ {
		many = append(many, plainFile(t, string(rune('a'+i)), "f.txt", 1))
	}
	for name, files := range map[string][]mail.Attachment{
		"an inline file":            {fileOf(t, "i", "logo.png", 5, mail.AttachmentKindFile, true)},
		"an attached message":       {fileOf(t, "m", "msg.eml", 5, mail.AttachmentKindItem, false)},
		"a link":                    {fileOf(t, "r", "link", 5, mail.AttachmentKindReference, false)},
		"a file of unknown length":  {unknownSize},
		"an empty file":             {plainFile(t, "e", "e.txt", 0)},
		"a file over the bound":     {plainFile(t, "b", "big.bin", mail.MaxOutgoingAttachmentBytes+1)},
		"two files with one ID":     {plainFile(t, "d", "a.txt", 1), plainFile(t, "d", "b.txt", 1)},
		"files over the total":      {plainFile(t, "x", "a.bin", mail.MaxOutgoingAttachmentBytes), plainFile(t, "y", "b.bin", 1)},
		"more files than a message": many,
	} {
		if _, err := base.WithAttachments(files); !errors.Is(err, mail.ErrDraftAttachmentUnsupported) {
			t.Errorf("%s: error = %v, want ErrDraftAttachmentUnsupported", name, err)
		}
	}
	kept := draftWithFiles(t, plainFile(t, "a", "a.txt", 3), plainFile(t, "b", "b.txt", 4))
	if got := kept.Attachments(); len(got) != 2 {
		t.Fatalf("attachments = %d, want 2", len(got))
	}
	// The draft hands out a copy, so a caller cannot edit its inventory.
	kept.Attachments()[0] = plainFile(t, "z", "z.txt", 9)
	if kept.Attachments()[0].Name() != "a.txt" {
		t.Error("the inventory changed through the returned slice")
	}
}

func mustAttachmentID(t *testing.T, value string) mail.AttachmentID {
	t.Helper()
	id, err := mail.NewAttachmentID(value)
	if err != nil {
		t.Fatal(err)
	}
	return id
}

func TestDraftFilesUpdateNamesAdditionsAndRemovals(t *testing.T) {
	t.Parallel()
	source := draftWithFiles(t, plainFile(t, "a", "a.txt", 3), plainFile(t, "b", "b.txt", 4))
	content := source.Content()

	if _, err := mail.NewDraftFilesUpdate(source, content, nil, nil); !errors.Is(err, mail.ErrDraftUnchanged) {
		t.Errorf("no change error = %v, want ErrDraftUnchanged", err)
	}
	update, err := mail.NewDraftFilesUpdate(source, content, []mail.OutgoingAttachment{outgoing(t, "c.txt", 5)}, []mail.AttachmentID{mustAttachmentID(t, "a")})
	if err != nil {
		t.Fatalf("a file-only change error = %v, want a valid update", err)
	}
	if !update.ChangesFiles() || len(update.Additions()) != 1 || len(update.Removals()) != 1 {
		t.Fatalf("update = %d additions, %d removals", len(update.Additions()), len(update.Removals()))
	}
	if kept := update.KeptFiles(); len(kept) != 1 || kept[0].Name() != "b.txt" {
		t.Fatalf("kept files = %v, want b.txt", kept)
	}
	if !update.ConfirmsFiles([]mail.Attachment{plainFile(t, "new-b", "b.txt", 4), plainFile(t, "new-c", "c.txt", 5)}) {
		t.Error("files that match by name and length, under new IDs, were not confirmed")
	}
	if !update.ConfirmsFiles([]mail.Attachment{plainFile(t, "b", "b.txt", 4), plainFile(t, "new-c", "c.txt", 5+exchangeOverhead)}) {
		t.Error("an upload read back with the Exchange attachment overhead was not confirmed")
	}
	for name, got := range map[string][]mail.Attachment{
		"the removed file stayed": {plainFile(t, "a", "a.txt", 3), plainFile(t, "b", "b.txt", 4), plainFile(t, "c", "c.txt", 5)},
		"the addition is missing": {plainFile(t, "b", "b.txt", 4)},
		"the file is truncated":   {plainFile(t, "b", "b.txt", 4), plainFile(t, "c", "c.txt", 4)},
		"a kept file changed":     {plainFile(t, "b", "b.txt", 5), plainFile(t, "c", "c.txt", 5)},
		"the name differs":        {plainFile(t, "b", "b.txt", 4), plainFile(t, "c", "d.txt", 5)},
		"an unknown length":       {plainFile(t, "b", "b.txt", 4), unsizedFile(t, "c", "c.txt")},
		"an extra file":           {plainFile(t, "b", "b.txt", 4), plainFile(t, "c", "c.txt", 5), plainFile(t, "d", "d.txt", 1)},
	} {
		if update.ConfirmsFiles(got) {
			t.Errorf("%s, yet the files were confirmed", name)
		}
	}
	// The source is not edited by the update.
	if len(source.Attachments()) != 2 {
		t.Error("the update changed its source")
	}
}

func TestDraftFilesUpdateRefusesBadRemovalsAndLimits(t *testing.T) {
	t.Parallel()
	source := draftWithFiles(t, plainFile(t, "a", "a.txt", mail.MaxOutgoingAttachmentBytes-10))
	content := source.Content()
	if _, err := mail.NewDraftFilesUpdate(source, content, nil, []mail.AttachmentID{mustAttachmentID(t, "ghost")}); !errors.Is(err, mail.ErrDraftAttachmentUnknown) {
		t.Errorf("a removal of an absent file error = %v, want ErrDraftAttachmentUnknown", err)
	}
	a := mustAttachmentID(t, "a")
	if _, err := mail.NewDraftFilesUpdate(source, content, nil, []mail.AttachmentID{a, a}); !errors.Is(err, mail.ErrDraftAttachmentUnknown) {
		t.Errorf("a file removed twice error = %v, want ErrDraftAttachmentUnknown", err)
	}
	if _, err := mail.NewDraftFilesUpdate(source, content, []mail.OutgoingAttachment{outgoing(t, "c.txt", 11)}, nil); !errors.Is(err, mail.ErrAttachmentTooLarge) {
		t.Errorf("an addition over the total with the kept file error = %v, want ErrAttachmentTooLarge", err)
	}
	if _, err := mail.NewDraftFilesUpdate(source, content, []mail.OutgoingAttachment{outgoing(t, "c.txt", 11)}, []mail.AttachmentID{a}); err != nil {
		t.Errorf("the same addition after the kept file was removed error = %v, want valid", err)
	}
}

func TestLandedAdditionsCountsEachNewFileOnce(t *testing.T) {
	t.Parallel()
	before := []mail.Attachment{plainFile(t, "k", "keep.txt", 3)}
	additions := []mail.OutgoingAttachment{outgoing(t, "a.txt", 5), outgoing(t, "a.txt", 5), outgoing(t, "b.txt", 6)}
	after := []mail.Attachment{plainFile(t, "k2", "keep.txt", 3), plainFile(t, "n1", "a.txt", 5), plainFile(t, "n2", "b.txt", 6)}
	got := mail.LandedAdditions(before, after, additions)
	if !slices.Equal(got, []bool{true, false, true}) {
		t.Fatalf("landed = %v, want the first a.txt and b.txt, with the second a.txt still to upload", got)
	}
	if got := mail.LandedAdditions(before, before, additions); slices.Contains(got, true) {
		t.Fatalf("landed = %v, want none when nothing is new", got)
	}
}

func TestPendingDraftSavePhases(t *testing.T) {
	t.Parallel()
	account, draft := accountID(t, "acct"), messageID(t, "draft")
	at := time.Date(2030, 1, 2, 3, 4, 5, 0, time.UTC)
	created := mail.NewPendingDraftSave(account, mail.NewDraftOperationID(), shared.None[string](), at)
	if created.Phase() != mail.DraftSaveCreateUncertain || created.DraftID().IsSome() || created.HasFiles() {
		t.Fatal("a new marker is an uncertain create with no draft and no files")
	}
	step := created.WithFiles().ForDraft(draft, true)
	if step.Phase() != mail.DraftSaveStepUncertain || !step.HasFiles() || step.DraftID() != shared.Some(draft) {
		t.Fatalf("a stopped uncertain step = (%v, files %v)", step.Phase(), step.HasFiles())
	}
	if refused := created.ForDraft(draft, false); refused.Phase() != mail.DraftSaveIncomplete {
		t.Errorf("a refused step phase = %v, want incomplete", refused.Phase())
	}
	if incomplete := step.ForDraft(draft, false); incomplete.Phase() != mail.DraftSaveIncomplete || !incomplete.HasFiles() {
		t.Fatalf("a read that shows the draft = (%v, files %v), want incomplete with files", incomplete.Phase(), incomplete.HasFiles())
	}
	for name, restore := range map[string]func() (mail.PendingDraftSave, error){
		"create with a draft": func() (mail.PendingDraftSave, error) {
			return mail.RestorePendingDraftSave(account, created.OperationID(), shared.None[string](), at, mail.DraftSaveCreateUncertain, shared.Some(draft), false)
		},
		"step with no draft": func() (mail.PendingDraftSave, error) {
			return mail.RestorePendingDraftSave(account, created.OperationID(), shared.None[string](), at, mail.DraftSaveStepUncertain, shared.None[shared.MessageID](), true)
		},
		"unknown phase": func() (mail.PendingDraftSave, error) {
			return mail.RestorePendingDraftSave(account, created.OperationID(), shared.None[string](), at, mail.DraftSavePhase(9), shared.None[shared.MessageID](), false)
		},
	} {
		if _, err := restore(); err == nil {
			t.Errorf("restoring a %s was accepted", name)
		}
	}
	restored, err := mail.RestorePendingDraftSave(account, step.OperationID(), shared.None[string](), at, mail.DraftSaveIncomplete, shared.Some(draft), true)
	if err != nil || restored.Phase() != mail.DraftSaveIncomplete || !restored.HasFiles() {
		t.Fatalf("RestorePendingDraftSave() = (%v, %v)", restored.Phase(), err)
	}
	for phase, want := range map[mail.DraftSavePhase]string{
		mail.DraftSaveCreateUncertain: "create_uncertain",
		mail.DraftSaveStepUncertain:   "step_uncertain",
		mail.DraftSaveIncomplete:      "incomplete",
	} {
		if phase.String() != want {
			t.Errorf("phase name = %q, want %q: it is the stored value", phase.String(), want)
		}
	}
}

// exchangeOverhead stands for what PidTagAttachSize adds to the bytes of a
// file: the sizes of the other properties of the attachment object.
const exchangeOverhead = 384

func unsizedFile(t *testing.T, id, name string) mail.Attachment {
	t.Helper()
	file, err := mail.NewAttachment(mustAttachmentID(t, id), name, "text/plain", shared.None[int64](), mail.AttachmentKindFile, false)
	if err != nil {
		t.Fatal(err)
	}
	return file
}

func TestFilesMatchAdditionsAcceptsTheServerSizeOfAnAttachment(t *testing.T) {
	t.Parallel()
	additions := []mail.OutgoingAttachment{outgoing(t, "a.txt", 5), outgoing(t, "b.txt", 9)}
	for name, tc := range map[string]struct {
		got  []mail.Attachment
		want bool
	}{
		"the exact length":                 {[]mail.Attachment{plainFile(t, "1", "a.txt", 5), plainFile(t, "2", "b.txt", 9)}, true},
		"the Exchange overhead":            {[]mail.Attachment{plainFile(t, "1", "a.txt", 5+exchangeOverhead), plainFile(t, "2", "b.txt", 9+exchangeOverhead)}, true},
		"in another order":                 {[]mail.Attachment{plainFile(t, "2", "b.txt", 9+exchangeOverhead), plainFile(t, "1", "a.txt", 5+exchangeOverhead)}, true},
		"one file truncated":               {[]mail.Attachment{plainFile(t, "1", "a.txt", 4), plainFile(t, "2", "b.txt", 9+exchangeOverhead)}, false},
		"one file missing":                 {[]mail.Attachment{plainFile(t, "1", "a.txt", 5+exchangeOverhead)}, false},
		"one file renamed":                 {[]mail.Attachment{plainFile(t, "1", "a.txt", 5+exchangeOverhead), plainFile(t, "2", "c.txt", 9+exchangeOverhead)}, false},
		"an extra file":                    {[]mail.Attachment{plainFile(t, "1", "a.txt", 5), plainFile(t, "2", "b.txt", 9), plainFile(t, "3", "c.txt", 1)}, false},
		"a name twice and another missing": {[]mail.Attachment{plainFile(t, "1", "a.txt", 5), plainFile(t, "2", "a.txt", 9)}, false},
		"no files":                         {nil, false},
	} {
		if got := mail.FilesMatchAdditions(additions, tc.got); got != tc.want {
			t.Errorf("%s: FilesMatchAdditions = %v, want %v", name, got, tc.want)
		}
	}
	if !mail.FilesMatchAdditions(nil, nil) {
		t.Error("no additions and no files must match")
	}
}

func TestFilesMatchAdditionsPairsSameNamedFilesBySize(t *testing.T) {
	t.Parallel()
	additions := []mail.OutgoingAttachment{outgoing(t, "a.txt", 5), outgoing(t, "a.txt", 500)}
	if !mail.FilesMatchAdditions(additions, []mail.Attachment{plainFile(t, "1", "a.txt", 500+exchangeOverhead), plainFile(t, "2", "a.txt", 5+exchangeOverhead)}) {
		t.Error("two same-named files with the overhead were not confirmed")
	}
	// The larger file cannot be the smaller upload's read-back.
	if mail.FilesMatchAdditions(additions, []mail.Attachment{plainFile(t, "1", "a.txt", 5+exchangeOverhead), plainFile(t, "2", "a.txt", 50)}) {
		t.Error("a truncated larger file was confirmed because the smaller one was big enough")
	}
}

func TestSameFilesComparesServerSizesExactly(t *testing.T) {
	t.Parallel()
	a := []mail.Attachment{plainFile(t, "1", "a.txt", 5+exchangeOverhead)}
	if !mail.SameFiles(a, []mail.Attachment{plainFile(t, "9", "a.txt", 5+exchangeOverhead)}) {
		t.Error("the same server file under another ID was not the same")
	}
	if mail.SameFiles(a, []mail.Attachment{plainFile(t, "1", "a.txt", 6+exchangeOverhead)}) {
		t.Error("two server files of different sizes were the same")
	}
}

func TestConfirmsFilesNeedsEveryRemovalGone(t *testing.T) {
	t.Parallel()
	source := draftWithFiles(t, plainFile(t, "old", "report.txt", 5+exchangeOverhead))
	update, err := mail.NewDraftFilesUpdate(source, source.Content(), []mail.OutgoingAttachment{outgoing(t, "report.txt", 7)}, []mail.AttachmentID{mustAttachmentID(t, "old")})
	if err != nil {
		t.Fatal(err)
	}
	if !update.ConfirmsFiles([]mail.Attachment{plainFile(t, "new", "report.txt", 7+exchangeOverhead)}) {
		t.Error("a replaced file was not confirmed")
	}
	// The delete failed and the upload failed too: the old file of the same name remains.
	if update.ConfirmsFiles([]mail.Attachment{plainFile(t, "old", "report.txt", 7+exchangeOverhead)}) {
		t.Error("the file that should have been removed was taken for its replacement")
	}
	if update.ConfirmsFiles([]mail.Attachment{plainFile(t, "old", "report.txt", 5+exchangeOverhead), plainFile(t, "new", "report.txt", 7+exchangeOverhead)}) {
		t.Error("the removed file stayed, yet the update was confirmed")
	}
}

func TestLandedAdditionsReadsTheServerSize(t *testing.T) {
	t.Parallel()
	before := []mail.Attachment{plainFile(t, "k", "keep.txt", 3+exchangeOverhead)}
	small, large := outgoing(t, "a.txt", 5), outgoing(t, "a.txt", 500)
	additions := []mail.OutgoingAttachment{small, large, outgoing(t, "b.txt", 6)}
	keep := plainFile(t, "k", "keep.txt", 3+exchangeOverhead)
	for name, tc := range map[string]struct {
		after []mail.Attachment
		want  []bool
	}{
		"nothing landed":        {[]mail.Attachment{keep}, []bool{false, false, false}},
		"every file landed":     {[]mail.Attachment{keep, plainFile(t, "1", "a.txt", 5+exchangeOverhead), plainFile(t, "2", "a.txt", 500+exchangeOverhead), plainFile(t, "3", "b.txt", 6+exchangeOverhead)}, []bool{true, true, true}},
		"only the larger":       {[]mail.Attachment{keep, plainFile(t, "2", "a.txt", 500+exchangeOverhead)}, []bool{false, true, false}},
		"only the smaller":      {[]mail.Attachment{keep, plainFile(t, "1", "a.txt", 5+exchangeOverhead)}, []bool{true, false, false}},
		"a truncated large one": {[]mail.Attachment{keep, plainFile(t, "2", "a.txt", 50)}, []bool{true, false, false}},
		"too short for any":     {[]mail.Attachment{keep, plainFile(t, "2", "a.txt", 3)}, []bool{false, false, false}},
		"IDs renumbered":        {[]mail.Attachment{plainFile(t, "other", "keep.txt", 3+exchangeOverhead), plainFile(t, "x", "b.txt", 6+exchangeOverhead)}, []bool{false, false, true}},
	} {
		if got := mail.LandedAdditions(before, tc.after, additions); !slices.Equal(got, tc.want) {
			t.Errorf("%s: landed = %v, want %v", name, got, tc.want)
		}
	}
}

func TestLandedAdditionsTakesFilesTheSaveRemovedIntoAccount(t *testing.T) {
	t.Parallel()
	newFile, other := outgoing(t, "new.txt", 1000), outgoing(t, "z.txt", 50)
	for name, tc := range map[string]struct {
		before, after []mail.Attachment
		want          []bool
	}{
		"a removed file and one upload landed": {
			before: []mail.Attachment{plainFile(t, "x", "old.txt", 500)},
			after:  []mail.Attachment{plainFile(t, "y", "new.txt", 1000+exchangeOverhead)},
			want:   []bool{true, false},
		},
		"a kept file, a removed file and one upload landed": {
			before: []mail.Attachment{plainFile(t, "k", "keep.txt", 3+exchangeOverhead), plainFile(t, "x", "old.txt", 500)},
			after:  []mail.Attachment{plainFile(t, "k", "keep.txt", 3+exchangeOverhead), plainFile(t, "y", "new.txt", 1000+exchangeOverhead)},
			want:   []bool{true, false},
		},
		"a removed file and no upload landed": {
			before: []mail.Attachment{plainFile(t, "x", "old.txt", 500)},
			after:  nil,
			want:   []bool{false, false},
		},
		"a removed file and both uploads landed": {
			before: []mail.Attachment{plainFile(t, "x", "old.txt", 500)},
			after:  []mail.Attachment{plainFile(t, "y", "new.txt", 1000+exchangeOverhead), plainFile(t, "z", "z.txt", 50+exchangeOverhead)},
			want:   []bool{true, true},
		},
	} {
		if got := mail.LandedAdditions(tc.before, tc.after, []mail.OutgoingAttachment{newFile, other}); !slices.Equal(got, tc.want) {
			t.Errorf("%s: landed = %v, want %v", name, got, tc.want)
		}
	}
}

// A server that renumbers its IDs shows a file the draft already held as new.
// It must not be credited to an addition of the same name that was never uploaded.
func TestLandedAdditionsDoesNotCreditARenumberedKeptFile(t *testing.T) {
	t.Parallel()
	before := []mail.Attachment{plainFile(t, "a", "report.txt", 100+exchangeOverhead)}
	after := []mail.Attachment{plainFile(t, "renumbered", "report.txt", 100+exchangeOverhead)}
	if got := mail.LandedAdditions(before, after, []mail.OutgoingAttachment{outgoing(t, "report.txt", 50)}); !slices.Equal(got, []bool{false}) {
		t.Fatalf("landed = %v, want the kept file not to count as the upload", got)
	}
	// The upload did land when a second file of that name appears beside it.
	after = append(after, plainFile(t, "u", "report.txt", 50+exchangeOverhead))
	if got := mail.LandedAdditions(before, after, []mail.OutgoingAttachment{outgoing(t, "report.txt", 50)}); !slices.Equal(got, []bool{true}) {
		t.Fatalf("landed = %v, want the new second file credited", got)
	}
}
