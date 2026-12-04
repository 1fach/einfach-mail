package auth_test

import (
	"errors"
	"testing"

	"einfach-mail/internal/domain/shared"
	"einfach-mail/internal/domain/shared/redacttest"
	"einfach-mail/internal/persistence/crypto"
	"einfach-mail/internal/providers/msgraph/auth"
)

func TestCredentialStore_SaveLoadReplaceDelete(t *testing.T) {
	t.Parallel()

	secrets := crypto.NewFakeSecretStore()
	store, err := auth.NewCredentialStore(secrets, "")
	if err != nil {
		t.Fatalf("NewCredentialStore: %v", err)
	}

	if _, ok, err := store.Load(); err != nil || ok {
		t.Fatalf("empty Load() = (_, %v, %v), want (_, false, nil)", ok, err)
	}

	accountID, err := shared.NewAccountID("synthetic-account-id")
	if err != nil {
		t.Fatalf("NewAccountID: %v", err)
	}
	origToken, err := auth.NewRefreshToken("synthetic-refresh-original")
	if err != nil {
		t.Fatalf("NewRefreshToken: %v", err)
	}
	rotatedToken, err := auth.NewRefreshToken("synthetic-refresh-rotated")
	if err != nil {
		t.Fatalf("NewRefreshToken: %v", err)
	}

	identity := auth.VerifiedIdentity(accountID)
	if err := store.Save(identity, origToken); err != nil {
		t.Fatalf("Save original: %v", err)
	}

	saved, ok, err := store.Load()
	if err != nil || !ok {
		t.Fatalf("Load() = (_, %v, %v), want (_, true, nil)", ok, err)
	}
	gotID, verified := saved.AccountID()
	if !verified || gotID.Value() != accountID.Value() {
		t.Fatalf("AccountID() = (%v, %v), want verified match", gotID, verified)
	}
	if !saved.Token().Equal(origToken) {
		t.Fatalf("loaded token does not match original")
	}
	redacttest.AssertHides(t, identity, "synthetic-account-id")
	redacttest.AssertHides(t, saved, "synthetic-account-id", "synthetic-refresh-original")

	if err := store.Save(identity, rotatedToken); err != nil {
		t.Fatalf("Save rotated: %v", err)
	}
	saved, ok, err = store.Load()
	if err != nil || !ok || !saved.Token().Equal(rotatedToken) {
		t.Fatalf("rotated token not persisted cleanly")
	}

	if err := store.Delete(); err != nil {
		t.Fatalf("Delete: %v", err)
	}
	if _, ok, err := store.Load(); err != nil || ok {
		t.Fatalf("Load after Delete = (_, %v, %v), want (_, false, nil)", ok, err)
	}
	if err := store.Delete(); err != nil {
		t.Fatalf("idempotent Delete failed: %v", err)
	}
}

