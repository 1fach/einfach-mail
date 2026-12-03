package mail

import (
	"fmt"
	"iter"

	"einfach-mail/internal/domain/shared"
)

// FolderKind is the role a mailbox gives to one of its folders.
//
// The zero value is not a kind. Use shared.Option[FolderKind] for a folder
// whose kind is unknown or ordinary.
type FolderKind int

// Folder kinds in the domain's stable iteration order.
const (
	// FolderKindInbox receives new mail.
	FolderKindInbox FolderKind = iota + 1
	// FolderKindSentItems holds sent messages.
	FolderKindSentItems
	// FolderKindDrafts holds unsent drafts.
	FolderKindDrafts
	// FolderKindArchive is the default folder of Outlook's One-Click Archive action.
	FolderKindArchive
	// FolderKindDeletedItems holds messages deleted from ordinary folders.
	FolderKindDeletedItems
	// FolderKindJunkEmail holds messages classified as junk.
	FolderKindJunkEmail
)

const folderKindCount = int(FolderKindJunkEmail)

// FolderKinds returns every folder kind in the domain's stable iteration order.
func FolderKinds() []FolderKind {
	return []FolderKind{
		FolderKindInbox,
		FolderKindSentItems,
		FolderKindDrafts,
		FolderKindArchive,
		FolderKindDeletedItems,
		FolderKindJunkEmail,
	}
}

// Valid reports whether k is one of the defined folder kinds.
func (k FolderKind) Valid() bool {
	return k >= FolderKindInbox && k <= FolderKindJunkEmail
}

func (k FolderKind) String() string {
	switch k {
	case FolderKindInbox:
		return "Inbox"
	case FolderKindSentItems:
		return "SentItems"
	case FolderKindDrafts:
		return "Drafts"
	case FolderKindArchive:
		return "Archive"
	case FolderKindDeletedItems:
		return "DeletedItems"
	case FolderKindJunkEmail:
		return "JunkEmail"
	default:
		return fmt.Sprintf("FolderKind(%d)", int(k))
	}
}

type folderKindState int

const (
	folderKindUnresolved folderKindState = iota
	folderKindAbsent
	folderKindAssigned
)

// FolderKindStatus is the provider's outcome for one mailbox folder kind.
//
// The zero value is unresolved: the provider could not resolve the kind in the
// current attempt.
type FolderKindStatus struct {
	state  folderKindState
	folder shared.FolderID
}

// AssignedFolderKind returns the status of a kind the provider resolved to folder.
func AssignedFolderKind(folder shared.FolderID) FolderKindStatus {
	return FolderKindStatus{state: folderKindAssigned, folder: folder}
}

// AbsentFolderKind returns the status of a kind the provider confirmed the mailbox lacks.
func AbsentFolderKind() FolderKindStatus {
	return FolderKindStatus{state: folderKindAbsent}
}

// Assigned returns the folder the kind resolved to, when the provider assigned one.
func (s FolderKindStatus) Assigned() (shared.FolderID, bool) {
	return s.folder, s.state == folderKindAssigned
}

// IsAbsent reports whether the provider confirmed that the mailbox has no folder of this kind.
func (s FolderKindStatus) IsAbsent() bool { return s.state == folderKindAbsent }

// IsUnresolved reports whether the kind still needs another provider lookup.
func (s FolderKindStatus) IsUnresolved() bool { return s.state == folderKindUnresolved }

func (s FolderKindStatus) String() string {
	switch s.state {
	case folderKindAssigned:
		return fmt.Sprintf("Assigned(%v)", s.folder)
	case folderKindAbsent:
		return "Absent"
	default:
		return "Unresolved"
	}
}

// Format prints the redacted form for every verb.
func (s FolderKindStatus) Format(state fmt.State, _ rune) { shared.WriteFormatted(state, s.String()) }

// FolderKindResolution is the provider's outcome for every folder kind.
//
// Each kind names at most one folder and each folder carries at most one kind.
// The zero value has every kind unresolved and is ready to use.
type FolderKindResolution struct {
	outcomes [folderKindCount]FolderKindStatus
}

// Assign assigns kind to folder when neither is already assigned and reports whether it did.
//
// An existing assignment for kind is kept. If another kind already names
// folder, kind becomes absent to keep the resolution one-to-one. A kind
// outside the defined set is ignored.
func (r *FolderKindResolution) Assign(kind FolderKind, folder shared.FolderID) bool {
	if !kind.Valid() {
		return false
	}
	status := &r.outcomes[kind-1]
	if status.state == folderKindAssigned {
		return false
	}
	if r.folderIsAssigned(folder) {
		*status = AbsentFolderKind()
		return false
	}
	*status = AssignedFolderKind(folder)
	return true
}

func (r *FolderKindResolution) folderIsAssigned(folder shared.FolderID) bool {
	for _, status := range r.outcomes {
		if assigned, ok := status.Assigned(); ok && assigned == folder {
			return true
		}
	}
	return false
}

// ConfirmAbsent records that the provider confirmed that kind is absent.
// A kind outside the defined set is ignored.
func (r *FolderKindResolution) ConfirmAbsent(kind FolderKind) {
	if kind.Valid() {
		r.outcomes[kind-1] = AbsentFolderKind()
	}
}

// Status returns the provider's outcome for kind.
// A kind outside the defined set is reported as unresolved.
func (r *FolderKindResolution) Status(kind FolderKind) FolderKindStatus {
	if !kind.Valid() {
		return FolderKindStatus{}
	}
	return r.outcomes[kind-1]
}

// Outcomes yields each kind and its outcome in the domain's stable iteration order.
func (r *FolderKindResolution) Outcomes() iter.Seq2[FolderKind, FolderKindStatus] {
	return func(yield func(FolderKind, FolderKindStatus) bool) {
		for index, status := range r.outcomes {
			if !yield(FolderKind(index+1), status) {
				return
			}
		}
	}
}

// Assignments yields each kind the provider assigned and its folder.
func (r *FolderKindResolution) Assignments() iter.Seq2[FolderKind, shared.FolderID] {
	return func(yield func(FolderKind, shared.FolderID) bool) {
		for kind, status := range r.Outcomes() {
			folder, ok := status.Assigned()
			if ok && !yield(kind, folder) {
				return
			}
		}
	}
}

// HasUnresolved reports whether at least one kind still needs another provider lookup.
func (r *FolderKindResolution) HasUnresolved() bool {
	for _, status := range r.outcomes {
		if status.IsUnresolved() {
			return true
		}
	}
	return false
}

// String and Format use value receivers so that a resolution printed by value
// is still redacted.
func (r FolderKindResolution) String() string {
	return fmt.Sprintf("FolderKindResolution%v", r.outcomes)
}

// Format prints the redacted form for every verb.
func (r FolderKindResolution) Format(state fmt.State, _ rune) {
	shared.WriteFormatted(state, r.String())
}
