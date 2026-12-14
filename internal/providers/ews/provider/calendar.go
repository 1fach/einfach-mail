package provider

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"sync/atomic"
	"time"

	appcalendar "einfach-mail/internal/application/calendar"
	appshared "einfach-mail/internal/application/shared"
	domainaccount "einfach-mail/internal/domain/account"
	domaincalendar "einfach-mail/internal/domain/calendar"
	domainshared "einfach-mail/internal/domain/shared"
	"einfach-mail/internal/providers/ews"
	"einfach-mail/internal/providers/ews/transport"
	"einfach-mail/internal/providers/ews/wire"
)

const (
	calendarViewMaxEntries = 512
	calendarViewMinSplit   = time.Minute
	calendarMarkerSetID    = "4c2a2922-972e-54f9-bf4a-21e6b6d66d82"
	calendarMarkerPropName = "EinfachMailCalendarOperationId"
)

var calendarOperationMarkerURI = wire.ExtendedFieldURI{
	PropertySetID: calendarMarkerSetID,
	PropertyName:  calendarMarkerPropName,
	PropertyType:  "String",
}

// CalendarCapabilities implements [appcalendar.CalendarProvider].
func (p *Provider) CalendarCapabilities(_ context.Context) (domainaccount.CalendarCapabilities, error) {
	session, err := p.requireAnySession()
	if err != nil {
		return domainaccount.CalendarCapabilities{}, err
	}
	return CapabilitiesForVersion(session.ews.Version()).Calendar(), nil
}

// CalendarSyncStrategy implements [appcalendar.CalendarProvider].
func (p *Provider) CalendarSyncStrategy(_ context.Context) (appcalendar.SyncStrategy, error) {
	if _, err := p.requireAnySession(); err != nil {
		return 0, err
	}
	return appcalendar.SyncBySnapshot, nil
}

// CalendarOnlineMeetingSupport implements [appcalendar.CalendarProvider]. EWS
// writes no online meetings, so the account never offers one.
func (p *Provider) CalendarOnlineMeetingSupport(
	_ context.Context,
	_ domainshared.AccountID,
) (domaincalendar.OnlineMeetingSupport, error) {
	return domaincalendar.OnlineMeetingSupport{}, appshared.ErrUnsupportedOperation
}

// writesUnsupportedDetails reports a draft that asks for a reminder or an
// online meeting. EWS cannot write either, and silently dropping one would
// save a different event than the user asked for.
func writesUnsupportedDetails(reminder domaincalendar.ReminderSetting, meeting domaincalendar.OnlineMeetingSetting) bool {
	return reminder.Kind() != domaincalendar.ReminderUnspecified ||
		meeting.Kind() != domaincalendar.OnlineMeetingUnspecified
}

// CalendarDeltaPage implements [appcalendar.CalendarProvider]. EWS uses snapshot sync.
func (p *Provider) CalendarDeltaPage(
	_ context.Context,
	_ domaincalendar.ViewReference,
	_ domainshared.Option[domaincalendar.DeltaLink],
) (appcalendar.DeltaResponse, error) {
	return appcalendar.DeltaResponse{}, appshared.ErrUnsupportedOperation
}

type findCalendarViewOp struct {
	start, end time.Time
}

func (findCalendarViewOp) Action() string           { return "FindItem" }
func (findCalendarViewOp) MinVersion() wire.Version { return wire.Exchange2007SP1 }
func (findCalendarViewOp) ReadOnly() bool           { return true }

func (op findCalendarViewOp) Body(v wire.Version) (any, error) {
	paths := wire.Paths{
		wire.FieldURI{FieldURI: "item:Subject"},
		wire.FieldURI{FieldURI: "calendar:Location"},
		wire.FieldURI{FieldURI: "calendar:Start"},
		wire.FieldURI{FieldURI: "calendar:End"},
		wire.FieldURI{FieldURI: "calendar:IsAllDayEvent"},
		wire.FieldURI{FieldURI: "calendar:IsMeeting"},
		wire.FieldURI{FieldURI: "calendar:IsRecurring"},
		wire.FieldURI{FieldURI: "calendar:CalendarItemType"},
		wire.FieldURI{FieldURI: "calendar:StartTimeZoneId"},
		wire.FieldURI{FieldURI: "calendar:EndTimeZoneId"},
	}
	if v >= wire.Exchange2010 {
		paths = append(paths,
			wire.FieldURI{FieldURI: "calendar:StartTimeZone"},
			wire.FieldURI{FieldURI: "calendar:EndTimeZone"},
		)
	}
	return wire.FindItem{
		Folders: wire.FolderIDs{wire.Distinguished("calendar")},
		Shape:   wire.ItemShape{BaseShape: wire.ShapeIDOnly, AdditionalProperties: paths},
		CalendarView: &wire.CalendarView{
			Start:      op.start,
			End:        op.end,
			MaxEntries: calendarViewMaxEntries,
		},
	}.Body(v)
}

