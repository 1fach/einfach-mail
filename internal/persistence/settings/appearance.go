// Package settings persists desktop UI appearance preferences in private XDG config storage.
package settings

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"
	"sync"
)

const (
	appDirName                 = "einfach-mail"
	preferencesFileName        = "preferences.json"
	maxAppearanceSettingsBytes = 1024
	privateDirPermissions      = 0o700
	privateFilePermissions     = 0o600
)

var (
	// ErrSettingsUnavailable reports that appearance settings storage could not be accessed.
	ErrSettingsUnavailable = errors.New("appearance settings storage unavailable")
	// ErrInvalidSettings reports malformed, unknown, or oversized appearance settings.
	ErrInvalidSettings = errors.New("invalid appearance settings")
)

// ThemeMode selects the desktop color theme.
type ThemeMode int

const (
	// ThemeSystem follows the desktop environment's light or dark preference.
	ThemeSystem ThemeMode = iota + 1
	// ThemeLight forces the light Fluent palette.
	ThemeLight
	// ThemeDark forces the dark Fluent palette.
	ThemeDark
)

// Valid reports whether m is a defined ThemeMode.
func (m ThemeMode) Valid() bool {
	return m == ThemeSystem || m == ThemeLight || m == ThemeDark
}

// String returns the canonical lowercase name of m.
func (m ThemeMode) String() string {
	switch m {
	case ThemeSystem:
		return "system"
	case ThemeLight:
		return "light"
	case ThemeDark:
		return "dark"
	default:
		return fmt.Sprintf("ThemeMode(%d)", int(m))
	}
}

// MarshalJSON encodes m as a lowercase JSON string.
func (m ThemeMode) MarshalJSON() ([]byte, error) {
	if !m.Valid() {
		return nil, ErrInvalidSettings
	}
	return json.Marshal(m.String())
}

// UnmarshalJSON decodes a lowercase JSON string into ThemeMode.
func (m *ThemeMode) UnmarshalJSON(data []byte) error {
	var raw string
	if err := json.Unmarshal(data, &raw); err != nil {
		return ErrInvalidSettings
	}
	switch raw {
	case "system":
		*m = ThemeSystem
	case "light":
		*m = ThemeLight
	case "dark":
		*m = ThemeDark
	default:
		return ErrInvalidSettings
	}
	return nil
}

// NotificationMode selects what a new-mail desktop notification shows. Its
// zero value is the private one, so a settings file that predates the field
// keeps the lock-screen-safe default.
type NotificationMode int

const (
	// NotificationPrivate shows only that new mail arrived.
	NotificationPrivate NotificationMode = iota
	// NotificationSenderAndSubject shows the sender and subject of one new message.
	NotificationSenderAndSubject
	// NotificationOff shows no notification.
	NotificationOff
)

// Valid reports whether m is a defined NotificationMode.
func (m NotificationMode) Valid() bool { return m >= NotificationPrivate && m <= NotificationOff }

// String returns the canonical name of m.
func (m NotificationMode) String() string {
	switch m {
	case NotificationPrivate:
		return "private"
	case NotificationSenderAndSubject:
		return "sender_and_subject"
	case NotificationOff:
		return "off"
	default:
		return fmt.Sprintf("NotificationMode(%d)", int(m))
	}
}

// MarshalJSON encodes m as its canonical JSON string.
func (m NotificationMode) MarshalJSON() ([]byte, error) {
	if !m.Valid() {
		return nil, ErrInvalidSettings
	}
	return json.Marshal(m.String())
}

// UnmarshalJSON decodes a canonical JSON string into NotificationMode.
func (m *NotificationMode) UnmarshalJSON(data []byte) error {
	var raw string
	if err := json.Unmarshal(data, &raw); err != nil {
		return ErrInvalidSettings
	}
	switch raw {
	case "private":
		*m = NotificationPrivate
	case "sender_and_subject":
		*m = NotificationSenderAndSubject
	case "off":
		*m = NotificationOff
	default:
		return ErrInvalidSettings
	}
	return nil
}

// AppearanceSettings holds the persisted desktop UI theme, navigation pane,
// and new-mail notification preferences.
type AppearanceSettings struct {
	Theme              ThemeMode        `json:"theme"`
	TranslucentNavPane bool             `json:"translucent_nav_pane"`
	Notifications      NotificationMode `json:"new_mail_notifications"`
}

// DefaultAppearanceSettings returns the default appearance settings (System theme, opaque nav pane).
func DefaultAppearanceSettings() AppearanceSettings {
	return AppearanceSettings{
		Theme:              ThemeSystem,
		TranslucentNavPane: false,
	}
}

// AppearanceSettingsStore persists AppearanceSettings as JSON under private 0700/0600 permissions.
type AppearanceSettingsStore struct {
	mu   sync.Mutex
	path string
}

// NewAppearanceSettingsStore resolves the default XDG config path for preferences.json.
func NewAppearanceSettingsStore() (*AppearanceSettingsStore, error) {
	path, err := resolvePreferencesPath()
	if err != nil {
		return nil, fmt.Errorf("%s: %w", err.Error(), ErrSettingsUnavailable)
	}
	return &AppearanceSettingsStore{path: path}, nil
}

// NewAppearanceSettingsStoreAtPath creates a store targeting path.
func NewAppearanceSettingsStoreAtPath(path string) (*AppearanceSettingsStore, error) {
	trimmed := strings.TrimSpace(path)
	if trimmed == "" || filepath.Base(trimmed) == "." || filepath.Dir(trimmed) == "" {
		return nil, fmt.Errorf("invalid preferences path: %w", ErrSettingsUnavailable)
	}
	return &AppearanceSettingsStore{path: trimmed}, nil
}

