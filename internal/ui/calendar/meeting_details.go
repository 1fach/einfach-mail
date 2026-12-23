package calendar

import (
	"strconv"

	s "github.com/egoist/mygo/style"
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
func (v *View) buildMeetingDetails(event domaincalendar.Occurrence) {
	p := theme.Of()
	if event.IsCancelled() {
		ui.Text("Cancelled by the organizer").Key("event-cancelled").Style(s.FontWeight(s.Bold), s.TextColor(p.Danger.Base))
	}
	if organizer, ok := event.Organizer().Get(); ok && event.IsMeetingInvitation() {
		ui.Text("Organizer: " + participantLabel(organizer)).Key("event-organizer")
	} else if event.IsOrganizer() == domainshared.Some(true) && event.HasAttendees() {
		ui.Text("You are the organizer").Key("event-organizer")
	}
	if response, ok := event.MyResponse().Get(); ok && event.IsMeetingInvitation() {
		ui.Text("Your response: " + responseLabel(response)).Key("event-my-response")
	}
	attendees := event.Attendees()
	if len(attendees) == 0 {
		return
	}
	ui.Box().Key("event-attendees-rule").Style(s.Width(s.Fill), s.Height(1), s.NoShrink(true), s.Background(p.Divider))
	ui.Text("Attendees (" + strconv.Itoa(len(attendees)) + ")").Key("event-attendees-title").Style(s.FontWeight(s.Bold))
	for i, attendee := range attendees[:min(len(attendees), maxDetailAttendees)] {
		ui.Text(attendeeLine(attendee)).Key("event-attendee-" + strconv.Itoa(i)).Style(s.FontSize(theme.Caption))
	}
	if hidden := len(attendees) - maxDetailAttendees; hidden > 0 {
		ui.Textf("+%d more", hidden).Key("event-attendees-more").
			Style(s.FontSize(theme.Caption), s.TextColor(p.TextMuted))
	}
}

// buildResponseActions builds the answer buttons of an invitation, or says
// why there are none. An invitation cannot be edited or deleted here.
func (v *View) buildResponseActions(cancelled bool, current func() (displayEvent, bool)) {
	switch {
	case cancelled:
		return
	case !v.supports(domainaccount.CalendarActionWriteMeetingInvites):
		buildFieldNote("event-invitation-unsupported", invitationUnsupportedNote)
		return
	}
	disabled := func() bool {
		shown, ok := current()
		return !ok || !v.canRespond(shown.event)
	}
	for i, action := range responseActions {
		ui.Button(responseLabels[i]).Key("event-respond-" + strconv.Itoa(i)).Disabled(disabled).
			OnClick(func() {
				if shown, ok := v.selectedEvent(v.periodAgenda()); ok {
					v.OpenResponder(shown.event, action)
				}
			})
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
