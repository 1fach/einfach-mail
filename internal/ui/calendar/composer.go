package calendar

import (
	"errors"
	"slices"
	"strings"
	"time"

	appcalendar "einfach-mail/internal/application/calendar"
	appshared "einfach-mail/internal/application/shared"
	domainaccount "einfach-mail/internal/domain/account"
	domaincalendar "einfach-mail/internal/domain/calendar"
	domainmail "einfach-mail/internal/domain/mail"
	"einfach-mail/internal/ui/components"
	"einfach-mail/internal/ui/theme"
)

// composerPhase is where the composer is in creating, recovering, editing or
// deleting one event. Phases that carry an error keep it in composer.err; the
// pending phases keep their creation in composer.creation.
type composerPhase int

const (
	// Creation of a new event.
	phaseDraft composerPhase = iota
	phaseInvalidDraft
	phaseDraftFailed // the workflow refused before dispatch
	phaseResolutionRequired
	phaseResolutionFailed
	phaseCreated
	phaseRejected

	// A creation saved in the cache, which is checked and never sent again.
	phasePendingUnresolved
	phaseCreating
	phaseChecking
	phaseStillUnresolved
	phaseRecoveryFailed
	phaseConfirmedNotCached
	phaseRejectedPending
	phaseRejectedCleanupFailed
	phaseDiscarding

	// An existing event, loaded with its provider version.
	phaseLoading
	phaseLoadFailed
	phaseEditing
	phaseEditInvalid
	phaseSubmitting
	phaseUpdateFailed
	phaseUpdated
	phaseUpdatedNotCached
	phaseUpdateUnknown
	phaseDeleting
	phaseDeleted
	phaseDeletedNotCached
	phaseDeleteUnknown
	phaseDeleteFailed

	// A repeating event waits for the choice of what to edit.
	phaseChooseScope
)

// composerScope is what the dialog changes of an event: a single event, one
// occurrence of a repeating event, or the whole series.
type composerScope int

const (
	scopeSingle composerScope = iota
	scopeOccurrence
	scopeSeries
)

// draftError is a form value the composer cannot turn into a write.
type draftError int

const (
	draftOK draftError = iota
	draftMissingSubject
	draftInvalidTime
	draftAmbiguousLocalTime
	draftOutsideShownPeriod
	draftInvalidDates
	draftNoChanges
	draftInvalidReminder
	draftMeetingUnavailable
	draftRepeatNeedsDay
	draftRepeatStartNotOnDay
	draftRepeatEndBeforeStart
	draftRepeatInvalid
	draftAttendeeNotAdded
	draftAttendeesInvalid
)

// defaultStartMinute and defaultEndMinute are the times a new event starts
// with on the week's first day.
const (
	defaultStartMinute = 9 * 60
	defaultEndMinute   = 9*60 + 30
)