type getCalendarSnapshotOp struct {
	id string
}

func (getCalendarSnapshotOp) Action() string           { return "GetItem" }
func (getCalendarSnapshotOp) MinVersion() wire.Version { return wire.Exchange2007SP1 }
func (getCalendarSnapshotOp) ReadOnly() bool           { return true }

func (op getCalendarSnapshotOp) Body(v wire.Version) (any, error) {
	paths := wire.Paths{
		wire.FieldURI{FieldURI: "item:Subject"},
		wire.FieldURI{FieldURI: "calendar:Start"},
		wire.FieldURI{FieldURI: "calendar:End"},
		wire.FieldURI{FieldURI: "calendar:CalendarItemType"},
		wire.FieldURI{FieldURI: "calendar:IsRecurring"},
		wire.FieldURI{FieldURI: "calendar:IsAllDayEvent"},
		wire.FieldURI{FieldURI: "calendar:IsMeeting"},
		wire.FieldURI{FieldURI: "calendar:RequiredAttendees"},
		wire.FieldURI{FieldURI: "calendar:OptionalAttendees"},
		wire.FieldURI{FieldURI: "calendar:Resources"},
		wire.FieldURI{FieldURI: "calendar:StartTimeZoneId"},
		wire.FieldURI{FieldURI: "calendar:EndTimeZoneId"},
		calendarOperationMarkerURI,
	}
	if v >= wire.Exchange2010 {
		paths = append(paths,
			wire.FieldURI{FieldURI: "calendar:StartTimeZone"},
			wire.FieldURI{FieldURI: "calendar:EndTimeZone"},
		)
	}
	if v >= wire.Exchange2013 {
		paths = append(paths, wire.FieldURI{FieldURI: "calendar:IsOnlineMeeting"})
	}
	return wire.GetItem{
		IDs:   wire.ItemIDs{wire.ItemID{ID: op.id}},
		Shape: wire.ItemShape{BaseShape: wire.ShapeIDOnly, AdditionalProperties: paths},
	}.Body(v)
}

// CalendarViewSnapshot implements [appcalendar.CalendarProvider]. It splits dense
// windows recursively, applies Windows<->IANA TZ fallbacks, and skips stray
// non-CalendarItem entries.
func (p *Provider) CalendarViewSnapshot(
	ctx context.Context,
	view domaincalendar.ViewReference,
) (appcalendar.SnapshotResponse, error) {
	session, err := p.requireSession(view.AccountID())
	if err != nil {
		return appcalendar.SnapshotResponse{}, err
	}

	var totalBytes atomic.Int64
	fetch := func(fetchCtx context.Context, start, end time.Time) (wire.FindItemRoot, error) {
		resp, n, err := ews.CallWithSize[wire.FindItemResponse](fetchCtx, session.ews, findCalendarViewOp{
			start: start,
			end:   end,
		})
		totalBytes.Add(int64(n))
		if err != nil {
			return wire.FindItemRoot{}, err
		}
		msg, err := resp.Messages.Single()
		if err != nil {
			return wire.FindItemRoot{}, appshared.ErrInvalidResponse
		}
		if msgErr := msg.Err(); msgErr != nil {
			return wire.FindItemRoot{}, msgErr
		}
		return msg.RootFolder, nil
	}

	items, err := wire.CollectCalendarView(ctx, fetch, view.Range().Start(), view.Range().End(), calendarViewMinSplit)
	if err != nil {
		return appcalendar.SnapshotResponse{}, mapCalendarReadError(err)
	}

	occurrences := make([]domaincalendar.Occurrence, 0, len(items))
	for _, it := range items {
		if it.Kind() != "CalendarItem" {
			continue
		}
		occ, keep, err := mapCalendarViewItem(it, view)
		if err != nil {
			return appcalendar.SnapshotResponse{}, err
		}
		if keep && occ.OverlapsView() {
			occurrences = append(occurrences, occ)
		}
	}
	return appcalendar.SnapshotResponse{
		Occurrences:   occurrences,
		ResponseBytes: int(totalBytes.Load()),
	}, nil
}

