package calendar

import (
	"slices"
	"strings"

	domaincalendar "einfach-mail/internal/domain/calendar"
	domainmail "einfach-mail/internal/domain/mail"
	domainshared "einfach-mail/internal/domain/shared"
)

// attendeeKinds has no room or equipment type: those are kept as loaded and
// never added here.
var attendeeKinds = []domaincalendar.AttendeeType{domaincalendar.AttendeeRequired, domaincalendar.AttendeeOptional}

// attendeeLabels are in attendeeKinds order.
var attendeeLabels = []string{"Required", "Optional"}

// maxListedAttendees keeps a very large meeting from building hundreds of rows.
const maxListedAttendees = 25

type attendeeError int

const (
	attendeeOK attendeeError = iota
	attendeeEmpty
	attendeeInvalid
	attendeeDuplicate
	attendeeSelf
	attendeeTooMany
)

// list is what a save sends and loaded is what the event had, so a list the
// person left alone sends nothing.
type attendeeForm struct {
	list   []domaincalendar.Attendee
	loaded []domaincalendar.Attendee
	// kind is an index into attendeeKinds.
	input string
	kind  int
	err   attendeeError
}

func (f *attendeeForm) load(attendees []domaincalendar.Attendee) {
	f.list, f.loaded = slices.Clone(attendees), slices.Clone(attendees)
}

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

func (f *attendeeForm) has(address domainmail.Recipient) bool {
	return slices.ContainsFunc(f.list, func(a domaincalendar.Attendee) bool {
		return strings.EqualFold(a.Address().Value(), address.Value())
	})
}

func (f *attendeeForm) remove(address string) {
	f.list = slices.DeleteFunc(f.list, func(a domaincalendar.Attendee) bool {
		return a.Type() != domaincalendar.AttendeeResource && strings.EqualFold(a.Address().Value(), address)
	})
	f.err = attendeeOK
}

func (f *attendeeForm) changed() bool {
	return !domaincalendar.AttendeesEqualTarget(f.loaded, f.list)
}

// hasUnaddedText reports typed text that a save refuses instead of dropping.
func (f *attendeeForm) hasUnaddedText() bool { return strings.TrimSpace(f.input) != "" }

func (f *attendeeForm) emailsPeople() bool { return len(f.loaded) > 0 || len(f.list) > 0 }

func isOwnAddress(address domainmail.Recipient, own []domainmail.Recipient) bool {
	return slices.ContainsFunc(own, func(o domainmail.Recipient) bool {
		return strings.EqualFold(o.Value(), address.Value())
	})
}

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

func (f *attendeeForm) attendeesFor() ([]domaincalendar.Attendee, bool) {
	if !f.changed() {
		return nil, false
	}
	return slices.Clone(f.list), true
}
