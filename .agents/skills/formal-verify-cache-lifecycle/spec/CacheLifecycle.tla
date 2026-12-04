---- MODULE CacheLifecycle ----
\* Formal TLA+ specification of the encrypted per-account SQLite cache
\* lifecycle, OS flock(2) locking, and ADR 0029 removal protocol in:
\*   - internal/persistence/store/lifecycle.go
\*   - internal/persistence/store/store.go
\*   - internal/persistence/store/flock.go
\*   - internal/persistence/store/paths.go
\*   - internal/persistence/crypto/key.go

EXTENDS Naturals, FiniteSets, Sequences, TLC

CONSTANTS
    InProc,     \* Symmetric set of in-process goroutine actors sharing LifecycleRegistry, e.g. {p1, p2}
    Ext         \* Separate OS process actor sharing filesystem, flocks, and SecretStore

PermutationsInProc == Permutations(InProc)

VARIABLES
    \* OS filesystem & SecretStore state
    dbFile,             \* "none" | "v1" | "v2"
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
    handleOpen,         \* [Actors -> BOOLEAN]
    handleIdentity,     \* [Actors -> {"none", "v1", "v2"}]
    pc,                 \* [Actors -> program counter]
    osRestoreFailed     \* BOOLEAN (whether an OS-level flock restoreShared error occurred)

Actors == InProc \cup {Ext}

vars == <<
    dbFile, walFile, shmFile, dbKeyId, secretKey, dbReplaced, hasPendingMarker,
    lifeFlock, acctFlock, initFlock,
    regReaders, regRemoving, regSealed, regRetainedLifecycleLock,
    handleOpen, handleIdentity, pc, osRestoreFailed
>>

EncryptedDataExists == dbFile /= "none" \/ walFile \/ shmFile

NextKeyId == IF dbReplaced THEN "k2" ELSE "k1"
NextDbVer == IF dbReplaced THEN "v2" ELSE "v1"

TypeOK ==
    /\ dbFile \in {"none", "v1", "v2"}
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
    /\ handleIdentity \in [Actors -> {"none", "v1", "v2"}]
    /\ osRestoreFailed \in BOOLEAN
    /\ pc \in [Actors -> {
        "idle",
        "open_acq_life", "open_acq_acct", "open_unlock_life", "open_reg_reader",
        "open_fail_unlock_life", "open_fail_unlock_acct", "open_acq_init",
        "open_key_and_db", "open_release_init_ok", "open_release_init_fail",
        "open_release_lease",
        "handle_open",
        "rem_lock_life", "rem_upgrade_acct", "rem_rollback_restore",
        "rem_verify", "rem_close_db", "rem_unlink_wal", "rem_unlink_shm",
        "rem_unlink_db", "rem_delete_key", "rem_complete",
        "unopen_lock_life", "unopen_lock_acct", "unopen_recheck",
        "unopen_del_key", "unopen_complete",
        "sealed_abort"
        }]

Init ==
    /\ dbFile = "none"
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
\* Open workflow: Manager.Open (store.go:92-178), AcquireShared & AcquireInit
\* (lifecycle.go:117-156), LoadOrCreateKey (crypto/key.go:122-138).

\* store.go:101 -> lifecycle.go:118 (ensureCanOpen)
OpenStart(a) ==
    /\ pc[a] = "idle"
    /\ (a \in InProc => (~regSealed /\ ~regRemoving))
    /\ pc' = [pc EXCEPT ![a] = "open_acq_life"]
    /\ UNCHANGED <<dbFile, walFile, shmFile, dbKeyId, secretKey, dbReplaced, hasPendingMarker,
                   lifeFlock, acctFlock, initFlock, regReaders, regRemoving, regSealed,
                   regRetainedLifecycleLock, handleOpen, handleIdentity, osRestoreFailed>>

