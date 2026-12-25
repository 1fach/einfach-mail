---- MODULE CacheLifecycle ----
\* Formal TLA+ specification of the encrypted per-account SQLite cache
\* lifecycle, OS flock(2) locking, and safe removal protocol in:
\*   - internal/persistence/store/lifecycle.go
\*   - internal/persistence/store/store.go
\*   - internal/persistence/store/flock.go
\*   - internal/persistence/store/paths.go
\*   - internal/persistence/store/rollback.go
\*   - internal/persistence/crypto/key.go

EXTENDS Naturals, FiniteSets, Sequences, TLC

CONSTANTS
    InProc,     \* Symmetric set of in-process goroutine actors sharing LifecycleRegistry, e.g. {p1, p2}
    Ext         \* Separate OS process actor sharing filesystem, flocks, and SecretStore

PermutationsInProc == Permutations(InProc)

VARIABLES
    \* OS filesystem & SecretStore state
    dbFile,             \* Inode identity: "none" | "v1" | "restored" | "v2" (external)
    liveSchema,         \* "none" | "s1" | "s2"
    backupState,        \* "none" | "migrating" | "migrated" (manifest and encrypted copy)
    backupMarker,       \* BOOLEAN (marker in the pre-migration snapshot)
    postMigrationWrite, \* BOOLEAN (digest or WAL no longer proves rollback safe)
    walFile,            \* BOOLEAN
    shmFile,            \* BOOLEAN
    dbKeyId,            \* "none" | "k1" | "k2" (key protecting dbFile)
    secretKey,          \* "none" | "k1" | "k2" (key in SecretStore)
    dbReplaced,         \* BOOLEAN (bounds external DB replacement to keep model finite)
    hasPendingMarker,   \* BOOLEAN (mail_pending_send or unresolved calendar creation)

    \* Linux advisory flock(2) state per actor (each Open/Remove opens its own fd)
    lifeFlock,          \* [Actors -> {"NONE", "SH", "EX"}]
    acctFlock,          \* [Actors -> {"NONE", "SH", "EX"}]
    initFlock,          \* [Actors -> {"NONE", "EX"}]

    \* In-process LifecycleRegistry state (internal/persistence/store/lifecycle.go)
    regReaders,                 \* 0..Cardinality(InProc)
    regRemoving,                \* BOOLEAN
    regSealed,                  \* BOOLEAN
    regRetainedLifecycleLock,   \* BOOLEAN

    \* Per-actor handle & control state
    openTarget,         \* [Actors -> {"s1", "s2"}]
    openMode,           \* [Actors -> {"use", "remove"}]
    handleOpen,         \* [Actors -> BOOLEAN]
    handleIdentity,     \* [Actors -> inode identity]
    pc,                 \* [Actors -> program counter]
    osRestoreFailed     \* BOOLEAN (whether an OS-level flock restoreShared error occurred)

Actors == InProc \cup {Ext}

vars == <<
    liveSchema, backupMarker, postMigrationWrite, openTarget, openMode,
    dbFile, backupState, walFile, shmFile, dbKeyId, secretKey, dbReplaced, hasPendingMarker,
    lifeFlock, acctFlock, initFlock,
    regReaders, regRemoving, regSealed, regRetainedLifecycleLock,
    handleOpen, handleIdentity, pc, osRestoreFailed
>>

EncryptedDataExists == dbFile /= "none" \/ walFile \/ shmFile \/ backupState /= "none"

NextKeyId == IF dbReplaced THEN "k2" ELSE "k1"
NextDbVer == IF dbReplaced THEN "v2" ELSE "v1"

TypeOK ==
    /\ dbFile \in {"none", "v1", "restored", "v2"}
    /\ liveSchema \in {"none", "s1", "s2"}
    /\ (liveSchema = "none") = (dbFile = "none")
    /\ backupState \in {"none", "migrating", "migrated"}
    /\ backupMarker \in BOOLEAN
    /\ postMigrationWrite \in BOOLEAN
    /\ openTarget \in [Actors -> {"s1", "s2"}]
    /\ openMode \in [Actors -> {"use", "remove"}]
    /\ walFile \in BOOLEAN
    /\ shmFile \in BOOLEAN
    /\ dbKeyId \in {"none", "k1", "k2"}
    /\ secretKey \in {"none", "k1", "k2"}
    /\ dbReplaced \in BOOLEAN
    /\ hasPendingMarker \in BOOLEAN
    /\ lifeFlock \in [Actors -> {"NONE", "SH", "EX"}]
    /\ acctFlock \in [Actors -> {"NONE", "SH", "EX"}]
    /\ initFlock \in [Actors -> {"NONE", "EX"}]
    /\ regReaders \in 0..Cardinality(InProc)
    /\ regRemoving \in BOOLEAN
    /\ regSealed \in BOOLEAN
    /\ regRetainedLifecycleLock \in BOOLEAN
    /\ handleOpen \in [Actors -> BOOLEAN]
    /\ handleIdentity \in [Actors -> {"none", "v1", "restored", "v2"}]
    /\ osRestoreFailed \in BOOLEAN
    /\ pc \in [Actors -> {
        "idle",
        "open_acq_life", "open_acq_acct", "open_unlock_life", "open_reg_reader",
        "open_fail_unlock_life", "open_fail_unlock_acct", "open_acq_init",
        "open_key_and_db", "open_release_init_ok", "open_release_init_fail",
        "open_release_lease", "open_exclusive_lock_life", "open_exclusive_upgrade",
        "open_exclusive_work", "open_exclusive_migrate", "open_rollback_replace",
        "open_prune_backup", "open_restore_shared", "open_ready_after_exclusive", "open_abort_exclusive",
        "handle_open",
        "rem_lock_life", "rem_upgrade_acct", "rem_rollback_restore",
        "rem_verify", "rem_close_db", "rem_unlink_backup", "rem_unlink_wal", "rem_unlink_shm",
        "rem_unlink_db", "rem_delete_key", "rem_complete",
        "unopen_lock_life", "unopen_lock_acct", "unopen_recheck",
        "unopen_del_key", "unopen_complete",
        "sealed_abort"
        }]

Init ==
    /\ dbFile = "none"
    /\ liveSchema = "none"
    /\ backupState = "none"
    /\ backupMarker = FALSE
    /\ postMigrationWrite = FALSE
    /\ openTarget = [a \in Actors |-> "s1"]
    /\ openMode = [a \in Actors |-> "use"]
    /\ walFile = FALSE
    /\ shmFile = FALSE
    /\ dbKeyId = "none"
    /\ secretKey = "none"
    /\ dbReplaced = FALSE
    /\ hasPendingMarker = FALSE
    /\ lifeFlock = [a \in Actors |-> "NONE"]
    /\ acctFlock = [a \in Actors |-> "NONE"]
    /\ initFlock = [a \in Actors |-> "NONE"]
    /\ regReaders = 0
    /\ regRemoving = FALSE
    /\ regSealed = FALSE
    /\ regRetainedLifecycleLock = FALSE
    /\ handleOpen = [a \in Actors |-> FALSE]
    /\ handleIdentity = [a \in Actors |-> "none"]
    /\ pc = [a \in Actors |-> "idle"]
    /\ osRestoreFailed = FALSE

-----------------------------------------------------------------------------
\* Open workflow: Manager.Open (store.go:98-181), AcquireShared & AcquireInit
\* (lifecycle.go:107-145), LoadOrCreateKey (crypto/key.go:106-135).

\* store.go:118 -> lifecycle.go:108 (ensureCanOpen)
OpenStart(a) ==
    /\ UNCHANGED <<liveSchema, backupMarker, postMigrationWrite, openTarget, openMode>>
    /\ pc[a] = "idle"
    /\ (a \in InProc => (~regSealed /\ ~regRemoving))
    /\ pc' = [pc EXCEPT ![a] = "open_acq_life"]
    /\ UNCHANGED <<dbFile, backupState, walFile, shmFile, dbKeyId, secretKey, dbReplaced, hasPendingMarker,
                   lifeFlock, acctFlock, initFlock, regReaders, regRemoving, regSealed,
                   regRetainedLifecycleLock, handleOpen, handleIdentity, osRestoreFailed>>

