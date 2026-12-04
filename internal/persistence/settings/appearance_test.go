package settings_test

import (
	"context"
	"errors"
	"os"
	"path/filepath"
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
