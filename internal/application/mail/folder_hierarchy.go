package mail

import (
	"errors"
	"fmt"

	domainmail "einfach-mail/internal/domain/mail"
	domainshared "einfach-mail/internal/domain/shared"
)

// Folder hierarchy snapshot validation errors.
var (
	// ErrHierarchyDuplicateFolderID reports a folder ID listed twice, or the mailbox root listed as an entry.
	ErrHierarchyDuplicateFolderID = errors.New("folder hierarchy contains duplicate folder IDs")
	// ErrHierarchyAccountMismatch reports a reference from another account.
	ErrHierarchyAccountMismatch = errors.New("folder hierarchy contains a reference from another account")
	// ErrHierarchyMissingParent reports a parent that is neither an entry nor absent.
	ErrHierarchyMissingParent = errors.New("folder hierarchy contains a missing parent")
	// ErrHierarchySelfParent reports a folder named as its own parent.
	ErrHierarchySelfParent = errors.New("folder hierarchy contains a self-parent")
	// ErrHierarchyCycle reports a parent chain that loops.
	ErrHierarchyCycle = errors.New("folder hierarchy contains a cycle")
)

// FolderHierarchyEntryKind is the provider-neutral type of a hierarchy entry.
type FolderHierarchyEntryKind int

const (
	// FolderEntryOrdinaryMail is a mail folder the application can manage.
	FolderEntryOrdinaryMail FolderHierarchyEntryKind = iota + 1
	// FolderEntrySearch is a provider search folder.
	FolderEntrySearch
	// FolderEntryUnsupported is any other provider folder type.
	FolderEntryUnsupported
)

// FolderHierarchyEntry is one folder of a complete provider hierarchy.
// A parent of None means the folder is a child of the mailbox root.
type FolderHierarchyEntry struct {
	reference domainmail.FolderReference
	parent    domainshared.Option[domainmail.FolderReference]
	hidden    bool
	kind      FolderHierarchyEntryKind
}

// NewFolderHierarchyEntry returns one hierarchy entry.
func NewFolderHierarchyEntry(
	reference domainmail.FolderReference,
	parent domainshared.Option[domainmail.FolderReference],
	hidden bool,
	kind FolderHierarchyEntryKind,
) FolderHierarchyEntry {
	return FolderHierarchyEntry{reference: reference, parent: parent, hidden: hidden, kind: kind}
}

// Reference returns the folder's reference.
func (e FolderHierarchyEntry) Reference() domainmail.FolderReference { return e.reference }

// Parent returns the parent folder, or None for a child of the mailbox root.
func (e FolderHierarchyEntry) Parent() domainshared.Option[domainmail.FolderReference] {
	return e.parent
}

// Hidden reports whether the provider hides the folder.
func (e FolderHierarchyEntry) Hidden() bool { return e.hidden }

// Kind returns the folder's provider-neutral type.
func (e FolderHierarchyEntry) Kind() FolderHierarchyEntryKind { return e.kind }

// Format prints the redacted form for every verb.
func (e FolderHierarchyEntry) Format(state fmt.State, _ rune) {
	domainshared.WriteFormatted(state, "FolderHierarchyEntry(<redacted>)")
}

// FolderHierarchySnapshot is a complete, validated folder hierarchy of one account.
type FolderHierarchySnapshot struct {
	accountID   domainshared.AccountID
	mailboxRoot domainmail.FolderReference
	entries     []FolderHierarchyEntry
	byID        map[domainshared.FolderID]int
}

// NewFolderHierarchySnapshot validates a complete hierarchy.
//
// Every reference must belong to accountID, folder IDs must be unique and
// differ from the mailbox root, every parent must be an entry, and parent
// chains must not loop. It returns one of the ErrHierarchy* errors otherwise.
func NewFolderHierarchySnapshot(
	accountID domainshared.AccountID,
	mailboxRoot domainmail.FolderReference,
	entries []FolderHierarchyEntry,
) (FolderHierarchySnapshot, error) {
	if mailboxRoot.AccountID() != accountID {
		return FolderHierarchySnapshot{}, ErrHierarchyAccountMismatch
	}
	byID, err := indexEntries(accountID, entries)
	if err != nil {
		return FolderHierarchySnapshot{}, err
	}
	if _, duplicate := byID[mailboxRoot.FolderID()]; duplicate {
		return FolderHierarchySnapshot{}, ErrHierarchyDuplicateFolderID
	}
	snapshot := FolderHierarchySnapshot{
		accountID:   accountID,
		mailboxRoot: mailboxRoot,
		entries:     append([]FolderHierarchyEntry(nil), entries...),
		byID:        byID,
	}
	if err := snapshot.validateParents(); err != nil {
		return FolderHierarchySnapshot{}, err
	}
	return snapshot, nil
}

