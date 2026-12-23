package calendar

import (
	"errors"
	"slices"

	appshared "einfach-mail/internal/application/shared"
	domaincalendar "einfach-mail/internal/domain/calendar"
	domainshared "einfach-mail/internal/domain/shared"
)

const noReminder = -1

// reminderLeadTimes are in minutes.
var reminderLeadTimes = []int{0, 5, 10, 15, 30, 60, 120, 1440, 10080}

type meetingAvailability int

const (
	meetingSupportChecking meetingAvailability = iota
	meetingSupportAllowed
	meetingSupportDenied
	meetingSupportFailed
)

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

func (c *composer) reminderLeads() []int {
	leads := slices.Clone(reminderLeadTimes)
	if c.reminderLoaded != noReminder && !slices.Contains(leads, c.reminderLoaded) {
		leads = append(leads, c.reminderLoaded)
		slices.Sort(leads)
	}
	return leads
}

// reminderOptions offers the calendar's default only for a new event, as an
// existing one no longer has it.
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

// canToggleMeeting allows removing a meeting always, but adding one needs the
// organization's permission.
func (c *composer) canToggleMeeting() bool {
	return c.meetingSupport == meetingSupportAllowed || c.meetingInitial
}
