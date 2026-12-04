package wire

import (
	"encoding/xml"
	"reflect"
	"testing"
)

// decodedChoice records one child of a marshalled choice list.
type decodedChoice struct {
	XMLName       xml.Name
	ID            string `xml:"Id,attr"`
	ChangeKey     string `xml:"ChangeKey,attr"`
	FieldURI      string `xml:"FieldURI,attr"`
	FieldIndex    string `xml:"FieldIndex,attr"`
	PropertyTag   string `xml:"PropertyTag,attr"`
	PropertySetID string `xml:"DistinguishedPropertySetId,attr"`
	PropertyID    int    `xml:"PropertyId,attr"`
	PropertyType  string `xml:"PropertyType,attr"`
	Master        string `xml:"RecurringMasterId,attr"`
	Instance      int    `xml:"InstanceIndex,attr"`
	Occurrence    string `xml:"OccurrenceId,attr"`
	Mailbox       string `xml:"Mailbox>EmailAddress"`
}

func roundTrip(t *testing.T, list any) []decodedChoice {
	t.Helper()
	data, err := xml.Marshal(struct {
		XMLName xml.Name `xml:"Root"`
		List    any      `xml:"List"`
	}{List: list})
	if err != nil {
		t.Fatal(err)
	}
	var wrapper struct {
		List struct {
			Items []decodedChoice `xml:",any"`
		} `xml:"List"`
	}
	if err := xml.Unmarshal(data, &wrapper); err != nil {
		t.Fatalf("unmarshal %s: %v", data, err)
	}
	for _, item := range wrapper.List.Items {
		if item.XMLName.Space != NSTypes {
			t.Fatalf("%s not in the types namespace: %s", item.XMLName.Local, data)
		}
	}
	return wrapper.List.Items
}

func TestPaths_RoundTrip(t *testing.T) {
	t.Parallel()
	got := roundTrip(t, Paths{
		FieldURI{FieldURI: "item:Subject"},
		IndexedFieldURI{FieldURI: "contacts:EmailAddress", FieldIndex: "EmailAddress1"},
		HiddenProperty,
		FlagRequestProperty,
	})
	want := []decodedChoice{
		{XMLName: typesName("FieldURI"), FieldURI: "item:Subject"},
		{XMLName: typesName("IndexedFieldURI"), FieldURI: "contacts:EmailAddress", FieldIndex: "EmailAddress1"},
		{XMLName: typesName("ExtendedFieldURI"), PropertyTag: "0x10f4", PropertyType: "Boolean"},
		{XMLName: typesName("ExtendedFieldURI"), PropertySetID: "Common", PropertyID: 0x8530, PropertyType: "String"},
	}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("round trip:\n got %+v\nwant %+v", got, want)
	}
}

func TestFolderIDs_RoundTrip(t *testing.T) {
	t.Parallel()
	got := roundTrip(t, FolderIDs{
		FolderID{ID: "f1", ChangeKey: "ck"},
		DistinguishedFolderID{ID: "inbox", Mailbox: &Mailbox{EmailAddress: "shared@example.test"}},
	})
	want := []decodedChoice{
		{XMLName: typesName("FolderId"), ID: "f1", ChangeKey: "ck"},
		{XMLName: typesName("DistinguishedFolderId"), ID: "inbox", Mailbox: "shared@example.test"},
	}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("round trip:\n got %+v\nwant %+v", got, want)
	}
}

func TestItemIDs_RoundTrip(t *testing.T) {
	t.Parallel()
	got := roundTrip(t, ItemIDs{
		ItemID{ID: "i1", ChangeKey: "c1"},
		OccurrenceItemID{RecurringMasterID: "m1", InstanceIndex: 3},
		RecurringMasterItemID{OccurrenceID: "o1", ChangeKey: "c2"},
	})
	want := []decodedChoice{
		{XMLName: typesName("ItemId"), ID: "i1", ChangeKey: "c1"},
		{XMLName: typesName("OccurrenceItemId"), Master: "m1", Instance: 3},
		{XMLName: typesName("RecurringMasterItemId"), Occurrence: "o1", ChangeKey: "c2"},
	}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("round trip:\n got %+v\nwant %+v", got, want)
	}
}

func TestExtendedFieldURI_MatchesTagNumerically(t *testing.T) {
	t.Parallel()
	if !HiddenProperty.Matches(ExtendedFieldURI{PropertyTag: "0x10F4", PropertyType: "Boolean"}) {
		t.Fatal("0x10f4 must match 0x10F4")
	}
	if HiddenProperty.Matches(MessageFlagsProperty) {
		t.Fatal("different tags must not match")
	}
}
