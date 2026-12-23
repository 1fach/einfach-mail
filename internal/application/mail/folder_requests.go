package mail

import (
	"fmt"

	domainmail "einfach-mail/internal/domain/mail"
	domainshared "einfach-mail/internal/domain/shared"
)

// FolderCreateRequest creates a folder below the mailbox root when Parent is
// None.
type FolderCreateRequest struct {
	Parent      domainshared.Option[domainmail.FolderReference]
	DisplayName domainmail.FolderDisplayName
}

func (r FolderCreateRequest) Format(state fmt.State, _ rune) {
	domainshared.WriteFormatted(state, "FolderCreateRequest(<redacted>)")
}

type FolderRenameRequest struct {
	Folder      domainmail.FolderReference
	DisplayName domainmail.FolderDisplayName
}

func (r FolderRenameRequest) Format(state fmt.State, _ rune) {
	domainshared.WriteFormatted(state, "FolderRenameRequest(<redacted>)")
}

type FolderMoveRequest struct {
	Folder      domainmail.FolderReference
	Destination domainmail.FolderReference
}

func (r FolderMoveRequest) Format(state fmt.State, _ rune) {
	domainshared.WriteFormatted(state, "FolderMoveRequest(<redacted>)")
}

// FolderDeleteRequest deletes a folder by moving it, with its messages and
// subfolders, to Deleted Items.
type FolderDeleteRequest struct {
	Folder domainmail.FolderReference
}

func (r FolderDeleteRequest) Format(state fmt.State, _ rune) {
	domainshared.WriteFormatted(state, "FolderDeleteRequest(<redacted>)")
}

type FolderMutationKind int

const (
	FolderConfirmedAndSynced FolderMutationKind = iota + 1
	// FolderConfirmedNeedsSync means the follow-up account sync failed, so writes stay
	// blocked until a sync succeeds.
	FolderConfirmedNeedsSync
	// FolderOutcomeUnknownNeedsSync means the change may have happened, so writes
	// stay blocked until a sync succeeds.
	FolderOutcomeUnknownNeedsSync
)

type FolderMutationOutcome struct {
	kind      FolderMutationKind
	reference domainmail.FolderReference
}

func (o FolderMutationOutcome) Kind() FolderMutationKind { return o.kind }

// Reference is absent when the outcome is unknown.
func (o FolderMutationOutcome) Reference() (domainmail.FolderReference, bool) {
	return o.reference, o.kind != FolderOutcomeUnknownNeedsSync
}

func (o FolderMutationOutcome) Format(state fmt.State, _ rune) {
	domainshared.WriteFormatted(state, fmt.Sprintf("FolderMutationOutcome{kind: %d}", o.kind))
}