// Load reads the saved preferences. A missing file returns defaults without creating a file.
func (s *AppearanceSettingsStore) Load(ctx context.Context) (AppearanceSettings, error) {
	if ctx != nil && ctx.Err() != nil {
		return AppearanceSettings{}, fmt.Errorf("load appearance settings cancelled: %w", ErrSettingsUnavailable)
	}

	s.mu.Lock()
	defer s.mu.Unlock()

	file, err := os.Open(s.path)
	if errors.Is(err, os.ErrNotExist) {
		return DefaultAppearanceSettings(), nil
	}
	if err != nil {
		return AppearanceSettings{}, fmt.Errorf("open appearance settings: %w", ErrSettingsUnavailable)
	}
	defer func() { _ = file.Close() }()

	raw, err := io.ReadAll(io.LimitReader(file, maxAppearanceSettingsBytes+1))
	if err != nil {
		return AppearanceSettings{}, fmt.Errorf("read appearance settings: %w", ErrSettingsUnavailable)
	}
	if len(raw) > maxAppearanceSettingsBytes {
		return AppearanceSettings{}, ErrInvalidSettings
	}
	return decodeAppearanceSettings(raw)
}

// Save atomically persists settings with private 0700/0600 directory and file permissions.
func (s *AppearanceSettingsStore) Save(ctx context.Context, settings AppearanceSettings) error {
	if ctx != nil && ctx.Err() != nil {
		return fmt.Errorf("save appearance settings cancelled: %w", ErrSettingsUnavailable)
	}
	if !settings.Theme.Valid() || !settings.Notifications.Valid() {
		return ErrInvalidSettings
	}
	payload, err := json.MarshalIndent(settings, "", "  ")
	if err != nil {
		return fmt.Errorf("encode appearance settings: %w", ErrSettingsUnavailable)
	}
	payload = append(payload, '\n')
	if len(payload) > maxAppearanceSettingsBytes {
		return ErrInvalidSettings
	}

	s.mu.Lock()
	defer s.mu.Unlock()

	parent := filepath.Dir(s.path)
	if err := ensurePrivateDir(parent); err != nil {
		return err
	}
	if err := writePrivateFileAtomically(parent, s.path, payload); err != nil {
		return err
	}
	return syncDirectory(parent)
}

func resolvePreferencesPath() (string, error) {
	if xdg := strings.TrimSpace(os.Getenv("XDG_CONFIG_HOME")); xdg != "" && filepath.IsAbs(xdg) {
		return filepath.Join(xdg, appDirName, preferencesFileName), nil
	}
	configDir, err := os.UserConfigDir()
	if err == nil && strings.TrimSpace(configDir) != "" {
		return filepath.Join(configDir, appDirName, preferencesFileName), nil
	}
	return "", errors.New("resolve preferences directory")
}

func decodeAppearanceSettings(raw []byte) (AppearanceSettings, error) {
	var parsed AppearanceSettings
	dec := json.NewDecoder(bytes.NewReader(raw))
	dec.DisallowUnknownFields()
	if err := dec.Decode(&parsed); err != nil {
		return AppearanceSettings{}, fmt.Errorf("decode appearance settings: %w", ErrInvalidSettings)
	}
	var trailing any
	if err := dec.Decode(&trailing); !errors.Is(err, io.EOF) {
		return AppearanceSettings{}, fmt.Errorf("trailing data in appearance settings: %w", ErrInvalidSettings)
	}
	if !parsed.Theme.Valid() {
		return AppearanceSettings{}, ErrInvalidSettings
	}
	return parsed, nil
}

func ensurePrivateDir(dir string) error {
	if err := os.MkdirAll(dir, privateDirPermissions); err != nil {
		return fmt.Errorf("create private preferences directory: %w", ErrSettingsUnavailable)
	}
	if err := os.Chmod(dir, privateDirPermissions); err != nil {
		return fmt.Errorf("chmod private preferences directory: %w", ErrSettingsUnavailable)
	}
	return nil
}

func writePrivateFileAtomically(dir, targetPath string, content []byte) error {
	tmp, err := os.CreateTemp(dir, "preferences-*.tmp")
	if err != nil {
		return fmt.Errorf("create temp preferences file: %w", ErrSettingsUnavailable)
	}
	tmpPath := tmp.Name()
	cleanup := true
	defer func() {
		if cleanup {
			_ = os.Remove(tmpPath)
		}
	}()

	if err := tmp.Chmod(privateFilePermissions); err != nil {
		_ = tmp.Close()
		return fmt.Errorf("chmod temp preferences file: %w", ErrSettingsUnavailable)
	}
	if _, err := tmp.Write(content); err != nil {
		_ = tmp.Close()
		return fmt.Errorf("write temp preferences file: %w", ErrSettingsUnavailable)
	}
	if err := tmp.Sync(); err != nil {
		_ = tmp.Close()
		return fmt.Errorf("sync temp preferences file: %w", ErrSettingsUnavailable)
	}
	if err := tmp.Close(); err != nil {
		return fmt.Errorf("close temp preferences file: %w", ErrSettingsUnavailable)
	}
	if err := os.Rename(tmpPath, targetPath); err != nil {
		return fmt.Errorf("rename preferences file: %w", ErrSettingsUnavailable)
	}
	cleanup = false
	return nil
}

func syncDirectory(dir string) error {
	handle, err := os.Open(dir)
	if err != nil {
		return fmt.Errorf("open preferences directory for sync: %w", ErrSettingsUnavailable)
	}
	defer func() { _ = handle.Close() }()
	if err := handle.Sync(); err != nil {
		return fmt.Errorf("sync preferences directory: %w", ErrSettingsUnavailable)
	}
	return nil
}
