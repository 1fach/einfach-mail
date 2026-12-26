package settings

import (
	"sync"

	"github.com/egoist/mygo/ui"

	"einfach-mail/internal/ui/components"
	"einfach-mail/internal/ui/theme"
)

type ThemePreference int

const (
	ThemeSystem ThemePreference = iota
	ThemeLight
	ThemeDark
)

func (p ThemePreference) String() string {
	switch p {
	case ThemeSystem:
		return "System"
	case ThemeLight:
		return "Light"
	case ThemeDark:
		return "Dark"
	default:
		return "System"
	}
}

func (p ThemePreference) Valid() bool {
	return p >= ThemeSystem && p <= ThemeDark
}

func (p ThemePreference) IsDark(systemDark bool) bool {
	switch p {
	case ThemeLight:
		return false
	case ThemeDark:
		return true
	case ThemeSystem:
		return systemDark
	default:
		return systemDark
	}
}

// Appearance follows the system for an undefined preference.
func (p ThemePreference) Appearance() theme.Appearance {
	switch p {
	case ThemeLight:
		return theme.AppearanceLight
	case ThemeDark:
		return theme.AppearanceDark
	default:
		return theme.AppearanceSystem
	}
}

// NotificationPreference's zero value is private, so an unset preference never
// puts a sender or subject on a locked screen.
type NotificationPreference int

const (
	NotificationPrivate NotificationPreference = iota
	NotificationSenderAndSubject
	NotificationOff
)

func (p NotificationPreference) String() string {
	switch p {
	case NotificationSenderAndSubject:
		return "Sender and subject"
	case NotificationOff:
		return "Off"
	default:
		return "Private"
	}
}

func (p NotificationPreference) Valid() bool { return p >= NotificationPrivate && p <= NotificationOff }

// AppearanceSettings' zero value is the system theme, an opaque navigation pane
// and private notifications.
type AppearanceSettings struct {
	Theme          ThemePreference
	TranslucentNav bool
	Notifications  NotificationPreference
}

// SettingsStore implementations must be safe to use from the UI thread.
type SettingsStore interface {
	Load() (AppearanceSettings, error)
	Save(settings AppearanceSettings) error
}

type MemoryStore struct {
	mu       sync.Mutex
	settings AppearanceSettings
	loadErr  error
	saveErr  error
	loads    int
	saves    int
}

func NewMemoryStore(initial AppearanceSettings) *MemoryStore {
	return &MemoryStore{settings: initial}
}

func (m *MemoryStore) SetLoadError(err error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.loadErr = err
}

func (m *MemoryStore) SetSaveError(err error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.saveErr = err
}

func (m *MemoryStore) Loads() int {
	m.mu.Lock()
	defer m.mu.Unlock()
	return m.loads
}

func (m *MemoryStore) Saves() int {
	m.mu.Lock()
	defer m.mu.Unlock()
	return m.saves
}

func (m *MemoryStore) Load() (AppearanceSettings, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.loads++
	if m.loadErr != nil {
		return AppearanceSettings{}, m.loadErr
	}
	return m.settings, nil
}

func (m *MemoryStore) Save(settings AppearanceSettings) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.saves++
	if m.saveErr != nil {
		return m.saveErr
	}
	m.settings = settings
	return nil
}

type NoticeKind int

const (
	NoticeNone NoticeKind = iota
	NoticeLoadFailed
	NoticeSaveFailed
)

func (n NoticeKind) Message() string {
	switch n {
	case NoticeLoadFailed:
		return "The saved appearance settings could not be read. System appearance and an opaque navigation pane are active."
	case NoticeSaveFailed:
		return "The setting changed for this session, but Einfach Mail could not save it."
	default:
		return ""
	}
}

func (n NoticeKind) Tone() theme.Tone {
	switch n {
	case NoticeSaveFailed:
		return theme.ToneError
	case NoticeLoadFailed:
		return theme.ToneWarning
	default:
		return theme.ToneInfo
	}
}

type Section int

const (
	SectionAppearance Section = iota
	SectionExperimental
	SectionAccounts
	SectionNotifications
	SectionUpdates
)

func (s Section) Title() string {
	switch s {
	case SectionAccounts:
		return "Accounts"
	case SectionExperimental:
		return "Experimental"
	case SectionNotifications:
		return "Notifications"
	case SectionUpdates:
		return "Updates"
	case SectionAppearance:
		return "Appearance"
	default:
		return "Appearance"
	}
}

