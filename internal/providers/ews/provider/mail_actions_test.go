package provider_test

import (
	"errors"
	"net/http"
	"strings"
	"sync"
	"testing"

	appaccount "einfach-mail/internal/application/account"
	appmail "einfach-mail/internal/application/mail"
	domainmail "einfach-mail/internal/domain/mail"
	domainshared "einfach-mail/internal/domain/shared"
	"einfach-mail/internal/providers/ews/wire"
)

func TestMailActions_ReadStateSuppressReceiptsAndSafeReauth(t *testing.T) {
	t.Parallel()
	for _, prof := range []serverProfile{profile2010RTM, profile2013RTM, profile2013SP1, profile2016} {
		t.Run(prof.name, func(t *testing.T) {
			t.Parallel()
			var mu sync.Mutex
			var actions []string
			var updateAttr bool
			var srv *syntheticEWS
			base := defaultBootstrapHandler(&srv)

			srv = newSyntheticEWS(t, prof, true, func(action, reqVersion, body string) (int, string) {
				mu.Lock()
				actions = append(actions, action)
				mu.Unlock()
				switch action {
				case "GetItem":
					return http.StatusOK, srv.envelope(
						`<m:GetItemResponse><m:ResponseMessages>` +
							`<m:GetItemResponseMessage ResponseClass="Success"><m:ResponseCode>NoError</m:ResponseCode><m:Items>` +
							`<t:MeetingRequest><t:ItemId Id="m1" ChangeKey="ck-1"/><t:IsRead>false</t:IsRead>` +
							`<t:ExtendedProperty><t:ExtendedFieldURI PropertyTag="0xe07" PropertyType="Integer"/><t:Value>256</t:Value></t:ExtendedProperty>` +
							`</t:MeetingRequest></m:Items></m:GetItemResponseMessage></m:ResponseMessages></m:GetItemResponse>`,
					)
				case "CreateItem":
					if !strings.Contains(body, `<SuppressReadReceipt`) {
						t.Errorf("unexpected CreateItem: %s", body)
					}
					return http.StatusOK, srv.envelope(
						`<m:CreateItemResponse><m:ResponseMessages>` +
							`<m:CreateItemResponseMessage ResponseClass="Success"><m:ResponseCode>NoError</m:ResponseCode><m:Items/></m:CreateItemResponseMessage>` +
							`</m:ResponseMessages></m:CreateItemResponse>`,
					)
				case "UpdateItem":
					mu.Lock()
					updateAttr = strings.Contains(body, `SuppressReadReceipts="true"`)
					mu.Unlock()
					if !strings.Contains(body, `ConflictResolution="AlwaysOverwrite"`) {
						t.Errorf("expected AlwaysOverwrite in UpdateItem: %s", body)
					}
					return http.StatusOK, srv.envelope(
						`<m:UpdateItemResponse><m:ResponseMessages>` +
							`<m:UpdateItemResponseMessage ResponseClass="Success"><m:ResponseCode>NoError</m:ResponseCode><m:Items>` +
							`<t:MeetingRequest><t:ItemId Id="m1" ChangeKey="ck-2"/></t:MeetingRequest>` +
							`</m:Items></m:UpdateItemResponseMessage></m:ResponseMessages></m:UpdateItemResponse>`,
					)
				default:
					return base(action, reqVersion, body)
				}
			})

			prov, _, _, accountID := connectSyntheticProvider(t, srv, appaccount.EwsAuthNTLM)
			fid, _ := domainshared.NewFolderID("inbox-id")
			mid, _ := domainshared.NewMessageID("m1")
			folder := domainmail.NewFolderReference(accountID, fid)

			// Force IIS connection auth revocation to prove safe 1x 401 re-auth before write dispatch.
			srv.ntlm.Revoke()

			state, err := prov.SetMessageReadState(t.Context(), folder, mid, domainmail.ReadStateRead)
			if err != nil || state != domainmail.ReadStateRead {
				t.Fatalf("SetMessageReadState = %v, %v", state, err)
			}

			mu.Lock()
			gotActions := append([]string(nil), actions...)
			gotAttr := updateAttr
			mu.Unlock()

			sawPreSend := strings.Contains(strings.Join(gotActions, ","), "CreateItem")
			if prof.negotiated >= wire.Exchange2013SP1 {
				if !gotAttr || sawPreSend {
					t.Fatalf("%s: expected SuppressReadReceipts attr without CreateItem; attr=%v actions=%v", prof.name, gotAttr, gotActions)
				}
			} else {
				if gotAttr || !sawPreSend {
					t.Fatalf("%s: expected pre-send SuppressReadReceipt without attr; attr=%v actions=%v", prof.name, gotAttr, gotActions)
				}
			}
		})
	}
}

