package mail_test

import (
	"testing"

	"einfach-mail/internal/domain/mail"
	"einfach-mail/internal/domain/shared"
)

func accountID(t *testing.T, value string) shared.AccountID {
	t.Helper()
	id, err := shared.NewAccountID(value)
	if err != nil {
		t.Fatalf("synthetic account ID %q: %v", value, err)
	}
	return id
}

func folderID(t *testing.T, value string) shared.FolderID {
	t.Helper()
	id, err := shared.NewFolderID(value)
	if err != nil {
		t.Fatalf("synthetic folder ID %q: %v", value, err)
	}
	return id
}

func messageID(t *testing.T, value string) shared.MessageID {
	t.Helper()
	id, err := shared.NewMessageID(value)
	if err != nil {
		t.Fatalf("synthetic message ID %q: %v", value, err)
	}
	return id
}

func folderReference(t *testing.T, account, folder string) mail.FolderReference {
	t.Helper()
	return mail.NewFolderReference(accountID(t, account), folderID(t, folder))
}

func mailbox(t *testing.T, address string) mail.Mailbox {
	t.Helper()
	box, err := mail.NewMailbox(address, shared.None[string]())
	if err != nil {
		t.Fatalf("synthetic mailbox %q: %v", address, err)
	}
	return box
}

func preview(t *testing.T, text string) mail.Preview {
	t.Helper()
	value, ok := mail.PreviewFromUntrusted(text)
	if !ok {
		t.Fatalf("synthetic preview %q has no printable text", text)
	}
	return value
}

func recipient(t *testing.T, address string) mail.Recipient {
	t.Helper()
	value, err := mail.ParseRecipient(address)
	if err != nil {
		t.Fatalf("synthetic recipient %q: %v", address, err)
	}
	return value
}

func recipients(t *testing.T, addresses ...string) mail.Recipients {
	t.Helper()
	list := make([]mail.Recipient, 0, len(addresses))
	for _, address := range addresses {
		list = append(list, recipient(t, address))
	}
	value, err := mail.NewRecipients(list)
	if err != nil {
		t.Fatalf("synthetic recipients: %v", err)
	}
	return value
}

func replySource(t *testing.T, account, folder, message string) mail.ReplySource {
	t.Helper()
	return mail.NewReplySource(folderReference(t, account, folder), messageID(t, message))
}
