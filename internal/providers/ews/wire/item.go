package wire

import (
	"encoding/base64"
	"encoding/xml"
	"errors"
	"fmt"
	"strconv"
	"strings"
	"time"
)

// MAPI properties used by mail sync and writes.
var (
	FlagStatusProperty           = TaggedProperty(0x1090, "Integer")
	FlagCompleteTimeProperty     = TaggedProperty(0x1091, "SystemTime")
	MessageFlagsProperty         = TaggedProperty(0x0E07, "Integer")
	ToDoItemFlagsProperty        = TaggedProperty(0x0E2B, "Integer")
	LastModificationTimeProperty = TaggedProperty(0x3008, "SystemTime")
	FlagRequestProperty          = ExtendedFieldURI{DistinguishedPropertySetID: "Common", PropertyID: 0x8530, PropertyType: "String"}
	TaskStatusProperty           = ExtendedFieldURI{DistinguishedPropertySetID: "Task", PropertyID: 0x8101, PropertyType: "Integer"}
	PercentCompleteProperty      = ExtendedFieldURI{DistinguishedPropertySetID: "Task", PropertyID: 0x8102, PropertyType: "Double"}
	TaskCompleteProperty         = ExtendedFieldURI{DistinguishedPropertySetID: "Task", PropertyID: 0x811C, PropertyType: "Boolean"}
)

// PidTagMessageFlags bits.
const (
	MessageFlagRead      = 0x0001
	MessageFlagUnsent    = 0x0008
	MessageFlagRNPending = 0x0100
)

// MaxGetItemBatch bounds item IDs per GetItem request.
const MaxGetItemBatch = 50

// Item is a decoded item element: Message, MeetingRequest, MeetingResponse,
// MeetingCancellation, MeetingMessage, PostItem, CalendarItem, Contact, or
// Item. Absent booleans decode as false; absent bodies as nil.
type Item struct {
	XMLName            xml.Name
	MimeContent        *MimeContent       `xml:"MimeContent"`
	ItemID             ItemID             `xml:"ItemId"`
	ParentFolderID     *FolderID          `xml:"ParentFolderId"`
	ItemClass          string             `xml:"ItemClass"`
	Subject            string             `xml:"Subject"`
	Body               *Body              `xml:"Body"`
	Attachments        List[Attachment]   `xml:"Attachments"`
	DateTimeReceived   *DateTime          `xml:"DateTimeReceived"`
	Size               int                `xml:"Size"`
	Importance         string             `xml:"Importance"`
	IsDraft            bool               `xml:"IsDraft"`
	DateTimeSent       *DateTime          `xml:"DateTimeSent"`
	DateTimeCreated    *DateTime          `xml:"DateTimeCreated"`
	HasAttachments     OptionalBool       `xml:"HasAttachments"`
	ExtendedProperties ExtendedProperties `xml:"ExtendedProperty"`
	LastModifiedTime   *DateTime          `xml:"LastModifiedTime"`
	Preview            string             `xml:"Preview"`
	Flag               *Flag              `xml:"Flag"`
	MessageFields
	CalendarFields
	ContactFields
}

// OptionalBool is an xs:boolean element that may be absent or invalid.
//
// Exchange data is untrusted, so only the xs:boolean forms "true", "false",
// "1" and "0" (whitespace trimmed) are known. Anything else decodes as unknown
// without failing the response, and unknown is never true.
type OptionalBool struct {
	value bool
	known bool
}

// UnmarshalXML implements [xml.Unmarshaler].
func (b *OptionalBool) UnmarshalXML(d *xml.Decoder, start xml.StartElement) error {
	var text string
	if err := d.DecodeElement(&text, &start); err != nil {
		return err
	}
	switch strings.TrimSpace(text) {
	case "true", "1":
		*b = OptionalBool{value: true, known: true}
	case "false", "0":
		*b = OptionalBool{value: false, known: true}
	default:
		*b = OptionalBool{}
	}
	return nil
}

// Get returns the value and whether the server sent a valid one.
func (b OptionalBool) Get() (value, known bool) { return b.value, b.known }

// MessageFields are MessageType properties.
type MessageFields struct {
	Sender            *Recipient `xml:"Sender"`
	ToRecipients      []Mailbox  `xml:"ToRecipients>Mailbox"`
	CcRecipients      []Mailbox  `xml:"CcRecipients>Mailbox"`
	BccRecipients     []Mailbox  `xml:"BccRecipients>Mailbox"`
	From              *Recipient `xml:"From"`
	InternetMessageID string     `xml:"InternetMessageId"`
	IsRead            bool       `xml:"IsRead"`
	ReplyTo           []Mailbox  `xml:"ReplyTo>Mailbox"`
	References        string     `xml:"References"`
}

