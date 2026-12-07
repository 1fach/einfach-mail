package calendar

import (
	"database/sql"

	appshared "einfach-mail/internal/application/shared"
	domaincalendar "einfach-mail/internal/domain/calendar"
	domainshared "einfach-mail/internal/domain/shared"
)

// detailColumns are the stored reminder and online meeting of an event or a
// series template. A NULL reminder is no reminder, and the provider is NULL
// unless the event is an online meeting.
type detailColumns struct {
	reminderMinutes sql.NullInt64
	isOnlineMeeting int64
	provider        sql.NullString
}

func detailColumnsOf(
	reminder domainshared.Option[domaincalendar.Reminder],
	onlineMeeting bool,
	provider domainshared.Option[domaincalendar.OnlineMeetingProvider],
) detailColumns {
	var columns detailColumns
	if value, ok := reminder.Get(); ok {
		columns.reminderMinutes = sql.NullInt64{Int64: int64(value.Minutes()), Valid: true}
	}
	if onlineMeeting {
		columns.isOnlineMeeting = 1
	}
	if value, ok := provider.Get(); ok {
		columns.provider = sql.NullString{String: value.WireValue(), Valid: true}
	}
	return columns
}

// decodedDetails is the validated domain form of detailColumns.
type decodedDetails struct {
	reminder      domainshared.Option[domaincalendar.Reminder]
	onlineMeeting bool
	provider      domainshared.Option[domaincalendar.OnlineMeetingProvider]
}

// decode fails closed with appshared.ErrCacheInvalidData for a lead time out
// of range, a meeting flag that is not 0 or 1, an unrecognized provider, or a
// provider on an event that is not an online meeting.
func (c detailColumns) decode() (decodedDetails, error) {
	var details decodedDetails
	if c.reminderMinutes.Valid {
		if c.reminderMinutes.Int64 > domaincalendar.MaxReminderMinutes {
			return decodedDetails{}, appshared.ErrCacheInvalidData
		}
		reminder, err := domaincalendar.NewReminder(int(c.reminderMinutes.Int64))
		if err != nil {
			return decodedDetails{}, appshared.ErrCacheInvalidData
		}
		details.reminder = domainshared.Some(reminder)
	}
	if c.isOnlineMeeting != 0 && c.isOnlineMeeting != 1 {
		return decodedDetails{}, appshared.ErrCacheInvalidData
	}
	details.onlineMeeting = c.isOnlineMeeting == 1
	if c.provider.Valid {
		provider, ok := domaincalendar.ParseOnlineMeetingProvider(c.provider.String)
		if !ok || !details.onlineMeeting {
			return decodedDetails{}, appshared.ErrCacheInvalidData
		}
		details.provider = domainshared.Some(provider)
	}
	return details, nil
}

const (
	settingUnspecified = "unspecified"
	settingOff         = "off"
	settingOn          = "on"
)

// reminderSettingColumns encodes what a pending creation asked of the reminder.
func reminderSettingColumns(setting domaincalendar.ReminderSetting) (string, sql.NullInt64) {
	switch reminder, on := setting.Reminder(); {
	case on:
		return settingOn, sql.NullInt64{Int64: int64(reminder.Minutes()), Valid: true}
	case setting.Kind() == domaincalendar.ReminderOff:
		return settingOff, sql.NullInt64{}
	default:
		return settingUnspecified, sql.NullInt64{}
	}
}

// decodeReminderSetting fails closed with appshared.ErrCacheInvalidData for an
// unknown mode, a lead time on a mode other than "on", or "on" without one.
func decodeReminderSetting(mode string, minutes sql.NullInt64) (domaincalendar.ReminderSetting, error) {
	switch {
	case mode == settingUnspecified && !minutes.Valid:
		return domaincalendar.ReminderSetting{}, nil
	case mode == settingOff && !minutes.Valid:
		return domaincalendar.ClearReminder(), nil
	case mode == settingOn && minutes.Valid && minutes.Int64 <= domaincalendar.MaxReminderMinutes:
		reminder, err := domaincalendar.NewReminder(int(minutes.Int64))
		if err != nil {
			return domaincalendar.ReminderSetting{}, appshared.ErrCacheInvalidData
		}
		return domaincalendar.SetReminder(reminder), nil
	default:
		return domaincalendar.ReminderSetting{}, appshared.ErrCacheInvalidData
	}
}

// onlineMeetingSettingColumns encodes what a pending creation asked of the online meeting.
func onlineMeetingSettingColumns(setting domaincalendar.OnlineMeetingSetting) (string, sql.NullString) {
	switch provider, on := setting.Provider(); {
	case on:
		return settingOn, sql.NullString{String: provider.WireValue(), Valid: true}
	case setting.Kind() == domaincalendar.OnlineMeetingOff:
		return settingOff, sql.NullString{}
	default:
		return settingUnspecified, sql.NullString{}
	}
}

// decodeOnlineMeetingSetting fails closed with appshared.ErrCacheInvalidData
// for an unknown mode, a provider on a mode other than "on", or "on" without
// a recognized provider.
func decodeOnlineMeetingSetting(mode string, provider sql.NullString) (domaincalendar.OnlineMeetingSetting, error) {
	switch {
	case mode == settingUnspecified && !provider.Valid:
		return domaincalendar.OnlineMeetingSetting{}, nil
	case mode == settingOff && !provider.Valid:
		return domaincalendar.DisableOnlineMeeting(), nil
	case mode == settingOn && provider.Valid:
		parsed, ok := domaincalendar.ParseOnlineMeetingProvider(provider.String)
		if !ok {
			return domaincalendar.OnlineMeetingSetting{}, appshared.ErrCacheInvalidData
		}
		setting, err := domaincalendar.EnableOnlineMeeting(parsed)
		if err != nil {
			return domaincalendar.OnlineMeetingSetting{}, appshared.ErrCacheInvalidData
		}
		return setting, nil
	default:
		return domaincalendar.OnlineMeetingSetting{}, appshared.ErrCacheInvalidData
	}
}
