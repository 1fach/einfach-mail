package provider_test

import (
	"encoding/base64"
	"errors"
	"net/http"
	"strings"
	"testing"

	appaccount "einfach-mail/internal/application/account"
	appshared "einfach-mail/internal/application/shared"
	"einfach-mail/internal/domain/shared/redacttest"
	"einfach-mail/internal/providers/ews/provider"
)

func TestContacts_ResolveNamesExpandDLAndUserPhoto(t *testing.T) {
	t.Parallel()

	photoBytes := []byte{0x89, 'P', 'N', 'G', 0x0d, 0x0a, 0x1a, 0x0a}
	photoB64 := base64.StdEncoding.EncodeToString(photoBytes)

	var srv *syntheticEWS
	baseHandler := defaultBootstrapHandler(&srv)
	srv = newSyntheticEWS(t, profile2013SP1, true, func(action, reqVersion, body string) (int, string) {
		switch action {
		case "ResolveNames":
			if strings.Contains(body, ">missing<") {
				return http.StatusOK, srv.envelope(
					`<m:ResolveNamesResponse><m:ResponseMessages>` +
						`<m:ResolveNamesResponseMessage ResponseClass="Error"><m:ResponseCode>ErrorNameResolutionNoResults</m:ResponseCode></m:ResolveNamesResponseMessage>` +
						`</m:ResponseMessages></m:ResolveNamesResponse>`,
				)
			}
			if strings.Contains(body, ">ambiguous<") {
				return http.StatusOK, srv.envelope(
					`<m:ResolveNamesResponse><m:ResponseMessages>` +
						`<m:ResolveNamesResponseMessage ResponseClass="Warning"><m:ResponseCode>ErrorNameResolutionMultipleResults</m:ResponseCode>` +
						`<m:ResolutionSet TotalItemsInView="2" IncludesLastItemInRange="true">` +
						`<t:Resolution><t:Mailbox><t:Name>Bob One</t:Name><t:EmailAddress>bob1@example.test</t:EmailAddress><t:RoutingType>SMTP</t:RoutingType><t:MailboxType>Mailbox</t:MailboxType></t:Mailbox></t:Resolution>` +
						`<t:Resolution><t:Mailbox><t:Name>Bob Two</t:Name><t:EmailAddress>/O=ORG/OU=FIRST/CN=BOB2</t:EmailAddress><t:RoutingType>EX</t:RoutingType><t:MailboxType>Mailbox</t:MailboxType></t:Mailbox>` +
						`<t:Contact><t:DisplayName>Bob Two</t:DisplayName><t:Department>Engineering</t:Department><t:EmailAddresses><t:Entry Key="EmailAddress1">SMTP:bob2@example.test</t:Entry></t:EmailAddresses><t:HasPicture>true</t:HasPicture></t:Contact>` +
						`</t:Resolution>` +
						`</m:ResolutionSet></m:ResolveNamesResponseMessage></m:ResponseMessages></m:ResolveNamesResponse>`,
				)
			}
			return http.StatusOK, srv.envelope(
				`<m:ResolveNamesResponse><m:ResponseMessages>` +
					`<m:ResolveNamesResponseMessage ResponseClass="Success"><m:ResponseCode>NoError</m:ResponseCode>` +
					`<m:ResolutionSet TotalItemsInView="1" IncludesLastItemInRange="true"><t:Resolution>` +
					`<t:Mailbox><t:Name>Carol</t:Name><t:EmailAddress>/O=ORG/CN=CAROL</t:EmailAddress><t:RoutingType>EX</t:RoutingType><t:MailboxType>Mailbox</t:MailboxType></t:Mailbox>` +
					`<t:Contact><t:DisplayName>Carol</t:DisplayName><t:CompanyName>Acme</t:CompanyName><t:JobTitle>Engineer</t:JobTitle>` +
					`<t:EmailAddresses><t:Entry Key="EmailAddress1">SMTP:carol@example.test</t:Entry></t:EmailAddresses>` +
					`<t:PhoneNumbers><t:Entry Key="BusinessPhone">+1-555-0100</t:Entry></t:PhoneNumbers><t:HasPicture>true</t:HasPicture></t:Contact>` +
					`</t:Resolution></m:ResolutionSet></m:ResolveNamesResponseMessage></m:ResponseMessages></m:ResolveNamesResponse>`,
			)
		case "ExpandDL":
			if strings.Contains(body, "empty@example.test") {
				return http.StatusOK, srv.envelope(
					`<m:ExpandDLResponse><m:ResponseMessages>` +
						`<m:ExpandDLResponseMessage ResponseClass="Error"><m:ResponseCode>ErrorNameResolutionNoResults</m:ResponseCode></m:ExpandDLResponseMessage>` +
						`</m:ResponseMessages></m:ExpandDLResponse>`,
				)
			}
			return http.StatusOK, srv.envelope(
				`<m:ExpandDLResponse><m:ResponseMessages>` +
					`<m:ExpandDLResponseMessage ResponseClass="Success"><m:ResponseCode>NoError</m:ResponseCode>` +
					`<m:DLExpansion TotalItemsInView="2" IncludesLastItemInRange="true">` +
					`<t:Mailbox><t:Name>Alice</t:Name><t:EmailAddress>alice@example.test</t:EmailAddress><t:RoutingType>SMTP</t:RoutingType><t:MailboxType>Mailbox</t:MailboxType></t:Mailbox>` +
					`<t:Mailbox><t:Name>Nested DL</t:Name><t:EmailAddress>nested@example.test</t:EmailAddress><t:RoutingType>SMTP</t:RoutingType><t:MailboxType>PublicDL</t:MailboxType></t:Mailbox>` +
					`</m:DLExpansion></m:ExpandDLResponseMessage></m:ResponseMessages></m:ExpandDLResponse>`,
			)
		case "GetUserPhoto":
			if strings.Contains(body, "nophoto@example.test") {
				return http.StatusOK, srv.envelope(
					`<m:GetUserPhotoResponse ResponseClass="Error"><m:ResponseCode>ErrorPhotoHasNotBeenSet</m:ResponseCode></m:GetUserPhotoResponse>`,
				)
			}
			return http.StatusOK, srv.envelope(
				`<m:GetUserPhotoResponse ResponseClass="Success"><m:ResponseCode>NoError</m:ResponseCode>` +
					`<m:HasChanged>true</m:HasChanged><m:PictureData>` + photoB64 + `</m:PictureData></m:GetUserPhotoResponse>`,
			)
		default:
			return baseHandler(action, reqVersion, body)
		}
	})

	prov, _, _, accountID := connectSyntheticProvider(t, srv, appaccount.EwsAuthNTLM)

	// Blank query returns empty without a network call.
	reqsBefore := len(srv.recorded())
	blank, err := prov.ResolveNames(t.Context(), accountID, "   ")
	if err != nil || len(blank) != 0 || len(srv.recorded()) != reqsBefore {
		t.Fatalf("blank ResolveNames = (%v, %v), reqs delta = %d", blank, err, len(srv.recorded())-reqsBefore)
	}

	// Single EX->SMTP match + DirectoryContact metadata + redaction check.
	resolved, err := prov.ResolveNames(t.Context(), accountID, "carol")
	if err != nil || len(resolved) != 1 {
		t.Fatalf("ResolveNames = (%v, %v)", resolved, err)
	}
	if resolved[0].EmailAddress != "carol@example.test" || resolved[0].Contact == nil || !resolved[0].Contact.HasPicture {
		t.Fatalf("unexpected resolved[0]: %+v", resolved[0])
	}
	redacttest.AssertHides(t, resolved[0], "Carol", "carol@example.test", "/O=ORG/CN=CAROL", "Acme", "Engineer", "+1-555-0100")
	redacttest.AssertHides(t, *resolved[0].Contact, "Carol", "Acme", "Engineer", "+1-555-0100")

	// Multiple results (ResponseClass=Warning) & no results.
	multi, err := prov.ResolveNames(t.Context(), accountID, "ambiguous")
	if err != nil || len(multi) != 2 || multi[1].EmailAddress != "bob2@example.test" {
		t.Fatalf("ResolveNames ambiguous = (%+v, %v)", multi, err)
	}
	none, err := prov.ResolveNames(t.Context(), accountID, "missing")
	if err != nil || len(none) != 0 {
		t.Fatalf("ResolveNames missing = (%+v, %v)", none, err)
	}

	// ExpandDL + redaction check.
	members, err := prov.ExpandDL(t.Context(), accountID, "team@example.test")
	if err != nil || len(members) != 2 || members[1].MailboxType != "PublicDL" {
		t.Fatalf("ExpandDL = (%+v, %v)", members, err)
	}
	redacttest.AssertHides(t, members[0], "Alice", "alice@example.test")
	emptyDL, err := prov.ExpandDL(t.Context(), accountID, "empty@example.test")
	if err != nil || len(emptyDL) != 0 {
		t.Fatalf("ExpandDL empty = (%+v, %v)", emptyDL, err)
	}

	// GetUserPhoto: success and ErrorPhotoHasNotBeenSet -> ErrUserPhotoNotFound.
	pic, err := prov.GetUserPhoto(t.Context(), accountID, "carol@example.test", "HR96x96")
	if err != nil || !pic.HasChanged || string(pic.Data) != string(photoBytes) {
		t.Fatalf("GetUserPhoto = (%+v, %v)", pic, err)
	}
	if _, err := prov.GetUserPhoto(t.Context(), accountID, "nophoto@example.test", "HR96x96"); !errors.Is(err, provider.ErrUserPhotoNotFound) {
		t.Fatalf("GetUserPhoto nophoto err = %v", err)
	}

	// GetUserPhoto is version-gated to Exchange 2013+; 2010 refuses cleanly before dispatch.
	var srv2010 *syntheticEWS
	base2010 := defaultBootstrapHandler(&srv2010)
	srv2010 = newSyntheticEWS(t, profile2010RTM, false, base2010)
	prov2010, _, _, id2010 := connectSyntheticProvider(t, srv2010, appaccount.EwsAuthBasic)
	if _, err := prov2010.GetUserPhoto(t.Context(), id2010, "carol@example.test", "HR96x96"); !errors.Is(err, appshared.ErrUnsupportedOperation) {
		t.Fatalf("2010 GetUserPhoto err = %v", err)
	}
}