// composer is the event dialog's model: one create, recovery or edit session.
type composer struct {
	edit     bool
	phase    composerPhase
	err      error
	draftErr draftError
	title    string

	creation  domaincalendar.EventCreation
	versioned domaincalendar.VersionedEvent

	// Form values, which the dialog's inputs show. start and end are wall
	// times in the week's zone. For an all-day event only their dates count:
	// start is the first day and end the last day, inclusive.
	subject    string
	allDay     bool
	start, end time.Time

	// reminderChoice is the picker's selection, one of reminderOptions.
	// reminderInitial is what the form started with, so a picker the person
	// left alone sends nothing. reminderLoaded is the loaded event's lead
	// time in minutes, or noReminder, which keeps an unusual lead time
	// selectable.
	reminderChoice, reminderInitial string
	reminderLoaded                  int
	// meetingOn is the Online meeting box; meetingInitial is what the form
	// started with. meetingSupport and meetingProvider are the organization's
	// answer, read when the dialog opens.
	meetingOn, meetingInitial bool
	meetingSupport            meetingAvailability
	meetingProvider           domaincalendar.OnlineMeetingProvider
	// meetingNotEnabled says the server saved the event without the online
	// meeting that was asked for.
	meetingNotEnabled bool

	// scope is what an edit changes. source is the occurrence of a repeating
	// event the dialog was opened for, and master the loaded series.
	scope  composerScope
	source domaincalendar.Occurrence
	master domaincalendar.VersionedSeriesMaster
	// repeat is the Repeat controls' form. A series whose time zone or repeat
	// pattern the form cannot express keeps its schedule: scheduleLocked.
	repeat         repeatForm
	scheduleLocked bool
	// seriesZone is the zone a loaded series keeps its local time in.
	// seriesZoneName is the zone exactly as the provider stored it, an IANA
	// name or a Windows time zone ID, and is what an update sends back.
	// seriesZoneLabel is what the form shows for it.
	seriesZone      *time.Location
	seriesZoneName  string
	seriesZoneLabel string

	// attendees is the invited people. confirmInvites asks, in an alert,
	// whether to send the email a save causes, and invitesConfirmed is the
	// answer for the one save that follows.
	attendees        attendeeForm
	confirmInvites   bool
	invitesConfirmed bool

	confirmDelete bool
	// confirmOnLoad asks to confirm deletion as soon as the event loads.
	confirmOnLoad bool

	// inputs are the signals of the dialog's controls, made by form.
	inputs *composerInputs
}

// newCreateComposer opens a draft, or the account's saved creation, which is
// only checked or cleared and never sent again.
func newCreateComposer(
	period CalendarPeriod,
	day components.Date,
	pending domaincalendar.PendingEventCreation,
	hasPending bool,
	title string,
) *composer {
	c := &composer{
		phase:           phaseDraft,
		title:           title,
		start:           localMidnight(day, period.Zone()).Add(defaultStartMinute * time.Minute),
		end:             localMidnight(day, period.Zone()).Add(defaultEndMinute * time.Minute),
		reminderChoice:  reminderDefaultLabel,
		reminderInitial: reminderDefaultLabel,
		reminderLoaded:  noReminder,
		repeat:          newRepeatForm(localMidnight(day, period.Zone()), period.FirstWeekday()),
	}
	if hasPending {
		c.creation = pending.Creation()
		c.phase = phasePendingUnresolved
		if pending.IsRejected() {
			c.phase = phaseRejectedPending
		}
	}
	return c
}

// newEditComposer opens an existing event while its versioned copy loads.
func newEditComposer(title string) *composer {
	return &composer{edit: true, phase: phaseLoading, title: title, reminderLoaded: noReminder}
}

// isPending reports whether the composer holds a saved creation.
func (c *composer) isPending() bool {
	return c.phase >= phasePendingUnresolved && c.phase <= phaseDiscarding
}

// writeInFlight reports whether a provider or cache write is running, which
// the dialog and the workspace must not abandon.
func (c *composer) writeInFlight() bool {
	switch c.phase {
	case phaseCreating, phaseChecking, phaseDiscarding, phaseSubmitting, phaseDeleting:
		return true
	default:
		return false
	}
}

func (c *composer) requiredAction() domainaccount.CalendarAction {
	if c.edit {
		return domainaccount.CalendarActionUpdateEvent
	}
	return domainaccount.CalendarActionCreateEvent
}

// canSubmit reports whether the primary action is enabled. A saved creation
// is checked or cleared without the create capability, as recovery never
// creates.
func (c *composer) canSubmit(caps domainaccount.CalendarCapabilities) bool {
	switch {
	case c.isPending():
		return !c.writeInFlight()
	case !c.edit:
		ready := c.phase == phaseDraft || c.phase == phaseInvalidDraft || c.phase == phaseDraftFailed
		return ready && caps.Supports(domainaccount.CalendarActionCreateEvent)
	default:
		return c.editReady() && caps.Supports(domainaccount.CalendarActionUpdateEvent) && c.supportsScope(caps)
	}
}

