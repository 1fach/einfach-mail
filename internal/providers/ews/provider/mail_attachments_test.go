package provider_test

import (
	"net/http"
	"strings"
	"sync"
	"testing"

	appaccount "einfach-mail/internal/application/account"
	domainmail "einfach-mail/internal/domain/mail"
	domainshared "einfach-mail/internal/domain/shared"
)

func TestMailSync_HasAttachmentsIsRequestedAndValidatedStrictly(t *testing.T) {
	t.Parallel()
	for _, prof := range []serverProfile{profile2010RTM, profile2013SP1} {
		t.Run(prof.name, func(t *testing.T) {
			t.Parallel()
			var mu sync.Mutex
			var requested bool
			var srv *syntheticEWS
			base := defaultBootstrapHandler(&srv)

			item := func(id, hasAttachments string) string {
				return `<m:GetItemResponseMessage ResponseClass="Success"><m:ResponseCode>NoError</m:ResponseCode><m:Items>` +
					`<t:Message><t:ItemId Id="` + id + `" ChangeKey="ck"/><t:ItemClass>IPM.Note</t:ItemClass>` +
					`<t:Subject>Synthetic</t:Subject><t:DateTimeReceived>2026-04-03T12:00:00Z</t:DateTimeReceived>` +
					hasAttachments + `<t:IsRead>false</t:IsRead></t:Message></m:Items></m:GetItemResponseMessage>`
			}
			srv = newSyntheticEWS(t, prof, false, func(action, reqVersion, body string) (int, string) {
				switch action {
				case "SyncFolderItems":
					return http.StatusOK, srv.envelope(
						`<m:SyncFolderItemsResponse><m:ResponseMessages>` +
							`<m:SyncFolderItemsResponseMessage ResponseClass="Success"><m:ResponseCode>NoError</m:ResponseCode>` +
							`<m:SyncState>s1</m:SyncState><m:IncludesLastItemInRange>true</m:IncludesLastItemInRange><m:Changes>` +
							`<t:Create><t:Message><t:ItemId Id="yes"/></t:Message></t:Create>` +
							`<t:Create><t:Message><t:ItemId Id="no"/></t:Message></t:Create>` +
							`<t:Create><t:Message><t:ItemId Id="one"/></t:Message></t:Create>` +
							`<t:Create><t:Message><t:ItemId Id="garbled"/></t:Message></t:Create>` +
							`<t:Create><t:Message><t:ItemId Id="empty"/></t:Message></t:Create>` +
							`<t:Create><t:Message><t:ItemId Id="absent"/></t:Message></t:Create>` +
							`</m:Changes></m:SyncFolderItemsResponseMessage></m:ResponseMessages></m:SyncFolderItemsResponse>`,
					)
				case "GetItem":
					mu.Lock()
					requested = strings.Contains(body, `FieldURI="item:HasAttachments"`)
					mu.Unlock()
					return http.StatusOK, srv.envelope(
						`<m:GetItemResponse><m:ResponseMessages>` +
							item("yes", `<t:HasAttachments>true</t:HasAttachments>`) +
							item("no", `<t:HasAttachments>false</t:HasAttachments>`) +
							item("one", `<t:HasAttachments> 1 </t:HasAttachments>`) +
							item("garbled", `<t:HasAttachments>maybe</t:HasAttachments>`) +
							item("empty", `<t:HasAttachments/>`) +
							item("absent", ``) +
							`</m:ResponseMessages></m:GetItemResponse>`,
					)
				default:
					return base(action, reqVersion, body)
				}
			})

			prov, _, _, accountID := connectSyntheticProvider(t, srv, appaccount.EwsAuthBasic)
			inboxID, _ := domainshared.NewFolderID("inbox-id")
			inboxRef := domainmail.NewFolderReference(accountID, inboxID)
			resp, err := prov.MessageDeltaPage(t.Context(), inboxRef, domainshared.None[domainmail.DeltaLink]())
			if err != nil {
				t.Fatalf("MessageDeltaPage err = %v", err)
			}
			page, _, ok := resp.Page()
			if !ok {
				t.Fatal("expected a delta page")
			}

			mu.Lock()
			gotRequested := requested
			mu.Unlock()
			if !gotRequested {
				t.Error("GetItem did not request item:HasAttachments")
			}

			want := map[string]domainshared.Option[bool]{
				"yes":     domainshared.Some(true),
				"no":      domainshared.Some(false),
				"one":     domainshared.Some(true),
				"garbled": domainshared.None[bool](),
				"empty":   domainshared.None[bool](),
				"absent":  domainshared.None[bool](),
			}
			changes := page.Changes()
			if len(changes) != len(want) {
				t.Fatalf("len(changes) = %d, want %d", len(changes), len(want))
			}
			for _, change := range changes {
				patch, _ := change.Upsert()
				message, complete := patch.CompleteMessage(inboxRef, change.ID())
				if !complete {
					t.Fatalf("%s: patch did not complete", change.ID().Value())
				}
				if got := message.Metadata().HasAttachments(); got != want[change.ID().Value()] {
					t.Errorf("%s: flag = %v, want %v", change.ID().Value(), got, want[change.ID().Value()])
				}
			}
		})
	}
}
