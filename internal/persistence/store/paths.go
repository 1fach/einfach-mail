package store

import (
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"
	"syscall"

	"github.com/egoist/mygo"
)

const (
	AppDirName = "einfach-mail"

	mailCacheDirName       = "mail-cache"
	databaseFileName       = "mail.db"
	accountLockFileName    = "mail-cache.lock"
	lifecycleLockFileName  = "mail-cache.lifecycle.lock"
	initLockFileName       = "mail-cache.lock.init"
	preMigrationSuffix     = ".pre-migration"
	rollbackManifestSuffix = ".rollback.json"
	tempSuffix             = ".tmp"
	credentialKeyPrefix    = "mail-cache-key-"

	privateDirPerm  = 0o700
	privateFilePerm = 0o600
)

type AccountPaths struct {
	AccountDir        string
	DatabasePath      string
	AccountLockPath   string
	LifecycleLockPath string
	InitLockPath      string
	CredentialKey     string
	// PreMigrationBackupPath is the encrypted copy of the database from before
	// the last forward migration.
	PreMigrationBackupPath string
	// RollbackManifestPath describes the backup and when it may be restored.
	RollbackManifestPath string
}

func (p AccountPaths) preMigrationTempPath() string {
	return p.PreMigrationBackupPath + tempSuffix
}

func (p AccountPaths) rollbackManifestTempPath() string {
	return p.RollbackManifestPath + tempSuffix
}

// DatabaseIdentity lets removal refuse to unlink a file that was replaced
// externally.
type DatabaseIdentity struct {
	Dev uint64
	Ino uint64
}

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

	databasePath := filepath.Join(accountDir, databaseFileName)
	return AccountPaths{
		AccountDir:             accountDir,
		DatabasePath:           databasePath,
		AccountLockPath:        filepath.Join(accountDir, accountLockFileName),
		LifecycleLockPath:      filepath.Join(accountDir, lifecycleLockFileName),
		InitLockPath:           filepath.Join(accountDir, initLockFileName),
		CredentialKey:          credentialKeyPrefix + accountHash,
		PreMigrationBackupPath: databasePath + preMigrationSuffix,
		RollbackManifestPath:   databasePath + rollbackManifestSuffix,
	}, nil
}

func ReadDatabaseIdentity(path string) (DatabaseIdentity, error) {
	info, err := os.Stat(path)
	if err != nil {
		return DatabaseIdentity{}, fmt.Errorf("stat database identity: %w: %w", ErrUnavailable, err)
	}
	return identityFromFileInfo(info)
}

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

// EncryptedDataExists reports whether any file that holds encrypted cache data
// exists: the database, its sidecars and the pre-migration backup.
func EncryptedDataExists(databasePath string) (bool, error) {
	candidates := [5]string{
		databasePath,
		databasePath + "-wal",
		databasePath + "-shm",
		databasePath + preMigrationSuffix,
		databasePath + preMigrationSuffix + tempSuffix,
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
	_, err := os.Lstat(path)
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

// backupOrphanExists reports a pre-migration backup without a main database.
func backupOrphanExists(paths AccountPaths) (bool, error) {
	for _, path := range [2]string{paths.PreMigrationBackupPath, paths.preMigrationTempPath()} {
		exists, err := pathExists(path)
		if err != nil || exists {
			return exists, err
		}
	}
	return false, nil
}

// backupFileCount is how many leading entries of removeDatabaseFiles' order are
// the backup, the manifest and their temporary files.
const backupFileCount = 4

// removeDatabaseFiles removes the rollback manifest, the backup and the WAL
// sidecars before the main database, so a failed unlink leaves the main
// database intact for retry and a backup never outlives it.
func removeDatabaseFiles(databasePath string) error {
	orderedPaths := [7]string{
		databasePath + rollbackManifestSuffix + tempSuffix,
		databasePath + preMigrationSuffix + tempSuffix,
		databasePath + rollbackManifestSuffix,
		databasePath + preMigrationSuffix,
		databasePath + "-wal",
		databasePath + "-shm",
		databasePath,
	}
	for i, path := range orderedPaths {
		if err := removeFileIfPresent(path); err != nil {
			return err
		}
		if i == backupFileCount-1 || i == len(orderedPaths)-2 {
			// Persist artifact and sidecar deletion before unlinking the main file.
			if err := syncDir(filepath.Dir(databasePath)); err != nil {
				return err
			}
		}
	}
	return syncDir(filepath.Dir(databasePath))
}

func removeFileIfPresent(path string) error {
	err := os.Remove(path)
	if err == nil || errors.Is(err, os.ErrNotExist) {
		return nil
	}
	return fmt.Errorf("remove cache file: %w: %w", ErrUnavailable, err)
}

// openRegularFile opens an existing regular file for reading. It refuses
// symlinks and special files, so a swapped path never redirects a read.
func openRegularFile(path string) (*os.File, error) {
	file, err := os.OpenFile(path, os.O_RDONLY|syscall.O_NOFOLLOW|syscall.O_NONBLOCK, 0)
	if err != nil {
		return nil, err
	}
	info, err := file.Stat()
	if err != nil {
		_ = file.Close()
		return nil, err
	}
	if !info.Mode().IsRegular() {
		_ = file.Close()
		return nil, fmt.Errorf("%w: not a regular file", ErrInvalidData)
	}
	return file, nil
}

// hashRegularFile returns the hex SHA-256 of a regular file.
func hashRegularFile(path string) (string, error) {
	file, err := openRegularFile(path)
	if err != nil {
		return "", err
	}
	defer func() { _ = file.Close() }()
	hasher := sha256.New()
	if _, err := io.Copy(hasher, file); err != nil {
		return "", err
	}
	return hex.EncodeToString(hasher.Sum(nil)), nil
}

// writeFileAtomically writes through a 0600 temporary file that is synced
// before it replaces path, then syncs the directory so the rename is durable.
func writeFileAtomically(path, tempPath string, write func(io.Writer) error) error {
	if err := removeFileIfPresent(tempPath); err != nil {
		return err
	}
	file, err := os.OpenFile(tempPath, os.O_WRONLY|os.O_CREATE|os.O_EXCL|syscall.O_NOFOLLOW, privateFilePerm)
	if err != nil {
		return fmt.Errorf("create temporary file: %w: %w", ErrUnavailable, err)
	}
	writeErr := file.Chmod(privateFilePerm)
	if writeErr == nil {
		writeErr = write(file)
	}
	if writeErr == nil {
		writeErr = file.Sync()
	}
	closeErr := file.Close()
	if writeErr == nil {
		writeErr = closeErr
	}
	if writeErr == nil {
		writeErr = os.Rename(tempPath, path)
	}
	if writeErr != nil {
		_ = os.Remove(tempPath)
		return fmt.Errorf("write file atomically: %w: %w", ErrUnavailable, writeErr)
	}
	return syncDir(filepath.Dir(path))
}

// syncDir makes renames and unlinks in dir durable.
func syncDir(dir string) error {
	handle, err := os.OpenFile(dir, os.O_RDONLY|syscall.O_DIRECTORY, 0)
	if err != nil {
		return fmt.Errorf("open directory for sync: %w: %w", ErrUnavailable, err)
	}
	syncErr := handle.Sync()
	closeErr := handle.Close()
	if syncErr != nil {
		return fmt.Errorf("sync directory: %w: %w", ErrUnavailable, syncErr)
	}
	if closeErr != nil {
		return fmt.Errorf("close directory: %w: %w", ErrUnavailable, closeErr)
	}
	return nil
}
