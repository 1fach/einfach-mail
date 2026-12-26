package calendar

import (
	"reflect"
	"slices"
	"time"

	domaincalendar "einfach-mail/internal/domain/calendar"
)

// editorValues are the controls of the event editor as the person left them.
// The editor keeps the baseline it opened with, so a difference is input that
// closing the editor would lose.
type editorValues struct {
	subject, reminderChoice, attendeeInput string
	attendeeKind                           int
	attendees                              []domaincalendar.Attendee
	allDay, meetingOn                      bool
	start, end                             time.Time
	repeat                                 repeatForm
}

func (c *composer) values() editorValues {
	// The form removes attendees in place, so the values hold their own copy. A
	// baseline that shared the list would change with it.
	attendees := slices.Clone(c.attendees.list)
	if len(attendees) == 0 {
		// A list that was emptied again is the same as one that never had people.
		attendees = nil
	}
	return editorValues{
		subject:        c.subject,
		reminderChoice: c.reminderChoice,
		attendeeInput:  c.attendees.input,
		attendeeKind:   c.attendees.kind,
		attendees:      attendees,
		allDay:         c.allDay,
		meetingOn:      c.meetingOn,
		start:          c.start,
		end:            c.end,
		repeat:         c.repeat,
	}
}

// markBaseline records the values the editor opens with. It runs once the
// editor holds what it shows, a new event's defaults or a loaded event.
func (c *composer) markBaseline() {
	c.baseline = c.values()
}

// holdsUnsavedInput reports whether the editor holds input that closing it would
// lose. A new event with nothing changed holds none, and neither does a loaded
// event that was not edited. Only a form that can still be edited holds any: a
// sent or settled event is on the server or is not a draft, so closing loses
// nothing.
func (c *composer) holdsUnsavedInput() bool {
	if !c.editable() {
		return false
	}
	// DeepEqual on the times is safe: the editor's writers keep the period's or
	// the loaded event's zone and strip monotonic readings.
	return !reflect.DeepEqual(c.values(), c.baseline)
}

// editable reports that the form shows its fields and nothing was sent from it.
// A rejected creation and one that needs resolving cannot be sent again, so they
// are left out, as the other settled phases are.
func (c *composer) editable() bool {
	switch c.phase {
	case phaseDraft, phaseInvalidDraft, phaseDraftFailed,
		phaseEditing, phaseEditInvalid, phaseUpdateFailed, phaseDeleteFailed:
		return true
	}
	return false
}

// HasUnsavedComposer reports whether the event editor, shown or hidden, holds
// input that closing it would lose. Read it in a binding, with [View.Follow], and
// it follows typing.
func (v *View) HasUnsavedComposer() bool {
	return v.composer != nil && v.composer.holdsUnsavedInput()
}
