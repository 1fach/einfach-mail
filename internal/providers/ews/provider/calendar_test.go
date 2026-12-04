package provider_test

import (
	"errors"
	"net/http"
	"slices"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	appaccount "einfach-mail/internal/application/account"
	"einfach-mail/internal/application/applicationtest"
	appcalendar "einfach-mail/internal/application/calendar"
	appshared "einfach-mail/internal/application/shared"
	domaincalendar "einfach-mail/internal/domain/calendar"
	domainshared "einfach-mail/internal/domain/shared"
)

func mustTestViewRef(t *testing.T, accountID domainshared.AccountID) domaincalendar.ViewReference {
	t.Helper()
	startDate, err := domaincalendar.NewDate(2026, time.May, 4)
	if err != nil {
		t.Fatal(err)
	}
	endDate, err := domaincalendar.NewDate(2026, time.May, 11)
	if err != nil {
		t.Fatal(err)
	}
	vr, err := domaincalendar.NewViewRange(
		time.Date(2026, time.May, 4, 0, 0, 0, 0, time.UTC),
		time.Date(2026, time.May, 11, 0, 0, 0, 0, time.UTC),
		startDate,
		endDate,
	)
	if err != nil {
		t.Fatal(err)
	}
	return domaincalendar.NewViewReference(accountID, vr)
}

func mustTimedCreation(
	t *testing.T,
	view domaincalendar.ViewReference,
	subject string,
	start, end time.Time,
	zone string,
) domaincalendar.EventCreation {
	t.Helper()
	sd, err := domaincalendar.NewDate(start.Year(), start.Month(), start.Day())
	if err != nil {
		t.Fatal(err)
	}
	ed, err := domaincalendar.NewDate(end.Year(), end.Month(), end.Day())
	if err != nil {
		t.Fatal(err)
	}
	ls, err := domaincalendar.NewLocalDateTime(sd, start.Hour(), start.Minute(), start.Second())
	if err != nil {
		t.Fatal(err)
	}
	le, err := domaincalendar.NewLocalDateTime(ed, end.Hour(), end.Minute(), end.Second())
	if err != nil {
		t.Fatal(err)
	}
	tz, err := domaincalendar.NewTimeZoneID(zone)
	if err != nil {
		t.Fatal(err)
	}
	draft, err := domaincalendar.NewTimedEventDraft(domaincalendar.TimedEventInput{
		Subject:    subject,
		LocalStart: ls,
		LocalEnd:   le,
		TimeZone:   tz,
		Start:      start.UTC(),
		End:        end.UTC(),
	})
	if err != nil {
		t.Fatal(err)
	}
	creation, err := domaincalendar.NewEventCreation(view, draft)
	if err != nil {
		t.Fatal(err)
	}
	return creation
}

