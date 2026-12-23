package mail

import (
	"errors"
	"fmt"
	"strings"
	"unicode"

	"einfach-mail/internal/domain/shared"
)

var (
	ErrFolderParentAccountMismatch = errors.New("parent folder must belong to the same account")
	ErrFolderSelfParent            = errors.New("a folder cannot be its own parent")

	ErrEmptyFolderDisplayName            = errors.New("the folder name is empty")
	ErrFolderDisplayNameControlCharacter = errors.New("the folder name contains a control character")
)

type FolderReference struct {
	accountID shared.AccountID
	folderID  shared.FolderID
}

func NewFolderReference(accountID shared.AccountID, folderID shared.FolderID) FolderReference {
	return FolderReference{accountID: accountID, folderID: folderID}
}

func (r FolderReference) AccountID() shared.AccountID { return r.accountID }

func (r FolderReference) FolderID() shared.FolderID { return r.folderID }

func (r FolderReference) String() string {
	return fmt.Sprintf("FolderReference{account_id: %v, folder_id: %v}", r.accountID, r.folderID)
}

func (r FolderReference) Format(state fmt.State, _ rune) { shared.WriteFormatted(state, r.String()) }

type UnreadCount uint32

type Folder struct {
	reference   FolderReference
	parent      shared.Option[FolderReference]
	displayName string
	kind        shared.Option[FolderKind]
	unreadCount shared.Option[UnreadCount]
}

// NewFolder returns ErrFolderParentAccountMismatch or ErrFolderSelfParent for a
// bad parent.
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

func (f Folder) WithKind(kind shared.Option[FolderKind]) Folder {
	f.kind = kind
	return f
}

func (f Folder) WithUnreadCount(count shared.Option[UnreadCount]) Folder {
	f.unreadCount = count
	return f
}

func (f Folder) Reference() FolderReference { return f.reference }

func (f Folder) Parent() shared.Option[FolderReference] { return f.parent }

func (f Folder) DisplayName() string { return f.displayName }

// Kind returns none for an unknown or ordinary folder.
func (f Folder) Kind() shared.Option[FolderKind] { return f.kind }

// UnreadCount returns none when no count is known.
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

func (f Folder) Format(state fmt.State, _ rune) { shared.WriteFormatted(state, f.String()) }

type FolderDisplayName struct{ value string }

// NewFolderDisplayName validates value without trimming or rewriting it.
func NewFolderDisplayName(value string) (FolderDisplayName, error) {
	if value == "" {
		return FolderDisplayName{}, ErrEmptyFolderDisplayName
	}
	if strings.ContainsFunc(value, unicode.IsControl) {
		return FolderDisplayName{}, ErrFolderDisplayNameControlCharacter
	}
	return FolderDisplayName{value: value}, nil
}

func (n FolderDisplayName) Value() string { return n.value }

func (FolderDisplayName) String() string { return "FolderDisplayName(" + shared.Redacted + ")" }

func (n FolderDisplayName) Format(state fmt.State, _ rune) { shared.WriteFormatted(state, n.String()) }
