package mail

import (
	"context"
	"fmt"

	domainmail "einfach-mail/internal/domain/mail"
	domainshared "einfach-mail/internal/domain/shared"
)

// SelectedLocalFile is a file the user chose to attach. Every fmt verb prints
// it redacted, so file paths and names never reach logs.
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

// AttachmentFiles is the Mail UI's native file access. Its writes are atomic,
// with mode 0o600.
type AttachmentFiles interface {
	PickAttachments(ctx context.Context) ([]SelectedLocalFile, error)
	// InspectAttachment looks at a file picked in an earlier session, without
	// reading its content. It fails unless the path is a regular file now.
	InspectAttachment(ctx context.Context, path string) (SelectedLocalFile, error)
	ReadAttachment(ctx context.Context, path string, maxBytes int64) (domainmail.OutgoingAttachment, error)
	ChooseSavePath(ctx context.Context, suggestedName string) (string, bool, error)
	WriteAttachmentFile(ctx context.Context, destPath string, data []byte) error
	ShowInFolder(path string)
	OpenSavedFile(path string) error
}
