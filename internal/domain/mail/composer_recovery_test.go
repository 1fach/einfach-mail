package mail_test

import (
	"errors"
	"strings"
	"testing"

	"einfach-mail/internal/domain/mail"
	"einfach-mail/internal/domain/shared"
	"einfach-mail/internal/domain/shared/redacttest"
)

func recoveryInput() mail.ComposerRecoveryInput {
	return mail.ComposerRecoveryInput{
		Kind:    mail.RecoveryNewMessage,
		To:      "ada@example.test",
		Subject: "Synthetic subject",
		Body:    `{"paragraphs":[]}`,
		Files:   []string{"/tmp/synthetic/report.txt"},
	}
}

func TestComposerRecoveryKeepsWhatWasTyped(t *testing.T) {
	t.Parallel()

	input := recoveryInput()
	input.Cc, input.Bcc, input.From, input.PlainOnly = "bo@example.test;", "not an address", "alias@example.test", true
	recovery, err := mail.NewComposerRecovery(input)
	if err != nil {
		t.Fatalf("NewComposerRecovery failed: %v", err)
	}
	got := recovery.Input()
	if got.To != input.To || got.Cc != input.Cc || got.Bcc != input.Bcc || got.Subject != input.Subject ||
		got.Body != input.Body || got.From != input.From || !got.PlainOnly || len(got.Files) != 1 || got.Files[0] != input.Files[0] {
		t.Fatalf("Input() = %+v, want what was given", got)
	}
}

func TestComposerRecoveryOwnsItsFileList(t *testing.T) {
	t.Parallel()

	input := recoveryInput()
	recovery, err := mail.NewComposerRecovery(input)
	if err != nil {
		t.Fatalf("NewComposerRecovery failed: %v", err)
	}
	input.Files[0] = "/tmp/changed"
	recovery.Input().Files[0] = "/tmp/changed-too"
	if got := recovery.Input().Files[0]; got != "/tmp/synthetic/report.txt" {
		t.Fatalf("file path = %q, want it unchanged by the caller's slice", got)
	}
}

func TestComposerRecoveryPairsAnAnswerWithItsSource(t *testing.T) {
	t.Parallel()

	source := replySource(t, "account", "inbox", "message")
	for _, kind := range []mail.RecoveryKind{mail.RecoveryReply, mail.RecoveryReplyAll, mail.RecoveryForward} {
		input := recoveryInput()
		input.Kind = kind
		if _, err := mail.NewComposerRecovery(input); !errors.Is(err, mail.ErrComposerRecoveryInvalid) {
			t.Errorf("kind %d without a source: error = %v, want ErrComposerRecoveryInvalid", kind, err)
		}
		input.Source = shared.Some(source)
		if _, err := mail.NewComposerRecovery(input); err != nil {
			t.Errorf("kind %d with a source: %v", kind, err)
		}
	}
	input := recoveryInput()
	input.Source = shared.Some(source)
	if _, err := mail.NewComposerRecovery(input); !errors.Is(err, mail.ErrComposerRecoveryInvalid) {
		t.Errorf("new message with a source: error = %v, want ErrComposerRecoveryInvalid", err)
	}
	input.Source = shared.None[mail.ReplySource]()
	input.Kind = 0
	if _, err := mail.NewComposerRecovery(input); !errors.Is(err, mail.ErrComposerRecoveryInvalid) {
		t.Errorf("unknown kind: error = %v, want ErrComposerRecoveryInvalid", err)
	}
}

func TestComposerRecoveryRefusesWhatItCannotRestoreSafely(t *testing.T) {
	t.Parallel()

	tooMany := make([]string, mail.MaxRecoveryFiles+1)
	for i := range tooMany {
		tooMany[i] = "/tmp/synthetic/file"
	}
	tests := []struct {
		name   string
		mutate func(*mail.ComposerRecoveryInput)
		want   error
	}{
		{"invalid UTF-8 subject", func(i *mail.ComposerRecoveryInput) { i.Subject = "\xff" }, mail.ErrComposerRecoveryInvalid},
		{"NUL in the body", func(i *mail.ComposerRecoveryInput) { i.Body = "a\x00b" }, mail.ErrComposerRecoveryInvalid},
		{"long recipient list", func(i *mail.ComposerRecoveryInput) {
			i.To = strings.Repeat("a", mail.MaxRecoveryFieldBytes+1)
		}, mail.ErrComposerRecoveryTooLarge},
		{"long body", func(i *mail.ComposerRecoveryInput) {
			i.Body = strings.Repeat("a", mail.MaxRecoveryBodyBytes+1)
		}, mail.ErrComposerRecoveryTooLarge},
		{"relative path", func(i *mail.ComposerRecoveryInput) { i.Files = []string{"report.txt"} }, mail.ErrComposerRecoveryInvalid},
		{"empty path", func(i *mail.ComposerRecoveryInput) { i.Files = []string{""} }, mail.ErrComposerRecoveryInvalid},
		{"NUL in a path", func(i *mail.ComposerRecoveryInput) { i.Files = []string{"/tmp/a\x00b"} }, mail.ErrComposerRecoveryInvalid},
		{"long path", func(i *mail.ComposerRecoveryInput) {
			i.Files = []string{"/" + strings.Repeat("a", mail.MaxRecoveryPathBytes)}
		}, mail.ErrComposerRecoveryTooLarge},
		{"too many files", func(i *mail.ComposerRecoveryInput) { i.Files = tooMany }, mail.ErrComposerRecoveryTooLarge},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			input := recoveryInput()
			tc.mutate(&input)
			if _, err := mail.NewComposerRecovery(input); !errors.Is(err, tc.want) {
				t.Fatalf("error = %v, want %v", err, tc.want)
			}
		})
	}
}

func TestComposerRecoveryHidesItsContentFromFormatting(t *testing.T) {
	t.Parallel()

	input := recoveryInput()
	input.To, input.Subject, input.Body, input.Files = "marker-to@example.test", "marker-subject", "marker-body", []string{"/tmp/marker-path"}
	recovery, err := mail.NewComposerRecovery(input)
	if err != nil {
		t.Fatalf("NewComposerRecovery failed: %v", err)
	}
	redacttest.AssertHides(t, recovery, "marker-to", "marker-subject", "marker-body", "marker-path")
}
