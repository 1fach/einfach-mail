package calendar

import (
	"errors"
	"fmt"
	"strconv"

	appcalendar "einfach-mail/internal/application/calendar"
	appshared "einfach-mail/internal/application/shared"
	domaincalendar "einfach-mail/internal/domain/calendar"
	"einfach-mail/internal/ui/components"
	"einfach-mail/internal/ui/theme"
)

const (
	utcFallbackMessage = "The system time zone is unavailable. Timed events are shown in UTC."
	untitledEvent      = "(No title)"
	newEventLabel      = "New event…"
	permissionReview   = "Review Calendars.ReadWrite…"
	permissionNote     = "Calendars.ReadWrite lets Einfach Mail create, read, update, and delete calendar " +
		"events. Reviewing it does not repeat the failed event action. Your organization's consent " +
		"policy may restrict it."
	permissionUnavailableNote = "Check that this account is allowed to change events on this calendar."
)

// creationAction is the label and title of the creation entry point, which
// resumes a saved creation before it allows a new one.
func creationAction(pending domaincalendar.PendingEventCreation, hasPending bool) (button, title string) {
	switch {
	case !hasPending:
		return newEventLabel, "New calendar event"
	case pending.IsRejected():
		return "Clear rejected draft…", "Clear rejected event draft"
	default:
		return "Check event status…", "Check event status"
	}
}

// writeReadinessMessage explains why event writes are blocked in the shown
// period, or "" when they are allowed.
func writeReadinessMessage(readiness appshared.CalendarWriteReadiness, kind PeriodKind) string {
	switch readiness {
	case appshared.CalendarWriteReady:
		return ""
	case appshared.CalendarAccountSyncRequired:
		return "Sync every calendar view already synced for this account before writing calendar changes."
	default:
		return "Sync this calendar " + kind.noun() + " before creating, editing, or deleting appointments."
	}
}

// rebuildLabel names the command that downloads the shown period again.
func rebuildLabel(kind PeriodKind) string { return "Rebuild this " + kind.noun() }

// stepLabel names the command that moves one period back ("Previous") or
// forward ("Next"). A month view says so, to stay apart from the mini month's
// own "Previous month" and "Next month".
func stepLabel(direction string, kind PeriodKind) string {
	if kind == PeriodMonth {
		return direction + " month view"
	}
	return direction + " " + kind.noun()
}

// shownLabel says, after a day of the mini month, how it relates to the shown
// period.
func shownLabel(kind PeriodKind) string {
	if kind == PeriodDay {
		return ", the shown day"
	}
	return ", in the shown " + kind.noun()
}

// periodTitle names the period: a day by its date, a month by its name, and a
// week by its month or the two months it spans.
func periodTitle(p CalendarPeriod) string {
	start, last := p.Start(), p.Last()
	s, e := noonUTC(start), noonUTC(last)
	switch {
	case p.Kind() == PeriodDay:
		return fullDateLabel(start)
	case start.Month == last.Month && start.Year == last.Year:
		return s.Format("January 2006")
	case start.Year == last.Year:
		return s.Format("Jan") + " – " + e.Format("Jan 2006")
	default:
		return s.Format("Jan 2006") + " – " + e.Format("Jan 2006")
	}
}

// periodRangeLabel names the period's dates, such as "Jan 7 – 13, 2030".
func periodRangeLabel(p CalendarPeriod) string {
	start, last := p.Start(), p.Last()
	s, e := noonUTC(start), noonUTC(last)
	switch {
	case start == last:
		return s.Format("Jan 2, 2006")
	case start.Month == last.Month:
		return fmt.Sprintf("%s – %d, %d", s.Format("Jan 2"), last.Day, last.Year)
	default:
		return s.Format("Jan 2") + " – " + e.Format("Jan 2, 2006")
	}
}

func monthTitle(monthStart components.Date) string { return noonUTC(monthStart).Format("January 2006") }

func weekdayAbbreviation(date components.Date) string { return noonUTC(date).Format("Mon") }