// supportsScope reports whether the account may write what the dialog edits:
// anything of a repeating event needs the recurring capability.
func (c *composer) supportsScope(caps domainaccount.CalendarCapabilities) bool {
	return c.scope == scopeSingle || caps.Supports(domainaccount.CalendarActionWriteRecurringEvents)
}

// editReady reports whether the loaded event accepts another write.
func (c *composer) editReady() bool {
	switch c.phase {
	case phaseEditing, phaseEditInvalid:
		return true
	case phaseUpdateFailed, phaseDeleteFailed:
		return !c.isTerminalFailure()
	default:
		return false
	}
}

// isTerminalFailure reports a failure after which the loaded version must not
// be written again: the event changed, may have changed, or cannot be written.
func (c *composer) isTerminalFailure() bool {
	for _, target := range []error{
		appcalendar.ErrInvalidVersionedEvent,
		appcalendar.ErrInvalidUpdateConfirmation,
		appcalendar.ErrCalendarWriteSyncRequired,
		appcalendar.ErrEventChanged,
		appcalendar.ErrEventNotEditable,
		appcalendar.ErrUpdateOutcomeUnknown,
		appcalendar.ErrDeleteOutcomeUnknown,
	} {
		if errors.Is(c.err, target) {
			return true
		}
	}
	return false
}

func (c *composer) canDelete(caps domainaccount.CalendarCapabilities) bool {
	return c.edit && c.editReady() && caps.Supports(domainaccount.CalendarActionDeleteEvent) && c.supportsScope(caps)
}

// showSchedule reports whether the date and time fields are shown: not for a
// series whose schedule the form cannot express.
func (c *composer) showSchedule() bool {
	return c.scope != scopeSeries || !c.scheduleLocked
}

// showFields reports whether the form fields are shown: for a draft, and for
// a loaded event that can still be changed.
func (c *composer) showFields(caps domainaccount.CalendarCapabilities) bool {
	if !caps.Supports(c.requiredAction()) {
		return false
	}
	if c.edit {
		return c.editReady()
	}
	return !c.isPending()
}

// submitLabel returns the primary button text, or false for no button.
func (c *composer) submitLabel() (string, bool) {
	switch c.phase {
	case phaseDraft, phaseInvalidDraft, phaseDraftFailed:
		return "Create event", true
	case phaseDiscarding:
		return "Clearing draft…", true
	case phaseRejectedPending, phaseRejectedCleanupFailed:
		return "Clear rejected draft", true
	case phaseCreating:
		return "Creating event…", true
	case phaseChecking:
		return "Checking event status…", true
	case phasePendingUnresolved, phaseStillUnresolved, phaseRecoveryFailed, phaseConfirmedNotCached:
		return "Check event status", true
	case phaseSubmitting:
		return "Saving changes…", true
	case phaseEditing, phaseEditInvalid, phaseUpdateFailed, phaseDeleting, phaseDeleteFailed:
		return "Save changes", c.editReady() || c.phase == phaseDeleting
	default:
		return "", false
	}
}

// pendingNote explains a saved creation above its status.
func (c *composer) pendingNote() string {
	switch c.phase {
	case phaseCreating:
		return "The event is being sent once. If the result is unclear, checking its status will not send it again."
	case phaseConfirmedNotCached:
		return "The calendar server confirmed this event, but the local calendar could not save it. Checking its status can recover it without creating another event."
	case phaseRejectedPending:
		return "The calendar server rejected this event. Clear the saved draft locally before submitting a corrected event."
	case phaseRejectedCleanupFailed:
		return "The rejected event stays saved until local cleanup succeeds."
	case phaseDiscarding:
		return "Clearing the rejected draft locally…"
	default:
		if c.isPending() {
			return "This event may already exist. Checking its status never creates it again. An inconclusive result keeps this draft saved and blocks another event and account removal."
		}
		return ""
	}
}

