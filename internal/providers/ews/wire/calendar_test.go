package wire

import (
	"context"
	"errors"
	"testing"
	"time"
)

var (
	viewStart = time.Date(2026, 5, 1, 0, 0, 0, 0, time.UTC)
	viewEnd   = viewStart.Add(8 * 24 * time.Hour)
)

func TestFindItem_CalendarView(t *testing.T) {
	t.Parallel()
	op := FindItem{
		Folders:      FolderIDs{Distinguished("calendar")},
		Shape:        ItemShape{BaseShape: ShapeIDOnly},
		CalendarView: &CalendarView{Start: viewStart, End: viewEnd, MaxEntries: 100},
	}
	assertOrder(t, encode(t, op, Exchange2007SP1),
		`<FindItem xmlns="`+NSMessages+`" Traversal="Shallow">`, `<ItemShape>`,
		`<CalendarView MaxEntriesReturned="100" StartDate="2026-05-01T00:00:00Z" EndDate="2026-05-09T00:00:00Z">`,
		`<ParentFolderIds>`, `Id="calendar"`)

	for name, bad := range map[string]FindItem{
		"no view":           {Folders: op.Folders},
		"two views":         {Folders: op.Folders, CalendarView: op.CalendarView, IndexedPage: &IndexedPageItemView{}},
		"view restriction":  {Folders: op.Folders, CalendarView: op.CalendarView, Restriction: Comparison{Op: "IsEqualTo", Path: FieldURI{FieldURI: "item:Subject"}}},
		"inverted window":   {Folders: op.Folders, CalendarView: &CalendarView{Start: viewEnd, End: viewStart}},
		"no parent folders": {CalendarView: op.CalendarView},
	} {
		if _, err := EncodeRequest(bad, Exchange2010); err == nil {
			t.Errorf("%s: expected error", name)
		}
	}
}

func TestFindItem_IndexedRestriction(t *testing.T) {
	t.Parallel()
	op := FindItem{
		Folders:     FolderIDs{Distinguished("contacts")},
		Shape:       ItemShape{BaseShape: ShapeIDOnly},
		IndexedPage: &IndexedPageItemView{MaxEntries: 50, Offset: 100},
		Restriction: And{
			Comparison{Op: "IsGreaterThan", Path: FieldURI{FieldURI: "item:LastModifiedTime"}, Value: "2026-01-01T00:00:00Z"},
			Or{Comparison{Op: "IsEqualTo", Path: FieldURI{FieldURI: "item:ItemClass"}, Value: "IPM.Contact"}},
		},
	}
	assertOrder(t, encode(t, op, Exchange2010),
		`<IndexedPageItemView MaxEntriesReturned="50" Offset="100" BasePoint="Beginning">`,
		`<Restriction>`, `<And`, `<IsGreaterThan`, `FieldURI="item:LastModifiedTime"`,
		`<FieldURIOrConstant`, `<Constant Value="2026-01-01T00:00:00Z">`, `</IsGreaterThan>`,
		`<Or`, `<IsEqualTo`, `Value="IPM.Contact"`, `</Or>`, `</And>`, `</Restriction>`, `<ParentFolderIds>`)
}

func TestFindItemRoot_Complete(t *testing.T) {
	t.Parallel()
	resp := decode[FindItemResponse](t, `<m:FindItemResponse><m:ResponseMessages><m:FindItemResponseMessage ResponseClass="Success">
<m:ResponseCode>NoError</m:ResponseCode><m:RootFolder TotalItemsInView="1" IncludesLastItemInRange="false">
<t:Items><t:CalendarItem><t:ItemId Id="ev"/><t:Start>2026-05-01T09:00:00Z</t:Start><t:End>2026-05-01T10:00:00Z</t:End>
<t:StartTimeZone Id="W. Europe Standard Time" Name="(UTC+01:00) Amsterdam"/></t:CalendarItem></t:Items>
</m:RootFolder></m:FindItemResponseMessage></m:ResponseMessages></m:FindItemResponse>`)
	msg, _ := resp.Messages.Single()
	if msg.RootFolder.Complete() || msg.RootFolder.TotalItemsInView != 1 {
		t.Fatalf("root = %+v", msg.RootFolder)
	}
	ev := msg.RootFolder.Items.Items[0]
	if ev.Kind() != "CalendarItem" || ev.IsAllDayEvent || ev.EventLocation().String() != "Europe/Berlin" {
		t.Fatalf("event = %+v (%s)", ev, ev.EventLocation())
	}
	if !(FindItemRoot{}).Complete() {
		t.Fatal("an omitted IncludesLastItemInRange means complete")
	}
}

