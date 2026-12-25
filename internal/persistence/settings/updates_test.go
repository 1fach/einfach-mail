package settings

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	appupdates "einfach-mail/internal/application/updates"
	domainshared "einfach-mail/internal/domain/shared"
	domainupdates "einfach-mail/internal/domain/updates"
)

func updateStoreForTest(t *testing.T) (*UpdatePreferencesStore, string) {
	t.Helper()
	path := filepath.Join(t.TempDir(), "einfach-mail", "updates.json")
	store, err := NewUpdatePreferencesStoreAtPath(path)
	if err != nil {
		t.Fatal(err)
	}
	return store, path
}

func TestUpdatePreferencesMissing(t *testing.T) {
	config := t.TempDir()
	t.Setenv("XDG_CONFIG_HOME", "  "+config+" \t")
	store, err := NewUpdatePreferencesStore()
	if err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(config, "einfach-mail", "updates.json")
	if store.path != path {
		t.Fatal("update preferences path does not use XDG_CONFIG_HOME")
	}
	got, err := store.Load(t.Context())
	if err != nil || got != domainupdates.DefaultPreferences() {
		t.Fatalf("Load = %+v, %v", got, err)
	}
	if _, err := os.Stat(filepath.Dir(path)); !errors.Is(err, os.ErrNotExist) {
		t.Fatal("loading defaults created configuration storage")
	}
}

func TestUpdatePreferencesRoundTrip(t *testing.T) {
	t.Parallel()
	store, path := updateStoreForTest(t)
	version, err := domainupdates.ParseVersion("v1.2.3")
	if err != nil {
		t.Fatal(err)
	}
	last := time.Date(2026, 12, 1, 1, 2, 3, 456, time.FixedZone("test", 3600))
	prefs := domainupdates.Preferences{
		SkippedVersion: domainshared.Some(version),
		LastCheckAt:    domainshared.Some(last),
	}
	if err := store.Save(t.Context(), prefs); err != nil {
		t.Fatal(err)
	}
	got, err := store.Load(t.Context())
	when, ok := got.LastCheckAt.Get()
	if err != nil || got.AutomaticChecks || got.SkippedVersion != prefs.SkippedVersion || !ok || when != last.UTC() {
		t.Fatalf("Load = %+v, %v", got, err)
	}
	for name, mode := range map[string]os.FileMode{path: 0o600, filepath.Dir(path): 0o700} {
		info, err := os.Stat(name)
		if err != nil {
			t.Fatal(err)
		}
		if info.Mode().Perm() != mode {
			t.Errorf("permission = %o, want %o", info.Mode().Perm(), mode)
		}
	}

	if err := store.Save(t.Context(), domainupdates.DefaultPreferences()); err != nil {
		t.Fatal(err)
	}
	got, err = store.Load(t.Context())
	if err != nil || got != domainupdates.DefaultPreferences() {
		t.Fatalf("Load after replacing = %+v, %v", got, err)
	}
	entries, err := os.ReadDir(filepath.Dir(path))
	if err != nil || len(entries) != 1 {
		t.Fatalf("unexpected files after save: %v, %v", entries, err)
	}
}

func TestUpdatePreferencesInvalid(t *testing.T) {
	t.Parallel()
	for _, tt := range []struct{ name, content string }{
		{"syntax", `{"automatic_checks":`},
		{"unknown field", `{"private_value": "example"}`},
		{"duplicate field", `{"automatic_checks":true,"automatic_checks":false}`},
		{"case-folded duplicate", `{"automatic_checks":false,"AUTOMATIC_CHECKS":true}`},
		{"case-folded field", `{"AUTOMATIC_CHECKS":true}`},
		{"invalid version", `{"skipped_version":"file/name"}`},
		{"empty version", `{"skipped_version":""}`},
		{"invalid time", `{"last_check_at":"never"}`},
		{"non-UTC time", `{"last_check_at":"2026-01-02T03:04:05+01:00"}`},
		{"trailing data", `{} {}`},
		{"null object", `null`},
		{"null field", `{"automatic_checks":null}`},
		{"invalid UTF-8", "{\xff}"},
		{"oversized", `{}` + strings.Repeat(" ", maxUpdateSettingsBytes-1)},
	} {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			store, path := updateStoreForTest(t)
			if err := os.Mkdir(filepath.Dir(path), 0o700); err != nil {
				t.Fatal(err)
			}
			if err := os.WriteFile(path, []byte(tt.content), 0o600); err != nil {
				t.Fatal(err)
			}
			if _, err := store.Load(t.Context()); err != appupdates.ErrPreferencesUnavailable {
				t.Errorf("Load error = %v", err)
			}
		})
	}
}

func TestUpdatePreferencesCancellation(t *testing.T) {
	t.Parallel()
	store, path := updateStoreForTest(t)
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	if _, err := store.Load(ctx); !errors.Is(err, context.Canceled) {
		t.Errorf("Load error = %v", err)
	}
	if err := store.Save(ctx, domainupdates.DefaultPreferences()); !errors.Is(err, context.Canceled) {
		t.Errorf("Save error = %v", err)
	}
	if _, err := os.Stat(filepath.Dir(path)); !errors.Is(err, os.ErrNotExist) {
		t.Fatal("cancelled save created configuration storage")
	}
}

func TestUpdatePreferencesRejectsSymlinkDirectory(t *testing.T) {
	t.Parallel()
	store, path := updateStoreForTest(t)
	target := t.TempDir()
	if err := os.Chmod(target, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(target, filepath.Dir(path)); err != nil {
		t.Fatal(err)
	}
	requireUpdatePreferencesRejected(t, store)
	info, err := os.Stat(target)
	if err != nil {
		t.Fatal(err)
	}
	if info.Mode().Perm() != 0o755 {
		t.Errorf("target directory mode = %o", info.Mode().Perm())
	}
	if _, err := os.Stat(filepath.Join(target, "updates.json")); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("unexpected settings in symlink target: %v", err)
	}
}

func TestUpdatePreferencesRejectsSymlinkFile(t *testing.T) {
	t.Parallel()
	store, path := updateStoreForTest(t)
	if err := os.Mkdir(filepath.Dir(path), 0o700); err != nil {
		t.Fatal(err)
	}
	target := filepath.Join(t.TempDir(), "target.json")
	if err := os.WriteFile(target, []byte(`{"automatic_checks":false}`), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(target, path); err != nil {
		t.Fatal(err)
	}
	requireUpdatePreferencesRejected(t, store)
	if got, err := os.Readlink(path); err != nil || got != target {
		t.Fatalf("symlink was replaced: %v", err)
	}
	if got, err := os.ReadFile(target); err != nil || string(got) != `{"automatic_checks":false}` {
		t.Fatalf("symlink target changed: %v", err)
	}
}

func requireUpdatePreferencesRejected(t *testing.T, store *UpdatePreferencesStore) {
	t.Helper()
	if _, err := store.Load(t.Context()); !errors.Is(err, appupdates.ErrPreferencesUnavailable) {
		t.Errorf("Load error = %v", err)
	}
	if err := store.Save(t.Context(), domainupdates.DefaultPreferences()); !errors.Is(err, appupdates.ErrPreferencesUnavailable) {
		t.Errorf("Save error = %v", err)
	}
}
