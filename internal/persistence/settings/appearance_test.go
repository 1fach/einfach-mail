package settings_test

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"

	"einfach-mail/internal/persistence/settings"
)

func TestAppearanceSettingsStoreMissingDefaultsAndRoundTrip(t *testing.T) {
	t.Parallel()

	ctx := context.Background()
	dir := t.TempDir()
	if err := os.Chmod(dir, 0o755); err != nil {
		t.Fatalf("Chmod failed: %v", err)
	}
	prefPath := filepath.Join(dir, "config", "preferences.json")
	store, err := settings.NewAppearanceSettingsStoreAtPath(prefPath)
	if err != nil {
		t.Fatalf("NewAppearanceSettingsStoreAtPath failed: %v", err)
	}

	// Missing file returns defaults without creating a file.
	loaded, err := store.Load(ctx)
	if err != nil {
		t.Fatalf("Load missing failed: %v", err)
	}
	if loaded != settings.DefaultAppearanceSettings() {
		t.Fatalf("loaded = %+v, want default %+v", loaded, settings.DefaultAppearanceSettings())
	}
	if _, err := os.Stat(prefPath); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("Load created missing preferences file: err=%v", err)
	}

	// Round-trip every ThemeMode and TranslucentNavPane combination with 0700/0600 permissions.
	for _, theme := range []settings.ThemeMode{settings.ThemeSystem, settings.ThemeLight, settings.ThemeDark} {
		for _, translucent := range []bool{false, true} {
			want := settings.AppearanceSettings{
				Theme:              theme,
				TranslucentNavPane: translucent,
			}
			if err := store.Save(ctx, want); err != nil {
				t.Fatalf("Save(%+v) failed: %v", want, err)
			}
			got, err := store.Load(ctx)
			if err != nil {
				t.Fatalf("Load(%+v) failed: %v", want, err)
			}
			if got != want {
				t.Fatalf("Load() = %+v, want %+v", got, want)
			}
			dirInfo, err := os.Stat(filepath.Dir(prefPath))
			if err != nil || dirInfo.Mode().Perm() != 0o700 {
				t.Fatalf("dir perm = %v, err = %v; want 0700", dirInfo.Mode().Perm(), err)
			}
			fileInfo, err := os.Stat(prefPath)
			if err != nil || fileInfo.Mode().Perm() != 0o600 {
				t.Fatalf("file perm = %v, err = %v; want 0600", fileInfo.Mode().Perm(), err)
			}
		}
	}
}

func TestAppearanceSettingsStorePartialAndInvalidFiles(t *testing.T) {
	t.Parallel()

	ctx := context.Background()

	// Partial JSON omitting translucent_nav_pane defaults it to false.
	partialPath := filepath.Join(t.TempDir(), "preferences.json")
	if err := os.WriteFile(partialPath, []byte(`{"theme":"dark"}`), 0o600); err != nil {
		t.Fatal(err)
	}
	partialStore, err := settings.NewAppearanceSettingsStoreAtPath(partialPath)
	if err != nil {
		t.Fatal(err)
	}
	got, err := partialStore.Load(ctx)
	if err != nil {
		t.Fatalf("Load partial failed: %v", err)
	}
	if got.Theme != settings.ThemeDark || got.TranslucentNavPane {
		t.Fatalf("Load partial = %+v, want Dark + opaque", got)
	}

	invalidCases := []struct {
		name    string
		content []byte
	}{
		{"invalid json", []byte("not json")},
		{"unknown field", []byte(`{"theme":"dark","extra":true}`)},
		{"unknown theme", []byte(`{"theme":"neon"}`)},
		{"trailing token", []byte(`{"theme":"light"}{}`)},
		{"oversized", append([]byte(`{"theme":"dark"}`), make([]byte, 1025)...)},
	}

	for _, tc := range invalidCases {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			path := filepath.Join(t.TempDir(), "preferences.json")
			if err := os.WriteFile(path, tc.content, 0o600); err != nil {
				t.Fatal(err)
			}
			s, err := settings.NewAppearanceSettingsStoreAtPath(path)
			if err != nil {
				t.Fatal(err)
			}
			if _, err := s.Load(ctx); !errors.Is(err, settings.ErrInvalidSettings) {
				t.Fatalf("Load(%s) = %v, want ErrInvalidSettings", tc.name, err)
			}
			// Existing invalid file must remain untouched for manual recovery.
			preserved, err := os.ReadFile(path)
			if err != nil || string(preserved) != string(tc.content) {
				t.Fatalf("invalid file was modified or unreadable: err=%v", err)
			}
		})
	}
}

func TestAppearanceSettingsStoreXDGAndConcurrency(t *testing.T) {
	xdgDir := t.TempDir()
	t.Setenv("XDG_CONFIG_HOME", xdgDir)

	store, err := settings.NewAppearanceSettingsStore()
	if err != nil {
		t.Fatalf("NewAppearanceSettingsStore failed: %v", err)
	}
	ctx := context.Background()
	want := settings.AppearanceSettings{
		Theme:              settings.ThemeDark,
		TranslucentNavPane: true,
	}

	var wg sync.WaitGroup
	for range 8 {
		wg.Add(1)
		go func() {
			defer wg.Done()
			if err := store.Save(ctx, want); err != nil {
				t.Errorf("concurrent Save failed: %v", err)
			}
			if _, err := store.Load(ctx); err != nil {
				t.Errorf("concurrent Load failed: %v", err)
			}
		}()
	}
	wg.Wait()

	expectedPath := filepath.Join(xdgDir, "einfach-mail", "preferences.json")
	if _, err := os.Stat(expectedPath); err != nil {
		t.Fatalf("expected XDG preferences file at %q: %v", expectedPath, err)
	}
}

