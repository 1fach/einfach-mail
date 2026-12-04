package account_test

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"

	appaccount "einfach-mail/internal/application/account"
	"einfach-mail/internal/domain/shared/redacttest"
	persistaccount "einfach-mail/internal/persistence/account"
)

func TestExchangeEwsSettingsStoreSaveLoadDeleteAndPermissions(t *testing.T) {
	t.Parallel()

	ctx := context.Background()
	dir := t.TempDir()
	if err := os.Chmod(dir, 0o755); err != nil {
		t.Fatalf("Chmod failed: %v", err)
	}
	settingsPath := filepath.Join(dir, "nested", "exchange-ews.json")
	store, err := persistaccount.NewExchangeEwsAccountSettingsStoreAtPath(settingsPath)
	if err != nil {
		t.Fatalf("NewExchangeEwsAccountSettingsStoreAtPath failed: %v", err)
	}

	// Absent file returns (zero, false, nil) without creating file.
	if _, found, err := store.LoadEwsSettings(ctx); err != nil || found {
		t.Fatalf("initial LoadEwsSettings = (%v, %v), want (false, nil)", found, err)
	}

	schemes := []struct {
		scheme   appaccount.EwsAuthScheme
		username string
	}{
		{appaccount.EwsAuthAutomatic, `EXAMPLE\ada`},
		{appaccount.EwsAuthNTLM, `EXAMPLE\ada`},
		{appaccount.EwsAuthNegotiate, "ada@example.test"},
		{appaccount.EwsAuthBasic, "ada"},
		{appaccount.EwsAuthBearer, ""},
	}

	for _, tc := range schemes {
		settings, err := appaccount.NewExchangeEwsAccountSettings(
			"https://mail.example.test/EWS/Exchange.asmx",
			"ada@example.test",
			tc.username,
			tc.scheme,
		)
		if err != nil {
			t.Fatalf("NewExchangeEwsAccountSettings(%v) failed: %v", tc.scheme, err)
		}
		if err := store.SaveEwsSettings(ctx, settings); err != nil {
			t.Fatalf("SaveEwsSettings(%v) failed: %v", tc.scheme, err)
		}

		loaded, found, err := store.LoadEwsSettings(ctx)
		if err != nil || !found {
			t.Fatalf("LoadEwsSettings(%v) = (%v, %v), want found", tc.scheme, found, err)
		}
		if loaded.AuthScheme() != tc.scheme ||
			loaded.Endpoint() != settings.Endpoint() ||
			loaded.MailboxAddress() != settings.MailboxAddress() ||
			loaded.Username() != settings.Username() {
			t.Fatalf("loaded mismatch for %v", tc.scheme)
		}

		// Verify 0700 directory, 0600 file, and zero secrets in persisted JSON.
		dirInfo, err := os.Stat(filepath.Dir(settingsPath))
		if err != nil || dirInfo.Mode().Perm() != 0o700 {
			t.Fatalf("dir perm = %v, err = %v; want 0700", dirInfo.Mode().Perm(), err)
		}
		fileInfo, err := os.Stat(settingsPath)
		if err != nil || fileInfo.Mode().Perm() != 0o600 {
			t.Fatalf("file perm = %v, err = %v; want 0600", fileInfo.Mode().Perm(), err)
		}
		raw, err := os.ReadFile(settingsPath)
		if err != nil {
			t.Fatalf("ReadFile failed: %v", err)
		}
		lower := strings.ToLower(string(raw))
		if strings.Contains(lower, "password") || strings.Contains(lower, "token") {
			t.Fatalf("settings file contains unexpected secret field: %s", string(raw))
		}
	}

	redacttest.AssertHides(t, store, "exchange-ews.json", dir)

	// Delete is idempotent.
	if err := store.DeleteEwsSettings(ctx); err != nil {
		t.Fatalf("DeleteEwsSettings failed: %v", err)
	}
	if err := store.DeleteEwsSettings(ctx); err != nil {
		t.Fatalf("second DeleteEwsSettings failed: %v", err)
	}
	if _, found, err := store.LoadEwsSettings(ctx); err != nil || found {
		t.Fatalf("LoadEwsSettings after delete = (%v, %v), want (false, nil)", found, err)
	}
}

