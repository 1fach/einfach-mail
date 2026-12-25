---
name: formal-verify-cache-lifecycle
description: Formally verify encrypted per-account SQLite cache lifecycle, Linux flock(2) upgrades, key deletion ordering, and safe cache removal invariants with TLA+ and TLC. Use whenever changing internal/persistence/store or internal/persistence/crypto.
---

# Formal Verify: Encrypted Cache Lifecycle & Safe Removal

Use this skill whenever a change touches account cache opening, closing, locking, database file removal, encryption-key loading/deletion, or pending-marker safety checks. It runs a TLA+ model checked by TLC against the state machine implemented in Go.

## Coverage Record & Sync Commit

- **Sync commit:** `11fba9e` (last commit at which the TLA+ model was confirmed to match the Go code)
- **Covered Go files and functions:**

| Go File | Covered Symbols | TLA+ Correspondence |
| --- | --- | --- |
| `internal/persistence/store/lifecycle.go` | `LifecycleRegistry`, `AcquireShared`, `AcquireInit`, `AcquireOpenExclusiveGate`, `TryAcquireOpenExclusiveGate`, `LifecycleGate.RestoreSharedForOpen`, `LifecycleGate.AbortForOpen`, `AcquireRemovalGate`, `AcquireUnopenedRemoval`, `SharedLease.Release`, `LifecycleGate.RestoreShared`, `LifecycleGate.CompleteRemoval`, `beginRemoval`, `rollbackFailedUpgrade`, `sealAccount` | `OpenStart`..`OpenReleaseLease`, `OpenBeginExclusive` through `OpenAbortExclusive`, `RemBegin`..`RemComplete`, `UnopenRemStart`..`UnopenRemComplete`, `regReaders`, `regRemoving`, `regSealed`, `regRetainedLifecycleLock` |
| `internal/persistence/store/store.go` | `Manager.Open`, `openWithLease`, `openForRemoval`, `Manager.Remove`, `removeAbsentAccount`, `AccountDB.Close`, `AccountDB.Remove` (serialized via `AccountDB.lifecycleMu`), `verifyRemovable`, `restoreOnAbort` | `OpenCreateDB`, `OpenForUse`, `OpenForRemoval`, `CloseHandle`, `RemBegin`, `RemVerifyRemovable`, `RemCloseDB`, `UnopenRemRecheck` |
| `internal/persistence/store/flock.go` | `lockFileShared`, `lockFileExclusive`, `tryUpgradeExclusive`, `restoreShared`, `unlock` | `lifeFlock`, `acctFlock`, `initFlock`, Linux `LOCK_SH -> LOCK_EX` drop & `restoreShared` failure paths |
| `internal/persistence/store/paths.go` | `EncryptedDataExists`, `ReadDatabaseIdentity`, `DatabaseIdentity.MatchesPath`, `removeDatabaseFiles` | `EncryptedDataExists`, `handleIdentity`, `RemUnlinkBackup`, `RemUnlinkWAL`, `RemUnlinkSHM`, `RemUnlinkDB`, `ExternalReplaceDB` |
| `internal/persistence/store/rollback.go` | `openAtTargetSchema`, `reconcileExclusively`, `migrateBehindBackup`, `restorePreMigrationBackup`, `pruneStaleRollbackFiles` | `backupState`, `OpenRefuseNewer`, `OpenPrepareBackup`, `OpenMigrate`, `OpenRollbackUnlinkSidecars`, `OpenRollbackReplace`, `OpenPruneBackup` |
| `internal/persistence/store/migrations.go` and `internal/persistence/store/compatibility.go` | `applyMigrationsAtomically`, `repairSchemaInMigration`, parallel compatibility SQL | `OpenMigrate` |
| `internal/persistence/crypto/key.go` | `LoadOrCreateKey`, `DeleteKey` | `OpenCreateDB`, `OpenFailKeyOrFiles`, `RemDeleteKey`, `UnopenRemDelKey` |

Check whether any covered Go file changed since the sync commit before trusting an unchanged spec:

```sh
scripts/check-cache-lifecycle.sh --check-sync
```

Advance `SYNC_COMMIT` in [scripts/check-cache-lifecycle.sh](../../../scripts/check-cache-lifecycle.sh) and in this file **only** after verifying that [formal/CacheLifecycle.tla](../../../formal/CacheLifecycle.tla) accurately models the updated Go code.

