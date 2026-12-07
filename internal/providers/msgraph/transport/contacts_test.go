package transport_test

import (
	"strings"
	"testing"
)

func TestContactsURLIsV1OnlyAndSelectsOnlyWhatSuggestionsNeed(t *testing.T) {
	t.Parallel()
	got, err := mustProdAuthority(t).ContactsURL()
	if err != nil {
		t.Fatal(err)
	}
	const want = "https://graph.microsoft.com/v1.0/me/contacts?$select=id,displayName,emailAddresses&$top=100"
	if got.Raw() != want {
		t.Fatalf("URL = %s, want %s", got.Raw(), want)
	}
	if strings.Contains(got.Raw(), "beta") {
		t.Fatal("the contacts URL must never use the beta endpoint")
	}
}
