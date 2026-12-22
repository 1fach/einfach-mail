// Package account holds provider-independent identity and capability values
// for one connected account.
package account

import (
	"fmt"

	"einfach-mail/internal/domain/mail"
	"einfach-mail/internal/domain/shared"
)

// MailAction is a mail operation an account's provider may support.
type MailAction int

const (
	// MailActionSetReadState sets a message's read or unread state.
	MailActionSetReadState MailAction = iota + 1
	// MailActionSetFollowUpFlagStatus sets or clears a message's follow-up flag.
	MailActionSetFollowUpFlagStatus
	// MailActionSend sends a new message.
	MailActionSend
	// MailActionReply replies to a message.
	MailActionReply
	// MailActionReplyAll replies to the sender and the other recipients of a message.
	MailActionReplyAll
	// MailActionForward forwards a message to validated recipients.
	MailActionForward
	// MailActionMove moves or archives a message.
	MailActionMove
	// MailActionDelete moves a message to Deleted Items.
	MailActionDelete
	// MailActionSetJunkStatus sets whether a message is considered junk.
	MailActionSetJunkStatus
	// MailActionCopy copies a message to another folder.
	MailActionCopy
	// MailActionMarkFolderRead marks every currently unread message in one folder as read.
	MailActionMarkFolderRead
	// MailActionCreateFolder creates a mail folder.
	MailActionCreateFolder
	// MailActionRenameFolder renames a mail folder.
	MailActionRenameFolder
	// MailActionMoveFolder moves a mail folder within its account.
	MailActionMoveFolder
	// MailActionSearchServer searches the server for mail the local cache
	// does not hold. It is a read, so it does not make an account writable.
	MailActionSearchServer
	// MailActionPermanentDelete deletes a message from Deleted Items so the
	// user cannot recover it. It is separate from MailActionDelete, which
	// only moves a message to Deleted Items.
	MailActionPermanentDelete
	// MailActionEmptyDeletedItems deletes every message of Deleted Items so the
	// user cannot recover them. It is separate from MailActionPermanentDelete,
	// which acts on one message, because a provider can support one and not the other.
	MailActionEmptyDeletedItems
	// MailActionSetInferenceClassification moves a message between the Focused
	// and Other views of the Inbox, and sets how a sender's future messages are
	// classified. It is a write, so it makes an account writable.
	MailActionSetInferenceClassification
	// MailActionSetCategories replaces the categories on a message. It is a
	// write, so it makes an account writable. Reading the category catalog is a
	// read that rides on the same capability.
	MailActionSetCategories
	// MailActionSendFromAlias sends, replies, replies to all, or forwards from
	// one of the account's own verified alias addresses instead of its primary
	// address. It adds to, and never replaces, the send, reply, reply-all and
	// forward actions.
	MailActionSendFromAlias
	// MailActionReadContacts reads the mailbox's contacts so the composer can
	// suggest recipients. It is a read, so it does not make an account writable.
	MailActionReadContacts
	// MailActionSaveDraft saves, edits, discards and sends a draft that lives in
	// the server's Drafts folder. It is a write, so it makes an account writable.
	// Sending a saved draft also needs MailActionSend.
	MailActionSaveDraft
	// MailActionSendAttachments attaches files to an outgoing new message. It is
	// a write, so it makes an account writable. Sending with attachments also
	// needs MailActionSend.
	MailActionSendAttachments
	// MailActionSendHTML sends a sanitized rich text (HTML) body in place of the
	// default plain text, for a new message, a reply, a reply-all and a forward.
	// It is a write, so it makes an account writable. Sending HTML also needs
	// the action that sends the message kind.
	MailActionSendHTML
	// MailActionDeleteFolder deletes a mail folder, with its messages and
	// subfolders, by moving it to Deleted Items. It is a write, so it makes an
	// account writable, and it is separate from MailActionEmptyDeletedItems.
	MailActionDeleteFolder
	// MailActionEmptyFolder moves the direct messages of a folder to Deleted
	// Items and leaves its subfolders. It is a write, so it makes an account
	// writable, and it is separate from MailActionEmptyDeletedItems, which
	// deletes the messages of Deleted Items for good.
	MailActionEmptyFolder
)

