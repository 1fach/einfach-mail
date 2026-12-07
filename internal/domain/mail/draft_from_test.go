package mail_test

import (
	"testing"

	"einfach-mail/internal/domain/mail"
	"einfach-mail/internal/domain/shared"
	"einfach-mail/internal/domain/shared/redacttest"
)

func TestDraftsHaveNoFromUntilChosen(t *testing.T) {
	t.Parallel()
	source := replySource(t, "acct", "inbox", "m1")
	subject, err := mail.ParseSubject("Hello")
	if err != nil {
		t.Fatal(err)
	}
	replyAll, err := mail.NewReplyAllRecipients(parseAll(t, "bob@example.test"), nil)
	if err != nil {
		t.Fatal(err)
	}
	sender := recipient(t, "billing@example.test")

	tests := []struct {
		name          string
		unset, chosen shared.Option[mail.Recipient]
	}{
		{
			name:   "new message",
			unset:  mail.NewDraft(recipient(t, "bob@example.test"), subject, "body").From(),
			chosen: mail.NewDraft(recipient(t, "bob@example.test"), subject, "body").WithFrom(sender).From(),
		},
		{
			name:   "reply",
			unset:  mail.NewReplyDraft(source, "body").From(),
			chosen: mail.NewReplyDraft(source, "body").WithFrom(sender).From(),
		},
		{
			name:   "reply all",
			unset:  mail.NewReplyAllDraft(source, replyAll, mail.NewPlainTextBody("body")).From(),
			chosen: mail.NewReplyAllDraft(source, replyAll, mail.NewPlainTextBody("body")).WithFrom(sender).From(),
		},
		{
			name:   "forward",
			unset:  mail.NewForwardDraft(source, recipients(t, "bob@example.test"), mail.NewPlainTextBody("note")).From(),
			chosen: mail.NewForwardDraft(source, recipients(t, "bob@example.test"), mail.NewPlainTextBody("note")).WithFrom(sender).From(),
		},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			if tc.unset.IsSome() {
				t.Error("a new draft already has a From")
			}
			if got, ok := tc.chosen.Get(); !ok || got.Value() != "billing@example.test" {
				t.Errorf("From() = %v, want the chosen sender", tc.chosen)
			}
		})
	}
}

func TestWithFromLeavesTheOriginalDraftUnchanged(t *testing.T) {
	t.Parallel()
	draft := mail.NewReplyDraft(replySource(t, "acct", "inbox", "m1"), "body")
	_ = draft.WithFrom(recipient(t, "billing@example.test"))
	if draft.From().IsSome() {
		t.Error("WithFrom mutated its receiver")
	}
}

func TestForwardSubmissionCarriesTheChosenFrom(t *testing.T) {
	t.Parallel()
	draft := mail.NewForwardDraft(replySource(t, "acct", "inbox", "m1"), recipients(t, "bob@example.test"), mail.NewPlainTextBody("note"))
	source := mail.NewForwardSourceText(mail.ForwardHeaders{}, mail.NewPlainTextBody("original"))
	if draft.Compose(source).From().IsSome() {
		t.Error("an unset From appeared on the submission")
	}
	got, ok := draft.WithFrom(recipient(t, "billing@example.test")).Compose(source).From().Get()
	if !ok || got.Value() != "billing@example.test" {
		t.Errorf("submission From() = %v", got)
	}
}

func TestDraftFormattingRedactsTheChosenFrom(t *testing.T) {
	t.Parallel()
	sender := recipient(t, "from-marker@example.test")
	source := replySource(t, "acct", "inbox", "m1")
	subject, err := mail.ParseSubject("Hello")
	if err != nil {
		t.Fatal(err)
	}
	replyAll, err := mail.NewReplyAllRecipients(parseAll(t, "bob@example.test"), nil)
	if err != nil {
		t.Fatal(err)
	}
	forward := mail.NewForwardDraft(source, recipients(t, "bob@example.test"), mail.NewPlainTextBody("note")).WithFrom(sender)
	for _, value := range []any{
		mail.NewDraft(recipient(t, "bob@example.test"), subject, "body").WithFrom(sender),
		mail.NewReplyDraft(source, "body").WithFrom(sender),
		mail.NewReplyAllDraft(source, replyAll, mail.NewPlainTextBody("body")).WithFrom(sender),
		forward,
		forward.Compose(mail.NewForwardSourceText(mail.ForwardHeaders{}, mail.NewPlainTextBody("original"))),
	} {
		redacttest.AssertHides(t, value, "from-marker")
	}
}