\* lifecycle.go:122 (lockFileShared LifecycleLockPath)
OpenLockLifeShared(a) ==
    /\ pc[a] = "open_acq_life"
    /\ IF \E b \in Actors \ {a} : lifeFlock[b] = "EX"
       THEN \* Contention -> ErrInUse, stays idle
            /\ pc' = [pc EXCEPT ![a] = "idle"]
            /\ UNCHANGED <<dbFile, walFile, shmFile, dbKeyId, secretKey, dbReplaced, hasPendingMarker,
                           lifeFlock, acctFlock, initFlock, regReaders, regRemoving, regSealed,
                           regRetainedLifecycleLock, handleOpen, handleIdentity, osRestoreFailed>>
       ELSE /\ lifeFlock' = [lifeFlock EXCEPT ![a] = "SH"]
            /\ pc' = [pc EXCEPT ![a] = "open_acq_acct"]
            /\ UNCHANGED <<dbFile, walFile, shmFile, dbKeyId, secretKey, dbReplaced, hasPendingMarker,
                           acctFlock, initFlock, regReaders, regRemoving, regSealed,
                           regRetainedLifecycleLock, handleOpen, handleIdentity, osRestoreFailed>>

\* lifecycle.go:126-130 (lockFileShared AccountLockPath)
OpenLockAcctShared(a) ==
    /\ pc[a] = "open_acq_acct"
    /\ IF \E b \in Actors \ {a} : acctFlock[b] = "EX"
       THEN /\ pc' = [pc EXCEPT ![a] = "open_fail_unlock_life"]
            /\ UNCHANGED <<dbFile, walFile, shmFile, dbKeyId, secretKey, dbReplaced, hasPendingMarker,
                           lifeFlock, acctFlock, initFlock, regReaders, regRemoving, regSealed,
                           regRetainedLifecycleLock, handleOpen, handleIdentity, osRestoreFailed>>
       ELSE /\ acctFlock' = [acctFlock EXCEPT ![a] = "SH"]
            /\ pc' = [pc EXCEPT ![a] = "open_unlock_life"]
            /\ UNCHANGED <<dbFile, walFile, shmFile, dbKeyId, secretKey, dbReplaced, hasPendingMarker,
                           lifeFlock, initFlock, regReaders, regRemoving, regSealed,
                           regRetainedLifecycleLock, handleOpen, handleIdentity, osRestoreFailed>>

\* lifecycle.go:128 (unlock lifecycleLock when accountLock failed)
OpenFailUnlockLife(a) ==
    /\ pc[a] = "open_fail_unlock_life"
    /\ lifeFlock' = [lifeFlock EXCEPT ![a] = "NONE"]
    /\ pc' = [pc EXCEPT ![a] = "idle"]
    /\ UNCHANGED <<dbFile, walFile, shmFile, dbKeyId, secretKey, dbReplaced, hasPendingMarker,
                   acctFlock, initFlock, regReaders, regRemoving, regSealed,
                   regRetainedLifecycleLock, handleOpen, handleIdentity, osRestoreFailed>>

\* lifecycle.go:131 (unlock lifecycleLock after accountLock succeeded)
OpenUnlockLifeShared(a) ==
    /\ pc[a] = "open_unlock_life"
    /\ lifeFlock' = [lifeFlock EXCEPT ![a] = "NONE"]
    /\ pc' = [pc EXCEPT ![a] = "open_reg_reader"]
    /\ UNCHANGED <<dbFile, walFile, shmFile, dbKeyId, secretKey, dbReplaced, hasPendingMarker,
                   acctFlock, initFlock, regReaders, regRemoving, regSealed,
                   regRetainedLifecycleLock, handleOpen, handleIdentity, osRestoreFailed>>

\* lifecycle.go:136-139, 292-301 (registerReader)
OpenRegisterReader(a) ==
    /\ pc[a] = "open_reg_reader"
    /\ IF a \in InProc
       THEN IF regSealed \/ regRemoving
            THEN /\ pc' = [pc EXCEPT ![a] = "open_fail_unlock_acct"]
                 /\ UNCHANGED regReaders
            ELSE /\ regReaders' = regReaders + 1
                 /\ pc' = [pc EXCEPT ![a] = "open_acq_init"]
       ELSE /\ pc' = [pc EXCEPT ![a] = "open_acq_init"]
            /\ UNCHANGED regReaders
    /\ UNCHANGED <<dbFile, walFile, shmFile, dbKeyId, secretKey, dbReplaced, hasPendingMarker,
                   lifeFlock, acctFlock, initFlock, regRemoving, regSealed,
                   regRetainedLifecycleLock, handleOpen, handleIdentity, osRestoreFailed>>

