package provider_test

import (
	"strings"
	"testing"

	domainmail "einfach-mail/internal/domain/mail"
)

func replyFiles(t *testing.T) []domainmail.OutgoingAttachment {
	t.Helper()
	att, err := domainmail.NewOutgoingAttachment("notes.txt", "text/plain", []byte("synthetic file bytes"))
	if err != nil {
		t.Fatal(err)
	}
	return []domainmail.OutgoingAttachment{att}
}

func (f *replyAllFixture) lastMIME() string {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.mime
}

func (f *replyAllFixture) requestCount() int {
	f.mu.Lock()
	defer f.mu.Unlock()
	return len(f.actions)
}

func assertMIMEHoldsFile(t *testing.T, mime string) {
	t.Helper()
	if !strings.Contains(mime, "multipart/mixed") || !strings.Contains(mime, "filename=notes.txt") {
		t.Fatalf("MIME lacks the attached file:\n%s", mime)
	}
}

func TestMailSend_ReplyPathsCarryTheUsersFilesInMIME(t *testing.T) {
	t.Parallel()
	source := replyAllSource("bob@example.test", "", []string{"alice@example.test"}, nil, false)

	t.Run("reply", func(t *testing.T) {
		t.Parallel()
		f := newReplyAllFixture(t, source)
		draft, err := domainmail.NewReplyDraft(f.source, "Thanks").WithAttachments(replyFiles(t))
		if err != nil {
			t.Fatal(err)
		}
		if err := f.prov.ReplyToMessage(t.Context(), f.accountID, draft); err != nil {
			t.Fatalf("ReplyToMessage: %v", err)
		}
		assertMIMEHoldsFile(t, f.lastMIME())
	})

	t.Run("reply all", func(t *testing.T) {
		t.Parallel()
		f := newReplyAllFixture(t, source)
		recipients, err := domainmail.NewReplyAllRecipients(parseRecipients(t, "bob@example.test"), nil)
		if err != nil {
			t.Fatal(err)
		}
		draft, err := domainmail.NewReplyAllDraft(f.source, recipients, domainmail.NewPlainTextBody("Thanks")).WithAttachments(replyFiles(t))
		if err != nil {
			t.Fatal(err)
		}
		draftID, err := f.prov.CreateReplyAllDraft(t.Context(), f.accountID, draft)
		if err != nil {
			t.Fatalf("CreateReplyAllDraft: %v", err)
		}
		assertMIMEHoldsFile(t, f.lastMIME())
		before := f.requestCount()
		if err := f.prov.AttachFilesToDraft(t.Context(), f.accountID, draftID, replyFiles(t)); err != nil {
			t.Fatalf("AttachFilesToDraft: %v", err)
		}
		if f.requestCount() != before {
			t.Fatalf("AttachFilesToDraft sent a request, the MIME already holds the files")
		}
	})

	t.Run("forward", func(t *testing.T) {
		t.Parallel()
		f := newReplyAllFixture(t, source)
		recipients, err := domainmail.NewRecipients(parseRecipients(t, "carol@example.test"))
		if err != nil {
			t.Fatal(err)
		}
		forward, err := domainmail.NewForwardDraft(f.source, recipients, domainmail.NewPlainTextBody("FYI")).WithAttachments(replyFiles(t))
		if err != nil {
			t.Fatal(err)
		}
		composed := forward.Compose(domainmail.NewForwardSourceText(domainmail.ForwardHeaders{}, domainmail.NewPlainTextBody("original")))
		if _, err := f.prov.CreateForwardDraft(t.Context(), f.accountID, composed); err != nil {
			t.Fatalf("CreateForwardDraft: %v", err)
		}
		assertMIMEHoldsFile(t, f.lastMIME())
	})
}
