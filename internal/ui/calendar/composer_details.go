package calendar

import (
	"errors"
	"slices"

	appshared "einfach-mail/internal/application/shared"
	domaincalendar "einfach-mail/internal/domain/calendar"
	domainshared "einfach-mail/internal/domain/shared"
)

// noReminder is the lead time of an event without a reminder.
const noReminder = -1

// reminderLeadTimes are the lead times, in minutes, the picker always offers.
var reminderLeadTimes = []int{0, 5, 10, 15, 30, 60, 120, 1440, 10080}

// meetingAvailability is what the composer knows about whether the organization
// lets the signed-in user add an online meeting.
type meetingAvailability int

const (
	// meetingSupportChecking is the answer until the calendar server replies.
	meetingSupportChecking meetingAvailability = iota
	meetingSupportAllowed
	// meetingSupportDenied is an organization that does not allow online meetings.
	meetingSupportDenied
	// meetingSupportFailed is a check that could not finish.
	meetingSupportFailed
)

// applyMeetingSupport records the answer of the support check.
func (c *composer) applyMeetingSupport(support domaincalendar.OnlineMeetingSupport, err error) {
	provider, allowed := support.DefaultProvider()
	switch {
	case errors.Is(err, appshared.ErrUnsupportedOperation):
		c.meetingSupport = meetingSupportDenied
	case err != nil:
		c.meetingSupport = meetingSupportFailed
	case allowed:
		c.meetingSupport, c.meetingProvider = meetingSupportAllowed, provider
	default:
		c.meetingSupport = meetingSupportDenied
	}
}

// loadReminderAndMeeting starts the reminder picker and the Online meeting
// box from the loaded event or series.
func (c *composer) loadReminderAndMeeting(reminder domainshared.Option[domaincalendar.Reminder], onlineMeeting bool) {
	c.reminderLoaded = noReminder
	c.reminderChoice = reminderNoneLabel
	if reminder, ok := reminder.Get(); ok {
		c.reminderLoaded = reminder.Minutes()
		c.reminderChoice = reminderLeadLabel(reminder.Minutes())
	}
	c.reminderInitial = c.reminderChoice
	c.meetingOn = onlineMeeting
	c.meetingInitial = c.meetingOn
}

// reminderLeads returns the lead times the picker offers: the usual ones and
// the loaded event's own when it is unusual.
func (c *composer) reminderLeads() []int {
	leads := slices.Clone(reminderLeadTimes)
	if c.reminderLoaded != noReminder && !slices.Contains(leads, c.reminderLoaded) {
		leads = append(leads, c.reminderLoaded)
		slices.Sort(leads)
	}
	return leads
}

// reminderOptions returns the picker's labels. Only a new event offers the
// calendar's default, which an existing event no longer has.
func (c *composer) reminderOptions() []string {
	var options []string
	if !c.edit {
		options = append(options, reminderDefaultLabel)
	}
	options = append(options, reminderNoneLabel)
	for _, minutes := range c.reminderLeads() {
		options = append(options, reminderLeadLabel(minutes))
	}
	return options
}

// reminderSetting turns the picker into what the draft asks of the reminder.
// A picker the person left alone asks nothing.
func (c *composer) reminderSetting() (domaincalendar.ReminderSetting, draftError) {
	if c.reminderChoice == c.reminderInitial {
		return domaincalendar.ReminderSetting{}, draftOK
	}
	if c.reminderChoice == reminderNoneLabel {
		return domaincalendar.ClearReminder(), draftOK
	}
	for _, minutes := range c.reminderLeads() {
		if c.reminderChoice != reminderLeadLabel(minutes) {
			continue
		}
		reminder, err := domaincalendar.NewReminder(minutes)
		if err != nil {
			return domaincalendar.ReminderSetting{}, draftInvalidReminder
		}
		return domaincalendar.SetReminder(reminder), draftOK
	}
	return domaincalendar.ReminderSetting{}, draftInvalidReminder
}

// onlineMeetingSetting turns the Online meeting box into what the draft asks
// of the meeting. A box the person left alone asks nothing.
func (c *composer) onlineMeetingSetting() (domaincalendar.OnlineMeetingSetting, draftError) {
	switch {
	case c.meetingOn == c.meetingInitial:
		return domaincalendar.OnlineMeetingSetting{}, draftOK
	case !c.meetingOn:
		return domaincalendar.DisableOnlineMeeting(), draftOK
	}
	setting, err := domaincalendar.EnableOnlineMeeting(c.meetingProvider)
	if err != nil {
		return domaincalendar.OnlineMeetingSetting{}, draftMeetingUnavailable
	}
	return setting, draftOK
}

// canToggleMeeting reports whether the Online meeting box may change: adding
// a meeting needs the organization's permission, while removing one never does.
func (c *composer) canToggleMeeting() bool {
	return c.meetingSupport == meetingSupportAllowed || c.meetingInitial
}
