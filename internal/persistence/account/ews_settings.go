package account

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"
	"sync"

	appaccount "einfach-mail/internal/application/account"
	domainshared "einfach-mail/internal/domain/shared"
	"einfach-mail/internal/persistence/store"
)

var _ appaccount.ExchangeEwsAccountSettingsStore = (*ExchangeEwsAccountSettingsStore)(nil)

const (
	ewsSettingsFileName    = "exchange-ews.json"
	ewsSettingsVersion     = 1
	maxEwsSettingsBytes    = 8 * 1024
	maxEwsEndpointBytes    = 2 * 1024
	maxEwsMailboxBytes     = 512
	maxEwsUsernameBytes    = 512
	privateDirPermissions  = 0o700
	privateFilePermissions = 0o600
)

type storedExchangeEwsSettings struct {
	Version        int    `json:"version"`
	AuthScheme     string `json:"auth_scheme"`
	Endpoint       string `json:"endpoint"`
	MailboxAddress string `json:"mailbox_address"`
	Username       string `json:"username"`
}

// ExchangeEwsAccountSettingsStore persists non-secret Exchange EWS connection
// settings under private XDG config storage.
type ExchangeEwsAccountSettingsStore struct {
	mu   sync.Mutex
	path string
}

// NewExchangeEwsAccountSettingsStore resolves the default XDG config file path
// for non-secret Exchange EWS connection settings.
func NewExchangeEwsAccountSettingsStore() (*ExchangeEwsAccountSettingsStore, error) {
	path, err := resolveEwsSettingsPath()
	if err != nil {
		return nil, fmt.Errorf("%s: %w", err.Error(), appaccount.ErrEwsSettingsUnavailable)
	}
	return &ExchangeEwsAccountSettingsStore{path: path}, nil
}

// NewExchangeEwsAccountSettingsStoreAtPath creates a store targeting path.
func NewExchangeEwsAccountSettingsStoreAtPath(path string) (*ExchangeEwsAccountSettingsStore, error) {
	trimmed := strings.TrimSpace(path)
	if trimmed == "" || filepath.Base(trimmed) == "." || filepath.Dir(trimmed) == "" {
		return nil, fmt.Errorf("invalid settings path: %w", appaccount.ErrEwsSettingsUnavailable)
	}
	return &ExchangeEwsAccountSettingsStore{path: trimmed}, nil
}

// LoadEwsSettings reads and validates the saved non-secret EWS connection settings.
func (s *ExchangeEwsAccountSettingsStore) LoadEwsSettings(
	ctx context.Context,
) (appaccount.ExchangeEwsAccountSettings, bool, error) {
	if ctx != nil && ctx.Err() != nil {
		return appaccount.ExchangeEwsAccountSettings{}, false, fmt.Errorf(
			"load ews settings cancelled: %w",
			appaccount.ErrEwsSettingsUnavailable,
		)
	}

	s.mu.Lock()
	defer s.mu.Unlock()

	raw, err := readBoundedSettingsFile(s.path, maxEwsSettingsBytes)
	if err != nil {
		if errors.Is(err, os.ErrNotExist) {
			return appaccount.ExchangeEwsAccountSettings{}, false, nil
		}
		return appaccount.ExchangeEwsAccountSettings{}, false, err
	}
	settings, err := decodeAndValidateEwsSettings(raw)
	if err != nil {
		return appaccount.ExchangeEwsAccountSettings{}, false, err
	}
	return settings, true, nil
}

func readBoundedSettingsFile(path string, maxBytes int64) ([]byte, error) {
	file, err := os.Open(path)
	if err != nil {
		if errors.Is(err, os.ErrNotExist) {
			return nil, err
		}
		return nil, fmt.Errorf("open ews settings: %w", appaccount.ErrEwsSettingsUnavailable)
	}
	defer func() { _ = file.Close() }()

	raw, err := io.ReadAll(io.LimitReader(file, maxBytes+1))
	if err != nil {
		return nil, fmt.Errorf("read ews settings: %w", appaccount.ErrEwsSettingsUnavailable)
	}
	if int64(len(raw)) > maxBytes {
		return nil, fmt.Errorf("ews settings exceed maximum size: %w", appaccount.ErrEwsSettingsUnavailable)
	}
	return raw, nil
}

