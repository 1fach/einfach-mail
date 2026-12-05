package wire

import (
	"context"
	"encoding/xml"
	"errors"
	"fmt"
	"time"
)

// CalendarFields are CalendarItemType properties. Omitted booleans
// (IsAllDayEvent, IsMeeting, IsRecurring, IsOnlineMeeting, ...) are false.
type CalendarFields struct {
	UID                  string       `xml:"UID"`
	Start                *DateTime    `xml:"Start"`
	End                  *DateTime    `xml:"End"`
	IsAllDayEvent        bool         `xml:"IsAllDayEvent"`
	LegacyFreeBusyStatus string       `xml:"LegacyFreeBusyStatus"`
	Location             string       `xml:"Location"`
	IsMeeting            bool         `xml:"IsMeeting"`
	IsCancelled          bool         `xml:"IsCancelled"`
	IsRecurring          bool         `xml:"IsRecurring"`
	CalendarItemType     string       `xml:"CalendarItemType"`
	MyResponseType       string       `xml:"MyResponseType"`
	Organizer            *Recipient   `xml:"Organizer"`
	RequiredAttendees    []Attendee   `xml:"RequiredAttendees>Attendee"`
	OptionalAttendees    []Attendee   `xml:"OptionalAttendees>Attendee"`
	Resources            []Attendee   `xml:"Resources>Attendee"`
	TimeZone             string       `xml:"TimeZone"`
	StartTimeZone        *TimeZoneRef `xml:"StartTimeZone"`
	EndTimeZone          *TimeZoneRef `xml:"EndTimeZone"`
	IsOnlineMeeting      bool         `xml:"IsOnlineMeeting"`
	StartTimeZoneID      string       `xml:"StartTimeZoneId"`
	EndTimeZoneID        string       `xml:"EndTimeZoneId"`
}

// Attendee is a meeting attendee.
type Attendee struct {
	Mailbox      Mailbox `xml:"Mailbox"`
	ResponseType string  `xml:"ResponseType"`
}

// TimeZoneRef is a StartTimeZone/EndTimeZone reference by Windows Id.
type TimeZoneRef struct {
	ID   string `xml:"Id,attr"`
	Name string `xml:"Name,attr,omitempty"`
}

// EventLocation resolves the event's zone: StartTimeZone.Id ->
// StartTimeZoneId -> EndTimeZone.Id -> EndTimeZoneId -> UTC.
func (it Item) EventLocation() *time.Location {
	var startID, endID string
	if it.StartTimeZone != nil {
		startID = it.StartTimeZone.ID
	}
	if it.EndTimeZone != nil {
		endID = it.EndTimeZone.ID
	}
	return ResolveLocation(startID, it.StartTimeZoneID, endID, it.EndTimeZoneID)
}

// SearchExpression is a Restriction search expression.
type SearchExpression interface {
	choice
	isSearchExpression()
}

// Comparison compares a property with a constant, e.g. Op "IsGreaterThanOrEqualTo".
type Comparison struct {
	Op    string
	Path  Path
	Value string
}

func (c Comparison) elementName() string { return c.Op }
func (Comparison) isSearchExpression()   {}

// MarshalXML implements xml.Marshaler.
func (c Comparison) MarshalXML(e *xml.Encoder, start xml.StartElement) error {
	if err := e.EncodeToken(start); err != nil {
		return err
	}
	if err := e.EncodeElement(c.Path, xml.StartElement{Name: typesName(c.Path.elementName())}); err != nil {
		return err
	}
	constant := struct {
		Constant struct {
			Value string `xml:"Value,attr"`
		} `xml:"Constant"`
	}{}
	constant.Constant.Value = c.Value
	if err := e.EncodeElement(constant, xml.StartElement{Name: typesName("FieldURIOrConstant")}); err != nil {
		return err
	}
	return e.EncodeToken(start.End())
}

// And requires every expression.
type And []SearchExpression

func (And) elementName() string { return "And" }
func (And) isSearchExpression() {}

// MarshalXML implements xml.Marshaler.
func (a And) MarshalXML(e *xml.Encoder, start xml.StartElement) error {
	return encodeChoices(e, start, a)
}

// Or requires any expression.
type Or []SearchExpression

func (Or) elementName() string { return "Or" }
func (Or) isSearchExpression() {}

// MarshalXML implements xml.Marshaler.
func (o Or) MarshalXML(e *xml.Encoder, start xml.StartElement) error {
	return encodeChoices(e, start, o)
}

type restriction struct {
	expr SearchExpression
}

func (r restriction) MarshalXML(e *xml.Encoder, start xml.StartElement) error {
	return encodeChoices(e, start, []SearchExpression{r.expr})
}