\* lifecycle.go:137 (unlock accountLock when registerReader failed)
OpenFailUnlockAcct(a) ==
    /\ pc[a] = "open_fail_unlock_acct"
    /\ acctFlock' = [acctFlock EXCEPT ![a] = "NONE"]
    /\ pc' = [pc EXCEPT ![a] = "idle"]
    /\ UNCHANGED <<dbFile, walFile, shmFile, dbKeyId, secretKey, dbReplaced, hasPendingMarker,
                   lifeFlock, initFlock, regReaders, regRemoving, regSealed,
                   regRetainedLifecycleLock, handleOpen, handleIdentity, osRestoreFailed>>

\* store.go:112 -> lifecycle.go:150-156 (AcquireInit)
OpenAcquireInit(a) ==
    /\ pc[a] = "open_acq_init"
    /\ IF \E b \in Actors \ {a} : initFlock[b] = "EX"
       THEN /\ pc' = [pc EXCEPT ![a] = "open_release_lease"]
            /\ UNCHANGED initFlock
       ELSE /\ initFlock' = [initFlock EXCEPT ![a] = "EX"]
            /\ pc' = [pc EXCEPT ![a] = "open_key_and_db"]
    /\ UNCHANGED <<dbFile, walFile, shmFile, dbKeyId, secretKey, dbReplaced, hasPendingMarker,
                   lifeFlock, acctFlock, regReaders, regRemoving, regSealed,
                   regRetainedLifecycleLock, handleOpen, handleIdentity, osRestoreFailed>>

\* store.go:126-178 (openLocked) & crypto/key.go:122-138 (LoadOrCreateKey)
OpenLoadKeyAndOpenDB(a) ==
    /\ pc[a] = "open_key_and_db"
    /\ IF secretKey = "none" /\ EncryptedDataExists
       THEN \* Missing encryption key for existing data -> ErrMissingEncryptionKey
            /\ pc' = [pc EXCEPT ![a] = "open_release_init_fail"]
            /\ UNCHANGED <<dbFile, walFile, shmFile, dbKeyId, secretKey, handleOpen, handleIdentity>>
       ELSE IF secretKey = "none" /\ ~EncryptedDataExists
       THEN \* Generate new 256-bit key, create DB, enable WAL
            /\ secretKey' = NextKeyId
            /\ dbFile' = NextDbVer
            /\ dbKeyId' = NextKeyId
            /\ walFile' = TRUE
            /\ shmFile' = TRUE
            /\ handleOpen' = [handleOpen EXCEPT ![a] = TRUE]
            /\ handleIdentity' = [handleIdentity EXCEPT ![a] = NextDbVer]
            /\ pc' = [pc EXCEPT ![a] = "open_release_init_ok"]
       ELSE IF dbFile = "none"
       THEN \* Secret key survived prior file removal (or partial clean); create fresh DB with existing key
            /\ dbFile' = NextDbVer
            /\ dbKeyId' = secretKey
            /\ walFile' = TRUE
            /\ shmFile' = TRUE
            /\ handleOpen' = [handleOpen EXCEPT ![a] = TRUE]
            /\ handleIdentity' = [handleIdentity EXCEPT ![a] = NextDbVer]
            /\ pc' = [pc EXCEPT ![a] = "open_release_init_ok"]
            /\ UNCHANGED secretKey
       ELSE IF secretKey = dbKeyId
       THEN \* Existing encrypted DB decrypted successfully -> enable WAL
            /\ walFile' = TRUE
            /\ shmFile' = TRUE
            /\ handleOpen' = [handleOpen EXCEPT ![a] = TRUE]
            /\ handleIdentity' = [handleIdentity EXCEPT ![a] = dbFile]
            /\ pc' = [pc EXCEPT ![a] = "open_release_init_ok"]
            /\ UNCHANGED <<dbFile, dbKeyId, secretKey>>
       ELSE \* Key mismatch -> fail closed without modifying DB bytes
            /\ pc' = [pc EXCEPT ![a] = "open_release_init_fail"]
            /\ UNCHANGED <<dbFile, walFile, shmFile, dbKeyId, secretKey, handleOpen, handleIdentity>>
    /\ UNCHANGED <<dbReplaced, hasPendingMarker, lifeFlock, acctFlock, initFlock,
                   regReaders, regRemoving, regSealed, regRetainedLifecycleLock, osRestoreFailed>>