// statusText returns the outcome or failure message of the last action.
func (c *composer) statusText() string {
	switch c.phase {
	case phaseDraftFailed:
		return creationErrorText(c.err)
	case phaseRecoveryFailed:
		return pendingRecoveryErrorText(c.err)
	case phaseStillUnresolved:
		return "The calendar server could not confirm whether this event exists. The saved draft remains unresolved."
	case phaseCreated:
		if c.meetingNotEnabled {
			return "Event created and saved to the calendar. " + meetingNotEnabledNote
		}
		return "Event created and saved to the calendar."
	case phaseRejected:
		if errors.Is(c.err, appcalendar.ErrOnlineMeetingRejected) {
			return meetingRefusedCreation
		}
		return "The calendar server rejected this event. Correct the details and submit a new event."
	case phaseRejectedCleanupFailed:
		return "The calendar server rejected this event, but its saved draft could not be cleared: " + rejectedCleanupErrorText(c.err)
	case phaseResolutionRequired:
		return "Another event operation needs attention. Close this dialog, refresh the calendar, and resolve the saved operation."
	case phaseResolutionFailed:
		return pendingResolutionErrorText(c.err)
	case phaseLoadFailed, phaseUpdateFailed:
		return updateErrorText(c.err)
	case phaseUpdated:
		if c.meetingNotEnabled {
			return "Event changes were saved to the calendar. " + meetingNotEnabledNote
		}
		return "Event changes were saved to the calendar."
	case phaseUpdatedNotCached:
		return "The calendar server confirmed the changes, but they could not be saved locally. Sync every calendar view already synced for this account before editing another event."
	case phaseUpdateUnknown:
		return "The calendar server may have applied these changes. Sync every calendar view already synced for this account before editing another event."
	case phaseDeleting:
		return "Deleting the appointment…"
	case phaseDeleted:
		return "Appointment deleted from the calendar."
	case phaseDeletedNotCached:
		return "The calendar server confirmed the deletion, but the local calendar could not be updated. Sync every calendar view already synced for this account before making another calendar change."
	case phaseDeleteUnknown:
		return "The calendar server may have deleted this appointment. Sync every calendar view already synced for this account before making another calendar change."
	case phaseDeleteFailed:
		return deletionErrorText(c.err)
	default:
		return ""
	}
}

func (c *composer) statusTone() theme.Tone {
	switch c.phase {
	case phaseCreated, phaseUpdated:
		if c.meetingNotEnabled {
			return theme.ToneWarning
		}
		return theme.ToneSuccess
	case phaseDeleted:
		return theme.ToneSuccess
	case phaseDeleting:
		return theme.ToneInfo
	case phaseUpdatedNotCached, phaseUpdateUnknown, phaseDeletedNotCached, phaseDeleteUnknown, phaseStillUnresolved:
		return theme.ToneWarning
	default:
		return theme.ToneError
	}
}

// needsPermissionReview reports a failure caused by missing write consent.
func (c *composer) needsPermissionReview() bool {
	switch c.phase {
	case phaseDraftFailed, phaseRecoveryFailed, phaseLoadFailed, phaseUpdateFailed, phaseDeleteFailed:
		return errors.Is(c.err, appshared.ErrAccessDenied)
	default:
		return false
	}
}

// setFailure moves to phase with err.
func (c *composer) setFailure(phase composerPhase, err error) {
	c.phase, c.err = phase, err
}