\* lifecycle.go:112 (lockFileShared LifecycleLockPath)
OpenLockLifeShared(a) ==
    /\ UNCHANGED <<liveSchema, backupMarker, postMigrationWrite, openTarget, openMode>>
    /\ pc[a] = "open_acq_life"
    /\ IF \E b \in Actors \ {a} : lifeFlock[b] = "EX"
       THEN \* Contention -> ErrInUse, stays idle
            /\ pc' = [pc EXCEPT ![a] = "idle"]
            /\ UNCHANGED <<dbFile, backupState, walFile, shmFile, dbKeyId, secretKey, dbReplaced, hasPendingMarker,
                           lifeFlock, acctFlock, initFlock, regReaders, regRemoving, regSealed,
                           regRetainedLifecycleLock, handleOpen, handleIdentity, osRestoreFailed>>
       ELSE /\ lifeFlock' = [lifeFlock EXCEPT ![a] = "SH"]
            /\ pc' = [pc EXCEPT ![a] = "open_acq_acct"]
            /\ UNCHANGED <<dbFile, backupState, walFile, shmFile, dbKeyId, secretKey, dbReplaced, hasPendingMarker,
                           acctFlock, initFlock, regReaders, regRemoving, regSealed,
                           regRetainedLifecycleLock, handleOpen, handleIdentity, osRestoreFailed>>

\* lifecycle.go:116-120 (lockFileShared AccountLockPath)
OpenLockAcctShared(a) ==
    /\ UNCHANGED <<liveSchema, backupMarker, postMigrationWrite, openTarget, openMode>>
    /\ pc[a] = "open_acq_acct"
    /\ IF \E b \in Actors \ {a} : acctFlock[b] = "EX"
       THEN /\ pc' = [pc EXCEPT ![a] = "open_fail_unlock_life"]
            /\ UNCHANGED <<dbFile, backupState, walFile, shmFile, dbKeyId, secretKey, dbReplaced, hasPendingMarker,
                           lifeFlock, acctFlock, initFlock, regReaders, regRemoving, regSealed,
                           regRetainedLifecycleLock, handleOpen, handleIdentity, osRestoreFailed>>
       ELSE /\ acctFlock' = [acctFlock EXCEPT ![a] = "SH"]
            /\ pc' = [pc EXCEPT ![a] = "open_unlock_life"]
            /\ UNCHANGED <<dbFile, backupState, walFile, shmFile, dbKeyId, secretKey, dbReplaced, hasPendingMarker,
                           lifeFlock, initFlock, regReaders, regRemoving, regSealed,
                           regRetainedLifecycleLock, handleOpen, handleIdentity, osRestoreFailed>>

\* lifecycle.go:118 (unlock lifecycleLock when accountLock failed)
OpenFailUnlockLife(a) ==
    /\ UNCHANGED <<liveSchema, backupMarker, postMigrationWrite, openTarget, openMode>>
    /\ pc[a] = "open_fail_unlock_life"
    /\ lifeFlock' = [lifeFlock EXCEPT ![a] = "NONE"]
    /\ pc' = [pc EXCEPT ![a] = "idle"]
    /\ UNCHANGED <<dbFile, backupState, walFile, shmFile, dbKeyId, secretKey, dbReplaced, hasPendingMarker,
                   acctFlock, initFlock, regReaders, regRemoving, regSealed,
                   regRetainedLifecycleLock, handleOpen, handleIdentity, osRestoreFailed>>

\* lifecycle.go:121 (unlock lifecycleLock after accountLock succeeded)
OpenUnlockLifeShared(a) ==
    /\ UNCHANGED <<liveSchema, backupMarker, postMigrationWrite, openTarget, openMode>>
    /\ pc[a] = "open_unlock_life"
    /\ lifeFlock' = [lifeFlock EXCEPT ![a] = "NONE"]
    /\ pc' = [pc EXCEPT ![a] = "open_reg_reader"]
    /\ UNCHANGED <<dbFile, backupState, walFile, shmFile, dbKeyId, secretKey, dbReplaced, hasPendingMarker,
                   acctFlock, initFlock, regReaders, regRemoving, regSealed,
                   regRetainedLifecycleLock, handleOpen, handleIdentity, osRestoreFailed>>

\* lifecycle.go:126-129, 385-394 (registerReader)
OpenRegisterReader(a) ==
    /\ UNCHANGED <<liveSchema, backupMarker, postMigrationWrite, openTarget, openMode>>
    /\ pc[a] = "open_reg_reader"
    /\ IF a \in InProc
       THEN IF regSealed \/ regRemoving
            THEN /\ pc' = [pc EXCEPT ![a] = "open_fail_unlock_acct"]
                 /\ UNCHANGED regReaders
            ELSE /\ regReaders' = regReaders + 1
                 /\ pc' = [pc EXCEPT ![a] = "open_acq_init"]
       ELSE /\ pc' = [pc EXCEPT ![a] = "open_acq_init"]
            /\ UNCHANGED regReaders
    /\ UNCHANGED <<dbFile, backupState, walFile, shmFile, dbKeyId, secretKey, dbReplaced, hasPendingMarker,
                   lifeFlock, acctFlock, initFlock, regRemoving, regSealed,
                   regRetainedLifecycleLock, handleOpen, handleIdentity, osRestoreFailed>>

\* lifecycle.go:127 (unlock accountLock when registerReader failed)
OpenFailUnlockAcct(a) ==
    /\ UNCHANGED <<liveSchema, backupMarker, postMigrationWrite, openTarget, openMode>>
    /\ pc[a] = "open_fail_unlock_acct"
    /\ acctFlock' = [acctFlock EXCEPT ![a] = "NONE"]
    /\ pc' = [pc EXCEPT ![a] = "idle"]
    /\ UNCHANGED <<dbFile, backupState, walFile, shmFile, dbKeyId, secretKey, dbReplaced, hasPendingMarker,
                   lifeFlock, initFlock, regReaders, regRemoving, regSealed,
                   regRetainedLifecycleLock, handleOpen, handleIdentity, osRestoreFailed>>

\* store.go:122 -> lifecycle.go:139-145 (AcquireInit)
OpenAcquireInit(a) ==
    /\ pc[a] = "open_acq_init"
    /\ IF \E b \in Actors \ {a} : initFlock[b] = "EX"
       THEN /\ pc' = [pc EXCEPT ![a] = "open_release_lease"]
            /\ UNCHANGED <<initFlock, openTarget, openMode>>
       ELSE /\ initFlock' = [initFlock EXCEPT ![a] = "EX"]
            /\ pc' = [pc EXCEPT ![a] = "open_key_and_db"]
            /\ \E target \in {"s1", "s2"}, mode \in {"use", "remove"} :
                /\ mode = "use" \/ EncryptedDataExists
                /\ openTarget' = [openTarget EXCEPT ![a] = target]
                /\ openMode' = [openMode EXCEPT ![a] = mode]
    /\ UNCHANGED <<liveSchema, backupMarker, postMigrationWrite, dbFile, backupState, walFile,
                   shmFile, dbKeyId, secretKey, dbReplaced, hasPendingMarker, lifeFlock, acctFlock,
                   regReaders, regRemoving, regSealed, regRetainedLifecycleLock,
                   handleOpen, handleIdentity, osRestoreFailed>>

NewerThanTarget(a) == liveSchema = "s2" /\ openTarget[a] = "s1"
ForwardMigration(a) == liveSchema = "s1" /\ openTarget[a] = "s2"
PruneAttempt(a) == liveSchema = openTarget[a]
CanRollback(a) ==
    /\ openMode[a] = "use"
    /\ NewerThanTarget(a)
    /\ backupState = "migrated"
    /\ ~postMigrationWrite

