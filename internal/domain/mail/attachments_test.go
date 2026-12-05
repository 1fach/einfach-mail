package mail_test

import (
	"testing"

	"einfach-mail/internal/domain/mail"
	"einfach-mail/internal/domain/shared"
)

func TestMessageMetadataStartsWithUnknownAttachments(t *testing.T) {
	t.Parallel()
	if syntheticMetadata(t).HasAttachments().IsSome() {
		t.Error("new metadata reports a known attachment flag, want unknown")
	}
}

func TestMessageMetadataWithHasAttachmentsSetsAndClearsTheFlag(t *testing.T) {
	t.Parallel()
	for _, want := range []bool{true, false} {
		metadata := syntheticMetadata(t).WithHasAttachments(shared.Some(want))
		if got, ok := metadata.HasAttachments().Get(); !ok || got != want {
			t.Errorf("WithHasAttachments(Some(%v)) = (%v, %v)", want, got, ok)
		}
	}
	cleared := syntheticMetadata(t).WithHasAttachments(shared.Some(true)).WithHasAttachments(shared.None[bool]())
	if cleared.HasAttachments().IsSome() {
		t.Error("WithHasAttachments(None) did not make the flag unknown")
	}
}

func TestHasAttachmentsPatchKeepsSetsAndClearsTheFlag(t *testing.T) {
	t.Parallel()

	unchanged := syntheticMetadata(t).WithHasAttachments(shared.Some(true))
	unchanged.ApplyPatch(mail.MessageMetadataPatch{})
	if got, ok := unchanged.HasAttachments().Get(); !ok || !got {
		t.Error("an unset patch field changed the flag")
	}

	replaced := syntheticMetadata(t).WithHasAttachments(shared.Some(true))
	var replace mail.MessageMetadataPatch
	replace.SetHasAttachments(shared.Some(false))
	replaced.ApplyPatch(replace)
	if got, ok := replaced.HasAttachments().Get(); !ok || got {
		t.Error("SetHasAttachments(Some(false)) did not replace the flag")
	}

	cleared := syntheticMetadata(t).WithHasAttachments(shared.Some(true))
	var clear mail.MessageMetadataPatch
	clear.SetHasAttachments(shared.None[bool]())
	cleared.ApplyPatch(clear)
	if cleared.HasAttachments().IsSome() {
		t.Error("SetHasAttachments(None) did not make the flag unknown")
	}
}

func TestCompletePatchHasAttachmentsFollowsThePatch(t *testing.T) {
	t.Parallel()
	folder := folderReference(t, "account-1", "folder-1")
	cases := []struct {
		name string
		set  func(*mail.MessageMetadataPatch)
		want shared.Option[bool]
	}{
		{"unset stays unknown", func(*mail.MessageMetadataPatch) {}, shared.None[bool]()},
		{"true", func(p *mail.MessageMetadataPatch) { p.SetHasAttachments(shared.Some(true)) }, shared.Some(true)},
		{"false", func(p *mail.MessageMetadataPatch) { p.SetHasAttachments(shared.Some(false)) }, shared.Some(false)},
		{"cleared", func(p *mail.MessageMetadataPatch) { p.SetHasAttachments(shared.None[bool]()) }, shared.None[bool]()},
	}
	for _, tc := range cases {
		patch := completePatch()
		tc.set(&patch)
		message, ok := patch.CompleteMessage(folder, messageID(t, "message-1"))
		if !ok {
			t.Fatalf("%s: complete patch did not create a message", tc.name)
		}
		if message.Metadata().HasAttachments() != tc.want {
			t.Errorf("%s: flag = %v, want %v", tc.name, message.Metadata().HasAttachments(), tc.want)
		}
	}
}