func dateLabel(date components.Date) string { return noonUTC(date).Format("Monday, January 2") }

// moreLabel names the control that opens the events of a day that the view
// does not draw, such as "2 more events on Wednesday, January 9". It says when
// the selected event is among them, since nothing in the view shows it.
func moreLabel(hidden int, what string, date components.Date, holdsSelected bool) string {
	label := strconv.Itoa(hidden) + " more " + what + " on " + dateLabel(date)
	if holdsSelected {
		label += ", including the selected event"
	}
	return label
}

// monthDayLabel names a day cell of the month grid with how many events it
// holds, and says when the grid pads it in from a neighboring month.
func monthDayLabel(date components.Date, isToday bool, events int, inMonth bool) string {
	label := dateLabel(date)
	if isToday {
		label += ", today"
	}
	switch {
	case !inMonth:
		label += ", outside the shown month"
	case events == 1:
		label += ", 1 event"
	case events > 1:
		label += ", " + strconv.Itoa(events) + " events"
	}
	return label
}

func fullDateLabel(date components.Date) string {
	return noonUTC(date).Format("Monday, January 2, 2006")
}

// dayHeaderLabel names a day column. Today is named so it does not rely on
// its highlight.
func dayHeaderLabel(date components.Date, isToday bool) string {
	if isToday {
		return dateLabel(date) + ", today"
	}
	return dateLabel(date)
}

// eventSubject returns the event's title, or a placeholder for none.
func eventSubject(event domaincalendar.Occurrence) string {
	if subject, ok := event.Subject().Get(); ok && subject != "" {
		return subject
	}
	return untitledEvent
}

// eventAccessibleLabel is the spoken name of an event on one day.
func eventAccessibleLabel(event displayEvent) string {
	label := dateLabel(event.key.date) + ", " + event.spokenTimeLabel + ", " + eventSubject(event.event)
	if location, ok := event.event.Location().Get(); ok && location != "" {
		label += ", " + location
	}
	if event.calendarName != "" {
		label += ", " + event.calendarName
	}
	return label
}

// calendarErrorMessage explains a failed load or sync. Cached events stay
// visible, which the message says.
func calendarErrorMessage(err error, hasCachedEvents, canReviewPermission bool, kind PeriodKind) string {
	message := calendarErrorText(err, canReviewPermission, kind)
	if hasCachedEvents {
		return "Showing saved events. " + message
	}
	return message
}

func calendarErrorText(err error, canReviewPermission bool, kind PeriodKind) string {
	switch {
	case errors.Is(err, appshared.ErrAccessDenied):
		if !canReviewPermission {
			return "The calendar server denied calendar access. Check that this account is allowed to read this calendar."
		}
		return "The calendar server denied calendar access. Review the requested calendar permission or your organization's consent policy."
	case errors.Is(err, appshared.ErrSignInRequired):
		return "Your account sign-in needs attention. Open Accounts in Settings and connect again."
	case errors.Is(err, appshared.ErrRateLimited):
		return "The calendar server is limiting calendar requests. Wait a moment and sync again."
	case errors.Is(err, appshared.ErrResourceLimitExceeded),
		errors.Is(err, appshared.ErrPageLimitExceeded),
		errors.Is(err, appshared.ErrResponseLimitExceeded):
		return "Calendar sync paused after reaching its request limit. Sync again to continue."
	case errors.Is(err, appshared.ErrDeltaCursorRejected):
		return "The calendar server rejected this " + kind.noun() + "'s saved sync position. Rebuild the " +
			kind.noun() + " to download it again."
	case errors.Is(err, appshared.ErrRepeatedCursor):
		return "Calendar sync stopped because the calendar server repeated a page. Sync again to retry."
	case errors.Is(err, appshared.ErrOperationInProgress):
		return "Another mail or calendar operation is active. Wait for it to finish, then sync again."
	case errors.Is(err, appshared.ErrAccountMismatch):
		return "This calendar view belongs to another account. Open the matching account and try again."
	case errors.Is(err, appshared.ErrServiceUnavailable):
		return "The calendar service is unavailable. Check your connection and sync again."
	case errors.Is(err, appcalendar.ErrSeriesMasterMissing):
		return "The calendar server sent part of a recurring series without the series itself. Sync again later."
	default:
		return "The calendar could not be updated. Try syncing again."
	}
}