func TestItem_EventLocationFallbacks(t *testing.T) {
	t.Parallel()
	utc := Item{CalendarFields: CalendarFields{StartTimeZone: &TimeZoneRef{ID: "tzone://Microsoft/Utc"}}}
	if utc.EventLocation() != time.UTC {
		t.Fatalf("tzone utc = %s", utc.EventLocation())
	}
	legacy := Item{CalendarFields: CalendarFields{StartTimeZone: &TimeZoneRef{ID: "Customized Time Zone"}, EndTimeZoneID: "Tokyo Standard Time"}}
	if legacy.EventLocation().String() != "Asia/Tokyo" {
		t.Fatalf("fallback = %s", legacy.EventLocation())
	}
}

// windowServer answers calendar windows from a fixed event list, reporting
// an incomplete window or a range error above a per-window limit.
type windowServer struct {
	events  []Item
	limit   int
	tooBig  bool
	windows int
}

func (s *windowServer) fetch(_ context.Context, start, end time.Time) (FindItemRoot, error) {
	s.windows++
	var hits []Item
	for _, ev := range s.events {
		if ev.Start.Before(end) && ev.End.After(start) {
			hits = append(hits, ev)
		}
	}
	if len(hits) > s.limit {
		if s.tooBig {
			return FindItemRoot{}, &ResponseError{Code: CodeCalendarViewRangeTooBig}
		}
		incomplete := false
		return FindItemRoot{IncludesLastItemInRange: &incomplete, Items: List[Item]{Items: hits[:s.limit]}}, nil
	}
	return FindItemRoot{Items: List[Item]{Items: hits}}, nil
}

func event(id string, start time.Time, d time.Duration) Item {
	return Item{ItemID: ItemID{ID: id}, CalendarFields: CalendarFields{Start: NewDateTime(start), End: NewDateTime(start.Add(d))}}
}

func TestCollectCalendarView_SplitsAndDedupes(t *testing.T) {
	t.Parallel()
	events := []Item{
		event("a", viewStart.Add(time.Hour), time.Hour),
		event("b", viewStart.Add(26*time.Hour), time.Hour),
		event("spanning", viewStart.Add(90*time.Hour), 12*time.Hour), // crosses the 4-day midpoint.
		event("c", viewStart.Add(120*time.Hour), time.Hour),
		event("d", viewStart.Add(170*time.Hour), time.Hour),
	}
	for _, tooBig := range []bool{false, true} {
		srv := &windowServer{events: events, limit: 2, tooBig: tooBig}
		got, err := CollectCalendarView(t.Context(), srv.fetch, viewStart, viewEnd, time.Hour)
		if err != nil {
			t.Fatalf("tooBig=%v: %v", tooBig, err)
		}
		ids := map[string]int{}
		for _, it := range got {
			ids[it.ItemID.ID]++
		}
		if len(got) != len(events) || ids["spanning"] != 1 {
			t.Fatalf("tooBig=%v: collected %v", tooBig, ids)
		}
		if srv.windows < 3 {
			t.Fatalf("tooBig=%v: expected window splits, got %d fetches", tooBig, srv.windows)
		}
	}
}

func TestCollectCalendarView_Errors(t *testing.T) {
	t.Parallel()
	dense := &windowServer{limit: 1, events: []Item{
		event("x", viewStart, time.Minute), event("y", viewStart.Add(time.Second), time.Minute),
	}}
	if _, err := CollectCalendarView(t.Context(), dense.fetch, viewStart, viewEnd, time.Hour); !errors.Is(err, ErrCalendarWindowTooDense) {
		t.Fatalf("dense err = %v", err)
	}
	boom := errors.New("network down")
	failing := func(context.Context, time.Time, time.Time) (FindItemRoot, error) { return FindItemRoot{}, boom }
	if _, err := CollectCalendarView(t.Context(), failing, viewStart, viewEnd, time.Hour); !errors.Is(err, boom) {
		t.Fatalf("fetch err = %v", err)
	}
}

