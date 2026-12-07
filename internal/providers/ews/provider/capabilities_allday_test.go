package provider_test

import (
	"testing"

	domainaccount "einfach-mail/internal/domain/account"
	"einfach-mail/internal/providers/ews/provider"
	"einfach-mail/internal/providers/ews/wire"
)

func TestEwsCalendarCapabilitiesDoNotIncludeReminderOrOnlineMeetingWrites(t *testing.T) {
	t.Parallel()
	for _, version := range []wire.Version{wire.Exchange2007SP1, wire.Exchange2013} {
		calendar := provider.CapabilitiesForVersion(version).Calendar()
		for _, action := range []domainaccount.CalendarAction{
			domainaccount.CalendarActionWriteEventReminders,
			domainaccount.CalendarActionWriteOnlineMeetings,
		} {
			if calendar.Supports(action) {
				t.Errorf("version %v advertises %v; EWS reminders and online meetings stay gated off", version, action)
			}
		}
	}
}

func TestEwsCalendarCapabilitiesDoNotIncludeAllDayEventWrites(t *testing.T) {
	t.Parallel()
	for _, version := range []wire.Version{wire.Exchange2007SP1, wire.Exchange2013} {
		calendar := provider.CapabilitiesForVersion(version).Calendar()
		if calendar.Supports(domainaccount.CalendarActionWriteAllDayEvents) {
			t.Errorf("version %v advertises all-day event writes; EWS all-day events stay out of scope", version)
		}
		for _, action := range []domainaccount.CalendarAction{
			domainaccount.CalendarActionViewEvents,
			domainaccount.CalendarActionCreateEvent,
			domainaccount.CalendarActionUpdateEvent,
			domainaccount.CalendarActionDeleteEvent,
		} {
			if !calendar.Supports(action) {
				t.Errorf("version %v lost %v", version, action)
			}
		}
	}
}