## Properties Verified

| Invariant | Promise (plain English) | Harm if broken |
| --- | --- | --- |
| `LockMutualExclusion` | No exclusive `LifecycleLock`, `AccountLock`, or `InitLock` overlaps any other holder's lock on that file. | Two writers or a remover and reader access or delete the same database concurrently. |
| `NoOrphanedKeyForCurrentDB` | Whenever encrypted database files exist on disk (without external DB replacement), the matching key remains in the secret store. | Deleting the key while DB files exist permanently destroys access to encrypted offline mail and recovery markers. |
| `NoSidecarWithoutMainDB` | Main `mail.db` is never unlinked while a backup, `-wal`, or `-shm` remains. | Unlinking `mail.db` first could leave encrypted files orphaned. |
| `NoRemovalWhileHandleOpen` | Exclusive migration, rollback, backup pruning, and cache removal run with no open handles. | Deleting files or keys beneath an open handle causes data corruption or silent writes to an unlinked inode. |
| `NoRemovalWithPendingRecovery` | Cache removal never proceeds past `verifyRemovable` while a pending send or unresolved calendar creation marker exists. | Unsent send/creation state is wiped before the user can resolve whether the provider dispatched it. |
| `NoRollbackLossOfPendingMarker` | Rollback can replace the newer cache only with a verified completed backup that contains the same recovery marker state. | A restore could drop evidence that a provider write may already have dispatched. |
| `NoRollbackDuringRemoval` | Opening a cache for removal never migrates, rolls back, or prunes it. | A removal attempt could change or replace the cache before checking recovery markers. |
| `NoRemovalOfReplacedDatabase` | Removal never unlinks `mail.db` if the on-disk file was replaced by a different inode than `handleIdentity`. | An externally restored or replaced database file is silently deleted. |
| `OpenHandleProtectedByLockOrSeal` | Every open handle is guarded by `AccountLock`, an active `LifecycleLock(EX)` upgrade/abort, or an irreversibly sealed registry. | A no-open removal could delete an active handle's cache underneath it after a failed Linux `flock` conversion. |
| `SealedIntegrity` | Sealing the account always retains the exclusive `LifecycleLock` and keeps `regRemoving` true to block opens and removals. | A failed lock restore could leak half-closed handles or permit concurrent opens while `AccountLock` is lost. |
| `NoUnexpectedSealWithoutOSFailure` | Irreversible account sealing occurs only when the OS itself fails `restoreShared`, never from normal in-process concurrency. | A normal `Close()` racing with `Remove()` permanently locks the account out (`ErrInUse`) until process exit. |

### Known Baseline Findings (Open, Verified in Go)

At sync commit `11fba9e`, TLC explored 1,723,500 distinct states with the config that omits the known finding. It confirmed the remaining invariants and deadlock check, including `NoRollbackLossOfPendingMarker` and `NoRollbackDuringRemoval`. `NoUnexpectedSealWithoutOSFailure` was resolved in `4698bfbfc62` by serializing `AccountDB.Close` and `AccountDB.Remove` with `AccountDB.lifecycleMu`. One open finding reproduces against real Go under `go test -race`:

1. **`NoRemovalOfReplacedDatabase` violates after 16 transitions at state 17 (uncoordinated external replace TOCTOU):** `verifyRemovable` checks `a.identity.MatchesPath` before closing SQLite and deleting `-wal`, `-shm`, and `mail.db` via `os.Remove`. An uncoordinated external process that swaps `mail.db` after `verifyRemovable` passes will have its replacement file unlinked (Linux `flock` is advisory).

Do **not** weaken `NoRemovalOfReplacedDatabase` to make TLC green while this behavior remains in the Go code. Report it accurately when evaluating unrelated changes, or fix the Go code first if directed by the user and then update the sync commit.

## Bounds, Assumptions & Exclusions

