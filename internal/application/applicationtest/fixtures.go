package applicationtest

import (
	"fmt"
	"time"

	domaincalendar "einfach-mail/internal/domain/calendar"
	domainmail "einfach-mail/internal/domain/mail"
	domainshared "einfach-mail/internal/domain/shared"
)

// AccountID returns a synthetic account ID.
func AccountID(name string) domainshared.AccountID {
	return Must(domainshared.NewAccountID("account-" + name))
}

// FolderRef returns a synthetic folder reference of account.
func FolderRef(account domainshared.AccountID, name string) domainmail.FolderReference {
	return domainmail.NewFolderReference(account, Must(domainshared.NewFolderID("folder-"+name)))
}

// MessageID returns a synthetic message ID.
func MessageID(name string) domainshared.MessageID {
	return Must(domainshared.NewMessageID("message-" + name))
}

// Folder returns a root-level folder with an optional kind.
func Folder(reference domainmail.FolderReference, kind domainshared.Option[domainmail.FolderKind]) domainmail.Folder {
	return Must(domainmail.NewFolder(reference, domainshared.None[domainmail.FolderReference](), "Synthetic")).
		WithKind(kind)
}

// ChildFolder returns a folder below parent.
func ChildFolder(reference, parent domainmail.FolderReference) domainmail.Folder {
	return Must(domainmail.NewFolder(reference, domainshared.Some(parent), "Synthetic child"))
}

// Message returns a cached message with synthetic metadata.
func Message(folder domainmail.FolderReference, id domainshared.MessageID, state domainmail.ReadState) domainmail.Message {
	from := Must(domainmail.NewMailbox("sender@example.test", domainshared.None[string]()))
	origin := domainmail.NewMessageOrigin(domainshared.Some(from), domainshared.Some(from))
	metadata := domainmail.NewMessageMetadata(origin, time.Date(2030, 1, 7, 9, 0, 0, 0, time.UTC), state).
		WithSubject(domainshared.Some("Synthetic subject"))
	return domainmail.NewMessage(folder, id, metadata)
}

// UpsertChange returns a delta change that creates a complete message.
func UpsertChange(id domainshared.MessageID) domainmail.DeltaChange {
	from := Must(domainmail.NewMailbox("sender@example.test", domainshared.None[string]()))
	var patch domainmail.MessageMetadataPatch
	patch.SetSubject(domainshared.Some("Synthetic subject"))
	patch.SetFrom(domainshared.Some(from))
	patch.SetSender(domainshared.Some(from))
	patch.SetReceivedAt(time.Date(2030, 1, 7, 9, 0, 0, 0, time.UTC))
	patch.SetReadState(domainmail.ReadStateUnread)
	return domainmail.NewUpsertChange(id, patch)
}

// View returns a one-week calendar view of account starting on 2030-01-07.
func View(account domainshared.AccountID) domaincalendar.ViewReference {
	start := time.Date(2030, 1, 7, 0, 0, 0, 0, time.UTC)
	end := start.AddDate(0, 0, 7)
	viewRange := Must(domaincalendar.NewViewRange(start, end, domaincalendar.DateOf(start), domaincalendar.DateOf(end)))
	return domaincalendar.NewViewReference(account, viewRange)
}

// ViewBetween returns the view of the UTC days from start up to, and not
// including, end.
func ViewBetween(account domainshared.AccountID, start, end time.Time) domaincalendar.ViewReference {
	viewRange := Must(domaincalendar.NewViewRange(start, end, domaincalendar.DateOf(start), domaincalendar.DateOf(end)))
	return domaincalendar.NewViewReference(account, viewRange)
}

// Creation returns a valid one-hour event creation in view.
func Creation(view domaincalendar.ViewReference, subject string) domaincalendar.EventCreation {
	start := view.Range().Start().Add(9 * time.Hour)
	end := start.Add(time.Hour)
	timeZone := Must(domaincalendar.NewTimeZoneID("UTC"))
	localStart := Must(domaincalendar.NewLocalDateTime(domaincalendar.DateOf(start), 9, 0, 0))
	localEnd := Must(domaincalendar.NewLocalDateTime(domaincalendar.DateOf(end), 10, 0, 0))
	draft := Must(domaincalendar.NewTimedEventDraft(domaincalendar.TimedEventInput{
		Subject:    subject,
		LocalStart: localStart,
		LocalEnd:   localEnd,
		TimeZone:   timeZone,
		Start:      start,
		End:        end,
	}))
	return Must(domaincalendar.NewEventCreation(view, draft))
}

// Occurrence returns a timed occurrence in view.
func Occurrence(
	view domaincalendar.ViewReference,
	id string,
	subject string,
	start, end time.Time,
) domaincalendar.Occurrence {
	return occurrence(view, Must(domainshared.NewEventID("event-"+id)), subject, start, end)
}

func occurrence(
	view domaincalendar.ViewReference,
	id domainshared.EventID,
	subject string,
	start, end time.Time,
) domaincalendar.Occurrence {
	return occurrenceAt(view, id, subject, Must(domaincalendar.NewTimedOccurrence(start, end)))
}

