package store

import (
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"syscall"

	"github.com/egoist/mygo"
)

const (
	// AppDirName is the XDG application subdirectory name for cache data.
	AppDirName = "einfach-mail"

	mailCacheDirName      = "mail-cache"
	databaseFileName      = "mail.db"
	accountLockFileName   = "mail-cache.lock"
	lifecycleLockFileName = "mail-cache.lifecycle.lock"
	initLockFileName      = "mail-cache.lock.init"
	credentialKeyPrefix   = "mail-cache-key-"

	privateDirPerm  = 0o700
	privateFilePerm = 0o600
)

// AccountPaths holds the filesystem and secret-store coordinates for one account cache.
type AccountPaths struct {
	AccountDir        string
	DatabasePath      string
	AccountLockPath   string
	LifecycleLockPath string
	InitLockPath      string
	CredentialKey     string
}

// DatabaseIdentity captures the OS device and inode of an opened database file
// so removal refuses to unlink a file that was replaced externally.
type DatabaseIdentity struct {
	Dev uint64
	Ino uint64
}

// ResolveDataRoot returns the base directory for application cache files.
// Order: explicit override -> absolute XDG_DATA_HOME -> mygo PathUserData -> os.UserConfigDir.
func ResolveDataRoot(override string) (string, error) {
	if trimmed := strings.TrimSpace(override); trimmed != "" {
		return trimmed, nil
	}
	if xdg := strings.TrimSpace(os.Getenv("XDG_DATA_HOME")); xdg != "" && filepath.IsAbs(xdg) {
		return filepath.Join(xdg, AppDirName), nil
	}
	if userData, err := mygo.App.Path(mygo.PathUserData); err == nil && userData != "" {
		return userData, nil
	}
	if configDir, err := os.UserConfigDir(); err == nil && configDir != "" {
		return filepath.Join(configDir, AppDirName), nil
	}
	return "", fmt.Errorf("resolve cache data directory: %w", ErrUnavailable)
}

// PathsForAccount computes the hashed private cache layout for accountID under dataRoot.
func PathsForAccount(dataRoot, accountID string) (AccountPaths, error) {
	if strings.TrimSpace(accountID) == "" {
		return AccountPaths{}, fmt.Errorf("empty account id: %w", ErrInvalidData)
	}
	if strings.TrimSpace(dataRoot) == "" {
		return AccountPaths{}, fmt.Errorf("empty data root: %w", ErrUnavailable)
	}

	digest := sha256.Sum256([]byte(accountID))
	accountHash := hex.EncodeToString(digest[:])
	accountDir := filepath.Join(dataRoot, mailCacheDirName, accountHash)

	return AccountPaths{
		AccountDir:        accountDir,
		DatabasePath:      filepath.Join(accountDir, databaseFileName),
		AccountLockPath:   filepath.Join(accountDir, accountLockFileName),
		LifecycleLockPath: filepath.Join(accountDir, lifecycleLockFileName),
		InitLockPath:      filepath.Join(accountDir, initLockFileName),
		CredentialKey:     credentialKeyPrefix + accountHash,
	}, nil
}

// ReadDatabaseIdentity inspects path and returns its device and inode identity.
func ReadDatabaseIdentity(path string) (DatabaseIdentity, error) {
	info, err := os.Stat(path)
	if err != nil {
		return DatabaseIdentity{}, fmt.Errorf("stat database identity: %w: %w", ErrUnavailable, err)
	}
	return identityFromFileInfo(info)
}

// MatchesPath reports whether path currently refers to the same file (device and inode).
func (id DatabaseIdentity) MatchesPath(path string) (bool, error) {
	info, err := os.Stat(path)
	if err != nil {
		if errors.Is(err, os.ErrNotExist) {
			return false, nil
		}
		return false, fmt.Errorf("stat database path: %w: %w", ErrUnavailable, err)
	}
	current, err := identityFromFileInfo(info)
	if err != nil {
		return false, err
	}
	return id == current, nil
}

func identityFromFileInfo(info os.FileInfo) (DatabaseIdentity, error) {
	stat, ok := info.Sys().(*syscall.Stat_t)
	if !ok {
		return DatabaseIdentity{}, fmt.Errorf("unsupported stat metadata: %w", ErrUnavailable)
	}
	return DatabaseIdentity{
		Dev: uint64(stat.Dev),
		Ino: uint64(stat.Ino),
	}, nil
}

// EncryptedDataExists reports whether the main database file or either SQLite
// WAL sidecar (-wal, -shm) exists. Filesystem inspection errors fail closed.
func EncryptedDataExists(databasePath string) (bool, error) {
	candidates := [3]string{
		databasePath,
		databasePath + "-wal",
		databasePath + "-shm",
	}
	for _, path := range candidates {
		exists, err := pathExists(path)
		if err != nil {
			return false, err
		}
		if exists {
			return true, nil
		}
	}
	return false, nil
}

func pathExists(path string) (bool, error) {
	_, err := os.Stat(path)
	if err == nil {
		return true, nil
	}
	if errors.Is(err, os.ErrNotExist) {
		return false, nil
	}
	// Fail closed on errors like ENOTDIR or EACCES so callers never treat an
	// inaccessible cache directory as absent and delete or replace its key.
	return false, fmt.Errorf("inspect cache file: %w: %w", ErrUnavailable, err)
}

func ensurePrivateDir(dir string) error {
	if err := os.MkdirAll(dir, privateDirPerm); err != nil {
		return fmt.Errorf("create private directory: %w: %w", ErrUnavailable, err)
	}
	if err := os.Chmod(dir, privateDirPerm); err != nil {
		return fmt.Errorf("chmod private directory: %w: %w", ErrUnavailable, err)
	}
	return nil
}

func ensurePrivateAccountHierarchy(paths AccountPaths) error {
	cacheParent := filepath.Dir(paths.AccountDir)
	if err := ensurePrivateDir(cacheParent); err != nil {
		return err
	}
	return ensurePrivateDir(paths.AccountDir)
}

func ensurePrivateFile(path string) error {
	file, err := os.OpenFile(path, os.O_RDWR|os.O_CREATE, privateFilePerm)
	if err != nil {
		return fmt.Errorf("open private file: %w: %w", ErrUnavailable, err)
	}
	chmodErr := file.Chmod(privateFilePerm)
	closeErr := file.Close()
	if chmodErr != nil {
		return fmt.Errorf("chmod private file: %w: %w", ErrUnavailable, chmodErr)
	}
	if closeErr != nil {
		return fmt.Errorf("close private file: %w: %w", ErrUnavailable, closeErr)
	}
	return nil
}

// removeDatabaseFiles removes SQLite WAL sidecars before the main database file
// so any sidecar unlink failure leaves the main database intact for retry (ADR 0029).
func removeDatabaseFiles(databasePath string) error {
	orderedPaths := [3]string{
		databasePath + "-wal",
		databasePath + "-shm",
		databasePath,
	}
	for _, path := range orderedPaths {
		if err := removeFileIfPresent(path); err != nil {
			return err
		}
	}
	return nil
}

func removeFileIfPresent(path string) error {
	err := os.Remove(path)
	if err == nil || errors.Is(err, os.ErrNotExist) {
		return nil
	}
	return fmt.Errorf("remove cache file: %w: %w", ErrUnavailable, err)
}
