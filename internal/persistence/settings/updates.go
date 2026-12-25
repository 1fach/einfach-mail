package settings

import (
	"bytes"
	"context"
	"crypto/rand"
	"encoding/json"
	"encoding/json/jsontext"
	"errors"
	"io"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"sync"
	"time"

	"golang.org/x/sys/unix"

	appupdates "einfach-mail/internal/application/updates"
	domainshared "einfach-mail/internal/domain/shared"
	domainupdates "einfach-mail/internal/domain/updates"
)

const maxUpdateSettingsBytes = 4096

var utcTimestamp = regexp.MustCompile(`^[0-9]{4}-[0-9]{2}-[0-9]{2}T[0-9]{2}:[0-9]{2}:[0-9]{2}(\.[0-9]+)?(Z|\+00:00)$`)

type UpdatePreferencesStore struct {
	mu   sync.Mutex
	path string
}

var _ appupdates.PreferencesStore = (*UpdatePreferencesStore)(nil)

func NewUpdatePreferencesStore() (*UpdatePreferencesStore, error) {
	config := strings.TrimSpace(os.Getenv("XDG_CONFIG_HOME"))
	if !filepath.IsAbs(config) {
		var err error
		config, err = os.UserConfigDir()
		if err != nil {
			return nil, appupdates.ErrPreferencesUnavailable
		}
	}
	return NewUpdatePreferencesStoreAtPath(filepath.Join(config, appDirName, "updates.json"))
}

func NewUpdatePreferencesStoreAtPath(path string) (*UpdatePreferencesStore, error) {
	if strings.TrimSpace(path) == "" || !filepath.IsAbs(path) {
		return nil, appupdates.ErrPreferencesUnavailable
	}
	path = filepath.Clean(path)
	if filepath.Dir(path) == path {
		return nil, appupdates.ErrPreferencesUnavailable
	}
	return &UpdatePreferencesStore{path: path}, nil
}

func (s *UpdatePreferencesStore) Load(ctx context.Context) (domainupdates.Preferences, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if err := ctx.Err(); err != nil {
		return domainupdates.Preferences{}, err
	}

	dir, err := openUpdateDir(filepath.Dir(s.path))
	if errors.Is(err, os.ErrNotExist) {
		return domainupdates.DefaultPreferences(), nil
	}
	if err != nil {
		return domainupdates.Preferences{}, appupdates.ErrPreferencesUnavailable
	}
	defer dir.Close()

	name := filepath.Base(s.path)
	fd, err := unix.Openat(int(dir.Fd()), name, unix.O_RDONLY|unix.O_NOFOLLOW|unix.O_NONBLOCK|unix.O_CLOEXEC, 0)
	if errors.Is(err, os.ErrNotExist) {
		return domainupdates.DefaultPreferences(), nil
	}
	if err != nil {
		return domainupdates.Preferences{}, appupdates.ErrPreferencesUnavailable
	}
	file := os.NewFile(uintptr(fd), name)
	defer file.Close()
	info, err := file.Stat()
	if err != nil || !info.Mode().IsRegular() {
		return domainupdates.Preferences{}, appupdates.ErrPreferencesUnavailable
	}
	raw, err := io.ReadAll(io.LimitReader(file, maxUpdateSettingsBytes+1))
	if err != nil || len(raw) > maxUpdateSettingsBytes {
		return domainupdates.Preferences{}, appupdates.ErrPreferencesUnavailable
	}
	if err := ctx.Err(); err != nil {
		return domainupdates.Preferences{}, err
	}
	return decodeUpdatePreferences(raw)
}

type updatePreferencesJSON struct {
	AutomaticChecks bool   `json:"automatic_checks"`
	SkippedVersion  string `json:"skipped_version,omitempty"`
	LastCheckAt     string `json:"last_check_at,omitempty"`
}

func decodeUpdatePreferences(raw []byte) (domainupdates.Preferences, error) {
	decoder := jsontext.NewDecoder(bytes.NewReader(raw))
	token, err := decoder.ReadToken()
	if err != nil || token.Kind() != jsontext.KindBeginObject {
		return domainupdates.Preferences{}, appupdates.ErrPreferencesUnavailable
	}
	prefs := domainupdates.DefaultPreferences()
	for decoder.PeekKind() != jsontext.KindEndObject {
		key, err := decoder.ReadToken()
		if err != nil {
			return domainupdates.Preferences{}, appupdates.ErrPreferencesUnavailable
		}
		name := key.String()
		field, err := decoder.ReadToken()
		if err != nil || !decodeUpdateField(&prefs, name, field) {
			return domainupdates.Preferences{}, appupdates.ErrPreferencesUnavailable
		}
	}
	if _, err := decoder.ReadToken(); err != nil {
		return domainupdates.Preferences{}, appupdates.ErrPreferencesUnavailable
	}
	if _, err := decoder.ReadToken(); err != io.EOF {
		return domainupdates.Preferences{}, appupdates.ErrPreferencesUnavailable
	}
	return prefs, nil
}

