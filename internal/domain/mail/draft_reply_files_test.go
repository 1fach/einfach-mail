package mail_test

import (
	"errors"
	"testing"

	"einfach-mail/internal/domain/mail"
	"einfach-mail/internal/domain/shared"
)

func TestReplyKindsCarryAndCopyTheirFiles(t *testing.T) {
	t.Parallel()
	accountID, _ := shared.NewAccountID("acc")
	folderID, _ := shared.NewFolderID("inbox")
	messageID, _ := shared.NewMessageID("msg")
	source := mail.NewReplySource(mail.NewFolderReference(accountID, folderID), messageID)
	recipient, _ := mail.ParseRecipient("a@example.test")
	replyAll, _ := mail.NewReplyAllRecipients([]mail.Recipient{recipient}, nil)
	forwardTo, _ := mail.NewRecipients([]mail.Recipient{recipient})
	file, err := mail.NewOutgoingAttachment("a.txt", "text/plain", []byte("synthetic"))
	if err != nil {
		t.Fatal(err)
	}
	files := []mail.OutgoingAttachment{file}

	reply, err := mail.NewReplyDraft(source, "hi").WithAttachments(files)
	if err != nil {
		t.Fatal(err)
	}
	all, err := mail.NewReplyAllDraft(source, replyAll, mail.NewPlainTextBody("hi")).WithAttachments(files)
	if err != nil {
		t.Fatal(err)
	}
	forward, err := mail.NewForwardDraft(source, forwardTo, mail.NewPlainTextBody("hi")).WithAttachments(files)
	if err != nil {
		t.Fatal(err)
	}
	composed := forward.Compose(mail.NewForwardSourceText(mail.ForwardHeaders{}, mail.NewPlainTextBody("original")))

	for name, got := range map[string][]mail.OutgoingAttachment{
		"reply":     reply.Attachments(),
		"reply all": all.Attachments(),
		"forward":   forward.Attachments(),
		"composed":  composed.Attachments(),
	} {
		if len(got) != 1 || got[0].Name() != "a.txt" {
			t.Errorf("%s files = %v, want the one picked file", name, got)
		}
	}
	// A change to the caller's list or to a returned list does not reach the draft.
	files[0] = mail.OutgoingAttachment{}
	reply.Attachments()[0] = mail.OutgoingAttachment{}
	if reply.Attachments()[0].Name() != "a.txt" {
		t.Error("the draft shares its list with a caller")
	}
	// Edits that keep the draft keep its files.
	if got := reply.WithOutgoingBody(mail.NewPlainOutgoingBody("edited")).Attachments(); len(got) != 1 {
		t.Errorf("files after a body edit = %v", got)
	}
	if got := mail.NewReplyDraft(source, "hi").Attachments(); len(got) != 0 {
		t.Errorf("a plain reply has files %v", got)
	}
}

func TestReplyKindsRefuseFilesOverTheLimits(t *testing.T) {
	t.Parallel()
	accountID, _ := shared.NewAccountID("acc")
	folderID, _ := shared.NewFolderID("inbox")
	messageID, _ := shared.NewMessageID("msg")
	source := mail.NewReplySource(mail.NewFolderReference(accountID, folderID), messageID)
	file, err := mail.NewOutgoingAttachment("a.txt", "text/plain", []byte("x"))
	if err != nil {
		t.Fatal(err)
	}
	many := make([]mail.OutgoingAttachment, mail.MaxOutgoingAttachments+1)
	for i := range many {
		many[i] = file
	}
	if _, err := mail.NewReplyDraft(source, "hi").WithAttachments(many); !errors.Is(err, mail.ErrTooManyAttachments) {
		t.Fatalf("err = %v, want ErrTooManyAttachments", err)
	}
}
