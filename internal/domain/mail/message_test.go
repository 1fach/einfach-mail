package mail_test

import (
	"reflect"
	"strings"
	"testing"
	"time"

	"einfach-mail/internal/domain/mail"
	"einfach-mail/internal/domain/shared"
	"einfach-mail/internal/domain/shared/redacttest"
)

func syntheticMetadata(t *testing.T) mail.MessageMetadata {
	t.Helper()
	return mail.NewMessageMetadata(
		mail.NewMessageOrigin(
			shared.Some(mailbox(t, "from@example.test")),
			shared.Some(mailbox(t, "sender@example.test")),
		),
		time.Unix(0, 0),
		mail.ReadStateRead,
	).WithSubject(shared.Some("Synthetic subject"))
}

func completePatch() mail.MessageMetadataPatch {
	var patch mail.MessageMetadataPatch
	patch.SetSubject(shared.None[string]())
	patch.SetFrom(shared.None[mail.Mailbox]())
	patch.SetSender(shared.None[mail.Mailbox]())
	patch.SetReceivedAt(time.Unix(0, 0))
	patch.SetReadState(mail.ReadStateRead)
	return patch
}

func TestMessageMetadataPatchPreservesUnchangedFields(t *testing.T) {
	t.Parallel()
	original := syntheticMetadata(t).WithPreview(shared.Some(preview(t, "Synthetic")))
	metadata := original
	metadata.ApplyPatch(mail.MessageMetadataPatch{})
	if !reflect.DeepEqual(metadata, original) {
		t.Error("an empty patch changed the metadata")
	}
}

func TestMessageMetadataPatchClearsNullableAndReplacesPresentFields(t *testing.T) {
	t.Parallel()
	replacementTime := time.Unix(2, 0)
	replacementSender := mailbox(t, "new-sender@example.test")
	metadata := syntheticMetadata(t)
	var patch mail.MessageMetadataPatch
	patch.SetSubject(shared.None[string]())
	patch.SetFrom(shared.None[mail.Mailbox]())
	patch.SetSender(shared.Some(replacementSender))
	patch.SetReceivedAt(replacementTime)
	patch.SetReadState(mail.ReadStateUnread)
	patch.SetFollowUpFlagStatus(shared.Some(mail.FollowUpComplete))

	metadata.ApplyPatch(patch)

	if metadata.Subject().IsSome() || metadata.Origin().From().IsSome() {
		t.Error("explicit nulls did not clear subject and from")
	}
	if sender, _ := metadata.Origin().Sender().Get(); sender != replacementSender {
		t.Error("sender was not replaced")
	}
	if !metadata.ReceivedAt().Equal(replacementTime) {
		t.Errorf("ReceivedAt() = %v", metadata.ReceivedAt())
	}
	if metadata.ReadState() != mail.ReadStateUnread {
		t.Errorf("ReadState() = %v", metadata.ReadState())
	}
	if status, _ := metadata.FollowUpFlagStatus().Get(); status != mail.FollowUpComplete {
		t.Errorf("FollowUpFlagStatus() = %v", status)
	}
}

func TestCompleteDeltaPatchCreatesMessageWithExplicitNullableFields(t *testing.T) {
	t.Parallel()
	folder := folderReference(t, "account-1", "folder-1")
	var patch mail.MessageMetadataPatch
	patch.SetSubject(shared.None[string]())
	patch.SetFrom(shared.None[mail.Mailbox]())
	patch.SetSender(shared.Some(mailbox(t, "sender@example.test")))
	patch.SetReceivedAt(time.Unix(0, 0))
	patch.SetReadState(mail.ReadStateRead)

	message, ok := patch.CompleteMessage(folder, messageID(t, "message-1"))
	if !ok {
		t.Fatal("complete patch did not create a message")
	}
	if message.Folder() != folder || message.ID() != messageID(t, "message-1") {
		t.Error("message lost its folder or ID")
	}
	if message.Metadata().Subject().IsSome() || message.Metadata().Origin().From().IsSome() {
		t.Error("explicit nulls became values")
	}
	if sender, _ := message.Metadata().Origin().Sender().Get(); sender.Address() != "sender@example.test" {
		t.Errorf("sender = %q", sender.Address())
	}
}

