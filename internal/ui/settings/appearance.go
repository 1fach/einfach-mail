package settings

import (
	"sync"

	"github.com/egoist/mygo/ui"

	"einfach-mail/internal/ui/components"
	"einfach-mail/internal/ui/theme"
)

// ThemePreference selects how the application chooses light or dark colors.
type ThemePreference int

// Supported theme preferences.
const (
	// ThemeSystem follows the desktop window appearance.
	ThemeSystem ThemePreference = iota
	// ThemeLight forces the Fluent light theme.
	ThemeLight
	// ThemeDark forces the Fluent dark theme.
	ThemeDark
)

// String returns the user-facing label for the theme preference.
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

// Valid reports whether p is a defined theme preference.
func (p ThemePreference) Valid() bool {
	return p >= ThemeSystem && p <= ThemeDark
}

// IsDark reports whether the preference resolves to dark mode given systemDark.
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

// Appearance returns the theme appearance p asks for. An undefined preference
// follows the system.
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

// NotificationPreference selects what a new-mail desktop notification shows.
// Its zero value is private, so an unset preference never puts a sender or
// subject on a locked screen.
type NotificationPreference int

// Supported new-mail notification preferences.
const (
	// NotificationPrivate shows only that new mail arrived.
	NotificationPrivate NotificationPreference = iota
	// NotificationSenderAndSubject shows the sender and subject of one new message.
	NotificationSenderAndSubject
	// NotificationOff shows no notification.
	NotificationOff
)

// String returns the user-facing label for the notification preference.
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

// Valid reports whether p is a defined notification preference.
func (p NotificationPreference) Valid() bool { return p >= NotificationPrivate && p <= NotificationOff }

// AppearanceSettings holds the persisted workspace appearance and new-mail
// notification preferences. Its zero value uses System appearance, an opaque
// navigation pane and private notifications.
type AppearanceSettings struct {
	Theme          ThemePreference
	TranslucentNav bool
	Notifications  NotificationPreference
}

// SettingsStore loads and saves appearance settings. Implementations must be
// safe for use from the UI thread.
type SettingsStore interface {
	Load() (AppearanceSettings, error)
	Save(settings AppearanceSettings) error
}

// MemoryStore is an in-memory SettingsStore for tests and offline previews.
type MemoryStore struct {
	mu       sync.Mutex
	settings AppearanceSettings
	loadErr  error
	saveErr  error
	loads    int
	saves    int
}

// NewMemoryStore creates an in-memory store seeded with initial settings.
func NewMemoryStore(initial AppearanceSettings) *MemoryStore {
	return &MemoryStore{settings: initial}
}

// SetLoadError configures the error returned by Load.
func (m *MemoryStore) SetLoadError(err error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.loadErr = err
}

// SetSaveError configures the error returned by Save.
func (m *MemoryStore) SetSaveError(err error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.saveErr = err
}

// Loads reports how many times Load was called.
func (m *MemoryStore) Loads() int {
	m.mu.Lock()
	defer m.mu.Unlock()
	return m.loads
}

// Saves reports how many times Save was called.
func (m *MemoryStore) Saves() int {
	m.mu.Lock()
	defer m.mu.Unlock()
	return m.saves
}

// Load implements SettingsStore.
func (m *MemoryStore) Load() (AppearanceSettings, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.loads++
	if m.loadErr != nil {
		return AppearanceSettings{}, m.loadErr
	}
	return m.settings, nil
}

// Save implements SettingsStore.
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

// NoticeKind describes the active load or save status notice.
type NoticeKind int

// Supported appearance settings notices.
const (
	NoticeNone NoticeKind = iota
	NoticeLoadFailed
	NoticeSaveFailed
)

// Message returns the user-facing status text for n.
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

// Tone returns the InfoBar severity tone for n.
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

// Section identifies a page inside Settings.
type Section int

// Available Settings sections.
const (
	SectionAppearance Section = iota
	SectionExperimental
	SectionAccounts
	SectionNotifications
)

// Title returns the section's display title.
func (s Section) Title() string {
	switch s {
	case SectionAccounts:
		return "Accounts"
	case SectionExperimental:
		return "Experimental"
	case SectionNotifications:
		return "Notifications"
	case SectionAppearance:
		return "Appearance"
	default:
		return "Appearance"
	}
}

