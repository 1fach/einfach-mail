package mail

import (
	"fmt"
	"slices"

	"einfach-mail/internal/domain/shared"
)

// FolderDeltaChange is an upsert or a removal from a folder hierarchy delta.
//
// An upsert names its parent by provider folder ID, because a top-level folder's
// parent is the mailbox root, which is not itself a folder.
type FolderDeltaChange struct {
	id          shared.FolderID
	parent      shared.Option[shared.FolderID]
	displayName string
	unreadCount shared.Option[UnreadCount]
	hidden      bool
	removed     bool
}

// NewFolderDeltaUpsertChange returns ErrEmptyFolderDisplayName or
// ErrFolderSelfParent for bad input.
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

func NewFolderDeltaRemovedChange(id shared.FolderID) FolderDeltaChange {
	return FolderDeltaChange{id: id, removed: true}
}

func (c FolderDeltaChange) ID() shared.FolderID { return c.id }

// ParentID is the mailbox root for a top-level folder. It is none when the
// provider named no parent, and for a removal.
func (c FolderDeltaChange) ParentID() shared.Option[shared.FolderID] { return c.parent }

// DisplayName is empty for a removal.
func (c FolderDeltaChange) DisplayName() string { return c.displayName }

// UnreadCount returns none when no count is known.
func (c FolderDeltaChange) UnreadCount() shared.Option[UnreadCount] { return c.unreadCount }

func (c FolderDeltaChange) IsHidden() bool { return c.hidden }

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

func (c FolderDeltaChange) Format(state fmt.State, _ rune) { shared.WriteFormatted(state, c.String()) }

// FolderDeltaRound is one complete folder hierarchy delta round: every change
// the provider reported and the link that starts the next round.
type FolderDeltaRound struct {
	changes  []FolderDeltaChange
	nextLink DeltaLink
	initial  bool
}

// NewFolderDeltaRound creates a completed round. initial means the query carried
// no saved position, so the round lists the whole tree.
func NewFolderDeltaRound(changes []FolderDeltaChange, nextLink DeltaLink, initial bool) FolderDeltaRound {
	return FolderDeltaRound{changes: slices.Clone(changes), nextLink: nextLink, initial: initial}
}

// Changes returns a copy in provider order.
func (r FolderDeltaRound) Changes() []FolderDeltaChange { return slices.Clone(r.changes) }

func (r FolderDeltaRound) NextLink() DeltaLink { return r.nextLink }

func (r FolderDeltaRound) IsInitial() bool { return r.initial }

func (r FolderDeltaRound) String() string {
	return fmt.Sprintf("FolderDeltaRound{changes: %v, next_link: %v, initial: %t}", r.changes, r.nextLink, r.initial)
}

func (r FolderDeltaRound) Format(state fmt.State, _ rune) { shared.WriteFormatted(state, r.String()) }

// FolderDeltaCursor is the saved position of an account's folder hierarchy
// delta, with the mailbox root ID that the tree's top-level folders name as
// their parent.
type FolderDeltaCursor struct {
	deltaLink   DeltaLink
	mailboxRoot shared.FolderID
}

func NewFolderDeltaCursor(deltaLink DeltaLink, mailboxRoot shared.FolderID) FolderDeltaCursor {
	return FolderDeltaCursor{deltaLink: deltaLink, mailboxRoot: mailboxRoot}
}

func (c FolderDeltaCursor) DeltaLink() DeltaLink { return c.deltaLink }

func (c FolderDeltaCursor) MailboxRoot() shared.FolderID { return c.mailboxRoot }

func (c FolderDeltaCursor) String() string {
	return fmt.Sprintf("FolderDeltaCursor{delta_link: %v, mailbox_root: %v}", c.deltaLink, c.mailboxRoot)
}

func (c FolderDeltaCursor) Format(state fmt.State, _ rune) { shared.WriteFormatted(state, c.String()) }
