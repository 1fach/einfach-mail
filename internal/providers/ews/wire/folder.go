package wire

import (
	"encoding/xml"
	"errors"
	"fmt"
	"strings"
)

// HiddenProperty is PidTagAttributeHidden (0x10F4, Boolean).
var HiddenProperty = TaggedProperty(0x10F4, "Boolean")

// CoreFolderIDs are the Exchange 2007 SP1-safe well-known folders queried in
// one GetFolder batch. Optional folders are probed separately.
var CoreFolderIDs = FolderIDs{
	Distinguished("msgfolderroot"),
	Distinguished("inbox"),
	Distinguished("sentitems"),
	Distinguished("drafts"),
	Distinguished("deleteditems"),
	Distinguished("junkemail"),
}

// ErrMissingChangeKey reports a write that requires a current ChangeKey.
var ErrMissingChangeKey = errors.New("ews write requires a change key")

// List decodes repeated child elements whatever their element names
// (ResponseMessages, Folders, Items, Changes, ...).
type List[T any] struct {
	Items []T `xml:",any"`
}

// Single returns the only element, or an error for any other count.
func (l List[T]) Single() (T, error) {
	var zero T
	if len(l.Items) != 1 {
		return zero, fmt.Errorf("%w: expected 1 response message, got %d", ErrMalformedResponse, len(l.Items))
	}
	return l.Items[0], nil
}

// Folder is a decoded <t:Folder>, <t:CalendarFolder>, <t:ContactsFolder>,
// <t:SearchFolder>, or <t:TasksFolder>.
type Folder struct {
	XMLName            xml.Name
	FolderID           FolderID           `xml:"FolderId"`
	ParentFolderID     *FolderID          `xml:"ParentFolderId"`
	FolderClass        string             `xml:"FolderClass"`
	DisplayName        string             `xml:"DisplayName"`
	TotalCount         int                `xml:"TotalCount"`
	ChildFolderCount   int                `xml:"ChildFolderCount"`
	UnreadCount        int                `xml:"UnreadCount"`
	ExtendedProperties ExtendedProperties `xml:"ExtendedProperty"`
}

// Hidden reports PidTagAttributeHidden; an absent property means visible.
func (f Folder) Hidden() bool {
	value, ok := f.ExtendedProperties.Lookup(HiddenProperty)
	return ok && strings.EqualFold(strings.TrimSpace(value), "true")
}

// IsMail reports a generic <t:Folder> whose class is empty, "IPF.Note", or
// starts with "IPF.Note.".
func (f Folder) IsMail() bool {
	if f.XMLName.Local != "Folder" {
		return false
	}
	return f.FolderClass == "" || f.FolderClass == "IPF.Note" || strings.HasPrefix(f.FolderClass, "IPF.Note.")
}

// FolderMessage is a FolderInfoResponseMessage.
type FolderMessage struct {
	ResponseMessage
	Folders List[Folder] `xml:"Folders"`
}

// FolderResponse decodes GetFolder, CreateFolder, UpdateFolder, and
// MoveFolder responses; one message per requested folder.
type FolderResponse struct {
	Messages List[FolderMessage] `xml:"ResponseMessages"`
}

// SimpleResponse decodes operations whose messages carry no payload
// (DeleteFolder, EmptyFolder, DeleteItem, DeleteAttachment-less variants).
type SimpleResponse struct {
	Messages List[ResponseMessage] `xml:"ResponseMessages"`
}

// mailFolderPaths are the folder properties used for sync and lookup.
var mailFolderPaths = Paths{
	FieldURI{FieldURI: "folder:ParentFolderId"},
	FieldURI{FieldURI: "folder:FolderClass"},
	FieldURI{FieldURI: "folder:DisplayName"},
	FieldURI{FieldURI: "folder:TotalCount"},
	FieldURI{FieldURI: "folder:ChildFolderCount"},
	FieldURI{FieldURI: "folder:UnreadCount"},
	HiddenProperty,
}

func mailFolderShape() FolderShape {
	return FolderShape{BaseShape: ShapeIDOnly, AdditionalProperties: mailFolderPaths}
}

// SyncFolderHierarchy requests incremental folder changes below
// msgfolderroot. An empty SyncState starts a full sync.
type SyncFolderHierarchy struct {
	SyncState string
}

type syncFolderHierarchyBody struct {
	XMLName      xml.Name     `xml:"http://schemas.microsoft.com/exchange/services/2006/messages SyncFolderHierarchy"`
	FolderShape  FolderShape  `xml:"FolderShape"`
	SyncFolderID TargetFolder `xml:"SyncFolderId"`
	SyncState    string       `xml:"SyncState,omitempty"`
}

func (SyncFolderHierarchy) Action() string      { return "SyncFolderHierarchy" }
func (SyncFolderHierarchy) MinVersion() Version { return Exchange2007SP1 }
func (SyncFolderHierarchy) ReadOnly() bool      { return true }

