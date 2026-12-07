package mail_test

import (
	"errors"
	"slices"
	"testing"

	"einfach-mail/internal/domain/mail"
	"einfach-mail/internal/domain/shared"
)

func addresses(list []mail.Recipient) []string {
	out := make([]string, 0, len(list))
	for _, r := range list {
		out = append(out, r.Value())
	}
	return out
}

func parseAll(t *testing.T, values ...string) []mail.Recipient {
	t.Helper()
	out := make([]mail.Recipient, 0, len(values))
	for _, v := range values {
		out = append(out, recipient(t, v))
	}
	return out
}

func replyAllTo(t *testing.T, address string) mail.ReplyAllRecipients {
	t.Helper()
	value, err := mail.NewReplyAllRecipients(parseAll(t, address), nil)
	if err != nil {
		t.Fatal(err)
	}
	return value
}

func TestReplyAllExpansion(t *testing.T) {
	t.Parallel()
	self := "ada@example.test"
	tests := []struct {
		name    string
		replyTo []string
		from    string
		to, cc  []string
		wantTo  []string
		wantCc  []string
		wantErr error
	}{
		{
			name:   "From answers, then original To, then Cc, without self",
			from:   "bob@example.test",
			to:     []string{"ada@example.test", "carol@example.test"},
			cc:     []string{"dave@example.test"},
			wantTo: []string{"bob@example.test", "carol@example.test"},
			wantCc: []string{"dave@example.test"},
		},
		{
			name:    "Reply-To replaces From",
			replyTo: []string{"lists@example.test"},
			from:    "bob@example.test",
			to:      []string{"carol@example.test"},
			wantTo:  []string{"lists@example.test", "carol@example.test"},
		},
		{
			name:   "a message the account sent goes to its original recipients",
			from:   "ADA@example.test",
			to:     []string{"bob@example.test"},
			cc:     []string{"carol@example.test"},
			wantTo: []string{"bob@example.test"},
			wantCc: []string{"carol@example.test"},
		},
		{
			name:    "self is excluded case-insensitively everywhere",
			replyTo: []string{"Ada@Example.Test"},
			from:    "bob@example.test",
			to:      []string{"ADA@example.test", "carol@example.test"},
			cc:      []string{"Ada@example.test"},
			wantTo:  []string{"carol@example.test"},
		},
		{
			name:   "duplicates collapse across To and Cc and To wins",
			from:   "bob@example.test",
			to:     []string{"BOB@example.test", "carol@example.test", "carol@example.test"},
			cc:     []string{"Carol@example.test", "dave@example.test", "dave@example.test"},
			wantTo: []string{"bob@example.test", "carol@example.test"},
			wantCc: []string{"dave@example.test"},
		},
		{
			name:    "nobody but self is an error, not an empty send",
			from:    "ada@example.test",
			to:      []string{"ada@example.test"},
			wantErr: mail.ErrNoReplyAllRecipients,
		},
		{
			name:   "only Cc recipients remain",
			from:   "ada@example.test",
			cc:     []string{"carol@example.test"},
			wantCc: []string{"carol@example.test"},
		},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			from := shared.None[mail.Recipient]()
			if tc.from != "" {
				from = shared.Some(recipient(t, tc.from))
			}
			addressing := mail.NewReplyAddressing(parseAll(t, tc.replyTo...), from, parseAll(t, tc.to...), parseAll(t, tc.cc...))
			got, err := addressing.ReplyAll(recipient(t, self))
			if !errors.Is(err, tc.wantErr) {
				t.Fatalf("ReplyAll error = %v, want %v", err, tc.wantErr)
			}
			if tc.wantErr != nil {
				return
			}
			if !slices.Equal(addresses(got.To()), tc.wantTo) || !slices.Equal(addresses(got.Cc()), tc.wantCc) {
				t.Errorf("To=%q Cc=%q, want To=%q Cc=%q", addresses(got.To()), addresses(got.Cc()), tc.wantTo, tc.wantCc)
			}
		})
	}
}

func TestReplyAllRecipientsMustNotBeEmpty(t *testing.T) {
	t.Parallel()
	if _, err := mail.NewReplyAllRecipients(nil, nil); !errors.Is(err, mail.ErrNoReplyAllRecipients) {
		t.Fatalf("empty reply-all recipients error = %v", err)
	}
	got, err := mail.NewReplyAllRecipients(parseAll(t, "a@example.test"), parseAll(t, "A@example.test", "b@example.test"))
	if err != nil {
		t.Fatal(err)
	}
	if !slices.Equal(addresses(got.To()), []string{"a@example.test"}) || !slices.Equal(addresses(got.Cc()), []string{"b@example.test"}) {
		t.Errorf("To=%q Cc=%q", addresses(got.To()), addresses(got.Cc()))
	}
	redactedCopy := got.To()
	redactedCopy[0] = recipient(t, "changed@example.test")
	if addresses(got.To())[0] != "a@example.test" {
		t.Error("To shares storage with callers")
	}
}

func TestReplyAllDraftCarriesItsRecipients(t *testing.T) {
	t.Parallel()
	recips, err := mail.NewReplyAllRecipients(parseAll(t, "a@example.test"), nil)
	if err != nil {
		t.Fatal(err)
	}
	draft := mail.NewReplyAllDraft(replySource(t, "acct", "inbox", "m1"), recips, mail.NewPlainTextBody("hi"))
	if !slices.Equal(addresses(draft.Recipients().To()), []string{"a@example.test"}) {
		t.Errorf("draft recipients = %q", addresses(draft.Recipients().To()))
	}
}

func TestReplyAllExcludesTheAccountsAliases(t *testing.T) {
	t.Parallel()
	addressing := mail.NewReplyAddressing(
		nil,
		shared.Some(recipient(t, "bob@example.test")),
		parseAll(t, "billing@example.test", "carol@example.test"),
		parseAll(t, "SUPPORT@example.test", "dave@example.test"),
	)
	got, err := addressing.ReplyAll(recipient(t, "ada@example.test"), parseAll(t, "Billing@example.test", "support@example.test")...)
	if err != nil {
		t.Fatal(err)
	}
	if !slices.Equal(addresses(got.To()), []string{"bob@example.test", "carol@example.test"}) ||
		!slices.Equal(addresses(got.Cc()), []string{"dave@example.test"}) {
		t.Errorf("To=%q Cc=%q", addresses(got.To()), addresses(got.Cc()))
	}
}

func TestReplyAllToOnlyOwnAliasesIsAnError(t *testing.T) {
	t.Parallel()
	addressing := mail.NewReplyAddressing(nil, shared.Some(recipient(t, "billing@example.test")), parseAll(t, "ada@example.test"), nil)
	if _, err := addressing.ReplyAll(recipient(t, "ada@example.test"), recipient(t, "billing@example.test")); !errors.Is(err, mail.ErrNoReplyAllRecipients) {
		t.Fatalf("error = %v, want ErrNoReplyAllRecipients", err)
	}
}