func TestDecodeCredential_FormatsAndRejections(t *testing.T) {
	t.Parallel()

	accountID, _ := shared.NewAccountID("synthetic-account")
	token, _ := auth.NewRefreshToken("synthetic-refresh-token")

	t.Run("legacy token-only reads as unverified with no expected ID", func(t *testing.T) {
		t.Parallel()

		saved, err := auth.DecodeCredential([]byte(`{"token":"synthetic-refresh-token"}`))
		if err != nil {
			t.Fatalf("DecodeCredential legacy: %v", err)
		}
		if _, ok := saved.AccountID(); ok {
			t.Fatalf("legacy token must not expose verified account ID")
		}
		if _, ok := saved.ExpectedAccountID(); ok {
			t.Fatalf("legacy token must not have expected account ID")
		}
		if !saved.Token().Equal(token) {
			t.Fatalf("decoded token mismatch")
		}
	})

	t.Run("version 1 account_id reads as unverified expected ID", func(t *testing.T) {
		t.Parallel()

		raw := []byte(`{"version":1,"account_id":"synthetic-account","refresh_token":{"token":"synthetic-refresh-token"}}`)
		saved, err := auth.DecodeCredential(raw)
		if err != nil {
			t.Fatalf("DecodeCredential v1: %v", err)
		}
		if _, ok := saved.AccountID(); ok {
			t.Fatalf("v1 credential must not expose verified account ID")
		}
		expected, ok := saved.ExpectedAccountID()
		if !ok || expected.Value() != accountID.Value() {
			t.Fatalf("v1 expected account ID mismatch: got (%v, %v)", expected, ok)
		}
	})

	t.Run("version 2 verified round-trip", func(t *testing.T) {
		t.Parallel()

		encoded, err := auth.EncodeCredential(auth.VerifiedIdentity(accountID), token)
		if err != nil {
			t.Fatalf("EncodeCredential: %v", err)
		}
		saved, err := auth.DecodeCredential(encoded)
		if err != nil {
			t.Fatalf("DecodeCredential v2: %v", err)
		}
		got, ok := saved.AccountID()
		if !ok || got.Value() != accountID.Value() {
			t.Fatalf("expected verified account ID")
		}
	})

	t.Run("version 2 pending round-trip preserves expected ID without exposing verified ID", func(t *testing.T) {
		t.Parallel()

		pending := auth.UnverifiedIdentity(shared.Some(accountID))
		encoded, err := auth.EncodeCredential(pending, token)
		if err != nil {
			t.Fatalf("EncodeCredential pending: %v", err)
		}
		saved, err := auth.DecodeCredential(encoded)
		if err != nil {
			t.Fatalf("DecodeCredential pending: %v", err)
		}
		if _, ok := saved.AccountID(); ok {
			t.Fatalf("pending credential must not expose verified account ID")
		}
		gotExpected, ok := saved.ExpectedAccountID()
		if !ok || gotExpected.Value() != accountID.Value() {
			t.Fatalf("expected pending account ID to survive round-trip")
		}
	})

	invalidPayloads := []struct {
		name string
		raw  string
	}{
		{
			name: "unknown version 3",
			raw:  `{"version":3,"account_id":"synthetic-account","expected_account_id":null,"refresh_token":{"token":"synthetic"}}`,
		},
		{
			name: "empty account_id",
			raw:  `{"version":2,"account_id":"","expected_account_id":null,"refresh_token":{"token":"synthetic"}}`,
		},
		{
			name: "both account_id and expected_account_id set",
			raw:  `{"version":2,"account_id":"synthetic-account","expected_account_id":"other-account","refresh_token":{"token":"synthetic"}}`,
		},
		{
			name: "v1 with expected_account_id",
			raw:  `{"version":1,"account_id":null,"expected_account_id":"synthetic-account","refresh_token":{"token":"synthetic"}}`,
		},
		{
			name: "mixed versioned and legacy token fields",
			raw:  `{"version":2,"account_id":"synthetic-account","refresh_token":{"token":"synthetic"},"token":"legacy"}`,
		},
		{
			name: "account_id with legacy token only",
			raw:  `{"account_id":"synthetic-account","token":"legacy"}`,
		},
		{
			name: "empty refresh token",
			raw:  `{"version":2,"account_id":"synthetic-account","expected_account_id":null,"refresh_token":{"token":""}}`,
		},
		{
			name: "trailing JSON garbage",
			raw:  `{"token":"synthetic"}{"extra":1}`,
		},
	}

	for _, tt := range invalidPayloads {
		t.Run("rejects "+tt.name, func(t *testing.T) {
			t.Parallel()

			if _, err := auth.DecodeCredential([]byte(tt.raw)); !errors.Is(err, auth.ErrCredentialStoreUnavailable) {
				t.Fatalf("DecodeCredential(%s) err = %v, want ErrCredentialStoreUnavailable", tt.name, err)
			}
		})
	}
}
