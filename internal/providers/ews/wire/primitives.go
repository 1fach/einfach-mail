package wire

import (
	"encoding/xml"
	"strconv"
)

// choice is an element of an xs:choice group (BaseFolderId, BaseItemId,
// BasePath). Its element name lives on the type, so lists of mixed choices
// marshal with the correct <t:...> names without string rewriting.
type choice interface {
	elementName() string
}

func typesName(local string) xml.Name { return xml.Name{Space: NSTypes, Local: local} }

func encodeChoices[C choice](e *xml.Encoder, start xml.StartElement, items []C) error {
	if err := e.EncodeToken(start); err != nil {
		return err
	}
	for _, item := range items {
		if err := e.EncodeElement(item, xml.StartElement{Name: typesName(item.elementName())}); err != nil {
			return err
		}
	}
	return e.EncodeToken(start.End())
}

// Path is a BasePathToElementType: [FieldURI], [IndexedFieldURI], or
// [ExtendedFieldURI].
type Path interface {
	choice
	isPath()
}

type FieldURI struct {
	FieldURI string `xml:"FieldURI,attr"`
}

func (FieldURI) elementName() string { return "FieldURI" }
func (FieldURI) isPath()             {}

// IndexedFieldURI identifies one entry of a dictionary property, e.g.
// contacts:EmailAddress / EmailAddress1.
type IndexedFieldURI struct {
	FieldURI   string `xml:"FieldURI,attr"`
	FieldIndex string `xml:"FieldIndex,attr"`
}

func (IndexedFieldURI) elementName() string { return "IndexedFieldURI" }
func (IndexedFieldURI) isPath()             {}

// ExtendedFieldURI identifies a MAPI property. PropertyID zero means absent.
type ExtendedFieldURI struct {
	DistinguishedPropertySetID string `xml:"DistinguishedPropertySetId,attr,omitempty"`
	PropertySetID              string `xml:"PropertySetId,attr,omitempty"`
	PropertyTag                string `xml:"PropertyTag,attr,omitempty"`
	PropertyName               string `xml:"PropertyName,attr,omitempty"`
	PropertyID                 int    `xml:"PropertyId,attr,omitempty"`
	PropertyType               string `xml:"PropertyType,attr"`
}

func (ExtendedFieldURI) elementName() string { return "ExtendedFieldURI" }
func (ExtendedFieldURI) isPath()             {}

func TaggedProperty(tag uint16, propertyType string) ExtendedFieldURI {
	return ExtendedFieldURI{PropertyTag: "0x" + strconv.FormatUint(uint64(tag), 16), PropertyType: propertyType}
}

// Matches reports whether two property identities are equal, comparing the
// numeric value of property tags so "0x10f4" matches "0x10F4".
func (u ExtendedFieldURI) Matches(other ExtendedFieldURI) bool {
	return u.DistinguishedPropertySetID == other.DistinguishedPropertySetID &&
		u.PropertySetID == other.PropertySetID &&
		u.PropertyName == other.PropertyName &&
		u.PropertyID == other.PropertyID &&
		parseTag(u.PropertyTag) == parseTag(other.PropertyTag)
}

func parseTag(tag string) int64 {
	if tag == "" {
		return -1
	}
	v, err := strconv.ParseInt(tag, 0, 64)
	if err != nil {
		return -1
	}
	return v
}

type Paths []Path

func (p Paths) MarshalXML(e *xml.Encoder, start xml.StartElement) error {
	return encodeChoices(e, start, p)
}

type BaseFolderID interface {
	choice
	isFolderID()
}

type FolderID struct {
	ID        string `xml:"Id,attr"`
	ChangeKey string `xml:"ChangeKey,attr,omitempty"`
}

func (FolderID) elementName() string { return "FolderId" }
func (FolderID) isFolderID()         {}

type DistinguishedFolderID struct {
	ID        string   `xml:"Id,attr"`
	ChangeKey string   `xml:"ChangeKey,attr,omitempty"`
	Mailbox   *Mailbox `xml:"Mailbox,omitempty"`
}

func (DistinguishedFolderID) elementName() string { return "DistinguishedFolderId" }
func (DistinguishedFolderID) isFolderID()         {}