// commonWriteErrorText maps the provider errors that every write explains
// the same way; retry is the sentence that tells what to do after waiting.
func commonWriteErrorText(err error, retry string) (string, bool) {
	switch {
	case errors.Is(err, appshared.ErrSignInRequired):
		return "Your account sign-in needs attention. Open Accounts in Settings and connect again.", true
	case errors.Is(err, appshared.ErrRateLimited):
		return "The calendar server is limiting calendar requests. Wait a moment, then " + retry + ".", true
	case errors.Is(err, appshared.ErrServiceUnavailable):
		return "The calendar service is unavailable. Check your connection, then " + retry + ".", true
	}
	return "", false
}

func creationErrorText(err error) string {
	if text, ok := commonWriteErrorText(err, "retry this event"); ok {
		return text
	}
	switch {
	case errors.Is(err, appshared.ErrAccessDenied):
		return "The calendar server denied access to create this calendar event."
	case errors.Is(err, appshared.ErrOperationInProgress):
		return "The calendar is syncing. Retry this event when sync finishes."
	case errors.Is(err, appcalendar.ErrCalendarWriteSyncRequired):
		return "Sync this calendar before creating the event. The draft has not been sent."
	case errors.Is(err, appshared.ErrAccountMismatch):
		return "This draft belongs to another account. Return to the matching account before creating it."
	case errors.Is(err, appshared.ErrUnsupportedOperation):
		return "This account cannot create calendar events. The draft has not been sent."
	case errors.Is(err, appcalendar.ErrInvalidConfirmation):
		return "The calendar server returned an event that did not match this draft. Retry the saved operation to check the same event."
	case errors.Is(err, appshared.ErrCacheInUse):
		return "The calendar cache is in use by another operation. This event was not sent to the calendar server. Wait for it to finish, then retry."
	case errors.Is(err, appshared.ErrCacheUnavailable), errors.Is(err, appshared.ErrCacheMissingEncryptionKey):
		return "The encrypted calendar cache is unavailable. This event was not sent to the calendar server. Restore cache access, then retry."
	case errors.Is(err, appshared.ErrCacheAccountMismatch):
		return "This calendar cache belongs to another account. Return to the matching account before retrying."
	case errors.Is(err, appshared.ErrCacheInvalidData):
		return "The event draft could not be saved safely. The calendar server has not received it. Check the event details and retry."
	default:
		return "The event could not be confirmed. Retry the saved operation to check the same event."
	}
}

func pendingRecoveryErrorText(err error) string {
	if text, ok := commonWriteErrorText(err, "check this event's status again"); ok {
		return text
	}
	switch {
	case errors.Is(err, appshared.ErrAccessDenied):
		return "The calendar server denied access to check this event's status."
	case errors.Is(err, appshared.ErrOperationInProgress):
		return "The calendar is syncing. Check this event's status when sync finishes."
	case errors.Is(err, appcalendar.ErrCalendarWriteSyncRequired):
		return "Sync the calendar before checking this event's status again."
	case errors.Is(err, appcalendar.ErrPendingCreationNotFound):
		return "The saved event is no longer marked for recovery. Refresh the calendar before taking another action."
	case isCacheError(err):
		return "The saved event status could not be checked. The draft remains saved; check again when the calendar cache is available."
	case errors.Is(err, appcalendar.ErrInvalidConfirmation):
		return "The calendar server returned an event that did not match this saved draft. The draft remains pending; check its status again."
	default:
		return "The event status could not be confirmed. The saved draft remains pending; check again later."
	}
}

