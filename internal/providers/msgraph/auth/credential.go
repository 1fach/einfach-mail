package auth

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"io"

	"einfach-mail/internal/domain/shared"
	"einfach-mail/internal/persistence/crypto"
	"einfach-mail/internal/providers/msgraph/config"
)

const (
	credentialVersionV1 = 1
	credentialVersionV2 = 2
)

// CredentialIdentity records whether Graph /me has verified the account ID bound to a refresh token (ADR 0041).
type CredentialIdentity struct {
	verified          bool
	accountID         shared.Option[shared.AccountID]
	expectedAccountID shared.Option[shared.AccountID]
}

// VerifiedIdentity binds a refresh token to a Graph-verified account ID.
func VerifiedIdentity(accountID shared.AccountID) CredentialIdentity {
	return CredentialIdentity{
		verified:  true,
		accountID: shared.Some(accountID),
	}
}

// UnverifiedIdentity marks a refresh token whose account ID has not yet been confirmed by Graph /me.
// A prior expected account ID is retained so restore can reject mismatched profiles across restarts.
func UnverifiedIdentity(expected shared.Option[shared.AccountID]) CredentialIdentity {
	return CredentialIdentity{
		verified:          false,
		expectedAccountID: expected,
	}
}

// IsVerified reports whether Graph /me confirmed the account ID for this credential.
func (c CredentialIdentity) IsVerified() bool {
	return c.verified && c.accountID.IsSome()
}

// VerifiedAccountID returns the bound account ID only when Graph verified it.
func (c CredentialIdentity) VerifiedAccountID() (shared.AccountID, bool) {
	if !c.verified {
		return shared.AccountID{}, false
	}
	return c.accountID.Get()
}

// ExpectedAccountID returns the verified account ID or the pending expected account ID, if known.
func (c CredentialIdentity) ExpectedAccountID() (shared.AccountID, bool) {
	if c.verified {
		return c.accountID.Get()
	}
	return c.expectedAccountID.Get()
}

// Equal reports whether c and other represent the same verification state and account ID.
func (c CredentialIdentity) Equal(other CredentialIdentity) bool {
	if c.verified != other.verified {
		return false
	}
	if c.verified {
		a, aOK := c.accountID.Get()
		b, bOK := other.accountID.Get()
		return aOK == bOK && a.Value() == b.Value()
	}
	a, aOK := c.expectedAccountID.Get()
	b, bOK := other.expectedAccountID.Get()
	return aOK == bOK && a.Value() == b.Value()
}

// Format prints a redacted representation without revealing any account identifier.
func (c CredentialIdentity) Format(state fmt.State, _ rune) {
	if c.verified {
		shared.WriteFormatted(state, "CredentialIdentity(verified:<redacted>)")
		return
	}
	if c.expectedAccountID.IsSome() {
		shared.WriteFormatted(state, "CredentialIdentity(pending:<redacted>)")
		return
	}
	shared.WriteFormatted(state, "CredentialIdentity(unverified)")
}

// String returns the redacted string form.
func (c CredentialIdentity) String() string {
	return fmt.Sprintf("%v", c)
}

// GoString prevents account ID disclosure via %#v.
func (c CredentialIdentity) GoString() string {
	return c.String()
}

// SavedRefreshToken pairs a stored refresh token with its ADR 0041 identity state.
type SavedRefreshToken struct {
	identity CredentialIdentity
	token    RefreshToken
}

// NewSavedRefreshToken constructs a saved credential record.
func NewSavedRefreshToken(identity CredentialIdentity, token RefreshToken) SavedRefreshToken {
	return SavedRefreshToken{
		identity: identity,
		token:    token,
	}
}

// AccountID returns the account ID only after Graph /me has verified it.
func (s SavedRefreshToken) AccountID() (shared.AccountID, bool) {
	return s.identity.VerifiedAccountID()
}

// ExpectedAccountID returns the account ID that a restored Graph profile must match, if known.
func (s SavedRefreshToken) ExpectedAccountID() (shared.AccountID, bool) {
	return s.identity.ExpectedAccountID()
}

// Identity returns the credential's verification state.
func (s SavedRefreshToken) Identity() CredentialIdentity {
	return s.identity
}

// Token returns the saved refresh token.
func (s SavedRefreshToken) Token() RefreshToken {
	return s.token
}

// Format prints a redacted representation so neither the token nor account ID leaks.
func (s SavedRefreshToken) Format(state fmt.State, _ rune) {
	shared.WriteFormatted(state, "SavedRefreshToken(<redacted>)")
}