func TestCalendarViewSnapshot_WindowSplittingTimeZonesAndProfiles(t *testing.T) {
	t.Parallel()

	for _, prof := range []serverProfile{profile2010RTM, profile2013RTM, profile2013SP1, profile2016} {
		t.Run(prof.name, func(t *testing.T) {
			t.Parallel()
			var srv *syntheticEWS
			var findCalls atomic.Int32
			baseHandler := defaultBootstrapHandler(&srv)

			srv = newSyntheticEWS(t, prof, true, func(action, reqVersion, body string) (int, string) {
				if action != "FindItem" {
					return baseHandler(action, reqVersion, body)
				}
				call := findCalls.Add(1)
				// Call 1: return ErrorCalendarViewRangeTooBig to force binary window split.
				if call == 1 {
					return http.StatusOK, srv.envelope(
						`<m:FindItemResponse><m:ResponseMessages>` +
							`<m:FindItemResponseMessage ResponseClass="Error"><m:ResponseCode>ErrorCalendarViewRangeTooBig</m:ResponseCode></m:FindItemResponseMessage>` +
							`</m:ResponseMessages></m:FindItemResponse>`,
					)
				}
				// Call 2: first half hits IncludesLastItemInRange="false", forcing another split.
				if call == 2 {
					return http.StatusOK, srv.envelope(
						`<m:FindItemResponse><m:ResponseMessages>` +
							`<m:FindItemResponseMessage ResponseClass="Success"><m:ResponseCode>NoError</m:ResponseCode>` +
							`<m:RootFolder IndexedPagingOffset="1" TotalItemsInView="2" IncludesLastItemInRange="false"><t:Items>` +
							`<t:CalendarItem><t:ItemId Id="ev-1"/><t:Subject>Planning</t:Subject><t:Start>2026-05-05T09:00:00Z</t:Start><t:End>2026-05-05T10:00:00Z</t:End></t:CalendarItem>` +
							`</t:Items></m:RootFolder></m:FindItemResponseMessage></m:ResponseMessages></m:FindItemResponse>`,
					)
				}
				// Leaf windows return complete ranges with overlapping duplicates,
				// stray Message/RecurringMaster entries, Windows/UTC TZ fallback, and
				// omitted IsOnlineMeeting/IsAllDayEvent/IsMeeting/IsRecurring flags.
				if strings.Contains(body, `StartDate="2026-05-04`) && call <= 4 {
					return http.StatusOK, srv.envelope(
						`<m:FindItemResponse><m:ResponseMessages>` +
							`<m:FindItemResponseMessage ResponseClass="Success"><m:ResponseCode>NoError</m:ResponseCode>` +
							`<m:RootFolder TotalItemsInView="3" IncludesLastItemInRange="true"><t:Items>` +
							// Duplicate ID across windows should deduplicate cleanly
							`<t:CalendarItem><t:ItemId Id="ev-1"/><t:Subject>Planning</t:Subject><t:Location>Room 1</t:Location><t:Start>2026-05-05T09:00:00Z</t:Start><t:End>2026-05-05T10:00:00Z</t:End><t:StartTimeZoneId>tzone://Microsoft/Utc</t:StartTimeZoneId><t:EndTimeZone Id="Pacific Standard Time"/></t:CalendarItem>` +
							// Stray non-CalendarItem must be skipped silently
							`<t:Message><t:ItemId Id="stray-msg"/><t:Subject>Ignore</t:Subject></t:Message>` +
							// RecurringMaster must be skipped in snapshot view
							`<t:CalendarItem><t:ItemId Id="ev-master"/><t:Subject>Master</t:Subject><t:Start>2026-05-05T08:00:00Z</t:Start><t:End>2026-05-05T09:00:00Z</t:End><t:CalendarItemType>RecurringMaster</t:CalendarItemType></t:CalendarItem>` +
							`</t:Items></m:RootFolder></m:FindItemResponseMessage></m:ResponseMessages></m:FindItemResponse>`,
					)
				}
				return http.StatusOK, srv.envelope(
					`<m:FindItemResponse><m:ResponseMessages>` +
						`<m:FindItemResponseMessage ResponseClass="Success"><m:ResponseCode>NoError</m:ResponseCode>` +
						`<m:RootFolder TotalItemsInView="2" IncludesLastItemInRange="true"><t:Items>` +
						`<t:CalendarItem><t:ItemId Id="ev-1"/><t:Subject>Planning</t:Subject><t:Start>2026-05-05T09:00:00Z</t:Start><t:End>2026-05-05T10:00:00Z</t:End></t:CalendarItem>` +
						`<t:CalendarItem><t:ItemId Id="ev-allday"/><t:Subject>Company Day</t:Subject><t:Start>2026-05-06T00:00:00Z</t:Start><t:End>2026-05-07T00:00:00Z</t:End><t:IsAllDayEvent>true</t:IsAllDayEvent><t:StartTimeZoneId>Customized Time Zone</t:StartTimeZoneId><t:StartTimeZone Id="W. Europe Standard Time"/></t:CalendarItem>` +
						`</t:Items></m:RootFolder></m:FindItemResponseMessage></m:ResponseMessages></m:FindItemResponse>`,
				)
			})

			prov, _, _, accountID := connectSyntheticProvider(t, srv, appaccount.EwsAuthNTLM)
			view := mustTestViewRef(t, accountID)

			strategy, err := prov.CalendarSyncStrategy(t.Context())
			if err != nil || strategy != appcalendar.SyncBySnapshot {
				t.Fatalf("CalendarSyncStrategy = (%v, %v)", strategy, err)
			}
			if _, err := prov.CalendarDeltaPage(t.Context(), view, domainshared.None[domaincalendar.DeltaLink]()); !errors.Is(err, appshared.ErrUnsupportedOperation) {
				t.Fatalf("CalendarDeltaPage err = %v", err)
			}

			snap, err := prov.CalendarViewSnapshot(t.Context(), view)
			if err != nil {
				t.Fatalf("CalendarViewSnapshot: %v", err)
			}
			if snap.ResponseBytes <= 0 {
				t.Fatalf("ResponseBytes = %d", snap.ResponseBytes)
			}
			if findCalls.Load() < 4 {
				t.Fatalf("expected recursive window splits, FindItem calls = %d", findCalls.Load())
			}
			if len(snap.Occurrences) != 2 {
				t.Fatalf("Occurrences len = %d, want 2 (%+v)", len(snap.Occurrences), snap.Occurrences)
			}
			gotIDs := []string{snap.Occurrences[0].ID().Value(), snap.Occurrences[1].ID().Value()}
			slices.Sort(gotIDs)
			if !slices.Equal(gotIDs, []string{"ev-1", "ev-allday"}) {
				t.Fatalf("got IDs %v", gotIDs)
			}
			for _, occ := range snap.Occurrences {
				if occ.ID().Value() == "ev-1" {
					if tz, ok := occ.OriginalStartTimeZone().Get(); !ok || tz != "tzone://Microsoft/Utc" {
						t.Fatalf("ev-1 OriginalStartTimeZone = (%q, %v)", tz, ok)
					}
					if tz, ok := occ.OriginalEndTimeZone().Get(); !ok || tz != "Pacific Standard Time" {
						t.Fatalf("ev-1 OriginalEndTimeZone = (%q, %v)", tz, ok)
					}
				}
				if occ.ID().Value() == "ev-allday" && !occ.Time().IsAllDay() {
					t.Fatalf("expected ev-allday to be AllDay")
				}
			}
		})
	}
}