\* Shared SQLite open of an existing compatible cache. WAL and SHM here
\* represent file presence, independent of committed data in the WAL.
OpenExistingDB(a) ==
    /\ walFile' = TRUE
    /\ shmFile' = TRUE
    /\ handleOpen' = [handleOpen EXCEPT ![a] = TRUE]
    /\ handleIdentity' = [handleIdentity EXCEPT ![a] = dbFile]
    /\ pc' = [pc EXCEPT ![a] = "open_release_init_ok"]
    /\ UNCHANGED <<liveSchema, backupState, backupMarker, postMigrationWrite, dbFile, dbKeyId,
                   secretKey, dbReplaced, hasPendingMarker, lifeFlock, acctFlock, initFlock,
                   regReaders, regRemoving, regSealed, regRetainedLifecycleLock,
                   osRestoreFailed, openTarget, openMode>>

\* store.go:230-242 (openForRemoval) only inspects the live schema and opens it for
\* marker queries. It has no path into exclusive open-time maintenance.
OpenForRemoval(a) ==
    /\ pc[a] = "open_key_and_db"
    /\ openMode[a] = "remove"
    /\ dbFile /= "none" /\ secretKey = dbKeyId
    /\ ~NewerThanTarget(a)
    /\ OpenExistingDB(a)

OpenForUse(a) ==
    /\ openMode[a] = "use"
    /\ dbFile /= "none" /\ secretKey = dbKeyId
    /\ liveSchema = openTarget[a]
    /\ pc[a] = "open_ready_after_exclusive"
       \/ (pc[a] = "open_key_and_db" /\ backupState = "none")
    /\ OpenExistingDB(a)

OpenCreateDB(a) ==
    /\ pc[a] = "open_key_and_db" /\ openMode[a] = "use"
    /\ ~EncryptedDataExists
    /\ liveSchema' = openTarget[a]
    /\ secretKey' = IF secretKey = "none" THEN NextKeyId ELSE secretKey
    /\ dbKeyId' = secretKey'
    /\ dbFile' = NextDbVer
    /\ walFile' = TRUE
    /\ shmFile' = TRUE
    /\ handleOpen' = [handleOpen EXCEPT ![a] = TRUE]
    /\ handleIdentity' = [handleIdentity EXCEPT ![a] = NextDbVer]
    /\ pc' = [pc EXCEPT ![a] = "open_release_init_ok"]
    /\ UNCHANGED <<backupState, backupMarker, postMigrationWrite, openTarget, openMode,
                   dbReplaced, hasPendingMarker, lifeFlock, acctFlock, initFlock,
                   regReaders, regRemoving, regSealed, regRetainedLifecycleLock, osRestoreFailed>>

OpenFailKeyOrFiles(a) ==
    /\ pc[a] \in {"open_key_and_db", "open_ready_after_exclusive"}
    /\ (dbFile /= "none" /\ secretKey /= dbKeyId)
       \/ (dbFile = "none" /\ (EncryptedDataExists \/ openMode[a] = "remove"))
    /\ pc' = [pc EXCEPT ![a] = "open_release_lease"]
    /\ UNCHANGED <<liveSchema, backupState, backupMarker, postMigrationWrite, openTarget, openMode,
                   dbFile, walFile, shmFile, dbKeyId, secretKey, dbReplaced, hasPendingMarker,
                   lifeFlock, acctFlock, initFlock, regReaders, regRemoving, regSealed,
                   regRetainedLifecycleLock, handleOpen, handleIdentity, osRestoreFailed>>

OpenRefuseNewer(a) ==
    /\ pc[a] = "open_key_and_db"
    /\ dbFile /= "none" /\ secretKey = dbKeyId
    /\ NewerThanTarget(a) /\ ~CanRollback(a)
    /\ pc' = [pc EXCEPT ![a] = "open_release_lease"]
    /\ UNCHANGED <<liveSchema, backupState, backupMarker, postMigrationWrite, openTarget, openMode,
                   dbFile, walFile, shmFile, dbKeyId, secretKey, dbReplaced, hasPendingMarker,
                   lifeFlock, acctFlock, initFlock, regReaders, regRemoving, regSealed,
                   regRetainedLifecycleLock, handleOpen, handleIdentity, osRestoreFailed>>

\* lifecycle.go:178-244 reserves mandatory reconciliation or optional pruning.
OpenBeginExclusive(a) ==
    /\ pc[a] = "open_key_and_db" /\ openMode[a] = "use"
    /\ dbFile /= "none" /\ secretKey = dbKeyId
    /\ ForwardMigration(a) \/ CanRollback(a) \/ (PruneAttempt(a) /\ backupState /= "none")
    /\ IF a \in InProc /\ (regRemoving \/ regSealed \/ regReaders /= 1)
       THEN /\ pc' = [pc EXCEPT ![a] = IF PruneAttempt(a)
                                       THEN "open_ready_after_exclusive" ELSE "open_release_lease"]
            /\ UNCHANGED regRemoving
       ELSE /\ pc' = [pc EXCEPT ![a] = "open_exclusive_lock_life"]
            /\ regRemoving' = IF a \in InProc THEN TRUE ELSE regRemoving
    /\ UNCHANGED <<liveSchema, backupState, backupMarker, postMigrationWrite, openTarget, openMode,
                   dbFile, walFile, shmFile, dbKeyId, secretKey, dbReplaced, hasPendingMarker,
                   lifeFlock, acctFlock, initFlock, regReaders, regSealed,
                   regRetainedLifecycleLock, handleOpen, handleIdentity, osRestoreFailed>>

OpenLockLifeExclusive(a) ==
    /\ pc[a] = "open_exclusive_lock_life"
    /\ IF \E b \in Actors : lifeFlock[b] /= "NONE"
       THEN IF PruneAttempt(a)
            THEN /\ pc' = [pc EXCEPT ![a] = "open_ready_after_exclusive"]
                 /\ regRemoving' = IF a \in InProc THEN FALSE ELSE regRemoving
                 /\ UNCHANGED lifeFlock
            ELSE /\ pc' = [pc EXCEPT ![a] = "open_abort_exclusive"]
                 /\ UNCHANGED <<lifeFlock, regRemoving>>
       ELSE /\ pc' = [pc EXCEPT ![a] = "open_exclusive_upgrade"]
            /\ lifeFlock' = [lifeFlock EXCEPT ![a] = "EX"]
            /\ UNCHANGED regRemoving
    /\ UNCHANGED <<liveSchema, backupState, backupMarker, postMigrationWrite, openTarget, openMode,
                   dbFile, walFile, shmFile, dbKeyId, secretKey, dbReplaced, hasPendingMarker,
                   acctFlock, initFlock, regReaders, regSealed, regRetainedLifecycleLock,
                   handleOpen, handleIdentity, osRestoreFailed>>

OpenUpgradeAccount(a) ==
    /\ pc[a] = "open_exclusive_upgrade"
    /\ IF \E b \in Actors \ {a} : acctFlock[b] /= "NONE"
       THEN /\ pc' = [pc EXCEPT ![a] = IF PruneAttempt(a)
                                       THEN "open_restore_shared" ELSE "open_abort_exclusive"]
            /\ acctFlock' = [acctFlock EXCEPT ![a] = "NONE"]
       ELSE /\ pc' = [pc EXCEPT ![a] = IF PruneAttempt(a)
                                       THEN "open_prune_backup" ELSE "open_exclusive_work"]
            /\ acctFlock' = [acctFlock EXCEPT ![a] = "EX"]
    /\ UNCHANGED <<liveSchema, backupState, backupMarker, postMigrationWrite, openTarget, openMode,
                   dbFile, walFile, shmFile, dbKeyId, secretKey, dbReplaced, hasPendingMarker,
                   lifeFlock, initFlock, regReaders, regRemoving, regSealed, regRetainedLifecycleLock,
                   handleOpen, handleIdentity, osRestoreFailed>>

OpenGateHeld(a) == acctFlock[a] = "EX" /\ lifeFlock[a] = "EX" /\ initFlock[a] = "EX"

