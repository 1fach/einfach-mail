package mail

import (
	"errors"
	"fmt"
	"strings"
	"unicode"

	"einfach-mail/internal/domain/shared"
)

var (
	// ErrFolderParentAccountMismatch reports a parent folder from another account.
	ErrFolderParentAccountMismatch = errors.New("parent folder must belong to the same account")
	// ErrFolderSelfParent reports a folder named as its own parent.
	ErrFolderSelfParent = errors.New("a folder cannot be its own parent")

	// ErrEmptyFolderDisplayName reports an empty folder name.
	ErrEmptyFolderDisplayName = errors.New("the folder name is empty")
	// ErrFolderDisplayNameControlCharacter reports a folder name with a control character.
	ErrFolderDisplayNameControlCharacter = errors.New("the folder name contains a control character")
)

// FolderReference is an account-scoped reference to a provider folder.
type FolderReference struct {
	accountID shared.AccountID
	folderID  shared.FolderID
}

// NewFolderReference creates a folder reference from its account and provider-issued ID.
func NewFolderReference(accountID shared.AccountID, folderID shared.FolderID) FolderReference {
	return FolderReference{accountID: accountID, folderID: folderID}
}

// AccountID returns the account that scopes this folder reference.
func (r FolderReference) AccountID() shared.AccountID { return r.accountID }

// FolderID returns the provider-issued folder ID.
func (r FolderReference) FolderID() shared.FolderID { return r.folderID }

func (r FolderReference) String() string {
	return fmt.Sprintf("FolderReference{account_id: %v, folder_id: %v}", r.accountID, r.folderID)
}

// Format prints the redacted form for every verb.
func (r FolderReference) Format(state fmt.State, _ rune) { shared.WriteFormatted(state, r.String()) }

// UnreadCount is the number of unread messages in a folder.
type UnreadCount uint32

// Folder is a mail folder and its account-scoped location in the folder tree.
type Folder struct {
	reference   FolderReference
	parent      shared.Option[FolderReference]
	displayName string
	kind        shared.Option[FolderKind]
	unreadCount shared.Option[UnreadCount]
}

// NewFolder creates a folder with no known kind or unread count.
//
// It returns ErrFolderParentAccountMismatch when the parent belongs to another
// account and ErrFolderSelfParent when the parent is this folder.
func NewFolder(
	reference FolderReference,
	parent shared.Option[FolderReference],
	displayName string,
) (Folder, error) {
	if parentReference, ok := parent.Get(); ok {
		if parentReference.accountID != reference.accountID {
			return Folder{}, ErrFolderParentAccountMismatch
		}
		if parentReference.folderID == reference.folderID {
			return Folder{}, ErrFolderSelfParent
		}
	}
	return Folder{reference: reference, parent: parent, displayName: displayName}, nil
}

// WithKind returns a copy with the role the mailbox gives this folder, or none.
func (f Folder) WithKind(kind shared.Option[FolderKind]) Folder {
	f.kind = kind
	return f
}

// WithUnreadCount returns a copy with the number of unread messages, or none.
func (f Folder) WithUnreadCount(count shared.Option[UnreadCount]) Folder {
	f.unreadCount = count
	return f
}

// Reference returns this folder's account-scoped reference.
func (f Folder) Reference() FolderReference { return f.reference }

// Parent returns the account-scoped parent reference, if this folder has one.
func (f Folder) Parent() shared.Option[FolderReference] { return f.parent }

// DisplayName returns the folder's display name.
func (f Folder) DisplayName() string { return f.displayName }

// Kind returns the role the mailbox gives this folder.
//
// None means the kind is unknown or the folder is an ordinary folder.
func (f Folder) Kind() shared.Option[FolderKind] { return f.kind }

// UnreadCount returns the number of unread messages. None means no count is known.
func (f Folder) UnreadCount() shared.Option[UnreadCount] { return f.unreadCount }

func (f Folder) String() string {
	return fmt.Sprintf(
		"Folder{reference: %v, parent: %v, display_name: %s, kind: %v, unread_count: %v}",
		f.reference,
		f.parent,
		shared.Redacted,
		f.kind,
		f.unreadCount,
	)
}

// Format prints the redacted form for every verb.
func (f Folder) Format(state fmt.State, _ rune) { shared.WriteFormatted(state, f.String()) }

// FolderDisplayName is a non-empty folder name without control characters,
// ready to send in a folder create or rename request.
type FolderDisplayName struct{ value string }

// NewFolderDisplayName validates a folder name without trimming or rewriting it.
//
// It returns ErrEmptyFolderDisplayName for an empty string and
// ErrFolderDisplayNameControlCharacter when the name contains a control character.
func NewFolderDisplayName(value string) (FolderDisplayName, error) {
	if value == "" {
		return FolderDisplayName{}, ErrEmptyFolderDisplayName
	}
	if strings.ContainsFunc(value, unicode.IsControl) {
		return FolderDisplayName{}, ErrFolderDisplayNameControlCharacter
	}
	return FolderDisplayName{value: value}, nil
}

// Value returns the folder name exactly as supplied.
func (n FolderDisplayName) Value() string { return n.value }

func (FolderDisplayName) String() string { return "FolderDisplayName(" + shared.Redacted + ")" }

// Format prints the redacted form for every verb.
func (n FolderDisplayName) Format(state fmt.State, _ rune) { shared.WriteFormatted(state, n.String()) }
