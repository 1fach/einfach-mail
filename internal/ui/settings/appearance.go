package settings

import (
	"sync"

	"github.com/egoist/mygo/ui"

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

// Apply installs the Fluent theme matching p and translucent onto c, returning
// the active palette. Call it at the top of the root view on every build pass.
func (p ThemePreference) Apply(c *ui.Context, translucent bool) theme.Palette {
	switch p {
	case ThemeLight:
		c.SetTheme(theme.Light().UITheme())
	case ThemeDark:
		c.SetTheme(theme.Dark().UITheme())
	case ThemeSystem:
	}
	return theme.Install(c, translucent)
}

// AppearanceSettings holds the persisted workspace appearance preferences.
// Its zero value uses System appearance with an opaque navigation pane.
type AppearanceSettings struct {
	Theme          ThemePreference
	TranslucentNav bool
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
)

// Title returns the section's display title.
func (s Section) Title() string {
	switch s {
	case SectionAccounts:
		return "Accounts"
	case SectionExperimental:
		return "Experimental"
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
	case SectionExperimental:
		return "Try features that are still in testing. They can change or go away in a later version."
	default:
		return "Choose how Einfach Mail displays its workspace."
	}
}

// State holds the active appearance settings, persistence store, open section,
// and any load/save failure notice.
type State struct {
	store            SettingsStore
	settings         AppearanceSettings
	notice           NoticeKind
	section          Section
	onVibrancyChange func(enabled bool)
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
	if err != nil || !loaded.Theme.Valid() {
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
func (s *State) Settings() AppearanceSettings { return s.settings }

// Notice returns the current load or save notice.
func (s *State) Notice() NoticeKind { return s.notice }

// Section returns the currently selected Settings section.
func (s *State) Section() Section { return s.section }

// SetSection switches the active Settings section.
func (s *State) SetSection(section Section) { s.section = section }

// Change applies next for the current session and attempts to persist it.
// If saving fails, next stays active for the session and Notice is set to
// NoticeSaveFailed.
func (s *State) Change(next AppearanceSettings) bool {
	if !next.Theme.Valid() {
		return false
	}
	if next == s.settings && s.notice == NoticeNone {
		return false
	}
	prevTranslucent := s.settings.TranslucentNav
	s.settings = next
	if prevTranslucent != next.TranslucentNav && s.onVibrancyChange != nil {
		s.onVibrancyChange(next.TranslucentNav)
	}
	if s.store == nil || s.store.Save(next) != nil {
		s.notice = NoticeSaveFailed
		return true
	}
	s.notice = NoticeNone
	return true
}

// ChangeTheme updates the theme preference and persists the change.
func (s *State) ChangeTheme(pref ThemePreference) bool {
	next := s.settings
	next.Theme = pref
	return s.Change(next)
}

// ChangeTranslucentNav updates the translucent navigation preference and
// persists the change.
func (s *State) ChangeTranslucentNav(enabled bool) bool {
	next := s.settings
	next.TranslucentNav = enabled
	return s.Change(next)
}

// Apply installs the active theme and translucency settings onto c.
func (s *State) Apply(c *ui.Context) theme.Palette {
	return s.settings.Theme.Apply(c, s.settings.TranslucentNav)
}