func TestExchangeEwsSettingsStoreRejectsMalformedAndOversizedFiles(t *testing.T) {
	t.Parallel()

	ctx := context.Background()
	cases := []struct {
		name    string
		content []byte
	}{
		{"invalid json", []byte("not json")},
		{"wrong version", []byte(`{"version":2,"auth_scheme":"ntlm","endpoint":"https://mail.example.test/EWS","mailbox_address":"ada@example.test","username":"ada"}`)},
		{"unknown field", []byte(`{"version":1,"auth_scheme":"ntlm","endpoint":"https://mail.example.test/EWS","mailbox_address":"ada@example.test","username":"ada","password":"secret"}`)},
		{"trailing data", []byte(`{"version":1,"auth_scheme":"ntlm","endpoint":"https://mail.example.test/EWS","mailbox_address":"ada@example.test","username":"ada"}{}`)},
		{"http endpoint", []byte(`{"version":1,"auth_scheme":"ntlm","endpoint":"http://mail.example.test/EWS","mailbox_address":"ada@example.test","username":"ada"}`)},
		{"non-canonical whitespace", []byte(`{"version":1,"auth_scheme":"ntlm","endpoint":" https://mail.example.test/EWS ","mailbox_address":"ada@example.test","username":"ada"}`)},
		{"oversized", append([]byte(`{"version":1,"auth_scheme":"ntlm","endpoint":"https://mail.example.test/EWS","mailbox_address":"ada@example.test","username":"ada"}`), make([]byte, 8192)...)},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			path := filepath.Join(t.TempDir(), "exchange-ews.json")
			if err := os.WriteFile(path, tc.content, 0o600); err != nil {
				t.Fatalf("WriteFile failed: %v", err)
			}
			store, err := persistaccount.NewExchangeEwsAccountSettingsStoreAtPath(path)
			if err != nil {
				t.Fatalf("NewExchangeEwsAccountSettingsStoreAtPath failed: %v", err)
			}
			if _, _, err := store.LoadEwsSettings(ctx); !errors.Is(err, appaccount.ErrEwsSettingsUnavailable) {
				t.Fatalf("LoadEwsSettings(%s) = %v, want ErrEwsSettingsUnavailable", tc.name, err)
			}
		})
	}
}

func TestExchangeEwsSettingsStoreXDGAndConcurrency(t *testing.T) {
	xdgDir := t.TempDir()
	t.Setenv("XDG_CONFIG_HOME", xdgDir)

	store, err := persistaccount.NewExchangeEwsAccountSettingsStore()
	if err != nil {
		t.Fatalf("NewExchangeEwsAccountSettingsStore failed: %v", err)
	}
	ctx := context.Background()
	settings, err := appaccount.NewExchangeEwsAccountSettings(
		"https://mail.example.test/EWS/Exchange.asmx",
		"ada@example.test",
		"ada",
		appaccount.EwsAuthNTLM,
	)
	if err != nil {
		t.Fatal(err)
	}

	var wg sync.WaitGroup
	for range 8 {
		wg.Add(1)
		go func() {
			defer wg.Done()
			if err := store.SaveEwsSettings(ctx, settings); err != nil {
				t.Errorf("concurrent SaveEwsSettings failed: %v", err)
			}
			if _, _, err := store.LoadEwsSettings(ctx); err != nil {
				t.Errorf("concurrent LoadEwsSettings failed: %v", err)
			}
		}()
	}
	wg.Wait()

	expectedPath := filepath.Join(xdgDir, "einfach-mail", "exchange-ews.json")
	if _, err := os.Stat(expectedPath); err != nil {
		t.Fatalf("expected XDG config file at %q: %v", expectedPath, err)
	}
}
