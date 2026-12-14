package wire

import (
	"bytes"
	"encoding/base64"
	"encoding/xml"
	"errors"
	"fmt"
	"strconv"
	"time"
)

// FlagStatus is a message follow-up state.
type FlagStatus int

// Follow-up states.
const (
	NotFlagged FlagStatus = iota + 1
	Flagged
	FlagComplete
)

// ItemUpdate is a SetItemField, AppendToItemField, or DeleteItemField.
type ItemUpdate interface {
	choice
	isItemUpdate()
}

// SetItemField sets Path to the matching value inside Item, an element with
// a types-namespace XMLName such as <t:Message> or <t:CalendarItem>.
type SetItemField struct {
	Path Path
	Item any
}

func (SetItemField) elementName() string { return "SetItemField" }
func (SetItemField) isItemUpdate()       {}

// MarshalXML implements xml.Marshaler.
func (s SetItemField) MarshalXML(e *xml.Encoder, start xml.StartElement) error {
	if err := e.EncodeToken(start); err != nil {
		return err
	}
	if err := e.EncodeElement(s.Path, xml.StartElement{Name: typesName(s.Path.elementName())}); err != nil {
		return err
	}
	if err := e.Encode(s.Item); err != nil {
		return err
	}
	return e.EncodeToken(start.End())
}

// DeleteItemField clears Path.
type DeleteItemField struct {
	Path Path
}

func (DeleteItemField) elementName() string { return "DeleteItemField" }
func (DeleteItemField) isItemUpdate()       {}

// MarshalXML implements xml.Marshaler.
func (d DeleteItemField) MarshalXML(e *xml.Encoder, start xml.StartElement) error {
	return encodeChoices(e, start, []Path{d.Path})
}

// ItemChange is one <t:ItemChange> of an UpdateItem request.
type ItemChange struct {
	ID      BaseItemID
	Updates []ItemUpdate
}

// MarshalXML implements xml.Marshaler.
func (c ItemChange) MarshalXML(e *xml.Encoder, start xml.StartElement) error {
	if err := e.EncodeToken(start); err != nil {
		return err
	}
	if err := e.EncodeElement(c.ID, xml.StartElement{Name: typesName(c.ID.elementName())}); err != nil {
		return err
	}
	if err := encodeChoices(e, xml.StartElement{Name: typesName("Updates")}, c.Updates); err != nil {
		return err
	}
	return e.EncodeToken(start.End())
}

// UpdateItem applies item changes.
type UpdateItem struct {
	Changes []ItemChange
	// ConflictResolution is AlwaysOverwrite, AutoResolve, or NeverOverwrite.
	ConflictResolution string
	// MessageDisposition is required for message-derived items (SaveOnly).
	MessageDisposition string
	// SendMeetingInvitationsOrCancellations is required for calendar items.
	SendMeetingInvitationsOrCancellations string
	// SuppressReadReceipts requires Exchange 2013 SP1.
	SuppressReadReceipts bool
	timeZoneID           string
}

type updateItemBody struct {
	XMLName              xml.Name `xml:"http://schemas.microsoft.com/exchange/services/2006/messages UpdateItem"`
	MessageDisposition   string   `xml:"MessageDisposition,attr,omitempty"`
	ConflictResolution   string   `xml:"ConflictResolution,attr"`
	SendMeeting          string   `xml:"SendMeetingInvitationsOrCancellations,attr,omitempty"`
	SuppressReadReceipts bool     `xml:"SuppressReadReceipts,attr,omitempty"`
	Changes              struct {
		Items []ItemChange `xml:"http://schemas.microsoft.com/exchange/services/2006/types ItemChange"`
	} `xml:"ItemChanges"`
}

func (UpdateItem) Action() string { return "UpdateItem" }

// MinVersion implements [Operation].
func (op UpdateItem) MinVersion() Version {
	if op.SuppressReadReceipts {
		return Exchange2013SP1
	}
	return Exchange2007SP1
}

func (UpdateItem) ReadOnly() bool { return false }

// TimeZoneID implements [TimeZoned] for calendar updates.
func (op UpdateItem) TimeZoneID() string { return op.timeZoneID }