// SaveEwsSettings atomically persists validated non-secret EWS settings with 0700/0600 permissions.
func (s *ExchangeEwsAccountSettingsStore) SaveEwsSettings(
	ctx context.Context,
	settings appaccount.ExchangeEwsAccountSettings,
) error {
	if ctx != nil && ctx.Err() != nil {
		return fmt.Errorf("save ews settings cancelled: %w", appaccount.ErrEwsSettingsUnavailable)
	}
	payload, err := encodeEwsSettings(settings)
	if err != nil {
		return err
	}

	s.mu.Lock()
	defer s.mu.Unlock()

	parent := filepath.Dir(s.path)
	if err := ensurePrivateDir(parent); err != nil {
		return err
	}
	if err := writePrivateFileAtomically(parent, s.path, "exchange-ews-*.tmp", payload); err != nil {
		return err
	}
	return syncDirectory(parent)
}

// DeleteEwsSettings removes the saved EWS settings file; removing absent settings succeeds.
func (s *ExchangeEwsAccountSettingsStore) DeleteEwsSettings(ctx context.Context) error {
	if ctx != nil && ctx.Err() != nil {
		return fmt.Errorf("delete ews settings cancelled: %w", appaccount.ErrEwsSettingsUnavailable)
	}

	s.mu.Lock()
	defer s.mu.Unlock()

	err := os.Remove(s.path)
	if errors.Is(err, os.ErrNotExist) {
		return nil
	}
	if err != nil {
		return fmt.Errorf("remove ews settings: %w", appaccount.ErrEwsSettingsUnavailable)
	}
	return syncDirectory(filepath.Dir(s.path))
}

func (s *ExchangeEwsAccountSettingsStore) String() string {
	return "ExchangeEwsAccountSettingsStore(" + domainshared.Redacted + ")"
}

// Format prints the redacted form for every verb.
func (s *ExchangeEwsAccountSettingsStore) Format(state fmt.State, _ rune) {
	domainshared.WriteFormatted(state, s.String())
}

func resolveEwsSettingsPath() (string, error) {
	if xdg := strings.TrimSpace(os.Getenv("XDG_CONFIG_HOME")); xdg != "" && filepath.IsAbs(xdg) {
		return filepath.Join(xdg, store.AppDirName, ewsSettingsFileName), nil
	}
	configDir, err := os.UserConfigDir()
	if err == nil && strings.TrimSpace(configDir) != "" {
		return filepath.Join(configDir, store.AppDirName, ewsSettingsFileName), nil
	}
	return "", errors.New("resolve ews settings directory")
}

func encodeEwsSettings(settings appaccount.ExchangeEwsAccountSettings) ([]byte, error) {
	schemeName, ok := ewsAuthSchemeName(settings.AuthScheme())
	if !ok ||
		len(settings.Endpoint()) > maxEwsEndpointBytes ||
		len(settings.MailboxAddress()) > maxEwsMailboxBytes ||
		len(settings.Username()) > maxEwsUsernameBytes {
		return nil, fmt.Errorf("invalid ews settings: %w", appaccount.ErrEwsSettingsUnavailable)
	}
	if _, err := appaccount.NewExchangeEwsAccountSettings(
		settings.Endpoint(),
		settings.MailboxAddress(),
		settings.Username(),
		settings.AuthScheme(),
	); err != nil {
		return nil, fmt.Errorf("validate ews settings: %w", appaccount.ErrEwsSettingsUnavailable)
	}

	record := storedExchangeEwsSettings{
		Version:        ewsSettingsVersion,
		AuthScheme:     schemeName,
		Endpoint:       settings.Endpoint(),
		MailboxAddress: settings.MailboxAddress(),
		Username:       settings.Username(),
	}
	payload, err := json.Marshal(record)
	if err != nil || len(payload) > maxEwsSettingsBytes {
		return nil, fmt.Errorf("encode ews settings: %w", appaccount.ErrEwsSettingsUnavailable)
	}
	return payload, nil
}

