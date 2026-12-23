package calendar

import (
	"fmt"
	"strings"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	domainaccount "einfach-mail/internal/domain/account"
	domaincalendar "einfach-mail/internal/domain/calendar"
	"einfach-mail/internal/ui/components"
	"einfach-mail/internal/ui/theme"
)

// buildAttendeeFields builds the attendee list: the typed address with its
// type, the people already invited, and the email notice. An account that
// cannot invite says so.
func (v *View) buildAttendeeFields(comp *composer) {
	if !v.supports(domainaccount.CalendarActionWriteMeetingInvites) {
		buildFieldNote("composer-attendees-note", attendeesUnavailableNote)
		return
	}
	p := theme.Of()
	form := &comp.attendees
	add := func() { form.add(v.ownAddresses()) }
	ui.Field("Attendees", func() {
		ui.Column().Key("composer-attendees").Style(s.Gap(theme.SpaceS)).Children(func() {
			// TODO(mygo 1.0): ui.TextInput takes a signal in 1.0, not a pointer: keep form.input in a *ui.Signal and pass it
			ui.TextInput(&form.input).
				Placeholder("name@example.com").OnSubmit(add).Key("composer-attendee-input").Label("Attendee email address")

			ui.Row().Key("composer-attendee-add").Style(s.Wrap(true), s.Gap(theme.SpaceS), s.Align(s.Center)).Children(func() {
				components.PillSegmented(components.PillSegmentedSpec{
					ID: "composer-attendee-kind", Label: "Attendee type", Selected: &form.kind,
					Segments: []components.PillSegment{{Label: attendeeLabels[0]}, {Label: attendeeLabels[1]}},
				})
				ui.Button("Add attendee").Key("composer-attendee-add-button").OnClick(add)
			})
			// TODO(mygo 1.0): this if runs once, as the view is made: if it depends on state, use ui.Show, ui.For or ui.Dynamic
			if form.err != attendeeOK {
				// TODO(mygo 1.0): .TextColor(p.Danger.Base) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.TextColor(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
				ui.Text(attendeeErrorText(form.err)).Key("composer-attendee-error").
					Style(s.TextColor(p.Danger.Base)).Role(ui.RoleAlert)
			}
			v.buildAttendeeList(form)
			if form.emailsPeople() {
				buildFieldNote("composer-attendee-email-note", attendeeEmailNote)
			}
		})
	})
}

// buildAttendeeList lists the invited people with a button to remove each.
func (v *View) buildAttendeeList(form *attendeeForm) {
	// TODO(mygo 1.0): this loop runs once, as the view is made: if it depends on state, use ui.Show, ui.For or ui.Dynamic
	for i, attendee := range form.list {
		if i == maxListedAttendees {
			buildFieldNote("composer-attendees-hidden",
				fmt.Sprintf("+%d more are invited and kept.", len(form.list)-maxListedAttendees))
			return
		}
		address := attendee.Address().Value()
		key := "composer-attendee-" + strings.ToLower(address)
		ui.Row().Key(key).Style(s.Gap(theme.SpaceS), s.Align(s.Center)).Children(func() {
			ui.Text(attendeeLine(attendee)).Key(key+"-label").Style(s.Grow(1), s.Basis(0))
			if attendee.Type() == domaincalendar.AttendeeResource {
				return
			}
			ui.Button("Remove").Key(key + "-remove").Label("Remove " + address).
				OnClick(func() { form.remove(address) })
		})
	}
}