// Body implements [Operation].
func (op SyncFolderHierarchy) Body(Version) (any, error) {
	return syncFolderHierarchyBody{
		FolderShape:  mailFolderShape(),
		SyncFolderID: TargetFolder{ID: Distinguished("msgfolderroot")},
		SyncState:    op.SyncState,
	}, nil
}

// SyncFolderHierarchyResponse decodes the SyncFolderHierarchy response.
type SyncFolderHierarchyResponse struct {
	Messages List[SyncFolderHierarchyMessage] `xml:"ResponseMessages"`
}

// SyncFolderHierarchyMessage carries one page of folder changes. A code of
// [CodeInvalidSyncStateData] means the caller must restart with an empty
// SyncState.
type SyncFolderHierarchyMessage struct {
	ResponseMessage
	SyncState                 string             `xml:"SyncState"`
	IncludesLastFolderInRange bool               `xml:"IncludesLastFolderInRange"`
	Changes                   List[FolderChange] `xml:"Changes"`
}

// ChangeKind is a sync change element name.
type ChangeKind string

// Sync change kinds.
const (
	ChangeCreate         ChangeKind = "Create"
	ChangeUpdate         ChangeKind = "Update"
	ChangeDelete         ChangeKind = "Delete"
	ChangeReadFlagChange ChangeKind = "ReadFlagChange"
)

// FolderChange is one <t:Create>, <t:Update>, or <t:Delete> folder change.
type FolderChange struct {
	XMLName  xml.Name
	FolderID *FolderID `xml:"FolderId"`
	Folders  []Folder  `xml:",any"`
}

// Kind returns the change kind.
func (c FolderChange) Kind() ChangeKind { return ChangeKind(c.XMLName.Local) }

// Folder returns the created or updated folder.
func (c FolderChange) Folder() (Folder, bool) {
	if len(c.Folders) == 0 {
		return Folder{}, false
	}
	return c.Folders[0], true
}

// GetFolder fetches folders by ID with the mail folder shape.
type GetFolder struct {
	IDs FolderIDs
}

type getFolderBody struct {
	XMLName     xml.Name    `xml:"http://schemas.microsoft.com/exchange/services/2006/messages GetFolder"`
	FolderShape FolderShape `xml:"FolderShape"`
	FolderIDs   FolderIDs   `xml:"FolderIds"`
}

func (GetFolder) Action() string      { return "GetFolder" }
func (GetFolder) MinVersion() Version { return Exchange2007SP1 }
func (GetFolder) ReadOnly() bool      { return true }

// Body implements [Operation].
func (op GetFolder) Body(Version) (any, error) {
	if len(op.IDs) == 0 {
		return nil, errors.New("GetFolder: no folder ids")
	}
	return getFolderBody{FolderShape: mailFolderShape(), FolderIDs: op.IDs}, nil
}

// ArchiveFolderProbe is the isolated optional GetFolder for the "archive"
// well-known folder; never batch it with [CoreFolderIDs].
func ArchiveFolderProbe() GetFolder { return GetFolder{IDs: FolderIDs{Distinguished("archive")}} }

// IsFolderUnavailable reports the probe failures that mean "this server or
// mailbox has no such folder" rather than a real error.
func IsFolderUnavailable(err error) bool {
	return HasCode(err, CodeSchemaValidation, CodeFolderNotFound)
}

// CreateFolder creates one folder under Parent.
type CreateFolder struct {
	Parent      BaseFolderID
	DisplayName string
	// FolderClass defaults to "IPF.Note".
	FolderClass string
}

type createFolderBody struct {
	XMLName xml.Name     `xml:"http://schemas.microsoft.com/exchange/services/2006/messages CreateFolder"`
	Parent  TargetFolder `xml:"ParentFolderId"`
	Folders newFolders   `xml:"Folders"`
}

type newFolders struct {
	Folder newFolder `xml:"http://schemas.microsoft.com/exchange/services/2006/types Folder"`
}

type newFolder struct {
	FolderClass string `xml:"FolderClass,omitempty"`
	DisplayName string `xml:"DisplayName"`
}

func (CreateFolder) Action() string      { return "CreateFolder" }
func (CreateFolder) MinVersion() Version { return Exchange2007SP1 }
func (CreateFolder) ReadOnly() bool      { return false }

// Body implements [Operation].
func (op CreateFolder) Body(Version) (any, error) {
	if op.Parent == nil || strings.TrimSpace(op.DisplayName) == "" {
		return nil, errors.New("CreateFolder: parent and display name are required")
	}
	class := op.FolderClass
	if class == "" {
		class = "IPF.Note"
	}
	return createFolderBody{
		Parent:  TargetFolder{ID: withoutChangeKey(op.Parent)},
		Folders: newFolders{Folder: newFolder{FolderClass: class, DisplayName: op.DisplayName}},
	}, nil
}

// UpdateFolder renames a folder. Folder.ChangeKey is mandatory; refresh it
// with [GetFolder] when missing or stale.
type UpdateFolder struct {
	Folder      FolderID
	DisplayName string
}