func mapCalendarViewItem(
	it wire.Item,
	view domaincalendar.ViewReference,
) (domaincalendar.Occurrence, bool, error) {
	if it.CalendarItemType == "RecurringMaster" {
		return domaincalendar.Occurrence{}, false, nil
	}
	if it.ItemID.ID == "" || it.Start == nil || it.End == nil {
		return domaincalendar.Occurrence{}, false, appshared.ErrInvalidResponse
	}
	eventID, err := domainshared.NewEventID(it.ItemID.ID)
	if err != nil {
		return domaincalendar.Occurrence{}, false, appshared.ErrInvalidResponse
	}

	var timePatch domaincalendar.OccurrenceTimePatch
	timePatch.SetIsAllDay(it.IsAllDayEvent)
	if it.IsAllDayEvent {
		loc := it.EventLocation()
		startDate := domaincalendar.DateOf(it.Start.Time.In(loc))
		endDate := domaincalendar.DateOf(it.End.Time.In(loc))
		if startDate.Compare(endDate) >= 0 {
			return domaincalendar.Occurrence{}, false, nil
		}
		timePatch.SetStart(startDate.MidnightUTC())
		timePatch.SetEnd(endDate.MidnightUTC())
	} else {
		if !it.End.After(it.Start.Time) {
			return domaincalendar.Occurrence{}, false, nil
		}
		timePatch.SetStart(it.Start.Time.UTC())
		timePatch.SetEnd(it.End.Time.UTC())
	}

	var patch domaincalendar.OccurrencePatch
	if it.Subject != "" {
		patch.SetSubject(domainshared.Some(it.Subject))
	}
	if it.Location != "" {
		patch.SetLocation(domainshared.Some(it.Location))
	}
	if startTZ := firstNonEmpty(timeZoneRefID(it.StartTimeZone), it.StartTimeZoneID); startTZ != "" {
		patch.SetOriginalStartTimeZone(domainshared.Some(startTZ))
	}
	if endTZ := firstNonEmpty(timeZoneRefID(it.EndTimeZone), it.EndTimeZoneID); endTZ != "" {
		patch.SetOriginalEndTimeZone(domainshared.Some(endTZ))
	}
	patch.SetTime(timePatch)

	occ, err := patch.NewOccurrence(view, eventID)
	if err != nil {
		return domaincalendar.Occurrence{}, false, fmt.Errorf("%w: %w", appshared.ErrInvalidResponse, err)
	}
	return occ, true, nil
}

// CreateEvent implements [appcalendar.CalendarProvider].
func (p *Provider) CreateEvent(
	ctx context.Context,
	creation domaincalendar.EventCreation,
) (domaincalendar.Occurrence, error) {
	if creation.Draft().IsRecurring() || len(creation.Draft().Attendees()) > 0 {
		return domaincalendar.Occurrence{}, appshared.ErrUnsupportedOperation
	}
	session, err := p.requireSession(creation.View().AccountID())
	if err != nil {
		return domaincalendar.Occurrence{}, err
	}
	start, end, timed := creation.Draft().Time().Timed()
	if !timed {
		return domaincalendar.Occurrence{}, appcalendar.ErrEventCreationRejected
	}
	if writesUnsupportedDetails(creation.Draft().Reminder(), creation.Draft().OnlineMeeting()) {
		return domaincalendar.Occurrence{}, appshared.ErrUnsupportedOperation
	}

	op := wire.CreateCalendarItem{
		Folder: wire.Distinguished("calendar"),
		Event: wire.CalendarEvent{
			Subject:  creation.Draft().Subject(),
			Start:    start.UTC().Truncate(time.Second),
			End:      end.UTC().Truncate(time.Second),
			IsAllDay: false,
			TimeZone: toWindowsTimeZone(creation.Draft().TimeZone().Value()),
			ExtendedProperties: []wire.ExtendedProperty{
				{
					FieldURI: calendarOperationMarkerURI,
					Value:    creation.ID().UUID().String(),
				},
			},
		},
	}

	resp, err := ews.Call[wire.ItemResponse](ctx, session.ews, op)
	if err != nil {
		return domaincalendar.Occurrence{}, mapCalendarCreateError(err)
	}
	msg, err := resp.Messages.Single()
	if err != nil {
		return domaincalendar.Occurrence{}, appcalendar.ErrCreationOutcomeUnknown
	}
	if msgErr := msg.Err(); msgErr != nil {
		return domaincalendar.Occurrence{}, mapCalendarCreateResponseError(msgErr)
	}
	created, err := msg.Items.Single()
	if err != nil || created.ItemID.ID == "" || created.Kind() != "CalendarItem" {
		return domaincalendar.Occurrence{}, appcalendar.ErrCreationOutcomeUnknown
	}
	return loadConfirmedCreatedEvent(ctx, session, creation, created.ItemID.ID)
}