// String prevents credential disclosure.
func (SavedRefreshToken) String() string {
	return "SavedRefreshToken(<redacted>)"
}

// GoString prevents credential disclosure via %#v.
func (SavedRefreshToken) GoString() string {
	return "SavedRefreshToken(<redacted>)"
}

// CredentialStore persists versioned Microsoft 365 refresh credentials in crypto.SecretStore.
type CredentialStore struct {
	secrets crypto.SecretStore
	key     string
}

// NewCredentialStore constructs a CredentialStore using secrets under key.
// An empty key defaults to config.DefaultCredentialAccountKey.
func NewCredentialStore(secrets crypto.SecretStore, key string) (*CredentialStore, error) {
	if secrets == nil {
		return nil, ErrCredentialStoreUnavailable
	}
	if key == "" {
		key = config.DefaultCredentialAccountKey
	}
	return &CredentialStore{
		secrets: secrets,
		key:     key,
	}, nil
}

// Load reads and validates the stored refresh credential, returning (zero, false, nil) when absent.
func (s *CredentialStore) Load() (SavedRefreshToken, bool, error) {
	raw, err := s.secrets.Get(s.key)
	if errors.Is(err, crypto.ErrSecretNotFound) {
		return SavedRefreshToken{}, false, nil
	}
	if err != nil {
		return SavedRefreshToken{}, false, fmt.Errorf("load graph credential: %w", ErrCredentialStoreUnavailable)
	}
	defer crypto.ZeroBytes(raw)

	saved, err := DecodeCredential(raw)
	if err != nil {
		return SavedRefreshToken{}, false, err
	}
	return saved, true, nil
}

// Save encodes and persists identity and token as a version 2 credential record.
func (s *CredentialStore) Save(identity CredentialIdentity, token RefreshToken) error {
	encoded, err := EncodeCredential(identity, token)
	if err != nil {
		return err
	}
	defer crypto.ZeroBytes(encoded)

	if err := s.secrets.Set(s.key, encoded); err != nil {
		return fmt.Errorf("save graph credential: %w", ErrCredentialStoreUnavailable)
	}
	return nil
}

// Delete removes the stored refresh credential, treating absence as success.
func (s *CredentialStore) Delete() error {
	if err := s.secrets.Delete(s.key); err != nil && !errors.Is(err, crypto.ErrSecretNotFound) {
		return fmt.Errorf("delete graph credential: %w", ErrCredentialStoreUnavailable)
	}
	return nil
}

type encodedRefreshToken struct {
	Token string `json:"token"`
}

type encodedCredential struct {
	Version           uint8               `json:"version"`
	AccountID         *string             `json:"account_id"`
	ExpectedAccountID *string             `json:"expected_account_id"`
	RefreshToken      encodedRefreshToken `json:"refresh_token"`
}

type decodedVersionedCredential struct {
	Version           *uint8               `json:"version"`
	AccountID         *string              `json:"account_id"`
	ExpectedAccountID *string              `json:"expected_account_id"`
	RefreshToken      *encodedRefreshToken `json:"refresh_token"`
}

// EncodeCredential serializes identity and token in the ADR 0041 version 2 JSON schema.
func EncodeCredential(identity CredentialIdentity, token RefreshToken) ([]byte, error) {
	if !isValidSecretValue(token.value) {
		return nil, ErrCredentialStoreUnavailable
	}
	var accountID *string
	var expectedAccountID *string
	if id, ok := identity.VerifiedAccountID(); ok {
		v := id.Value()
		accountID = &v
	} else if expected, ok := identity.ExpectedAccountID(); ok {
		v := expected.Value()
		expectedAccountID = &v
	}

	payload := encodedCredential{
		Version:           credentialVersionV2,
		AccountID:         accountID,
		ExpectedAccountID: expectedAccountID,
		RefreshToken:      encodedRefreshToken{Token: token.value},
	}
	encoded, err := json.Marshal(payload)
	if err != nil {
		return nil, ErrCredentialStoreUnavailable
	}
	return encoded, nil
}

// DecodeCredential parses legacy token-only, version 1, and version 2 credential payloads (ADR 0041).
func DecodeCredential(raw []byte) (SavedRefreshToken, error) {
	// Boundary cases: malformed JSON, trailing JSON tokens, legacy {"token":...},
	// v1 with account_id (unverified), v1 with expected_account_id (rejected),
	// v2 verified, v2 pending, v2 with both IDs (rejected), version != 1|2,
	// empty account_id/expected_account_id, empty token, mixed legacy+versioned keys.
	keys, err := decodeObjectKeys(raw)
	if err != nil {
		return SavedRefreshToken{}, ErrCredentialStoreUnavailable
	}
	isVersioned := keys["version"] || keys["account_id"] || keys["expected_account_id"] || keys["refresh_token"]
	if isVersioned {
		return decodeVersionedCredential(raw)
	}
	return decodeLegacyCredential(raw)
}

