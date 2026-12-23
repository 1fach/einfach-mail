package calendar

import (
	"time"

	"github.com/egoist/mygo/ui"
)

// composerInputs are the signals the dialog's controls hold. The composer's
// fields are the truth: a control writes its signal and its handler stores the
// value, and set writes a signal when its field changed any other way, so a
// background result never disturbs what the person types.
type composerInputs struct {
	subject, reminder, attendee   *ui.Signal[string]
	choice, monthly, yearly, ends *ui.Signal[string]
	allDay, meetingOn             *ui.Signal[bool]
	days                          [7]*ui.Signal[bool]
	start, end, endDate           *ui.Signal[time.Time]
	kind                          *ui.Signal[int]
	interval, count               *ui.Signal[float64]
	// confirmDelete and confirmInvites hold the alerts open.
	confirmDelete, confirmInvites *ui.Signal[bool]
}

// form returns the signals of the dialog's controls, holding the composer's
// values when they are made.
func (c *composer) form() *composerInputs {
	if c.inputs != nil {
		return c.inputs
	}
	in := &composerInputs{
		subject: ui.NewSignal(c.subject), reminder: ui.NewSignal(c.reminderChoice), attendee: ui.NewSignal(c.attendees.input),
		choice: ui.NewSignal(c.repeat.choice), monthly: ui.NewSignal(c.repeat.monthly), yearly: ui.NewSignal(c.repeat.yearly), ends: ui.NewSignal(c.repeat.ends),
		allDay: ui.NewSignal(c.allDay), meetingOn: ui.NewSignal(c.meetingOn),
		start: ui.NewSignal(c.start), end: ui.NewSignal(c.end), endDate: ui.NewSignal(c.repeat.endDate),
		kind:     ui.NewSignal(c.attendees.kind),
		interval: ui.NewSignal(c.repeat.interval), count: ui.NewSignal(c.repeat.count),
		confirmDelete: ui.NewSignal(c.confirmDelete), confirmInvites: ui.NewSignal(c.confirmInvites),
	}
	for day := range in.days {
		in.days[day] = ui.NewSignal(c.repeat.days[day])
	}
	c.inputs = in
	return in
}

// sync sets the signals from the composer's fields.
func (in *composerInputs) sync(c *composer) {
	in.subject.Set(c.subject)
	in.reminder.Set(c.reminderChoice)
	in.attendee.Set(c.attendees.input)
	in.choice.Set(c.repeat.choice)
	in.monthly.Set(c.repeat.monthly)
	in.yearly.Set(c.repeat.yearly)
	in.ends.Set(c.repeat.ends)
	in.allDay.Set(c.allDay)
	in.meetingOn.Set(c.meetingOn)
	in.start.Set(c.start)
	in.end.Set(c.end)
	in.endDate.Set(c.repeat.endDate)
	in.kind.Set(c.attendees.kind)
	in.interval.Set(c.repeat.interval)
	in.count.Set(c.repeat.count)
	for day := range in.days {
		in.days[day].Set(c.repeat.days[day])
	}
	in.confirmDelete.Set(c.confirmDelete)
	in.confirmInvites.Set(c.confirmInvites)
}

func (v *View) syncComposer() {
	if c := v.composer; c != nil {
		c.form().sync(c)
	}
	v.composerShown.Set(v.composer)
}

// store returns a control's handler, which commits the value it wrote.
func store[T comparable](v *View, value *ui.Signal[T], field *T) func() {
	return func() { v.commit(func() { *field = value.Peek() }) }
}
