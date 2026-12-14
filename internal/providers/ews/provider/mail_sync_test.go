package provider_test

import (
	"encoding/base64"
	"net/http"
	"strings"
	"sync"
	"testing"
	"time"

	appaccount "einfach-mail/internal/application/account"
	"einfach-mail/internal/application/applicationtest"
	appmail "einfach-mail/internal/application/mail"
	appshared "einfach-mail/internal/application/shared"
	domainmail "einfach-mail/internal/domain/mail"
	domainshared "einfach-mail/internal/domain/shared"
	"einfach-mail/internal/providers/ews/wire"
)

func TestMailSync_TwoStepDraftsReportsMeetingsAndEXResolution(t *testing.T) {
	t.Parallel()
	for _, prof := range []serverProfile{profile2010RTM, profile2013SP1} {
		t.Run(prof.name, func(t *testing.T) {
			t.Parallel()
			var mu sync.Mutex
			syncCall := 0
			var getItemHadPreview bool
			var srv *syntheticEWS
			base := defaultBootstrapHandler(&srv)

			srv = newSyntheticEWS(t, prof, false, func(action, reqVersion, body string) (int, string) {
				switch action {
				case "SyncFolderItems":
					mu.Lock()
					syncCall++
					call := syncCall
					mu.Unlock()
					if call == 1 {
						return http.StatusOK, srv.envelope(
							`<m:SyncFolderItemsResponse><m:ResponseMessages>` +
								`<m:SyncFolderItemsResponseMessage ResponseClass="Success"><m:ResponseCode>NoError</m:ResponseCode>` +
								`<m:SyncState>s1</m:SyncState><m:IncludesLastItemInRange>true</m:IncludesLastItemInRange>` +
								`<m:Changes>` +
								`<t:Create><t:Message><t:ItemId Id="draft-1"/></t:Message></t:Create>` +
								`<t:Create><t:MeetingRequest><t:ItemId Id="mtg-1"/></t:MeetingRequest></t:Create>` +
								`<t:Create><t:Message><t:ItemId Id="ndr-1"/></t:Message></t:Create>` +
								`<t:Create><t:PostItem><t:ItemId Id="post-1"/></t:PostItem></t:Create>` +
								`<t:ReadFlagChange><t:ItemId Id="msg-r"/><t:IsRead>true</t:IsRead></t:ReadFlagChange>` +
								`<t:Delete><t:ItemId Id="msg-del"/></t:Delete>` +
								`</m:Changes></m:SyncFolderItemsResponseMessage></m:ResponseMessages></m:SyncFolderItemsResponse>`,
						)
					}
					if strings.Contains(body, `<SyncState>s1</SyncState>`) {
						return http.StatusOK, srv.envelope(
							`<m:SyncFolderItemsResponse><m:ResponseMessages>` +
								`<m:SyncFolderItemsResponseMessage ResponseClass="Error"><m:ResponseCode>ErrorInvalidSyncStateData</m:ResponseCode></m:SyncFolderItemsResponseMessage>` +
								`</m:ResponseMessages></m:SyncFolderItemsResponse>`,
						)
					}
					return http.StatusOK, srv.envelope(
						`<m:SyncFolderItemsResponse><m:ResponseMessages>` +
							`<m:SyncFolderItemsResponseMessage ResponseClass="Success"><m:ResponseCode>NoError</m:ResponseCode>` +
							`<m:SyncState>s2</m:SyncState><m:IncludesLastItemInRange>true</m:IncludesLastItemInRange>` +
							`<m:Changes/>` +
							`</m:SyncFolderItemsResponseMessage></m:ResponseMessages></m:SyncFolderItemsResponse>`,
					)
				case "GetItem":
					mu.Lock()
					getItemHadPreview = strings.Contains(body, `item:Preview`)
					mu.Unlock()
					return http.StatusOK, srv.envelope(
						`<m:GetItemResponse><m:ResponseMessages>` +
							`<m:GetItemResponseMessage ResponseClass="Success"><m:ResponseCode>NoError</m:ResponseCode><m:Items>` +
							`<t:Message><t:ItemId Id="draft-1" ChangeKey="ck-d"/><t:ItemClass>IPM.Note</t:ItemClass><t:Subject>Draft Note</t:Subject><t:IsDraft>true</t:IsDraft><t:DateTimeCreated>2026-04-01T10:00:00Z</t:DateTimeCreated><t:ExtendedProperty><t:ExtendedFieldURI PropertyTag="0x1090" PropertyType="Integer"/><t:Value>2</t:Value></t:ExtendedProperty><t:From><t:Mailbox><t:Name>Ex User</t:Name><t:EmailAddress>/O=EX/CN=USER1</t:EmailAddress><t:RoutingType>EX</t:RoutingType></t:Mailbox></t:From></t:Message>` +
							`</m:Items></m:GetItemResponseMessage>` +
							`<m:GetItemResponseMessage ResponseClass="Success"><m:ResponseCode>NoError</m:ResponseCode><m:Items>` +
							`<t:MeetingRequest><t:ItemId Id="mtg-1" ChangeKey="ck-m"/><t:ItemClass>IPM.Schedule.Meeting.Request</t:ItemClass><t:Subject>Invite</t:Subject><t:DateTimeSent>2026-04-02T11:00:00Z</t:DateTimeSent><t:IsRead>true</t:IsRead><t:Preview>Join&#x200B; meeting</t:Preview></t:MeetingRequest>` +
							`</m:Items></m:GetItemResponseMessage>` +
							`<m:GetItemResponseMessage ResponseClass="Success"><m:ResponseCode>NoError</m:ResponseCode><m:Items>` +
							`<t:Message><t:ItemId Id="ndr-1" ChangeKey="ck-n"/><t:ItemClass>REPORT.IPM.Note.NDR</t:ItemClass><t:Subject>Undeliverable</t:Subject><t:DateTimeReceived>2026-04-03T12:00:00Z</t:DateTimeReceived><t:From><t:Mailbox><t:Name>Postmaster</t:Name><t:EmailAddress>/O=EX/CN=SYSTEM</t:EmailAddress><t:RoutingType>SYSTEM</t:RoutingType></t:Mailbox></t:From></t:Message>` +
							`</m:Items></m:GetItemResponseMessage>` +
							`<m:GetItemResponseMessage ResponseClass="Success"><m:ResponseCode>NoError</m:ResponseCode><m:Items>` +
							`<t:PostItem><t:ItemId Id="post-1" ChangeKey="ck-p"/><t:ItemClass>IPM.Post</t:ItemClass><t:Subject>Post</t:Subject><t:LastModifiedTime>2026-04-04T13:00:00Z</t:LastModifiedTime></t:PostItem>` +
							`</m:Items></m:GetItemResponseMessage>` +
							`</m:ResponseMessages></m:GetItemResponse>`,
					)
				case "ResolveNames":
					if strings.Contains(body, `/O=EX/CN=USER1`) {
						return http.StatusOK, srv.envelope(
							`<m:ResolveNamesResponse><m:ResponseMessages>` +
								`<m:ResolveNamesResponseMessage ResponseClass="Success"><m:ResponseCode>NoError</m:ResponseCode><m:ResolutionSet TotalItemsInView="1" IncludesLastItemInRange="true">` +
								`<t:Resolution><t:Mailbox><t:Name>Ex User</t:Name><t:EmailAddress>/O=EX/CN=USER1</t:EmailAddress><t:RoutingType>EX</t:RoutingType></t:Mailbox>` +
								`<t:Contact><t:EmailAddresses><t:Entry Key="EmailAddress1">SMTP:ex.user@example.test</t:Entry></t:EmailAddresses></t:Contact></t:Resolution>` +
								`</m:ResolutionSet></m:ResolveNamesResponseMessage></m:ResponseMessages></m:ResolveNamesResponse>`,
						)
					}
					return http.StatusOK, srv.envelope(
						`<m:ResolveNamesResponse><m:ResponseMessages>` +
							`<m:ResolveNamesResponseMessage ResponseClass="Error"><m:ResponseCode>ErrorNameResolutionNoResults</m:ResponseCode></m:ResolveNamesResponseMessage>` +
							`</m:ResponseMessages></m:ResolveNamesResponse>`,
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
			page, n, ok := resp.Page()
			if !ok || n == 0 || !page.Progress().IsComplete() {
				t.Fatalf("unexpected page: ok=%v bytes=%d complete=%v", ok, n, page.Progress().IsComplete())
			}

			mu.Lock()
			hadPreview := getItemHadPreview
			mu.Unlock()
			if hadPreview != (prof.negotiated >= wire.Exchange2013) {
				t.Fatalf("item:Preview requested = %v on %s", hadPreview, prof.name)
			}

			changes := page.Changes()
			if len(changes) != 6 {
				t.Fatalf("expected 6 changes, got %d", len(changes))
			}

			// Verify Draft fallback timestamp, EX->SMTP resolution, and 0x1090 flag.
			draftPatch, isUpsert := changes[2].Upsert()
			if !isUpsert {
				t.Fatal("expected draft upsert")
			}
			draftMsg, complete := draftPatch.CompleteMessage(inboxRef, changes[2].ID())
			if !complete {
				t.Fatal("expected complete draft message")
			}
			if !draftMsg.Metadata().ReceivedAt().Equal(time.Date(2026, 4, 1, 10, 0, 0, 0, time.UTC)) {
				t.Fatalf("draft ReceivedAt = %v", draftMsg.Metadata().ReceivedAt())
			}
			fromMB, hasFrom := draftMsg.Metadata().Origin().From().Get()
			if !hasFrom || fromMB.Address() != "ex.user@example.test" {
				t.Fatalf("resolved EX From = %v, %v", fromMB.Address(), hasFrom)
			}
			if flag, ok := draftMsg.Metadata().FollowUpFlagStatus().Get(); !ok || flag != domainmail.FollowUpFlagged {
				t.Fatalf("draft flag = %v, %v", flag, ok)
			}
			if isDraft, known := draftMsg.Metadata().IsDraft().Get(); !known || !isDraft {
				t.Fatalf("draft IsDraft = %v, %v, want known true", isDraft, known)
			}
			if inboxPatch, ok := changes[0].Upsert(); ok {
				if inbox, complete := inboxPatch.CompleteMessage(inboxRef, changes[0].ID()); complete {
					if isDraft, known := inbox.Metadata().IsDraft().Get(); known && isDraft {
						t.Fatal("a message that never reported IsDraft was read as a draft")
					}
				}
			}

			// Verify NDR with RoutingType=SYSTEM was NOT dropped.
			ndrPatch, _ := changes[4].Upsert()
			ndrMsg, ok := ndrPatch.CompleteMessage(inboxRef, changes[4].ID())
			if !ok {
				t.Fatal("NDR message should be complete")
			}
			if ndrFrom, ok := ndrMsg.Metadata().Origin().From().Get(); !ok || ndrFrom.Address() != "/O=EX/CN=SYSTEM" {
				t.Fatalf("NDR From = %q, %v", ndrFrom.Address(), ok)
			}

			// Next call gets ErrorInvalidSyncStateData -> Reset -> full resync succeeds.
			resetResp, err := prov.MessageDeltaPage(t.Context(), inboxRef, domainshared.Some(page.Progress().Link()))
			if err != nil {
				t.Fatalf("reset call err = %v", err)
			}
			resetLink, isReset := resetResp.Reset()
			if !isReset {
				t.Fatal("expected DeltaResetResponse on ErrorInvalidSyncStateData")
			}
			resyncResp, err := prov.MessageDeltaPage(t.Context(), inboxRef, domainshared.Some(resetLink))
			if err != nil {
				t.Fatalf("resync after reset err = %v", err)
			}
			if _, _, ok := resyncResp.Page(); !ok {
				t.Fatal("expected valid page after reset")
			}
		})
	}
}

func TestMailSync_FetchMessageBodyMimeAndEmptyBodyFallback(t *testing.T) {
	t.Parallel()
	var srv *syntheticEWS
	base := defaultBootstrapHandler(&srv)

	rawMIME := strings.Join([]string{
		"From: sender@example.test",
		"To: alice@example.test",
		"Subject: Multipart",
		"MIME-Version: 1.0",
		`Content-Type: multipart/alternative; boundary="bnd1"`,
		"",
		"--bnd1",
		"Content-Type: text/plain; charset=utf-8",
		"Content-Transfer-Encoding: quoted-printable",
		"",
		"Hello=20plain",
		"--bnd1",
		"Content-Type: text/html; charset=utf-8",
		"Content-Transfer-Encoding: base64",
		"",
		base64.StdEncoding.EncodeToString([]byte("<p>Hello <b>HTML</b></p>")),
		"--bnd1--",
		"",
	}, "\r\n")

	srv = newSyntheticEWS(t, profile2013SP1, false, func(action, reqVersion, body string) (int, string) {
		if action == "GetItem" && strings.Contains(body, `IncludeMimeContent`) {
			if strings.Contains(body, `Id="mime-1"`) {
				return http.StatusOK, srv.envelope(
					`<m:GetItemResponse><m:ResponseMessages>` +
						`<m:GetItemResponseMessage ResponseClass="Success"><m:ResponseCode>NoError</m:ResponseCode><m:Items>` +
						`<t:Message><t:ItemId Id="mime-1"/><t:MimeContent CharacterSet="UTF-8">` +
						base64.StdEncoding.EncodeToString([]byte(rawMIME)) +
						`</t:MimeContent></t:Message>` +
						`</m:Items></m:GetItemResponseMessage></m:ResponseMessages></m:GetItemResponse>`,
				)
			}
			// Simulate absent MimeContent -> triggers BodyType=Best fallback.
			return http.StatusOK, srv.envelope(
				`<m:GetItemResponse><m:ResponseMessages>` +
					`<m:GetItemResponseMessage ResponseClass="Success"><m:ResponseCode>NoError</m:ResponseCode><m:Items>` +
					`<t:Message><t:ItemId Id="empty-1"/></t:Message>` +
					`</m:Items></m:GetItemResponseMessage></m:ResponseMessages></m:GetItemResponse>`,
			)
		}
		if action == "GetItem" && strings.Contains(body, `>Best</BodyType>`) {
			return http.StatusOK, srv.envelope(
				`<m:GetItemResponse><m:ResponseMessages>` +
					`<m:GetItemResponseMessage ResponseClass="Success"><m:ResponseCode>NoError</m:ResponseCode><m:Items>` +
					`<t:Message><t:ItemId Id="empty-1"/><t:Body BodyType="Text"/></t:Message>` +
					`</m:Items></m:GetItemResponseMessage></m:ResponseMessages></m:GetItemResponse>`,
			)
		}
		return base(action, reqVersion, body)
	})

	prov, _, _, accountID := connectSyntheticProvider(t, srv, appaccount.EwsAuthBasic)
	fid, _ := domainshared.NewFolderID("inbox-id")
	folder := domainmail.NewFolderReference(accountID, fid)

	mid1, _ := domainshared.NewMessageID("mime-1")
	body1, err := prov.FetchMessageBody(t.Context(), folder, mid1)
	if err != nil {
		t.Fatalf("FetchMessageBody MIME err = %v", err)
	}
	if body1.ContentType() != domainmail.BodyTypeHTML || body1.Content() != "<p>Hello <b>HTML</b></p>" {
		t.Fatalf("unexpected MIME body: type=%v content=%q", body1.ContentType(), body1.Content())
	}

	mid2, _ := domainshared.NewMessageID("empty-1")
	body2, err := prov.FetchMessageBody(t.Context(), folder, mid2)
	if err != nil {
		t.Fatalf("FetchMessageBody empty fallback err = %v", err)
	}
	if body2.ContentType() != domainmail.BodyTypeText || body2.Content() != "" {
		t.Fatalf("unexpected empty fallback body: type=%v content=%q", body2.ContentType(), body2.Content())
	}
}

func TestMailWorkflow_EndToEndWithEWSProvider(t *testing.T) {
	t.Parallel()

	var srv *syntheticEWS
	base := defaultBootstrapHandler(&srv)
	srv = newSyntheticEWS(t, profile2016, false, func(action, reqVersion, body string) (int, string) {
		switch action {
		case "SyncFolderItems":
			if strings.Contains(body, `Id="inbox-id"`) {
				return http.StatusOK, srv.envelope(
					`<m:SyncFolderItemsResponse><m:ResponseMessages>` +
						`<m:SyncFolderItemsResponseMessage ResponseClass="Success"><m:ResponseCode>NoError</m:ResponseCode>` +
						`<m:SyncState>s-wf-1</m:SyncState><m:IncludesLastItemInRange>true</m:IncludesLastItemInRange>` +
						`<m:Changes><t:Create><t:Message><t:ItemId Id="wf-msg-1"/></t:Message></t:Create></m:Changes>` +
						`</m:SyncFolderItemsResponseMessage></m:ResponseMessages></m:SyncFolderItemsResponse>`,
				)
			}
			return http.StatusOK, srv.envelope(
				`<m:SyncFolderItemsResponse><m:ResponseMessages>` +
					`<m:SyncFolderItemsResponseMessage ResponseClass="Success"><m:ResponseCode>NoError</m:ResponseCode>` +
					`<m:SyncState>s-wf-empty</m:SyncState><m:IncludesLastItemInRange>true</m:IncludesLastItemInRange><m:Changes/>` +
					`</m:SyncFolderItemsResponseMessage></m:ResponseMessages></m:SyncFolderItemsResponse>`,
			)
		case "GetItem":
			return http.StatusOK, srv.envelope(
				`<m:GetItemResponse><m:ResponseMessages>` +
					`<m:GetItemResponseMessage ResponseClass="Success"><m:ResponseCode>NoError</m:ResponseCode><m:Items>` +
					`<t:Message><t:ItemId Id="wf-msg-1" ChangeKey="ck-w1"/><t:Subject>Workflow Hello</t:Subject>` +
					`<t:DateTimeReceived>2026-05-10T09:00:00Z</t:DateTimeReceived><t:IsRead>false</t:IsRead>` +
					`<t:From><t:Mailbox><t:Name>Sender</t:Name><t:EmailAddress>sender@example.test</t:EmailAddress><t:RoutingType>SMTP</t:RoutingType></t:Mailbox></t:From>` +
					`</t:Message></m:Items></m:GetItemResponseMessage></m:ResponseMessages></m:GetItemResponse>`,
			)
		default:
			return base(action, reqVersion, body)
		}
	})

	prov, _, _, accountID := connectSyntheticProvider(t, srv, appaccount.EwsAuthBasic)
	cache := applicationtest.NewMailCache(accountID)
	wf := appmail.NewMailWorkflow(
		accountID,
		prov,
		cache,
		appshared.NewReservationRegistry(),
		appshared.NewAccountRecovery(),
	)

	syncTime := time.Date(2026, time.May, 11, 12, 0, 0, 0, time.UTC)
	report, err := wf.SynchronizeAccount(t.Context(), syncTime, nil)
	if err != nil || report.FolderCount == 0 {
		t.Fatalf("SynchronizeAccount = (%+v, %v)", report, err)
	}
	folders, err := wf.ListCachedFolders(t.Context())
	if err != nil || len(folders) == 0 {
		t.Fatalf("ListCachedFolders = (%d, %v)", len(folders), err)
	}
	inboxID, _ := domainshared.NewFolderID("inbox-id")
	msgs, err := wf.ListCachedMessages(t.Context(), domainmail.NewFolderReference(accountID, inboxID))
	if err != nil || len(msgs) != 1 || msgs[0].ID().Value() != "wf-msg-1" {
		t.Fatalf("ListCachedMessages = (%+v, %v)", msgs, err)
	}
}
