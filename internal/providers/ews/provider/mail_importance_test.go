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

func TestMailSync_ImportanceIsRequestedAndValidatedStrictly(t *testing.T) {
	t.Parallel()
	for _, prof := range []serverProfile{profile2010RTM, profile2013SP1} {
		t.Run(prof.name, func(t *testing.T) {
			t.Parallel()
			var mu sync.Mutex
			var requested bool
			var srv *syntheticEWS
			base := defaultBootstrapHandler(&srv)

			item := func(id, importance string) string {
				return `<m:GetItemResponseMessage ResponseClass="Success"><m:ResponseCode>NoError</m:ResponseCode><m:Items>` +
					`<t:Message><t:ItemId Id="` + id + `" ChangeKey="ck"/><t:ItemClass>IPM.Note</t:ItemClass>` +
					`<t:Subject>Synthetic</t:Subject><t:DateTimeReceived>2026-04-03T12:00:00Z</t:DateTimeReceived>` +
					importance + `<t:IsRead>false</t:IsRead></t:Message></m:Items></m:GetItemResponseMessage>`
			}
			ids := []string{"high", "normal", "low", "upper", "mixed", "padded", "garbled", "numeric", "empty", "absent"}
			srv = newSyntheticEWS(t, prof, false, func(action, reqVersion, body string) (int, string) {
				switch action {
				case "SyncFolderItems":
					var creates strings.Builder
					for _, id := range ids {
						creates.WriteString(`<t:Create><t:Message><t:ItemId Id="` + id + `"/></t:Message></t:Create>`)
					}
					return http.StatusOK, srv.envelope(
						`<m:SyncFolderItemsResponse><m:ResponseMessages>` +
							`<m:SyncFolderItemsResponseMessage ResponseClass="Success"><m:ResponseCode>NoError</m:ResponseCode>` +
							`<m:SyncState>s1</m:SyncState><m:IncludesLastItemInRange>true</m:IncludesLastItemInRange><m:Changes>` +
							creates.String() +
							`</m:Changes></m:SyncFolderItemsResponseMessage></m:ResponseMessages></m:SyncFolderItemsResponse>`,
					)
				case "GetItem":
					mu.Lock()
					requested = strings.Contains(body, `FieldURI="item:Importance"`)
					mu.Unlock()
					return http.StatusOK, srv.envelope(
						`<m:GetItemResponse><m:ResponseMessages>` +
							item("high", `<t:Importance>High</t:Importance>`) +
							item("normal", `<t:Importance>Normal</t:Importance>`) +
							item("low", `<t:Importance>Low</t:Importance>`) +
							item("upper", `<t:Importance>HIGH</t:Importance>`) +
							item("mixed", `<t:Importance>nOrMaL</t:Importance>`) +
							item("padded", "<t:Importance>\n High \n</t:Importance>") +
							item("garbled", `<t:Importance>urgent</t:Importance>`) +
							item("numeric", `<t:Importance>2</t:Importance>`) +
							item("empty", `<t:Importance/>`) +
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
				t.Error("GetItem did not request item:Importance")
			}

			level := func(value domainmail.Importance) domainshared.Option[domainmail.Importance] {
				return domainshared.Some(value)
			}
			unknown := domainshared.None[domainmail.Importance]()
			want := map[string]domainshared.Option[domainmail.Importance]{
				"high":    level(domainmail.ImportanceHigh),
				"normal":  level(domainmail.ImportanceNormal),
				"low":     level(domainmail.ImportanceLow),
				"upper":   level(domainmail.ImportanceHigh),
				"mixed":   level(domainmail.ImportanceNormal),
				"padded":  level(domainmail.ImportanceHigh),
				"garbled": unknown,
				"numeric": unknown,
				"empty":   unknown,
				"absent":  unknown,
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
				if got := message.Metadata().Importance(); got != want[change.ID().Value()] {
					t.Errorf("%s: importance = %v, want %v", change.ID().Value(), got, want[change.ID().Value()])
				}
			}
		})
	}
}
