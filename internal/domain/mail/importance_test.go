package mail_test

import (
	"testing"

	"einfach-mail/internal/domain/mail"
	"einfach-mail/internal/domain/shared"
)

func TestParseImportanceAcceptsOnlyTheThreeLevelsInAnyCase(t *testing.T) {
	t.Parallel()
	cases := []struct {
		raw  string
		want mail.Importance
		ok   bool
	}{
		{"low", mail.ImportanceLow, true},
		{"normal", mail.ImportanceNormal, true},
		{"high", mail.ImportanceHigh, true},
		{"Low", mail.ImportanceLow, true},
		{"Normal", mail.ImportanceNormal, true},
		{"High", mail.ImportanceHigh, true},
		{"HIGH", mail.ImportanceHigh, true},
		{"hIgH", mail.ImportanceHigh, true},
		{" high ", 0, false},
		{"", 0, false},
		{"urgent", 0, false},
		{"highest", 0, false},
		{"hi gh", 0, false},
		{"1", 0, false},
		{"true", 0, false},
	}
	for _, tc := range cases {
		got, ok := mail.ParseImportance(tc.raw)
		if ok != tc.ok || (ok && got != tc.want) {
			t.Errorf("ParseImportance(%q) = (%v, %v), want (%v, %v)", tc.raw, got, ok, tc.want, tc.ok)
		}
	}
}

func TestImportanceZeroValueIsNotALevel(t *testing.T) {
	t.Parallel()
	var zero mail.Importance
	for _, level := range []mail.Importance{mail.ImportanceLow, mail.ImportanceNormal, mail.ImportanceHigh} {
		if zero == level {
			t.Fatalf("the zero Importance equals %v, want it to be none of the levels", level)
		}
	}
}

func TestMessageMetadataStartsWithUnknownImportance(t *testing.T) {
	t.Parallel()
	if syntheticMetadata(t).Importance().IsSome() {
		t.Error("new metadata reports a known importance, want unknown")
	}
}

func TestMessageMetadataWithImportanceSetsAndClearsTheLevel(t *testing.T) {
	t.Parallel()
	for _, want := range []mail.Importance{mail.ImportanceLow, mail.ImportanceNormal, mail.ImportanceHigh} {
		metadata := syntheticMetadata(t).WithImportance(shared.Some(want))
		if got, ok := metadata.Importance().Get(); !ok || got != want {
			t.Errorf("WithImportance(Some(%v)) = (%v, %v)", want, got, ok)
		}
	}
	cleared := syntheticMetadata(t).WithImportance(shared.Some(mail.ImportanceHigh)).WithImportance(shared.None[mail.Importance]())
	if cleared.Importance().IsSome() {
		t.Error("WithImportance(None) did not make the level unknown")
	}
}

func TestImportancePatchKeepsSetsAndClearsTheLevel(t *testing.T) {
	t.Parallel()

	unchanged := syntheticMetadata(t).WithImportance(shared.Some(mail.ImportanceHigh))
	unchanged.ApplyPatch(mail.MessageMetadataPatch{})
	if got, ok := unchanged.Importance().Get(); !ok || got != mail.ImportanceHigh {
		t.Error("an unset patch field changed the importance")
	}

	replaced := syntheticMetadata(t).WithImportance(shared.Some(mail.ImportanceHigh))
	var replace mail.MessageMetadataPatch
	replace.SetImportance(shared.Some(mail.ImportanceLow))
	replaced.ApplyPatch(replace)
	if got, ok := replaced.Importance().Get(); !ok || got != mail.ImportanceLow {
		t.Error("SetImportance(Some(Low)) did not replace the level")
	}

	cleared := syntheticMetadata(t).WithImportance(shared.Some(mail.ImportanceHigh))
	var clear mail.MessageMetadataPatch
	clear.SetImportance(shared.None[mail.Importance]())
	cleared.ApplyPatch(clear)
	if cleared.Importance().IsSome() {
		t.Error("SetImportance(None) did not make the level unknown")
	}
}

func TestCompletePatchImportanceFollowsThePatch(t *testing.T) {
	t.Parallel()
	folder := folderReference(t, "account-1", "folder-1")
	cases := []struct {
		name string
		set  func(*mail.MessageMetadataPatch)
		want shared.Option[mail.Importance]
	}{
		{"unset stays unknown", func(*mail.MessageMetadataPatch) {}, shared.None[mail.Importance]()},
		{"high", func(p *mail.MessageMetadataPatch) { p.SetImportance(shared.Some(mail.ImportanceHigh)) }, shared.Some(mail.ImportanceHigh)},
		{"normal", func(p *mail.MessageMetadataPatch) { p.SetImportance(shared.Some(mail.ImportanceNormal)) }, shared.Some(mail.ImportanceNormal)},
		{"cleared", func(p *mail.MessageMetadataPatch) { p.SetImportance(shared.None[mail.Importance]()) }, shared.None[mail.Importance]()},
	}
	for _, tc := range cases {
		patch := completePatch()
		tc.set(&patch)
		message, ok := patch.CompleteMessage(folder, messageID(t, "message-1"))
		if !ok {
			t.Fatalf("%s: complete patch did not create a message", tc.name)
		}
		if message.Metadata().Importance() != tc.want {
			t.Errorf("%s: importance = %v, want %v", tc.name, message.Metadata().Importance(), tc.want)
		}
	}
}
