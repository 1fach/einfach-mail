package transport_test

import (
	"strings"
	"testing"

	"einfach-mail/internal/providers/msgraph/transport"
)

func TestMessageSelectProjectsCategories(t *testing.T) {
	t.Parallel()
	const want = "id,subject,from,sender,receivedDateTime,isRead,flag,bodyPreview,hasAttachments,importance,inferenceClassification,categories,isDraft"
	if got := transport.MessageSelect; got != want {
		t.Fatalf("MessageSelect = %q, want %q", got, want)
	}
	authority := mustProdAuthority(t)
	delta, err := authority.FolderMessageDeltaURL("folder-1")
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(delta.Raw(), "categories") {
		t.Fatalf("delta URL = %s, want the projection", delta.Raw())
	}
}

func TestMasterCategoriesURLIsV1Only(t *testing.T) {
	t.Parallel()
	got, err := mustProdAuthority(t).MasterCategoriesURL()
	if err != nil {
		t.Fatal(err)
	}
	if got.Raw() != "https://graph.microsoft.com/v1.0/me/outlook/masterCategories?$select=id,displayName,color" {
		t.Fatalf("URL = %s", got.Raw())
	}
	if strings.Contains(got.Raw(), "beta") {
		t.Fatal("the master categories URL must never use the beta endpoint")
	}
}