// occurrenceAt returns an occurrence at the timed or all-day range occurrenceTime.
func occurrenceAt(
	view domaincalendar.ViewReference,
	id domainshared.EventID,
	subject string,
	occurrenceTime domaincalendar.OccurrenceTime,
) domaincalendar.Occurrence {
	var timePatch domaincalendar.OccurrenceTimePatch
	if startDate, endDate, allDay := occurrenceTime.AllDay(); allDay {
		timePatch.SetStart(startDate.MidnightUTC())
		timePatch.SetEnd(endDate.MidnightUTC())
		timePatch.SetIsAllDay(true)
	} else {
		start, end, _ := occurrenceTime.Timed()
		timePatch.SetStart(start)
		timePatch.SetEnd(end)
		timePatch.SetIsAllDay(false)
	}
	var patch domaincalendar.OccurrencePatch
	patch.SetSubject(domainshared.Some(subject))
	patch.SetTime(timePatch)
	return Must(patch.NewOccurrence(view, id))
}

// AllDayCreation returns a valid two-day all-day event creation in view, on
// the view's second and third dates.
func AllDayCreation(view domaincalendar.ViewReference, subject string) domaincalendar.EventCreation {
	first := domaincalendar.DateOf(view.Range().Start().AddDate(0, 0, 1))
	endExclusive := domaincalendar.DateOf(view.Range().Start().AddDate(0, 0, 3))
	draft := Must(domaincalendar.NewAllDayEventDraft(subject, first, endExclusive))
	return Must(domaincalendar.NewEventCreation(view, draft))
}

// AllDayOccurrence returns an all-day occurrence in view over the half-open
// date range start to endExclusive.
func AllDayOccurrence(
	view domaincalendar.ViewReference,
	id string,
	subject string,
	start, endExclusive domaincalendar.Date,
) domaincalendar.Occurrence {
	allDay := Must(domaincalendar.NewAllDayOccurrence(start, endExclusive))
	return occurrenceAt(view, Must(domainshared.NewEventID("event-"+id)), subject, allDay)
}

// CreatedOccurrence returns the occurrence a provider confirms for creation.
//
// It carries the reminder and online meeting the draft requested.
func CreatedOccurrence(creation domaincalendar.EventCreation, id string) domaincalendar.Occurrence {
	occurrence := occurrenceAt(
		creation.View(),
		Must(domainshared.NewEventID("event-"+id)),
		creation.Draft().Subject(),
		creation.Draft().Time(),
	)
	return withRequestedDetails(occurrence, creation.Draft().Reminder(), creation.Draft().OnlineMeeting())
}

// WithoutOnlineMeeting returns event as a server that declined an online
// meeting would report it.
func WithoutOnlineMeeting(event domaincalendar.Occurrence) domaincalendar.Occurrence {
	var patch domaincalendar.OccurrencePatch
	patch.SetOnlineMeeting(false)
	Must(struct{}{}, patch.ApplyTo(&event))
	return event
}

// withRequestedDetails applies the reminder and online meeting a request
// specified and leaves the occurrence's other values alone.
func withRequestedDetails(
	occurrence domaincalendar.Occurrence,
	reminder domaincalendar.ReminderSetting,
	onlineMeeting domaincalendar.OnlineMeetingSetting,
) domaincalendar.Occurrence {
	var patch domaincalendar.OccurrencePatch
	switch requested, on := reminder.Reminder(); {
	case on:
		patch.SetReminder(domainshared.Some(requested))
	case reminder.Kind() == domaincalendar.ReminderOff:
		patch.SetReminder(domainshared.None[domaincalendar.Reminder]())
	}
	switch provider, on := onlineMeeting.Provider(); {
	case on:
		patch.SetOnlineMeeting(true)
		patch.SetOnlineMeetingProvider(domainshared.Some(provider))
	case onlineMeeting.Kind() == domaincalendar.OnlineMeetingOff:
		patch.SetOnlineMeeting(false)
	}
	Must(struct{}{}, patch.ApplyTo(&occurrence))
	return occurrence
}

// Versioned pairs an occurrence with a synthetic provider version.
func Versioned(occurrence domaincalendar.Occurrence) domaincalendar.VersionedEvent {
	return domaincalendar.NewVersionedEvent(occurrence, Must(domaincalendar.NewEventVersion("v1")))
}

// Must returns value, panicking when err is set. It builds fixtures from
// synthetic values that are valid by construction.
func Must[T any](value T, err error) T {
	if err != nil {
		panic(fmt.Sprintf("applicationtest fixture: %v", err))
	}
	return value
}

// UpdatedOccurrence returns the occurrence a provider confirms for update.
//
// It keeps the source's reminder and online meeting unless the draft specifies them.
func UpdatedOccurrence(update domaincalendar.EventUpdate) domaincalendar.Occurrence {
	source := update.Source().Occurrence()
	occurrence := occurrenceAt(source.Reference(), source.ID(), update.Draft().Subject(), update.Draft().Time())
	var keep domaincalendar.OccurrencePatch
	keep.SetReminder(source.Reminder())
	keep.SetOnlineMeeting(source.IsOnlineMeeting())
	keep.SetOnlineMeetingProvider(source.OnlineMeetingProvider())
	Must(struct{}{}, keep.ApplyTo(&occurrence))
	return withRequestedDetails(occurrence, update.Draft().Reminder(), update.Draft().OnlineMeeting())
}

// Update returns an update that moves event one hour later with a new subject.
func Update(event domaincalendar.VersionedEvent, subject string) domaincalendar.EventUpdate {
	start, end, _ := event.Occurrence().Time().Timed()
	draft := Must(domaincalendar.NewTimedEventUpdateDraft(subject, start.Add(time.Hour), end.Add(time.Hour)))
	return Must(domaincalendar.NewEventUpdate(event, draft))
}