func decodeAndValidateEwsSettings(raw []byte) (appaccount.ExchangeEwsAccountSettings, error) {
	var record storedExchangeEwsSettings
	dec := json.NewDecoder(bytes.NewReader(raw))
	dec.DisallowUnknownFields()
	if err := dec.Decode(&record); err != nil {
		return appaccount.ExchangeEwsAccountSettings{}, fmt.Errorf(
			"decode ews settings: %w",
			appaccount.ErrEwsSettingsUnavailable,
		)
	}
	var trailing any
	if err := dec.Decode(&trailing); !errors.Is(err, io.EOF) {
		return appaccount.ExchangeEwsAccountSettings{}, fmt.Errorf(
			"trailing data in ews settings: %w",
			appaccount.ErrEwsSettingsUnavailable,
		)
	}

	scheme, ok := ewsAuthSchemeFromName(record.AuthScheme)
	if !ok || record.Version != ewsSettingsVersion ||
		len(record.Endpoint) > maxEwsEndpointBytes ||
		len(record.MailboxAddress) > maxEwsMailboxBytes ||
		len(record.Username) > maxEwsUsernameBytes {
		return appaccount.ExchangeEwsAccountSettings{}, fmt.Errorf(
			"invalid stored ews settings metadata: %w",
			appaccount.ErrEwsSettingsUnavailable,
		)
	}
	settings, err := appaccount.NewExchangeEwsAccountSettings(
		record.Endpoint,
		record.MailboxAddress,
		record.Username,
		scheme,
	)
	if err != nil {
		return appaccount.ExchangeEwsAccountSettings{}, fmt.Errorf(
			"invalid stored ews settings: %w",
			appaccount.ErrEwsSettingsUnavailable,
		)
	}
	if settings.Endpoint() != record.Endpoint ||
		settings.MailboxAddress() != record.MailboxAddress ||
		settings.Username() != record.Username {
		return appaccount.ExchangeEwsAccountSettings{}, fmt.Errorf(
			"non-canonical stored ews settings: %w",
			appaccount.ErrEwsSettingsUnavailable,
		)
	}
	return settings, nil
}

func ewsAuthSchemeName(scheme appaccount.EwsAuthScheme) (string, bool) {
	switch scheme {
	case appaccount.EwsAuthAutomatic:
		return "automatic", true
	case appaccount.EwsAuthNTLM:
		return "ntlm", true
	case appaccount.EwsAuthNegotiate:
		return "negotiate", true
	case appaccount.EwsAuthBasic:
		return "basic", true
	case appaccount.EwsAuthBearer:
		return "bearer", true
	default:
		return "", false
	}
}

func ewsAuthSchemeFromName(name string) (appaccount.EwsAuthScheme, bool) {
	switch name {
	case "automatic":
		return appaccount.EwsAuthAutomatic, true
	case "ntlm":
		return appaccount.EwsAuthNTLM, true
	case "negotiate":
		return appaccount.EwsAuthNegotiate, true
	case "basic":
		return appaccount.EwsAuthBasic, true
	case "bearer":
		return appaccount.EwsAuthBearer, true
	default:
		return 0, false
	}
}

func ensurePrivateDir(dir string) error {
	if err := os.MkdirAll(dir, privateDirPermissions); err != nil {
		return fmt.Errorf("create private settings directory: %w", appaccount.ErrEwsSettingsUnavailable)
	}
	if err := os.Chmod(dir, privateDirPermissions); err != nil {
		return fmt.Errorf("chmod private settings directory: %w", appaccount.ErrEwsSettingsUnavailable)
	}
	return nil
}

func writePrivateFileAtomically(dir, targetPath, pattern string, content []byte) error {
	tmp, err := os.CreateTemp(dir, pattern)
	if err != nil {
		return fmt.Errorf("create temp settings file: %w", appaccount.ErrEwsSettingsUnavailable)
	}
	tmpPath := tmp.Name()
	cleanup := true
	defer func() {
		if cleanup {
			_ = os.Remove(tmpPath)
		}
	}()

	if err := tmp.Chmod(privateFilePermissions); err != nil {
		_ = tmp.Close()
		return fmt.Errorf("chmod temp settings file: %w", appaccount.ErrEwsSettingsUnavailable)
	}
	if _, err := tmp.Write(content); err != nil {
		_ = tmp.Close()
		return fmt.Errorf("write temp settings file: %w", appaccount.ErrEwsSettingsUnavailable)
	}
	if err := tmp.Sync(); err != nil {
		_ = tmp.Close()
		return fmt.Errorf("sync temp settings file: %w", appaccount.ErrEwsSettingsUnavailable)
	}
	if err := tmp.Close(); err != nil {
		return fmt.Errorf("close temp settings file: %w", appaccount.ErrEwsSettingsUnavailable)
	}
	if err := os.Rename(tmpPath, targetPath); err != nil {
		return fmt.Errorf("rename settings file: %w", appaccount.ErrEwsSettingsUnavailable)
	}
	cleanup = false
	return nil
}

func syncDirectory(dir string) error {
	handle, err := os.Open(dir)
	if err != nil {
		return fmt.Errorf("open settings directory for sync: %w", appaccount.ErrEwsSettingsUnavailable)
	}
	defer func() { _ = handle.Close() }()
	if err := handle.Sync(); err != nil {
		return fmt.Errorf("sync settings directory: %w", appaccount.ErrEwsSettingsUnavailable)
	}
	return nil
}
