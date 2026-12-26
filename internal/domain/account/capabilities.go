// Package account holds the provider-independent identity and capabilities of
// one connected account.
package account

import (
	"fmt"

	"einfach-mail/internal/domain/mail"
	"einfach-mail/internal/domain/shared"
)

// MailAction is a mail operation an account's provider may support.
type MailAction int

const (
	MailActionSetReadState MailAction = iota + 1
	MailActionSetFollowUpFlagStatus
	MailActionSend
	MailActionReply
	MailActionReplyAll
	MailActionForward
	MailActionMove
	// MailActionDelete moves a message to Deleted Items.
	MailActionDelete
	MailActionSetJunkStatus
	MailActionCopy
	MailActionMarkFolderRead
	MailActionCreateFolder
	MailActionRenameFolder
	MailActionMoveFolder
	// MailActionSearchServer searches the server for mail the local cache does not
	// hold.
	MailActionSearchServer
	// MailActionPermanentDelete deletes a message from Deleted Items beyond
	// recovery.
	MailActionPermanentDelete
	// MailActionEmptyDeletedItems deletes every message of Deleted Items beyond
	// recovery. A provider may support it without MailActionPermanentDelete, or the
	// reverse.
	MailActionEmptyDeletedItems
	// MailActionSetInferenceClassification moves a message between the Focused and
	// Other Inbox views, and sets how the sender's future messages are classified.
	MailActionSetInferenceClassification
	// MailActionSetCategories replaces the categories on a message. It also covers
	// reading the category catalog.
	MailActionSetCategories
	// MailActionSendFromAlias sends from one of the account's verified aliases. It
	// adds to the send, reply, reply-all, and forward actions and replaces none.
	MailActionSendFromAlias
	// MailActionReadContacts reads contacts for recipient suggestions.
	MailActionReadContacts
	// MailActionSaveDraft saves, edits, discards, and sends a draft in the server's
	// Drafts folder. Sending it also needs MailActionSend.
	MailActionSaveDraft
	// MailActionSendAttachments attaches files to a new message, a reply, a reply to all and a
	// forward. Sending it also needs the action for the message kind.
	MailActionSendAttachments
	// MailActionSendHTML sends a sanitized HTML body instead of plain text. Sending
	// it also needs the action for the message kind.
	MailActionSendHTML
	// MailActionDeleteFolder moves a folder, with its messages and subfolders, to
	// Deleted Items.
	MailActionDeleteFolder
	// MailActionEmptyFolder moves a folder's direct messages to Deleted Items and
	// leaves its subfolders.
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
// A move into Deleted Items is the delete write. Every other move, Archive
// included, needs MailActionMove. None means an unresolved or ordinary folder.
func MailActionForMoveTo(kind shared.Option[mail.FolderKind]) MailAction {
	if value, ok := kind.Get(); ok && value == mail.FolderKindDeletedItems {
		return MailActionDelete
	}
	return MailActionMove
}

// MailCapabilities is a set of mail actions. The zero value is read-only.
type MailCapabilities struct{ actions uint32 }

// NewMailCapabilities ignores undefined actions.
func NewMailCapabilities(actions ...MailAction) MailCapabilities {
	var capabilities MailCapabilities
	for _, action := range actions {
		if action.valid() {
			capabilities.actions |= 1 << action
		}
	}
	return capabilities
}

// FullMailCapabilities returns the mail actions the app implements.
//
// Reply-all, forward, server search, and folder create, rename, move, delete,
// and empty stay disabled until a provider declares them.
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

func (c MailCapabilities) Supports(action MailAction) bool {
	return action.valid() && c.actions&(1<<action) != 0
}

// IsReadOnly reports whether the set has no write actions. Server search and
// reading contacts are reads.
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
	CalendarActionViewEvents CalendarAction = iota + 1
	CalendarActionCreateEvent
	CalendarActionUpdateEvent
	CalendarActionDeleteEvent
	// CalendarActionWriteAllDayEvents also covers converting between timed and
	// all-day events. It and the other Write actions below add to the create,
	// update, and delete actions and replace none.
	CalendarActionWriteAllDayEvents
	CalendarActionWriteEventReminders
	CalendarActionWriteOnlineMeetings
	CalendarActionWriteRecurringEvents
	// CalendarActionWriteMeetingInvites adds attendees, which sends invitations and
	// updates to other people. It also reads and answers meeting invitations.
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

// CalendarCapabilities is a set of calendar actions. The zero value means
// calendar data is unavailable.
type CalendarCapabilities struct{ actions uint16 }

// NewCalendarCapabilities adds CalendarActionViewEvents to any write action and
// ignores undefined actions.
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

func ViewOnlyCalendarCapabilities() CalendarCapabilities {
	return NewCalendarCapabilities(CalendarActionViewEvents)
}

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

// TimedCalendarCapabilities is for providers that only write timed events.
func TimedCalendarCapabilities() CalendarCapabilities {
	return NewCalendarCapabilities(
		CalendarActionViewEvents,
		CalendarActionCreateEvent,
		CalendarActionUpdateEvent,
		CalendarActionDeleteEvent,
	)
}

func (c CalendarCapabilities) Supports(action CalendarAction) bool {
	return action.valid() && c.actions&(1<<action) != 0
}

// IsReadOnly is false for the empty set: read-only means events are visible.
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

type Capabilities struct {
	mail                  MailCapabilities
	calendar              CalendarCapabilities
	writePermissionReview bool
}

// NewCapabilities leaves the write permission review off.
func NewCapabilities(mail MailCapabilities, calendar CalendarCapabilities) Capabilities {
	return Capabilities{mail: mail, calendar: calendar}
}

func ReadOnlyMailCapabilities() Capabilities {
	return NewCapabilities(MailCapabilities{}, CalendarCapabilities{})
}

func FullAccessCapabilities() Capabilities {
	return NewCapabilities(FullMailCapabilities(), FullCalendarCapabilities()).WithWritePermissionReview()
}

// WithWritePermissionReview enables Microsoft Graph's incremental-consent
// review. One review covers the mail and calendar write scopes.
func (c Capabilities) WithWritePermissionReview() Capabilities {
	c.writePermissionReview = true
	return c
}

func (c Capabilities) CanReviewWritePermission() bool { return c.writePermissionReview }

func (c Capabilities) Mail() MailCapabilities { return c.mail }

func (c Capabilities) Calendar() CalendarCapabilities { return c.calendar }

func (c Capabilities) String() string {
	return fmt.Sprintf(
		"Capabilities{mail: %v, calendar: %v, write_permission_review: %t}",
		c.mail,
		c.calendar,
		c.writePermissionReview,
	)
}
