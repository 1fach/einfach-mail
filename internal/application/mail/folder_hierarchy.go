package mail

import (
	"errors"
	"fmt"

	domainmail "einfach-mail/internal/domain/mail"
	domainshared "einfach-mail/internal/domain/shared"
)

var (
	// ErrHierarchyDuplicateFolderID also covers the mailbox root listed as an entry.
	ErrHierarchyDuplicateFolderID = errors.New("folder hierarchy contains duplicate folder IDs")
	ErrHierarchyAccountMismatch   = errors.New("folder hierarchy contains a reference from another account")
	ErrHierarchyMissingParent     = errors.New("folder hierarchy contains a missing parent")
	ErrHierarchySelfParent        = errors.New("folder hierarchy contains a self-parent")
	ErrHierarchyCycle             = errors.New("folder hierarchy contains a cycle")
)

type FolderHierarchyEntryKind int

const (
	FolderEntryOrdinaryMail FolderHierarchyEntryKind = iota + 1
	FolderEntrySearch
	FolderEntryUnsupported
)

// FolderHierarchyEntry's parent is None for a child of the mailbox root.
type FolderHierarchyEntry struct {
	reference domainmail.FolderReference
	parent    domainshared.Option[domainmail.FolderReference]
	hidden    bool
	kind      FolderHierarchyEntryKind
}

func NewFolderHierarchyEntry(
	reference domainmail.FolderReference,
	parent domainshared.Option[domainmail.FolderReference],
	hidden bool,
	kind FolderHierarchyEntryKind,
) FolderHierarchyEntry {
	return FolderHierarchyEntry{reference: reference, parent: parent, hidden: hidden, kind: kind}
}

func (e FolderHierarchyEntry) Reference() domainmail.FolderReference { return e.reference }

func (e FolderHierarchyEntry) Parent() domainshared.Option[domainmail.FolderReference] {
	return e.parent
}

func (e FolderHierarchyEntry) Hidden() bool { return e.hidden }

func (e FolderHierarchyEntry) Kind() FolderHierarchyEntryKind { return e.kind }

func (e FolderHierarchyEntry) Format(state fmt.State, _ rune) {
	domainshared.WriteFormatted(state, "FolderHierarchyEntry(<redacted>)")
}

type FolderHierarchySnapshot struct {
	accountID   domainshared.AccountID
	mailboxRoot domainmail.FolderReference
	entries     []FolderHierarchyEntry
	byID        map[domainshared.FolderID]int
}

// NewFolderHierarchySnapshot returns one of the ErrHierarchy* errors for an
// invalid hierarchy.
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

func (s FolderHierarchySnapshot) AccountID() domainshared.AccountID { return s.accountID }

// MailboxRoot is not listed as an entry.
func (s FolderHierarchySnapshot) MailboxRoot() domainmail.FolderReference { return s.mailboxRoot }

func (s FolderHierarchySnapshot) Entries() []FolderHierarchyEntry {
	return append([]FolderHierarchyEntry(nil), s.entries...)
}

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

// validateParents walks each folder at most once across all chains.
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
