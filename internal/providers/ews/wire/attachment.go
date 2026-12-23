package wire

import (
	"encoding/base64"
	"encoding/xml"
	"errors"
	"fmt"
	"strconv"
	"strings"

	"einfach-mail/internal/domain/shared"
)

// OptionalInt64 is an xs:int or xs:long element. A missing or non-numeric value
// in untrusted Exchange XML decodes as unknown without failing the response.
type OptionalInt64 struct {
	value int64
	known bool
}

func (n *OptionalInt64) UnmarshalXML(d *xml.Decoder, start xml.StartElement) error {
	var text string
	if err := d.DecodeElement(&text, &start); err != nil {
		return err
	}
	parsed, err := strconv.ParseInt(strings.TrimSpace(text), 10, 64)
	if err != nil {
		*n = OptionalInt64{}
		return nil
	}
	*n = OptionalInt64{value: parsed, known: true}
	return nil
}

func (n OptionalInt64) Get() (int64, bool) { return n.value, n.known }

type AttachmentID struct {
	ID                string `xml:"Id,attr"`
	RootItemID        string `xml:"RootItemId,attr,omitempty"`
	RootItemChangeKey string `xml:"RootItemChangeKey,attr,omitempty"`
}

func (AttachmentID) String() string   { return "EWSAttachmentID(" + shared.Redacted + ")" }
func (AttachmentID) GoString() string { return "EWSAttachmentID(" + shared.Redacted + ")" }
func (AttachmentID) Format(state fmt.State, _ rune) {
	shared.WriteFormatted(state, "EWSAttachmentID("+shared.Redacted+")")
}

// Attachment is a decoded FileAttachment, ItemAttachment, or ReferenceAttachment.
type Attachment struct {
	XMLName        xml.Name
	AttachmentID   AttachmentID  `xml:"AttachmentId"`
	Name           string        `xml:"Name"`
	ContentType    string        `xml:"ContentType"`
	ContentID      string        `xml:"ContentId"`
	Size           OptionalInt64 `xml:"Size"`
	IsInline       bool          `xml:"IsInline"`
	IsContactPhoto bool          `xml:"IsContactPhoto"`
	Content        string        `xml:"Content"`
}

func (Attachment) String() string   { return "EWSAttachment(" + shared.Redacted + ")" }
func (Attachment) GoString() string { return "EWSAttachment(" + shared.Redacted + ")" }
func (Attachment) Format(state fmt.State, _ rune) {
	shared.WriteFormatted(state, "EWSAttachment("+shared.Redacted+")")
}

func (a Attachment) Decode() ([]byte, error) {
	return decodeBase64("attachment", a.Content)
}

// AttachmentMessage is an AttachmentInfoResponseMessage.
type AttachmentMessage struct {
	ResponseMessage
	Attachments List[Attachment] `xml:"Attachments"`
}

// AttachmentResponse decodes GetAttachment and CreateAttachment.
type AttachmentResponse struct {
	Messages List[AttachmentMessage] `xml:"ResponseMessages"`
}

// GetItemAttachments fetches attachment metadata, not content.
type GetItemAttachments struct {
	IDs ItemIDs
}

func (GetItemAttachments) Action() string      { return "GetItem" }
func (GetItemAttachments) MinVersion() Version { return Exchange2007SP1 }
func (GetItemAttachments) ReadOnly() bool      { return true }

func (op GetItemAttachments) Body(v Version) (any, error) {
	return GetItem{
		IDs: op.IDs,
		Shape: ItemShape{
			BaseShape: ShapeIDOnly,
			AdditionalProperties: Paths{
				FieldURI{FieldURI: "item:Attachments"},
			},
		},
	}.Body(v)
}

type GetAttachment struct {
	IDs []string
}

type attachmentIDs struct {
	IDs []AttachmentID `xml:"http://schemas.microsoft.com/exchange/services/2006/types AttachmentId"`
}

func newAttachmentIDs(ids []string) attachmentIDs {
	out := attachmentIDs{IDs: make([]AttachmentID, 0, len(ids))}
	for _, id := range ids {
		out.IDs = append(out.IDs, AttachmentID{ID: id})
	}
	return out
}

type getAttachmentBody struct {
	XMLName xml.Name      `xml:"http://schemas.microsoft.com/exchange/services/2006/messages GetAttachment"`
	IDs     attachmentIDs `xml:"AttachmentIds"`
}