\* store.go:116 (InitLock.Release on success)
OpenReleaseInitOK(a) ==
    /\ pc[a] = "open_release_init_ok"
    /\ initFlock' = [initFlock EXCEPT ![a] = "NONE"]
    /\ pc' = [pc EXCEPT ![a] = "handle_open"]
    /\ UNCHANGED <<dbFile, walFile, shmFile, dbKeyId, secretKey, dbReplaced, hasPendingMarker,
                   lifeFlock, acctFlock, regReaders, regRemoving, regSealed,
                   regRetainedLifecycleLock, handleOpen, handleIdentity, osRestoreFailed>>

\* store.go:116 (InitLock.Release on failure)
OpenReleaseInitFail(a) ==
    /\ pc[a] = "open_release_init_fail"
    /\ initFlock' = [initFlock EXCEPT ![a] = "NONE"]
    /\ pc' = [pc EXCEPT ![a] = "open_release_lease"]
    /\ UNCHANGED <<dbFile, walFile, shmFile, dbKeyId, secretKey, dbReplaced, hasPendingMarker,
                   lifeFlock, acctFlock, regReaders, regRemoving, regSealed,
                   regRetainedLifecycleLock, handleOpen, handleIdentity, osRestoreFailed>>

\* store.go:108 -> lifecycle.go:59-75 (SharedLease.Release on Open error)
OpenReleaseLease(a) ==
    /\ pc[a] = "open_release_lease"
    /\ acctFlock' = [acctFlock EXCEPT ![a] = "NONE"]
    /\ regReaders' = IF a \in InProc /\ regReaders > 0 THEN regReaders - 1 ELSE regReaders
    /\ pc' = [pc EXCEPT ![a] = "idle"]
    /\ UNCHANGED <<dbFile, walFile, shmFile, dbKeyId, secretKey, dbReplaced, hasPendingMarker,
                   lifeFlock, initFlock, regRemoving, regSealed, regRetainedLifecycleLock,
                   handleOpen, handleIdentity, osRestoreFailed>>

-----------------------------------------------------------------------------
\* Close workflow: AccountDB.Close (store.go:267-278) & SharedLease.Release

CloseHandle(a) ==
    /\ pc[a] = "handle_open"
    /\ handleOpen[a] = TRUE
    /\ handleOpen' = [handleOpen EXCEPT ![a] = FALSE]
    /\ handleIdentity' = [handleIdentity EXCEPT ![a] = "none"]
    /\ acctFlock' = [acctFlock EXCEPT ![a] = "NONE"]
    /\ regReaders' = IF a \in InProc /\ regReaders > 0 THEN regReaders - 1 ELSE regReaders
    /\ pc' = [pc EXCEPT ![a] = "idle"]
    /\ UNCHANGED <<dbFile, walFile, shmFile, dbKeyId, secretKey, dbReplaced, hasPendingMarker,
                   lifeFlock, initFlock, regRemoving, regSealed, regRetainedLifecycleLock,
                   osRestoreFailed>>

\* Concurrent AccountDB.Close() invoked on the same *AccountDB handle by another
\* goroutine while AccountDB.Remove() is in progress between activeDB() (store.go:284)
\* and markClosed() (store.go:299). Close() sets closed=true, closes SQLite, and
\* releases SharedLease (closing accountLock fd -> acctFlock[p]="NONE", regReaders--).
ConcurrentCloseOnRemovingHandle(p) ==
    /\ p \in InProc
    /\ pc[p] \in {"rem_lock_life", "rem_upgrade_acct", "rem_verify", "rem_close_db"}
    /\ handleOpen[p] = TRUE
    /\ handleOpen' = [handleOpen EXCEPT ![p] = FALSE]
    /\ handleIdentity' = [handleIdentity EXCEPT ![p] = "none"]
    /\ acctFlock' = [acctFlock EXCEPT ![p] = "NONE"]
    /\ regReaders' = IF regReaders > 0 THEN regReaders - 1 ELSE 0
    /\ UNCHANGED <<dbFile, walFile, shmFile, dbKeyId, secretKey, dbReplaced, hasPendingMarker,
                   lifeFlock, initFlock, regRemoving, regSealed, regRetainedLifecycleLock,
                   pc, osRestoreFailed>>

-----------------------------------------------------------------------------
\* Open-handle Removal: AccountDB.Remove (store.go:283-318) &
\* AcquireRemovalGate / rollbackFailedUpgrade / RestoreShared / sealAccount (lifecycle.go)

