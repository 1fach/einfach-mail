package calendar

import (
	"slices"
	"strings"

	domaincalendar "einfach-mail/internal/domain/calendar"
	domainmail "einfach-mail/internal/domain/mail"
	domainshared "einfach-mail/internal/domain/shared"
)

// attendeeKinds are the types a person picks for an attendee they add, in
// the order of the picker. A room or equipment attendee is kept as loaded and
// never added here.
var attendeeKinds = []domaincalendar.AttendeeType{domaincalendar.AttendeeRequired, domaincalendar.AttendeeOptional}

// attendeeLabels are the picker's segments, in attendeeKinds order.
var attendeeLabels = []string{"Required", "Optional"}

// maxListedAttendees bounds the rows the dialog lists, so a very large meeting
// does not make every frame build hundreds of rows.
const maxListedAttendees = 25

// attendeeError is why an address the person typed was not added.
type attendeeError int

const (
	attendeeOK attendeeError = iota
	attendeeEmpty
	attendeeInvalid
	attendeeDuplicate
	attendeeSelf
	attendeeTooMany
)

// attendeeForm is the dialog's attendee list. list is what a save sends and
// loaded is what the event had when it was opened, so a list the person left
// alone sends nothing.
type attendeeForm struct {
	list   []domaincalendar.Attendee
	loaded []domaincalendar.Attendee
	// input is the address being typed and kind the picker's selection, an
	// index into attendeeKinds.
	input string
	kind  int
	err   attendeeError
}

// load shows the attendees an event has.
func (f *attendeeForm) load(attendees []domaincalendar.Attendee) {
	f.list, f.loaded = slices.Clone(attendees), slices.Clone(attendees)
}

// add adds the typed address as an attendee unless it is not an address, is
// already invited, is the account's own, or would exceed the limit. It
// reports whether the attendee was added.
func (f *attendeeForm) add(own []domainmail.Recipient) bool {
	address, err := domainmail.ParseRecipient(f.input)
	switch {
	case strings.TrimSpace(f.input) == "":
		f.err = attendeeEmpty
	case err != nil:
		f.err = attendeeInvalid
	case f.has(address):
		f.err = attendeeDuplicate
	case isOwnAddress(address, own):
		f.err = attendeeSelf
	case len(f.list) >= domaincalendar.MaxEventAttendees:
		f.err = attendeeTooMany
	default:
		attendee, newErr := domaincalendar.NewDraftAttendee(address, domainshared.None[string](), attendeeKinds[f.kind])
		if newErr != nil {
			f.err = attendeeInvalid
			return false
		}
		f.list = append(f.list, attendee)
		f.input, f.err = "", attendeeOK
		return true
	}
	return false
}

// has reports whether address is already invited; addresses compare ignoring case.
func (f *attendeeForm) has(address domainmail.Recipient) bool {
	return slices.ContainsFunc(f.list, func(a domaincalendar.Attendee) bool {
		return strings.EqualFold(a.Address().Value(), address.Value())
	})
}

// remove drops the attendee with address. A room or equipment attendee is
// kept, as the form never added it.
func (f *attendeeForm) remove(address string) {
	f.list = slices.DeleteFunc(f.list, func(a domaincalendar.Attendee) bool {
		return a.Type() != domaincalendar.AttendeeResource && strings.EqualFold(a.Address().Value(), address)
	})
	f.err = attendeeOK
}

// changed reports whether the list differs from the one the event had.
func (f *attendeeForm) changed() bool {
	return !domaincalendar.AttendeesEqualTarget(f.loaded, f.list)
}

// hasUnaddedText reports an address that was typed but not added, which a
// save refuses instead of dropping.
func (f *attendeeForm) hasUnaddedText() bool { return strings.TrimSpace(f.input) != "" }

// emailsPeople reports whether saving mails anyone: the event has attendees,
// or the person is adding some.
func (f *attendeeForm) emailsPeople() bool { return len(f.loaded) > 0 || len(f.list) > 0 }

// isOwnAddress reports whether address is one the account sends from.
func isOwnAddress(address domainmail.Recipient, own []domainmail.Recipient) bool {
	return slices.ContainsFunc(own, func(o domainmail.Recipient) bool {
		return strings.EqualFold(o.Value(), address.Value())
	})
}

// attendeeErrorText explains why the typed address was not added.
func attendeeErrorText(err attendeeError) string {
	switch err {
	case attendeeEmpty:
		return "Enter an email address to invite."
	case attendeeInvalid:
		return "Enter a valid email address."
	case attendeeDuplicate:
		return "This person is already invited."
	case attendeeSelf:
		return "You are the organizer, so you cannot invite yourself."
	case attendeeTooMany:
		return "A meeting can have at most 500 attendees."
	default:
		return ""
	}
}

// attendeesFor returns the list a draft asks for, and whether it asks for one:
// an unchanged list asks for nothing, so the write sends no attendees.
func (f *attendeeForm) attendeesFor() ([]domaincalendar.Attendee, bool) {
	if !f.changed() {
		return nil, false
	}
	return slices.Clone(f.list), true
}