// RecoverEventCreation implements [appcalendar.CalendarProvider].
func (p *Provider) RecoverEventCreation(
	ctx context.Context,
	creation domaincalendar.EventCreation,
) (domaincalendar.Occurrence, error) {
	if creation.Draft().IsRecurring() || len(creation.Draft().Attendees()) > 0 {
		return domaincalendar.Occurrence{}, appshared.ErrUnsupportedOperation
	}
	return p.CheckEventCreationStatus(ctx, creation)
}

// CheckEventCreationStatus checks the server calendar folder for an event
// carrying creation's extended-property operation ID marker.
func (p *Provider) CheckEventCreationStatus(
	ctx context.Context,
	creation domaincalendar.EventCreation,
) (domaincalendar.Occurrence, error) {
	session, err := p.requireSession(creation.View().AccountID())
	if err != nil {
		return domaincalendar.Occurrence{}, err
	}
	resp, err := ews.Call[wire.FindItemResponse](ctx, session.ews, wire.FindItem{
		Folders: wire.FolderIDs{wire.Distinguished("calendar")},
		Shape:   wire.ItemShape{BaseShape: wire.ShapeIDOnly},
		IndexedPage: &wire.IndexedPageItemView{
			MaxEntries: 2,
			Offset:     0,
		},
		Restriction: wire.Comparison{
			Op:    "IsEqualTo",
			Path:  calendarOperationMarkerURI,
			Value: creation.ID().UUID().String(),
		},
	})
	if err != nil {
		return domaincalendar.Occurrence{}, appcalendar.ErrCreationOutcomeUnknown
	}
	msg, err := resp.Messages.Single()
	if err != nil || msg.Err() != nil {
		return domaincalendar.Occurrence{}, appcalendar.ErrCreationOutcomeUnknown
	}
	if !msg.RootFolder.Complete() {
		return domaincalendar.Occurrence{}, appcalendar.ErrCreationOutcomeUnknown
	}
	if len(msg.RootFolder.Items.Items) == 0 {
		return domaincalendar.Occurrence{}, appcalendar.ErrEventCreationRejected
	}
	if len(msg.RootFolder.Items.Items) != 1 {
		return domaincalendar.Occurrence{}, appcalendar.ErrCreationOutcomeUnknown
	}
	found := msg.RootFolder.Items.Items[0]
	if found.Kind() != "CalendarItem" || found.ItemID.ID == "" {
		return domaincalendar.Occurrence{}, appcalendar.ErrCreationOutcomeUnknown
	}
	return loadConfirmedCreatedEvent(ctx, session, creation, found.ItemID.ID)
}

func loadConfirmedCreatedEvent(
	ctx context.Context,
	session *accountSession,
	creation domaincalendar.EventCreation,
	itemID string,
) (domaincalendar.Occurrence, error) {
	snap, err := fetchCalendarItemSnapshot(ctx, session, itemID)
	if err != nil {
		return domaincalendar.Occurrence{}, appcalendar.ErrCreationOutcomeUnknown
	}
	start, end, timed := creation.Draft().Time().Timed()
	if !timed ||
		snap.marker != creation.ID().UUID().String() ||
		snap.subject != creation.Draft().Subject() ||
		!snap.start.Equal(start.Truncate(time.Second)) ||
		!snap.end.Equal(end.Truncate(time.Second)) {
		return domaincalendar.Occurrence{}, appcalendar.ErrCreationOutcomeUnknown
	}
	eventID, err := domainshared.NewEventID(snap.id)
	if err != nil {
		return domaincalendar.Occurrence{}, appcalendar.ErrCreationOutcomeUnknown
	}
	return buildTimedOccurrence(creation.View(), eventID, snap)
}

