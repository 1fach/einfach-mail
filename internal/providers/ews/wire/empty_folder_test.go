package wire

import (
	"errors"
	"strings"
	"testing"
)

// Microsoft lists EmptyFolder under Exchange 2010; Exchange 2007 SP1 must be
// refused before a request exists.
func TestEmptyFolder_HardDeleteWithoutSubfoldersSendsExplicitFalse(t *testing.T) {
	t.Parallel()
	for _, v := range []Version{Exchange2010, Exchange2010SP1, Exchange2013, Exchange2013SP1} {
		got := encode(t, EmptyFolder{Type: DeleteHard, Folders: FolderIDs{FolderID{ID: "deleted-id"}}}, v)
		assertOrder(t, got, `<EmptyFolder xmlns="`+NSMessages+`" DeleteType="HardDelete" DeleteSubFolders="false">`, `<FolderIds>`, `Id="deleted-id"`)
		if strings.Contains(got, "SoftDelete") {
			t.Fatalf("%v: an empty must not be recoverable: %s", v, got)
		}
	}
}

func TestEmptyFolder_RefusedBeforeExchange2010(t *testing.T) {
	t.Parallel()
	_, err := EncodeRequest(EmptyFolder{Type: DeleteHard, Folders: FolderIDs{FolderID{ID: "deleted-id"}}}, Exchange2007SP1)
	if !errors.Is(err, ErrUnsupportedVersion) {
		t.Fatalf("EmptyFolder on 2007 SP1 err = %v, want ErrUnsupportedVersion", err)
	}
}
