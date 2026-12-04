package wire

import (
	"encoding/base64"
	"encoding/xml"
	"errors"
)

// AttachmentID identifies an attachment and, in responses, its root item.
type AttachmentID struct {
	ID                string `xml:"Id,attr"`
	RootItemID        string `xml:"RootItemId,attr,omitempty"`
	RootItemChangeKey string `xml:"RootItemChangeKey,attr,omitempty"`
}

// Attachment is a decoded FileAttachment or ItemAttachment.
type Attachment struct {
	XMLName        xml.Name
	AttachmentID   AttachmentID `xml:"AttachmentId"`
	Name           string       `xml:"Name"`
	ContentType    string       `xml:"ContentType"`
	ContentID      string       `xml:"ContentId"`
	Size           int          `xml:"Size"`
	IsInline       bool         `xml:"IsInline"`
	IsContactPhoto bool         `xml:"IsContactPhoto"`
	Content        string       `xml:"Content"`
}

// Decode returns the base64-decoded attachment content.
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

// GetAttachment fetches attachments with content.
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

// Body implements [Operation].
func (op GetAttachment) Body(Version) (any, error) {
	if len(op.IDs) == 0 {
		return nil, errors.New("GetAttachment: no attachment ids")
	}
	return getAttachmentBody{IDs: newAttachmentIDs(op.IDs)}, nil
}

// FileAttachment is an attachment to create.
type FileAttachment struct {
	Name        string
	ContentType string
	IsInline    bool
	// IsContactPhoto marks a contact picture (Exchange 2010+).
	IsContactPhoto bool
	Content        []byte
}

type fileAttachmentElement struct {
	Name           string `xml:"Name"`
	ContentType    string `xml:"ContentType,omitempty"`
	IsInline       bool   `xml:"IsInline,omitempty"`
	IsContactPhoto bool   `xml:"IsContactPhoto,omitempty"`
	Content        string `xml:"Content"`
}

// CreateAttachment adds file attachments to Parent.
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

// MinVersion implements [Operation]; contact photos need Exchange 2010.
func (op CreateAttachment) MinVersion() Version {
	for _, f := range op.Files {
		if f.IsContactPhoto {
			return Exchange2010
		}
	}
	return Exchange2007SP1
}

func (CreateAttachment) ReadOnly() bool { return false }

// Body implements [Operation].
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

// DeleteAttachment removes attachments.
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

// Body implements [Operation].
func (op DeleteAttachment) Body(Version) (any, error) {
	if len(op.IDs) == 0 {
		return nil, errors.New("DeleteAttachment: no attachment ids")
	}
	return deleteAttachmentBody{IDs: newAttachmentIDs(op.IDs)}, nil
}

// DeleteAttachmentResponse decodes DeleteAttachment.
type DeleteAttachmentResponse struct {
	Messages List[DeleteAttachmentMessage] `xml:"ResponseMessages"`
}

// DeleteAttachmentMessage reports the updated root item.
type DeleteAttachmentMessage struct {
	ResponseMessage
	RootItemID *AttachmentRootItemID `xml:"RootItemId"`
}

// AttachmentRootItemID is the item that owned a deleted attachment.
type AttachmentRootItemID struct {
	RootItemID        string `xml:"RootItemId,attr"`
	RootItemChangeKey string `xml:"RootItemChangeKey,attr"`
}