func (GetAttachment) Action() string      { return "GetAttachment" }
func (GetAttachment) MinVersion() Version { return Exchange2007SP1 }
func (GetAttachment) ReadOnly() bool      { return true }

func (op GetAttachment) Body(Version) (any, error) {
	if len(op.IDs) == 0 {
		return nil, errors.New("GetAttachment: no attachment ids")
	}
	return getAttachmentBody{IDs: newAttachmentIDs(op.IDs)}, nil
}

type FileAttachment struct {
	Name        string
	ContentType string
	IsInline    bool
	// IsContactPhoto marks a contact picture (Exchange 2010+).
	IsContactPhoto bool
	Content        []byte
}

func (FileAttachment) String() string   { return "EWSFileAttachment(" + shared.Redacted + ")" }
func (FileAttachment) GoString() string { return "EWSFileAttachment(" + shared.Redacted + ")" }
func (FileAttachment) Format(state fmt.State, _ rune) {
	shared.WriteFormatted(state, "EWSFileAttachment("+shared.Redacted+")")
}

type fileAttachmentElement struct {
	Name           string `xml:"Name"`
	ContentType    string `xml:"ContentType,omitempty"`
	IsInline       bool   `xml:"IsInline,omitempty"`
	IsContactPhoto bool   `xml:"IsContactPhoto,omitempty"`
	Content        string `xml:"Content"`
}

type CreateAttachment struct {
	Parent ItemID
	Files  []FileAttachment
}

type createAttachmentBody struct {
	XMLName     xml.Name `xml:"http://schemas.microsoft.com/exchange/services/2006/messages CreateAttachment"`
	Parent      ItemID   `xml:"ParentItemId"`
	Attachments struct {
		Files []fileAttachmentElement `xml:"http://schemas.microsoft.com/exchange/services/2006/types FileAttachment"`
	} `xml:"Attachments"`
}

func (CreateAttachment) Action() string { return "CreateAttachment" }

// MinVersion implements [Operation]. Contact photos need Exchange 2010.
func (op CreateAttachment) MinVersion() Version {
	for _, f := range op.Files {
		if f.IsContactPhoto {
			return Exchange2010
		}
	}
	return Exchange2007SP1
}

func (CreateAttachment) ReadOnly() bool { return false }

func (op CreateAttachment) Body(Version) (any, error) {
	if op.Parent.ID == "" || len(op.Files) == 0 {
		return nil, errors.New("CreateAttachment: parent and files are required")
	}
	body := createAttachmentBody{Parent: op.Parent}
	for _, f := range op.Files {
		body.Attachments.Files = append(body.Attachments.Files, fileAttachmentElement{
			Name:           f.Name,
			ContentType:    f.ContentType,
			IsInline:       f.IsInline,
			IsContactPhoto: f.IsContactPhoto,
			Content:        base64.StdEncoding.EncodeToString(f.Content),
		})
	}
	return body, nil
}

type DeleteAttachment struct {
	IDs []string
}

type deleteAttachmentBody struct {
	XMLName xml.Name      `xml:"http://schemas.microsoft.com/exchange/services/2006/messages DeleteAttachment"`
	IDs     attachmentIDs `xml:"AttachmentIds"`
}

func (DeleteAttachment) Action() string      { return "DeleteAttachment" }
func (DeleteAttachment) MinVersion() Version { return Exchange2007SP1 }
func (DeleteAttachment) ReadOnly() bool      { return false }

func (op DeleteAttachment) Body(Version) (any, error) {
	if len(op.IDs) == 0 {
		return nil, errors.New("DeleteAttachment: no attachment ids")
	}
	return deleteAttachmentBody{IDs: newAttachmentIDs(op.IDs)}, nil
}

type DeleteAttachmentResponse struct {
	Messages List[DeleteAttachmentMessage] `xml:"ResponseMessages"`
}

type DeleteAttachmentMessage struct {
	ResponseMessage
	RootItemID *AttachmentRootItemID `xml:"RootItemId"`
}

type AttachmentRootItemID struct {
	RootItemID        string `xml:"RootItemId,attr"`
	RootItemChangeKey string `xml:"RootItemChangeKey,attr"`
}