// CalendarView expands recurrences within [Start, End].
type CalendarView struct {
	Start, End time.Time
	MaxEntries int
}

type calendarViewElement struct {
	MaxEntries int      `xml:"MaxEntriesReturned,attr,omitempty"`
	Start      DateTime `xml:"StartDate,attr"`
	End        DateTime `xml:"EndDate,attr"`
}

// IndexedPageItemView pages through items from the beginning.
type IndexedPageItemView struct {
	MaxEntries int
	Offset     int
}

type indexedPageElement struct {
	MaxEntries int    `xml:"MaxEntriesReturned,attr,omitempty"`
	Offset     int    `xml:"Offset,attr"`
	BasePoint  string `xml:"BasePoint,attr"`
}

// FieldOrder sorts the items of a view by one property.
type FieldOrder struct {
	Path       FieldURI
	Descending bool
}

type sortOrderElement struct {
	Field fieldOrderElement `xml:"http://schemas.microsoft.com/exchange/services/2006/types FieldOrder"`
}

type fieldOrderElement struct {
	Order string   `xml:"Order,attr"`
	Path  FieldURI `xml:"http://schemas.microsoft.com/exchange/services/2006/types FieldURI"`
}

// FindItem searches folders with exactly one of CalendarView or IndexedPage.
// A Restriction is only allowed with IndexedPage.
//
// QueryString is an Advanced Query Syntax search of the content index. Its
// schema type is a plain string in Exchange 2010 and QueryStringType from
// Exchange 2013, so a query string needs Exchange2013. Microsoft documents that
// it excludes the use of restrictions, and it is a search of an indexed page,
// never of a calendar view.
// https://learn.microsoft.com/en-us/exchange/client-developer/web-service-reference/querystring-querystringtype
type FindItem struct {
	Folders      FolderIDs
	Shape        ItemShape
	CalendarView *CalendarView
	IndexedPage  *IndexedPageItemView
	Restriction  SearchExpression
	Sort         *FieldOrder
	QueryString  string
}

type findItemBody struct {
	XMLName      xml.Name             `xml:"http://schemas.microsoft.com/exchange/services/2006/messages FindItem"`
	Traversal    string               `xml:"Traversal,attr"`
	ItemShape    ItemShape            `xml:"ItemShape"`
	IndexedPage  *indexedPageElement  `xml:"IndexedPageItemView,omitempty"`
	CalendarView *calendarViewElement `xml:"CalendarView,omitempty"`
	Restriction  *restriction         `xml:"Restriction,omitempty"`
	SortOrder    *sortOrderElement    `xml:"SortOrder,omitempty"`
	Folders      FolderIDs            `xml:"ParentFolderIds"`
	QueryString  string               `xml:"QueryString,omitempty"`
}

func (FindItem) Action() string { return "FindItem" }

// MinVersion is Exchange2013 when a query string is set and Exchange2007SP1
// otherwise.
func (op FindItem) MinVersion() Version {
	if op.QueryString != "" {
		return Exchange2013
	}
	return Exchange2007SP1
}

func (FindItem) ReadOnly() bool { return true }

// Body implements [Operation].
func (op FindItem) Body(Version) (any, error) {
	if len(op.Folders) == 0 || (op.CalendarView == nil) == (op.IndexedPage == nil) {
		return nil, errors.New("FindItem: folders and exactly one view are required")
	}
	if op.QueryString != "" && op.Restriction != nil {
		return nil, errors.New("FindItem: QueryString excludes a restriction")
	}
	if op.QueryString != "" && op.CalendarView != nil {
		return nil, errors.New("FindItem: QueryString does not search a CalendarView")
	}
	body := findItemBody{Traversal: "Shallow", ItemShape: op.Shape, Folders: op.Folders, QueryString: op.QueryString}
	if sort := op.Sort; sort != nil {
		order := "Ascending"
		if sort.Descending {
			order = "Descending"
		}
		body.SortOrder = &sortOrderElement{Field: fieldOrderElement{Order: order, Path: sort.Path}}
	}
	if v := op.CalendarView; v != nil {
		if op.Restriction != nil {
			return nil, errors.New("FindItem: CalendarView does not allow a restriction")
		}
		if !v.End.After(v.Start) {
			return nil, errors.New("FindItem: calendar view end must follow start")
		}
		body.CalendarView = &calendarViewElement{MaxEntries: v.MaxEntries, Start: DateTime{Time: v.Start}, End: DateTime{Time: v.End}}
	}
	if p := op.IndexedPage; p != nil {
		body.IndexedPage = &indexedPageElement{MaxEntries: p.MaxEntries, Offset: p.Offset, BasePoint: "Beginning"}
	}
	if op.Restriction != nil {
		body.Restriction = &restriction{expr: op.Restriction}
	}
	return body, nil
}