// Description returns the section's subtitle shown under the heading.
func (s Section) Description() string {
	switch s {
	case SectionAccounts:
		return "Connect and manage your active mail and calendar account."
	case SectionNotifications:
		return "Choose what Einfach Mail shows when new mail arrives."
	case SectionExperimental:
		return "Try features that are still in testing. They can change or go away in a later version."
	default:
		return "Choose how Einfach Mail displays its workspace."
	}
}

// State holds the active appearance settings, persistence store, open section,
// and any load/save failure notice. Every window of the application shares one
// State.
//
// Change the state on the main thread only. [State.Settings],
// [State.NotificationPreference] and [State.NotificationsSupported] are safe to
// call from any goroutine; the other readers are tracked, so a binding that
// calls one follows the state, and belong to the main thread.
type State struct {
	store            SettingsStore
	notice           NoticeKind
	section          ui.Signal[Section]
	onVibrancyChange func(enabled bool)
	// revision tells bindings that the settings, the notice or the
	// notification support changed.
	revision components.Revision

	// mu guards settings and notificationsUnavailable, which background
	// goroutines read while the UI thread changes them.
	mu                       sync.RWMutex
	settings                 AppearanceSettings
	notificationsUnavailable bool
}

// NewState loads settings from store. A nil store or failing Load keeps the
// defaults active for the session and records NoticeLoadFailed without
// overwriting stored data.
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

// SetVibrancyHandler registers a callback invoked whenever TranslucentNav
// changes so the host window can update its vibrancy options live.
func (s *State) SetVibrancyHandler(fn func(enabled bool)) {
	s.onVibrancyChange = fn
}

// Settings returns the active appearance settings.
func (s *State) Settings() AppearanceSettings {
	s.mu.RLock()
	defer s.mu.RUnlock()
	return s.settings
}

// tracked returns the settings and has the binding calling it follow them.
func (s *State) tracked() AppearanceSettings {
	s.revision.Follow()
	return s.Settings()
}

// Appearance returns the chosen theme appearance, tracked.
func (s *State) Appearance() theme.Appearance { return s.tracked().Theme.Appearance() }

// TranslucentNav reports whether translucent navigation is on, tracked.
func (s *State) TranslucentNav() bool { return s.tracked().TranslucentNav }

// NotificationPreference returns the active new-mail notification preference.
// It is safe to call from any goroutine.
func (s *State) NotificationPreference() NotificationPreference {
	return s.Settings().Notifications
}

// NotificationsSupported reports whether the desktop can show notifications.
// It is true until the host reports otherwise, and safe to call from any
// goroutine.
func (s *State) NotificationsSupported() bool {
	s.mu.RLock()
	defer s.mu.RUnlock()
	return !s.notificationsUnavailable
}

// SetNotificationsSupported records whether the desktop can show
// notifications. The preference stays editable either way.
func (s *State) SetNotificationsSupported(supported bool) {
	s.mu.Lock()
	s.notificationsUnavailable = !supported
	s.mu.Unlock()
	s.revision.Bump()
}

// Notice returns the current load or save notice, tracked.
func (s *State) Notice() NoticeKind {
	s.revision.Follow()
	return s.notice
}

// Section returns the currently selected Settings section, tracked.
func (s *State) Section() Section { return s.section.Get() }

// SetSection switches the active Settings section.
func (s *State) SetSection(section Section) { s.section.Set(section) }

// Change applies next for the current session and attempts to persist it.
// If saving fails, next stays active for the session and Notice is set to
// NoticeSaveFailed.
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

// ChangeTheme updates the theme preference and persists the change.
func (s *State) ChangeTheme(pref ThemePreference) bool {
	next := s.Settings()
	next.Theme = pref
	return s.Change(next)
}

// ChangeTranslucentNav updates the translucent navigation preference and
// persists the change.
func (s *State) ChangeTranslucentNav(enabled bool) bool {
	next := s.Settings()
	next.TranslucentNav = enabled
	return s.Change(next)
}

// ChangeNotifications updates the new-mail notification preference and
// persists the change.
func (s *State) ChangeNotifications(pref NotificationPreference) bool {
	next := s.Settings()
	next.Notifications = pref
	return s.Change(next)
}

// Install gives the window being made the theme and translucency of the
// settings, and has it follow them. Call it once, at the top of the root view
// of each window.
func (s *State) Install() { theme.Install(s.Appearance, s.TranslucentNav) }