\* rollback.go:178-260 checkpoints and publishes a fresh backup before migrating.
OpenPrepareBackup(a) ==
    /\ pc[a] = "open_exclusive_work" /\ OpenGateHeld(a)
    /\ openMode[a] = "use" /\ ForwardMigration(a) /\ secretKey = dbKeyId
    /\ backupState' = "migrating"
    /\ backupMarker' = hasPendingMarker
    /\ walFile' = FALSE
    /\ shmFile' = FALSE
    /\ pc' = [pc EXCEPT ![a] = "open_exclusive_migrate"]
    /\ UNCHANGED <<liveSchema, postMigrationWrite, openTarget, openMode, dbFile, dbKeyId, secretKey,
                   dbReplaced, hasPendingMarker, lifeFlock, acctFlock, initFlock, regReaders,
                   regRemoving, regSealed, regRetainedLifecycleLock,
                   handleOpen, handleIdentity, osRestoreFailed>>

\* The transaction either aborts at s1 (OpenAbortExclusive) or commits at s2.
\* After a commit, a crash or publishing error can leave the migrating state.
OpenMigrate(a) ==
    /\ pc[a] = "open_exclusive_migrate" /\ OpenGateHeld(a)
    /\ openMode[a] = "use" /\ ForwardMigration(a) /\ secretKey = dbKeyId
    /\ liveSchema' = "s2"
    /\ postMigrationWrite' = FALSE
    /\ \/ /\ backupState' = "migrated"
          /\ pc' = [pc EXCEPT ![a] = "open_restore_shared"]
          /\ UNCHANGED <<walFile, shmFile>>
       \/ /\ UNCHANGED backupState
          /\ walFile' = TRUE
          /\ shmFile' = TRUE
          /\ pc' = [pc EXCEPT ![a] = "open_abort_exclusive"]
    /\ UNCHANGED <<backupMarker, openTarget, openMode, dbFile, dbKeyId, secretKey, dbReplaced,
                   hasPendingMarker, lifeFlock, acctFlock, initFlock, regReaders, regRemoving,
                   regSealed, regRetainedLifecycleLock, handleOpen, handleIdentity, osRestoreFailed>>

\* rollback.go:275-320, 335-371 verifies provenance before touching sidecars.
OpenRollbackUnlinkSidecars(a) ==
    /\ pc[a] = "open_exclusive_work" /\ OpenGateHeld(a)
    /\ CanRollback(a) /\ secretKey = dbKeyId
    /\ walFile' = FALSE
    /\ shmFile' = FALSE
    /\ pc' = [pc EXCEPT ![a] = "open_rollback_replace"]
    /\ UNCHANGED <<liveSchema, backupState, backupMarker, postMigrationWrite, openTarget, openMode,
                   dbFile, dbKeyId, secretKey, dbReplaced, hasPendingMarker, lifeFlock, acctFlock,
                   initFlock, regReaders, regRemoving, regSealed, regRetainedLifecycleLock,
                   handleOpen, handleIdentity, osRestoreFailed>>

OpenRollbackReplace(a) ==
    /\ pc[a] = "open_rollback_replace" /\ OpenGateHeld(a)
    /\ CanRollback(a) /\ secretKey = dbKeyId
    /\ dbFile' = "restored"
    /\ liveSchema' = "s1"
    /\ hasPendingMarker' = backupMarker
    /\ backupState' = "none"
    /\ backupMarker' = FALSE
    /\ pc' = [pc EXCEPT ![a] = "open_restore_shared"]
    /\ UNCHANGED <<postMigrationWrite, openTarget, openMode, walFile, shmFile, dbKeyId, secretKey,
                   dbReplaced, lifeFlock, acctFlock, initFlock, regReaders, regRemoving, regSealed,
                   regRetainedLifecycleLock, handleOpen, handleIdentity, osRestoreFailed>>

\* rollback.go:414-464 requires the optional exclusive gate before pruning.
OpenPruneBackup(a) ==
    /\ pc[a] = "open_prune_backup" /\ OpenGateHeld(a)
    /\ openMode[a] = "use" /\ PruneAttempt(a)
    /\ IF backupState = "migrating" \/ (backupState = "migrated" /\ postMigrationWrite)
       THEN \/ /\ backupState' = "none"
               /\ backupMarker' = FALSE
               /\ postMigrationWrite' = FALSE
            \/ UNCHANGED <<backupState, backupMarker, postMigrationWrite>>
       ELSE UNCHANGED <<backupState, backupMarker, postMigrationWrite>>
    /\ pc' = [pc EXCEPT ![a] = "open_restore_shared"]
    /\ UNCHANGED <<liveSchema, openTarget, openMode, dbFile, walFile, shmFile, dbKeyId,
                   secretKey, dbReplaced, hasPendingMarker, lifeFlock, acctFlock, initFlock,
                   regReaders, regRemoving, regSealed, regRetainedLifecycleLock,
                   handleOpen, handleIdentity, osRestoreFailed>>

OpenRestoreShared(a) ==
    /\ pc[a] = "open_restore_shared"
    /\ ~\E b \in Actors \ {a} : acctFlock[b] = "EX"
    /\ acctFlock' = [acctFlock EXCEPT ![a] = "SH"]
    /\ lifeFlock' = [lifeFlock EXCEPT ![a] = "NONE"]
    /\ regRemoving' = IF a \in InProc THEN FALSE ELSE regRemoving
    /\ pc' = [pc EXCEPT ![a] = "open_ready_after_exclusive"]
    /\ UNCHANGED <<liveSchema, backupState, backupMarker, postMigrationWrite, openTarget, openMode,
                   dbFile, walFile, shmFile, dbKeyId, secretKey, dbReplaced, hasPendingMarker,
                   initFlock, regReaders, regSealed, regRetainedLifecycleLock,
                   handleOpen, handleIdentity, osRestoreFailed>>

\* lifecycle.go:294-326 releases the account lease and lifecycle gate
\* while store.go still owns InitLock, including on shared-restore failure.
OpenAbortExclusive(a) ==
    /\ pc[a] \in {"open_abort_exclusive", "open_exclusive_work", "open_exclusive_migrate",
                 "open_rollback_replace", "open_prune_backup", "open_restore_shared"}
    /\ acctFlock' = [acctFlock EXCEPT ![a] = "NONE"]
    /\ lifeFlock' = [lifeFlock EXCEPT ![a] = "NONE"]
    /\ regReaders' = IF a \in InProc THEN regReaders - 1 ELSE regReaders
    /\ regRemoving' = IF a \in InProc THEN FALSE ELSE regRemoving
    /\ pc' = [pc EXCEPT ![a] = "open_release_init_fail"]
    /\ UNCHANGED <<liveSchema, backupState, backupMarker, postMigrationWrite, openTarget, openMode,
                   dbFile, walFile, shmFile, dbKeyId, secretKey, dbReplaced, hasPendingMarker,
                   initFlock, regSealed, regRetainedLifecycleLock, handleOpen, handleIdentity,
                   osRestoreFailed>>

OpenReleaseInitOK(a) ==
    /\ pc[a] = "open_release_init_ok"
    /\ initFlock' = [initFlock EXCEPT ![a] = "NONE"]
    /\ openTarget' = [openTarget EXCEPT ![a] = "s1"]
    /\ pc' = [pc EXCEPT ![a] = "handle_open"]
    /\ UNCHANGED <<liveSchema, backupState, backupMarker, postMigrationWrite, openMode,
                   dbFile, walFile, shmFile, dbKeyId, secretKey, dbReplaced, hasPendingMarker,
                   lifeFlock, acctFlock, regReaders, regRemoving, regSealed, regRetainedLifecycleLock,
                   handleOpen, handleIdentity, osRestoreFailed>>

OpenReleaseInitFail(a) ==
    /\ pc[a] = "open_release_init_fail"
    /\ initFlock' = [initFlock EXCEPT ![a] = "NONE"]
    /\ openTarget' = [openTarget EXCEPT ![a] = "s1"]
    /\ openMode' = [openMode EXCEPT ![a] = "use"]
    /\ pc' = [pc EXCEPT ![a] = "idle"]
    /\ UNCHANGED <<liveSchema, backupState, backupMarker, postMigrationWrite, dbFile, walFile,
                   shmFile, dbKeyId, secretKey, dbReplaced, hasPendingMarker, lifeFlock, acctFlock,
                   regReaders, regRemoving, regSealed, regRetainedLifecycleLock,
                   handleOpen, handleIdentity, osRestoreFailed>>