// loadEvent fills the form from a loaded versioned event. An all-day event
// shows its first and last day, and keeps the default times a person gets
// when turning All day off.
func (c *composer) loadEvent(versioned domaincalendar.VersionedEvent, zone *time.Location) {
	c.versioned = versioned
	c.subject, _ = versioned.Occurrence().Subject().Get()
	if startDate, endExclusive, allDay := versioned.Occurrence().Time().AllDay(); allDay {
		first, lastExclusive := fromDomainDate(startDate), fromDomainDate(endExclusive)
		c.allDay = true
		c.start = wallTime(first, defaultStartMinute, zone)
		c.end = wallTime(lastExclusive.AddDays(-1), defaultEndMinute, zone)
	} else {
		start, end, _ := versioned.Occurrence().Time().Timed()
		c.allDay = false
		c.start, c.end = start.In(zone), end.In(zone)
	}
	c.loadReminderAndMeeting(versioned.Occurrence().Reminder(), versioned.Occurrence().IsOnlineMeeting())
	c.attendees.load(versioned.Occurrence().Attendees())
	c.phase, c.err = phaseEditing, nil
	c.confirmDelete = c.confirmOnLoad
}

// wallTime is the wall-clock minute of the day minutes after midnight on
// date in zone, even on a day a clock change moves the hours.
func wallTime(date components.Date, minutes int, zone *time.Location) time.Time {
	return time.Date(date.Year, date.Month, date.Day, minutes/60, minutes%60, 0, 0, zone)
}

// confirmedToEmail reports whether a save may proceed. A save that emails
// attendees first asks, in an alert, whether to send; the answer covers that
// one save, so a retry asks again.
func (c *composer) confirmedToEmail() bool {
	if !c.attendees.emailsPeople() {
		return true
	}
	if c.invitesConfirmed {
		c.invitesConfirmed = false
		return true
	}
	c.confirmInvites = true
	return false
}

// inviteWording returns the confirmation alert's title and send button: a new
// meeting sends invitations, and a change to one that has attendees sends
// updates.
func (c *composer) inviteWording() (title, send string) {
	if c.edit && len(c.attendees.loaded) > 0 {
		return "Send updates to attendees?", "Send updates"
	}
	return "Send invitations?", "Send invitations"
}

// buildCreation turns the form into a creation in period.
func (c *composer) buildCreation(period CalendarPeriod, own []domainmail.Recipient) (domaincalendar.EventCreation, draftError) {
	subject := strings.TrimSpace(c.subject)
	if subject == "" {
		return domaincalendar.EventCreation{}, draftMissingSubject
	}
	if c.attendees.hasUnaddedText() {
		return domaincalendar.EventCreation{}, draftAttendeeNotAdded
	}
	if slices.ContainsFunc(c.attendees.list, func(a domaincalendar.Attendee) bool { return isOwnAddress(a.Address(), own) }) {
		return domaincalendar.EventCreation{}, draftAttendeesInvalid
	}
	var draft domaincalendar.EventDraft
	var draftErr draftError
	if c.allDay {
		draft, draftErr = c.allDayDraft(subject, period)
	} else {
		draft, draftErr = c.timedDraft(subject, period)
	}
	if draftErr != draftOK {
		return domaincalendar.EventCreation{}, draftErr
	}
	if c.repeat.repeats() {
		if draft, draftErr = c.recurringDraft(draft); draftErr != draftOK {
			return domaincalendar.EventCreation{}, draftErr
		}
	}
	reminder, draftErr := c.reminderSetting()
	if draftErr != draftOK {
		return domaincalendar.EventCreation{}, draftErr
	}
	meeting, draftErr := c.onlineMeetingSetting()
	if draftErr != draftOK {
		return domaincalendar.EventCreation{}, draftErr
	}
	draft = draft.WithReminder(reminder).WithOnlineMeeting(meeting)
	if len(c.attendees.list) > 0 {
		var attendeesErr error
		if draft, attendeesErr = draft.WithAttendees(c.attendees.list); attendeesErr != nil {
			return domaincalendar.EventCreation{}, draftAttendeesInvalid
		}
	}
	creation, err := domaincalendar.NewEventCreation(period.View(), draft)
	if err != nil {
		return domaincalendar.EventCreation{}, draftInvalidTime
	}
	return creation, draftOK
}