func TestCalendar_CreateRecoverEditUpdateAndDeleteLifecycle(t *testing.T) {
	t.Parallel()

	var srv *syntheticEWS
	var findCount atomic.Int32
	var createdBody string
	baseHandler := defaultBootstrapHandler(&srv)

	// Initial event exists for LoadVersionedEvent -> UpdateEvent -> DeleteEvent
	itemChangeKey := "ck-cal-1"
	itemSubject := "Sync Review"
	itemStart := "2026-05-07T14:00:00Z"
	itemEnd := "2026-05-07T15:00:00Z"

	var failNextDelete500 atomic.Bool
	var forceFindEmptyOnce atomic.Bool

	srv = newSyntheticEWS(t, profile2013SP1, false, func(action, reqVersion, body string) (int, string) {
		switch action {
		case "CreateItem":
			createdBody = body
			return http.StatusOK, srv.envelope(
				`<m:CreateItemResponse><m:ResponseMessages>` +
					`<m:CreateItemResponseMessage ResponseClass="Success"><m:ResponseCode>NoError</m:ResponseCode>` +
					`<m:Items><t:CalendarItem><t:ItemId Id="ev-created" ChangeKey="ck-created"/></t:CalendarItem></m:Items>` +
					`</m:CreateItemResponseMessage></m:ResponseMessages></m:CreateItemResponse>`,
			)
		case "FindItem":
			findCount.Add(1)
			if forceFindEmptyOnce.Swap(false) {
				return http.StatusOK, srv.envelope(
					`<m:FindItemResponse><m:ResponseMessages>` +
						`<m:FindItemResponseMessage ResponseClass="Success"><m:ResponseCode>NoError</m:ResponseCode>` +
						`<m:RootFolder TotalItemsInView="0" IncludesLastItemInRange="true"><t:Items/></m:RootFolder>` +
						`</m:FindItemResponseMessage></m:ResponseMessages></m:FindItemResponse>`,
				)
			}
			return http.StatusOK, srv.envelope(
				`<m:FindItemResponse><m:ResponseMessages>` +
					`<m:FindItemResponseMessage ResponseClass="Success"><m:ResponseCode>NoError</m:ResponseCode>` +
					`<m:RootFolder TotalItemsInView="1" IncludesLastItemInRange="true"><t:Items>` +
					`<t:CalendarItem><t:ItemId Id="ev-created" ChangeKey="ck-created"/></t:CalendarItem>` +
					`</t:Items></m:RootFolder></m:FindItemResponseMessage></m:ResponseMessages></m:FindItemResponse>`,
			)
		case "GetItem":
			if strings.Contains(body, `Id="ev-created"`) {
				// Intentionally omit IsOnlineMeeting / IsRecurring / IsAllDayEvent / IsMeeting
				// so test proves absent flags default safely to false.
				opID := extractXMLText(createdBody, "Value")
				return http.StatusOK, srv.envelope(
					`<m:GetItemResponse><m:ResponseMessages>` +
						`<m:GetItemResponseMessage ResponseClass="Success"><m:ResponseCode>NoError</m:ResponseCode><m:Items>` +
						`<t:CalendarItem><t:ItemId Id="ev-created" ChangeKey="ck-created"/>` +
						`<t:ExtendedProperty><t:ExtendedFieldURI PropertySetId="4c2a2922-972e-54f9-bf4a-21e6b6d66d82" PropertyName="EinfachMailCalendarOperationId" PropertyType="String"/><t:Value>` + opID + `</t:Value></t:ExtendedProperty>` +
						`<t:Subject>Design Review</t:Subject><t:Start>2026-05-06T12:00:00Z</t:Start><t:End>2026-05-06T13:30:00Z</t:End>` +
						`<t:CalendarItemType>Single</t:CalendarItemType><t:StartTimeZone Id="W. Europe Standard Time"/><t:EndTimeZone Id="W. Europe Standard Time"/>` +
						`</t:CalendarItem></m:Items></m:GetItemResponseMessage></m:ResponseMessages></m:GetItemResponse>`,
				)
			}
			if strings.Contains(body, `Id="ev-meeting"`) {
				return http.StatusOK, srv.envelope(
					`<m:GetItemResponse><m:ResponseMessages>` +
						`<m:GetItemResponseMessage ResponseClass="Success"><m:ResponseCode>NoError</m:ResponseCode><m:Items>` +
						`<t:CalendarItem><t:ItemId Id="ev-meeting" ChangeKey="ck-m"/>` +
						`<t:Subject>Team Meeting</t:Subject><t:Start>2026-05-07T10:00:00Z</t:Start><t:End>2026-05-07T11:00:00Z</t:End>` +
						`<t:IsMeeting>true</t:IsMeeting></t:CalendarItem></m:Items></m:GetItemResponseMessage></m:ResponseMessages></m:GetItemResponse>`,
				)
			}
			return http.StatusOK, srv.envelope(
				`<m:GetItemResponse><m:ResponseMessages>` +
					`<m:GetItemResponseMessage ResponseClass="Success"><m:ResponseCode>NoError</m:ResponseCode><m:Items>` +
					`<t:CalendarItem><t:ItemId Id="ev-editable" ChangeKey="` + itemChangeKey + `"/>` +
					`<t:Subject>` + itemSubject + `</t:Subject><t:Start>` + itemStart + `</t:Start><t:End>` + itemEnd + `</t:End>` +
					`<t:CalendarItemType>Single</t:CalendarItemType><t:StartTimeZone Id="Pacific Standard Time"/><t:EndTimeZone Id="Pacific Standard Time"/>` +
					`</t:CalendarItem></m:Items></m:GetItemResponseMessage></m:ResponseMessages></m:GetItemResponse>`,
			)
		case "UpdateItem":
			itemChangeKey = "ck-cal-2"
			itemSubject = "Updated Sync"
			itemStart = "2026-05-08T16:00:00Z"
			itemEnd = "2026-05-08T17:00:00Z"
			if !strings.Contains(body, `ConflictResolution="NeverOverwrite"`) || !strings.Contains(body, `SendMeetingInvitationsOrCancellations="SendToNone"`) {
				t.Fatalf("unexpected UpdateItem attrs: %s", body)
			}
			return http.StatusOK, srv.envelope(
				`<m:UpdateItemResponse><m:ResponseMessages>` +
					`<m:UpdateItemResponseMessage ResponseClass="Success"><m:ResponseCode>NoError</m:ResponseCode>` +
					`<m:Items><t:CalendarItem><t:ItemId Id="ev-editable" ChangeKey="ck-cal-2"/></t:CalendarItem></m:Items>` +
					`</m:UpdateItemResponseMessage></m:ResponseMessages></m:UpdateItemResponse>`,
			)
		case "DeleteItem":
			if failNextDelete500.Swap(false) {
				return http.StatusInternalServerError, "server crash"
			}
			return http.StatusOK, srv.envelope(
				`<m:DeleteItemResponse><m:ResponseMessages>` +
					`<m:DeleteItemResponseMessage ResponseClass="Success"><m:ResponseCode>NoError</m:ResponseCode></m:DeleteItemResponseMessage>` +
					`</m:ResponseMessages></m:DeleteItemResponse>`,
			)
		default:
			return baseHandler(action, reqVersion, body)
		}
	})

	prov, _, _, accountID := connectSyntheticProvider(t, srv, appaccount.EwsAuthBasic)
	view := mustTestViewRef(t, accountID)

	// 1. CreateEvent attaches marker before Start/End and UTC whole-second timestamps.
	creation := mustTimedCreation(
		t,
		view,
		"Design Review",
		time.Date(2026, time.May, 6, 12, 0, 0, 500, time.UTC),
		time.Date(2026, time.May, 6, 13, 30, 0, 0, time.UTC),
		"Europe/Berlin",
	)
	createdOcc, err := prov.CreateEvent(t.Context(), creation)
	if err != nil {
		t.Fatalf("CreateEvent: %v", err)
	}
	if createdOcc.ID().Value() != "ev-created" {
		t.Fatalf("created ID = %q", createdOcc.ID().Value())
	}
	if !containsAll(createdBody, "TimeZoneContext>", "W. Europe Standard Time", "EinfachMailCalendarOperationId", "2026-05-06T12:00:00Z") {
		t.Fatalf("unexpected CreateItem SOAP body: %s", createdBody)
	}
	extPos := strings.Index(createdBody, "ExtendedProperty>")
	startPos := strings.Index(createdBody, "Start>")
	if extPos < 0 || startPos < 0 || extPos > startPos {
		t.Fatalf("ExtendedProperty must precede Start inside CalendarItem: %s", createdBody)
	}

	// 2. CheckEventCreationStatus & RecoverEventCreation (found vs proved rejected).
	recovered, err := prov.RecoverEventCreation(t.Context(), creation)
	if err != nil || recovered.ID().Value() != "ev-created" {
		t.Fatalf("RecoverEventCreation = (%+v, %v)", recovered, err)
	}
	forceFindEmptyOnce.Store(true)
	if _, err := prov.CheckEventCreationStatus(t.Context(), creation); !errors.Is(err, appcalendar.ErrEventCreationRejected) {
		t.Fatalf("expected ErrEventCreationRejected, got %v", err)
	}

	// 3. Meeting event cannot be edited; standalone event loads cleanly.
	var meetingTP domaincalendar.OccurrenceTimePatch
	meetingTP.SetStart(time.Date(2026, time.May, 7, 10, 0, 0, 0, time.UTC))
	meetingTP.SetEnd(time.Date(2026, time.May, 7, 11, 0, 0, 0, time.UTC))
	meetingTP.SetIsAllDay(false)
	var meetingPatch domaincalendar.OccurrencePatch
	meetingPatch.SetSubject(domainshared.Some("Team Meeting"))
	meetingPatch.SetTime(meetingTP)
	meetingID, _ := domainshared.NewEventID("ev-meeting")
	meetingOcc, err := meetingPatch.NewOccurrence(view, meetingID)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := prov.LoadVersionedEvent(t.Context(), meetingOcc); !errors.Is(err, appcalendar.ErrEventNotEditable) {
		t.Fatalf("expected ErrEventNotEditable for meeting, got %v", err)
	}

	var editTP domaincalendar.OccurrenceTimePatch
	editTP.SetStart(time.Date(2026, time.May, 7, 14, 0, 0, 0, time.UTC))
	editTP.SetEnd(time.Date(2026, time.May, 7, 15, 0, 0, 0, time.UTC))
	editTP.SetIsAllDay(false)
	var editPatch domaincalendar.OccurrencePatch
	editPatch.SetSubject(domainshared.Some("Sync Review"))
	editPatch.SetTime(editTP)
	editableID, _ := domainshared.NewEventID("ev-editable")
	editableOcc, err := editPatch.NewOccurrence(view, editableID)
	if err != nil {
		t.Fatal(err)
	}

	versioned, err := prov.LoadVersionedEvent(t.Context(), editableOcc)
	if err != nil {
		t.Fatalf("LoadVersionedEvent: %v", err)
	}
	if versioned.Version().Value() != "ck-cal-1" {
		t.Fatalf("Version = %q", versioned.Version().Value())
	}

	// 4. UpdateEvent -> DeleteEvent (stale fails with ErrEventChanged, fresh 500 -> ErrDeleteOutcomeUnknown without retry).
	updDraft, err := domaincalendar.NewTimedEventUpdateDraft(
		"Updated Sync",
		time.Date(2026, time.May, 8, 16, 0, 0, 0, time.UTC),
		time.Date(2026, time.May, 8, 17, 0, 0, 0, time.UTC),
	)
	if err != nil {
		t.Fatal(err)
	}
	updateReq, err := domaincalendar.NewEventUpdate(versioned, updDraft)
	if err != nil {
		t.Fatal(err)
	}
	updatedOcc, err := prov.UpdateEvent(t.Context(), updateReq)
	if err != nil {
		t.Fatalf("UpdateEvent: %v", err)
	}
	if subj, _ := updatedOcc.Subject().Get(); subj != "Updated Sync" {
		t.Fatalf("updated Subject = %q", subj)
	}

	// Using old versioned event fails preflight with ErrEventChanged before DeleteItem is sent.
	reqsBefore := len(srv.recorded())
	if err := prov.DeleteEvent(t.Context(), versioned); !errors.Is(err, appcalendar.ErrEventChanged) {
		t.Fatalf("stale DeleteEvent err = %v", err)
	}
	for _, r := range srv.recorded()[reqsBefore:] {
		if r.Action == "DeleteItem" {
			t.Fatalf("preflight should have blocked stale DeleteItem")
		}
	}

	// Reload fresh version and verify 500 returns ErrDeleteOutcomeUnknown with no auto-retry.
	freshVersioned, err := prov.LoadVersionedEvent(t.Context(), updatedOcc)
	if err != nil {
		t.Fatal(err)
	}
	failNextDelete500.Store(true)
	if err := prov.DeleteEvent(t.Context(), freshVersioned); !errors.Is(err, appcalendar.ErrDeleteOutcomeUnknown) {
		t.Fatalf("500 DeleteEvent err = %v", err)
	}
	deleteCalls := 0
	for _, r := range srv.recorded() {
		if r.Action == "DeleteItem" {
			deleteCalls++
		}
	}
	if deleteCalls != 1 {
		t.Fatalf("DeleteItem retry count = %d, want exact 1 dispatch", deleteCalls)
	}

	// Retry manually after recovery -> succeeds.
	if err := prov.DeleteEvent(t.Context(), freshVersioned); err != nil {
		t.Fatalf("DeleteEvent retry: %v", err)
	}
}