// LoadVersionedEvent implements [appcalendar.CalendarProvider].
func (p *Provider) LoadVersionedEvent(
	ctx context.Context,
	event domaincalendar.Occurrence,
) (domaincalendar.VersionedEvent, error) {
	if event.IsRecurring() {
		return domaincalendar.VersionedEvent{}, appshared.ErrUnsupportedOperation
	}
	if event.Time().IsAllDay() {
		return domaincalendar.VersionedEvent{}, appcalendar.ErrEventNotEditable
	}
	session, err := p.requireSession(event.Reference().AccountID())
	if err != nil {
		return domaincalendar.VersionedEvent{}, err
	}
	snap, err := fetchCalendarItemSnapshot(ctx, session, event.ID().Value())
	if err != nil {
		return domaincalendar.VersionedEvent{}, mapLoadCalendarSnapshotError(err)
	}
	if !snap.standaloneEditable() {
		return domaincalendar.VersionedEvent{}, appcalendar.ErrEventNotEditable
	}
	version, err := domaincalendar.NewEventVersion(snap.changeKey)
	if err != nil {
		return domaincalendar.VersionedEvent{}, appshared.ErrInvalidResponse
	}
	occ, err := buildTimedOccurrence(event.Reference(), event.ID(), snap)
	if err != nil {
		return domaincalendar.VersionedEvent{}, appshared.ErrInvalidResponse
	}
	return domaincalendar.NewVersionedEvent(occ, version), nil
}

// UpdateEvent implements [appcalendar.CalendarProvider].
func (p *Provider) UpdateEvent(
	ctx context.Context,
	update domaincalendar.EventUpdate,
) (domaincalendar.Occurrence, error) {
	source := update.Source()
	captured := source.Occurrence()
	if captured.IsRecurring() || captured.HasAttendees() || len(update.Draft().Attendees()) > 0 {
		return domaincalendar.Occurrence{}, appshared.ErrUnsupportedOperation
	}
	if writesUnsupportedDetails(update.Draft().Reminder(), update.Draft().OnlineMeeting()) {
		return domaincalendar.Occurrence{}, appshared.ErrUnsupportedOperation
	}
	session, err := p.requireSession(captured.Reference().AccountID())
	if err != nil {
		return domaincalendar.Occurrence{}, err
	}
	if err := verifyCalendarWritePreflight(ctx, session, source); err != nil {
		return domaincalendar.Occurrence{}, err
	}

	newStart, newEnd, timed := update.Draft().Time().Timed()
	if !timed {
		return domaincalendar.Occurrence{}, appcalendar.ErrEventUpdateRejected
	}
	newSubject := update.Draft().Subject()
	startTrunc := newStart.UTC().Truncate(time.Second)
	endTrunc := newEnd.UTC().Truncate(time.Second)

	tz := resolveUpdateWindowsTimeZone(captured)
	op, err := wire.UpdateCalendarItem(
		wire.ItemID{ID: captured.ID().Value(), ChangeKey: source.Version().Value()},
		wire.CalendarPatch{
			Subject:  &newSubject,
			Start:    &startTrunc,
			End:      &endTrunc,
			TimeZone: tz,
		},
		session.ews.Version(),
	)
	if err != nil {
		return domaincalendar.Occurrence{}, appcalendar.ErrEventUpdateRejected
	}

	resp, err := ews.Call[wire.ItemResponse](ctx, session.ews, op)
	if err != nil {
		return domaincalendar.Occurrence{}, mapCalendarWriteError(err, appcalendar.ErrUpdateOutcomeUnknown)
	}
	msg, err := resp.Messages.Single()
	if err != nil {
		return domaincalendar.Occurrence{}, appcalendar.ErrUpdateOutcomeUnknown
	}
	if msgErr := msg.Err(); msgErr != nil {
		return domaincalendar.Occurrence{}, mapCalendarUpdateResponseError(msgErr)
	}

	snap, err := fetchCalendarItemSnapshot(ctx, session, captured.ID().Value())
	if err != nil {
		return domaincalendar.Occurrence{}, appcalendar.ErrUpdateOutcomeUnknown
	}
	occ, err := buildTimedOccurrence(captured.Reference(), captured.ID(), snap)
	if err != nil || !update.Confirms(occ) {
		return domaincalendar.Occurrence{}, appcalendar.ErrUpdateOutcomeUnknown
	}
	return occ, nil
}