var mailActionNames = map[MailAction]string{
	MailActionSetReadState:          "SetReadState",
	MailActionSetFollowUpFlagStatus: "SetFollowUpFlagStatus",
	MailActionSend:                  "Send",
	MailActionReply:                 "Reply",
	MailActionReplyAll:              "ReplyAll",
	MailActionForward:               "Forward",
	MailActionMove:                  "Move",
	MailActionDelete:                "Delete",
	MailActionSetJunkStatus:         "SetJunkStatus",
	MailActionCopy:                  "Copy",
	MailActionMarkFolderRead:        "MarkFolderRead",
	MailActionCreateFolder:          "CreateFolder",
	MailActionRenameFolder:          "RenameFolder",
	MailActionMoveFolder:            "MoveFolder",
	MailActionSearchServer:          "SearchServer",
	MailActionPermanentDelete:       "PermanentDelete",
	MailActionEmptyDeletedItems:     "EmptyDeletedItems",

	MailActionSetInferenceClassification: "SetInferenceClassification",
	MailActionSetCategories:              "SetCategories",
	MailActionSendFromAlias:              "SendFromAlias",
	MailActionReadContacts:               "ReadContacts",
	MailActionSaveDraft:                  "SaveDraft",
	MailActionSendAttachments:            "SendAttachments",
	MailActionSendHTML:                   "SendHTML",
	MailActionDeleteFolder:               "DeleteFolder",
	MailActionEmptyFolder:                "EmptyFolder",
}

func (a MailAction) String() string {
	if name, ok := mailActionNames[a]; ok {
		return name
	}
	return fmt.Sprintf("MailAction(%d)", int(a))
}

func (a MailAction) valid() bool {
	return a >= MailActionSetReadState && a <= MailActionEmptyFolder
}

// MailActionForMoveTo returns the action a move into a folder of kind needs.
//
// A move into Deleted Items is the delete write, so it needs MailActionDelete.
// Every other destination, Archive included, needs MailActionMove. None is a
// folder whose kind is unresolved or ordinary, and it needs MailActionMove too.
func MailActionForMoveTo(kind shared.Option[mail.FolderKind]) MailAction {
	if value, ok := kind.Get(); ok && value == mail.FolderKindDeletedItems {
		return MailActionDelete
	}
	return MailActionMove
}

// MailCapabilities is the set of mail operations an account's provider supports.
//
// The zero value supports no mail write actions: it is read-only.
type MailCapabilities struct{ actions uint32 }

// NewMailCapabilities creates a set from the actions a provider supports.
// Actions outside the defined set are ignored.
func NewMailCapabilities(actions ...MailAction) MailCapabilities {
	var capabilities MailCapabilities
	for _, action := range actions {
		if action.valid() {
			capabilities.actions |= 1 << action
		}
	}
	return capabilities
}

// FullMailCapabilities returns the mail actions the app currently implements.
//
// Reply-all, forward, and folder create, rename, move, delete, and empty stay
// disabled until a provider declares them.
func FullMailCapabilities() MailCapabilities {
	return NewMailCapabilities(
		MailActionSetReadState,
		MailActionSetFollowUpFlagStatus,
		MailActionSend,
		MailActionReply,
		MailActionMove,
		MailActionDelete,
		MailActionSetJunkStatus,
		MailActionCopy,
		MailActionMarkFolderRead,
		MailActionPermanentDelete,
		MailActionEmptyDeletedItems,
		MailActionSetInferenceClassification,
		MailActionSetCategories,
		MailActionSendFromAlias,
		MailActionReadContacts,
		MailActionSaveDraft,
		MailActionSendAttachments,
		MailActionSendHTML,
	)
}

// Supports reports whether the provider supports action.
func (c MailCapabilities) Supports(action MailAction) bool {
	return action.valid() && c.actions&(1<<action) != 0
}