- **Actor bound:** `InProc = {p1, p2}` (two concurrent in-process goroutines sharing `LifecycleRegistry` on one account directory) plus `Ext = ext` (one separate OS process sharing OS `flock(2)`, disk files, and `SecretStore`).
- **Generation & marker bounds:** External DB replacement (`ExternalReplaceDB`) is bounded to at most once (`v1 -> v2`, `k1 -> k2`). Pending recovery markers (`TogglePendingMarker`) assume application-layer serialization via `ReservationRegistry` (`internal/application/shared/reservations.go`): markers are mutated only while a handle is at `"handle_open"`, not by raw `AccountDB.DB()` calls bypassing reservations mid-`Remove()`.
- **Rollback abstraction:** Open chooses a build schema and a use or removal mode. Each forward attempt snapshots the current marker, and an atomic migration either preserves the original schema or commits the target schema. A failed publication leaves the backup ineligible. A later write, including a marker change, invalidates the completed backup. Pruning takes the exclusive gate and leaves the backup in place if eligibility cannot be determined. The model combines the backup and manifest into one state, folds rollback sidecar unlinks into one action, and abstracts hash verification, missing or malformed individual files, temporary files, and directory sync. The separate `dbFile` value tracks the restored inode.
- **Excluded from this TLA+ model:** Internal SQLite B-tree/Adiantum page cryptography (`ncruces/go-sqlite3`), individual schema SQL migrations, macOS/Windows locking backends, OS Keyring/Secret Service D-Bus transport internals, and application mail-send recovery (`internal/application/mail/send.go`).

## How to Run

Run the model checker from the repository root:

```sh
scripts/check-cache-lifecycle.sh
```

TLC stops at the first violation, so while the known `NoRemovalOfReplacedDatabase` finding is open, the default run halts there and never explores the other invariants. Confirm every other invariant over the full state space with the config that omits only that one invariant (expect TLC status `0` and the baseline distinct-state count):

```sh
scripts/check-cache-lifecycle.sh \
  --config formal/CacheLifecycle.without-known-finding.cfg
```

Delete `CacheLifecycle.without-known-finding.cfg` once the Go code fixes the finding and the default config passes.

The `formal-verify-write-safety` skill cross-checks this model with the pinned `everystate` `v0.4.13` checker, and `scripts/check-linux-local.sh` runs it when `formal/` or `scripts/check-everystate.sh` changed, and always with `--all`. `everystate` finds the same `1723500` distinct states for `CacheLifecycle.without-known-finding.cfg`, and it reproduces the `NoRemovalOfReplacedDatabase` violation after 16 transitions at state 17 (exit status `12`) with `CacheLifecycle.cfg`:

```sh
scripts/check-everystate.sh --model cache
```

Requirements (auto-checked by the script):
- Java 11+ (`Temurin 25` at `/usr/lib/jvm/java-25-temurin-jdk/bin/java` or `JAVA` / `PATH`).
- Pinned `tla2tools.jar` `v1.7.4` (`SHA-256: 936a262061c914694dfd669a543be24573c45d5aa0ff20a8b96b23d01e050e88`), automatically downloaded to `${XDG_CACHE_HOME:-$HOME/.cache}/einfach-mail-formal/tla2tools-1.7.4.jar` on first run if `TLA2TOOLS` is unset.

Check whether covered Go files drifted from the sync commit:

```sh
scripts/check-cache-lifecycle.sh --check-sync
```

## Reading Results

Read every TLC result with the pstack `/statechart` skill against [formal/CacheLifecycle.tla](../../../formal/CacheLifecycle.tla), [formal/CacheLifecycle.cfg](../../../formal/CacheLifecycle.cfg), and the plain-English view module [formal/CacheLifecycle.view.mjs](../../../formal/CacheLifecycle.view.mjs). `/statechart` turns each counterexample into its shortest operator-readable sequence and draws a Mermaid state chart of transitions and breaking states.

## Distinguishing a Real Bug from a Modeling Error & Updating the Model

1. **Inspect `--check-sync`:** If covered Go files changed since `11fba9e`, compare the Go diff against [formal/CacheLifecycle.tla](../../../formal/CacheLifecycle.tla) first.
2. **Replay every new violation in Go:** Translate TLC's numbered shortest trace step by step into a synthetic Go test in `internal/persistence/store` (run with `go test -v -race`) before claiming a bug or editing the spec:
   - If the Go code reproduces the counterexample, **report the real bug** with the Go trace; never weaken an invariant or hide the transition in TLA+.
   - If Go forbids that transition (for example, a newly added mutex or reordered lock check prevents the modeled step), fix the diverging TLA+ action so it matches Go faithfully.
3. **Move `SYNC_COMMIT` forward** in both [scripts/check-cache-lifecycle.sh](../../../scripts/check-cache-lifecycle.sh) and this `SKILL.md` only after confirming the TLA+ model matches the committed Go code and rerunning the checker + `/statechart`.
