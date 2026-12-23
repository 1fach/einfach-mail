package store

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"net/url"
	"path/filepath"
	"strings"
	"sync"

	"github.com/ncruces/go-sqlite3"
	"github.com/ncruces/go-sqlite3/driver"
	_ "github.com/ncruces/go-sqlite3/vfs/adiantum"

	"einfach-mail/internal/persistence/crypto"
)

const busyTimeoutPragma = "PRAGMA busy_timeout = 5000"

type Options struct {
	DataRoot string
	// Secrets defaults to MyGoSecretStore.
	Secrets crypto.SecretStore
	// Registry defaults to a new LifecycleRegistry.
	Registry *LifecycleRegistry
}

type Manager struct {
	dataRoot string
	secrets  crypto.SecretStore
	registry *LifecycleRegistry
}

func NewManager(opts Options) (*Manager, error) {
	dataRoot, err := ResolveDataRoot(opts.DataRoot)
	if err != nil {
		return nil, err
	}
	secrets := opts.Secrets
	if secrets == nil {
		secrets = crypto.NewMyGoSecretStore(crypto.DefaultCredentialService)
	}
	registry := opts.Registry
	if registry == nil {
		registry = NewLifecycleRegistry()
	}
	return &Manager{
		dataRoot: dataRoot,
		secrets:  secrets,
		registry: registry,
	}, nil
}

func (m *Manager) DataRoot() string {
	return m.dataRoot
}

func (m *Manager) Registry() *LifecycleRegistry {
	return m.registry
}

func (m *Manager) PathsForAccount(accountID string) (AccountPaths, error) {
	return PathsForAccount(m.dataRoot, accountID)
}

type AccountDB struct {
	accountID string
	paths     AccountPaths
	identity  DatabaseIdentity
	secrets   crypto.SecretStore
	registry  *LifecycleRegistry
	lease     *SharedLease
	keys      *keyHolder

	lifecycleMu sync.Mutex
	mu          sync.Mutex
	db          *sql.DB
	closed      bool
}

// Open creates the cache if needed. The handle holds a shared account lease
// until it is closed.
func (m *Manager) Open(ctx context.Context, accountID string) (*AccountDB, error) {
	paths, err := m.PathsForAccount(accountID)
	if err != nil {
		return nil, err
	}
	if err := ensurePrivateAccountHierarchy(paths); err != nil {
		return nil, err
	}

	lease, err := m.registry.AcquireShared(paths)
	if err != nil {
		return nil, err
	}
	var succeeded bool
	defer func() {
		if !succeeded {
			_ = lease.Release()
		}
	}()

	initLock, err := m.registry.AcquireInit(paths)
	if err != nil {
		return nil, err
	}
	defer func() { _ = initLock.Release() }()

	accountDB, err := m.openLocked(ctx, accountID, paths, lease)
	if err != nil {
		return nil, err
	}
	succeeded = true
	return accountDB, nil
}

func (m *Manager) openLocked(
	ctx context.Context,
	accountID string,
	paths AccountPaths,
	lease *SharedLease,
) (*AccountDB, error) {
	exists, err := EncryptedDataExists(paths.DatabasePath)
	if err != nil {
		return nil, err
	}
	key, err := crypto.LoadOrCreateKey(m.secrets, paths.CredentialKey, exists)
	if err != nil {
		return nil, mapKeyError(err)
	}
	if err := ensurePrivateFile(paths.DatabasePath); err != nil {
		key.Zero()
		return nil, err
	}

	holder := &keyHolder{key: key}
	db, err := openEncryptedSQLite(ctx, paths.DatabasePath, holder)
	if err != nil {
		holder.zero()
		return nil, err
	}

	var ready bool
	defer func() {
		if !ready {
			_ = closeDBAndZeroKey(db, holder)
		}
	}()

	if err := ApplySchema(ctx, db); err != nil {
		return nil, err
	}
	identity, err := ReadDatabaseIdentity(paths.DatabasePath)
	if err != nil {
		return nil, err
	}

	ready = true
	return &AccountDB{
		accountID: accountID,
		paths:     paths,
		identity:  identity,
		secrets:   m.secrets,
		registry:  m.registry,
		lease:     lease,
		keys:      holder,
		db:        db,
	}, nil
}

// Remove deletes an account's cache files and key. It fails while a handle is
// open.
func (m *Manager) Remove(ctx context.Context, accountID string) error {
	paths, err := m.PathsForAccount(accountID)
	if err != nil {
		return err
	}
	exists, err := EncryptedDataExists(paths.DatabasePath)
	if err != nil {
		return err
	}
	if exists {
		return m.removeExistingAccount(ctx, accountID)
	}
	return m.removeAbsentAccount(paths)
}

