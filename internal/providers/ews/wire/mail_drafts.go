package wire

import (
	"encoding/xml"
	"errors"
)

// DraftOperationProperty is the named MAPI property that tags a draft with the operation ID of
// the request that created it, so a creation whose outcome is unknown can be found again.
var DraftOperationProperty = ExtendedFieldURI{
	PropertySetID: "4c2a2922-972e-54f9-bf4a-21e6b6d66d82",
	PropertyName:  "EinfachMailDraftOperationId",
	PropertyType:  "String",
}

// GetDraftForEdit reads the properties a draft edit needs. It asks for BodyType "Best", never
// "Text", so an HTML body is reported as HTML and not flattened to text.
type GetDraftForEdit struct {
	IDs ItemIDs
}

var draftEditPaths = Paths{
	FieldURI{FieldURI: "item:ItemClass"},
	FieldURI{FieldURI: "item:Subject"},
	FieldURI{FieldURI: "item:Body"},
	FieldURI{FieldURI: "item:IsDraft"},
	FieldURI{FieldURI: "item:HasAttachments"},
	FieldURI{FieldURI: "message:ToRecipients"},
	FieldURI{FieldURI: "message:CcRecipients"},
	FieldURI{FieldURI: "message:BccRecipients"},
	DraftOperationProperty,
}

func (GetDraftForEdit) Action() string      { return "GetItem" }
func (GetDraftForEdit) MinVersion() Version { return Exchange2007SP1 }
func (GetDraftForEdit) ReadOnly() bool      { return true }

// Body implements [Operation].
func (op GetDraftForEdit) Body(v Version) (any, error) {
	return GetItem{IDs: op.IDs, Shape: ItemShape{
		BaseShape:            ShapeIDOnly,
		BodyType:             "Best",
		AdditionalProperties: draftEditPaths,
	}}.Body(v)
}

// FindDraftByOperation lists the items of one folder whose operation tag equals OperationID.
// It asks for at most two so a unique match can be told from an ambiguous one.
type FindDraftByOperation struct {
	Folder      BaseFolderID
	OperationID string
}

// MaxDraftLookup is the page size of FindDraftByOperation.
const MaxDraftLookup = 2

func (FindDraftByOperation) Action() string      { return "FindItem" }
func (FindDraftByOperation) MinVersion() Version { return Exchange2007SP1 }
func (FindDraftByOperation) ReadOnly() bool      { return true }

// Body implements [Operation].
func (op FindDraftByOperation) Body(v Version) (any, error) {
	if op.Folder == nil || op.OperationID == "" {
		return nil, errors.New("FindItem: a folder and an operation ID are required")
	}
	return FindItem{
		Folders:     FolderIDs{op.Folder},
		Shape:       ItemShape{BaseShape: ShapeIDOnly},
		IndexedPage: &IndexedPageItemView{MaxEntries: MaxDraftLookup},
		Restriction: Comparison{Op: "IsEqualTo", Path: DraftOperationProperty, Value: op.OperationID},
	}.Body(v)
}

// DraftPatch lists the fields of a draft an update changes. A nil field is left alone. A
// pointer to an empty recipient list clears the list.
type DraftPatch struct {
	Subject *string
	Body    *string
	To      *[]Mailbox
	Cc      *[]Mailbox
	Bcc     *[]Mailbox
}

type draftSubject struct {
	XMLName xml.Name `xml:"http://schemas.microsoft.com/exchange/services/2006/types Message"`
	Subject string   `xml:"Subject"`
}

type draftBody struct {
	XMLName xml.Name `xml:"http://schemas.microsoft.com/exchange/services/2006/types Message"`
	Body    Body     `xml:"Body"`
}

type draftToRecipients struct {
	XMLName xml.Name  `xml:"http://schemas.microsoft.com/exchange/services/2006/types Message"`
	List    []Mailbox `xml:"ToRecipients>Mailbox"`
}

type draftCcRecipients struct {
	XMLName xml.Name  `xml:"http://schemas.microsoft.com/exchange/services/2006/types Message"`
	List    []Mailbox `xml:"CcRecipients>Mailbox"`
}

type draftBccRecipients struct {
	XMLName xml.Name  `xml:"http://schemas.microsoft.com/exchange/services/2006/types Message"`
	List    []Mailbox `xml:"BccRecipients>Mailbox"`
}

// UpdateDraftMessage builds an UpdateItem that saves the patch to the draft without sending
// it. It uses ConflictResolution "NeverOverwrite" and the ChangeKey of id, so a draft changed
// since it was read is refused by the server. It returns an error when the patch changes nothing.
func UpdateDraftMessage(id ItemID, patch DraftPatch) (UpdateItem, error) {
	var updates []ItemUpdate
	if patch.Subject != nil {
		updates = append(updates, SetItemField{Path: FieldURI{FieldURI: "item:Subject"}, Item: draftSubject{Subject: *patch.Subject}})
	}
	if patch.Body != nil {
		updates = append(updates, SetItemField{Path: FieldURI{FieldURI: "item:Body"}, Item: draftBody{Body: Body{Type: "Text", Content: *patch.Body}}})
	}
	for _, list := range []struct {
		uri     string
		value   *[]Mailbox
		wrapper func([]Mailbox) any
	}{
		{"message:ToRecipients", patch.To, func(l []Mailbox) any { return draftToRecipients{List: l} }},
		{"message:CcRecipients", patch.Cc, func(l []Mailbox) any { return draftCcRecipients{List: l} }},
		{"message:BccRecipients", patch.Bcc, func(l []Mailbox) any { return draftBccRecipients{List: l} }},
	} {
		if list.value == nil {
			continue
		}
		path := FieldURI{FieldURI: list.uri}
		if len(*list.value) == 0 {
			updates = append(updates, DeleteItemField{Path: path})
			continue
		}
		updates = append(updates, SetItemField{Path: path, Item: list.wrapper(*list.value)})
	}
	if len(updates) == 0 {
		return UpdateItem{}, errors.New("UpdateItem: the draft patch changes nothing")
	}
	return UpdateItem{
		Changes:            []ItemChange{{ID: id, Updates: updates}},
		ConflictResolution: "NeverOverwrite",
		MessageDisposition: "SaveOnly",
	}, nil
}