// IsReadOnly reports whether the account has no mail write actions. Server
// search and reading contacts are reads and do not count.
func (c MailCapabilities) IsReadOnly() bool {
	return c.actions&^(1<<MailActionSearchServer|1<<MailActionReadContacts) == 0
}

func (c MailCapabilities) String() string {
	var supported []MailAction
	for action := MailActionSetReadState; action <= MailActionEmptyFolder; action++ {
		if c.Supports(action) {
			supported = append(supported, action)
		}
	}
	return fmt.Sprintf("MailCapabilities%v", supported)
}

// CalendarAction is a calendar operation an account's provider may support.
type CalendarAction int

const (
	// CalendarActionViewEvents views calendar events.
	CalendarActionViewEvents CalendarAction = iota + 1
	// CalendarActionCreateEvent creates calendar events.
	CalendarActionCreateEvent
	// CalendarActionUpdateEvent updates calendar events.
	CalendarActionUpdateEvent
	// CalendarActionDeleteEvent deletes calendar events.
	CalendarActionDeleteEvent
	// CalendarActionWriteAllDayEvents creates and edits all-day events, and
	// converts events between timed and all-day. It adds to, and never
	// replaces, the create and update actions.
	CalendarActionWriteAllDayEvents
	// CalendarActionWriteEventReminders sets and clears an event's reminder
	// when creating or editing it. It adds to, and never replaces, the create
	// and update actions.
	CalendarActionWriteEventReminders
	// CalendarActionWriteOnlineMeetings turns an event's online meeting on and
	// off when creating or editing it. It adds to, and never replaces, the
	// create and update actions.
	CalendarActionWriteOnlineMeetings
	// CalendarActionWriteRecurringEvents creates recurring events and edits or
	// deletes a recurring series or one of its occurrences. It adds to, and
	// never replaces, the create, update, and delete actions.
	CalendarActionWriteRecurringEvents
	// CalendarActionWriteMeetingInvites adds attendees to events, which sends
	// invitations and updates to other people, and reads and answers meeting
	// invitations. It adds to, and never replaces, the create, update, and
	// delete actions.
	CalendarActionWriteMeetingInvites
)

func (a CalendarAction) String() string {
	switch a {
	case CalendarActionViewEvents:
		return "ViewEvents"
	case CalendarActionCreateEvent:
		return "CreateEvent"
	case CalendarActionUpdateEvent:
		return "UpdateEvent"
	case CalendarActionDeleteEvent:
		return "DeleteEvent"
	case CalendarActionWriteAllDayEvents:
		return "WriteAllDayEvents"
	case CalendarActionWriteEventReminders:
		return "WriteEventReminders"
	case CalendarActionWriteOnlineMeetings:
		return "WriteOnlineMeetings"
	case CalendarActionWriteRecurringEvents:
		return "WriteRecurringEvents"
	case CalendarActionWriteMeetingInvites:
		return "WriteMeetingInvites"
	default:
		return fmt.Sprintf("CalendarAction(%d)", int(a))
	}
}

func (a CalendarAction) valid() bool {
	return a >= CalendarActionViewEvents && a <= CalendarActionWriteMeetingInvites
}

func (a CalendarAction) isWrite() bool {
	return a == CalendarActionCreateEvent || a == CalendarActionUpdateEvent ||
		a == CalendarActionDeleteEvent || a == CalendarActionWriteAllDayEvents ||
		a == CalendarActionWriteEventReminders || a == CalendarActionWriteOnlineMeetings ||
		a == CalendarActionWriteRecurringEvents || a == CalendarActionWriteMeetingInvites
}

// CalendarCapabilities is the set of calendar operations an account's provider supports.
//
// The zero value is empty: calendar data is unavailable. Any write action also
// includes CalendarActionViewEvents.
type CalendarCapabilities struct{ actions uint16 }

// NewCalendarCapabilities creates a set from the actions a provider supports.
//
// A write action also adds CalendarActionViewEvents. Actions outside the
// defined set are ignored.
func NewCalendarCapabilities(actions ...CalendarAction) CalendarCapabilities {
	var capabilities CalendarCapabilities
	for _, action := range actions {
		if !action.valid() {
			continue
		}
		capabilities.actions |= 1 << action
		if action.isWrite() {
			capabilities.actions |= 1 << CalendarActionViewEvents
		}
	}
	return capabilities
}