// DeleteEvent implements [appcalendar.CalendarProvider].
func (p *Provider) DeleteEvent(ctx context.Context, event domaincalendar.VersionedEvent) error {
	occ := event.Occurrence()
	if occ.IsRecurring() || occ.HasAttendees() {
		return appshared.ErrUnsupportedOperation
	}
	session, err := p.requireSession(occ.Reference().AccountID())
	if err != nil {
		return err
	}
	if err := verifyCalendarWritePreflight(ctx, session, event); err != nil {
		return err
	}

	resp, err := ews.Call[wire.SimpleResponse](ctx, session.ews, wire.DeleteItem{
		Type: wire.DeleteMoveToDeletedItems,
		IDs:  wire.ItemIDs{wire.ItemID{ID: occ.ID().Value(), ChangeKey: event.Version().Value()}},
	})
	if err != nil {
		return mapCalendarWriteError(err, appcalendar.ErrDeleteOutcomeUnknown)
	}
	msg, err := resp.Messages.Single()
	if err != nil {
		return appcalendar.ErrDeleteOutcomeUnknown
	}
	if msgErr := msg.Err(); msgErr != nil {
		return mapCalendarDeleteResponseError(msgErr)
	}
	return nil
}

type calendarItemSnapshot struct {
	id              string
	changeKey       string
	marker          string
	subject         string
	location        string
	start           time.Time
	end             time.Time
	itemType        string
	isRecurring     bool
	isAllDay        bool
	isMeeting       bool
	isOnlineMeeting bool
	hasAttendees    bool
	startTZ         string
	endTZ           string
}

func (s calendarItemSnapshot) standaloneEditable() bool {
	if s.changeKey == "" || s.subject == "" || !s.end.After(s.start) {
		return false
	}
	if s.itemType != "" && s.itemType != "Single" {
		return false
	}
	return !s.isRecurring && !s.isAllDay && !s.isMeeting && !s.isOnlineMeeting && !s.hasAttendees
}

func (s calendarItemSnapshot) matchesOccurrence(occ domaincalendar.Occurrence) bool {
	if s.id != occ.ID().Value() {
		return false
	}
	subject, hasSubject := occ.Subject().Get()
	start, end, timed := occ.Time().Timed()
	return hasSubject && timed &&
		s.subject == subject &&
		s.start.Equal(start.UTC()) &&
		s.end.Equal(end.UTC())
}

func fetchCalendarItemSnapshot(
	ctx context.Context,
	session *accountSession,
	itemID string,
) (calendarItemSnapshot, error) {
	resp, err := ews.Call[wire.ItemResponse](ctx, session.ews, getCalendarSnapshotOp{id: itemID})
	if err != nil {
		return calendarItemSnapshot{}, err
	}
	msg, err := resp.Messages.Single()
	if err != nil {
		return calendarItemSnapshot{}, appshared.ErrInvalidResponse
	}
	if msgErr := msg.Err(); msgErr != nil {
		return calendarItemSnapshot{}, msgErr
	}
	it, err := msg.Items.Single()
	if err != nil {
		return calendarItemSnapshot{}, appshared.ErrInvalidResponse
	}
	if it.Kind() != "CalendarItem" {
		return calendarItemSnapshot{}, appcalendar.ErrEventNotEditable
	}
	if it.Start == nil || it.End == nil {
		return calendarItemSnapshot{}, appcalendar.ErrEventNotEditable
	}
	marker, _ := it.ExtendedProperties.Lookup(calendarOperationMarkerURI)
	return calendarItemSnapshot{
		id:              it.ItemID.ID,
		changeKey:       it.ItemID.ChangeKey,
		marker:          strings.TrimSpace(marker),
		subject:         it.Subject,
		location:        it.Location,
		start:           it.Start.Time.UTC(),
		end:             it.End.Time.UTC(),
		itemType:        it.CalendarItemType,
		isRecurring:     it.IsRecurring,
		isAllDay:        it.IsAllDayEvent,
		isMeeting:       it.IsMeeting,
		isOnlineMeeting: it.IsOnlineMeeting,
		hasAttendees:    len(it.RequiredAttendees) > 0 || len(it.OptionalAttendees) > 0 || len(it.Resources) > 0,
		startTZ:         firstNonEmpty(timeZoneRefID(it.StartTimeZone), it.StartTimeZoneID),
		endTZ:           firstNonEmpty(timeZoneRefID(it.EndTimeZone), it.EndTimeZoneID),
	}, nil
}

