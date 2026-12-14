package calendar

import (
	"errors"
	"strings"
	"time"

	appcalendar "einfach-mail/internal/application/calendar"
	appshared "einfach-mail/internal/application/shared"
	domaincalendar "einfach-mail/internal/domain/calendar"
)

// repeatChoices returns the Repeat picker's choices. An existing series keeps
// repeating, so it does not offer to stop repeating.
func (c *composer) repeatChoices() []string {
	if c.scope == scopeSeries {
		return repeatChoices[1:]
	}
	return repeatChoices
}

// repeatEditable reports whether the Repeat controls are shown: for a new
// event and for a loaded series whose schedule the form can express.
func (c *composer) repeatEditable() bool {
	if c.edit {
		return c.scope == scopeSeries && !c.scheduleLocked
	}
	return true
}

// recurringDraft makes draft repeat as the Repeat controls say, in the zone
// the draft's local times are in.
func (c *composer) recurringDraft(draft domaincalendar.EventDraft) (domaincalendar.EventDraft, draftError) {
	recurrence, draftErr := c.repeat.recurrence(c.start, draft.TimeZone().Value())
	if draftErr != draftOK {
		return domaincalendar.EventDraft{}, draftErr
	}
	repeating, err := draft.WithRecurrence(recurrence)
	if err != nil {
		return domaincalendar.EventDraft{}, draftRepeatInvalid
	}
	return repeating, draftOK
}

// loadSeriesMaster fills the form from a loaded series. The form shows the
// series' first occurrence in the zone the series keeps its local time in. A
// series in a zone Go cannot map to an IANA zone, or one the Repeat controls
// cannot express, keeps its schedule and offers only the title, reminder, and online meeting.
func (c *composer) loadSeriesMaster(versioned domaincalendar.VersionedSeriesMaster, firstDay time.Weekday) {
	master := versioned.Master()
	c.master = versioned
	c.subject = master.Subject()
	zone := master.Recurrence().Range().TimeZone()
	c.scheduleLocked = true
	if startDate, endExclusive, allDay := master.Time().AllDay(); allDay {
		first, last := fromDomainDate(startDate), fromDomainDate(endExclusive).AddDays(-1)
		c.allDay, c.seriesZone, c.seriesZoneName, c.seriesZoneLabel = true, time.UTC, "UTC", "UTC"
		c.start, c.end = wallTime(first, defaultStartMinute, time.UTC), wallTime(last, defaultEndMinute, time.UTC)
		c.scheduleLocked = zone != "UTC"
	} else {
		start, end, _ := master.Time().Timed()
		c.allDay, c.start, c.end = false, start.UTC(), end.UTC()
		c.seriesZoneLabel = "UTC"
		if location, displayIANA, ok := domaincalendar.LoadTimeZoneLocation(zone); ok {
			c.seriesZone, c.seriesZoneName, c.seriesZoneLabel = location, zone, zone
			if zone != displayIANA {
				c.seriesZoneLabel = displayIANA + " (" + zone + ")"
			}
			c.start, c.end = start.In(location), end.In(location)
			c.scheduleLocked = false
		}
	}
	var expressible bool
	c.repeat, expressible = repeatFormOf(master.Recurrence(), c.start, zone, firstDay)
	c.scheduleLocked = c.scheduleLocked || !expressible
	c.loadReminderAndMeeting(master.Reminder(), master.IsOnlineMeeting())
	c.attendees.load(master.Attendees())
	c.phase, c.err = phaseEditing, nil
	c.confirmDelete = c.confirmOnLoad
}

// buildSeriesUpdate turns the form into an update of the loaded series. A
// schedule and repeat the person left as they were keep the series' own
// values and send only the changed title, reminder, and online meeting.
func (c *composer) buildSeriesUpdate() (domaincalendar.SeriesMasterUpdate, draftError) {
	subject := strings.TrimSpace(c.subject)
	if subject == "" {
		return domaincalendar.SeriesMasterUpdate{}, draftMissingSubject
	}
	if c.attendees.hasUnaddedText() {
		return domaincalendar.SeriesMasterUpdate{}, draftAttendeeNotAdded
	}
	master := c.master.Master()
	draft, err := domaincalendar.NewSeriesMasterTemplateUpdateDraft(master, subject)
	if err != nil {
		return domaincalendar.SeriesMasterUpdate{}, draftInvalidTime
	}
	if !c.scheduleLocked {
		scheduled, draftErr := c.scheduleDraft(subject, master)
		if draftErr != draftOK {
			return domaincalendar.SeriesMasterUpdate{}, draftErr
		}
		if !scheduled.Time().Equal(master.Time()) || !scheduled.Recurrence().Equal(master.Recurrence()) {
			draft = scheduled
		}
	}
	reminder, draftErr := c.reminderSetting()
	if draftErr != draftOK {
		return domaincalendar.SeriesMasterUpdate{}, draftErr
	}
	meeting, draftErr := c.onlineMeetingSetting()
	if draftErr != draftOK {
		return domaincalendar.SeriesMasterUpdate{}, draftErr
	}
	draft = draft.WithReminder(reminder).WithOnlineMeeting(meeting)
	if attendees, changed := c.attendees.attendeesFor(); changed {
		if draft, err = draft.WithAttendees(attendees); err != nil {
			return domaincalendar.SeriesMasterUpdate{}, draftAttendeesInvalid
		}
	}
	update, err := domaincalendar.NewSeriesMasterUpdate(c.master, draft)
	if errors.Is(err, domaincalendar.ErrNoEventChanges) {
		return domaincalendar.SeriesMasterUpdate{}, draftNoChanges
	}
	if err != nil {
		return domaincalendar.SeriesMasterUpdate{}, draftInvalidTime
	}
	return update, draftOK
}