\* store.go:284-289 -> lifecycle.go:159-165, 311-320 (beginRemoval(key, 1))
RemBegin(a) ==
    /\ pc[a] = "handle_open"
    /\ handleOpen[a] = TRUE
    /\ (a \in InProc => (~regSealed /\ ~regRemoving /\ regReaders = 1))
    /\ regRemoving' = IF a \in InProc THEN TRUE ELSE regRemoving
    /\ pc' = [pc EXCEPT ![a] = "rem_lock_life"]
    /\ UNCHANGED <<dbFile, walFile, shmFile, dbKeyId, secretKey, dbReplaced, hasPendingMarker,
                   lifeFlock, acctFlock, initFlock, regReaders, regSealed,
                   regRetainedLifecycleLock, handleOpen, handleIdentity, osRestoreFailed>>

\* lifecycle.go:167-171 (lockFileExclusive LifecycleLockPath)
RemLockLifeEx(a) ==
    /\ pc[a] = "rem_lock_life"
    /\ IF \E b \in Actors \ {a} : lifeFlock[b] /= "NONE"
       THEN \* Contention -> endRemoval and return ErrInUse to handle_open (or idle if closed concurrently)
            /\ regRemoving' = IF a \in InProc THEN FALSE ELSE regRemoving
            /\ pc' = [pc EXCEPT ![a] = IF handleOpen[a] THEN "handle_open" ELSE "idle"]
            /\ UNCHANGED lifeFlock
       ELSE /\ lifeFlock' = [lifeFlock EXCEPT ![a] = "EX"]
            /\ pc' = [pc EXCEPT ![a] = "rem_upgrade_acct"]
            /\ UNCHANGED regRemoving
    /\ UNCHANGED <<dbFile, walFile, shmFile, dbKeyId, secretKey, dbReplaced, hasPendingMarker,
                   acctFlock, initFlock, regReaders, regSealed, regRetainedLifecycleLock,
                   handleOpen, handleIdentity, osRestoreFailed>>

\* lifecycle.go:173-175 -> flock.go:46-57 (tryUpgradeExclusive)
\* On Linux flock(2), converting SH -> EX is non-atomic and can drop caller's SH lock on EWOULDBLOCK.
RemUpgradeAcctEx(a) ==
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
    /\ UNCHANGED <<dbFile, walFile, shmFile, dbKeyId, secretKey, dbReplaced, hasPendingMarker,
                   lifeFlock, initFlock, regReaders, regRemoving, regSealed,
                   regRetainedLifecycleLock, handleOpen, handleIdentity, osRestoreFailed>>

\* lifecycle.go:215-232, 330-351 & flock.go:59-74 (rollbackFailedUpgrade / RestoreShared)
RemRollbackRestoreOK(a) ==
    /\ pc[a] = "rem_rollback_restore"
    /\ handleOpen[a] = TRUE \* Closed lock always fails restoreShared at flock.go:63-64!
    /\ ~(\E b \in Actors \ {a} : acctFlock[b] = "EX")
    /\ acctFlock' = [acctFlock EXCEPT ![a] = "SH"]
    /\ regRemoving' = IF a \in InProc THEN FALSE ELSE regRemoving
    /\ lifeFlock' = [lifeFlock EXCEPT ![a] = "NONE"]
    /\ pc' = [pc EXCEPT ![a] = "handle_open"]
    /\ UNCHANGED <<dbFile, walFile, shmFile, dbKeyId, secretKey, dbReplaced, hasPendingMarker,
                   initFlock, regReaders, regSealed, regRetainedLifecycleLock,
                   handleOpen, handleIdentity, osRestoreFailed>>

\* Failure path of restoreShared:
\* (a) Concurrent Close() set l.file = nil (acctFlock="NONE", handleOpen=FALSE -> osRestoreFailed stays FALSE)
\* (b) OS-level flock failure after LOCK_UN while handleOpen=TRUE (sets osRestoreFailed=TRUE)
RemRollbackRestoreFail(a) ==
    /\ pc[a] = "rem_rollback_restore"
    /\ \/ /\ handleOpen[a] = FALSE
          /\ osRestoreFailed' = osRestoreFailed
       \/ /\ handleOpen[a] = TRUE
          /\ osRestoreFailed' = TRUE
    /\ IF a \in InProc
       THEN \* sealAccount: retain exclusive LifecycleLock until process exit (ADR 0029, lifecycle.go:223, 330-337)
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
    /\ UNCHANGED <<dbFile, walFile, shmFile, dbKeyId, secretKey, dbReplaced, hasPendingMarker,
                   initFlock, regReaders>>