// ViewOnlyCalendarCapabilities returns a set that can view events without changing them.
func ViewOnlyCalendarCapabilities() CalendarCapabilities {
	return NewCalendarCapabilities(CalendarActionViewEvents)
}

// FullCalendarCapabilities returns every calendar action.
func FullCalendarCapabilities() CalendarCapabilities {
	return NewCalendarCapabilities(
		CalendarActionViewEvents,
		CalendarActionCreateEvent,
		CalendarActionUpdateEvent,
		CalendarActionDeleteEvent,
		CalendarActionWriteAllDayEvents,
		CalendarActionWriteEventReminders,
		CalendarActionWriteOnlineMeetings,
		CalendarActionWriteRecurringEvents,
		CalendarActionWriteMeetingInvites,
	)
}

// TimedCalendarCapabilities returns every calendar action except writing
// all-day events, reminders, online meetings, recurring events, and meeting
// invites, for providers that only
// write timed events.
func TimedCalendarCapabilities() CalendarCapabilities {
	return NewCalendarCapabilities(
		CalendarActionViewEvents,
		CalendarActionCreateEvent,
		CalendarActionUpdateEvent,
		CalendarActionDeleteEvent,
	)
}

// Supports reports whether the provider supports action.
func (c CalendarCapabilities) Supports(action CalendarAction) bool {
	return action.valid() && c.actions&(1<<action) != 0
}

// IsReadOnly reports whether the provider supports viewing events without any writes.
func (c CalendarCapabilities) IsReadOnly() bool {
	return c.actions == 1<<CalendarActionViewEvents
}

func (c CalendarCapabilities) String() string {
	var supported []CalendarAction
	for action := CalendarActionViewEvents; action <= CalendarActionWriteMeetingInvites; action++ {
		if c.Supports(action) {
			supported = append(supported, action)
		}
	}
	return fmt.Sprintf("CalendarCapabilities%v", supported)
}

// Capabilities is the mail and calendar actions a connected account supports.
type Capabilities struct {
	mail                  MailCapabilities
	calendar              CalendarCapabilities
	writePermissionReview bool
}

// NewCapabilities creates capabilities for the supported mail and calendar actions,
// without the write permission review.
func NewCapabilities(mail MailCapabilities, calendar CalendarCapabilities) Capabilities {
	return Capabilities{mail: mail, calendar: calendar}
}

// ReadOnlyMailCapabilities returns read-only mail capabilities with no calendar access.
func ReadOnlyMailCapabilities() Capabilities {
	return NewCapabilities(MailCapabilities{}, CalendarCapabilities{})
}

// FullAccessCapabilities returns every current mail and calendar action and
// enables the write permission review.
func FullAccessCapabilities() Capabilities {
	return NewCapabilities(FullMailCapabilities(), FullCalendarCapabilities()).WithWritePermissionReview()
}

// WithWritePermissionReview returns a copy that enables the Microsoft Graph
// incremental-consent review flow, which covers both the mail and the calendar
// write scopes.
func (c Capabilities) WithWritePermissionReview() Capabilities {
	c.writePermissionReview = true
	return c
}

// CanReviewWritePermission reports whether the account can review Microsoft
// Graph write permission through incremental consent. One account-level review
// covers the mail and the calendar write scopes.
func (c Capabilities) CanReviewWritePermission() bool { return c.writePermissionReview }

// Mail returns the supported mail actions.
func (c Capabilities) Mail() MailCapabilities { return c.mail }

// Calendar returns the supported calendar actions.
func (c Capabilities) Calendar() CalendarCapabilities { return c.calendar }

func (c Capabilities) String() string {
	return fmt.Sprintf(
		"Capabilities{mail: %v, calendar: %v, write_permission_review: %t}",
		c.mail,
		c.calendar,
		c.writePermissionReview,
	)
}