func TestNotificationModeZeroValueIsPrivate(t *testing.T) {
	t.Parallel()
	var zero settings.NotificationMode
	if zero != settings.NotificationPrivate {
		t.Fatalf("zero NotificationMode = %v, want private", zero)
	}
	if got := settings.DefaultAppearanceSettings().Notifications; got != settings.NotificationPrivate {
		t.Fatalf("default Notifications = %v, want private", got)
	}
}

func TestAppearanceSettingsStoreRoundTripsEveryNotificationMode(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	path := filepath.Join(t.TempDir(), "preferences.json")
	store, err := settings.NewAppearanceSettingsStoreAtPath(path)
	if err != nil {
		t.Fatal(err)
	}
	modes := map[settings.NotificationMode]string{
		settings.NotificationPrivate:          "private",
		settings.NotificationSenderAndSubject: "sender_and_subject",
		settings.NotificationOff:              "off",
	}
	for mode, name := range modes {
		want := settings.AppearanceSettings{Theme: settings.ThemeDark, TranslucentNavPane: true, Notifications: mode}
		if err := store.Save(ctx, want); err != nil {
			t.Fatalf("Save(%v) failed: %v", name, err)
		}
		raw, err := os.ReadFile(path)
		if err != nil || !strings.Contains(string(raw), `"new_mail_notifications": "`+name+`"`) {
			t.Fatalf("saved file = %q (err %v), want new_mail_notifications %q", raw, err, name)
		}
		got, err := store.Load(ctx)
		if err != nil || got != want {
			t.Fatalf("Load() = %+v, %v; want %+v", got, err, want)
		}
	}
}

func TestAppearanceSettingsStoreLegacyFileDefaultsToPrivateNotifications(t *testing.T) {
	t.Parallel()
	path := filepath.Join(t.TempDir(), "preferences.json")
	if err := os.WriteFile(path, []byte(`{"theme":"light","translucent_nav_pane":true}`), 0o600); err != nil {
		t.Fatal(err)
	}
	store, err := settings.NewAppearanceSettingsStoreAtPath(path)
	if err != nil {
		t.Fatal(err)
	}
	got, err := store.Load(context.Background())
	if err != nil {
		t.Fatalf("Load legacy failed: %v", err)
	}
	if want := (settings.AppearanceSettings{Theme: settings.ThemeLight, TranslucentNavPane: true}); got != want {
		t.Fatalf("Load legacy = %+v, want %+v", got, want)
	}
}

func TestAppearanceSettingsStoreRejectsInvalidNotificationMode(t *testing.T) {
	t.Parallel()
	for name, content := range map[string]string{
		"unknown name": `{"theme":"dark","new_mail_notifications":"loud"}`,
		"number":       `{"theme":"dark","new_mail_notifications":1}`,
		"null":         `{"theme":"dark","new_mail_notifications":null}`,
		"wrong case":   `{"theme":"dark","new_mail_notifications":"Off"}`,
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			path := filepath.Join(t.TempDir(), "preferences.json")
			if err := os.WriteFile(path, []byte(content), 0o600); err != nil {
				t.Fatal(err)
			}
			store, err := settings.NewAppearanceSettingsStoreAtPath(path)
			if err != nil {
				t.Fatal(err)
			}
			if _, err := store.Load(context.Background()); !errors.Is(err, settings.ErrInvalidSettings) {
				t.Fatalf("Load() = %v, want ErrInvalidSettings", err)
			}
		})
	}
	path := filepath.Join(t.TempDir(), "preferences.json")
	store, err := settings.NewAppearanceSettingsStoreAtPath(path)
	if err != nil {
		t.Fatal(err)
	}
	bad := settings.AppearanceSettings{Theme: settings.ThemeDark, Notifications: settings.NotificationMode(9)}
	if err := store.Save(context.Background(), bad); !errors.Is(err, settings.ErrInvalidSettings) {
		t.Fatalf("Save(invalid mode) = %v, want ErrInvalidSettings", err)
	}
	if _, err := os.Stat(path); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("invalid save created a file: %v", err)
	}
}

func TestAppearanceSettingsFileStaysUnderSizeLimit(t *testing.T) {
	t.Parallel()
	path := filepath.Join(t.TempDir(), "preferences.json")
	store, err := settings.NewAppearanceSettingsStoreAtPath(path)
	if err != nil {
		t.Fatal(err)
	}
	longest := settings.AppearanceSettings{Theme: settings.ThemeSystem, TranslucentNavPane: true, Notifications: settings.NotificationSenderAndSubject}
	if err := store.Save(context.Background(), longest); err != nil {
		t.Fatalf("Save(longest) failed: %v", err)
	}
}