// Body implements [Operation].
func (op UpdateItem) Body(Version) (any, error) {
	if len(op.Changes) == 0 || op.ConflictResolution == "" {
		return nil, errors.New("UpdateItem: changes and conflict resolution are required")
	}
	for _, c := range op.Changes {
		if c.ID == nil || len(c.Updates) == 0 {
			return nil, errors.New("UpdateItem: every change needs an id and updates")
		}
	}
	body := updateItemBody{
		MessageDisposition:   op.MessageDisposition,
		ConflictResolution:   op.ConflictResolution,
		SendMeeting:          op.SendMeetingInvitationsOrCancellations,
		SuppressReadReceipts: op.SuppressReadReceipts,
	}
	body.Changes.Items = op.Changes
	return body, nil
}

type messageIsRead struct {
	XMLName xml.Name `xml:"http://schemas.microsoft.com/exchange/services/2006/types Message"`
	IsRead  bool     `xml:"IsRead"`
}

type messageProperty struct {
	XMLName  xml.Name         `xml:"http://schemas.microsoft.com/exchange/services/2006/types Message"`
	Property ExtendedProperty `xml:"ExtendedProperty"`
}

// MarkRead builds a batched read-state UpdateItem (SaveOnly,
// AlwaysOverwrite). Marking read at Exchange 2013 SP1+ suppresses read
// receipts; older servers need [SuppressReadReceipts] first for items whose
// [Item.ReadReceiptPending] is true.
func MarkRead(ids []BaseItemID, read bool, v Version) UpdateItem {
	changes := make([]ItemChange, 0, len(ids))
	for _, id := range ids {
		changes = append(changes, ItemChange{ID: id, Updates: []ItemUpdate{
			SetItemField{Path: FieldURI{FieldURI: "message:IsRead"}, Item: messageIsRead{IsRead: read}},
		}})
	}
	return UpdateItem{
		Changes:              changes,
		ConflictResolution:   "AlwaysOverwrite",
		MessageDisposition:   "SaveOnly",
		SuppressReadReceipts: read && v >= Exchange2013SP1,
	}
}

// SetFollowUpFlag builds one batched UpdateItem for MAPI follow-up flags:
// PidTagFlagStatus 2 (flagged) or 1 (complete, with completion time and
// task properties), and DeleteItemField for NotFlagged.
func SetFollowUpFlag(ids []BaseItemID, status FlagStatus, now time.Time) (UpdateItem, error) {
	updates, err := followUpUpdates(status, now)
	if err != nil {
		return UpdateItem{}, err
	}
	changes := make([]ItemChange, 0, len(ids))
	for _, id := range ids {
		changes = append(changes, ItemChange{ID: id, Updates: updates})
	}
	return UpdateItem{Changes: changes, ConflictResolution: "AlwaysOverwrite", MessageDisposition: "SaveOnly"}, nil
}

func followUpUpdates(status FlagStatus, now time.Time) ([]ItemUpdate, error) {
	set := func(uri ExtendedFieldURI, value string) ItemUpdate {
		return SetItemField{Path: uri, Item: messageProperty{Property: ExtendedProperty{FieldURI: uri, Value: value}}}
	}
	switch status {
	case Flagged:
		return []ItemUpdate{
			set(FlagStatusProperty, "2"),
			set(ToDoItemFlagsProperty, "1"),
			set(FlagRequestProperty, "Follow up"),
			DeleteItemField{Path: FlagCompleteTimeProperty},
		}, nil
	case FlagComplete:
		return []ItemUpdate{
			set(FlagStatusProperty, "1"),
			set(FlagCompleteTimeProperty, FormatDateTime(now)),
			set(TaskStatusProperty, "2"),
			set(PercentCompleteProperty, "1"),
			set(TaskCompleteProperty, "true"),
		}, nil
	case NotFlagged:
		return []ItemUpdate{
			DeleteItemField{Path: FlagStatusProperty},
			DeleteItemField{Path: ToDoItemFlagsProperty},
			DeleteItemField{Path: FlagRequestProperty},
			DeleteItemField{Path: FlagCompleteTimeProperty},
		}, nil
	default:
		return nil, fmt.Errorf("unknown follow-up status %d", status)
	}
}

// SuppressReadReceipts sends <t:SuppressReadReceipt> for items whose read
// receipt is pending, before marking them read on pre-2013 SP1 servers.
type SuppressReadReceipts struct {
	IDs []ItemID
}

type suppressReadReceiptBody struct {
	XMLName     xml.Name `xml:"http://schemas.microsoft.com/exchange/services/2006/messages CreateItem"`
	Disposition string   `xml:"MessageDisposition,attr"`
	Items       struct {
		Receipts []suppressReadReceipt `xml:"http://schemas.microsoft.com/exchange/services/2006/types SuppressReadReceipt"`
	} `xml:"Items"`
}

