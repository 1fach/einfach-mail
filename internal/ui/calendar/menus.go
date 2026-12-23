package calendar

import (
	"time"

	"github.com/egoist/mygo/ui"

	domainaccount "einfach-mail/internal/domain/account"
	domaincalendar "einfach-mail/internal/domain/calendar"
	"einfach-mail/internal/ui/components"
)

// Labels of the right-click menus. A destructive item is red, comes last and
// always opens a confirmation.
const (
	openDetailsLabel    = "Open details"
	editEventLabel      = "Edit event…"
	deleteEventLabel    = "Delete event…"
	newAllDayEventLabel = "New all-day event…"
	goToTodayMenuLabel  = "Go to Today"
	syncCalendarsLabel  = "Sync calendars"
)

// newEventDuration is how long an event started from an empty time slot lasts:
// the default a new event has on the week's first day.
const newEventDuration = (defaultEndMinute - defaultStartMinute) * time.Minute

// buildEventMenu fills the menu of an event, which acts on that event and never
// on the selection, so a right-click changes nothing until an item is chosen:
//
//	own event on the primary calendar   Open details · Edit event… — Delete event…
//	invitation on the primary calendar  Open details — Accept · Tentative · Decline
//	event on a secondary calendar       Open details
//
// Editing, deleting and answering follow the same gates as the details panel,
// and an event that repeats asks which part to change before deleting.
func (v *View) buildEventMenu(m *ui.Menu, event displayEvent) {
	occurrence := event.event
	m.Item(openDetailsLabel).ID("open-details").OnClick(func() {
		v.selectEvent(event.key)
	})
	switch {
	case !occurrence.Reference().IsPrimaryCalendar():
		return
	case occurrence.IsMeetingInvitation():
		v.buildInvitationMenuItems(m, occurrence)
	default:
		v.buildOwnEventMenuItems(m, event)
	}
}

// buildOwnEventMenuItems adds Edit event… and Delete event… for an event of the
// primary calendar that is not an invitation, each shown only when the account
// can do it and enabled while the view may write.
func (v *View) buildOwnEventMenuItems(m *ui.Menu, event displayEvent) {
	enabled := v.canOpenEvent(event.event)
	canEdit := v.supports(domainaccount.CalendarActionUpdateEvent)
	canDelete := v.supports(domainaccount.CalendarActionDeleteEvent)
	// TODO(mygo 1.0): Chosen() is gone: run the code in .OnClick(func() { … })
	if canEdit && m.Item(editEventLabel).ID("edit-event").Disabled(!enabled).Chosen() {
		v.OpenEventComposer(event.event)
	}
	if canDelete {
		m.Separator()
		m.Item(deleteEventLabel).ID("delete-event").Danger().Disabled(!enabled).OnClick(func() {
			v.openEventForDeletion(event)
		})
	}
}

// buildInvitationMenuItems adds the answers to an open invitation. A cancelled
// invitation, and an account that cannot answer, has none. Choosing an answer
// opens the response dialog with it selected, which sends nothing until
// confirmed.
func (v *View) buildInvitationMenuItems(m *ui.Menu, event domaincalendar.Occurrence) {
	if event.IsCancelled() || !v.supports(domainaccount.CalendarActionWriteMeetingInvites) {
		return
	}
	m.Separator()
	enabled := v.canRespond(event)
	for i, action := range responseActions {
		m.Item(responseLabels[i]).ID("respond-" + responseLabels[i]).Disabled(!enabled).OnClick(func() {
			v.OpenResponder(event, action)
		})
	}
}

// buildSlotMenu fills the menu of an empty time slot or day area. minute is the
// minute of day a timed event starts at, or noSlotMinute for an area with no
// hour, which starts at the usual time:
//
//	New event… · New all-day event… — Go to Today · Sync calendars
//
// A saved creation blocks new events, so the first item resolves it and the
// all-day item is left out.
func (v *View) buildSlotMenu(m *ui.Menu, day components.Date, minute int) {
	pending, hasPending := v.pendingCreation.Get()
	label, _ := creationAction(pending, hasPending)
	enabled := v.canCreate()
	m.Item(label).ID("new-event").Disabled(!enabled).OnClick(func() {
		v.openCreateComposerAt(day, minute, false)
	})
	// TODO(mygo 1.0): Chosen() is gone: run the code in .OnClick(func() { … })
	if !hasPending && v.supports(domainaccount.CalendarActionWriteAllDayEvents) &&
		m.Item(newAllDayEventLabel).ID("new-all-day-event").Disabled(!enabled).Chosen() {
		v.openCreateComposerAt(day, minute, true)
	}
	m.Separator()
	m.Item(goToTodayMenuLabel).ID("go-to-today").Disabled(v.showsToday()).OnClick(func() {
		v.ShowToday()
	})
	m.Item(syncCalendarsLabel).ID("sync-calendars").Disabled(v.status.active()).OnClick(func() {
		v.syncOnRequest()
	})
}

// noSlotMinute marks an empty area that has a day but no hour.
const noSlotMinute = -1

// openCreateComposerAt opens a new event on day. A timed event starts at the
// slot's minute and lasts the default time, an all-day one covers the day. A
// saved creation opens as it does from the sidebar, with nothing filled in.
func (v *View) openCreateComposerAt(day components.Date, minute int, allDay bool) {
	opened := v.composerID
	v.OpenCreateComposer()
	comp := v.composer
	if comp == nil || v.composerID == opened || comp.edit || comp.phase != phaseDraft {
		return
	}
	zone := v.period.Zone()
	comp.repeat = newRepeatForm(localMidnight(day, zone), v.period.FirstWeekday())
	if minute == noSlotMinute {
		minute = defaultStartMinute
	}
	comp.start = wallTime(day, minute, zone)
	comp.end = comp.start.Add(newEventDuration)
	if allDay {
		comp.allDay = true
		comp.end = comp.start
	}
}

// eventMenu gives an event's block, chip or row its right-click menu, drawn as
// frosted glass.
func (v *View) eventMenu(target ui.Element, event displayEvent) {
	target.PopoverMenu(func(m *ui.Menu) { v.buildEventMenu(m, event) }, components.GlassMenuOptions())
}

// slotMenu gives an empty time slot or day area its right-click menu.
func (v *View) slotMenu(target ui.Element, day components.Date, minute int) {
	target.PopoverMenu(func(m *ui.Menu) { v.buildSlotMenu(m, day, minute) }, components.GlassMenuOptions())
}