func rejectedCleanupErrorText(err error) string {
	switch {
	case errors.Is(err, appshared.ErrCacheInUse), errors.Is(err, appshared.ErrOperationInProgress):
		return "The calendar cache is in use by another operation. Wait for it to finish, then clear the rejected draft."
	case errors.Is(err, appshared.ErrCacheUnavailable), errors.Is(err, appshared.ErrCacheMissingEncryptionKey):
		return "The encrypted calendar cache is unavailable. Restore cache access, then clear the rejected draft."
	case errors.Is(err, appshared.ErrCacheAccountMismatch), errors.Is(err, appshared.ErrAccountMismatch):
		return "The rejected draft belongs to another account. Return to that account before clearing it."
	default:
		return "The saved event draft could not be verified. Refresh the calendar before clearing it."
	}
}

func pendingResolutionErrorText(err error) string {
	switch {
	case errors.Is(err, appshared.ErrCacheUnavailable), errors.Is(err, appshared.ErrCacheMissingEncryptionKey):
		return "The encrypted calendar cache is unavailable."
	case errors.Is(err, appshared.ErrCacheAccountMismatch):
		return "The saved event operation belongs to another account."
	default:
		return "The saved event operation could not be loaded."
	}
}

func updateErrorText(err error) string {
	if text, ok := commonWriteErrorText(err, "try again"); ok {
		return text
	}
	switch {
	case errors.Is(err, appcalendar.ErrCalendarWriteSyncRequired):
		return "Return to the calendar and sync every calendar view already synced for this account before editing this event."
	case errors.Is(err, appcalendar.ErrEventNotEditable):
		return "The calendar server did not confirm that this event is a standalone appointment that can be edited here."
	case errors.Is(err, appcalendar.ErrEventChanged):
		return "This event changed while the editor was open. Close this dialog, sync every calendar view already synced for this account, and open Edit again."
	case errors.Is(err, appcalendar.ErrUpdateOutcomeUnknown):
		return "The calendar server may have applied these changes. Sync every calendar view already synced for this account before editing another event."
	case errors.Is(err, appcalendar.ErrOnlineMeetingRejected):
		return meetingRefusedUpdate
	case errors.Is(err, appcalendar.ErrEventUpdateRejected):
		return "The calendar server rejected these changes. The event was not changed."
	case errors.Is(err, appshared.ErrAccessDenied):
		return "The calendar server denied access to update this event."
	case errors.Is(err, appshared.ErrOperationInProgress):
		return "The calendar is syncing. Save these changes after sync finishes."
	case errors.Is(err, appcalendar.ErrInvalidVersionedEvent):
		return "The calendar service returned event details that cannot be edited safely."
	case errors.Is(err, appcalendar.ErrInvalidUpdateConfirmation):
		return "The calendar server returned an update that did not match the requested changes. Sync every calendar view already synced for this account before editing another event."
	default:
		return "The event could not be updated. Check the calendar and try again."
	}
}

func deletionErrorText(err error) string {
	if text, ok := commonWriteErrorText(err, "try again"); ok {
		return text
	}
	switch {
	case errors.Is(err, appcalendar.ErrEventDeletionRejected):
		return "The calendar server rejected the deletion. The appointment was not removed."
	case errors.Is(err, appcalendar.ErrEventChanged):
		return "This appointment changed while the editor was open. Sync every calendar view already synced for this account, then review it again."
	case errors.Is(err, appcalendar.ErrEventNotEditable), errors.Is(err, appcalendar.ErrInvalidVersionedEvent):
		return "The calendar server did not confirm that this appointment can be deleted here."
	case errors.Is(err, appcalendar.ErrCalendarWriteSyncRequired):
		return "Return to the calendar and sync every calendar view already synced for this account before deleting this appointment."
	case errors.Is(err, appshared.ErrAccessDenied):
		return "The calendar server denied access to delete this appointment."
	case errors.Is(err, appshared.ErrOperationInProgress):
		return "The calendar is syncing. Try deleting this appointment when sync finishes."
	default:
		return "The appointment could not be deleted. Check the calendar and try again."
	}
}

