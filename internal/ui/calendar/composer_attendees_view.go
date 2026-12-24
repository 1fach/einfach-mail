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
	"einfach-mail/internal/ui/icons"
	"einfach-mail/internal/ui/theme"
)

const (
	attendeeChipHeight   float32 = 28
	attendeeChipAvatar   float32 = 22
	attendeeChipRemove   float32 = 20
	attendeeAddSize      float32 = 28
	attendeeInputMinSize float32 = 120
)

func (v *View) buildAttendeeFields(comp *composer) {
	if !v.supports(domainaccount.CalendarActionWriteMeetingInvites) {
		v.composerRow(comp, rowAttendees, "composer-attendees-row", "Attendees", func() {
			buildFieldNote("composer-attendees-note", attendeesUnavailableNote)
		})
		return
	}
	p := theme.Of()
	form := &comp.attendees
	inputs := comp.form()
	add := func() { v.commit(func() { form.add(v.ownAddresses()) }) }
	v.composerRow(comp, rowAttendees, "composer-attendees-row", "Attendees", func() {
		ui.Column().Key("composer-attendees").Style(s.Gap(theme.SpaceXS)).Children(func() {
			v.buildAttendeeList(form)
			ui.Row().Key("composer-attendee-add").Style(s.Align(s.Center), s.Gap(theme.SpaceM), s.MinHeight(theme.Length(composerRowHeight))).Children(func() {
				input := ui.TextInputBase(inputs.attendee).Placeholder("name@example.com").OnSubmit(add)
				input.Style(s.Grow(1), s.MinWidth(theme.Length(attendeeInputMinSize)), s.FontSize(theme.Label), s.TextColor(p.Text))
				v.rowFocus.Target(rowAttendees).Bind(input.Key("composer-attendee-input").Label("Attendee email address"))
				input.OnChange(store(v, inputs.attendee, &form.input))
				components.PillSegmented(components.PillSegmentedSpec{
					ID: "composer-attendee-kind", Label: "Attendee type", Selected: inputs.kind, Hug: true,
					Segments: components.Fixed([]components.PillSegment{{Label: attendeeLabels[0]}, {Label: attendeeLabels[1]}}),
				}).OnChange(store(v, inputs.kind, &form.kind))
				size := theme.Length(attendeeAddSize)
				ui.ButtonBase().Key("composer-attendee-add-button").Label("Add attendee").Tooltip("Add attendee").OnClick(add).
					Style(
						s.Width(size), s.Height(size), s.NoShrink(true), s.Padding(0), s.Radius(theme.RadiusPill), s.TextColor(p.TextMuted),
						s.Hover(s.Background(p.ListHover), s.TextColor(p.Text)), s.Pressed(s.Background(p.Active)),
					).
					Children(func() {
						ui.Icon(icons.Plus).Style(s.FontSize(theme.Length(theme.IconS)), s.Margin(0, s.AutoMargin))
					})
			})
			ui.Show(v.when(func() bool { return form.err != attendeeOK }), func() {
				ui.Text(live(v, func() string { return attendeeErrorText(form.err) })).Key("composer-attendee-error").
					Style(s.FontSize(theme.Label), s.TextColor(p.Danger.Base)).Role(ui.RoleAlert)
			})
		})
	})
}

func (v *View) buildAttendeeList(form *attendeeForm) {
	listed := live(v, func() []domaincalendar.Attendee {
		return slices.Clone(form.list[:min(len(form.list), maxListedAttendees)])
	})
	key := func(attendee domaincalendar.Attendee) string { return strings.ToLower(attendee.Address().Value()) }
	ui.Row().Key("composer-attendee-list").Style(s.Wrap(true), s.Gap(theme.SpaceS)).Children(func() {
		ui.ForStore(listed, key, func(item *ui.Store[domaincalendar.Attendee]) {
			v.buildAttendeeChip(form, item, key(item.Peek()))
		})
	})
	ui.Show(v.when(func() bool { return len(form.list) > maxListedAttendees }), func() {
		buildFieldNote("composer-attendees-hidden", live(v, func() string {
			return fmt.Sprintf("+%d more are invited and kept.", len(form.list)-maxListedAttendees)
		}))
	})
}

// buildAttendeeChip is a person invited. A room or equipment has no remove
// button, as the app keeps it.
func (v *View) buildAttendeeChip(form *attendeeForm, item *ui.Store[domaincalendar.Attendee], address string) {
	p := theme.Of()
	attendee := item.Peek()
	name := attendeeName(attendee)
	rowKey := "composer-attendee-" + address
	chip := ui.Row().Key(rowKey).Role(ui.RoleGroup).Label(func() string { return attendeeLine(item.Get()) }).Style(
		s.Height(theme.Length(attendeeChipHeight)), s.NoShrink(true), s.MaxWidth(s.Percent(100)), s.Align(s.Center), s.Gap(6),
		s.Padding(0, theme.SpaceS, 0, 3), s.Radius(theme.RadiusPill), s.Background(p.Card), s.BorderWidth(1), s.BorderColor(p.Divider),
	)
	resource := attendee.Type() == domaincalendar.AttendeeResource
	tip := attendee.Address().Value()
	if resource {
		tip += " · " + attendeeTypeLabel(attendee.Type())
	}
	chip.Tooltip(tip)
	chip.Children(func() {
		components.Avatar(name, attendeeChipAvatar)
		ui.Text(func() string { return attendeeName(item.Get()) }).Key(rowKey+"-label").Style(s.SingleLine(true), s.MinWidth(0), s.FontSize(theme.Label), s.FontWeight(s.Medium))
		if attendee.Type() == domaincalendar.AttendeeOptional {
			ui.Text(attendeeTypeLabel(attendee.Type())).Style(s.FontSize(theme.Caption), s.TextColor(p.TextSubtle), s.NoShrink(true))
		}
		if resource {
			return
		}
		size := theme.Length(attendeeChipRemove)
		ui.ButtonBase().Key(rowKey+"-remove").Label("Remove "+attendee.Address().Value()).Tooltip("Remove").
			OnClick(func() { v.commit(func() { form.remove(attendee.Address().Value()) }) }).
			Style(
				s.Width(size), s.Height(size), s.NoShrink(true), s.Padding(0), s.Radius(theme.RadiusPill), s.TextColor(p.TextSubtle),
				s.Hover(s.Background(p.ListHover), s.TextColor(p.Text)), s.Pressed(s.Background(p.Active)),
			).
			Children(func() {
				ui.Icon(icons.Close).Style(s.FontSize(theme.Length(theme.IconXS)), s.Margin(0, s.AutoMargin))
			})
	})
}

// attendeeName is the name an attendee is shown by, or their address.
func attendeeName(attendee domaincalendar.Attendee) string {
	if name, ok := attendee.Name().Get(); ok && name != "" {
		return name
	}
	return attendee.Address().Value()
}