func verifyCalendarWritePreflight(
	ctx context.Context,
	session *accountSession,
	event domaincalendar.VersionedEvent,
) error {
	snap, err := fetchCalendarItemSnapshot(ctx, session, event.Occurrence().ID().Value())
	if err != nil {
		if errors.Is(err, appcalendar.ErrEventNotEditable) || isCalendarChangedError(err) {
			return appcalendar.ErrEventChanged
		}
		return mapCommonError(err)
	}
	if !snap.standaloneEditable() ||
		snap.changeKey != event.Version().Value() ||
		!snap.matchesOccurrence(event.Occurrence()) {
		return appcalendar.ErrEventChanged
	}
	return nil
}

func buildTimedOccurrence(
	view domaincalendar.ViewReference,
	id domainshared.EventID,
	snap calendarItemSnapshot,
) (domaincalendar.Occurrence, error) {
	var tp domaincalendar.OccurrenceTimePatch
	tp.SetStart(snap.start)
	tp.SetEnd(snap.end)
	tp.SetIsAllDay(false)

	var patch domaincalendar.OccurrencePatch
	if snap.subject != "" {
		patch.SetSubject(domainshared.Some(snap.subject))
	}
	if snap.location != "" {
		patch.SetLocation(domainshared.Some(snap.location))
	}
	if snap.startTZ != "" {
		patch.SetOriginalStartTimeZone(domainshared.Some(snap.startTZ))
	}
	if snap.endTZ != "" {
		patch.SetOriginalEndTimeZone(domainshared.Some(snap.endTZ))
	}
	patch.SetTime(tp)
	return patch.NewOccurrence(view, id)
}

func toWindowsTimeZone(zone string) string {
	zone = strings.TrimSpace(zone)
	if zone == "" {
		return "UTC"
	}
	if win, ok := wire.WindowsForIANA(zone); ok {
		return win
	}
	if _, ok := wire.IANAForWindows(zone); ok {
		return zone
	}
	return "UTC"
}

func resolveUpdateWindowsTimeZone(occ domaincalendar.Occurrence) string {
	if tz, ok := occ.OriginalStartTimeZone().Get(); ok {
		return toWindowsTimeZone(tz)
	}
	if tz, ok := occ.OriginalEndTimeZone().Get(); ok {
		return toWindowsTimeZone(tz)
	}
	return "UTC"
}

func timeZoneRefID(ref *wire.TimeZoneRef) string {
	if ref == nil {
		return ""
	}
	return ref.ID
}

func firstNonEmpty(a, b string) string {
	if strings.TrimSpace(a) != "" {
		return a
	}
	return b
}

func isCalendarChangedError(err error) bool {
	return wire.HasCode(err, wire.CodeItemNotFound, "ErrorIrresolvableConflict", "ErrorStaleObject", "ErrorInvalidChangeKey")
}

func mapCalendarReadError(err error) error {
	if errors.Is(err, wire.ErrCalendarWindowTooDense) {
		return fmt.Errorf("%w: %w", appshared.ErrResourceLimitExceeded, err)
	}
	return mapCommonError(err)
}

func mapLoadCalendarSnapshotError(err error) error {
	if errors.Is(err, appcalendar.ErrEventNotEditable) || isCalendarChangedError(err) {
		return appcalendar.ErrEventNotEditable
	}
	return mapCommonError(err)
}