func TestCreateCalendarItem(t *testing.T) {
	t.Parallel()
	op := CreateCalendarItem{
		Folder: FolderID{ID: "cal", ChangeKey: "ck"},
		Event: CalendarEvent{
			Subject:  "Planning",
			Body:     &Body{Type: "Text", Content: "agenda"},
			Start:    time.Date(2026, 5, 4, 9, 0, 0, 500, time.UTC),
			End:      time.Date(2026, 5, 4, 10, 0, 0, 0, time.UTC),
			Location: "Room 1",
			TimeZone: "W. Europe Standard Time",
		},
	}
	got := encode(t, op, Exchange2010)
	assertOrder(t, got,
		`<TimeZoneContext`, `<TimeZoneDefinition Id="W. Europe Standard Time">`,
		`<CreateItem xmlns="`+NSMessages+`" SendMeetingInvitations="SendToNone">`,
		`<SavedItemFolderId>`, `Id="cal"></FolderId>`,
		`<CalendarItem`, `<Subject>Planning</Subject>`, `<Body BodyType="Text">agenda</Body>`,
		`<Start>2026-05-04T09:00:00Z</Start>`, `<End>2026-05-04T10:00:00Z</End>`,
		`<IsAllDayEvent>false</IsAllDayEvent>`, `<Location>Room 1</Location>`,
		`<StartTimeZone Id="W. Europe Standard Time">`, `<EndTimeZone Id="W. Europe Standard Time">`)
	assertAbsent(t, got, `ChangeKey="ck"`)

	legacy := encode(t, op, Exchange2007SP1)
	assertAbsent(t, legacy, `TimeZoneContext`, `StartTimeZone`, `EndTimeZone`)
	assertOrder(t, legacy, `<Start>2026-05-04T09:00:00Z</Start>`)

	op.Event.End = op.Event.Start
	if _, err := EncodeRequest(op, Exchange2010); err == nil {
		t.Fatal("zero-length event must fail")
	}
}

func TestUpdateCalendarItem(t *testing.T) {
	t.Parallel()
	start := time.Date(2026, 5, 4, 9, 0, 0, 0, time.UTC)
	empty, subject := "", "Renamed"
	patch := CalendarPatch{Subject: &subject, Start: &start, Location: &empty, TimeZone: "UTC"}

	if _, err := UpdateCalendarItem(ItemID{ID: "ev"}, patch, Exchange2010); !errors.Is(err, ErrMissingChangeKey) {
		t.Fatalf("missing change key err = %v", err)
	}
	if _, err := UpdateCalendarItem(ItemID{ID: "ev", ChangeKey: "k"}, CalendarPatch{}, Exchange2010); err == nil {
		t.Fatal("empty patch must fail")
	}

	op, err := UpdateCalendarItem(ItemID{ID: "ev", ChangeKey: "k"}, patch, Exchange2010)
	if err != nil {
		t.Fatal(err)
	}
	got := encode(t, op, Exchange2010)
	assertOrder(t, got, `<TimeZoneDefinition Id="UTC">`,
		`ConflictResolution="NeverOverwrite" SendMeetingInvitationsOrCancellations="SendToNone"`,
		`Id="ev" ChangeKey="k"`,
		`FieldURI="item:Subject"`, `<Subject>Renamed</Subject>`,
		`FieldURI="calendar:Start"`, `<Start>2026-05-04T09:00:00Z</Start>`,
		`<DeleteItemField`, `FieldURI="calendar:Location"`,
		`FieldURI="calendar:StartTimeZone"`, `FieldURI="calendar:EndTimeZone"`)

	op, _ = UpdateCalendarItem(ItemID{ID: "ev", ChangeKey: "k"}, CalendarPatch{Subject: &empty}, Exchange2010)
	got = encode(t, op, Exchange2010)
	assertOrder(t, got, `<DeleteItemField`, `FieldURI="item:Subject"`)
	assertAbsent(t, got, `<SetItemField`, `TimeZoneContext`)

	op, _ = UpdateCalendarItem(ItemID{ID: "ev", ChangeKey: "k"}, patch, Exchange2007SP1)
	assertAbsent(t, encode(t, op, Exchange2007SP1), `TimeZone`)
}

func TestCreateCalendarItem_ExtendedPropertiesOrder(t *testing.T) {
	t.Parallel()
	op := CreateCalendarItem{
		Folder: Distinguished("calendar"),
		Event: CalendarEvent{
			Subject:  "Marker Event",
			Start:    viewStart,
			End:      viewStart.Add(time.Hour),
			TimeZone: "UTC",
			ExtendedProperties: []ExtendedProperty{{
				FieldURI: ExtendedFieldURI{
					PropertySetID: "4c2a2922-972e-54f9-bf4a-21e6b6d66d82",
					PropertyName:  "EinfachMailCalendarOperationId",
					PropertyType:  "String",
				},
				Value: "op-123",
			}},
		},
	}
	got := encode(t, op, Exchange2010)
	assertOrder(t, got,
		`<Subject>Marker Event</Subject>`,
		`<ExtendedProperty>`,
		`PropertyName="EinfachMailCalendarOperationId"`,
		`<Value>op-123</Value>`,
		`<Start>2026-05-01T00:00:00Z</Start>`,
		`<End>2026-05-01T01:00:00Z</End>`,
	)
}
