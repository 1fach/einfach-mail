package calendar

import (
	"fmt"
	"slices"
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
	inputs := comp.form()
	add := func() { v.commit(func() { form.add(v.ownAddresses()) }) }
	ui.Field("Attendees", func() {
		ui.Column().Key("composer-attendees").Style(s.Gap(theme.SpaceS)).Children(func() {
			input := ui.TextInput(inputs.attendee).Placeholder("name@example.com").OnSubmit(add)
			input.Key("composer-attendee-input").Label("Attendee email address")
			input.OnChange(store(v, inputs.attendee, &form.input))
			ui.Row().Key("composer-attendee-add").Style(s.Wrap(true), s.Gap(theme.SpaceS), s.Align(s.Center)).Children(func() {
				components.PillSegmented(components.PillSegmentedSpec{
					ID: "composer-attendee-kind", Label: "Attendee type", Selected: inputs.kind,
					Segments: components.Fixed([]components.PillSegment{{Label: attendeeLabels[0]}, {Label: attendeeLabels[1]}}),
				}).OnChange(store(v, inputs.kind, &form.kind))
				ui.Button("Add attendee").Key("composer-attendee-add-button").OnClick(add)
			})
			ui.Show(v.when(func() bool { return form.err != attendeeOK }), func() {
				ui.Text(live(v, func() string { return attendeeErrorText(form.err) })).Key("composer-attendee-error").
					Style(s.TextColor(p.Danger.Base)).Role(ui.RoleAlert)
			})
			v.buildAttendeeList(form)
			ui.Show(v.when(form.emailsPeople), func() {
				buildFieldNote("composer-attendee-email-note", attendeeEmailNote)
			})
		})
	})
}

// buildAttendeeList lists the invited people with a button to remove each.
func (v *View) buildAttendeeList(form *attendeeForm) {
	listed := live(v, func() []domaincalendar.Attendee {
		return slices.Clone(form.list[:min(len(form.list), maxListedAttendees)])
	})
	key := func(attendee domaincalendar.Attendee) string { return strings.ToLower(attendee.Address().Value()) }
	ui.ForStore(listed, key, func(item *ui.Store[domaincalendar.Attendee]) {
		attendee := item.Peek()
		address := attendee.Address().Value()
		rowKey := "composer-attendee-" + key(attendee)
		ui.Row().Key(rowKey).Style(s.Gap(theme.SpaceS), s.Align(s.Center)).Children(func() {
			ui.Text(func() string { return attendeeLine(item.Get()) }).Key(rowKey+"-label").Style(s.Grow(1), s.Basis(0))
			if attendee.Type() == domaincalendar.AttendeeResource {
				return
			}
			ui.Button("Remove").Key(rowKey + "-remove").Label("Remove " + address).
				OnClick(func() { v.commit(func() { form.remove(address) }) })
		})
	})
	ui.Show(v.when(func() bool { return len(form.list) > maxListedAttendees }), func() {
		buildFieldNote("composer-attendees-hidden", live(v, func() string {
			return fmt.Sprintf("+%d more are invited and kept.", len(form.list)-maxListedAttendees)
		}))
	})
}