const (
	reminderDefaultLabel = "Calendar default"
	reminderNoneLabel    = "No reminder"
)

// reminderLeadLabel names a reminder lead time, such as "15 minutes before".
func reminderLeadLabel(minutes int) string {
	switch {
	case minutes == 0:
		return "At the start"
	case minutes%10080 == 0:
		return pluralBefore(minutes/10080, "week")
	case minutes%1440 == 0:
		return pluralBefore(minutes/1440, "day")
	case minutes%60 == 0:
		return pluralBefore(minutes/60, "hour")
	default:
		return pluralBefore(minutes, "minute")
	}
}

func pluralBefore(count int, unit string) string {
	if count == 1 {
		return "1 " + unit + " before"
	}
	return strconv.Itoa(count) + " " + unit + "s before"
}

// meetingProviderLabel names an online meeting provider.
func meetingProviderLabel(provider domaincalendar.OnlineMeetingProvider) string {
	switch provider {
	case domaincalendar.OnlineMeetingProviderTeamsForBusiness:
		return "Microsoft Teams"
	case domaincalendar.OnlineMeetingProviderSkypeForBusiness:
		return "Skype for Business"
	case domaincalendar.OnlineMeetingProviderSkypeForConsumer:
		return "Skype"
	default:
		return "an online meeting service"
	}
}

// onlineMeetingDetail names the online meeting of an event, with its provider
// when the server named one.
func onlineMeetingDetail(event domaincalendar.Occurrence) string {
	if provider, ok := event.OnlineMeetingProvider().Get(); ok {
		return "Online meeting: " + meetingProviderLabel(provider)
	}
	return "Online meeting"
}

const (
	remindersUnavailableNote = "Reminders cannot be set for this account."
	meetingsUnavailableNote  = "Online meetings cannot be added for this account."
	meetingCheckingNote      = "Checking whether your organization allows online meetings…"
	meetingDeniedNote        = "Your organization does not allow online meetings on this calendar."
	meetingCheckFailedNote   = "Online meeting availability could not be checked. Close this dialog and open it again to retry."
	meetingNotEnabledNote    = "Your organization did not allow an online meeting for this event, so it was saved without one."
	meetingRefusedCreation   = "The calendar server refused to add an online meeting, so the event was not created. Turn off Online meeting and submit a new event."
	meetingRefusedUpdate     = "The calendar server refused to add an online meeting. The event was not changed. Turn off Online meeting and save again."
)

func draftErrorText(err draftError) string {
	switch err {
	case draftMissingSubject:
		return "Enter an event title."
	case draftInvalidTime:
		return "The end must be later than the start."
	case draftAmbiguousLocalTime:
		return "This local time does not exist or occurs twice because of a clock change. Choose another time."
	case draftOutsideShownPeriod:
		return "Choose start and end dates inside the days currently shown in the calendar."
	case draftInvalidDates:
		return "The last day must not be before the first day."
	case draftNoChanges:
		return "Change the title, time, reminder, online meeting, or attendees before saving."
	case draftInvalidReminder:
		return "Choose a reminder from the list."
	case draftMeetingUnavailable:
		return "Online meetings are not available for this event."
	case draftRepeatNeedsDay:
		return "Choose at least one day of the week to repeat on."
	case draftRepeatStartNotOnDay:
		return "The first occurrence must fall on one of the chosen days of the week."
	case draftRepeatEndBeforeStart:
		return "The repeat must not end before the first occurrence."
	case draftRepeatInvalid:
		return "Choose a repeat the calendar can use."
	case draftAttendeeNotAdded:
		return "Add the email address you typed, or clear it, before saving."
	case draftAttendeesInvalid:
		return "These attendees cannot be invited. Remove any you did not add, then try again."
	default:
		return ""
	}
}

