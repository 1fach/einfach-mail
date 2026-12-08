package mail

import (
	"fmt"
	"slices"

	"einfach-mail/internal/domain/shared"
)

// FolderDeltaChange is one folder change returned by a folder hierarchy delta
// query: either an upsert that carries the folder's current fields or a removal.
//
// An upsert reports the parent as a provider folder ID because a top-level
// folder's parent is the mailbox root, which is not itself a folder.
type FolderDeltaChange struct {
	id          shared.FolderID
	parent      shared.Option[shared.FolderID]
	displayName string
	unreadCount shared.Option[UnreadCount]
	hidden      bool
	removed     bool
}

// NewFolderDeltaUpsertChange creates a folder upsert.
//
// It returns ErrEmptyFolderDisplayName for an empty name and ErrFolderSelfParent
// when the folder names itself as parent.
func NewFolderDeltaUpsertChange(
	id shared.FolderID,
	parent shared.Option[shared.FolderID],
	displayName string,
	unreadCount shared.Option[UnreadCount],
	hidden bool,
) (FolderDeltaChange, error) {
	if displayName == "" {
		return FolderDeltaChange{}, ErrEmptyFolderDisplayName
	}
	if parentID, ok := parent.Get(); ok && parentID == id {
		return FolderDeltaChange{}, ErrFolderSelfParent
	}
	return FolderDeltaChange{
		id:          id,
		parent:      parent,
		displayName: displayName,
		unreadCount: unreadCount,
		hidden:      hidden,
	}, nil
}

// NewFolderDeltaRemovedChange creates the removal of a folder.
func NewFolderDeltaRemovedChange(id shared.FolderID) FolderDeltaChange {
	return FolderDeltaChange{id: id, removed: true}
}

// ID returns the provider-issued folder ID.
func (c FolderDeltaChange) ID() shared.FolderID { return c.id }

// ParentID returns the parent folder ID of an upsert. A top-level folder's
// parent is the mailbox root. None means the provider named no parent, and a
// removal has none.
func (c FolderDeltaChange) ParentID() shared.Option[shared.FolderID] { return c.parent }

// DisplayName returns an upsert's folder name. A removal has none.
func (c FolderDeltaChange) DisplayName() string { return c.displayName }

// UnreadCount returns an upsert's provider-reported unread count. None means
// no count is known.
func (c FolderDeltaChange) UnreadCount() shared.Option[UnreadCount] { return c.unreadCount }

// IsHidden reports whether the provider marks the folder hidden.
func (c FolderDeltaChange) IsHidden() bool { return c.hidden }

// IsRemoved reports whether c removes the folder.
func (c FolderDeltaChange) IsRemoved() bool { return c.removed }

func (c FolderDeltaChange) String() string {
	if c.removed {
		return fmt.Sprintf("FolderDeltaRemoved{id: %v}", c.id)
	}
	return fmt.Sprintf(
		"FolderDeltaUpsert{id: %v, parent: %v, display_name: %s, unread_count: %v, hidden: %t}",
		c.id, c.parent, shared.Redacted, c.unreadCount, c.hidden,
	)
}

// Format prints the redacted form for every verb.
func (c FolderDeltaChange) Format(state fmt.State, _ rune) { shared.WriteFormatted(state, c.String()) }

// FolderDeltaRound is one complete folder hierarchy delta round: every change
// the provider reported and the link that starts the next round.
type FolderDeltaRound struct {
	changes  []FolderDeltaChange
	nextLink DeltaLink
	initial  bool
}

// NewFolderDeltaRound creates a completed round. initial is true when the round
// answered a query that carried no saved position, so it lists the whole tree.
func NewFolderDeltaRound(changes []FolderDeltaChange, nextLink DeltaLink, initial bool) FolderDeltaRound {
	return FolderDeltaRound{changes: slices.Clone(changes), nextLink: nextLink, initial: initial}
}

// Changes returns a copy of the round's changes in provider order.
func (r FolderDeltaRound) Changes() []FolderDeltaChange { return slices.Clone(r.changes) }

// NextLink returns the link that resumes the folder delta after this round.
func (r FolderDeltaRound) NextLink() DeltaLink { return r.nextLink }

// IsInitial reports whether the round started without a saved position.
func (r FolderDeltaRound) IsInitial() bool { return r.initial }

func (r FolderDeltaRound) String() string {
	return fmt.Sprintf("FolderDeltaRound{changes: %v, next_link: %v, initial: %t}", r.changes, r.nextLink, r.initial)
}

// Format prints the redacted form for every verb.
func (r FolderDeltaRound) Format(state fmt.State, _ rune) { shared.WriteFormatted(state, r.String()) }

// FolderDeltaCursor is the saved position of an account's folder hierarchy
// delta, with the mailbox root ID that the tree's top-level folders name as
// their parent.
type FolderDeltaCursor struct {
	deltaLink   DeltaLink
	mailboxRoot shared.FolderID
}

// NewFolderDeltaCursor creates a cursor from a completed round's link and the
// mailbox root the round's top-level folders share as their parent.
func NewFolderDeltaCursor(deltaLink DeltaLink, mailboxRoot shared.FolderID) FolderDeltaCursor {
	return FolderDeltaCursor{deltaLink: deltaLink, mailboxRoot: mailboxRoot}
}

// DeltaLink returns the link that resumes the folder delta.
func (c FolderDeltaCursor) DeltaLink() DeltaLink { return c.deltaLink }

// MailboxRoot returns the ID a top-level folder reports as its parent.
func (c FolderDeltaCursor) MailboxRoot() shared.FolderID { return c.mailboxRoot }

func (c FolderDeltaCursor) String() string {
	return fmt.Sprintf("FolderDeltaCursor{delta_link: %v, mailbox_root: %v}", c.deltaLink, c.mailboxRoot)
}

// Format prints the redacted form for every verb.
func (c FolderDeltaCursor) Format(state fmt.State, _ rune) { shared.WriteFormatted(state, c.String()) }