func TestIncompleteDeltaPatchCannotCreateAMessage(t *testing.T) {
	t.Parallel()
	folder := folderReference(t, "account-1", "folder-1")
	required := map[string]func(*mail.MessageMetadataPatch){
		"received_at": func(p *mail.MessageMetadataPatch) { p.SetReceivedAt(time.Unix(0, 0)) },
		"read_state":  func(p *mail.MessageMetadataPatch) { p.SetReadState(mail.ReadStateRead) },
	}
	for missing := range required {
		var patch mail.MessageMetadataPatch
		for name, set := range required {
			if name != missing {
				set(&patch)
			}
		}
		if _, ok := patch.CompleteMessage(folder, messageID(t, "message-1")); ok {
			t.Errorf("patch without %s created a message", missing)
		}
	}
}

func TestCompleteDeltaPatchDefaultsOmittedNullableFieldsToNone(t *testing.T) {
	t.Parallel()
	folder := folderReference(t, "account-1", "folder-1")
	var patch mail.MessageMetadataPatch
	patch.SetReceivedAt(time.Unix(0, 0))
	patch.SetReadState(mail.ReadStateRead)

	message, ok := patch.CompleteMessage(folder, messageID(t, "draft-1"))
	if !ok {
		t.Fatal("patch with received_at and read_state did not create a message")
	}
	metadata := message.Metadata()
	if metadata.Subject().IsSome() || metadata.Origin().From().IsSome() || metadata.Origin().Sender().IsSome() {
		t.Error("omitted subject, from, and sender did not default to None")
	}

	cached := syntheticMetadata(t)
	var later mail.MessageMetadataPatch
	later.SetReadState(mail.ReadStateUnread)
	cached.ApplyPatch(later)
	if subject, _ := cached.Subject().Get(); subject != "Synthetic subject" {
		t.Errorf("omitted subject changed a cached message to %q", subject)
	}
	if from, _ := cached.Origin().From().Get(); from.Address() != "from@example.test" {
		t.Errorf("omitted from changed a cached message to %q", from.Address())
	}
	if sender, _ := cached.Origin().Sender().Get(); sender.Address() != "sender@example.test" {
		t.Errorf("omitted sender changed a cached message to %q", sender.Address())
	}
}

func TestMessageMetadataStoresReceivedInstantInUTC(t *testing.T) {
	t.Parallel()
	zone := time.FixedZone("synthetic", 2*60*60)
	local := time.Date(2030, time.January, 7, 9, 0, 0, 0, zone)
	metadata := mail.NewMessageMetadata(
		mail.NewMessageOrigin(shared.None[mail.Mailbox](), shared.None[mail.Mailbox]()),
		local,
		mail.ReadStateRead,
	)
	if metadata.ReceivedAt().Location() != time.UTC || !metadata.ReceivedAt().Equal(local) {
		t.Errorf("ReceivedAt() = %v, want the same instant in UTC", metadata.ReceivedAt())
	}
}

func TestMessageBodyKeepsContentAndRedactsIt(t *testing.T) {
	t.Parallel()
	body := mail.NewMessageBody(mail.BodyTypeHTML, "private synthetic body")
	if body.ContentType() != mail.BodyTypeHTML || body.Content() != "private synthetic body" {
		t.Error("body did not keep its type and content")
	}
	redacttest.AssertHides(t, body, "private synthetic body")
	if !strings.Contains(redacttest.Format(body), shared.Redacted) {
		t.Error("body output omitted the redaction marker")
	}
}