// Recipient wraps a single <t:Mailbox> (From, Sender, Organizer).
type Recipient struct {
	Mailbox Mailbox `xml:"Mailbox"`
}

// MimeContent is base64 RFC 5322 content.
type MimeContent struct {
	CharacterSet string `xml:"CharacterSet,attr,omitempty"`
	Content      string `xml:",chardata"`
}

// Decode returns the raw MIME bytes.
func (m MimeContent) Decode() ([]byte, error) {
	return decodeBase64("mime content", m.Content)
}

// decodeBase64 decodes element content that Exchange may wrap across lines.
func decodeBase64(what, content string) ([]byte, error) {
	raw, err := base64.StdEncoding.DecodeString(strings.Join(strings.Fields(content), ""))
	if err != nil {
		return nil, fmt.Errorf("decode %s: %w", what, err)
	}
	return raw, nil
}

// Body is an item body; an empty <t:Body/> decodes with empty Content.
type Body struct {
	Type        string `xml:"BodyType,attr"`
	IsTruncated bool   `xml:"IsTruncated,attr,omitempty"`
	Content     string `xml:",chardata"`
}

// Flag is the Exchange 2013+ item:Flag property.
type Flag struct {
	FlagStatus string `xml:"FlagStatus"`
}

// Kind is the item element name, e.g. "Message" or "CalendarItem".
func (it Item) Kind() string { return it.XMLName.Local }

// BodyText returns the body content, "" when absent or empty.
func (it Item) BodyText() string {
	if it.Body == nil {
		return ""
	}
	return it.Body.Content
}

// ReceivedAt falls back DateTimeReceived -> DateTimeSent -> DateTimeCreated
// -> LastModifiedTime (element or PidTagLastModificationTime) so drafts sync.
func (it Item) ReceivedAt() (time.Time, bool) {
	for _, candidate := range []*DateTime{it.DateTimeReceived, it.DateTimeSent, it.DateTimeCreated, it.LastModifiedTime} {
		if candidate != nil && !candidate.IsZero() {
			return candidate.Time, true
		}
	}
	if value, ok := it.ExtendedProperties.Lookup(LastModificationTimeProperty); ok {
		if t, err := ParseDateTime(value); err == nil {
			return t, true
		}
	}
	return time.Time{}, false
}

var mailClassPrefixes = []string{"IPM.NOTE", "IPM.SCHEDULE.MEETING", "REPORT.IPM.NOTE", "IPM.POST"}

// IsMailClass accepts IPM.Note*, IPM.Schedule.Meeting*, REPORT.IPM.Note*, and
// IPM.Post* item classes, case-insensitively.
func IsMailClass(itemClass string) bool {
	upper := strings.ToUpper(strings.TrimSpace(itemClass))
	for _, prefix := range mailClassPrefixes {
		if upper == prefix || strings.HasPrefix(upper, prefix+".") {
			return true
		}
	}
	return false
}

// MessageFlags returns PidTagMessageFlags when present.
func (it Item) MessageFlags() (int, bool) {
	return it.intProperty(MessageFlagsProperty)
}

// ReadReceiptPending reports RN_PENDING: marking the item read would send a
// read receipt unless suppressed.
func (it Item) ReadReceiptPending() bool {
	flags, ok := it.MessageFlags()
	return ok && flags&MessageFlagRNPending != 0
}

// FlagStatus returns the follow-up state from PidTagFlagStatus, falling back
// to the 2013+ Flag element.
func (it Item) FlagStatus() FlagStatus {
	if status, ok := it.intProperty(FlagStatusProperty); ok {
		switch status {
		case 2:
			return Flagged
		case 1:
			return FlagComplete
		}
		return NotFlagged
	}
	if it.Flag != nil {
		switch it.Flag.FlagStatus {
		case "Flagged":
			return Flagged
		case "Complete":
			return FlagComplete
		}
	}
	return NotFlagged
}

func (it Item) intProperty(uri ExtendedFieldURI) (int, bool) {
	value, ok := it.ExtendedProperties.Lookup(uri)
	if !ok {
		return 0, false
	}
	n, err := strconv.Atoi(strings.TrimSpace(value))
	return n, err == nil
}

