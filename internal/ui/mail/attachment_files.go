package mail

import (
	"context"
	"fmt"

	domainmail "einfach-mail/internal/domain/mail"
	domainshared "einfach-mail/internal/domain/shared"
)

// SelectedLocalFile is a local file chosen by the user for attaching to an outgoing message.
// Every fmt verb prints a redacted placeholder so file paths and names never reach logs.
type SelectedLocalFile struct {
	Path        string
	Name        string
	ContentType string
	Size        int64
}

func (SelectedLocalFile) String() string   { return "SelectedLocalFile(" + domainshared.Redacted + ")" }
func (SelectedLocalFile) GoString() string { return "SelectedLocalFile(" + domainshared.Redacted + ")" }
func (SelectedLocalFile) Format(state fmt.State, _ rune) {
	domainshared.WriteFormatted(state, "SelectedLocalFile("+domainshared.Redacted+")")
}

// AttachmentFiles bridges the Mail UI to native OS file pickers, safe local file
// reads, atomic 0o600 writes, and file-manager/open-path actions.
type AttachmentFiles interface {
	PickAttachments(ctx context.Context) ([]SelectedLocalFile, error)
	ReadAttachment(ctx context.Context, path string, maxBytes int64) (domainmail.OutgoingAttachment, error)
	ChooseSavePath(ctx context.Context, suggestedName string) (string, bool, error)
	WriteAttachmentFile(ctx context.Context, destPath string, data []byte) error
	ShowInFolder(path string)
	OpenSavedFile(path string) error
}