// AccountID returns the account the hierarchy belongs to.
func (s FolderHierarchySnapshot) AccountID() domainshared.AccountID { return s.accountID }

// MailboxRoot returns the mailbox root, which is not listed as an entry.
func (s FolderHierarchySnapshot) MailboxRoot() domainmail.FolderReference { return s.mailboxRoot }

// Entries returns a copy of the hierarchy entries.
func (s FolderHierarchySnapshot) Entries() []FolderHierarchyEntry {
	return append([]FolderHierarchyEntry(nil), s.entries...)
}

// Format prints the redacted form for every verb.
func (s FolderHierarchySnapshot) Format(state fmt.State, _ rune) {
	domainshared.WriteFormatted(state, fmt.Sprintf("FolderHierarchySnapshot{entries: %d}", len(s.entries)))
}

func (s FolderHierarchySnapshot) entry(reference domainmail.FolderReference) (FolderHierarchyEntry, bool) {
	index, found := s.byID[reference.FolderID()]
	if !found || s.entries[index].reference != reference {
		return FolderHierarchyEntry{}, false
	}
	return s.entries[index], true
}

func (s FolderHierarchySnapshot) entryByID(id domainshared.FolderID) (FolderHierarchyEntry, bool) {
	index, found := s.byID[id]
	if !found {
		return FolderHierarchyEntry{}, false
	}
	return s.entries[index], true
}

// isDescendant reports whether candidate lies below ancestor.
func (s FolderHierarchySnapshot) isDescendant(ancestor, candidate domainmail.FolderReference) bool {
	entry, found := s.entry(candidate)
	for found {
		parent, hasParent := entry.parent.Get()
		if !hasParent {
			return false
		}
		if parent.FolderID() == ancestor.FolderID() {
			return true
		}
		entry, found = s.entry(parent)
	}
	return false
}

func indexEntries(
	accountID domainshared.AccountID,
	entries []FolderHierarchyEntry,
) (map[domainshared.FolderID]int, error) {
	byID := make(map[domainshared.FolderID]int, len(entries))
	for index, entry := range entries {
		parent, hasParent := entry.parent.Get()
		if entry.reference.AccountID() != accountID || (hasParent && parent.AccountID() != accountID) {
			return nil, ErrHierarchyAccountMismatch
		}
		if hasParent && parent.FolderID() == entry.reference.FolderID() {
			return nil, ErrHierarchySelfParent
		}
		if _, duplicate := byID[entry.reference.FolderID()]; duplicate {
			return nil, ErrHierarchyDuplicateFolderID
		}
		byID[entry.reference.FolderID()] = index
	}
	return byID, nil
}

// validateParents checks that every parent is an entry and that no parent
// chain loops. Each folder is walked at most once across all chains.
func (s FolderHierarchySnapshot) validateParents() error {
	for _, entry := range s.entries {
		if parent, hasParent := entry.parent.Get(); hasParent {
			if _, found := s.byID[parent.FolderID()]; !found {
				return ErrHierarchyMissingParent
			}
		}
	}
	completed := make(map[domainshared.FolderID]bool, len(s.entries))
	for _, entry := range s.entries {
		onPath := make(map[domainshared.FolderID]bool)
		current := entry
		for !completed[current.reference.FolderID()] {
			id := current.reference.FolderID()
			if onPath[id] {
				return ErrHierarchyCycle
			}
			onPath[id] = true
			parent, hasParent := current.parent.Get()
			if !hasParent {
				break
			}
			current = s.entries[s.byID[parent.FolderID()]]
		}
		for id := range onPath {
			completed[id] = true
		}
	}
	return nil
}
