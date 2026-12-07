package main

import (
	"context"
	"time"

	persistsettings "einfach-mail/internal/persistence/settings"
	uisettings "einfach-mail/internal/ui/settings"
)

const settingsIOTimeout = 5 * time.Second

// appearanceSettingsAdapter adapts the XDG JSON AppearanceSettingsStore (or a
// failing fallback when XDG storage is unavailable) to uisettings.SettingsStore.
type appearanceSettingsAdapter struct {
	store   *persistsettings.AppearanceSettingsStore
	initErr error
}

func newAppearanceSettingsAdapter(overridePath string) uisettings.SettingsStore {
	var (
		store *persistsettings.AppearanceSettingsStore
		err   error
	)
	if overridePath != "" {
		store, err = persistsettings.NewAppearanceSettingsStoreAtPath(overridePath)
	} else {
		store, err = persistsettings.NewAppearanceSettingsStore()
	}
	return &appearanceSettingsAdapter{
		store:   store,
		initErr: err,
	}
}

func (a *appearanceSettingsAdapter) Load() (uisettings.AppearanceSettings, error) {
	if a.initErr != nil {
		return uisettings.AppearanceSettings{}, a.initErr
	}
	ctx, cancel := context.WithTimeout(context.Background(), settingsIOTimeout)
	defer cancel()
	stored, err := a.store.Load(ctx)
	if err != nil {
		return uisettings.AppearanceSettings{}, err
	}
	return uisettings.AppearanceSettings{
		Theme:          toUIThemePreference(stored.Theme),
		TranslucentNav: stored.TranslucentNavPane,
		Notifications:  toUINotificationPreference(stored.Notifications),
	}, nil
}

func (a *appearanceSettingsAdapter) Save(settings uisettings.AppearanceSettings) error {
	if a.initErr != nil {
		return a.initErr
	}
	ctx, cancel := context.WithTimeout(context.Background(), settingsIOTimeout)
	defer cancel()
	return a.store.Save(ctx, persistsettings.AppearanceSettings{
		Theme:              toPersistThemeMode(settings.Theme),
		TranslucentNavPane: settings.TranslucentNav,
		Notifications:      toPersistNotificationMode(settings.Notifications),
	})
}

func toUIThemePreference(mode persistsettings.ThemeMode) uisettings.ThemePreference {
	switch mode {
	case persistsettings.ThemeLight:
		return uisettings.ThemeLight
	case persistsettings.ThemeDark:
		return uisettings.ThemeDark
	default:
		return uisettings.ThemeSystem
	}
}

func toPersistThemeMode(pref uisettings.ThemePreference) persistsettings.ThemeMode {
	switch pref {
	case uisettings.ThemeLight:
		return persistsettings.ThemeLight
	case uisettings.ThemeDark:
		return persistsettings.ThemeDark
	default:
		return persistsettings.ThemeSystem
	}
}

func toUINotificationPreference(mode persistsettings.NotificationMode) uisettings.NotificationPreference {
	switch mode {
	case persistsettings.NotificationSenderAndSubject:
		return uisettings.NotificationSenderAndSubject
	case persistsettings.NotificationOff:
		return uisettings.NotificationOff
	default:
		return uisettings.NotificationPrivate
	}
}

func toPersistNotificationMode(pref uisettings.NotificationPreference) persistsettings.NotificationMode {
	switch pref {
	case uisettings.NotificationSenderAndSubject:
		return persistsettings.NotificationSenderAndSubject
	case uisettings.NotificationOff:
		return persistsettings.NotificationOff
	default:
		return persistsettings.NotificationPrivate
	}
}