func decodeUpdateField(prefs *domainupdates.Preferences, name string, field jsontext.Token) bool {
	switch name {
	case "automatic_checks":
		if field.Kind() != jsontext.KindTrue && field.Kind() != jsontext.KindFalse {
			return false
		}
		prefs.AutomaticChecks = field.Bool()
	case "skipped_version":
		if field.Kind() != jsontext.KindString {
			return false
		}
		version, err := domainupdates.ParseVersion(field.String())
		if err != nil {
			return false
		}
		prefs.SkippedVersion = domainshared.Some(version)
	case "last_check_at":
		if field.Kind() != jsontext.KindString || !utcTimestamp.MatchString(field.String()) {
			return false
		}
		lastCheck, err := time.Parse(time.RFC3339, field.String())
		if err != nil {
			return false
		}
		prefs.LastCheckAt = domainshared.Some(lastCheck.UTC())
	default:
		return false
	}
	return true
}

func (s *UpdatePreferencesStore) Save(ctx context.Context, prefs domainupdates.Preferences) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	if err := ctx.Err(); err != nil {
		return err
	}

	data, err := encodeUpdatePreferences(prefs)
	if err != nil {
		return err
	}
	dir, err := createUpdateDir(filepath.Dir(s.path))
	if err != nil {
		return appupdates.ErrPreferencesUnavailable
	}
	defer dir.Close()
	if err := writeUpdatePreferences(ctx, dir, filepath.Base(s.path), data); err != nil {
		return err
	}

	// Rename has committed the new contents. Finish the directory sync even
	// if the caller canceled in the meantime.
	if err := dir.Sync(); err != nil {
		return appupdates.ErrPreferencesSyncUncertain
	}
	return nil
}

func openUpdateDir(path string) (*os.File, error) {
	return os.OpenFile(path, os.O_RDONLY|unix.O_DIRECTORY|unix.O_NOFOLLOW, 0)
}

func createUpdateDir(path string) (*os.File, error) {
	parent := filepath.Dir(path)
	if err := os.MkdirAll(parent, privateDirPermissions); err != nil {
		return nil, err
	}
	switch err := os.Mkdir(path, privateDirPermissions); {
	case err == nil:
		// The later sync of the app directory covers the preferences rename,
		// while this sync makes the app directory's own entry durable.
		if parentDir, err := os.Open(parent); err == nil {
			_ = parentDir.Sync()
			_ = parentDir.Close()
		}
	case !errors.Is(err, os.ErrExist):
		return nil, err
	}
	dir, err := openUpdateDir(path)
	if err != nil {
		return nil, err
	}
	if err := dir.Chmod(privateDirPermissions); err != nil {
		dir.Close()
		return nil, err
	}
	return dir, nil
}

func writeUpdatePreferences(ctx context.Context, dir *os.File, name string, payload []byte) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	dirFD := int(dir.Fd())
	tmpName := "updates-" + rand.Text() + ".tmp"
	fd, err := unix.Openat(dirFD, tmpName, unix.O_WRONLY|unix.O_CREAT|unix.O_EXCL|unix.O_NOFOLLOW|unix.O_CLOEXEC, 0o600)
	if err != nil {
		return appupdates.ErrPreferencesUnavailable
	}
	defer unix.Unlinkat(dirFD, tmpName, 0)
	if err := writeAndSyncUpdateFile(os.NewFile(uintptr(fd), tmpName), payload); err != nil {
		return appupdates.ErrPreferencesUnavailable
	}
	if err := ctx.Err(); err != nil {
		return err
	}
	var info unix.Stat_t
	err = unix.Fstatat(dirFD, name, &info, unix.AT_SYMLINK_NOFOLLOW)
	if err == nil && info.Mode&unix.S_IFMT != unix.S_IFREG || err != nil && !errors.Is(err, os.ErrNotExist) {
		return appupdates.ErrPreferencesUnavailable
	}
	if err := unix.Renameat(dirFD, tmpName, dirFD, name); err != nil {
		return appupdates.ErrPreferencesUnavailable
	}
	return nil
}

func writeAndSyncUpdateFile(file *os.File, payload []byte) error {
	// Chmod via the opened file also gives the intended mode under a restrictive umask.
	err := file.Chmod(0o600)
	if err == nil {
		_, err = file.Write(payload)
	}
	if err == nil {
		err = file.Sync()
	}
	return errors.Join(err, file.Close())
}

func encodeUpdatePreferences(prefs domainupdates.Preferences) ([]byte, error) {
	fields := updatePreferencesJSON{AutomaticChecks: prefs.AutomaticChecks}
	if version, ok := prefs.SkippedVersion.Get(); ok {
		if version.String() == "" {
			return nil, appupdates.ErrPreferencesUnavailable
		}
		fields.SkippedVersion = version.String()
	}
	if lastCheck, ok := prefs.LastCheckAt.Get(); ok {
		raw, err := lastCheck.UTC().MarshalText()
		if err != nil {
			return nil, appupdates.ErrPreferencesUnavailable
		}
		fields.LastCheckAt = string(raw)
	}
	data, err := json.Marshal(fields)
	if err != nil {
		return nil, appupdates.ErrPreferencesUnavailable
	}
	return append(data, '\n'), nil
}