// SMTPAddress returns the SMTP address, stripping an "SMTP:" prefix. It
// reports false for EX/SYSTEM routing (resolve those with [ResolveNames]).
func (m Mailbox) SMTPAddress() (string, bool) {
	address := StripSMTPPrefix(m.EmailAddress)
	routing := strings.ToUpper(strings.TrimSpace(m.RoutingType))
	if (routing != "" && routing != "SMTP") || !strings.Contains(address, "@") {
		return "", false
	}
	return address, true
}

// StripSMTPPrefix removes a case-insensitive "SMTP:" proxy prefix.
func StripSMTPPrefix(address string) string {
	address = strings.TrimSpace(address)
	if len(address) > 5 && strings.EqualFold(address[:5], "smtp:") {
		return address[5:]
	}
	return address
}

// ItemMessage is an ItemInfoResponseMessage (GetItem, CreateItem,
// UpdateItem, MoveItem, CopyItem).
type ItemMessage struct {
	ResponseMessage
	Items List[Item] `xml:"Items"`
}

// ItemResponse decodes item operation responses, one message per item.
type ItemResponse struct {
	Messages List[ItemMessage] `xml:"ResponseMessages"`
}

// ChunkItemIDs splits ids into batches of at most size (1..MaxGetItemBatch).
func ChunkItemIDs(ids ItemIDs, size int) []ItemIDs {
	size = min(max(size, 1), MaxGetItemBatch)
	chunks := make([]ItemIDs, 0, (len(ids)+size-1)/size)
	for start := 0; start < len(ids); start += size {
		chunks = append(chunks, ids[start:min(start+size, len(ids))])
	}
	return chunks
}

// SyncFolderItems requests item changes (IDs only) for one folder.
type SyncFolderItems struct {
	Folder    BaseFolderID
	SyncState string
	// MaxChanges defaults to 200 (1..512).
	MaxChanges int
}

type syncFolderItemsBody struct {
	XMLName    xml.Name     `xml:"http://schemas.microsoft.com/exchange/services/2006/messages SyncFolderItems"`
	ItemShape  ItemShape    `xml:"ItemShape"`
	Folder     TargetFolder `xml:"SyncFolderId"`
	SyncState  string       `xml:"SyncState,omitempty"`
	MaxChanges int          `xml:"MaxChangesReturned"`
	SyncScope  string       `xml:"SyncScope,omitempty"`
}

func (SyncFolderItems) Action() string      { return "SyncFolderItems" }
func (SyncFolderItems) MinVersion() Version { return Exchange2007SP1 }
func (SyncFolderItems) ReadOnly() bool      { return true }

// Body implements [Operation]. SyncScope is a 2010+ element.
func (op SyncFolderItems) Body(v Version) (any, error) {
	if op.Folder == nil {
		return nil, errors.New("SyncFolderItems: missing folder")
	}
	maxChanges := op.MaxChanges
	if maxChanges == 0 {
		maxChanges = 200
	}
	if maxChanges < 1 || maxChanges > 512 {
		return nil, fmt.Errorf("SyncFolderItems: MaxChanges %d outside 1..512", maxChanges)
	}
	body := syncFolderItemsBody{
		ItemShape:  ItemShape{BaseShape: ShapeIDOnly},
		Folder:     TargetFolder{ID: op.Folder},
		SyncState:  op.SyncState,
		MaxChanges: maxChanges,
	}
	if v >= Exchange2010 {
		body.SyncScope = "NormalItems"
	}
	return body, nil
}

// SyncFolderItemsResponse decodes the SyncFolderItems response.
type SyncFolderItemsResponse struct {
	Messages List[SyncFolderItemsMessage] `xml:"ResponseMessages"`
}

// SyncFolderItemsMessage is one page of item changes. A code of
// [CodeInvalidSyncStateData] means the caller must restart the sync.
type SyncFolderItemsMessage struct {
	ResponseMessage
	SyncState               string               `xml:"SyncState"`
	IncludesLastItemInRange bool                 `xml:"IncludesLastItemInRange"`
	Changes                 List[ItemSyncChange] `xml:"Changes"`
}

// ItemSyncChange is a Create, Update, Delete, or ReadFlagChange.
type ItemSyncChange struct {
	XMLName xml.Name
	ItemID  *ItemID `xml:"ItemId"`
	IsRead  bool    `xml:"IsRead"`
	Items   []Item  `xml:",any"`
}

// Kind returns the change kind.
func (c ItemSyncChange) Kind() ChangeKind { return ChangeKind(c.XMLName.Local) }

