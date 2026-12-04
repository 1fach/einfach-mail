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
	var timePatch domaincalendar.OccurrenceTimePatch
	timePatch.SetStart(start)
	timePatch.SetEnd(end)
	timePatch.SetIsAllDay(false)
	var patch domaincalendar.OccurrencePatch
	patch.SetSubject(domainshared.Some(subject))
	patch.SetTime(timePatch)
	return Must(patch.NewOccurrence(view, id))
}

// CreatedOccurrence returns the occurrence a provider confirms for creation.
func CreatedOccurrence(creation domaincalendar.EventCreation, id string) domaincalendar.Occurrence {
	start, end, _ := creation.Draft().Time().Timed()
	return Occurrence(creation.View(), id, creation.Draft().Subject(), start, end)
}

// Versioned pairs an occurrence with a synthetic provider version.
func Versioned(occurrence domaincalendar.Occurrence) domaincalendar.VersionedEvent {
	return Must(domaincalendar.NewVersionedEvent(occurrence, Must(domaincalendar.NewEventVersion("v1"))))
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
func UpdatedOccurrence(update domaincalendar.EventUpdate) domaincalendar.Occurrence {
	source := update.Source().Occurrence()
	start, end, _ := update.Draft().Time().Timed()
	return occurrence(source.Reference(), source.ID(), update.Draft().Subject(), start, end)
}

// Update returns an update that moves event one hour later with a new subject.
func Update(event domaincalendar.VersionedEvent, subject string) domaincalendar.EventUpdate {
	start, end, _ := event.Occurrence().Time().Timed()
	draft := Must(domaincalendar.NewTimedEventUpdateDraft(subject, start.Add(time.Hour), end.Add(time.Hour)))
	return Must(domaincalendar.NewEventUpdate(event, draft))
}