type suppressReadReceipt struct {
	Reference ItemID `xml:"ReferenceItemId"`
}

func (SuppressReadReceipts) Action() string      { return "CreateItem" }
func (SuppressReadReceipts) MinVersion() Version { return Exchange2007SP1 }
func (SuppressReadReceipts) ReadOnly() bool      { return false }

// Body implements [Operation].
func (op SuppressReadReceipts) Body(Version) (any, error) {
	if len(op.IDs) == 0 {
		return nil, errors.New("SuppressReadReceipts: no items")
	}
	body := suppressReadReceiptBody{Disposition: "SaveOnly"}
	for _, id := range op.IDs {
		body.Items.Receipts = append(body.Items.Receipts, suppressReadReceipt{Reference: id})
	}
	return body, nil
}

// MoveItem moves items; new IDs are requested on Exchange 2010 SP1+. On
// older servers the response omits them and the destination must be synced.
type MoveItem struct {
	Destination BaseFolderID
	IDs         ItemIDs
}

// CopyItem copies items with the same version rules as [MoveItem].
type CopyItem struct {
	Destination BaseFolderID
	IDs         ItemIDs
}

type transferItemBody struct {
	XMLName          xml.Name
	Destination      TargetFolder `xml:"ToFolderId"`
	ItemIDs          ItemIDs      `xml:"ItemIds"`
	ReturnNewItemIDs bool         `xml:"ReturnNewItemIds,omitempty"`
}

func transferBody(action string, destination BaseFolderID, ids ItemIDs, v Version) (any, error) {
	if destination == nil || len(ids) == 0 {
		return nil, fmt.Errorf("%s: destination and items are required", action)
	}
	return transferItemBody{
		XMLName:          xml.Name{Space: NSMessages, Local: action},
		Destination:      TargetFolder{ID: withoutChangeKey(destination)},
		ItemIDs:          ids,
		ReturnNewItemIDs: v >= Exchange2010SP1,
	}, nil
}

func (MoveItem) Action() string      { return "MoveItem" }
func (MoveItem) MinVersion() Version { return Exchange2007SP1 }
func (MoveItem) ReadOnly() bool      { return false }

// Body implements [Operation].
func (op MoveItem) Body(v Version) (any, error) {
	return transferBody("MoveItem", op.Destination, op.IDs, v)
}

func (CopyItem) Action() string      { return "CopyItem" }
func (CopyItem) MinVersion() Version { return Exchange2007SP1 }
func (CopyItem) ReadOnly() bool      { return false }

// Body implements [Operation].
func (op CopyItem) Body(v Version) (any, error) {
	return transferBody("CopyItem", op.Destination, op.IDs, v)
}

// DeleteItem deletes items without sending meeting cancellations, across
// all task occurrences, suppressing read receipts on Exchange 2013+.
type DeleteItem struct {
	Type DeleteType
	IDs  ItemIDs
}

type deleteItemBody struct {
	XMLName              xml.Name   `xml:"http://schemas.microsoft.com/exchange/services/2006/messages DeleteItem"`
	Type                 DeleteType `xml:"DeleteType,attr"`
	SendCancellations    string     `xml:"SendMeetingCancellations,attr"`
	AffectedOccurrences  string     `xml:"AffectedTaskOccurrences,attr"`
	SuppressReadReceipts bool       `xml:"SuppressReadReceipts,attr,omitempty"`
	ItemIDs              ItemIDs    `xml:"ItemIds"`
}

func (DeleteItem) Action() string      { return "DeleteItem" }
func (DeleteItem) MinVersion() Version { return Exchange2007SP1 }
func (DeleteItem) ReadOnly() bool      { return false }

// Body implements [Operation].
func (op DeleteItem) Body(v Version) (any, error) {
	if op.Type == "" || len(op.IDs) == 0 {
		return nil, errors.New("DeleteItem: delete type and items are required")
	}
	return deleteItemBody{
		Type:                 op.Type,
		SendCancellations:    "SendToNone",
		AffectedOccurrences:  "AllOccurrences",
		SuppressReadReceipts: v >= Exchange2013,
		ItemIDs:              op.IDs,
	}, nil
}

// DeleteOutcome returns the per-item result of DeleteItem, treating
// ErrorItemNotFound as idempotent success.
func DeleteOutcome(m ResponseMessage) error {
	if m.Class == ClassError && m.Code == CodeItemNotFound {
		return nil
	}
	return m.Err()
}