func TestMailActions_FollowUpFlagsMoveCopyJunkDeleteAndMarkFolderRead(t *testing.T) {
	t.Parallel()
	for _, prof := range []serverProfile{profile2010RTM, profile2013RTM, profile2016} {
		t.Run(prof.name, func(t *testing.T) {
			t.Parallel()
			var mu sync.Mutex
			var sawDeleteField, sawMarkAll, sawMarkAsJunk, sawMoveFallback bool
			var srv *syntheticEWS
			base := defaultBootstrapHandler(&srv)

			srv = newSyntheticEWS(t, prof, false, func(action, reqVersion, body string) (int, string) {
				switch action {
				case "GetItem":
					return http.StatusOK, srv.envelope(
						`<m:GetItemResponse><m:ResponseMessages>` +
							`<m:GetItemResponseMessage ResponseClass="Success"><m:ResponseCode>NoError</m:ResponseCode><m:Items>` +
							`<t:Message><t:ItemId Id="m1" ChangeKey="ck-1"/></t:Message>` +
							`</m:Items></m:GetItemResponseMessage></m:ResponseMessages></m:GetItemResponse>`,
					)
				case "UpdateItem":
					if strings.Contains(body, `<DeleteItemField`) && strings.Contains(body, `0x1090`) {
						mu.Lock()
						sawDeleteField = true
						mu.Unlock()
					}
					if strings.Contains(body, `Id="u1"`) && strings.Contains(body, `Id="u2"`) {
						return http.StatusOK, srv.envelope(
							`<m:UpdateItemResponse><m:ResponseMessages>` +
								`<m:UpdateItemResponseMessage ResponseClass="Success"><m:ResponseCode>NoError</m:ResponseCode><m:Items><t:Message><t:ItemId Id="u1" ChangeKey="ck-u1b"/></t:Message></m:Items></m:UpdateItemResponseMessage>` +
								`<m:UpdateItemResponseMessage ResponseClass="Success"><m:ResponseCode>NoError</m:ResponseCode><m:Items><t:Message><t:ItemId Id="u2" ChangeKey="ck-u2b"/></t:Message></m:Items></m:UpdateItemResponseMessage>` +
								`</m:ResponseMessages></m:UpdateItemResponse>`,
						)
					}
					return http.StatusOK, srv.envelope(
						`<m:UpdateItemResponse><m:ResponseMessages>` +
							`<m:UpdateItemResponseMessage ResponseClass="Success"><m:ResponseCode>NoError</m:ResponseCode><m:Items>` +
							`<t:Message><t:ItemId Id="m1" ChangeKey="ck-2"/></t:Message>` +
							`</m:Items></m:UpdateItemResponseMessage></m:ResponseMessages></m:UpdateItemResponse>`,
					)
				case "FindItem":
					return http.StatusOK, srv.envelope(
						`<m:FindItemResponse><m:ResponseMessages>` +
							`<m:FindItemResponseMessage ResponseClass="Success"><m:ResponseCode>NoError</m:ResponseCode>` +
							`<m:RootFolder TotalItemsInView="2" IncludesLastItemInRange="true"><t:Items>` +
							`<t:Message><t:ItemId Id="u1" ChangeKey="ck-u1"/></t:Message>` +
							`<t:Message><t:ItemId Id="u2" ChangeKey="ck-u2"/></t:Message>` +
							`</t:Items></m:RootFolder></m:FindItemResponseMessage></m:ResponseMessages></m:FindItemResponse>`,
					)
				case "MarkAllItemsAsRead":
					mu.Lock()
					sawMarkAll = true
					mu.Unlock()
					return http.StatusOK, srv.envelope(
						`<m:MarkAllItemsAsReadResponse><m:ResponseMessages>` +
							`<m:MarkAllItemsAsReadResponseMessage ResponseClass="Success"><m:ResponseCode>NoError</m:ResponseCode></m:MarkAllItemsAsReadResponseMessage>` +
							`</m:ResponseMessages></m:MarkAllItemsAsReadResponse>`,
					)
				case "MoveItem":
					if strings.Contains(body, `Id="junk-id"`) {
						mu.Lock()
						sawMoveFallback = true
						mu.Unlock()
					}
					if prof.negotiated < wire.Exchange2010SP1 {
						// Pre-2010 SP1 returns no new ItemId.
						return http.StatusOK, srv.envelope(
							`<m:MoveItemResponse><m:ResponseMessages>` +
								`<m:MoveItemResponseMessage ResponseClass="Success"><m:ResponseCode>NoError</m:ResponseCode><m:Items/></m:MoveItemResponseMessage>` +
								`</m:ResponseMessages></m:MoveItemResponse>`,
						)
					}
					return http.StatusOK, srv.envelope(
						`<m:MoveItemResponse><m:ResponseMessages>` +
							`<m:MoveItemResponseMessage ResponseClass="Success"><m:ResponseCode>NoError</m:ResponseCode><m:Items><t:Message><t:ItemId Id="moved-1"/></t:Message></m:Items></m:MoveItemResponseMessage>` +
							`</m:ResponseMessages></m:MoveItemResponse>`,
					)
				case "CopyItem":
					if prof.negotiated < wire.Exchange2010SP1 {
						return http.StatusOK, srv.envelope(
							`<m:CopyItemResponse><m:ResponseMessages>` +
								`<m:CopyItemResponseMessage ResponseClass="Success"><m:ResponseCode>NoError</m:ResponseCode><m:Items/></m:CopyItemResponseMessage>` +
								`</m:ResponseMessages></m:CopyItemResponse>`,
						)
					}
					return http.StatusOK, srv.envelope(
						`<m:CopyItemResponse><m:ResponseMessages>` +
							`<m:CopyItemResponseMessage ResponseClass="Success"><m:ResponseCode>NoError</m:ResponseCode><m:Items><t:Message><t:ItemId Id="copied-1"/></t:Message></m:Items></m:CopyItemResponseMessage>` +
							`</m:ResponseMessages></m:CopyItemResponse>`,
					)
				case "MarkAsJunk":
					mu.Lock()
					sawMarkAsJunk = true
					mu.Unlock()
					return http.StatusOK, srv.envelope(
						`<m:MarkAsJunkResponse><m:ResponseMessages>` +
							`<m:MarkAsJunkResponseMessage ResponseClass="Success"><m:ResponseCode>NoError</m:ResponseCode><m:MovedItemId Id="junked-1"/></m:MarkAsJunkResponseMessage>` +
							`</m:ResponseMessages></m:MarkAsJunkResponse>`,
					)
				case "DeleteItem":
					return http.StatusOK, srv.envelope(
						`<m:DeleteItemResponse><m:ResponseMessages>` +
							`<m:DeleteItemResponseMessage ResponseClass="Error"><m:ResponseCode>ErrorItemNotFound</m:ResponseCode></m:DeleteItemResponseMessage>` +
							`</m:ResponseMessages></m:DeleteItemResponse>`,
					)
				default:
					return base(action, reqVersion, body)
				}
			})

			prov, _, _, accountID := connectSyntheticProvider(t, srv, appaccount.EwsAuthBasic)
			inboxFID, _ := domainshared.NewFolderID("inbox-id")
			archiveFID, _ := domainshared.NewFolderID("archive-id")
			junkFID, _ := domainshared.NewFolderID("junk-id")
			inbox := domainmail.NewFolderReference(accountID, inboxFID)
			archive := domainmail.NewFolderReference(accountID, archiveFID)
			mid, _ := domainshared.NewMessageID("m1")

			for _, flag := range []domainmail.FollowUpFlagStatus{
				domainmail.FollowUpFlagged,
				domainmail.FollowUpComplete,
				domainmail.FollowUpNotFlagged,
			} {
				got, err := prov.SetMessageFollowUpFlagStatus(t.Context(), inbox, mid, flag)
				if err != nil || got != flag {
					t.Fatalf("flag(%v) = %v, %v", flag, got, err)
				}
			}

			report, err := prov.MarkFolderRead(t.Context(), inbox)
			if err != nil {
				t.Fatalf("MarkFolderRead err = %v", err)
			}
			if prof.negotiated >= wire.Exchange2013 {
				if report.Kind() != appmail.MarkFolderReadFolderLevel || !sawMarkAll {
					t.Fatalf("expected MarkAllItemsAsRead on %s", prof.name)
				}
			} else {
				if report.Kind() != appmail.MarkFolderReadItems || report.Counts().Breakdown().Confirmed != 2 {
					t.Fatalf("expected batched MarkFolderRead on %s: %+v", prof.name, report)
				}
			}

			movedID, moveErr := prov.MoveMessage(t.Context(), inbox, mid, archive)
			copiedID, copyErr := prov.CopyMessage(t.Context(), inbox, mid, archive)
			if prof.negotiated < wire.Exchange2010SP1 {
				if !errors.Is(moveErr, appmail.ErrMoveOutcomeUnknown) || !errors.Is(copyErr, appmail.ErrCopyOutcomeUnknown) {
					t.Fatalf("expected resync fallback errors on %s: move=%v copy=%v", prof.name, moveErr, copyErr)
				}
			} else {
				if moveErr != nil || movedID.Value() != "moved-1" || copyErr != nil || copiedID.Value() != "copied-1" {
					t.Fatalf("move/copy on %s: %v/%v %v/%v", prof.name, movedID, moveErr, copiedID, copyErr)
				}
			}

			junkID, junkErr := prov.SetJunkStatus(t.Context(), inbox, mid, domainmail.JunkStatusJunk, junkFID)
			if prof.negotiated >= wire.Exchange2013 {
				if junkErr != nil || junkID.Value() != "junked-1" || !sawMarkAsJunk {
					t.Fatalf("expected MarkAsJunk on %s: %v, %v", prof.name, junkID, junkErr)
				}
			} else {
				if !sawMoveFallback || !errors.Is(junkErr, appmail.ErrMoveOutcomeUnknown) {
					t.Fatalf("expected MoveItem fallback on %s: saw=%v err=%v", prof.name, sawMoveFallback, junkErr)
				}
			}

			// DeleteItem treats ErrorItemNotFound as idempotent success.
			if err := prov.DeleteMessage(t.Context(), inbox, mid, wire.DeleteMoveToDeletedItems); err != nil {
				t.Fatalf("DeleteMessage idempotent err = %v", err)
			}

			mu.Lock()
			okDeleteField := sawDeleteField
			mu.Unlock()
			if !okDeleteField {
				t.Fatal("expected DeleteItemField when clearing follow-up flag")
			}
		})
	}
}

