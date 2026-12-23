package calendar

import (
	"fmt"
	"strconv"

	"github.com/egoist/mygo/ui"

	domainaccount "einfach-mail/internal/domain/account"
	domaincalendar "einfach-mail/internal/domain/calendar"
	domainshared "einfach-mail/internal/domain/shared"
	"einfach-mail/internal/ui/theme"
)

// maxDetailAttendees is how many attendees the details pane lists before it
// counts the rest, so a large meeting stays one screen of text.
const maxDetailAttendees = 8

// buildMeetingDetails shows the meeting facts of the selected event: whether
// it was cancelled, who organizes it, the user's response and the attendees.
// Every value is plain text.
func (v *View) buildMeetingDetails(c *ui.Context, event domaincalendar.Occurrence) {
	p := theme.Of(c)
	if event.IsCancelled() {
		ui.Text(c.Key("event-cancelled"), "Cancelled by the organizer").Bold().TextColor(p.Danger.Base)
	}
	if organizer, ok := event.Organizer().Get(); ok && event.IsMeetingInvitation() {
		ui.Text(c.Key("event-organizer"), "Organizer: "+participantLabel(organizer))
	} else if event.IsOrganizer() == domainshared.Some(true) && event.HasAttendees() {
		ui.Text(c.Key("event-organizer"), "You are the organizer")
	}
	if response, ok := event.MyResponse().Get(); ok && event.IsMeetingInvitation() {
		ui.Text(c.Key("event-my-response"), "Your response: "+responseLabel(response))
	}
	attendees := event.Attendees()
	if len(attendees) == 0 {
		return
	}
	ui.Box(c.Key("event-attendees-rule")).FillWidth().Height(1).Shrink(0).Background(p.Divider)
	ui.Text(c.Key("event-attendees-title"), "Attendees ("+strconv.Itoa(len(attendees))+")").Bold()
	for i, attendee := range attendees[:min(len(attendees), maxDetailAttendees)] {
		ui.Text(c.Key("event-attendee-"+strconv.Itoa(i)), attendeeLine(attendee)).FontSize(theme.Caption(c))
	}
	if hidden := len(attendees) - maxDetailAttendees; hidden > 0 {
		ui.Text(c.Key("event-attendees-more"), fmt.Sprintf("+%d more", hidden)).
			FontSize(theme.Caption(c)).TextColor(p.TextMuted)
	}
}

// buildResponseActions builds the answer buttons of an invitation, or says
// why there are none. An invitation cannot be edited or deleted here.
func (v *View) buildResponseActions(c *ui.Context, event domaincalendar.Occurrence) {
	switch {
	case event.IsCancelled():
		return
	case !v.supports(domainaccount.CalendarActionWriteMeetingInvites):
		buildFieldNote(c, "event-invitation-unsupported", invitationUnsupportedNote)
		return
	}
	enabled := v.canRespond(event)
	for i, action := range responseActions {
		ui.Button(c.Key("event-respond-"+strconv.Itoa(i)), responseLabels[i]).Disabled(!enabled).
			OnClick(func() { v.OpenResponder(event, action) })
	}
}

// participantLabel names a participant for the person reading the pane: the
// display name with the address, or the address alone.
func participantLabel(participant domaincalendar.Participant) string {
	address := participant.Address().Value()
	if name, ok := participant.Name().Get(); ok && name != "" && name != address {
		return name + " (" + address + ")"
	}
	return address
}

// attendeeLine is one attendee's row: who, in what role, and their answer.
func attendeeLine(attendee domaincalendar.Attendee) string {
	line := attendee.Address().Value()
	if name, ok := attendee.Name().Get(); ok && name != "" && name != line {
		line = name + " (" + line + ")"
	}
	line += " · " + attendeeTypeLabel(attendee.Type())
	if status, ok := attendee.Status().Get(); ok && status != domaincalendar.ResponseNone {
		line += " · " + responseLabel(status)
	}
	return line
}

func attendeeTypeLabel(kind domaincalendar.AttendeeType) string {
	switch kind {
	case domaincalendar.AttendeeOptional:
		return "Optional"
	case domaincalendar.AttendeeResource:
		return "Room or equipment"
	default:
		return "Required"
	}
}

func responseLabel(status domaincalendar.ResponseStatus) string {
	switch status {
	case domaincalendar.ResponseOrganizer:
		return "Organizer"
	case domaincalendar.ResponseTentativelyAccepted:
		return "Tentative"
	case domaincalendar.ResponseAccepted:
		return "Accepted"
	case domaincalendar.ResponseDeclined:
		return "Declined"
	case domaincalendar.ResponseNotResponded:
		return "Not answered"
	default:
		return "No response"
	}
}