OpenReleaseLease(a) ==
    /\ pc[a] = "open_release_lease"
    /\ acctFlock' = [acctFlock EXCEPT ![a] = "NONE"]
    /\ regReaders' = IF a \in InProc THEN regReaders - 1 ELSE regReaders
    /\ pc' = [pc EXCEPT ![a] = IF initFlock[a] = "EX" THEN "open_release_init_fail" ELSE "idle"]
    /\ UNCHANGED <<liveSchema, backupState, backupMarker, postMigrationWrite, openTarget, openMode,
                   dbFile, walFile, shmFile, dbKeyId, secretKey, dbReplaced, hasPendingMarker,
                   lifeFlock, initFlock, regRemoving, regSealed, regRetainedLifecycleLock,
                   handleOpen, handleIdentity, osRestoreFailed>>

-----------------------------------------------------------------------------
\* Close workflow: AccountDB.Close (store.go:298-312) & SharedLease.Release
\* AccountDB.lifecycleMu (store.go:90, 299, 317) serializes AccountDB.Close and
\* AccountDB.Remove on the same handle, so Close cannot interleave mid-Remove.

CloseHandle(a) ==
    /\ UNCHANGED <<liveSchema, backupMarker, postMigrationWrite, openTarget>>
    /\ openMode' = [openMode EXCEPT ![a] = "use"]
    /\ pc[a] = "handle_open"
    /\ handleOpen[a] = TRUE
    /\ handleOpen' = [handleOpen EXCEPT ![a] = FALSE]
    /\ handleIdentity' = [handleIdentity EXCEPT ![a] = "none"]
    /\ acctFlock' = [acctFlock EXCEPT ![a] = "NONE"]
    /\ regReaders' = IF a \in InProc /\ regReaders > 0 THEN regReaders - 1 ELSE regReaders
    /\ pc' = [pc EXCEPT ![a] = "idle"]
    /\ UNCHANGED <<dbFile, backupState, walFile, shmFile, dbKeyId, secretKey, dbReplaced, hasPendingMarker,
                   lifeFlock, initFlock, regRemoving, regSealed, regRetainedLifecycleLock,
                   osRestoreFailed>>

-----------------------------------------------------------------------------
\* Open-handle Removal: AccountDB.Remove (store.go:316-354) &
\* AcquireRemovalGate / rollbackFailedUpgrade / RestoreShared / sealAccount (lifecycle.go)

\* store.go:325 -> lifecycle.go:148-154, 404-413 (beginRemoval(key, 1))
RemBegin(a) ==
    /\ UNCHANGED <<liveSchema, backupMarker, postMigrationWrite, openTarget, openMode>>
    /\ pc[a] = "handle_open"
    /\ handleOpen[a] = TRUE
    /\ (a \in InProc => (~regSealed /\ ~regRemoving /\ regReaders = 1))
    /\ regRemoving' = IF a \in InProc THEN TRUE ELSE regRemoving
    /\ pc' = [pc EXCEPT ![a] = "rem_lock_life"]
    /\ UNCHANGED <<dbFile, backupState, walFile, shmFile, dbKeyId, secretKey, dbReplaced, hasPendingMarker,
                   lifeFlock, acctFlock, initFlock, regReaders, regSealed,
                   regRetainedLifecycleLock, handleOpen, handleIdentity, osRestoreFailed>>

\* lifecycle.go:156-160 (lockFileExclusive LifecycleLockPath)
RemLockLifeEx(a) ==
    /\ UNCHANGED <<liveSchema, backupMarker, postMigrationWrite, openTarget, openMode>>
    /\ pc[a] = "rem_lock_life"
    /\ IF \E b \in Actors \ {a} : lifeFlock[b] /= "NONE"
       THEN \* Contention -> endRemoval and return ErrInUse to handle_open (or idle if closed concurrently)
            /\ regRemoving' = IF a \in InProc THEN FALSE ELSE regRemoving
            /\ pc' = [pc EXCEPT ![a] = IF handleOpen[a] THEN "handle_open" ELSE "idle"]
            /\ UNCHANGED lifeFlock
       ELSE /\ lifeFlock' = [lifeFlock EXCEPT ![a] = "EX"]
            /\ pc' = [pc EXCEPT ![a] = "rem_upgrade_acct"]
            /\ UNCHANGED regRemoving
    /\ UNCHANGED <<dbFile, backupState, walFile, shmFile, dbKeyId, secretKey, dbReplaced, hasPendingMarker,
                   acctFlock, initFlock, regReaders, regSealed, regRetainedLifecycleLock,
                   handleOpen, handleIdentity, osRestoreFailed>>

\* lifecycle.go:162-164 -> flock.go:46-57 (tryUpgradeExclusive)
\* On Linux flock(2), converting SH -> EX is non-atomic and can drop caller's SH lock on EWOULDBLOCK.
RemUpgradeAcctEx(a) ==
    /\ UNCHANGED <<liveSchema, backupMarker, postMigrationWrite, openTarget, openMode>>
    /\ pc[a] = "rem_upgrade_acct"
    /\ IF ~handleOpen[a] \/ acctFlock[a] = "NONE"
       THEN \* lease.accountLock was closed concurrently -> tryUpgradeExclusive returns ErrUnavailable ("upgrade closed lock")
            /\ pc' = [pc EXCEPT ![a] = "rem_rollback_restore"]
            /\ UNCHANGED acctFlock
       ELSE IF \E b \in Actors \ {a} : acctFlock[b] /= "NONE"
       THEN \* Contention on AccountLock -> Linux flock can drop caller's SH lock!
            /\ acctFlock' = [acctFlock EXCEPT ![a] = "NONE"]
            /\ pc' = [pc EXCEPT ![a] = "rem_rollback_restore"]
       ELSE \* Upgraded atomically in absence of other locks
            /\ acctFlock' = [acctFlock EXCEPT ![a] = "EX"]
            /\ pc' = [pc EXCEPT ![a] = "rem_verify"]
    /\ UNCHANGED <<dbFile, backupState, walFile, shmFile, dbKeyId, secretKey, dbReplaced, hasPendingMarker,
                   lifeFlock, initFlock, regReaders, regRemoving, regSealed,
                   regRetainedLifecycleLock, handleOpen, handleIdentity, osRestoreFailed>>

\* lifecycle.go:272-289, 432-444 & flock.go:59-74 (rollbackFailedUpgrade / RestoreShared)
RemRollbackRestoreOK(a) ==
    /\ UNCHANGED <<liveSchema, backupMarker, postMigrationWrite, openTarget, openMode>>
    /\ pc[a] = "rem_rollback_restore"
    /\ handleOpen[a] = TRUE \* Closed lock always fails restoreShared at flock.go:63-64!
    /\ ~(\E b \in Actors \ {a} : acctFlock[b] = "EX")
    /\ acctFlock' = [acctFlock EXCEPT ![a] = "SH"]
    /\ regRemoving' = IF a \in InProc THEN FALSE ELSE regRemoving
    /\ lifeFlock' = [lifeFlock EXCEPT ![a] = "NONE"]
    /\ pc' = [pc EXCEPT ![a] = "handle_open"]
    /\ UNCHANGED <<dbFile, backupState, walFile, shmFile, dbKeyId, secretKey, dbReplaced, hasPendingMarker,
                   initFlock, regReaders, regSealed, regRetainedLifecycleLock,
                   handleOpen, handleIdentity, osRestoreFailed>>