func TestMailFormattingRedactsNestedAccountAndMessageValues(t *testing.T) {
	t.Parallel()
	reference := folderReference(t, "account-id-marker", "folder-id-marker")
	folder, err := mail.NewFolder(reference, shared.None[mail.FolderReference](), "folder-name-marker")
	if err != nil {
		t.Fatal(err)
	}
	sender, err := mail.NewMailbox("sender-address-marker@example.test", shared.Some("sender-name-marker"))
	if err != nil {
		t.Fatal(err)
	}
	received := time.Unix(2_000_000_000, 0)
	metadata := mail.NewMessageMetadata(
		mail.NewMessageOrigin(shared.Some(sender), shared.Some(sender)),
		received,
		mail.ReadStateRead,
	).
		WithSubject(shared.Some("message-subject-marker")).
		WithFollowUpFlagStatus(shared.Some(mail.FollowUpFlagged))
	message := mail.NewMessage(reference, messageID(t, "message-id-marker"), metadata)
	var patch mail.MessageMetadataPatch
	patch.SetSubject(shared.Some("patch-subject-marker"))
	patch.SetFrom(shared.Some(sender))
	patch.SetReceivedAt(received)
	page := mail.NewDeltaPage(
		[]mail.DeltaChange{
			mail.NewUpsertChange(messageID(t, "delta-message-id-marker"), patch),
			mail.NewRemovedChange(messageID(t, "removed-message-id-marker")),
		},
		mail.NextDeltaPage(mail.NewDeltaLink("https://graph.example.test/?cursor=cursor-marker")),
	)
	markers := []string{
		"account-id-marker",
		"folder-id-marker",
		"message-id-marker",
		"folder-name-marker",
		"sender-address-marker",
		"sender-name-marker",
		"message-subject-marker",
		"patch-subject-marker",
		"cursor-marker",
		"2000000000",
		"2033",
	}
	for _, value := range []any{folder, message, patch, page} {
		redacttest.AssertHides(t, value, markers...)
	}
	output := redacttest.Format(message)
	for _, visible := range []string{"Read", "Flagged", shared.Redacted} {
		if !strings.Contains(output, visible) {
			t.Errorf("message output omitted %q: %s", visible, output)
		}
	}
}

func TestMessageMetadataStartsWithOnlyItsRequiredFields(t *testing.T) {
	t.Parallel()
	metadata := mail.NewMessageMetadata(
		mail.NewMessageOrigin(shared.None[mail.Mailbox](), shared.None[mail.Mailbox]()),
		time.Unix(0, 0),
		mail.ReadStateUnread,
	)
	if metadata.Subject().IsSome() || metadata.FollowUpFlagStatus().IsSome() || metadata.Preview().IsSome() {
		t.Error("new metadata has an optional field")
	}
	cleared := metadata.WithSubject(shared.Some("s")).WithSubject(shared.None[string]())
	if cleared.Subject().IsSome() {
		t.Error("WithSubject(None) did not clear the subject")
	}
}

func TestMessageMetadataWithPreviewSetsAndClearsThePreview(t *testing.T) {
	t.Parallel()
	value := preview(t, "Synthetic opening line")
	metadata := syntheticMetadata(t).WithPreview(shared.Some(value))
	if got, _ := metadata.Preview().Get(); got != value {
		t.Error("WithPreview did not set the preview")
	}
	if metadata.WithPreview(shared.None[mail.Preview]()).Preview().IsSome() {
		t.Error("WithPreview(None) did not clear the preview")
	}
}

func TestPreviewPatchKeepsSetsAndClearsThePreview(t *testing.T) {
	t.Parallel()
	original := preview(t, "Synthetic opening line")
	replacement := preview(t, "Replacement opening line")

	unchanged := syntheticMetadata(t).WithPreview(shared.Some(original))
	unchanged.ApplyPatch(mail.MessageMetadataPatch{})
	if got, _ := unchanged.Preview().Get(); got != original {
		t.Error("unchanged preview patch changed the preview")
	}

	cleared := syntheticMetadata(t).WithPreview(shared.Some(original))
	var clear mail.MessageMetadataPatch
	clear.SetPreview(shared.None[mail.Preview]())
	cleared.ApplyPatch(clear)
	if cleared.Preview().IsSome() {
		t.Error("SetPreview(None) did not clear the preview")
	}

	replaced := syntheticMetadata(t).WithPreview(shared.Some(original))
	var replace mail.MessageMetadataPatch
	replace.SetPreview(shared.Some(replacement))
	replaced.ApplyPatch(replace)
	if got, _ := replaced.Preview().Get(); got != replacement {
		t.Error("SetPreview(Some) did not replace the preview")
	}
}