// FindItemResponse decodes FindItem.
type FindItemResponse struct {
	Messages List[FindItemMessage] `xml:"ResponseMessages"`
}

// FindItemMessage is one FindItemResponseMessage.
type FindItemMessage struct {
	ResponseMessage
	RootFolder FindItemRoot `xml:"RootFolder"`
}

// FindItemRoot is a page of found items.
type FindItemRoot struct {
	IndexedPagingOffset     int        `xml:"IndexedPagingOffset,attr"`
	TotalItemsInView        int        `xml:"TotalItemsInView,attr"`
	IncludesLastItemInRange *bool      `xml:"IncludesLastItemInRange,attr"`
	Items                   List[Item] `xml:"Items"`
}

// Complete reports whether the page includes the last item; an absent
// attribute counts as complete.
func (r FindItemRoot) Complete() bool {
	return r.IncludesLastItemInRange == nil || *r.IncludesLastItemInRange
}

// CalendarWindowFetch fetches one CalendarView window.
type CalendarWindowFetch func(ctx context.Context, start, end time.Time) (FindItemRoot, error)

// ErrCalendarWindowTooDense reports a window that stays incomplete at the
// smallest allowed span.
var ErrCalendarWindowTooDense = errors.New("calendar view window too dense to split further")

// CollectCalendarView fetches [start, end], halving any window whose page is
// incomplete or rejected with ErrorCalendarViewRangeTooBig, down to minSpan.
// Items spanning a split appear once (deduplicated by ItemId).
func CollectCalendarView(ctx context.Context, fetch CalendarWindowFetch, start, end time.Time, minSpan time.Duration) ([]Item, error) {
	seen := map[string]bool{}
	items := []Item{}
	var collect func(from, to time.Time) error
	collect = func(from, to time.Time) error {
		root, err := fetch(ctx, from, to)
		tooBig := HasCode(err, CodeCalendarViewRangeTooBig)
		if err != nil && !tooBig {
			return err
		}
		if !tooBig && root.Complete() {
			for _, it := range root.Items.Items {
				if !seen[it.ItemID.ID] {
					seen[it.ItemID.ID] = true
					items = append(items, it)
				}
			}
			return nil
		}
		span := to.Sub(from)
		if span/2 < minSpan {
			return ErrCalendarWindowTooDense
		}
		mid := from.Add(span / 2).Truncate(time.Second)
		if err := collect(from, mid); err != nil {
			return err
		}
		return collect(mid, to)
	}
	if err := collect(start, end); err != nil {
		return nil, err
	}
	return items, nil
}

// CalendarEvent is the content of a created calendar item.
type CalendarEvent struct {
	Subject            string
	Body               *Body
	ExtendedProperties []ExtendedProperty
	Start              time.Time
	End                time.Time
	IsAllDay           bool
	Location           string
	// TimeZone is the Windows time zone ID sent as StartTimeZone,
	// EndTimeZone, and TimeZoneContext on Exchange 2010+.
	TimeZone string
}

type calendarItemElement struct {
	XMLName            xml.Name           `xml:"http://schemas.microsoft.com/exchange/services/2006/types CalendarItem"`
	Subject            string             `xml:"Subject,omitempty"`
	Body               *Body              `xml:"Body,omitempty"`
	ExtendedProperties []ExtendedProperty `xml:"ExtendedProperty,omitempty"`
	Start              *DateTime          `xml:"Start,omitempty"`
	End                *DateTime          `xml:"End,omitempty"`
	IsAllDayEvent      *bool              `xml:"IsAllDayEvent,omitempty"`
	Location           string             `xml:"Location,omitempty"`
	StartTimeZone      *TimeZoneRef       `xml:"StartTimeZone,omitempty"`
	EndTimeZone        *TimeZoneRef       `xml:"EndTimeZone,omitempty"`
}

// CreateCalendarItem creates an appointment without sending invitations.
type CreateCalendarItem struct {
	// Folder is the target calendar; nil uses the default calendar.
	Folder BaseFolderID
	Event  CalendarEvent
}

type createCalendarBody struct {
	XMLName     xml.Name      `xml:"http://schemas.microsoft.com/exchange/services/2006/messages CreateItem"`
	SendInvites string        `xml:"SendMeetingInvitations,attr"`
	SavedFolder *TargetFolder `xml:"SavedItemFolderId,omitempty"`
	Items       struct {
		Item calendarItemElement
	} `xml:"Items"`
}