func TestCalendarWorkflow_EndToEndWithEWSProvider(t *testing.T) {
	t.Parallel()

	var srv *syntheticEWS
	baseHandler := defaultBootstrapHandler(&srv)
	srv = newSyntheticEWS(t, profile2016, true, func(action, reqVersion, body string) (int, string) {
		switch action {
		case "FindItem":
			return http.StatusOK, srv.envelope(
				`<m:FindItemResponse><m:ResponseMessages>` +
					`<m:FindItemResponseMessage ResponseClass="Success"><m:ResponseCode>NoError</m:ResponseCode>` +
					`<m:RootFolder TotalItemsInView="1" IncludesLastItemInRange="true"><t:Items>` +
					`<t:CalendarItem><t:ItemId Id="ev-wf-1"/><t:Subject>Standup</t:Subject><t:Start>2026-05-05T09:00:00Z</t:Start><t:End>2026-05-05T09:30:00Z</t:End></t:CalendarItem>` +
					`</t:Items></m:RootFolder></m:FindItemResponseMessage></m:ResponseMessages></m:FindItemResponse>`,
			)
		default:
			return baseHandler(action, reqVersion, body)
		}
	})

	prov, _, _, accountID := connectSyntheticProvider(t, srv, appaccount.EwsAuthAutomatic)
	view := mustTestViewRef(t, accountID)

	cache := applicationtest.NewCalendarCache(accountID)
	wf := appcalendar.NewCalendarWorkflow(
		accountID,
		prov,
		cache,
		appshared.NewReservationRegistry(),
		appshared.NewAccountRecovery(),
	)

	report, err := wf.SyncView(t.Context(), view)
	if err != nil || report.ResponseCount != 1 {
		t.Fatalf("CalendarWorkflow.SyncView = (%+v, %v)", report, err)
	}
	snap, err := wf.LoadCachedView(t.Context(), view)
	if err != nil {
		t.Fatalf("LoadCachedView: %v", err)
	}
	if len(snap.Events) != 1 || snap.Events[0].ID().Value() != "ev-wf-1" {
		t.Fatalf("cached Events = %+v", snap.Events)
	}
	if snap.WriteReadiness != appshared.CalendarWriteReady {
		t.Fatalf("expected WriteReadiness == CalendarWriteReady after SyncView, got %v", snap.WriteReadiness)
	}
}