func Distinguished(id string) DistinguishedFolderID { return DistinguishedFolderID{ID: id} }

type FolderIDs []BaseFolderID

func (ids FolderIDs) MarshalXML(e *xml.Encoder, start xml.StartElement) error {
	return encodeChoices(e, start, ids)
}

// TargetFolder marshals a single BaseFolderId inside its parent element
// (ParentFolderId, ToFolderId, SavedItemFolderId, SyncFolderId).
type TargetFolder struct {
	ID BaseFolderID
}

func (t TargetFolder) MarshalXML(e *xml.Encoder, start xml.StartElement) error {
	return encodeChoices(e, start, []BaseFolderID{t.ID})
}

// withoutChangeKey drops a FolderId ChangeKey. Destination folders must not
// carry one (MoveFolder/MoveItem/CopyItem/CreateItem SavedItemFolderId).
func withoutChangeKey(id BaseFolderID) BaseFolderID {
	switch v := id.(type) {
	case FolderID:
		v.ChangeKey = ""
		return v
	case DistinguishedFolderID:
		v.ChangeKey = ""
		return v
	default:
		return id
	}
}

type BaseItemID interface {
	choice
	isItemID()
}

type ItemID struct {
	ID        string `xml:"Id,attr"`
	ChangeKey string `xml:"ChangeKey,attr,omitempty"`
}

func (ItemID) elementName() string { return "ItemId" }
func (ItemID) isItemID()           {}

type OccurrenceItemID struct {
	RecurringMasterID string `xml:"RecurringMasterId,attr"`
	ChangeKey         string `xml:"ChangeKey,attr,omitempty"`
	InstanceIndex     int    `xml:"InstanceIndex,attr"`
}

func (OccurrenceItemID) elementName() string { return "OccurrenceItemId" }
func (OccurrenceItemID) isItemID()           {}

type RecurringMasterItemID struct {
	OccurrenceID string `xml:"OccurrenceId,attr"`
	ChangeKey    string `xml:"ChangeKey,attr,omitempty"`
}

func (RecurringMasterItemID) elementName() string { return "RecurringMasterItemId" }
func (RecurringMasterItemID) isItemID()           {}

type ItemIDs []BaseItemID

func (ids ItemIDs) MarshalXML(e *xml.Encoder, start xml.StartElement) error {
	return encodeChoices(e, start, ids)
}

type Mailbox struct {
	Name         string  `xml:"Name,omitempty"`
	EmailAddress string  `xml:"EmailAddress,omitempty"`
	RoutingType  string  `xml:"RoutingType,omitempty"`
	MailboxType  string  `xml:"MailboxType,omitempty"`
	ItemID       *ItemID `xml:"ItemId,omitempty"`
}

type ExtendedProperty struct {
	FieldURI ExtendedFieldURI `xml:"ExtendedFieldURI"`
	Value    string           `xml:"Value,omitempty"`
}

type ExtendedProperties []ExtendedProperty

func (props ExtendedProperties) Lookup(uri ExtendedFieldURI) (string, bool) {
	for _, p := range props {
		if p.FieldURI.Matches(uri) {
			return p.Value, true
		}
	}
	return "", false
}

type Shape string

const (
	ShapeIDOnly        Shape = "IdOnly"
	ShapeDefault       Shape = "Default"
	ShapeAllProperties Shape = "AllProperties"
)

type FolderShape struct {
	BaseShape            Shape `xml:"http://schemas.microsoft.com/exchange/services/2006/types BaseShape"`
	AdditionalProperties Paths `xml:"http://schemas.microsoft.com/exchange/services/2006/types AdditionalProperties,omitempty"`
}

// ItemShape is <m:ItemShape>, in types.xsd child order.
type ItemShape struct {
	BaseShape            Shape  `xml:"http://schemas.microsoft.com/exchange/services/2006/types BaseShape"`
	IncludeMimeContent   bool   `xml:"http://schemas.microsoft.com/exchange/services/2006/types IncludeMimeContent,omitempty"`
	BodyType             string `xml:"http://schemas.microsoft.com/exchange/services/2006/types BodyType,omitempty"`
	AdditionalProperties Paths  `xml:"http://schemas.microsoft.com/exchange/services/2006/types AdditionalProperties,omitempty"`
}