// MarkAsJunk marks or unmarks items as junk, optionally moving them
// (Exchange 2013+; older servers fall back to [MoveItem]).
type MarkAsJunk struct {
	IsJunk bool
	Move   bool
	IDs    ItemIDs
}

type markAsJunkBody struct {
	XMLName xml.Name `xml:"http://schemas.microsoft.com/exchange/services/2006/messages MarkAsJunk"`
	IsJunk  bool     `xml:"IsJunk,attr"`
	Move    bool     `xml:"MoveItem,attr"`
	ItemIDs ItemIDs  `xml:"ItemIds"`
}

func (MarkAsJunk) Action() string      { return "MarkAsJunk" }
func (MarkAsJunk) MinVersion() Version { return Exchange2013 }
func (MarkAsJunk) ReadOnly() bool      { return false }

// Body implements [Operation].
func (op MarkAsJunk) Body(Version) (any, error) {
	if len(op.IDs) == 0 {
		return nil, errors.New("MarkAsJunk: no items")
	}
	return markAsJunkBody{IsJunk: op.IsJunk, Move: op.Move, ItemIDs: op.IDs}, nil
}

// MarkAsJunkResponse decodes MarkAsJunk; MovedItemID is optional.
type MarkAsJunkResponse struct {
	Messages List[MarkAsJunkMessage] `xml:"ResponseMessages"`
}

// MarkAsJunkMessage is one MarkAsJunkResponseMessage.
type MarkAsJunkMessage struct {
	ResponseMessage
	MovedItemID *ItemID `xml:"MovedItemId"`
}

// MarkAllItemsAsRead sets the read state of every item in folders
// (Exchange 2013+).
type MarkAllItemsAsRead struct {
	Read    bool
	Folders FolderIDs
}

type markAllItemsAsReadBody struct {
	XMLName              xml.Name  `xml:"http://schemas.microsoft.com/exchange/services/2006/messages MarkAllItemsAsRead"`
	ReadFlag             bool      `xml:"ReadFlag"`
	SuppressReadReceipts bool      `xml:"SuppressReadReceipts"`
	FolderIDs            FolderIDs `xml:"FolderIds"`
}

func (MarkAllItemsAsRead) Action() string      { return "MarkAllItemsAsRead" }
func (MarkAllItemsAsRead) MinVersion() Version { return Exchange2013 }
func (MarkAllItemsAsRead) ReadOnly() bool      { return false }

// Body implements [Operation].
func (op MarkAllItemsAsRead) Body(Version) (any, error) {
	if len(op.Folders) == 0 {
		return nil, errors.New("MarkAllItemsAsRead: no folders")
	}
	return markAllItemsAsReadBody{ReadFlag: op.Read, SuppressReadReceipts: true, FolderIDs: op.Folders}, nil
}

// MessageDisposition selects whether CreateItem saves, sends, or both.
type MessageDisposition string

// Message dispositions.
const (
	SaveOnly        MessageDisposition = "SaveOnly"
	SendOnly        MessageDisposition = "SendOnly"
	SendAndSaveCopy MessageDisposition = "SendAndSaveCopy"
)

// CreateMimeMessage sends or saves an RFC 5322 message. Any Bcc header is
// stripped from MIME and the recipients travel in BccRecipients instead.
type CreateMimeMessage struct {
	Disposition MessageDisposition
	// SavedFolder is required for SaveOnly/SendAndSaveCopy and forbidden for
	// SendOnly; it is sent without ChangeKey.
	SavedFolder BaseFolderID
	MIME        []byte
	Bcc         []Mailbox
	// ExtraProperties are written to the created item after PidTagMessageFlags.
	ExtraProperties []ExtendedProperty
}

type createMimeBody struct {
	XMLName     xml.Name           `xml:"http://schemas.microsoft.com/exchange/services/2006/messages CreateItem"`
	Disposition MessageDisposition `xml:"MessageDisposition,attr"`
	SavedFolder *TargetFolder      `xml:"SavedItemFolderId,omitempty"`
	Items       struct {
		Message mimeMessage `xml:"http://schemas.microsoft.com/exchange/services/2006/types Message"`
	} `xml:"Items"`
}

type mimeMessage struct {
	MimeContent   MimeContent        `xml:"MimeContent"`
	Properties    []ExtendedProperty `xml:"ExtendedProperty,omitempty"`
	BccRecipients []Mailbox          `xml:"BccRecipients>Mailbox,omitempty"`
}