func (m *Manager) removeExistingAccount(ctx context.Context, accountID string) error {
	opened, err := m.Open(ctx, accountID)
	if err != nil {
		return err
	}
	if err := opened.Remove(ctx); err != nil {
		_ = opened.Close()
		return err
	}
	return nil
}

func (m *Manager) removeAbsentAccount(paths AccountPaths) error {
	if err := ensurePrivateAccountHierarchy(paths); err != nil {
		return err
	}
	gate, err := m.registry.AcquireUnopenedRemoval(paths)
	if err != nil {
		return err
	}
	defer func() { _ = gate.CompleteRemoval() }()

	exists, err := EncryptedDataExists(paths.DatabasePath)
	if err != nil {
		return err
	}
	if exists {
		// Another handle created the database before we took the exclusive gate.
		return ErrInUse
	}
	if err := crypto.DeleteKey(m.secrets, paths.CredentialKey); err != nil {
		return fmt.Errorf("remove cache key: %w: %w", ErrUnavailable, err)
	}
	return nil
}

func (a *AccountDB) AccountID() string {
	return a.accountID
}

func (a *AccountDB) Paths() AccountPaths {
	return a.paths
}

func (a *AccountDB) Identity() DatabaseIdentity {
	return a.identity
}

// DB returns nil once the handle is closed.
func (a *AccountDB) DB() *sql.DB {
	a.mu.Lock()
	defer a.mu.Unlock()
	if a.closed {
		return nil
	}
	return a.db
}

func (a *AccountDB) CheckAccountScope(accountID string) error {
	if accountID != a.accountID {
		return ErrAccountMismatch
	}
	return nil
}

// Close is idempotent.
func (a *AccountDB) Close() error {
	a.lifecycleMu.Lock()
	defer a.lifecycleMu.Unlock()

	db, alreadyClosed := a.markClosed()
	if alreadyClosed {
		return nil
	}
	closeErr := closeDBAndZeroKey(db, a.keys)
	leaseErr := a.lease.Release()
	if closeErr != nil {
		return fmt.Errorf("close account database: %w: %w", ErrUnavailable, closeErr)
	}
	return leaseErr
}

// Remove is blocked by another open handle or a pending recovery marker. It
// deletes the key only after every database file is gone.
func (a *AccountDB) Remove(ctx context.Context) error {
	a.lifecycleMu.Lock()
	defer a.lifecycleMu.Unlock()

	db, err := a.activeDB()
	if err != nil {
		return err
	}

	gate, err := a.registry.AcquireRemovalGate(a.lease)
	if err != nil {
		return err
	}
	defer gate.Close()

	if err := a.verifyRemovable(ctx, db); err != nil {
		return restoreOnAbort(gate, err)
	}

	closedDB, alreadyClosed := a.markClosed()
	if alreadyClosed {
		_ = gate.CompleteRemoval()
		return ErrClosed
	}
	if err := closeDBAndZeroKey(closedDB, a.keys); err != nil {
		_ = gate.CompleteRemoval()
		return fmt.Errorf("close database before removal: %w: %w", ErrUnavailable, err)
	}
	if err := removeDatabaseFiles(a.paths.DatabasePath); err != nil {
		// Keep the key so the user can fix the filesystem problem and retry.
		_ = gate.CompleteRemoval()
		return err
	}
	if err := crypto.DeleteKey(a.secrets, a.paths.CredentialKey); err != nil {
		_ = gate.CompleteRemoval()
		return fmt.Errorf("delete cache encryption key: %w: %w", ErrUnavailable, err)
	}
	return gate.CompleteRemoval()
}

func (a *AccountDB) activeDB() (*sql.DB, error) {
	a.mu.Lock()
	defer a.mu.Unlock()
	if a.closed || a.db == nil {
		return nil, ErrClosed
	}
	return a.db, nil
}

func (a *AccountDB) markClosed() (*sql.DB, bool) {
	a.mu.Lock()
	defer a.mu.Unlock()
	if a.closed {
		return nil, true
	}
	a.closed = true
	db := a.db
	a.db = nil
	return db, false
}

func (a *AccountDB) verifyRemovable(ctx context.Context, db *sql.DB) error {
	matches, err := a.identity.MatchesPath(a.paths.DatabasePath)
	if err != nil {
		return err
	}
	if !matches {
		return fmt.Errorf("database file identity changed: %w", ErrUnavailable)
	}

	hasPendingSend, err := hasPendingMailSend(ctx, db, a.accountID)
	if err != nil {
		return err
	}
	if hasPendingSend {
		return ErrPendingMailSend
	}

	hasPendingCreation, err := hasUnresolvedCalendarCreation(ctx, db, a.accountID)
	if err != nil {
		return err
	}
	if hasPendingCreation {
		return ErrPendingCalendarEventCreation
	}
	return nil
}

