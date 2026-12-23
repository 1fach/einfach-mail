package app

import (
	"fmt"
	"strconv"
	"strings"
	"time"

	uisettings "einfach-mail/internal/ui/settings"
	"einfach-mail/internal/ui/workspace"
)

const (
	envPreviewScenario    = "EINFACH_MAIL_UI_PREVIEW_SCENARIO"
	envPreviewDestination = "EINFACH_MAIL_UI_PREVIEW_DESTINATION"
	envPreviewAppearance  = "EINFACH_MAIL_UI_PREVIEW_APPEARANCE"
	envPreviewNavSurface  = "EINFACH_MAIL_UI_PREVIEW_NAV_SURFACE"
	envPreviewWindowSize  = "EINFACH_MAIL_UI_PREVIEW_WINDOW_SIZE"
)

type previewConfig struct {
	Enabled            bool
	Scenario           workspace.PreviewScenario
	InitialDestination workspace.Destination
	InitialSettings    uisettings.AppearanceSettings
	HasWindowSize      bool
	WindowWidth        int
	WindowHeight       int
	// Now seeds the preview mail relative to it. Zero means the current time.
	Now time.Time
}

func parsePreviewConfig(lookup func(string) (string, bool)) (previewConfig, error) {
	scenarioVal, ok := lookup(envPreviewScenario)
	if !ok || strings.TrimSpace(scenarioVal) == "" {
		return previewConfig{}, nil
	}
	scenario, err := parsePreviewScenario(strings.TrimSpace(scenarioVal))
	if err != nil {
		return previewConfig{}, err
	}

	destVal, _ := lookup(envPreviewDestination)
	dest, err := parsePreviewDestination(strings.TrimSpace(destVal))
	if err != nil {
		return previewConfig{}, err
	}

	appearanceVal, _ := lookup(envPreviewAppearance)
	themePref, err := parsePreviewAppearance(strings.TrimSpace(appearanceVal))
	if err != nil {
		return previewConfig{}, err
	}

	surfaceVal, _ := lookup(envPreviewNavSurface)
	translucent, err := parsePreviewNavSurface(strings.TrimSpace(surfaceVal))
	if err != nil {
		return previewConfig{}, err
	}

	cfg := previewConfig{
		Enabled:            true,
		Scenario:           scenario,
		InitialDestination: dest,
		InitialSettings: uisettings.AppearanceSettings{
			Theme:          themePref,
			TranslucentNav: translucent,
		},
	}

	if sizeVal, ok := lookup(envPreviewWindowSize); ok && strings.TrimSpace(sizeVal) != "" {
		w, h, err := parsePreviewWindowSize(strings.TrimSpace(sizeVal))
		if err != nil {
			return previewConfig{}, err
		}
		cfg.HasWindowSize = true
		cfg.WindowWidth = w
		cfg.WindowHeight = h
	}
	return cfg, nil
}

func parsePreviewScenario(raw string) (workspace.PreviewScenario, error) {
	switch raw {
	case "standard":
		return workspace.PreviewStandard, nil
	case "full-access":
		return workspace.PreviewFullAccess, nil
	case "disconnected":
		return workspace.PreviewDisconnected, nil
	case "exchange-form":
		return workspace.PreviewExchangeForm, nil
	case "mail-sync-recovery":
		return workspace.PreviewMailSyncRecovery, nil
	default:
		return 0, fmt.Errorf("unsupported %s value %q", envPreviewScenario, raw)
	}
}

func parsePreviewDestination(raw string) (workspace.Destination, error) {
	switch raw {
	case "", "settings":
		return workspace.DestinationSettings, nil
	case "mail":
		return workspace.DestinationMail, nil
	case "calendar":
		return workspace.DestinationCalendar, nil
	case "address-book", "contacts":
		return workspace.DestinationAddressBook, nil
	default:
		return 0, fmt.Errorf("unsupported %s value %q", envPreviewDestination, raw)
	}
}

func parsePreviewAppearance(raw string) (uisettings.ThemePreference, error) {
	switch raw {
	case "", "system":
		return uisettings.ThemeSystem, nil
	case "light":
		return uisettings.ThemeLight, nil
	case "dark":
		return uisettings.ThemeDark, nil
	default:
		return 0, fmt.Errorf("unsupported %s value %q", envPreviewAppearance, raw)
	}
}

func parsePreviewNavSurface(raw string) (bool, error) {
	switch raw {
	case "", "opaque":
		return false, nil
	case "translucent":
		return true, nil
	default:
		return false, fmt.Errorf("unsupported %s value %q", envPreviewNavSurface, raw)
	}
}

func parsePreviewWindowSize(raw string) (int, int, error) {
	wStr, hStr, ok := strings.Cut(strings.ToLower(raw), "x")
	if !ok {
		return 0, 0, fmt.Errorf("%s must use WxH format, got %q", envPreviewWindowSize, raw)
	}
	w, wErr := strconv.Atoi(strings.TrimSpace(wStr))
	h, hErr := strconv.Atoi(strings.TrimSpace(hStr))
	if wErr != nil || hErr != nil || w <= 0 || h <= 0 {
		return 0, 0, fmt.Errorf("%s must contain positive integers, got %q", envPreviewWindowSize, raw)
	}
	return w, h, nil
}
