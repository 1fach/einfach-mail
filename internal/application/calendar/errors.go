package calendar

import "errors"

// Calendar providers also return the categories of the application shared
// package.
var (
	ErrCalendarNotFound = errors.New("calendar not found")
	// ErrEventCreationRejected reports that the provider proved it did not create
	// the event.
	ErrEventCreationRejected = errors.New("the calendar event request was rejected")
	ErrEventUpdateRejected   = errors.New("the calendar event update was rejected")
	// ErrOnlineMeetingRejected accompanies ErrEventCreationRejected or
	// ErrEventUpdateRejected when the server refused a requested online meeting, so
	// the user can retry without it.
	ErrOnlineMeetingRejected  = errors.New("the calendar server refused to create an online meeting")
	ErrCreationOutcomeUnknown = errors.New("the calendar event creation outcome is unknown")
	ErrEventNotEditable       = errors.New("this calendar event cannot be changed by Einfach Mail")
	ErrEventChanged           = errors.New("this calendar event changed; refresh it before changing it again")
	ErrUpdateOutcomeUnknown   = errors.New("the calendar update outcome is unknown")
	ErrEventDeletionRejected  = errors.New("the calendar event deletion was rejected")
	ErrDeleteOutcomeUnknown   = errors.New("the calendar deletion outcome is unknown")
	ErrEventNotRespondable    = errors.New("this calendar event is not an invitation that can be answered")
	// ErrEventResponseRejected reports that the provider proved it did not record
	// the response.
	ErrEventResponseRejected  = errors.New("the meeting response was rejected")
	ErrResponseOutcomeUnknown = errors.New("the meeting response outcome is unknown")
)

// ErrSeriesMasterMissing is the cache error for a delta round that ends with a
// series occurrence whose series master never arrived. The round stays
// incomplete rather than showing the occurrence with invented fields.
var ErrSeriesMasterMissing = errors.New("a recurring calendar series occurrence arrived without its series")

// ErrCreationAlreadyPending is the cache error for an account that already
// stores a rejected or different unresolved event creation.
var ErrCreationAlreadyPending = errors.New("another calendar event creation is already pending")

var (
	ErrInvalidConfirmation       = errors.New("the calendar service returned an unexpected created event")
	ErrPendingCreationNotFound   = errors.New("the unresolved calendar event creation is no longer available")
	ErrInvalidUpdateConfirmation = errors.New("the calendar service returned an unexpected updated event")
	ErrInvalidVersionedEvent     = errors.New("the calendar service returned a different event than requested")
	ErrCalendarWriteSyncRequired = errors.New("sync the calendar before changing calendar events")
)