// scheduleDraft is the draft of the schedule and repeat the form shows.
func (c *composer) scheduleDraft(
	subject string,
	master domaincalendar.SeriesMaster,
) (domaincalendar.SeriesMasterUpdateDraft, draftError) {
	recurrence, draftErr := c.repeat.recurrence(c.start, c.seriesZoneName)
	if draftErr != draftOK {
		return domaincalendar.SeriesMasterUpdateDraft{}, draftErr
	}
	var (
		draft domaincalendar.SeriesMasterUpdateDraft
		err   error
	)
	if c.allDay {
		start, endExclusive, dateErr := c.allDayDates()
		if dateErr != draftOK {
			return domaincalendar.SeriesMasterUpdateDraft{}, dateErr
		}
		draft, err = domaincalendar.NewAllDaySeriesMasterUpdateDraft(subject, start, endExclusive, recurrence)
	} else {
		sourceStart, sourceEnd, _ := master.Time().Timed()
		start, okStart := selectedInstant(c.start, sourceStart, c.seriesZone)
		end, okEnd := selectedInstant(c.end, sourceEnd, c.seriesZone)
		localStart, startOK := localDateTime(c.start)
		localEnd, endOK := localDateTime(c.end)
		switch {
		case !okStart || !okEnd:
			return domaincalendar.SeriesMasterUpdateDraft{}, draftAmbiguousLocalTime
		case !startOK || !endOK:
			return domaincalendar.SeriesMasterUpdateDraft{}, draftInvalidTime
		}
		draft, err = domaincalendar.NewTimedSeriesMasterUpdateDraft(domaincalendar.TimedSeriesMasterUpdateInput{
			Subject:    subject,
			LocalStart: localStart,
			LocalEnd:   localEnd,
			TimeZone:   c.seriesZoneName,
			Start:      start,
			End:        end,
			Recurrence: recurrence,
		})
	}
	if err != nil {
		return domaincalendar.SeriesMasterUpdateDraft{}, draftInvalidTime
	}
	return draft, draftOK
}

// applySeriesUpdate shows the outcome of updating the series.
func (c *composer) applySeriesUpdate(outcome appcalendar.SeriesUpdateOutcome, err error) {
	switch {
	case err == nil && outcome.CacheErr == nil:
		c.phase, c.err, c.meetingNotEnabled = phaseUpdated, nil, outcome.OnlineMeetingNotEnabled
	case err == nil:
		c.setFailure(phaseUpdatedNotCached, outcome.CacheErr)
	case appshared.OutcomeUnknown(err, appcalendar.ErrUpdateOutcomeUnknown),
		errors.Is(err, appcalendar.ErrInvalidUpdateConfirmation):
		c.setFailure(phaseUpdateUnknown, err)
	default:
		c.setFailure(phaseUpdateFailed, err)
	}
}

// seriesUpdateNeedsSync reports a series update whose outcome the cache may not reflect.
func seriesUpdateNeedsSync(outcome appcalendar.SeriesUpdateOutcome, err error) bool {
	return updateNeedsSync(appcalendar.UpdateOutcome{CacheErr: outcome.CacheErr}, err)
}

// deleteMessage is the question the deletion dialog asks.
func (c *composer) deleteMessage() string {
	var message string
	switch c.scope {
	case scopeSeries:
		message = "This removes every occurrence of this repeating event from your calendar. This cannot be undone."
	case scopeOccurrence:
		message = "This removes only this occurrence from your calendar. This cannot be undone."
	default:
		message = "This removes the appointment from your calendar. This cannot be undone."
	}
	if len(c.attendees.loaded) > 0 {
		message += " Attendees are sent a cancellation by email."
	}
	return message
}