func (c *composer) timedDraft(subject string, period CalendarPeriod) (domaincalendar.EventDraft, draftError) {
	localStart, startOK := localDateTime(c.start)
	localEnd, endOK := localDateTime(c.end)
	if !startOK || !endOK {
		return domaincalendar.EventDraft{}, draftInvalidTime
	}
	start, okStart := resolveLocal(c.start, period.Zone())
	end, okEnd := resolveLocal(c.end, period.Zone())
	if !okStart || !okEnd {
		return domaincalendar.EventDraft{}, draftAmbiguousLocalTime
	}
	if !period.Contains(components.DateOf(c.start)) || !period.Contains(components.DateOf(c.end)) {
		return domaincalendar.EventDraft{}, draftOutsideShownPeriod
	}
	zoneID, err := domaincalendar.NewTimeZoneID(period.ZoneLabel())
	if err != nil {
		return domaincalendar.EventDraft{}, draftInvalidTime
	}
	draft, err := domaincalendar.NewTimedEventDraft(domaincalendar.TimedEventInput{
		Subject:    subject,
		LocalStart: localStart,
		LocalEnd:   localEnd,
		TimeZone:   zoneID,
		Start:      start,
		End:        end,
	})
	if err != nil {
		return domaincalendar.EventDraft{}, draftInvalidTime
	}
	return draft, draftOK
}

func (c *composer) allDayDraft(subject string, period CalendarPeriod) (domaincalendar.EventDraft, draftError) {
	if !period.Contains(components.DateOf(c.start)) || !period.Contains(components.DateOf(c.end)) {
		return domaincalendar.EventDraft{}, draftOutsideShownPeriod
	}
	start, endExclusive, draftErr := c.allDayDates()
	if draftErr != draftOK {
		return domaincalendar.EventDraft{}, draftErr
	}
	draft, err := domaincalendar.NewAllDayEventDraft(subject, start, endExclusive)
	if err != nil {
		return domaincalendar.EventDraft{}, draftInvalidTime
	}
	return draft, draftOK
}

// allDayDates returns the form's first day and, as an exclusive bound, the
// day after its last day. Only the dates matter: no time or zone converts them.
func (c *composer) allDayDates() (start, endExclusive domaincalendar.Date, draftErr draftError) {
	first, last := components.DateOf(c.start), components.DateOf(c.end)
	if compareDates(last, first) < 0 {
		return domaincalendar.Date{}, domaincalendar.Date{}, draftInvalidDates
	}
	start, startErr := toDomainDate(first)
	endExclusive, endErr := toDomainDate(last.AddDays(1))
	if startErr != nil || endErr != nil {
		return domaincalendar.Date{}, domaincalendar.Date{}, draftInvalidTime
	}
	return start, endExclusive, draftOK
}