func (CreateCalendarItem) Action() string      { return "CreateItem" }
func (CreateCalendarItem) MinVersion() Version { return Exchange2007SP1 }
func (CreateCalendarItem) ReadOnly() bool      { return false }

// TimeZoneID implements [TimeZoned].
func (op CreateCalendarItem) TimeZoneID() string { return op.Event.TimeZone }

// Body implements [Operation]. Time zone elements are 2010+.
func (op CreateCalendarItem) Body(v Version) (any, error) {
	ev := op.Event
	if !ev.End.After(ev.Start) {
		return nil, errors.New("CreateItem: event end must follow start")
	}
	allDay := ev.IsAllDay
	item := calendarItemElement{
		Subject:            ev.Subject,
		Body:               ev.Body,
		ExtendedProperties: ev.ExtendedProperties,
		Start:              NewDateTime(ev.Start),
		End:                NewDateTime(ev.End),
		IsAllDayEvent:      &allDay,
		Location:           ev.Location,
	}
	if v >= Exchange2010 && ev.TimeZone != "" {
		item.StartTimeZone = &TimeZoneRef{ID: ev.TimeZone}
		item.EndTimeZone = &TimeZoneRef{ID: ev.TimeZone}
	}
	body := createCalendarBody{SendInvites: "SendToNone"}
	if op.Folder != nil {
		body.SavedFolder = &TargetFolder{ID: withoutChangeKey(op.Folder)}
	}
	body.Items.Item = item
	return body, nil
}

// CalendarPatch lists the fields to change; nil fields stay untouched. An
// empty Subject or Location clears it.
type CalendarPatch struct {
	Subject  *string
	Body     *Body
	Start    *time.Time
	End      *time.Time
	IsAllDay *bool
	Location *string
	// TimeZone accompanies Start/End changes on Exchange 2010+.
	TimeZone string
}

// UpdateCalendarItem builds an UpdateItem (NeverOverwrite, SendToNone) for
// one appointment. The item's ChangeKey is required for conflict detection.
func UpdateCalendarItem(id ItemID, patch CalendarPatch, v Version) (UpdateItem, error) {
	if id.ChangeKey == "" {
		return UpdateItem{}, ErrMissingChangeKey
	}
	updates := calendarUpdates(patch, v)
	if len(updates) == 0 {
		return UpdateItem{}, fmt.Errorf("UpdateItem: empty calendar patch")
	}
	op := UpdateItem{
		Changes:                               []ItemChange{{ID: id, Updates: updates}},
		ConflictResolution:                    "NeverOverwrite",
		SendMeetingInvitationsOrCancellations: "SendToNone",
	}
	if v >= Exchange2010 {
		op.timeZoneID = patch.TimeZone
	}
	return op, nil
}

func calendarUpdates(p CalendarPatch, v Version) []ItemUpdate {
	updates := []ItemUpdate{}
	set := func(field string, item calendarItemElement) {
		updates = append(updates, SetItemField{Path: FieldURI{FieldURI: field}, Item: item})
	}
	// Empty text is cleared with DeleteItemField: an omitted element would
	// make the SetItemField schema-invalid.
	setText := func(field string, value *string, element func(string) calendarItemElement) {
		switch {
		case value == nil:
		case *value == "":
			updates = append(updates, DeleteItemField{Path: FieldURI{FieldURI: field}})
		default:
			set(field, element(*value))
		}
	}
	setText("item:Subject", p.Subject, func(s string) calendarItemElement { return calendarItemElement{Subject: s} })
	if p.Body != nil {
		set("item:Body", calendarItemElement{Body: p.Body})
	}
	if p.Start != nil {
		set("calendar:Start", calendarItemElement{Start: NewDateTime(*p.Start)})
	}
	if p.End != nil {
		set("calendar:End", calendarItemElement{End: NewDateTime(*p.End)})
	}
	if p.IsAllDay != nil {
		set("calendar:IsAllDayEvent", calendarItemElement{IsAllDayEvent: p.IsAllDay})
	}
	setText("calendar:Location", p.Location, func(s string) calendarItemElement { return calendarItemElement{Location: s} })
	timesChanged := p.Start != nil || p.End != nil || p.IsAllDay != nil
	if v >= Exchange2010 && p.TimeZone != "" && timesChanged {
		set("calendar:StartTimeZone", calendarItemElement{StartTimeZone: &TimeZoneRef{ID: p.TimeZone}})
		set("calendar:EndTimeZone", calendarItemElement{EndTimeZone: &TimeZoneRef{ID: p.TimeZone}})
	}
	return updates
}