\* store.go:295, 341-366 (verifyRemovable) -> restoreOnAbort on failure (397-402)
RemVerifyRemovable(a) ==
    /\ pc[a] = "rem_verify"
    /\ IF dbFile /= "none" /\ handleIdentity[a] = dbFile /\ ~hasPendingMarker
       THEN /\ pc' = [pc EXCEPT ![a] = "rem_close_db"]
       ELSE /\ pc' = [pc EXCEPT ![a] = "rem_rollback_restore"]
    /\ UNCHANGED <<dbFile, walFile, shmFile, dbKeyId, secretKey, dbReplaced, hasPendingMarker,
                   lifeFlock, acctFlock, initFlock, regReaders, regRemoving, regSealed,
                   regRetainedLifecycleLock, handleOpen, handleIdentity, osRestoreFailed>>

\* store.go:299-307 (markClosed + closeDBAndZeroKey; a.identity stays on AccountDB until Remove returns)
RemCloseDB(a) ==
    /\ pc[a] = "rem_close_db"
    /\ IF ~handleOpen[a]
       THEN \* Concurrent Close() beat us -> CompleteRemoval & return ErrClosed (store.go:300-302)
            /\ pc' = [pc EXCEPT ![a] = "rem_complete"]
            /\ UNCHANGED handleOpen
       ELSE /\ handleOpen' = [handleOpen EXCEPT ![a] = FALSE]
            /\ pc' = [pc EXCEPT ![a] = "rem_unlink_wal"]
    /\ UNCHANGED <<dbFile, walFile, shmFile, dbKeyId, secretKey, dbReplaced, hasPendingMarker,
                   lifeFlock, acctFlock, initFlock, regReaders, regRemoving, regSealed,
                   regRetainedLifecycleLock, handleIdentity, osRestoreFailed>>

\* paths.go:196-206 (removeDatabaseFiles: -wal first)
RemUnlinkWAL(a) ==
    /\ pc[a] = "rem_unlink_wal"
    /\ \/ /\ walFile' = FALSE
          /\ pc' = [pc EXCEPT ![a] = "rem_unlink_shm"]
       \/ \* OS error unlinking -wal -> abort removal preserving -shm, main DB, and SecretStore key (ADR 0029)
          /\ pc' = [pc EXCEPT ![a] = "rem_complete"]
          /\ UNCHANGED walFile
    /\ UNCHANGED <<dbFile, shmFile, dbKeyId, secretKey, dbReplaced, hasPendingMarker,
                   lifeFlock, acctFlock, initFlock, regReaders, regRemoving, regSealed,
                   regRetainedLifecycleLock, handleOpen, handleIdentity, osRestoreFailed>>

\* paths.go:198-206 (-shm second)
RemUnlinkSHM(a) ==
    /\ pc[a] = "rem_unlink_shm"
    /\ \/ /\ shmFile' = FALSE
          /\ pc' = [pc EXCEPT ![a] = "rem_unlink_db"]
       \/ \* OS error unlinking -shm -> abort removal preserving main DB and key for retry (ADR 0029)
          /\ pc' = [pc EXCEPT ![a] = "rem_complete"]
          /\ UNCHANGED shmFile
    /\ UNCHANGED <<dbFile, walFile, dbKeyId, secretKey, dbReplaced, hasPendingMarker,
                   lifeFlock, acctFlock, initFlock, regReaders, regRemoving, regSealed,
                   regRetainedLifecycleLock, handleOpen, handleIdentity, osRestoreFailed>>

\* paths.go:199-206 (main mail.db last)
RemUnlinkDB(a) ==
    /\ pc[a] = "rem_unlink_db"
    /\ \/ /\ dbFile' = "none"
          /\ dbKeyId' = "none"
          /\ pc' = [pc EXCEPT ![a] = "rem_delete_key"]
       \/ \* OS error unlinking main DB -> preserve key (store.go:309-311)
          /\ pc' = [pc EXCEPT ![a] = "rem_complete"]
          /\ UNCHANGED <<dbFile, dbKeyId>>
    /\ UNCHANGED <<walFile, shmFile, secretKey, dbReplaced, hasPendingMarker,
                   lifeFlock, acctFlock, initFlock, regReaders, regRemoving, regSealed,
                   regRetainedLifecycleLock, handleOpen, handleIdentity, osRestoreFailed>>