func TestMailActions_NoRetryOnUncertainWrite500(t *testing.T) {
	t.Parallel()
	var mu sync.Mutex
	updates := 0
	var srv *syntheticEWS
	base := defaultBootstrapHandler(&srv)

	srv = newSyntheticEWS(t, profile2016, false, func(action, reqVersion, body string) (int, string) {
		switch action {
		case "GetItem":
			return http.StatusOK, srv.envelope(
				`<m:GetItemResponse><m:ResponseMessages>` +
					`<m:GetItemResponseMessage ResponseClass="Success"><m:ResponseCode>NoError</m:ResponseCode><m:Items>` +
					`<t:Message><t:ItemId Id="m1" ChangeKey="ck-1"/></t:Message>` +
					`</m:Items></m:GetItemResponseMessage></m:ResponseMessages></m:GetItemResponse>`,
			)
		case "UpdateItem":
			mu.Lock()
			updates++
			mu.Unlock()
			return http.StatusInternalServerError, "<html>gateway error</html>"
		default:
			return base(action, reqVersion, body)
		}
	})

	prov, _, _, accountID := connectSyntheticProvider(t, srv, appaccount.EwsAuthBasic)
	fid, _ := domainshared.NewFolderID("inbox-id")
	mid, _ := domainshared.NewMessageID("m1")
	_, err := prov.SetMessageReadState(t.Context(), domainmail.NewFolderReference(accountID, fid), mid, domainmail.ReadStateRead)
	if !errors.Is(err, appmail.ErrMessageUpdateOutcomeUnknown) {
		t.Fatalf("expected ErrMessageUpdateOutcomeUnknown, got %v", err)
	}
	mu.Lock()
	count := updates
	mu.Unlock()
	if count != 1 {
		t.Fatalf("uncertain write must never retry; got %d UpdateItem attempts", count)
	}
}
