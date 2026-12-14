package transport_test

import (
	"strings"
	"testing"

	"einfach-mail/internal/domain/shared"
)

func TestAuthority_DraftURLsAreV1AndPinTheProjection(t *testing.T) {
	t.Parallel()
	authority := mustProdAuthority(t)

	create, err := authority.MessagesCreateURL()
	if err != nil || create.Raw() != "https://graph.microsoft.com/v1.0/me/messages" {
		t.Fatalf("MessagesCreateURL() = %v, %v", create.Raw(), err)
	}

	read, err := authority.ServerDraftURL("draft/1 id")
	if err != nil {
		t.Fatalf("ServerDraftURL() error = %v", err)
	}
	for _, want := range []string{
		"https://graph.microsoft.com/v1.0/me/messages/draft%2F1%20id?",
		"$select=id%2Csubject%2Cbody%2CtoRecipients%2CccRecipients%2CbccRecipients%2Cfrom%2CisDraft%2ChasAttachments%2CchangeKey",
		"$expand=singleValueExtendedProperties%28%24filter%3Did%20eq%20%27String%20%7B4c2a2922-972e-54f9-bf4a-21e6b6d66d82%7D%20Name%20EinfachMailDraftOperationId%27%29",
	} {
		if !strings.Contains(read.Raw(), want) {
			t.Errorf("ServerDraftURL() = %s, want it to contain %s", read.Raw(), want)
		}
	}
	if strings.Contains(read.Raw(), "/beta/") || strings.Contains(read.Raw(), "+") {
		t.Errorf("ServerDraftURL() = %s, want v1.0 only and %%20 for spaces", read.Raw())
	}
	if _, err := authority.ServerDraftURL(""); err == nil {
		t.Error("ServerDraftURL(\"\") succeeded")
	}
}

func TestAuthority_FindDraftByOperationIDURLAcceptsOnlyAUUID(t *testing.T) {
	t.Parallel()
	authority := mustProdAuthority(t)
	id := shared.NewRandomUUID().String()

	found, err := authority.FindDraftByOperationIDURL(id)
	if err != nil {
		t.Fatalf("FindDraftByOperationIDURL() error = %v", err)
	}
	for _, want := range []string{
		"https://graph.microsoft.com/v1.0/me/mailFolders/drafts/messages?",
		"$filter=singleValueExtendedProperties%2Fany%28ep%3A%20ep%2Fid%20eq%20%27String%20%7B4c2a2922-972e-54f9-bf4a-21e6b6d66d82%7D%20Name%20EinfachMailDraftOperationId%27%20and%20ep%2Fvalue%20eq%20%27" + id + "%27%29",
		"&$top=2&",
		"$select=",
	} {
		if !strings.Contains(strings.ReplaceAll(found.Raw(), "%3A+", "%3A%20"), want) {
			t.Errorf("FindDraftByOperationIDURL() = %s, want it to contain %s", found.Raw(), want)
		}
	}

	for name, hostile := range map[string]string{
		"empty":            "",
		"quote injection":  id + "' or 1 eq 1 or ep/value eq '",
		"not a uuid":       "draft-1",
		"trailing text":    id + " ",
		"filter operators": "x' and ep/id ne '",
		"path":             "../../me",
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			if got, err := authority.FindDraftByOperationIDURL(hostile); err == nil {
				t.Fatalf("FindDraftByOperationIDURL(%q) = %s, want a refusal", hostile, got.Raw())
			}
		})
	}
}
