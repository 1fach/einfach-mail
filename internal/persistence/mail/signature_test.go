package mail_test

import (
	"bytes"
	"context"
	"errors"
	"os"
	"strings"
	"testing"

	"einfach-mail/internal/application/applicationtest"
	appshared "einfach-mail/internal/application/shared"
	domainmail "einfach-mail/internal/domain/mail"
)

func syntheticSignature(t *testing.T, text string) domainmail.Signature {
	t.Helper()
	return applicationtest.Must(domainmail.ParseSignature(text))
}

func TestSignatureRoundTripOverwriteAndClear(t *testing.T) {
	t.Parallel()

	env := newMailTestEnv(t)
	ctx := context.Background()

	got, err := env.cache.LoadSignature(ctx, env.accountID)
	if err != nil || !got.IsEmpty() {
		t.Fatalf("LoadSignature() on a fresh cache = (%q, %v), want empty", got.Text(), err)
	}

	first := syntheticSignature(t, "Synthetic Sender\nExample Org\n😀 ünïcode")
	if err := env.cache.SaveSignature(ctx, env.accountID, first); err != nil {
		t.Fatalf("SaveSignature() failed: %v", err)
	}
	got, err = env.cache.LoadSignature(ctx, env.accountID)
	if err != nil || got.Text() != first.Text() {
		t.Fatalf("LoadSignature() = (%q, %v), want %q", got.Text(), err, first.Text())
	}

	second := syntheticSignature(t, "Replacement")
	if err := env.cache.SaveSignature(ctx, env.accountID, second); err != nil {
		t.Fatalf("SaveSignature(overwrite) failed: %v", err)
	}
	got, err = env.cache.LoadSignature(ctx, env.accountID)
	if err != nil || got.Text() != "Replacement" {
		t.Fatalf("LoadSignature() after overwrite = (%q, %v), want Replacement", got.Text(), err)
	}

	if err := env.cache.SaveSignature(ctx, env.accountID, domainmail.Signature{}); err != nil {
		t.Fatalf("SaveSignature(empty) failed: %v", err)
	}
	got, err = env.cache.LoadSignature(ctx, env.accountID)
	if err != nil || !got.IsEmpty() {
		t.Fatalf("LoadSignature() after clearing = (%q, %v), want empty", got.Text(), err)
	}
	var rows int
	if err := env.accountDB.DB().QueryRowContext(ctx, `SELECT count(*) FROM mail_signature`).Scan(&rows); err != nil || rows != 0 {
		t.Fatalf("mail_signature rows after clearing = (%d, %v), want 0", rows, err)
	}
}

func TestSignatureSurvivesReopenAndIsEncryptedOnDisk(t *testing.T) {
	t.Parallel()

	env := newMailTestEnv(t)
	ctx := context.Background()
	const marker = "SYNTHETIC_SIGNATURE_MARKER_77aa44bb"

	if err := env.cache.SaveSignature(ctx, env.accountID, syntheticSignature(t, marker)); err != nil {
		t.Fatalf("SaveSignature() failed: %v", err)
	}
	cache := env.reopen(t)
	got, err := cache.LoadSignature(ctx, env.accountID)
	if err != nil || got.Text() != marker {
		t.Fatalf("LoadSignature() after reopen = (%q, %v), want the saved signature", got.Text(), err)
	}

	paths := env.accountDB.Paths()
	if err := env.accountDB.Close(); err != nil {
		t.Fatalf("Close() failed: %v", err)
	}
	for _, file := range []string{paths.DatabasePath, paths.DatabasePath + "-wal"} {
		raw, err := os.ReadFile(file)
		if errors.Is(err, os.ErrNotExist) {
			continue
		}
		if err != nil {
			t.Fatalf("ReadFile(%s) failed: %v", file, err)
		}
		if bytes.Contains(raw, []byte(marker)) {
			t.Fatalf("%s leaked the signature in plaintext", file)
		}
	}
}

func TestSignatureRejectsAnotherAccount(t *testing.T) {
	t.Parallel()

	env := newMailTestEnv(t)
	ctx := context.Background()

	if _, err := env.cache.LoadSignature(ctx, env.otherID); !errors.Is(err, appshared.ErrCacheAccountMismatch) {
		t.Fatalf("LoadSignature(other) error = %v, want ErrCacheAccountMismatch", err)
	}
	if err := env.cache.SaveSignature(ctx, env.otherID, syntheticSignature(t, "Synthetic")); !errors.Is(err, appshared.ErrCacheAccountMismatch) {
		t.Fatalf("SaveSignature(other) error = %v, want ErrCacheAccountMismatch", err)
	}
}

func TestSignatureDamagedRowIsInvalidData(t *testing.T) {
	t.Parallel()

	env := newMailTestEnv(t)
	ctx := context.Background()
	for name, body := range map[string]string{
		"control character": "Name\x1bOrg",
		"over the limit":    strings.Repeat("x", domainmail.MaxSignatureRunes+1),
	} {
		if _, err := env.accountDB.DB().ExecContext(ctx, `DELETE FROM mail_signature`); err != nil {
			t.Fatalf("%s: clear failed: %v", name, err)
		}
		// The column check may refuse the row itself. Either refusal or a load
		// error keeps damaged text out of the composer.
		if _, err := env.accountDB.DB().ExecContext(ctx,
			`INSERT INTO mail_signature (account_id, body) VALUES (?1, ?2)`, env.accountID.Value(), body); err != nil {
			continue
		}
		if _, err := env.cache.LoadSignature(ctx, env.accountID); !errors.Is(err, appshared.ErrCacheInvalidData) {
			t.Fatalf("%s: LoadSignature() error = %v, want ErrCacheInvalidData", name, err)
		}
	}
}
