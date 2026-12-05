package wire

import "testing"

func TestGetMessageMetadata_RequestsImportanceOnEveryVersion(t *testing.T) {
	t.Parallel()
	ids := ItemIDs{ItemID{ID: "i1"}}
	for _, v := range []Version{Exchange2007SP1, Exchange2010SP2, Exchange2013} {
		assertOrder(t, encode(t, GetMessageMetadata{IDs: ids}, v), `FieldURI="item:Importance"`)
	}
}