// ID returns the affected item ID for every change kind.
func (c ItemSyncChange) ID() (ItemID, bool) {
	if c.ItemID != nil {
		return *c.ItemID, true
	}
	if len(c.Items) > 0 {
		return c.Items[0].ItemID, true
	}
	return ItemID{}, false
}

// GetItem fetches items with an explicit shape.
type GetItem struct {
	IDs   ItemIDs
	Shape ItemShape
}

type getItemBody struct {
	XMLName   xml.Name  `xml:"http://schemas.microsoft.com/exchange/services/2006/messages GetItem"`
	ItemShape ItemShape `xml:"ItemShape"`
	ItemIDs   ItemIDs   `xml:"ItemIds"`
}

func (GetItem) Action() string      { return "GetItem" }
func (GetItem) MinVersion() Version { return Exchange2007SP1 }
func (GetItem) ReadOnly() bool      { return true }

// Body implements [Operation].
func (op GetItem) Body(Version) (any, error) {
	if len(op.IDs) == 0 || len(op.IDs) > MaxGetItemBatch {
		return nil, fmt.Errorf("GetItem: %d ids outside 1..%d", len(op.IDs), MaxGetItemBatch)
	}
	return getItemBody{ItemShape: op.Shape, ItemIDs: op.IDs}, nil
}

// GetMessageMetadata fetches list metadata. item:Preview and item:Flag are
// added only for Exchange 2013+.
type GetMessageMetadata struct {
	IDs ItemIDs
}

var messageMetadataPaths = Paths{
	FieldURI{FieldURI: "item:ItemClass"},
	FieldURI{FieldURI: "item:ParentFolderId"},
	FieldURI{FieldURI: "item:Subject"},
	FieldURI{FieldURI: "item:DateTimeReceived"},
	FieldURI{FieldURI: "item:DateTimeSent"},
	FieldURI{FieldURI: "item:DateTimeCreated"},
	FieldURI{FieldURI: "item:HasAttachments"},
	FieldURI{FieldURI: "item:Importance"},
	FieldURI{FieldURI: "item:IsDraft"},
	FieldURI{FieldURI: "item:Size"},
	FieldURI{FieldURI: "message:From"},
	FieldURI{FieldURI: "message:Sender"},
	FieldURI{FieldURI: "message:ToRecipients"},
	FieldURI{FieldURI: "message:CcRecipients"},
	FieldURI{FieldURI: "message:IsRead"},
	FieldURI{FieldURI: "message:InternetMessageId"},
	FlagStatusProperty,
	MessageFlagsProperty,
	LastModificationTimeProperty,
}

func (GetMessageMetadata) Action() string      { return "GetItem" }
func (GetMessageMetadata) MinVersion() Version { return Exchange2007SP1 }
func (GetMessageMetadata) ReadOnly() bool      { return true }

// Body implements [Operation].
func (op GetMessageMetadata) Body(v Version) (any, error) {
	paths := append(Paths{}, messageMetadataPaths...)
	if v >= Exchange2013 {
		paths = append(paths, FieldURI{FieldURI: "item:Preview"}, FieldURI{FieldURI: "item:Flag"})
	}
	return GetItem{IDs: op.IDs, Shape: ItemShape{BaseShape: ShapeIDOnly, AdditionalProperties: paths}}.Body(v)
}

// GetMimeContent fetches full RFC 5322 content (IdOnly + IncludeMimeContent).
type GetMimeContent struct {
	IDs ItemIDs
}

func (GetMimeContent) Action() string      { return "GetItem" }
func (GetMimeContent) MinVersion() Version { return Exchange2007SP1 }
func (GetMimeContent) ReadOnly() bool      { return true }

// Body implements [Operation].
func (op GetMimeContent) Body(v Version) (any, error) {
	return GetItem{IDs: op.IDs, Shape: ItemShape{BaseShape: ShapeIDOnly, IncludeMimeContent: true}}.Body(v)
}

// GetItemBody is the MIME fallback: BodyType=Best with body and attachments.
type GetItemBody struct {
	IDs ItemIDs
}

func (GetItemBody) Action() string      { return "GetItem" }
func (GetItemBody) MinVersion() Version { return Exchange2007SP1 }
func (GetItemBody) ReadOnly() bool      { return true }

// Body implements [Operation].
func (op GetItemBody) Body(v Version) (any, error) {
	return GetItem{IDs: op.IDs, Shape: ItemShape{
		BaseShape:            ShapeIDOnly,
		BodyType:             "Best",
		AdditionalProperties: Paths{FieldURI{FieldURI: "item:Body"}, FieldURI{FieldURI: "item:Attachments"}},
	}}.Body(v)
}