func (CreateMimeMessage) Action() string      { return "CreateItem" }
func (CreateMimeMessage) MinVersion() Version { return Exchange2007SP1 }
func (CreateMimeMessage) ReadOnly() bool      { return false }

// Body implements [Operation].
func (op CreateMimeMessage) Body(Version) (any, error) {
	if len(op.MIME) == 0 {
		return nil, errors.New("CreateItem: empty mime content")
	}
	if (op.Disposition == SendOnly) != (op.SavedFolder == nil) {
		return nil, fmt.Errorf("CreateItem: %s requires SavedFolder iff a copy is saved", op.Disposition)
	}
	body := createMimeBody{Disposition: op.Disposition}
	if op.SavedFolder != nil {
		body.SavedFolder = &TargetFolder{ID: withoutChangeKey(op.SavedFolder)}
	}
	body.Items.Message = mimeMessage{
		MimeContent:   MimeContent{CharacterSet: "UTF-8", Content: base64.StdEncoding.EncodeToString(stripBccHeader(op.MIME))},
		BccRecipients: op.Bcc,
	}
	switch op.Disposition {
	case SaveOnly:
		body.Items.Message.Properties = []ExtendedProperty{messageFlags(MessageFlagRead | MessageFlagUnsent)}
	case SendAndSaveCopy:
		body.Items.Message.Properties = []ExtendedProperty{messageFlags(MessageFlagRead)}
	case SendOnly:
	default:
		return nil, fmt.Errorf("CreateItem: unknown disposition %q", op.Disposition)
	}
	body.Items.Message.Properties = append(body.Items.Message.Properties, op.ExtraProperties...)
	return body, nil
}

func messageFlags(flags int) ExtendedProperty {
	return ExtendedProperty{FieldURI: MessageFlagsProperty, Value: strconv.Itoa(flags)}
}

// stripBccHeader removes every Bcc header (with folded continuation lines)
// from the RFC 5322 header block.
func stripBccHeader(mime []byte) []byte {
	headerEnd := bytes.Index(mime, []byte("\r\n\r\n"))
	separator := []byte("\r\n")
	if headerEnd < 0 {
		headerEnd = bytes.Index(mime, []byte("\n\n"))
		separator = []byte("\n")
	}
	if headerEnd < 0 {
		return mime
	}
	lines := bytes.SplitAfter(mime[:headerEnd+len(separator)], separator)
	kept := make([]byte, 0, len(mime))
	inBcc := false
	for _, line := range lines {
		continuation := len(line) > 0 && (line[0] == ' ' || line[0] == '\t')
		if !continuation {
			inBcc = len(line) >= 4 && bytes.EqualFold(line[:4], []byte("bcc:"))
		}
		if !inBcc {
			kept = append(kept, line...)
		}
	}
	return append(kept, mime[headerEnd+len(separator):]...)
}

// SendItem sends an existing saved draft item and optionally saves a copy to
// SavedFolder (without ChangeKey).
type SendItem struct {
	IDs              ItemIDs
	SaveItemToFolder bool
	SavedFolder      BaseFolderID
}

type sendItemBody struct {
	XMLName          xml.Name      `xml:"http://schemas.microsoft.com/exchange/services/2006/messages SendItem"`
	SaveItemToFolder bool          `xml:"SaveItemToFolder,attr"`
	ItemIDs          ItemIDs       `xml:"ItemIds"`
	SavedFolder      *TargetFolder `xml:"SavedItemFolderId,omitempty"`
}

func (SendItem) Action() string      { return "SendItem" }
func (SendItem) MinVersion() Version { return Exchange2007SP1 }
func (SendItem) ReadOnly() bool      { return false }

// Body implements [Operation].
func (op SendItem) Body(Version) (any, error) {
	if len(op.IDs) == 0 {
		return nil, errors.New("SendItem: no items")
	}
	if op.SaveItemToFolder && op.SavedFolder == nil {
		return nil, errors.New("SendItem: SavedFolder required when SaveItemToFolder is true")
	}
	body := sendItemBody{
		SaveItemToFolder: op.SaveItemToFolder,
		ItemIDs:          op.IDs,
	}
	if op.SavedFolder != nil {
		body.SavedFolder = &TargetFolder{ID: withoutChangeKey(op.SavedFolder)}
	}
	return body, nil
}
