package calendar

import (
	"strconv"
	"strings"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	domainaccount "einfach-mail/internal/domain/account"
	domaincalendar "einfach-mail/internal/domain/calendar"
	domainshared "einfach-mail/internal/domain/shared"
	"einfach-mail/internal/ui/components"
	"einfach-mail/internal/ui/icons"
	"einfach-mail/internal/ui/theme"
)

// maxDetailAttendees keeps a large meeting to one screen of text.
const maxDetailAttendees = 8

// attendeeAvatarSize is the avatar of an attendee row.
const attendeeAvatarSize = theme.AvatarSmall

// buildMeetingDetails puts the organizer under the date and the attendees under
// a rule, as the design does.
func (v *View) buildMeetingDetails(event domaincalendar.Occurrence) {
	p := theme.Of()
	if event.IsCancelled() {
		ui.Text("Cancelled by the organizer").Key("event-cancelled").Style(s.FontSize(theme.Label), s.FontWeight(s.Semibold), s.TextColor(p.Danger.Base))
	}
	v.buildOrganizerFact(event, p)
	attendees := withoutOrganizer(event)
	if len(attendees) == 0 {
		return
	}
	ui.Box().Key("event-attendees-rule").Style(s.Width(s.Fill), s.Height(1), s.NoShrink(true), s.Background(p.Divider))
	ui.Column().Key("event-attendees").Style(s.Gap(10)).Children(func() {
		for i, attendee := range attendees[:min(len(attendees), maxDetailAttendees)] {
			buildAttendeeRow(i, attendee, p)
		}
		if hidden := len(attendees) - maxDetailAttendees; hidden > 0 {
			ui.Textf("+%d more", hidden).Key("event-attendees-more").
				Style(s.FontSize(theme.Caption), s.TextColor(p.TextSubtle))
		}
	})
}

// withoutOrganizer is the attendees but the organizer, who is named once above.
func withoutOrganizer(event domaincalendar.Occurrence) []domaincalendar.Attendee {
	organizer, ok := event.Organizer().Get()
	if !ok {
		return event.Attendees()
	}
	var others []domaincalendar.Attendee
	for _, attendee := range event.Attendees() {
		if !strings.EqualFold(attendee.Address().Value(), organizer.Address().Value()) {
			others = append(others, attendee)
		}
	}
	return others
}

func (v *View) buildOrganizerFact(event domaincalendar.Occurrence, p theme.Palette) {
	organizer, hasOrganizer := event.Organizer().Get()
	switch {
	case hasOrganizer && event.IsMeetingInvitation():
		buildNamedOrganizerFact(event, organizer, "Invitation from ", p)
	case hasOrganizer && !event.IsOrganizer().IsSome():
		// Without knowing whose meeting it is, withoutOrganizer still drops
		// the organizer from the attendees, so the fact is their only place.
		buildNamedOrganizerFact(event, organizer, "Organized by ", p)
	case event.IsOrganizer() == domainshared.Some(true) && event.HasAttendees():
		buildFactRow("event-organizer", icons.User, p, func() {
			ui.Text("You are the organizer").Style(s.FontWeight(s.Medium))
		})
	}
}

func buildNamedOrganizerFact(event domaincalendar.Occurrence, organizer domaincalendar.Participant, lead string, p theme.Palette) {
	response, hasResponse := event.MyResponse().Get()
	name, address := participantName(organizer), organizer.Address().Value()
	buildFactRow("event-organizer", icons.User, p, func() {
		ui.Text(lead + name).Style(s.FontWeight(s.Medium))
		if name != address {
			ui.Text(address).Style(s.FontSize(theme.Label), s.TextColor(p.TextSubtle))
		}
		if hasResponse {
			ui.Text("Your response: "+responseLabel(response)).Key("event-my-response").Style(s.FontSize(theme.Label), s.TextColor(p.TextSubtle))
		}
	})
}

// buildAttendeeRow shows the name, and the address in the row's accessible name.
// The status line leads with the kind of an attendee who is not required.
func buildAttendeeRow(index int, attendee domaincalendar.Attendee, p theme.Palette) {
	address := attendee.Address().Value()
	name := address
	if given, ok := attendee.Name().Get(); ok && given != "" {
		name = given
	}
	ui.Row().Key("event-attendee-"+strconv.Itoa(index)).Role(ui.RoleGroup).Label(attendeeLine(attendee)).
		Style(s.Align(s.Center), s.Gap(10)).Children(func() {
		components.Avatar(name, attendeeAvatarSize)
		ui.Column().Style(s.Grow(1), s.Basis(0), s.MinWidth(0), s.Gap(1)).Children(func() {
			ui.Text(name).Style(s.FontSize(theme.Label), s.FontWeight(s.Medium), s.SingleLine(true))
			if status := attendeeStatus(attendee); status != "" {
				ui.Text(status).Style(s.FontSize(theme.Caption), s.TextColor(p.TextSubtle), s.SingleLine(true))
			}
		})
	})
}

func attendeeStatus(attendee domaincalendar.Attendee) string {
	var parts []string
	if attendee.Type() != domaincalendar.AttendeeRequired {
		parts = append(parts, attendeeTypeLabel(attendee.Type()))
	}
	if status, ok := attendee.Status().Get(); ok && status != domaincalendar.ResponseNone {
		parts = append(parts, responseLabel(status))
	}
	return strings.Join(parts, " · ")
}

func (v *View) buildResponseActions(cancelled bool, current func() (displayEvent, bool)) {
	switch {
	case cancelled:
		return
	case !v.supports(domainaccount.CalendarActionWriteMeetingInvites):
		buildDetailNote("event-invitation-unsupported", invitationUnsupportedNote)
		return
	}
	disabled := func() bool {
		shown, ok := current()
		return !ok || !v.canRespond(shown.event)
	}
	for i, action := range responseActions {
		var button ui.Element
		if i == 0 {
			button = ui.PrimaryButton(responseLabels[i])
		} else {
			button = ui.Button(responseLabels[i])
		}
		button.Style(components.CommandButton(i == 0)...).Key("event-respond-" + strconv.Itoa(i)).Disabled(disabled).
			OnClick(func() {
				if shown, ok := v.selectedEvent(v.periodAgenda()); ok {
					v.OpenResponder(shown.event, action)
				}
			})
	}
}

// participantName is the name of participant, or its address without one.
func participantName(participant domaincalendar.Participant) string {
	if name, ok := participant.Name().Get(); ok && name != "" {
		return name
	}
	return participant.Address().Value()
}

func participantLabel(participant domaincalendar.Participant) string {
	address := participant.Address().Value()
	if name, ok := participant.Name().Get(); ok && name != "" && name != address {
		return name + " (" + address + ")"
	}
	return address
}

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
		return "Not answered yet"
	default:
		return "No response"
	}
}
