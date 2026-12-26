package mail

import (
	"errors"
	"fmt"
	"path/filepath"
	"strings"
	"unicode/utf8"

	"einfach-mail/internal/domain/shared"
)

const (
	// MaxRecoveryFieldBytes bounds each recipient list and the subject.
	MaxRecoveryFieldBytes = 64 << 10
	// MaxRecoveryBodyBytes bounds the body, which the editor writes as JSON. The
	// JSON of formatted text is a few times the length of its text.
	MaxRecoveryBodyBytes = 8 << 20
	// MaxRecoveryFiles is MaxOutgoingAttachments: more could not be attached.
	MaxRecoveryFiles = MaxOutgoingAttachments
	// MaxRecoveryPathBytes is Linux's PATH_MAX.
	MaxRecoveryPathBytes = 4096
)

var (
	// ErrComposerRecoveryInvalid is a snapshot that is not made of valid text,
	// a valid reply source or absolute file paths.
	ErrComposerRecoveryInvalid = errors.New("the composer recovery snapshot is not valid")
	// ErrComposerRecoveryTooLarge is a snapshot over a bound above.
	ErrComposerRecoveryTooLarge = errors.New("the composer recovery snapshot is too large")
)

// RecoveryKind is what kind of message the snapshot was.
type RecoveryKind uint8

const (
	RecoveryNewMessage RecoveryKind = iota + 1
	RecoveryReply
	RecoveryReplyAll
	RecoveryForward
)

func (k RecoveryKind) valid() bool { return k >= RecoveryNewMessage && k <= RecoveryForward }

// IsAnswer is true for a kind that answers a message, which names its source.
func (k RecoveryKind) IsAnswer() bool { return k >= RecoveryReply && k <= RecoveryForward }

// ComposerRecoveryInput is what a composer holds of a message it has not sent or
// saved. Every field is as the person typed it, so a snapshot can hold what a
// send would refuse.
type ComposerRecoveryInput struct {
	Kind RecoveryKind
	// Source is the message answered. It is set for exactly the kinds that
	// answer one.
	Source shared.Option[ReplySource]
	// SourceSubject is the subject of the message answered, for the line the
	// composer shows under the recipients. It is set only with a Source.
	SourceSubject shared.Option[string]
	To            string
	Cc            string
	Bcc           string
	Subject       string
	// Body is the editor's text with its formatting, written as JSON. The
	// domain keeps it as it is, because only the editor can read it.
	Body string
	// PlainOnly is "Send as plain text" for the message.
	PlainOnly bool
	// From is the address picked in the From row, empty for the account's own.
	From string
	// Files are the paths of the files picked to attach, never their content.
	Files []string
}

// ComposerRecovery is a snapshot of the message being written, kept in the
// account's encrypted cache so a logout, a shutdown or a crash does not lose it.
// It is untrusted when it comes back: its paths may no longer name a file the
// message may attach, and its source may no longer be cached. Every value
// redacts itself in String, GoString and Format.
type ComposerRecovery struct{ input ComposerRecoveryInput }

// NewComposerRecovery checks the bounds and the shape, and takes its own copy of
// the file list. A line break in the subject or an address list is kept: the
// composer's own checks refuse it when the message is sent.
func NewComposerRecovery(input ComposerRecoveryInput) (ComposerRecovery, error) {
	if !input.Kind.valid() {
		return ComposerRecovery{}, fmt.Errorf("%w: unknown kind", ErrComposerRecoveryInvalid)
	}
	if _, answers := input.Source.Get(); answers != input.Kind.IsAnswer() {
		return ComposerRecovery{}, fmt.Errorf("%w: source does not match kind", ErrComposerRecoveryInvalid)
	}
	subject, hasSubject := input.SourceSubject.Get()
	if hasSubject && !input.Source.IsSome() {
		return ComposerRecovery{}, fmt.Errorf("%w: source subject without a source", ErrComposerRecoveryInvalid)
	}
	for _, field := range []string{input.To, input.Cc, input.Bcc, input.Subject, input.From, subject} {
		if err := checkRecoveryText(field, MaxRecoveryFieldBytes); err != nil {
			return ComposerRecovery{}, err
		}
	}
	if err := checkRecoveryText(input.Body, MaxRecoveryBodyBytes); err != nil {
		return ComposerRecovery{}, err
	}
	if len(input.Files) > MaxRecoveryFiles {
		return ComposerRecovery{}, fmt.Errorf("%w: files", ErrComposerRecoveryTooLarge)
	}
	files := make([]string, 0, len(input.Files))
	for _, path := range input.Files {
		if err := checkRecoveryPath(path); err != nil {
			return ComposerRecovery{}, err
		}
		files = append(files, path)
	}
	input.Files = files
	return ComposerRecovery{input: input}, nil
}

func checkRecoveryText(text string, limit int) error {
	switch {
	case len(text) > limit:
		return ErrComposerRecoveryTooLarge
	case !utf8.ValidString(text), strings.ContainsRune(text, 0):
		return fmt.Errorf("%w: text", ErrComposerRecoveryInvalid)
	}
	return nil
}

func checkRecoveryPath(path string) error {
	switch {
	case len(path) > MaxRecoveryPathBytes:
		return fmt.Errorf("%w: path", ErrComposerRecoveryTooLarge)
	case !utf8.ValidString(path), strings.ContainsRune(path, 0), !filepath.IsAbs(path):
		return fmt.Errorf("%w: path", ErrComposerRecoveryInvalid)
	}
	return nil
}

// Input returns the snapshot's values. The file list is a copy.
func (r ComposerRecovery) Input() ComposerRecoveryInput {
	out := r.input
	out.Files = append([]string(nil), r.input.Files...)
	return out
}

func (ComposerRecovery) String() string { return "ComposerRecovery(" + shared.Redacted + ")" }

func (r ComposerRecovery) GoString() string { return r.String() }

func (r ComposerRecovery) Format(state fmt.State, _ rune) { shared.WriteFormatted(state, r.String()) }
