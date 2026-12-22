package mail

import (
	"fmt"

	domainmail "einfach-mail/internal/domain/mail"
	domainshared "einfach-mail/internal/domain/shared"
)

// FolderCreateRequest creates a folder below parent, or below the mailbox
// root when parent is None.
type FolderCreateRequest struct {
	Parent      domainshared.Option[domainmail.FolderReference]
	DisplayName domainmail.FolderDisplayName
}

// Format prints the redacted form for every verb.
func (r FolderCreateRequest) Format(state fmt.State, _ rune) {
	domainshared.WriteFormatted(state, "FolderCreateRequest(<redacted>)")
}

// FolderRenameRequest renames one folder.
type FolderRenameRequest struct {
	Folder      domainmail.FolderReference
	DisplayName domainmail.FolderDisplayName
}

// Format prints the redacted form for every verb.
func (r FolderRenameRequest) Format(state fmt.State, _ rune) {
	domainshared.WriteFormatted(state, "FolderRenameRequest(<redacted>)")
}

// FolderMoveRequest moves one folder below destination.
type FolderMoveRequest struct {
	Folder      domainmail.FolderReference
	Destination domainmail.FolderReference
}

// Format prints the redacted form for every verb.
func (r FolderMoveRequest) Format(state fmt.State, _ rune) {
	domainshared.WriteFormatted(state, "FolderMoveRequest(<redacted>)")
}

// FolderDeleteRequest deletes one folder, with its messages and subfolders,
// by moving it to Deleted Items.
type FolderDeleteRequest struct {
	Folder domainmail.FolderReference
}

// Format prints the redacted form for every verb.
func (r FolderDeleteRequest) Format(state fmt.State, _ rune) {
	domainshared.WriteFormatted(state, "FolderDeleteRequest(<redacted>)")
}

// FolderMutationKind is the result of a folder create, rename, move, or delete.
type FolderMutationKind int

const (
	// FolderConfirmedAndSynced means the provider confirmed the change and the account synced.
	FolderConfirmedAndSynced FolderMutationKind = iota + 1
	// FolderConfirmedNeedsSync means the provider confirmed the change but the
	// follow-up account sync failed; writes stay blocked until a sync succeeds.
	FolderConfirmedNeedsSync
	// FolderOutcomeUnknownNeedsSync means the change may have happened; writes
	// stay blocked until a sync succeeds.
	FolderOutcomeUnknownNeedsSync
)

// FolderMutationOutcome is the result of a folder create, rename, move, or delete.
type FolderMutationOutcome struct {
	kind      FolderMutationKind
	reference domainmail.FolderReference
}

// Kind returns the result.
func (o FolderMutationOutcome) Kind() FolderMutationKind { return o.kind }

// Reference returns the confirmed folder reference, which is absent when the
// outcome is unknown.
func (o FolderMutationOutcome) Reference() (domainmail.FolderReference, bool) {
	return o.reference, o.kind != FolderOutcomeUnknownNeedsSync
}

// Format prints the redacted form for every verb.
func (o FolderMutationOutcome) Format(state fmt.State, _ rune) {
	domainshared.WriteFormatted(state, fmt.Sprintf("FolderMutationOutcome{kind: %d}", o.kind))
}