\* Failure path of restoreShared:
\* (a) Concurrent Close() set l.file = nil (acctFlock="NONE", handleOpen=FALSE -> osRestoreFailed stays FALSE)
\* (b) OS-level flock failure after LOCK_UN while handleOpen=TRUE (sets osRestoreFailed=TRUE)
RemRollbackRestoreFail(a) ==
    /\ UNCHANGED <<liveSchema, backupMarker, postMigrationWrite, openTarget>>
    /\ openMode' = IF a = Ext THEN [openMode EXCEPT ![a] = "use"] ELSE openMode
    /\ pc[a] = "rem_rollback_restore"
    /\ \/ /\ handleOpen[a] = FALSE
          /\ osRestoreFailed' = osRestoreFailed
       \/ /\ handleOpen[a] = TRUE
          /\ osRestoreFailed' = TRUE
    /\ IF a \in InProc
       THEN \* sealAccount: retain exclusive LifecycleLock until process exit (lifecycle.go:277, 423-430)
            /\ regSealed' = TRUE
            /\ regRemoving' = TRUE
            /\ regRetainedLifecycleLock' = TRUE
            /\ acctFlock' = [acctFlock EXCEPT ![a] = "NONE"]
            /\ pc' = [pc EXCEPT ![a] = "sealed_abort"]
            /\ UNCHANGED lifeFlock
       ELSE \* External process terminates/exits if restore failed
            /\ acctFlock' = [acctFlock EXCEPT ![a] = "NONE"]
            /\ lifeFlock' = [lifeFlock EXCEPT ![a] = "NONE"]
            /\ handleOpen' = [handleOpen EXCEPT ![a] = FALSE]
            /\ handleIdentity' = [handleIdentity EXCEPT ![a] = "none"]
            /\ pc' = [pc EXCEPT ![a] = "idle"]
            /\ UNCHANGED <<regSealed, regRemoving, regRetainedLifecycleLock>>
    /\ IF a \in InProc THEN UNCHANGED <<handleOpen, handleIdentity>> ELSE TRUE
    /\ UNCHANGED <<dbFile, backupState, walFile, shmFile, dbKeyId, secretKey, dbReplaced, hasPendingMarker,
                   initFlock, regReaders>>

\* store.go:331-333, 377-402 (verifyRemovable) -> restoreOnAbort (446-451)
RemVerifyRemovable(a) ==
    /\ UNCHANGED <<liveSchema, backupMarker, postMigrationWrite, openTarget, openMode>>
    /\ pc[a] = "rem_verify"
    /\ IF dbFile /= "none" /\ handleIdentity[a] = dbFile /\ ~hasPendingMarker
       THEN /\ pc' = [pc EXCEPT ![a] = "rem_close_db"]
       ELSE /\ pc' = [pc EXCEPT ![a] = "rem_rollback_restore"]
    /\ UNCHANGED <<dbFile, backupState, walFile, shmFile, dbKeyId, secretKey, dbReplaced, hasPendingMarker,
                   lifeFlock, acctFlock, initFlock, regReaders, regRemoving, regSealed,
                   regRetainedLifecycleLock, handleOpen, handleIdentity, osRestoreFailed>>

\* store.go:335-343 (markClosed + closeDBAndZeroKey; a.identity stays on AccountDB until Remove returns)
RemCloseDB(a) ==
    /\ UNCHANGED <<liveSchema, backupMarker, postMigrationWrite, openTarget, openMode>>
    /\ pc[a] = "rem_close_db"
    /\ IF ~handleOpen[a]
       THEN \* Concurrent Close() beat us -> CompleteRemoval & return ErrClosed (store.go:336-338)
            /\ pc' = [pc EXCEPT ![a] = "rem_complete"]
            /\ UNCHANGED handleOpen
       ELSE /\ handleOpen' = [handleOpen EXCEPT ![a] = FALSE]
            /\ pc' = [pc EXCEPT ![a] = IF backupState = "none" THEN "rem_unlink_wal" ELSE "rem_unlink_backup"]
    /\ UNCHANGED <<dbFile, backupState, walFile, shmFile, dbKeyId, secretKey, dbReplaced, hasPendingMarker,
                   lifeFlock, acctFlock, initFlock, regReaders, regRemoving, regSealed,
                   regRetainedLifecycleLock, handleIdentity, osRestoreFailed>>

\* Backup and manifest disappear before any SQLite file is unlinked.
RemUnlinkBackup(a) ==
    /\ UNCHANGED <<liveSchema, openTarget, openMode>>
    /\ pc[a] = "rem_unlink_backup"
    /\ \/ /\ backupState' = "none"
          /\ backupMarker' = FALSE
          /\ postMigrationWrite' = FALSE
          /\ pc' = [pc EXCEPT ![a] = "rem_unlink_wal"]
       \/ /\ UNCHANGED <<backupState, backupMarker, postMigrationWrite>>
          /\ pc' = [pc EXCEPT ![a] = "rem_complete"]
    /\ UNCHANGED <<dbFile, walFile, shmFile, dbKeyId, secretKey, dbReplaced,
                   hasPendingMarker, lifeFlock, acctFlock, initFlock, regReaders,
                   regRemoving, regSealed, regRetainedLifecycleLock, handleOpen,
                   handleIdentity, osRestoreFailed>>

\* SQLite WAL sidecar follows the rollback files.
RemUnlinkWAL(a) ==
    /\ UNCHANGED <<liveSchema, backupMarker, postMigrationWrite, openTarget, openMode>>
    /\ pc[a] = "rem_unlink_wal"
    /\ \/ /\ walFile' = FALSE
          /\ pc' = [pc EXCEPT ![a] = "rem_unlink_shm"]
       \/ \* OS error unlinking -wal -> abort removal preserving -shm, main DB, and SecretStore key
          /\ pc' = [pc EXCEPT ![a] = "rem_complete"]
          /\ UNCHANGED walFile
    /\ UNCHANGED <<backupState, dbFile, shmFile, dbKeyId, secretKey, dbReplaced, hasPendingMarker,
                   lifeFlock, acctFlock, initFlock, regReaders, regRemoving, regSealed,
                   regRetainedLifecycleLock, handleOpen, handleIdentity, osRestoreFailed>>

\* paths.go:231-243 (sync after unlinking WAL and SHM)
RemUnlinkSHM(a) ==
    /\ UNCHANGED <<liveSchema, backupMarker, postMigrationWrite, openTarget, openMode>>
    /\ pc[a] = "rem_unlink_shm"
    /\ \/ /\ shmFile' = FALSE
          /\ pc' = [pc EXCEPT ![a] = "rem_unlink_db"]
       \/ \* OS error unlinking -shm -> abort removal preserving main DB and key for retry
          /\ pc' = [pc EXCEPT ![a] = "rem_complete"]
          /\ UNCHANGED shmFile
    /\ UNCHANGED <<backupState, dbFile, walFile, dbKeyId, secretKey, dbReplaced, hasPendingMarker,
                   lifeFlock, acctFlock, initFlock, regReaders, regRemoving, regSealed,
                   regRetainedLifecycleLock, handleOpen, handleIdentity, osRestoreFailed>>

\* paths.go:233-246 (main mail.db last)
RemUnlinkDB(a) ==
    /\ UNCHANGED <<backupMarker, postMigrationWrite, openTarget, openMode>>
    /\ pc[a] = "rem_unlink_db"
    /\ \/ /\ dbFile' = "none"
          /\ liveSchema' = "none"
          /\ dbKeyId' = "none"
          /\ pc' = [pc EXCEPT ![a] = "rem_delete_key"]
       \/ \* OS error unlinking main DB -> preserve key (store.go:344-347)
          /\ pc' = [pc EXCEPT ![a] = "rem_complete"]
          /\ UNCHANGED <<dbFile, dbKeyId, liveSchema>>
    /\ UNCHANGED <<backupState, walFile, shmFile, secretKey, dbReplaced, hasPendingMarker,
                   lifeFlock, acctFlock, initFlock, regReaders, regRemoving, regSealed,
                   regRetainedLifecycleLock, handleOpen, handleIdentity, osRestoreFailed>>

