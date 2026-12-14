package calendar

import "errors"

// Provider errors specific to calendar. Calendar providers also return the
// shared categories in the application shared package.
var (
	// ErrCalendarNotFound reports a calendar that the provider or cache does not have.
	ErrCalendarNotFound = errors.New("calendar not found")
	// ErrEventCreationRejected reports that the provider proved it did not create the event.
	ErrEventCreationRejected = errors.New("the calendar event request was rejected")
	// ErrEventUpdateRejected reports that the provider rejected the update.
	ErrEventUpdateRejected = errors.New("the calendar event update was rejected")
	// ErrOnlineMeetingRejected reports that the server refused a request that
	// asked for an online meeting. It accompanies ErrEventCreationRejected or
	// ErrEventUpdateRejected, so the user can retry without the online meeting.
	ErrOnlineMeetingRejected = errors.New("the calendar server refused to create an online meeting")
	// ErrCreationOutcomeUnknown reports an event that may exist without confirmation.
	ErrCreationOutcomeUnknown = errors.New("the calendar event creation outcome is unknown")
	// ErrEventNotEditable reports an event outside the supported write rules.
	ErrEventNotEditable = errors.New("this calendar event cannot be changed by Einfach Mail")
	// ErrEventChanged reports an event that changed while the editor was open.
	ErrEventChanged = errors.New("this calendar event changed; refresh it before changing it again")
	// ErrUpdateOutcomeUnknown reports an update that may have applied without confirmation.
	ErrUpdateOutcomeUnknown = errors.New("the calendar update outcome is unknown")
	// ErrEventDeletionRejected reports that the provider rejected the deletion.
	ErrEventDeletionRejected = errors.New("the calendar event deletion was rejected")
	// ErrDeleteOutcomeUnknown reports a deletion that may have applied without confirmation.
	ErrDeleteOutcomeUnknown = errors.New("the calendar deletion outcome is unknown")
	// ErrEventNotRespondable reports an event that is not an invitation the user can answer.
	ErrEventNotRespondable = errors.New("this calendar event is not an invitation that can be answered")
	// ErrEventResponseRejected reports that the provider proved it did not record the response.
	ErrEventResponseRejected = errors.New("the meeting response was rejected")
	// ErrResponseOutcomeUnknown reports a response that may have been recorded without confirmation.
	ErrResponseOutcomeUnknown = errors.New("the meeting response outcome is unknown")
)

// ErrSeriesMasterMissing is the cache error for a delta round that ends with a
// recurring-series occurrence whose series master was never delivered. The
// round stays incomplete rather than showing the occurrence with invented fields.
var ErrSeriesMasterMissing = errors.New("a recurring calendar series occurrence arrived without its series")

// ErrCreationAlreadyPending is the cache error for an account that already
// stores a rejected or different unresolved event creation.
var ErrCreationAlreadyPending = errors.New("another calendar event creation is already pending")

// Workflow errors returned by CalendarWorkflow.
var (
	// ErrInvalidConfirmation reports a created event that does not match the request.
	ErrInvalidConfirmation = errors.New("the calendar service returned an unexpected created event")
	// ErrPendingCreationNotFound reports a recovery request for a creation that is no longer unresolved.
	ErrPendingCreationNotFound = errors.New("the unresolved calendar event creation is no longer available")
	// ErrInvalidUpdateConfirmation reports an updated event that does not match the request.
	ErrInvalidUpdateConfirmation = errors.New("the calendar service returned an unexpected updated event")
	// ErrInvalidVersionedEvent reports a versioned event other than the requested one.
	ErrInvalidVersionedEvent = errors.New("the calendar service returned a different event than requested")
	// ErrCalendarWriteSyncRequired reports event writes blocked until the calendar syncs.
	ErrCalendarWriteSyncRequired = errors.New("sync the calendar before changing calendar events")
)