// buildUpdate turns the form into an update of the loaded event. A time the
// person left as it was keeps its exact original instant.
func (c *composer) buildUpdate(zone *time.Location) (domaincalendar.EventUpdate, draftError) {
	subject := strings.TrimSpace(c.subject)
	if subject == "" {
		return domaincalendar.EventUpdate{}, draftMissingSubject
	}
	if c.attendees.hasUnaddedText() {
		return domaincalendar.EventUpdate{}, draftAttendeeNotAdded
	}
	var draft domaincalendar.EventUpdateDraft
	var err error
	if c.allDay {
		start, endExclusive, draftErr := c.allDayDates()
		if draftErr != draftOK {
			return domaincalendar.EventUpdate{}, draftErr
		}
		draft, err = domaincalendar.NewAllDayEventUpdateDraft(subject, start, endExclusive)
	} else {
		start, end, okTimes := c.selectedTimedRange(zone)
		if !okTimes {
			return domaincalendar.EventUpdate{}, draftAmbiguousLocalTime
		}
		draft, err = domaincalendar.NewTimedEventUpdateDraft(subject, start, end)
	}
	if err != nil {
		return domaincalendar.EventUpdate{}, draftInvalidTime
	}
	reminder, draftErr := c.reminderSetting()
	if draftErr != draftOK {
		return domaincalendar.EventUpdate{}, draftErr
	}
	meeting, draftErr := c.onlineMeetingSetting()
	if draftErr != draftOK {
		return domaincalendar.EventUpdate{}, draftErr
	}
	draft = draft.WithReminder(reminder).WithOnlineMeeting(meeting)
	if attendees, changed := c.attendees.attendeesFor(); changed {
		if draft, err = draft.WithAttendees(attendees); err != nil {
			return domaincalendar.EventUpdate{}, draftAttendeesInvalid
		}
	}
	update, err := domaincalendar.NewEventUpdate(c.versioned, draft)
	if errors.Is(err, domaincalendar.ErrNoEventChanges) {
		return domaincalendar.EventUpdate{}, draftNoChanges
	}
	if err != nil {
		return domaincalendar.EventUpdate{}, draftInvalidTime
	}
	return update, draftOK
}

// selectedTimedRange resolves the form's wall times. A time the person left
// as it was on a timed event keeps its exact original instant.
func (c *composer) selectedTimedRange(zone *time.Location) (start, end time.Time, ok bool) {
	sourceStart, sourceEnd, sourceTimed := c.versioned.Occurrence().Time().Timed()
	if !sourceTimed {
		start, okStart := resolveLocal(c.start, zone)
		end, okEnd := resolveLocal(c.end, zone)
		return start, end, okStart && okEnd
	}
	start, okStart := selectedInstant(c.start, sourceStart, zone)
	end, okEnd := selectedInstant(c.end, sourceEnd, zone)
	return start, end, okStart && okEnd
}

// selectedInstant returns original when the wall-clock minute shown for it is
// unchanged, and the newly resolved instant otherwise.
func selectedInstant(selected, original time.Time, zone *time.Location) (time.Time, bool) {
	if sameWallMinute(selected, original.In(zone)) {
		return original.UTC(), true
	}
	return resolveLocal(selected, zone)
}

func sameWallMinute(a, b time.Time) bool {
	return components.DateOf(a) == components.DateOf(b) && a.Hour() == b.Hour() && a.Minute() == b.Minute()
}

// resolveLocal returns the one UTC instant whose wall clock in zone is the
// minute wall shows. A minute a clock change skips or repeats has no single
// instant and is refused instead of guessed.
func resolveLocal(wall time.Time, zone *time.Location) (time.Time, bool) {
	asUTC := time.Date(wall.Year(), wall.Month(), wall.Day(), wall.Hour(), wall.Minute(), 0, 0, time.UTC)
	var found []time.Time
	for _, probe := range []time.Time{asUTC.Add(-36 * time.Hour), asUTC.Add(36 * time.Hour)} {
		_, offset := probe.In(zone).Zone()
		candidate := asUTC.Add(-time.Duration(offset) * time.Second)
		if sameWallMinute(candidate.In(zone), asUTC) && !containsInstant(found, candidate) {
			found = append(found, candidate)
		}
	}
	if len(found) != 1 {
		return time.Time{}, false
	}
	return found[0], true
}

func containsInstant(instants []time.Time, t time.Time) bool {
	for _, instant := range instants {
		if instant.Equal(t) {
			return true
		}
	}
	return false
}

// localDateTime is the wall-clock minute of t as the domain records it.
func localDateTime(t time.Time) (domaincalendar.LocalDateTime, bool) {
	date, err := toDomainDate(components.DateOf(t))
	if err != nil {
		return domaincalendar.LocalDateTime{}, false
	}
	local, err := domaincalendar.NewLocalDateTime(date, t.Hour(), t.Minute(), 0)
	return local, err == nil
}