\* store.go:349-352 -> crypto/key.go:137-142 (DeleteKey only after all files gone)
RemDeleteKey(a) ==
    /\ UNCHANGED <<liveSchema, backupMarker, postMigrationWrite, openTarget, openMode>>
    /\ pc[a] = "rem_delete_key"
    /\ \/ /\ secretKey' = "none"
          /\ pc' = [pc EXCEPT ![a] = "rem_complete"]
       \/ \* Keystore error -> harmless, next removal or open recovers
          /\ pc' = [pc EXCEPT ![a] = "rem_complete"]
          /\ UNCHANGED secretKey
    /\ UNCHANGED <<backupState, dbFile, walFile, shmFile, dbKeyId, dbReplaced, hasPendingMarker,
                   lifeFlock, acctFlock, initFlock, regReaders, regRemoving, regSealed,
                   regRetainedLifecycleLock, handleOpen, handleIdentity, osRestoreFailed>>

\* lifecycle.go:328-347 (CompleteRemoval: lease.Release + endRemoval + unlock lifecycleLock)
RemComplete(a) ==
    /\ UNCHANGED <<liveSchema, backupMarker, postMigrationWrite, openTarget>>
    /\ openMode' = [openMode EXCEPT ![a] = "use"]
    /\ pc[a] = "rem_complete"
    /\ IF acctFlock[a] /= "NONE"
       THEN /\ acctFlock' = [acctFlock EXCEPT ![a] = "NONE"]
            /\ regReaders' = IF a \in InProc /\ regReaders > 0 THEN regReaders - 1 ELSE regReaders
       ELSE /\ UNCHANGED <<acctFlock, regReaders>>
    /\ regRemoving' = IF a \in InProc THEN FALSE ELSE regRemoving
    /\ lifeFlock' = [lifeFlock EXCEPT ![a] = "NONE"]
    /\ handleIdentity' = [handleIdentity EXCEPT ![a] = "none"]
    /\ pc' = [pc EXCEPT ![a] = "idle"]
    /\ UNCHANGED <<dbFile, backupState, walFile, shmFile, dbKeyId, secretKey, dbReplaced, hasPendingMarker,
                   initFlock, regSealed, regRetainedLifecycleLock, handleOpen,
                   osRestoreFailed>>

-----------------------------------------------------------------------------
\* Unopened Removal: Manager.Remove when EncryptedDataExists == FALSE (store.go:244-266)

UnopenRemStart(a) ==
    /\ UNCHANGED <<liveSchema, backupMarker, postMigrationWrite, openTarget, openMode>>
    /\ pc[a] = "idle"
    /\ ~EncryptedDataExists
    /\ secretKey /= "none" \* Only interesting to attempt when key exists
    /\ (a \in InProc => (~regSealed /\ ~regRemoving /\ regReaders = 0))
    /\ regRemoving' = IF a \in InProc THEN TRUE ELSE regRemoving
    /\ pc' = [pc EXCEPT ![a] = "unopen_lock_life"]
    /\ UNCHANGED <<dbFile, backupState, walFile, shmFile, dbKeyId, secretKey, dbReplaced, hasPendingMarker,
                   lifeFlock, acctFlock, initFlock, regReaders, regSealed,
                   regRetainedLifecycleLock, handleOpen, handleIdentity, osRestoreFailed>>

UnopenRemLockLife(a) ==
    /\ UNCHANGED <<liveSchema, backupMarker, postMigrationWrite, openTarget, openMode>>
    /\ pc[a] = "unopen_lock_life"
    /\ IF \E b \in Actors \ {a} : lifeFlock[b] /= "NONE"
       THEN /\ regRemoving' = IF a \in InProc THEN FALSE ELSE regRemoving
            /\ pc' = [pc EXCEPT ![a] = "idle"]
            /\ UNCHANGED lifeFlock
       ELSE /\ lifeFlock' = [lifeFlock EXCEPT ![a] = "EX"]
            /\ pc' = [pc EXCEPT ![a] = "unopen_lock_acct"]
            /\ UNCHANGED regRemoving
    /\ UNCHANGED <<dbFile, backupState, walFile, shmFile, dbKeyId, secretKey, dbReplaced, hasPendingMarker,
                   acctFlock, initFlock, regReaders, regSealed, regRetainedLifecycleLock,
                   handleOpen, handleIdentity, osRestoreFailed>>

UnopenRemLockAcct(a) ==
    /\ UNCHANGED <<liveSchema, backupMarker, postMigrationWrite, openTarget, openMode>>
    /\ pc[a] = "unopen_lock_acct"
    /\ IF \E b \in Actors \ {a} : acctFlock[b] /= "NONE"
       THEN /\ regRemoving' = IF a \in InProc THEN FALSE ELSE regRemoving
            /\ lifeFlock' = [lifeFlock EXCEPT ![a] = "NONE"]
            /\ pc' = [pc EXCEPT ![a] = "idle"]
            /\ UNCHANGED acctFlock
       ELSE /\ acctFlock' = [acctFlock EXCEPT ![a] = "EX"]
            /\ pc' = [pc EXCEPT ![a] = "unopen_recheck"]
            /\ UNCHANGED <<regRemoving, lifeFlock>>
    /\ UNCHANGED <<dbFile, backupState, walFile, shmFile, dbKeyId, secretKey, dbReplaced, hasPendingMarker,
                   initFlock, regReaders, regSealed, regRetainedLifecycleLock,
                   handleOpen, handleIdentity, osRestoreFailed>>

\* store.go:254-261: abort if another Open created files before exclusive gate completed
UnopenRemRecheck(a) ==
    /\ UNCHANGED <<liveSchema, backupMarker, postMigrationWrite, openTarget, openMode>>
    /\ pc[a] = "unopen_recheck"
    /\ IF EncryptedDataExists
       THEN pc' = [pc EXCEPT ![a] = "unopen_complete"]
       ELSE pc' = [pc EXCEPT ![a] = "unopen_del_key"]
    /\ UNCHANGED <<dbFile, backupState, walFile, shmFile, dbKeyId, secretKey, dbReplaced, hasPendingMarker,
                   lifeFlock, acctFlock, initFlock, regReaders, regRemoving, regSealed,
                   regRetainedLifecycleLock, handleOpen, handleIdentity, osRestoreFailed>>

UnopenRemDelKey(a) ==
    /\ UNCHANGED <<liveSchema, backupMarker, postMigrationWrite, openTarget, openMode>>
    /\ pc[a] = "unopen_del_key"
    /\ secretKey' = "none"
    /\ pc' = [pc EXCEPT ![a] = "unopen_complete"]
    /\ UNCHANGED <<backupState, dbFile, walFile, shmFile, dbKeyId, dbReplaced, hasPendingMarker,
                   lifeFlock, acctFlock, initFlock, regReaders, regRemoving, regSealed,
                   regRetainedLifecycleLock, handleOpen, handleIdentity, osRestoreFailed>>

UnopenRemComplete(a) ==
    /\ UNCHANGED <<liveSchema, backupMarker, postMigrationWrite, openTarget>>
    /\ openMode' = [openMode EXCEPT ![a] = "use"]
    /\ pc[a] = "unopen_complete"
    /\ acctFlock' = [acctFlock EXCEPT ![a] = "NONE"]
    /\ regRemoving' = IF a \in InProc THEN FALSE ELSE regRemoving
    /\ lifeFlock' = [lifeFlock EXCEPT ![a] = "NONE"]
    /\ pc' = [pc EXCEPT ![a] = "idle"]
    /\ UNCHANGED <<dbFile, backupState, walFile, shmFile, dbKeyId, secretKey, dbReplaced, hasPendingMarker,
                   initFlock, regReaders, regSealed, regRetainedLifecycleLock,
                   handleOpen, handleIdentity, osRestoreFailed>>

-----------------------------------------------------------------------------
\* Environment transitions: pending workflow markers & external DB replacement

HasWritableHandle ==
    \E a \in Actors : handleOpen[a] /\ pc[a] = "handle_open" /\ openMode[a] = "use"

TogglePendingMarker ==
    /\ HasWritableHandle
    /\ hasPendingMarker' = ~hasPendingMarker
    /\ postMigrationWrite' = (postMigrationWrite \/ backupState = "migrated")
    /\ UNCHANGED <<liveSchema, backupState, backupMarker, openTarget, openMode, dbFile, walFile,
                   shmFile, dbKeyId, secretKey, dbReplaced, lifeFlock, acctFlock, initFlock,
                   regReaders, regRemoving, regSealed, regRetainedLifecycleLock,
                   handleOpen, handleIdentity, pc, osRestoreFailed>>