func decodeObjectKeys(raw []byte) (map[string]bool, error) {
	var rawMap map[string]json.RawMessage
	if err := decodeSingleJSON(raw, &rawMap); err != nil || rawMap == nil {
		return nil, ErrCredentialStoreUnavailable
	}
	keys := make(map[string]bool, len(rawMap))
	for k := range rawMap {
		keys[k] = true
	}
	return keys, nil
}

func decodeLegacyCredential(raw []byte) (SavedRefreshToken, error) {
	var legacy encodedRefreshToken
	if err := decodeStrictJSON(raw, &legacy); err != nil {
		return SavedRefreshToken{}, ErrCredentialStoreUnavailable
	}
	token, err := NewRefreshToken(legacy.Token)
	if err != nil {
		return SavedRefreshToken{}, ErrCredentialStoreUnavailable
	}
	return NewSavedRefreshToken(UnverifiedIdentity(shared.None[shared.AccountID]()), token), nil
}

func decodeVersionedCredential(raw []byte) (SavedRefreshToken, error) {
	var rec decodedVersionedCredential
	if err := decodeStrictJSON(raw, &rec); err != nil {
		return SavedRefreshToken{}, ErrCredentialStoreUnavailable
	}
	if rec.Version == nil || rec.RefreshToken == nil {
		return SavedRefreshToken{}, ErrCredentialStoreUnavailable
	}
	token, err := NewRefreshToken(rec.RefreshToken.Token)
	if err != nil {
		return SavedRefreshToken{}, ErrCredentialStoreUnavailable
	}
	identity, err := decodeCredentialIdentity(*rec.Version, rec.AccountID, rec.ExpectedAccountID)
	if err != nil {
		return SavedRefreshToken{}, ErrCredentialStoreUnavailable
	}
	return NewSavedRefreshToken(identity, token), nil
}

func decodeCredentialIdentity(
	version uint8,
	rawAccountID *string,
	rawExpectedAccountID *string,
) (CredentialIdentity, error) {
	invalidVersion := version != credentialVersionV1 && version != credentialVersionV2
	v1HasExpected := version == credentialVersionV1 && rawExpectedAccountID != nil
	if invalidVersion || v1HasExpected {
		return CredentialIdentity{}, ErrCredentialStoreUnavailable
	}

	accountID, err := parseOptionalAccountID(rawAccountID)
	if err != nil {
		return CredentialIdentity{}, ErrCredentialStoreUnavailable
	}
	expectedID, err := parseOptionalAccountID(rawExpectedAccountID)
	if err != nil {
		return CredentialIdentity{}, ErrCredentialStoreUnavailable
	}

	hasAccount := accountID.IsSome()
	hasExpected := expectedID.IsSome()
	if hasAccount && hasExpected {
		return CredentialIdentity{}, ErrCredentialStoreUnavailable
	}
	if version == credentialVersionV1 && hasAccount {
		return UnverifiedIdentity(accountID), nil
	}
	if version == credentialVersionV2 && hasAccount {
		id, _ := accountID.Get()
		return VerifiedIdentity(id), nil
	}
	return UnverifiedIdentity(expectedID), nil
}

func parseOptionalAccountID(raw *string) (shared.Option[shared.AccountID], error) {
	if raw == nil {
		return shared.None[shared.AccountID](), nil
	}
	id, err := shared.NewAccountID(*raw)
	if err != nil {
		return shared.None[shared.AccountID](), err
	}
	return shared.Some(id), nil
}

func decodeSingleJSON(raw []byte, dst any) error {
	dec := json.NewDecoder(bytes.NewReader(raw))
	if err := dec.Decode(dst); err != nil {
		return err
	}
	return ensureNoTrailingJSON(dec)
}

func decodeStrictJSON(raw []byte, dst any) error {
	dec := json.NewDecoder(bytes.NewReader(raw))
	dec.DisallowUnknownFields()
	if err := dec.Decode(dst); err != nil {
		return err
	}
	return ensureNoTrailingJSON(dec)
}

func ensureNoTrailingJSON(dec *json.Decoder) error {
	var extra any
	if err := dec.Decode(&extra); err != io.EOF {
		return errors.New("unexpected trailing JSON data")
	}
	return nil
}