\* store.go:313-316 -> crypto/key.go:153-159 (DeleteKey only after all files gone)
RemDeleteKey(a) ==
    /\ pc[a] = "rem_delete_key"
    /\ \/ /\ secretKey' = "none"
          /\ pc' = [pc EXCEPT ![a] = "rem_complete"]
       \/ \* Keystore error -> harmless, next removal or open recovers
          /\ pc' = [pc EXCEPT ![a] = "rem_complete"]
          /\ UNCHANGED secretKey
    /\ UNCHANGED <<dbFile, walFile, shmFile, dbKeyId, dbReplaced, hasPendingMarker,
                   lifeFlock, acctFlock, initFlock, regReaders, regRemoving, regSealed,
                   regRetainedLifecycleLock, handleOpen, handleIdentity, osRestoreFailed>>

\* lifecycle.go:235-254 (CompleteRemoval: lease.Release + endRemoval + unlock lifecycleLock)
RemComplete(a) ==
    /\ pc[a] = "rem_complete"
    /\ IF acctFlock[a] /= "NONE"
       THEN /\ acctFlock' = [acctFlock EXCEPT ![a] = "NONE"]
            /\ regReaders' = IF a \in InProc /\ regReaders > 0 THEN regReaders - 1 ELSE regReaders
       ELSE /\ UNCHANGED <<acctFlock, regReaders>>
    /\ regRemoving' = IF a \in InProc THEN FALSE ELSE regRemoving
    /\ lifeFlock' = [lifeFlock EXCEPT ![a] = "NONE"]
    /\ handleIdentity' = [handleIdentity EXCEPT ![a] = "none"]
    /\ pc' = [pc EXCEPT ![a] = "idle"]
    /\ UNCHANGED <<dbFile, walFile, shmFile, dbKeyId, secretKey, dbReplaced, hasPendingMarker,
                   initFlock, regSealed, regRetainedLifecycleLock, handleOpen,
                   osRestoreFailed>>

-----------------------------------------------------------------------------
\* Unopened Removal: Manager.Remove when EncryptedDataExists == FALSE (store.go:208-230)

UnopenRemStart(a) ==
    /\ pc[a] = "idle"
    /\ ~EncryptedDataExists
    /\ secretKey /= "none" \* Only interesting to attempt when key exists
    /\ (a \in InProc => (~regSealed /\ ~regRemoving /\ regReaders = 0))
    /\ regRemoving' = IF a \in InProc THEN TRUE ELSE regRemoving
    /\ pc' = [pc EXCEPT ![a] = "unopen_lock_life"]
    /\ UNCHANGED <<dbFile, walFile, shmFile, dbKeyId, secretKey, dbReplaced, hasPendingMarker,
                   lifeFlock, acctFlock, initFlock, regReaders, regSealed,
                   regRetainedLifecycleLock, handleOpen, handleIdentity, osRestoreFailed>>

UnopenRemLockLife(a) ==
    /\ pc[a] = "unopen_lock_life"
    /\ IF \E b \in Actors \ {a} : lifeFlock[b] /= "NONE"
       THEN /\ regRemoving' = IF a \in InProc THEN FALSE ELSE regRemoving
            /\ pc' = [pc EXCEPT ![a] = "idle"]
            /\ UNCHANGED lifeFlock
       ELSE /\ lifeFlock' = [lifeFlock EXCEPT ![a] = "EX"]
            /\ pc' = [pc EXCEPT ![a] = "unopen_lock_acct"]
            /\ UNCHANGED regRemoving
    /\ UNCHANGED <<dbFile, walFile, shmFile, dbKeyId, secretKey, dbReplaced, hasPendingMarker,
                   acctFlock, initFlock, regReaders, regSealed, regRetainedLifecycleLock,
                   handleOpen, handleIdentity, osRestoreFailed>>

UnopenRemLockAcct(a) ==
    /\ pc[a] = "unopen_lock_acct"
    /\ IF \E b \in Actors \ {a} : acctFlock[b] /= "NONE"
       THEN /\ regRemoving' = IF a \in InProc THEN FALSE ELSE regRemoving
            /\ lifeFlock' = [lifeFlock EXCEPT ![a] = "NONE"]
            /\ pc' = [pc EXCEPT ![a] = "idle"]
            /\ UNCHANGED acctFlock
       ELSE /\ acctFlock' = [acctFlock EXCEPT ![a] = "EX"]
            /\ pc' = [pc EXCEPT ![a] = "unopen_recheck"]
            /\ UNCHANGED <<regRemoving, lifeFlock>>
    /\ UNCHANGED <<dbFile, walFile, shmFile, dbKeyId, secretKey, dbReplaced, hasPendingMarker,
                   initFlock, regReaders, regSealed, regRetainedLifecycleLock,
                   handleOpen, handleIdentity, osRestoreFailed>>