func (s Section) Description() string {
	switch s {
	case SectionAccounts:
		return "Connect and manage your active mail and calendar account."
	case SectionUpdates:
		return "Check the installed version and manage app updates."
	case SectionNotifications:
		return "Choose what Einfach Mail shows when new mail arrives."
	case SectionExperimental:
		return "Try features that are still in testing. They can change or go away in a later version."
	default:
		return "Choose how Einfach Mail displays its workspace."
	}
}

// State is shared by every window of the application. Change it on the main
// thread only. [State.Settings], [State.NotificationPreference] and
// [State.NotificationsSupported] are safe from any goroutine. The other readers
// are tracked, so a binding that calls one follows the state, and belong to the
// main thread.
type State struct {
	store            SettingsStore
	notice           NoticeKind
	section          ui.Signal[Section]
	onVibrancyChange func(enabled bool)
	revision         components.Revision

	// mu guards settings and notificationsUnavailable, which background
	// goroutines read while the UI thread changes them.
	mu                       sync.RWMutex
	settings                 AppearanceSettings
	notificationsUnavailable bool
}

// NewState keeps the defaults when store is nil or Load fails, records
// NoticeLoadFailed and does not overwrite stored data.
func NewState(store SettingsStore) *State {
	s := &State{store: store}
	if store == nil {
		s.notice = NoticeLoadFailed
		return s
	}
	loaded, err := store.Load()
	if err != nil || !loaded.Theme.Valid() || !loaded.Notifications.Valid() {
		s.notice = NoticeLoadFailed
		return s
	}
	s.settings = loaded
	return s
}

func (s *State) SetVibrancyHandler(fn func(enabled bool)) {
	s.onVibrancyChange = fn
}

func (s *State) Settings() AppearanceSettings {
	s.mu.RLock()
	defer s.mu.RUnlock()
	return s.settings
}

func (s *State) tracked() AppearanceSettings {
	s.revision.Follow()
	return s.Settings()
}

func (s *State) Appearance() theme.Appearance { return s.tracked().Theme.Appearance() }

func (s *State) TranslucentNav() bool { return s.tracked().TranslucentNav }

func (s *State) NotificationPreference() NotificationPreference {
	return s.Settings().Notifications
}

// NotificationsSupported is true until the host reports otherwise.
func (s *State) NotificationsSupported() bool {
	s.mu.RLock()
	defer s.mu.RUnlock()
	return !s.notificationsUnavailable
}

// SetNotificationsSupported leaves the preference editable either way.
func (s *State) SetNotificationsSupported(supported bool) {
	s.mu.Lock()
	s.notificationsUnavailable = !supported
	s.mu.Unlock()
	s.revision.Bump()
}

func (s *State) Notice() NoticeKind {
	s.revision.Follow()
	return s.notice
}

func (s *State) Section() Section { return s.section.Get() }

func (s *State) SetSection(section Section) { s.section.Set(section) }

// Change keeps next active for the session even if saving it fails, and then
// sets NoticeSaveFailed.
func (s *State) Change(next AppearanceSettings) bool {
	if !next.Theme.Valid() || !next.Notifications.Valid() {
		return false
	}
	current := s.Settings()
	if next == current && s.notice == NoticeNone {
		return false
	}
	prevTranslucent := current.TranslucentNav
	s.mu.Lock()
	s.settings = next
	s.mu.Unlock()
	if prevTranslucent != next.TranslucentNav && s.onVibrancyChange != nil {
		s.onVibrancyChange(next.TranslucentNav)
	}
	s.notice = NoticeNone
	if s.store == nil || s.store.Save(next) != nil {
		s.notice = NoticeSaveFailed
	}
	s.revision.Bump()
	return true
}

func (s *State) ChangeTheme(pref ThemePreference) bool {
	next := s.Settings()
	next.Theme = pref
	return s.Change(next)
}

func (s *State) ChangeTranslucentNav(enabled bool) bool {
	next := s.Settings()
	next.TranslucentNav = enabled
	return s.Change(next)
}

func (s *State) ChangeNotifications(pref NotificationPreference) bool {
	next := s.Settings()
	next.Notifications = pref
	return s.Change(next)
}

// Install has the window being made follow the theme and translucency of the
// settings. Call it once, at the top of each window's root view.
func (s *State) Install() { theme.Install(s.Appearance, s.TranslucentNav) }