func hasPendingMailSend(ctx context.Context, db *sql.DB, accountID string) (bool, error) {
	var exists bool
	err := db.QueryRowContext(
		ctx,
		`SELECT EXISTS (SELECT 1 FROM mail_pending_send WHERE account_id = ?1)`,
		accountID,
	).Scan(&exists)
	if err != nil {
		return false, fmt.Errorf("check pending mail send marker: %w: %w", ErrUnavailable, err)
	}
	return exists, nil
}

func hasUnresolvedCalendarCreation(ctx context.Context, db *sql.DB, accountID string) (bool, error) {
	var exists bool
	err := db.QueryRowContext(
		ctx,
		`SELECT EXISTS (
			SELECT 1 FROM calendar_pending_event_creation
			WHERE account_id = ?1 AND resolution = 'unresolved'
		)`,
		accountID,
	).Scan(&exists)
	if err != nil {
		return false, fmt.Errorf("check pending calendar creation marker: %w: %w", ErrUnavailable, err)
	}
	return exists, nil
}

func restoreOnAbort(gate *LifecycleGate, cause error) error {
	if restoreErr := gate.RestoreShared(); restoreErr != nil {
		return fmt.Errorf("restore shared lock after %w: %w", cause, restoreErr)
	}
	return cause
}

func closeDBAndZeroKey(db *sql.DB, holder *keyHolder) error {
	var closeErr error
	if db != nil {
		closeErr = db.Close()
	}
	holder.zero()
	return closeErr
}

func mapKeyError(err error) error {
	if errors.Is(err, crypto.ErrMissingKey) {
		return fmt.Errorf("account cache key missing: %w", ErrMissingEncryptionKey)
	}
	return fmt.Errorf("account cache key unavailable: %w: %w", ErrUnavailable, err)
}

type keyHolder struct {
	mu     sync.RWMutex
	key    *crypto.Key
	closed bool
}

func (h *keyHolder) applyHexKey(conn *sqlite3.Conn) error {
	h.mu.RLock()
	defer h.mu.RUnlock()

	if h.closed || h.key == nil {
		return ErrClosed
	}
	// Pass the key by PRAGMA, not in the URI, so vfs.Filename.URIParameters never
	// exposes it.
	return conn.Exec("PRAGMA hexkey='" + h.key.Hex() + "'")
}

func (h *keyHolder) zero() {
	if h == nil {
		return
	}
	h.mu.Lock()
	defer h.mu.Unlock()
	h.closed = true
	if h.key != nil {
		h.key.Zero()
		h.key = nil
	}
}

func openEncryptedSQLite(ctx context.Context, databasePath string, holder *keyHolder) (*sql.DB, error) {
	dsn := adiantumDSN(databasePath)
	db, err := driver.Open(dsn, func(conn *sqlite3.Conn) error {
		return configureSQLiteConnection(conn, holder)
	})
	if err != nil {
		return nil, fmt.Errorf("open encrypted sqlite: %w: %w", ErrUnavailable, err)
	}
	if err := verifyKeyAndEnableWAL(ctx, db); err != nil {
		_ = db.Close()
		return nil, err
	}
	return db, nil
}

func configureSQLiteConnection(conn *sqlite3.Conn, holder *keyHolder) error {
	if err := holder.applyHexKey(conn); err != nil {
		return err
	}
	for _, pragma := range [3]string{
		busyTimeoutPragma,
		"PRAGMA foreign_keys = ON",
		"PRAGMA temp_store = memory",
	} {
		if err := conn.Exec(pragma); err != nil {
			return err
		}
	}
	return nil
}

func verifyKeyAndEnableWAL(ctx context.Context, db *sql.DB) error {
	// Check the key with a read before enabling WAL, so a wrong key leaves an
	// existing database unmodified.
	if _, err := SchemaVersion(ctx, db); err != nil {
		return fmt.Errorf("verify encrypted database key: %w", err)
	}
	var journalMode string
	if err := db.QueryRowContext(ctx, "PRAGMA journal_mode = WAL").Scan(&journalMode); err != nil {
		return fmt.Errorf("enable WAL journal mode: %w: %w", ErrUnavailable, err)
	}
	if !strings.EqualFold(journalMode, "wal") {
		return fmt.Errorf("unexpected journal mode %q: %w", journalMode, ErrUnavailable)
	}
	return nil
}

func adiantumDSN(databasePath string) string {
	uri := &url.URL{
		Scheme:   "file",
		Path:     filepath.ToSlash(databasePath),
		RawQuery: "vfs=adiantum",
	}
	return uri.String()
}