func TestCompletePatchPreviewFollowsThePatch(t *testing.T) {
	t.Parallel()
	folder := folderReference(t, "account-1", "folder-1")
	value := preview(t, "Synthetic opening line")
	cases := []struct {
		name string
		set  func(*mail.MessageMetadataPatch)
		want shared.Option[mail.Preview]
	}{
		{"unchanged", func(*mail.MessageMetadataPatch) {}, shared.None[mail.Preview]()},
		{"set", func(p *mail.MessageMetadataPatch) { p.SetPreview(shared.Some(value)) }, shared.Some(value)},
		{"cleared", func(p *mail.MessageMetadataPatch) { p.SetPreview(shared.None[mail.Preview]()) }, shared.None[mail.Preview]()},
	}
	for _, tc := range cases {
		patch := completePatch()
		tc.set(&patch)
		message, ok := patch.CompleteMessage(folder, messageID(t, "message-1"))
		if !ok {
			t.Fatalf("%s: complete patch did not create a message", tc.name)
		}
		if message.Metadata().Preview() != tc.want {
			t.Errorf("%s: preview = %v, want %v", tc.name, message.Metadata().Preview(), tc.want)
		}
	}
}

func TestPreviewTextStaysOutOfFormatting(t *testing.T) {
	t.Parallel()
	metadata := syntheticMetadata(t).WithPreview(shared.Some(preview(t, "preview-marker")))
	var patch mail.MessageMetadataPatch
	patch.SetPreview(shared.Some(preview(t, "patch-preview-marker")))
	redacttest.AssertHides(t, metadata, "preview-marker")
	redacttest.AssertHides(t, patch, "preview-marker")
	if !strings.Contains(redacttest.Format(metadata), "Preview("+shared.Redacted+")") {
		t.Error("metadata output omitted the redacted preview")
	}
}

func TestDeltaChangesAndProgressExposeTheirParts(t *testing.T) {
	t.Parallel()
	var patch mail.MessageMetadataPatch
	patch.SetReadState(mail.ReadStateUnread)
	upsert := mail.NewUpsertChange(messageID(t, "message-1"), patch)
	if got, ok := upsert.Upsert(); !ok || !reflect.DeepEqual(got, patch) || upsert.IsRemoved() {
		t.Error("upsert change lost its patch")
	}
	removed := mail.NewRemovedChange(messageID(t, "message-2"))
	if _, ok := removed.Upsert(); ok || !removed.IsRemoved() || removed.ID() != messageID(t, "message-2") {
		t.Error("removed change is not a removal")
	}

	link := mail.NewDeltaLink("https://graph.example.test/delta?token=opaque")
	next := mail.NextDeltaPage(link)
	complete := mail.CompletedDeltaRound(link)
	if next.IsComplete() || !complete.IsComplete() || next.Link().Value() != link.Value() {
		t.Error("delta progress lost its state or link")
	}
	if got := redacttest.Format(complete); !strings.Contains(got, "Complete("+shared.Redacted+")") {
		t.Errorf("complete progress output = %s", got)
	}

	changes := []mail.DeltaChange{upsert, removed}
	page := mail.NewDeltaPage(changes, next)
	changes[0] = removed
	returned := page.Changes()
	returned[1] = upsert
	if got := page.Changes(); len(got) != 2 || got[0].IsRemoved() || !got[1].IsRemoved() {
		t.Error("delta page shares its changes with callers")
	}
}

func TestEnumNames(t *testing.T) {
	t.Parallel()
	names := map[string]string{
		mail.ReadStateRead.String():      "Read",
		mail.ReadStateUnread.String():    "Unread",
		mail.FollowUpNotFlagged.String(): "NotFlagged",
		mail.FollowUpFlagged.String():    "Flagged",
		mail.FollowUpComplete.String():   "Complete",
		mail.JunkStatusJunk.String():     "Junk",
		mail.JunkStatusNotJunk.String():  "NotJunk",
		mail.BodyTypeHTML.String():       "Html",
		mail.BodyTypeText.String():       "Text",
	}
	for got, want := range names {
		if got != want {
			t.Errorf("name = %q, want %q", got, want)
		}
	}
}