PostMigrationDataWrite ==
    /\ HasWritableHandle /\ backupState = "migrated" /\ ~postMigrationWrite
    /\ postMigrationWrite' = TRUE
    /\ UNCHANGED <<liveSchema, backupState, backupMarker, openTarget, openMode, dbFile, walFile,
                   shmFile, dbKeyId, secretKey, dbReplaced, hasPendingMarker, lifeFlock, acctFlock,
                   initFlock, regReaders, regRemoving, regSealed, regRetainedLifecycleLock,
                   handleOpen, handleIdentity, pc, osRestoreFailed>>

ExternalReplaceDB ==
    /\ UNCHANGED <<liveSchema, backupMarker, postMigrationWrite, openTarget, openMode>>
    /\ ~dbReplaced
    /\ dbFile \in {"v1", "restored"}
    /\ dbReplaced' = TRUE
    /\ dbFile' = "v2"
    /\ dbKeyId' = "k2"
    /\ UNCHANGED <<backupState, walFile, shmFile, secretKey, hasPendingMarker,
                   lifeFlock, acctFlock, initFlock, regReaders, regRemoving, regSealed,
                   regRetainedLifecycleLock, handleOpen, handleIdentity, pc, osRestoreFailed>>

\* Sealed terminal quiescence avoids false NoDeadlock once an account is
\* intentionally sealed until process exit while preserving deadlock detection
\* for all non-sealed states.
SealedQuiescent ==
    /\ regSealed
    /\ \A a \in Actors : pc[a] \in {"idle", "handle_open", "sealed_abort"}
    /\ UNCHANGED vars

-----------------------------------------------------------------------------
Next ==
    \/ \E a \in Actors :
        \/ OpenStart(a)
        \/ OpenLockLifeShared(a)
        \/ OpenLockAcctShared(a)
        \/ OpenFailUnlockLife(a)
        \/ OpenUnlockLifeShared(a)
        \/ OpenRegisterReader(a)
        \/ OpenFailUnlockAcct(a)
        \/ OpenAcquireInit(a)
        \/ OpenForUse(a)
        \/ OpenForRemoval(a)
        \/ OpenCreateDB(a)
        \/ OpenFailKeyOrFiles(a)
        \/ OpenRefuseNewer(a)
        \/ OpenBeginExclusive(a)
        \/ OpenLockLifeExclusive(a)
        \/ OpenUpgradeAccount(a)
        \/ OpenPrepareBackup(a)
        \/ OpenMigrate(a)
        \/ OpenRollbackUnlinkSidecars(a)
        \/ OpenRollbackReplace(a)
        \/ OpenPruneBackup(a)
        \/ OpenRestoreShared(a)
        \/ OpenAbortExclusive(a)
        \/ OpenReleaseInitOK(a)
        \/ OpenReleaseInitFail(a)
        \/ OpenReleaseLease(a)
        \/ CloseHandle(a)
        \/ RemBegin(a)
        \/ RemLockLifeEx(a)
        \/ RemUpgradeAcctEx(a)
        \/ RemRollbackRestoreOK(a)
        \/ RemRollbackRestoreFail(a)
        \/ RemVerifyRemovable(a)
        \/ RemCloseDB(a)
        \/ RemUnlinkBackup(a)
        \/ RemUnlinkWAL(a)
        \/ RemUnlinkSHM(a)
        \/ RemUnlinkDB(a)
        \/ RemDeleteKey(a)
        \/ RemComplete(a)
        \/ UnopenRemStart(a)
        \/ UnopenRemLockLife(a)
        \/ UnopenRemLockAcct(a)
        \/ UnopenRemRecheck(a)
        \/ UnopenRemDelKey(a)
        \/ UnopenRemComplete(a)
    \/ TogglePendingMarker
    \/ PostMigrationDataWrite
    \/ ExternalReplaceDB
    \/ SealedQuiescent

-----------------------------------------------------------------------------
\* Invariants (safety properties)

\* OS flock(2) mutual exclusion for LifecycleLock, AccountLock, and InitLock.
LockMutualExclusion ==
    /\ \A a, b \in Actors : a /= b => ~(lifeFlock[a] = "EX" /\ lifeFlock[b] /= "NONE")
    /\ \A a, b \in Actors : a /= b => ~(acctFlock[a] = "EX" /\ acctFlock[b] /= "NONE")
    /\ \A a, b \in Actors : a /= b => ~(initFlock[a] = "EX" /\ initFlock[b] = "EX")

\* Encrypted database files never lose their matching decryption key.
NoOrphanedEncryptedData ==
    (EncryptedDataExists /\ dbKeyId /= "none") => (secretKey = dbKeyId \/ secretKey /= "none")
    \* Stronger exact check when DB was not replaced externally:
NoOrphanedKeyForCurrentDB ==
    (~dbReplaced /\ EncryptedDataExists) => (secretKey = dbKeyId /\ secretKey /= "none")

\* Sidecar files (-wal, -shm) are always deleted before main mail.db.
NoSidecarWithoutMainDB ==
    (walFile \/ shmFile \/ backupState /= "none") => (dbFile /= "none")

\* No actor unlinks files or deletes the key while any actor still has an open handle.
NoRemovalWhileHandleOpen ==
    \A a \in Actors :
        pc[a] \in {"rem_unlink_backup", "rem_unlink_wal", "rem_unlink_shm", "rem_unlink_db",
                  "rem_delete_key", "unopen_del_key", "open_exclusive_work",
                  "open_exclusive_migrate", "open_rollback_replace", "open_prune_backup"}
        => \A b \in Actors : ~handleOpen[b]

NoRollbackLossOfPendingMarker ==
    \A a \in Actors :
        pc[a] = "open_rollback_replace" =>
            (backupState = "migrated" /\ ~postMigrationWrite /\ hasPendingMarker = backupMarker)

NoRollbackDuringRemoval ==
    \A a \in Actors :
        openMode[a] = "remove" =>
            pc[a] \notin {"open_exclusive_lock_life", "open_exclusive_upgrade",
                          "open_exclusive_work", "open_exclusive_migrate",
                          "open_rollback_replace", "open_prune_backup",
                          "open_restore_shared", "open_ready_after_exclusive", "open_abort_exclusive"}

\* Removal never proceeds past verifyRemovable when a pending send/creation marker exists.
NoRemovalWithPendingRecovery ==
    \A a \in Actors :
        pc[a] \in {"rem_close_db", "rem_unlink_backup", "rem_unlink_wal", "rem_unlink_shm", "rem_unlink_db", "rem_delete_key"}
        => ~hasPendingMarker

\* Removal never unlinks a database file whose on-disk identity changed externally.
NoRemovalOfReplacedDatabase ==
    \A a \in Actors :
        (pc[a] = "rem_unlink_db" /\ dbFile /= "none") => handleIdentity[a] = dbFile

\* Every open handle is protected by AccountLock, or is inside its own active
\* LifecycleLock-protected removal abort/upgrade, or its process sealed the account.
OpenHandleProtectedByLockOrSeal ==
    \A a \in Actors :
        handleOpen[a] =>
            \/ acctFlock[a] \in {"SH", "EX"}
            \/ /\ lifeFlock[a] = "EX"
               /\ pc[a] \in {"rem_upgrade_acct", "rem_rollback_restore", "rem_verify", "rem_close_db"}
            \/ (a \in InProc /\ regSealed /\ regRetainedLifecycleLock)

\* Sealing always retains the exclusive LifecycleLock and blocks future opens/removals.
SealedIntegrity ==
    regSealed => (regRetainedLifecycleLock /\ regRemoving)

\* Tests whether irreversible account sealing can happen WITHOUT any OS flock failure.
NoUnexpectedSealWithoutOSFailure ==
    regSealed => osRestoreFailed

=============================================================================
