package calendar

import (
	"fmt"
	"strings"

	"github.com/egoist/mygo/ui"

	domainaccount "einfach-mail/internal/domain/account"
	domaincalendar "einfach-mail/internal/domain/calendar"
	"einfach-mail/internal/ui/components"
	"einfach-mail/internal/ui/theme"
)

// buildAttendeeFields builds the attendee list: the typed address with its
// type, the people already invited, and the email notice. An account that
// cannot invite says so.
func (v *View) buildAttendeeFields(c *ui.Context, comp *composer) {
	if !v.supports(domainaccount.CalendarActionWriteMeetingInvites) {
		buildFieldNote(c, "composer-attendees-note", attendeesUnavailableNote)
		return
	}
	p := theme.Of(c)
	form := &comp.attendees
	add := func() { form.add(v.ownAddresses()) }
	ui.Field(c, "Attendees", func() {
		ui.Column(c.Key("composer-attendees")).Gap(theme.SpaceS).Children(func() {
			ui.TextInput(c.Key("composer-attendee-input"), &form.input).Label("Attendee email address").
				Placeholder("name@example.com").OnSubmit(add)
			ui.Row(c.Key("composer-attendee-add")).Wrap().Gap(theme.SpaceS).AlignItems(ui.Center).Children(func() {
				components.PillSegmented(c, components.PillSegmentedSpec{
					ID: "composer-attendee-kind", Label: "Attendee type", Selected: &form.kind,
					Segments: []components.PillSegment{{Label: attendeeLabels[0]}, {Label: attendeeLabels[1]}},
				})
				ui.Button(c.Key("composer-attendee-add-button"), "Add attendee").OnClick(add)
			})
			if form.err != attendeeOK {
				ui.Text(c.Key("composer-attendee-error"), attendeeErrorText(form.err)).
					TextColor(p.Danger.Base).Role(ui.RoleAlert)
			}
			v.buildAttendeeList(c, form)
			if form.emailsPeople() {
				buildFieldNote(c, "composer-attendee-email-note", attendeeEmailNote)
			}
		})
	})
}

// buildAttendeeList lists the invited people with a button to remove each.
func (v *View) buildAttendeeList(c *ui.Context, form *attendeeForm) {
	for i, attendee := range form.list {
		if i == maxListedAttendees {
			buildFieldNote(c, "composer-attendees-hidden",
				fmt.Sprintf("+%d more are invited and kept.", len(form.list)-maxListedAttendees))
			return
		}
		address := attendee.Address().Value()
		key := "composer-attendee-" + strings.ToLower(address)
		ui.Row(c.Key(key)).Gap(theme.SpaceS).AlignItems(ui.Center).Children(func() {
			ui.Text(c.Key(key+"-label"), attendeeLine(attendee)).Grow(1).Basis(0)
			if attendee.Type() == domaincalendar.AttendeeResource {
				return
			}
			ui.Button(c.Key(key+"-remove"), "Remove").Label("Remove " + address).
				OnClick(func() { form.remove(address) })
		})
	}
}
