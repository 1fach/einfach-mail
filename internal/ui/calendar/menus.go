package calendar

import (
	"time"

	"github.com/egoist/mygo/ui"

	domainaccount "einfach-mail/internal/domain/account"
	domaincalendar "einfach-mail/internal/domain/calendar"
	"einfach-mail/internal/ui/components"
)

// In the right-click menus a destructive item is red, comes last and always
// opens a confirmation.
const (
	openDetailsLabel    = "Open details"
	editEventLabel      = "Edit event…"
	deleteEventLabel    = "Delete event…"
	newAllDayEventLabel = "New all-day event…"
	goToTodayMenuLabel  = "Go to Today"
	syncCalendarsLabel  = "Sync calendars"
)

const newEventDuration = (defaultEndMinute - defaultStartMinute) * time.Minute

// buildEventMenu acts on its event and never on the selection, so a right-click
// changes nothing until an item is chosen. Editing, deleting and answering
// follow the same gates as the details panel.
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

func (v *View) buildOwnEventMenuItems(m *ui.Menu, event displayEvent) {
	enabled := v.canOpenEvent(event.event)
	canEdit := v.supports(domainaccount.CalendarActionUpdateEvent)
	canDelete := v.supports(domainaccount.CalendarActionDeleteEvent)
	if canEdit {
		m.Item(editEventLabel).ID("edit-event").Disabled(!enabled).OnClick(func() {
			v.OpenEventComposer(event.event)
		})
	}
	if canDelete {
		m.Separator()
		m.Item(deleteEventLabel).ID("delete-event").Danger().Disabled(!enabled).OnClick(func() {
			v.openEventForDeletion(event)
		})
	}
}

// buildInvitationMenuItems sends nothing: choosing an answer opens the response
// dialog with it selected.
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

// buildSlotMenu takes noSlotMinute for an area with no hour. A saved creation
// blocks new events, so the first item resolves it and the all-day item is left
// out.
func (v *View) buildSlotMenu(m *ui.Menu, day components.Date, minute int) {
	pending, hasPending := v.pendingCreation.Get()
	label, _ := creationAction(pending, hasPending)
	enabled := v.canCreate()
	m.Item(label).ID("new-event").Disabled(!enabled).OnClick(func() {
		v.openCreateComposerAt(day, minute, false)
	})
	if !hasPending && v.supports(domainaccount.CalendarActionWriteAllDayEvents) {
		m.Item(newAllDayEventLabel).ID("new-all-day-event").Disabled(!enabled).OnClick(func() {
			v.openCreateComposerAt(day, minute, true)
		})
	}
	m.Separator()
	m.Item(goToTodayMenuLabel).ID("go-to-today").Disabled(v.showsToday()).OnClick(func() {
		v.ShowToday()
	})
	m.Item(syncCalendarsLabel).ID("sync-calendars").Disabled(v.status.active()).OnClick(func() {
		v.syncOnRequest()
	})
}

const noSlotMinute = -1

// openCreateComposerAt opens a saved creation with nothing filled in, as the
// sidebar does.
func (v *View) openCreateComposerAt(day components.Date, minute int, allDay bool) {
	v.commit(func() {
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
	})
}

// eventMenu takes event as a function that returns the event as it is now.
func (v *View) eventMenu(target ui.Element, event func() displayEvent) {
	target.PopoverMenu(components.GlassMenu(func(m *ui.Menu) {
		v.rev.Follow()
		v.buildEventMenu(m, event())
	}))
}

func (v *View) slotMenu(target ui.Element, day components.Date, minute int) {
	target.PopoverMenu(components.GlassMenu(func(m *ui.Menu) {
		v.rev.Follow()
		v.buildSlotMenu(m, day, minute)
	}))
}
