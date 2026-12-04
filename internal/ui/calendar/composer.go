package calendar

import (
	"errors"
	"strings"
	"time"

	appcalendar "einfach-mail/internal/application/calendar"
	appshared "einfach-mail/internal/application/shared"
	domainaccount "einfach-mail/internal/domain/account"
	domaincalendar "einfach-mail/internal/domain/calendar"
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
)

// draftError is a form value the composer cannot turn into a write.
type draftError int

const (
	draftOK draftError = iota
	draftMissingSubject
	draftInvalidTime
	draftAmbiguousLocalTime
	draftOutsideSelectedWeek
	draftNoChanges
)

// defaultStartMinute and defaultEndMinute are the times a new event starts
// with on the week's Monday.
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

	// Form values, bound to the dialog's inputs. start and end are wall
	// times in the week's zone.
	subject    string
	start, end time.Time

	open          bool
	confirmDelete bool
	// confirmOnLoad asks to confirm deletion as soon as the event loads.
	confirmOnLoad bool
}

// newCreateComposer opens a draft, or the account's saved creation, which is
// only checked or cleared and never sent again.
func newCreateComposer(
	week CalendarWeek,
	pending domaincalendar.PendingEventCreation,
	hasPending bool,
	title string,
) *composer {
	day := week.Start()
	c := &composer{
		phase: phaseDraft,
		title: title,
		open:  true,
		start: localMidnight(day, week.Zone()).Add(defaultStartMinute * time.Minute),
		end:   localMidnight(day, week.Zone()).Add(defaultEndMinute * time.Minute),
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
	return &composer{edit: true, phase: phaseLoading, title: title, open: true}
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
		return c.editReady() && caps.Supports(domainaccount.CalendarActionUpdateEvent)
	}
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
	return c.edit && c.editReady() && caps.Supports(domainaccount.CalendarActionDeleteEvent)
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
		return "Event created and saved to the calendar."
	case phaseRejected:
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
		return "Event changes were saved to the calendar."
	case phaseUpdatedNotCached:
		return "The calendar server confirmed the changes, but they could not be saved locally. Sync every calendar week already synced for this account before editing another event."
	case phaseUpdateUnknown:
		return "The calendar server may have applied these changes. Sync every calendar week already synced for this account before editing another event."
	case phaseDeleting:
		return "Deleting the appointment…"
	case phaseDeleted:
		return "Appointment deleted from the calendar."
	case phaseDeletedNotCached:
		return "The calendar server confirmed the deletion, but the local calendar could not be updated. Sync every calendar week already synced for this account before making another calendar change."
	case phaseDeleteUnknown:
		return "The calendar server may have deleted this appointment. Sync every calendar week already synced for this account before making another calendar change."
	case phaseDeleteFailed:
		return deletionErrorText(c.err)
	default:
		return ""
	}
}

func (c *composer) statusTone() theme.Tone {
	switch c.phase {
	case phaseCreated, phaseUpdated, phaseDeleted:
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

// loadEvent fills the form from a loaded versioned event.
func (c *composer) loadEvent(versioned domaincalendar.VersionedEvent, zone *time.Location) {
	start, end, timed := versioned.Occurrence().Time().Timed()
	if !timed {
		c.setFailure(phaseLoadFailed, appcalendar.ErrInvalidVersionedEvent)
		return
	}
	c.versioned = versioned
	c.subject, _ = versioned.Occurrence().Subject().Get()
	c.start, c.end = start.In(zone), end.In(zone)
	c.phase, c.err = phaseEditing, nil
	c.confirmDelete = c.confirmOnLoad
}

// buildCreation turns the form into a creation in week.
func (c *composer) buildCreation(week CalendarWeek) (domaincalendar.EventCreation, draftError) {
	subject := strings.TrimSpace(c.subject)
	if subject == "" {
		return domaincalendar.EventCreation{}, draftMissingSubject
	}
	localStart, startOK := localDateTime(c.start)
	localEnd, endOK := localDateTime(c.end)
	if !startOK || !endOK {
		return domaincalendar.EventCreation{}, draftInvalidTime
	}
	start, okStart := resolveLocal(c.start, week.Zone())
	end, okEnd := resolveLocal(c.end, week.Zone())
	if !okStart || !okEnd {
		return domaincalendar.EventCreation{}, draftAmbiguousLocalTime
	}
	if !week.Contains(components.DateOf(c.start)) || !week.Contains(components.DateOf(c.end)) {
		return domaincalendar.EventCreation{}, draftOutsideSelectedWeek
	}
	zoneID, err := domaincalendar.NewTimeZoneID(week.ZoneLabel())
	if err != nil {
		return domaincalendar.EventCreation{}, draftInvalidTime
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
		return domaincalendar.EventCreation{}, draftInvalidTime
	}
	creation, err := domaincalendar.NewEventCreation(week.View(), draft)
	if err != nil {
		return domaincalendar.EventCreation{}, draftInvalidTime
	}
	return creation, draftOK
}

// buildUpdate turns the form into an update of the loaded event. A time the
// person left as it was keeps its exact original instant.
func (c *composer) buildUpdate(zone *time.Location) (domaincalendar.EventUpdate, draftError) {
	subject := strings.TrimSpace(c.subject)
	if subject == "" {
		return domaincalendar.EventUpdate{}, draftMissingSubject
	}
	sourceStart, sourceEnd, timed := c.versioned.Occurrence().Time().Timed()
	if !timed {
		return domaincalendar.EventUpdate{}, draftInvalidTime
	}
	start, okStart := selectedInstant(c.start, sourceStart, zone)
	end, okEnd := selectedInstant(c.end, sourceEnd, zone)
	if !okStart || !okEnd {
		return domaincalendar.EventUpdate{}, draftAmbiguousLocalTime
	}
	draft, err := domaincalendar.NewTimedEventUpdateDraft(subject, start, end)
	if err != nil {
		return domaincalendar.EventUpdate{}, draftInvalidTime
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