func mapCalendarCreateError(err error) error {
	if errors.Is(err, transport.ErrOutcomeUnknown) ||
		errors.Is(err, context.Canceled) ||
		errors.Is(err, context.DeadlineExceeded) {
		return fmt.Errorf("%w: %w", appcalendar.ErrCreationOutcomeUnknown, err)
	}
	if wire.HasCode(err, wire.CodeSchemaValidation, wire.CodeInvalidServerVersion) {
		return fmt.Errorf("%w: %w", appcalendar.ErrEventCreationRejected, err)
	}
	return mapCommonError(err)
}

func mapCalendarCreateResponseError(err error) error {
	if isAccessDeniedCode(err) {
		return mapCommonError(err)
	}
	return fmt.Errorf("%w: %w", appcalendar.ErrEventCreationRejected, err)
}

func mapCalendarWriteError(err error, unknownErr error) error {
	if errors.Is(err, transport.ErrOutcomeUnknown) ||
		errors.Is(err, context.Canceled) ||
		errors.Is(err, context.DeadlineExceeded) {
		return fmt.Errorf("%w: %w", unknownErr, err)
	}
	return mapCommonError(err)
}

func mapCalendarUpdateResponseError(err error) error {
	if isCalendarChangedError(err) {
		return fmt.Errorf("%w: %w", appcalendar.ErrEventChanged, err)
	}
	if isAccessDeniedCode(err) {
		return mapCommonError(err)
	}
	return fmt.Errorf("%w: %w", appcalendar.ErrEventUpdateRejected, err)
}

func mapCalendarDeleteResponseError(err error) error {
	if isCalendarChangedError(err) {
		return fmt.Errorf("%w: %w", appcalendar.ErrEventChanged, err)
	}
	if isAccessDeniedCode(err) {
		return mapCommonError(err)
	}
	return fmt.Errorf("%w: %w", appcalendar.ErrEventDeletionRejected, err)
}

// CreateRecurringEvent is unsupported: EWS accounts do not write recurring series.
func (p *Provider) CreateRecurringEvent(
	context.Context,
	domaincalendar.EventCreation,
) (domaincalendar.SeriesMaster, error) {
	return domaincalendar.SeriesMaster{}, appshared.ErrUnsupportedOperation
}

// RecoverRecurringEventCreation is unsupported: EWS accounts do not write recurring series.
func (p *Provider) RecoverRecurringEventCreation(
	context.Context,
	domaincalendar.EventCreation,
) (domaincalendar.SeriesMaster, error) {
	return domaincalendar.SeriesMaster{}, appshared.ErrUnsupportedOperation
}

// LoadVersionedSeriesMaster is unsupported: EWS accounts do not write recurring series.
func (p *Provider) LoadVersionedSeriesMaster(
	context.Context,
	domaincalendar.ViewReference,
	domainshared.EventID,
) (domaincalendar.VersionedSeriesMaster, error) {
	return domaincalendar.VersionedSeriesMaster{}, appshared.ErrUnsupportedOperation
}

// UpdateSeriesMaster is unsupported: EWS accounts do not write recurring series.
func (p *Provider) UpdateSeriesMaster(
	context.Context,
	domaincalendar.SeriesMasterUpdate,
) (domaincalendar.SeriesMaster, error) {
	return domaincalendar.SeriesMaster{}, appshared.ErrUnsupportedOperation
}

// DeleteSeriesMaster is unsupported: EWS accounts do not write recurring series.
func (p *Provider) DeleteSeriesMaster(context.Context, domaincalendar.VersionedSeriesMaster) error {
	return appshared.ErrUnsupportedOperation
}

// LoadVersionedInvitation is unsupported: EWS meetings are excluded (ADR 0065),
// so no request is made.
func (p *Provider) LoadVersionedInvitation(
	context.Context,
	domaincalendar.ViewReference,
	domainshared.EventID,
	bool,
) (domaincalendar.VersionedInvitation, error) {
	return domaincalendar.VersionedInvitation{}, appshared.ErrUnsupportedOperation
}

// RespondToInvitation is unsupported: EWS meetings are excluded (ADR 0065), so
// no request is made.
func (p *Provider) RespondToInvitation(context.Context, domaincalendar.MeetingResponseRequest) error {
	return appshared.ErrUnsupportedOperation
}