type updateFolderBody struct {
	XMLName xml.Name            `xml:"http://schemas.microsoft.com/exchange/services/2006/messages UpdateFolder"`
	Changes updateFolderChanges `xml:"FolderChanges"`
}

type updateFolderChanges struct {
	Change folderChangeElement `xml:"http://schemas.microsoft.com/exchange/services/2006/types FolderChange"`
}

type folderChangeElement struct {
	FolderID FolderID       `xml:"FolderId"`
	Set      setFolderField `xml:"Updates>SetFolderField"`
}

type setFolderField struct {
	FieldURI FieldURI  `xml:"FieldURI"`
	Folder   newFolder `xml:"Folder"`
}

func (UpdateFolder) Action() string      { return "UpdateFolder" }
func (UpdateFolder) MinVersion() Version { return Exchange2007SP1 }
func (UpdateFolder) ReadOnly() bool      { return false }

// Body implements [Operation].
func (op UpdateFolder) Body(Version) (any, error) {
	if op.Folder.ChangeKey == "" {
		return nil, ErrMissingChangeKey
	}
	if strings.TrimSpace(op.DisplayName) == "" {
		return nil, errors.New("UpdateFolder: empty display name")
	}
	return updateFolderBody{Changes: updateFolderChanges{Change: folderChangeElement{
		FolderID: op.Folder,
		Set: setFolderField{
			FieldURI: FieldURI{FieldURI: "folder:DisplayName"},
			Folder:   newFolder{DisplayName: op.DisplayName},
		},
	}}}, nil
}

// MoveFolder moves folders under Destination (sent without ChangeKey).
type MoveFolder struct {
	Destination BaseFolderID
	Folders     FolderIDs
}

type moveFolderBody struct {
	XMLName     xml.Name     `xml:"http://schemas.microsoft.com/exchange/services/2006/messages MoveFolder"`
	Destination TargetFolder `xml:"ToFolderId"`
	FolderIDs   FolderIDs    `xml:"FolderIds"`
}

func (MoveFolder) Action() string      { return "MoveFolder" }
func (MoveFolder) MinVersion() Version { return Exchange2007SP1 }
func (MoveFolder) ReadOnly() bool      { return false }

// Body implements [Operation].
func (op MoveFolder) Body(Version) (any, error) {
	if op.Destination == nil || len(op.Folders) == 0 {
		return nil, errors.New("MoveFolder: destination and folders are required")
	}
	return moveFolderBody{Destination: TargetFolder{ID: withoutChangeKey(op.Destination)}, FolderIDs: op.Folders}, nil
}

// DeleteType selects how folders or items are deleted.
type DeleteType string

// Delete types.
const (
	DeleteMoveToDeletedItems DeleteType = "MoveToDeletedItems"
	DeleteSoft               DeleteType = "SoftDelete"
	DeleteHard               DeleteType = "HardDelete"
)

// DeleteFolder deletes folders.
type DeleteFolder struct {
	Type    DeleteType
	Folders FolderIDs
}

type deleteFolderBody struct {
	XMLName   xml.Name   `xml:"http://schemas.microsoft.com/exchange/services/2006/messages DeleteFolder"`
	Type      DeleteType `xml:"DeleteType,attr"`
	FolderIDs FolderIDs  `xml:"FolderIds"`
}

func (DeleteFolder) Action() string      { return "DeleteFolder" }
func (DeleteFolder) MinVersion() Version { return Exchange2007SP1 }
func (DeleteFolder) ReadOnly() bool      { return false }

// Body implements [Operation].
func (op DeleteFolder) Body(Version) (any, error) {
	if op.Type == "" || len(op.Folders) == 0 {
		return nil, errors.New("DeleteFolder: delete type and folders are required")
	}
	return deleteFolderBody{Type: op.Type, FolderIDs: op.Folders}, nil
}

// EmptyFolder removes the items (and optionally subfolders) of folders.
type EmptyFolder struct {
	Type             DeleteType
	DeleteSubFolders bool
	Folders          FolderIDs
}

type emptyFolderBody struct {
	XMLName          xml.Name   `xml:"http://schemas.microsoft.com/exchange/services/2006/messages EmptyFolder"`
	Type             DeleteType `xml:"DeleteType,attr"`
	DeleteSubFolders bool       `xml:"DeleteSubFolders,attr"`
	FolderIDs        FolderIDs  `xml:"FolderIds"`
}

func (EmptyFolder) Action() string      { return "EmptyFolder" }
func (EmptyFolder) MinVersion() Version { return Exchange2010 }
func (EmptyFolder) ReadOnly() bool      { return false }

// Body implements [Operation].
func (op EmptyFolder) Body(Version) (any, error) {
	if op.Type == "" || len(op.Folders) == 0 {
		return nil, errors.New("EmptyFolder: delete type and folders are required")
	}
	return emptyFolderBody{Type: op.Type, DeleteSubFolders: op.DeleteSubFolders, FolderIDs: op.Folders}, nil
}
