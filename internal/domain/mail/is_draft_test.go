package mail_test

import (
	"strings"
	"testing"

	"einfach-mail/internal/domain/mail"
	"einfach-mail/internal/domain/shared"
)

func TestMessageMetadataStartsWithUnknownDraftFlag(t *testing.T) {
	t.Parallel()
	if syntheticMetadata(t).IsDraft().IsSome() {
		t.Error("new metadata reports a known draft flag, want unknown")
	}
}

func TestMessageMetadataWithIsDraftSetsAndClearsTheFlag(t *testing.T) {
	t.Parallel()
	for _, want := range []bool{true, false} {
		metadata := syntheticMetadata(t).WithIsDraft(shared.Some(want))
		if got, ok := metadata.IsDraft().Get(); !ok || got != want {
			t.Errorf("WithIsDraft(Some(%v)) = (%v, %v)", want, got, ok)
		}
	}
	cleared := syntheticMetadata(t).WithIsDraft(shared.Some(true)).WithIsDraft(shared.None[bool]())
	if cleared.IsDraft().IsSome() {
		t.Error("WithIsDraft(None) did not make the flag unknown")
	}
}

func TestIsDraftPatchKeepsSetsAndClearsTheFlag(t *testing.T) {
	t.Parallel()

	unchanged := syntheticMetadata(t).WithIsDraft(shared.Some(true))
	unchanged.ApplyPatch(mail.MessageMetadataPatch{})
	if got, ok := unchanged.IsDraft().Get(); !ok || !got {
		t.Error("an unset patch field changed the flag")
	}

	replaced := syntheticMetadata(t).WithIsDraft(shared.Some(true))
	var replace mail.MessageMetadataPatch
	replace.SetIsDraft(shared.Some(false))
	replaced.ApplyPatch(replace)
	if got, ok := replaced.IsDraft().Get(); !ok || got {
		t.Error("SetIsDraft(Some(false)) did not replace the flag")
	}

	cleared := syntheticMetadata(t).WithIsDraft(shared.Some(true))
	var clear mail.MessageMetadataPatch
	clear.SetIsDraft(shared.None[bool]())
	cleared.ApplyPatch(clear)
	if cleared.IsDraft().IsSome() {
		t.Error("SetIsDraft(None) did not make the flag unknown")
	}
}

func TestCompletePatchIsDraftFollowsThePatch(t *testing.T) {
	t.Parallel()
	folder := folderReference(t, "account-1", "folder-1")
	cases := []struct {
		name string
		set  func(*mail.MessageMetadataPatch)
		want shared.Option[bool]
	}{
		{"unset stays unknown", func(*mail.MessageMetadataPatch) {}, shared.None[bool]()},
		{"true", func(p *mail.MessageMetadataPatch) { p.SetIsDraft(shared.Some(true)) }, shared.Some(true)},
		{"false", func(p *mail.MessageMetadataPatch) { p.SetIsDraft(shared.Some(false)) }, shared.Some(false)},
		{"cleared", func(p *mail.MessageMetadataPatch) { p.SetIsDraft(shared.None[bool]()) }, shared.None[bool]()},
	}
	for _, tc := range cases {
		patch := completePatch()
		tc.set(&patch)
		message, ok := patch.CompleteMessage(folder, messageID(t, "message-1"))
		if !ok {
			t.Fatalf("%s: complete patch did not create a message", tc.name)
		}
		if message.Metadata().IsDraft() != tc.want {
			t.Errorf("%s: flag = %v, want %v", tc.name, message.Metadata().IsDraft(), tc.want)
		}
	}
}

func TestIsDraftAppearsInTheMetadataAndPatchText(t *testing.T) {
	t.Parallel()
	metadata := syntheticMetadata(t).WithIsDraft(shared.Some(true))
	var patch mail.MessageMetadataPatch
	patch.SetIsDraft(shared.Some(true))
	for name, text := range map[string]string{"metadata": metadata.String(), "patch": patch.String()} {
		if !strings.Contains(text, "is_draft:") {
			t.Errorf("%s text %q omits is_draft", name, text)
		}
	}
}