// isCacheError reports whether err is one of the shared cache categories.
func isCacheError(err error) bool {
	return errors.Is(err, appshared.ErrCacheUnavailable) ||
		errors.Is(err, appshared.ErrCacheInUse) ||
		errors.Is(err, appshared.ErrCacheMissingEncryptionKey) ||
		errors.Is(err, appshared.ErrCacheInvalidData) ||
		errors.Is(err, appshared.ErrCacheAccountMismatch) ||
		errors.Is(err, appcalendar.ErrCreationAlreadyPending)
}

// Copy of meeting invitations, attendees and responses. It names no provider.
const (
	invitationUnsupportedNote = "This account cannot answer meeting invitations here."
	attendeesUnavailableNote  = "Attendees cannot be invited from this account."
	meetingEventUnsupported   = "This account cannot change meetings with attendees."
	attendeeEmailNote         = "Attendees are notified by email when you save."
	sendResponseNote          = "The organizer is told your answer by email."
	silentResponseNote        = "The organizer is not told your answer. Their copy of the meeting will not change."
	declineNote               = "Declining removes this event from your calendar."
	inviteConfirmMessage      = "Everyone invited is notified by email. Emails that were sent cannot be recalled."
)

// responseValidationText explains a response the form cannot send.
func responseValidationText(err error) string {
	if errors.Is(err, domaincalendar.ErrInvalidResponseComment) {
		return "The comment must be plain text of at most 1000 characters."
	}
	return "This response cannot be sent. Check your choices and try again."
}

// outcomeText returns the message and tone of a finished or failed answer.
func (r *responder) outcomeText() (string, theme.Tone) {
	switch r.phase {
	case responseSent:
		return "Your response was accepted. The calendar is syncing to show it.", theme.ToneSuccess
	case responseUnknown:
		return "The calendar server may have applied your response. It will not be sent again. " +
			"Sync every calendar view already synced for this account, then check your response.", theme.ToneWarning
	case responseChanged:
		return "This invitation changed while the dialog was open, so nothing was sent. " +
			"Sync every calendar view already synced for this account, then answer again.", theme.ToneWarning
	case responseLoadFailed, responseRefused:
		return responseErrorText(r.err), theme.ToneError
	default:
		return "", theme.ToneInfo
	}
}

// responseErrorText explains a response that was not applied.
func responseErrorText(err error) string {
	if text, ok := commonWriteErrorText(err, "try again"); ok {
		return text
	}
	switch {
	case errors.Is(err, appcalendar.ErrEventNotRespondable):
		return "This event is cancelled or no longer an invitation you can answer."
	case errors.Is(err, appcalendar.ErrEventResponseRejected):
		return "The calendar server rejected this response. Nothing was sent."
	case errors.Is(err, appcalendar.ErrCalendarWriteSyncRequired):
		return "Sync every calendar view already synced for this account before answering this invitation."
	case errors.Is(err, appcalendar.ErrInvalidVersionedEvent):
		return "The calendar service returned invitation details that cannot be answered safely."
	case errors.Is(err, appshared.ErrAccessDenied):
		return "The calendar server denied access to answer this invitation."
	case errors.Is(err, appshared.ErrOperationInProgress):
		return "The calendar is syncing. Answer this invitation when sync finishes."
	case errors.Is(err, appshared.ErrUnsupportedOperation):
		return invitationUnsupportedNote
	default:
		return "The response could not be sent. Check the calendar and try again."
	}
}

// Notes of the dialog of a repeating event.
const (
	occurrenceScopeNote      = "Only this occurrence changes. Edit the series to change the others."
	seriesScopeNote          = "Changes apply to every occurrence of the series, and the first occurrence sets its start and end."
	seriesScheduleLockedNote = "This series repeats in a way or time zone that cannot be edited here. Its title, reminder, and online meeting can still change."
	repeatingEventLabel      = "Repeating event"
	editedOccurrenceLabel    = "Repeating event (edited occurrence)"
	repeatingUnsupportedNote = "This account cannot change repeating events."
)