\* store.go:218-225: abort if another Open created files before exclusive gate completed
UnopenRemRecheck(a) ==
    /\ pc[a] = "unopen_recheck"
    /\ IF EncryptedDataExists
       THEN pc' = [pc EXCEPT ![a] = "unopen_complete"]
       ELSE pc' = [pc EXCEPT ![a] = "unopen_del_key"]
    /\ UNCHANGED <<dbFile, walFile, shmFile, dbKeyId, secretKey, dbReplaced, hasPendingMarker,
                   lifeFlock, acctFlock, initFlock, regReaders, regRemoving, regSealed,
                   regRetainedLifecycleLock, handleOpen, handleIdentity, osRestoreFailed>>

UnopenRemDelKey(a) ==
    /\ pc[a] = "unopen_del_key"
    /\ secretKey' = "none"
    /\ pc' = [pc EXCEPT ![a] = "unopen_complete"]
    /\ UNCHANGED <<dbFile, walFile, shmFile, dbKeyId, dbReplaced, hasPendingMarker,
                   lifeFlock, acctFlock, initFlock, regReaders, regRemoving, regSealed,
                   regRetainedLifecycleLock, handleOpen, handleIdentity, osRestoreFailed>>

UnopenRemComplete(a) ==
    /\ pc[a] = "unopen_complete"
    /\ acctFlock' = [acctFlock EXCEPT ![a] = "NONE"]
    /\ regRemoving' = IF a \in InProc THEN FALSE ELSE regRemoving
    /\ lifeFlock' = [lifeFlock EXCEPT ![a] = "NONE"]
    /\ pc' = [pc EXCEPT ![a] = "idle"]
    /\ UNCHANGED <<dbFile, walFile, shmFile, dbKeyId, secretKey, dbReplaced, hasPendingMarker,
                   initFlock, regReaders, regSealed, regRetainedLifecycleLock,
                   handleOpen, handleIdentity, osRestoreFailed>>

-----------------------------------------------------------------------------
\* Environment transitions: pending workflow markers & external DB replacement

TogglePendingMarker ==
    /\ \E p \in Actors : handleOpen[p] = TRUE /\ pc[p] = "handle_open"
    /\ hasPendingMarker' = ~hasPendingMarker
    /\ UNCHANGED <<dbFile, walFile, shmFile, dbKeyId, secretKey, dbReplaced,
                   lifeFlock, acctFlock, initFlock, regReaders, regRemoving, regSealed,
                   regRetainedLifecycleLock, handleOpen, handleIdentity, pc, osRestoreFailed>>

ExternalReplaceDB ==
    /\ ~dbReplaced
    /\ dbFile = "v1"
    /\ dbReplaced' = TRUE
    /\ dbFile' = "v2"
    /\ dbKeyId' = "k2"
    /\ UNCHANGED <<walFile, shmFile, secretKey, hasPendingMarker,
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
        \/ OpenLoadKeyAndOpenDB(a)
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
    \/ \E p \in InProc : ConcurrentCloseOnRemovingHandle(p)
    \/ TogglePendingMarker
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

\* Sidecar files (-wal, -shm) are always deleted before main mail.db (ADR 0029).
NoSidecarWithoutMainDB ==
    (walFile \/ shmFile) => (dbFile /= "none")

\* No actor unlinks files or deletes the key while any actor still has an open handle.
NoRemovalWhileHandleOpen ==
    \A a \in Actors :
        pc[a] \in {"rem_unlink_wal", "rem_unlink_shm", "rem_unlink_db", "rem_delete_key", "unopen_del_key"}
        => \A b \in Actors : ~handleOpen[b]

\* Removal never proceeds past verifyRemovable when a pending send/creation marker exists.
NoRemovalWithPendingRecovery ==
    \A a \in Actors :
        pc[a] \in {"rem_close_db", "rem_unlink_wal", "rem_unlink_shm", "rem_unlink_db", "rem_delete_key"}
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
