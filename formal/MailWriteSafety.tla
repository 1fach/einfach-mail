---- MODULE MailWriteSafety ----
\* Mail write safety: reservations, process-local sync readiness, durable
\* recovery markers, and crash/restart for one account. Each action names the
\* Go symbol it models:
\*   - internal/application/shared/reservations.go  (ReservationRegistry)
\*   - internal/application/shared/recovery.go      (AccountRecovery.mailSyncReady)
\*   - internal/application/mail/send.go            (reserveSend, stageSendMarker, finish*)
\*   - internal/application/mail/drafts.go          (SaveNewDraft, RecoverPendingDraftSave,
\*                                                   SendSavedDraft, prepareDraftWrite)
\*   - internal/application/mail/empty_folder.go    (EmptyDeletedItems, settleEmptyFolder,
\*                                                   EmptyFolder, stageEmptyFolder,
\*                                                   settleEmptyFolderToDeletedItems)
\*   - internal/application/mail/folders.go         (prepareFolderWrite, finishFolderWrite;
\*                                                   CreateFolder, RenameFolder, MoveFolder,
\*                                                   DeleteFolder)
\*   - internal/application/mail/sync.go            (SynchronizeAccount, synchronizeReserved)
\*   - internal/persistence/mail/pending_send.go    (mail_pending_send)
\*   - internal/persistence/mail/pending_draft.go   (mail_pending_draft_save)
\*   - internal/persistence/mail/sync.go            (updateSyncProgress clears the folder marker)
\* plus the folder-marker helpers reserveFolderForWrite, ensureFoldersWritable,
\* stageMessageWrite, clearFolderMarkerAfter (internal/application/mail/actions.go)
\* and RequireFolderWriteSync / ClearFolderWriteSyncRequirement
\* (internal/persistence/mail/messages.go) that every folder write goes through.

EXTENDS Naturals, FiniteSets, Sequences, TLC

CONSTANTS
    Procs,          \* symmetric goroutines sharing one AccountSession, e.g. {p1, p2}
    Drafts,         \* the cached Drafts folder
    DeletedItems,   \* the cached Deleted Items folder
    MaxRestarts     \* bound on process crash/restart

Folders == {Drafts, DeletedItems}
\* synchronizeReserved walks the cached folders in list order.
SyncOrder == <<Drafts, DeletedItems>>
None == "none"
Outcomes == {"ok", "rejected", "unknown"}
\* EmptyFolder also learns that nothing moved ("noop": EmptyFolderNothing or a
\* report that changed nothing), which leaves the server as it was.
EdOutcomes == Outcomes \cup {"noop"}
\* A draft save that has files is more than one write. "stopped" means the draft
\* exists and a later step did not complete: the save is partial.
DraftOutcomes == EdOutcomes \cup {"stopped"}
DraftMarkers == {"none", "create", "step", "incomplete"}
\* "ok" and "unknown" may have changed the server; "rejected" did not.
MayHaveChanged(o) == o \in {"ok", "unknown"}

PermutationsProcs == Permutations(Procs)

VARIABLES
    \* Per-goroutine control state.
    pc,             \* [Procs -> phase]
    opFolder,       \* [Procs -> Folders \cup {None}]
    opKind,         \* [Procs -> {"none", "single", "saved", "draft"}]
    opOut,          \* [Procs -> EdOutcomes \cup {None}] provider answer
    afterFolderWrite, \* [Procs -> BOOLEAN] SynchronizeAccount called by finishFolderWrite
    syncIdx,        \* [Procs -> 0..Len(SyncOrder)+1]

    \* In-memory ReservationRegistry maps (reservations.go).
    resAccount,     \* Procs \cup {None}
    resFolder,      \* [Folders -> Procs \cup {None}]

    \* In-memory AccountRecovery.mailSyncReady (recovery.go).
    mailSyncReady,  \* BOOLEAN

    \* Durable cache rows (survive restart).
    folderMarker,   \* [Folders -> BOOLEAN] mail_folder_write_sync_requirement
    pendingSend,    \* {"none","single","create","ready","sending"} mail_pending_send phase
    pendingDraft,   \* {"none","create","step","incomplete"} mail_pending_draft_save phase

    \* Ghost state: what the server may hold that the app has not reconciled.
    folderStale,    \* [Folders -> BOOLEAN] a folder write may have changed the server unseen
    hierarchyStale, \* BOOLEAN a folder create/rename/move may have changed the tree unseen
    sendInDoubt,    \* BOOLEAN a send-like request may have been delivered unseen
    draftInDoubt,   \* BOOLEAN a draft create or file save may have happened, or stopped, unseen

    restarts        \* 0..MaxRestarts

vars == <<pc, opFolder, opKind, opOut, afterFolderWrite, syncIdx,
          resAccount, resFolder, mailSyncReady,
          folderMarker, pendingSend, pendingDraft,
          folderStale, hierarchyStale, sendInDoubt, draftInDoubt, restarts>>

localVars == <<opFolder, opKind, opOut, afterFolderWrite, syncIdx>>
durableVars == <<folderMarker, pendingSend, pendingDraft>>
ghostVars == <<folderStale, hierarchyStale, sendInDoubt, draftInDoubt>>

Phases == {
    "idle",
    \* folder write: EmptyDeletedItems, UpdateServerDraft, DiscardServerDraft, message writes
    "fw_reserved", "fw_ready", "fw_writable", "fw_marked", "fw_dispatched",
    \* folder hierarchy write: CreateFolder, RenameFolder, MoveFolder, DeleteFolder
    "hw_reserved", "hw_ready", "hw_dispatched", "hw_sync_pending",
    \* EmptyFolder: the folder's messages move to Deleted Items, two folders at once
    "ed_reserved", "ed_checked", "ed_src_marked", "ed_marked", "ed_dispatched",
    \* SynchronizeAccount
    "s_reserved", "s_tree", "s_folders", "s_done",
    \* send-like writes: SendMessage/ReplyToMessage, SendSavedDraft, ReplyAllToMessage/ForwardMessage
    "sd_reserved", "sd_checked", "sd_staged", "sd_dispatched",
    "sd_ready", "sd_prepared", "sd_send_staged", "sd_send_dispatched",
    \* ResolvePendingSend
    "rs_reserved",
    \* SaveNewDraft
    "dc_reserved", "dc_checked", "dc_staged", "dc_dispatched",
    \* RecoverPendingDraftSave / DismissPendingDraftSave
    "rd_reserved"
}

TypeOK ==
    /\ pc \in [Procs -> Phases]
    /\ opFolder \in [Procs -> Folders \cup {None}]
    /\ opKind \in [Procs -> {"none", "single", "saved", "draft", "adopt"}]
    /\ opOut \in [Procs -> DraftOutcomes \cup {None}]
    /\ afterFolderWrite \in [Procs -> BOOLEAN]
    /\ syncIdx \in [Procs -> 0..(Len(SyncOrder) + 1)]
    /\ resAccount \in Procs \cup {None}
    /\ resFolder \in [Folders -> Procs \cup {None}]
    /\ mailSyncReady \in BOOLEAN
    /\ folderMarker \in [Folders -> BOOLEAN]
    /\ pendingSend \in {"none", "single", "create", "ready", "sending"}
    /\ pendingDraft \in DraftMarkers
    /\ folderStale \in [Folders -> BOOLEAN]
    /\ hierarchyStale \in BOOLEAN
    /\ sendInDoubt \in BOOLEAN
    /\ draftInDoubt \in BOOLEAN
    /\ restarts \in 0..MaxRestarts

Init ==
    /\ pc = [p \in Procs |-> "idle"]
    /\ opFolder = [p \in Procs |-> None]
    /\ opKind = [p \in Procs |-> "none"]
    /\ opOut = [p \in Procs |-> None]
    /\ afterFolderWrite = [p \in Procs |-> FALSE]
    /\ syncIdx = [p \in Procs |-> 0]
    /\ resAccount = None
    /\ resFolder = [f \in Folders |-> None]
    \* NewAccountRecovery: a fresh process requires a mail sync before writes.
    /\ mailSyncReady = FALSE
    /\ folderMarker = [f \in Folders |-> FALSE]
    /\ pendingSend = "none"
    /\ pendingDraft = "none"
    /\ folderStale = [f \in Folders |-> FALSE]
    /\ hierarchyStale = FALSE
    /\ sendInDoubt = FALSE
    /\ draftInDoubt = FALSE
    /\ restarts = 0

-----------------------------------------------------------------------------
\* ReservationRegistry (reservations.go)

AccountBusy == resAccount /= None \/ \E f \in Folders : resFolder[f] /= None

\* ReserveAccount: refuses while the account or any of its folders is reserved.
ReserveAccount(p) ==
    /\ ~AccountBusy
    /\ resAccount' = p

\* ReserveFolders(f): refuses while f or the account is reserved.
ReserveFolder(p, f) ==
    /\ resAccount = None
    /\ resFolder[f] = None
    /\ resFolder' = [resFolder EXCEPT ![f] = p]

\* Reservation.Release for whatever p holds, and back to idle with cleared locals.
ReleaseAndIdle(p) ==
    /\ resAccount' = IF resAccount = p THEN None ELSE resAccount
    /\ resFolder' = [f \in Folders |-> IF resFolder[f] = p THEN None ELSE resFolder[f]]
    /\ pc' = [pc EXCEPT ![p] = "idle"]
    /\ opFolder' = [opFolder EXCEPT ![p] = None]
    /\ opKind' = [opKind EXCEPT ![p] = "none"]
    /\ opOut' = [opOut EXCEPT ![p] = None]
    /\ afterFolderWrite' = [afterFolderWrite EXCEPT ![p] = FALSE]
    /\ syncIdx' = [syncIdx EXCEPT ![p] = 0]

Goto(p, phase) == pc' = [pc EXCEPT ![p] = phase]

-----------------------------------------------------------------------------
\* Folder writes on cached messages (actions.go reserveFolderForWrite,
\* stageMessageWrite; drafts.go prepareDraftWrite; empty_folder.go EmptyDeletedItems).

FolderWriteReserve(p, f) ==
    /\ pc[p] = "idle"
    /\ ReserveFolder(p, f)
    /\ Goto(p, "fw_reserved")
    /\ opFolder' = [opFolder EXCEPT ![p] = f]
    /\ UNCHANGED <<opKind, opOut, afterFolderWrite, syncIdx, resAccount, mailSyncReady,
                   durableVars, ghostVars, restarts>>

\* reserveFolderForWrite -> ensureAccountSyncReady (AccountRecovery.MailSyncReady).
FolderWriteCheckSyncReady(p) ==
    /\ pc[p] = "fw_reserved"
    /\ IF mailSyncReady
       THEN /\ Goto(p, "fw_ready")
            /\ UNCHANGED <<localVars, resAccount, resFolder>>
       ELSE ReleaseAndIdle(p)
    /\ UNCHANGED <<mailSyncReady, durableVars, ghostVars, restarts>>

\* reserveFolderForWrite -> ensureFoldersWritable (FolderWriteSyncRequired).
FolderWriteCheckWritable(p) ==
    /\ pc[p] = "fw_ready"
    /\ IF ~folderMarker[opFolder[p]]
       THEN /\ Goto(p, "fw_writable")
            /\ UNCHANGED <<localVars, resAccount, resFolder>>
       ELSE ReleaseAndIdle(p)
    /\ UNCHANGED <<mailSyncReady, durableVars, ghostVars, restarts>>

\* RequireFolderWriteSync commits the durable marker before dispatch; a cache
\* failure refuses the write.
FolderWriteRequireMarker(p) ==
    /\ pc[p] = "fw_writable"
    /\ \/ /\ folderMarker' = [folderMarker EXCEPT ![opFolder[p]] = TRUE]
          /\ Goto(p, "fw_marked")
          /\ UNCHANGED <<localVars, resAccount, resFolder>>
       \/ /\ ReleaseAndIdle(p)
          /\ UNCHANGED folderMarker
    /\ UNCHANGED <<mailSyncReady, pendingSend, pendingDraft, ghostVars, restarts>>

\* The single provider request (EmptyFolder, UpdateServerDraft, DiscardServerDraft,
\* UpdateMessageReadState, ...). Never retried.
FolderWriteDispatch(p) ==
    /\ pc[p] = "fw_marked"
    /\ \E o \in Outcomes :
          /\ opOut' = [opOut EXCEPT ![p] = o]
          /\ folderStale' = [folderStale EXCEPT ![opFolder[p]] = @ \/ MayHaveChanged(o)]
    /\ Goto(p, "fw_dispatched")
    /\ UNCHANGED <<opFolder, opKind, afterFolderWrite, syncIdx, resAccount, resFolder,
                   mailSyncReady, durableVars, hierarchyStale, sendInDoubt, draftInDoubt, restarts>>

\* Confirmed: the cache commit clears the marker atomically (RemoveCachedMessage,
\* RemoveCachedFolderMessages, ClearFolderWriteSyncRequirement), or fails / a
\* partial EmptyFolderReport leaves it. Rejected: clearFolderMarkerAfter, which
\* may fail. Unknown: the marker stays. The deferred Release follows.
FolderWriteFinish(p) ==
    /\ pc[p] = "fw_dispatched"
    /\ LET f == opFolder[p] IN
       CASE opOut[p] = "ok" ->
              \/ /\ folderMarker' = [folderMarker EXCEPT ![f] = FALSE]
                 /\ folderStale' = [folderStale EXCEPT ![f] = FALSE]
              \/ UNCHANGED <<folderMarker, folderStale>>
         [] opOut[p] = "rejected" ->
              /\ \/ folderMarker' = [folderMarker EXCEPT ![f] = FALSE]
                 \/ UNCHANGED folderMarker
              /\ UNCHANGED folderStale
         [] OTHER -> UNCHANGED <<folderMarker, folderStale>>
    /\ ReleaseAndIdle(p)
    /\ UNCHANGED <<mailSyncReady, pendingSend, pendingDraft, hierarchyStale, sendInDoubt,
                   draftInDoubt, restarts>>

-----------------------------------------------------------------------------
\* Dual-folder EmptyFolder (empty_folder.go EmptyFolder, stageEmptyFolder,
\* settleEmptyFolderToDeletedItems). The model empties Drafts into DeletedItems:
\* ReserveFolders takes both atomically, both get a durable marker before the
\* single dispatch, and Deleted Items keeps its marker after messages moved into
\* it until a sync lists them. Emptying Deleted Items itself is refused
\* (ErrEmptyFolderScope) and changes no state, so it is not modelled.

\* ReserveFolders(Drafts, DeletedItems): refuses while either folder or the
\* account is reserved; takes both or neither.
EmptyToDeletedReserve(p) ==
    /\ pc[p] = "idle"
    /\ resAccount = None
    /\ resFolder[Drafts] = None
    /\ resFolder[DeletedItems] = None
    /\ resFolder' = [f \in Folders |-> p]
    /\ Goto(p, "ed_reserved")
    /\ opFolder' = [opFolder EXCEPT ![p] = Drafts]
    /\ UNCHANGED <<opKind, opOut, afterFolderWrite, syncIdx, resAccount, mailSyncReady,
                   durableVars, ghostVars, restarts>>

\* stageEmptyFolder: the sync-ready check, the repeated hierarchy checks, and
\* ensureFoldersWritable for both folders, all under the reservation.
EmptyToDeletedCheck(p) ==
    /\ pc[p] = "ed_reserved"
    /\ IF mailSyncReady /\ ~folderMarker[Drafts] /\ ~folderMarker[DeletedItems]
       THEN \/ /\ Goto(p, "ed_checked")
               /\ UNCHANGED <<localVars, resAccount, resFolder>>
            \/ ReleaseAndIdle(p)   \* the fresh hierarchy or the Deleted Items role refused
       ELSE ReleaseAndIdle(p)
    /\ UNCHANGED <<mailSyncReady, durableVars, ghostVars, restarts>>

\* RequireFolderWriteSync(folder): the first marker; a cache failure refuses.
EmptyToDeletedMarkSource(p) ==
    /\ pc[p] = "ed_checked"
    /\ \/ /\ folderMarker' = [folderMarker EXCEPT ![Drafts] = TRUE]
          /\ Goto(p, "ed_src_marked")
          /\ UNCHANGED <<localVars, resAccount, resFolder>>
       \/ /\ ReleaseAndIdle(p)
          /\ UNCHANGED folderMarker
    /\ UNCHANGED <<mailSyncReady, pendingSend, pendingDraft, ghostVars, restarts>>

\* RequireFolderWriteSync(deletedItems): the second marker. When it fails the
\* first is cleared (clearFolderMarkerAfter, which may itself fail) and nothing
\* is sent.
EmptyToDeletedMarkDestination(p) ==
    /\ pc[p] = "ed_src_marked"
    /\ \/ /\ folderMarker' = [folderMarker EXCEPT ![DeletedItems] = TRUE]
          /\ Goto(p, "ed_marked")
          /\ UNCHANGED <<localVars, resAccount, resFolder>>
       \/ /\ \/ folderMarker' = [folderMarker EXCEPT ![Drafts] = FALSE]
             \/ UNCHANGED folderMarker
          /\ ReleaseAndIdle(p)
    /\ UNCHANGED <<mailSyncReady, pendingSend, pendingDraft, ghostVars, restarts>>

\* The single EmptyFolderToDeletedItems request. Never retried. Both folders may
\* differ from the cache afterwards: the source lost messages and Deleted Items
\* gained them.
EmptyToDeletedDispatch(p) ==
    /\ pc[p] = "ed_marked"
    /\ \E o \in EdOutcomes :
          /\ opOut' = [opOut EXCEPT ![p] = o]
          /\ folderStale' = IF MayHaveChanged(o) THEN [f \in Folders |-> TRUE] ELSE folderStale
    /\ Goto(p, "ed_dispatched")
    /\ UNCHANGED <<opFolder, opKind, afterFolderWrite, syncIdx, resAccount, resFolder,
                   mailSyncReady, durableVars, hierarchyStale, sendInDoubt, draftInDoubt, restarts>>

\* settleEmptyFolderToDeletedItems and the definite-failure path:
\*  - ok (every message moved): the source's rows and marker go together
\*    (RemoveCachedFolderMessages) or the drop fails and both stay. Deleted
\*    Items keeps its marker and its stale flag until a sync lists the messages.
\*  - noop / rejected: nothing moved; each marker clear may fail.
\*  - unknown (and a partial report): both markers stay.
EmptyToDeletedFinish(p) ==
    /\ pc[p] = "ed_dispatched"
    /\ CASE opOut[p] = "ok" ->
              \/ /\ folderMarker' = [folderMarker EXCEPT ![Drafts] = FALSE]
                 /\ folderStale' = [folderStale EXCEPT ![Drafts] = FALSE]
              \/ UNCHANGED <<folderMarker, folderStale>>
         [] opOut[p] \in {"noop", "rejected"} ->
              /\ \E clearSource, clearDestination \in BOOLEAN :
                    folderMarker' = [folderMarker EXCEPT ![Drafts] = @ /\ ~clearSource,
                                                          ![DeletedItems] = @ /\ ~clearDestination]
              /\ UNCHANGED folderStale
         [] OTHER -> UNCHANGED <<folderMarker, folderStale>>
    /\ ReleaseAndIdle(p)
    /\ UNCHANGED <<mailSyncReady, pendingSend, pendingDraft, hierarchyStale, sendInDoubt,
                   draftInDoubt, restarts>>

-----------------------------------------------------------------------------
\* Folder hierarchy writes (folders.go CreateFolder, RenameFolder, MoveFolder,
\* DeleteFolder). DeleteFolder moves the folder to Deleted Items and goes through
\* the same prepareFolderWrite / finishFolderWrite path as the others.
\* The checkFolderWrite pre-check before the reservation changes no state.

HierarchyWriteReserve(p) ==
    /\ pc[p] = "idle"
    /\ ReserveAccount(p)
    /\ Goto(p, "hw_reserved")
    /\ UNCHANGED <<localVars, resFolder, mailSyncReady, durableVars, ghostVars, restarts>>

\* prepareFolderWrite: ensureFolderWriteReady and the preflight under the reservation.
HierarchyWriteCheck(p) ==
    /\ pc[p] = "hw_reserved"
    /\ IF mailSyncReady
       THEN \/ /\ Goto(p, "hw_ready")
               /\ UNCHANGED <<localVars, resAccount, resFolder>>
            \/ ReleaseAndIdle(p)   \* freshHierarchy or preflight refused
       ELSE ReleaseAndIdle(p)
    /\ UNCHANGED <<mailSyncReady, durableVars, ghostVars, restarts>>

HierarchyWriteDispatch(p) ==
    /\ pc[p] = "hw_ready"
    /\ \E o \in Outcomes :
          /\ opOut' = [opOut EXCEPT ![p] = o]
          /\ hierarchyStale' = (hierarchyStale \/ MayHaveChanged(o))
    /\ Goto(p, "hw_dispatched")
    /\ UNCHANGED <<opFolder, opKind, afterFolderWrite, syncIdx, resAccount, resFolder,
                   mailSyncReady, durableVars, folderStale, sendInDoubt, draftInDoubt, restarts>>

\* finishFolderWrite: a definite failure completes the guard; an uncertain one
\* runs guard.finish (MarkMailSyncRequired); a confirmed one calls
\* MarkMailSyncRequired, releases the reservation, then SynchronizeAccount.
HierarchyWriteFinish(p) ==
    /\ pc[p] = "hw_dispatched"
    /\ CASE opOut[p] = "rejected" ->
              /\ ReleaseAndIdle(p)
              /\ UNCHANGED mailSyncReady
         [] opOut[p] = "unknown" ->
              /\ ReleaseAndIdle(p)
              /\ mailSyncReady' = FALSE
         [] OTHER ->
              /\ mailSyncReady' = FALSE
              /\ resAccount' = None
              /\ Goto(p, "hw_sync_pending")
              /\ UNCHANGED <<localVars, resFolder>>
    /\ UNCHANGED <<durableVars, ghostVars, restarts>>

\* finishFolderWrite -> SynchronizeAccount -> ReserveAccount. A refused
\* reservation returns an error, and guard.finish marks mail sync required.
HierarchyWriteSync(p) ==
    /\ pc[p] = "hw_sync_pending"
    /\ IF ~AccountBusy
       THEN /\ resAccount' = p
            /\ Goto(p, "s_reserved")
            /\ afterFolderWrite' = [afterFolderWrite EXCEPT ![p] = TRUE]
            /\ UNCHANGED <<opFolder, opKind, opOut, syncIdx, resFolder, mailSyncReady>>
       ELSE /\ ReleaseAndIdle(p)
            /\ mailSyncReady' = FALSE
    /\ UNCHANGED <<durableVars, ghostVars, restarts>>

-----------------------------------------------------------------------------
\* SynchronizeAccount (sync.go) and the cache's complete delta round
\* (persistence/mail/sync.go updateSyncProgress -> deleteFolderWriteSyncRequirement).

SyncReserve(p) ==
    /\ pc[p] = "idle"
    /\ ReserveAccount(p)
    /\ Goto(p, "s_reserved")
    /\ UNCHANGED <<localVars, resFolder, mailSyncReady, durableVars, ghostVars, restarts>>

\* synchronizeReserved: MarkMailSyncRequired before anything else.
SyncMarkRequired(p) ==
    /\ pc[p] = "s_reserved"
    /\ mailSyncReady' = FALSE
    /\ Goto(p, "s_tree")
    /\ UNCHANGED <<localVars, resAccount, resFolder, durableVars, ghostVars, restarts>>

\* A sync error returns; the deferred Release runs, and when finishFolderWrite
\* called this sync its guard.finish marks mail sync required again.
SyncFail(p) ==
    /\ pc[p] \in {"s_tree", "s_folders"}
    /\ ReleaseAndIdle(p)
    /\ mailSyncReady' = IF afterFolderWrite[p] THEN FALSE ELSE mailSyncReady
    /\ UNCHANGED <<durableVars, ghostVars, restarts>>

\* syncFolderTree commits the provider's folder tree.
SyncFolderTree(p) ==
    /\ pc[p] = "s_tree"
    /\ hierarchyStale' = FALSE
    /\ Goto(p, "s_folders")
    /\ syncIdx' = [syncIdx EXCEPT ![p] = 1]
    /\ UNCHANGED <<opFolder, opKind, opOut, afterFolderWrite, resAccount, resFolder,
                   mailSyncReady, durableVars, folderStale, sendInDoubt, draftInDoubt, restarts>>

\* syncFolder: the final page of a complete delta round commits and clears the
\* folder's write marker in the same transaction.
SyncFolderRound(p) ==
    /\ pc[p] = "s_folders"
    /\ syncIdx[p] <= Len(SyncOrder)
    /\ LET f == SyncOrder[syncIdx[p]] IN
          /\ folderMarker' = [folderMarker EXCEPT ![f] = FALSE]
          /\ folderStale' = [folderStale EXCEPT ![f] = FALSE]
    /\ syncIdx' = [syncIdx EXCEPT ![p] = @ + 1]
    /\ IF syncIdx[p] = Len(SyncOrder) THEN Goto(p, "s_done") ELSE UNCHANGED pc
    /\ UNCHANGED <<opFolder, opKind, opOut, afterFolderWrite, resAccount, resFolder,
                   mailSyncReady, pendingSend, pendingDraft, hierarchyStale, sendInDoubt,
                   draftInDoubt, restarts>>

\* MarkMailSyncReady after every folder, master category, and contact sync
\* succeeded; then the deferred Release (and guard.markComplete).
SyncMarkReady(p) ==
    /\ pc[p] = "s_done"
    /\ mailSyncReady' = TRUE
    /\ ReleaseAndIdle(p)
    /\ UNCHANGED <<durableVars, ghostVars, restarts>>

-----------------------------------------------------------------------------
\* Send-like writes (send.go, drafts.go SendSavedDraft) and mail_pending_send.
\* "single": SendMessage / ReplyToMessage; "saved": SendSavedDraft;
\* "draft": ReplyAllToMessage / ForwardMessage (create, draft_ready, send phases).

SendReserve(p, kind) ==
    /\ pc[p] = "idle"
    /\ ReserveAccount(p)
    /\ Goto(p, "sd_reserved")
    /\ opKind' = [opKind EXCEPT ![p] = kind]
    /\ UNCHANGED <<opFolder, opOut, afterFolderWrite, syncIdx, resFolder, mailSyncReady,
                   durableVars, ghostVars, restarts>>

\* reserveSend -> LoadPendingSend refuses an unresolved marker; SendSavedDraft
\* also runs ensureNoPendingDraftSave.
SendLoadPending(p) ==
    /\ pc[p] = "sd_reserved"
    /\ IF pendingSend /= "none" \/ (opKind[p] = "saved" /\ pendingDraft /= "none")
       THEN ReleaseAndIdle(p)
       ELSE /\ Goto(p, "sd_checked")
            /\ UNCHANGED <<localVars, resAccount, resFolder>>
    /\ UNCHANGED <<mailSyncReady, durableVars, ghostVars, restarts>>

\* stageSendMarker -> StagePendingSend (INSERT OR IGNORE): an existing marker
\* is ErrSendAlreadyPending; a cache failure refuses before dispatch.
SendStage(p) ==
    /\ pc[p] = "sd_checked"
    /\ IF pendingSend = "none"
       THEN \/ /\ pendingSend' = IF opKind[p] = "draft" THEN "create" ELSE "single"
               /\ Goto(p, "sd_staged")
               /\ UNCHANGED <<localVars, resAccount, resFolder>>
            \/ /\ ReleaseAndIdle(p)
               /\ UNCHANGED pendingSend
       ELSE /\ ReleaseAndIdle(p)
            /\ UNCHANGED pendingSend
    /\ UNCHANGED <<mailSyncReady, folderMarker, pendingDraft, ghostVars, restarts>>

\* The single provider request: SendMail, ReplyToMessage, SendSavedDraft, or
\* CreateReplyAllDraft / CreateForwardDraft for the draft kind.
SendDispatch(p) ==
    /\ pc[p] = "sd_staged"
    /\ \E o \in Outcomes :
          /\ opOut' = [opOut EXCEPT ![p] = o]
          /\ sendInDoubt' = (sendInDoubt \/ MayHaveChanged(o))
          \* An uncertain SendSavedDraft may have moved the draft out of Drafts.
          /\ folderStale' = IF opKind[p] = "saved" /\ o = "unknown"
                            THEN [folderStale EXCEPT ![Drafts] = TRUE]
                            ELSE folderStale
    /\ Goto(p, "sd_dispatched")
    /\ UNCHANGED <<opFolder, opKind, afterFolderWrite, syncIdx, resAccount, resFolder,
                   mailSyncReady, durableVars, hierarchyStale, draftInDoubt, restarts>>

ClearOrKeepSendMarker ==
    \/ pendingSend' = "none"
    \/ UNCHANGED pendingSend

\* finishSingleRequest / SendSavedDraft result handling, then Release.
SendFinishSingle(p) ==
    /\ pc[p] = "sd_dispatched"
    /\ opKind[p] \in {"single", "saved"}
    /\ CASE opOut[p] = "ok" ->
              \* finishAcceptedSend: ClearPendingSend, or SendAcceptedNeedsResolution.
              /\ ClearOrKeepSendMarker
              /\ sendInDoubt' = FALSE
              /\ UNCHANGED <<folderMarker, mailSyncReady>>
         [] opOut[p] = "rejected" ->
              \* finishRejectedSend: ClearPendingSend, or RejectedNeedsResolutionError.
              /\ ClearOrKeepSendMarker
              /\ UNCHANGED <<sendInDoubt, folderMarker, mailSyncReady>>
         [] OTHER ->
              /\ UNCHANGED <<pendingSend, sendInDoubt>>
              /\ IF opKind[p] = "saved"
                 \* RequireFolderWriteSync(Drafts), or MarkMailSyncRequired when it fails.
                 THEN \/ /\ folderMarker' = [folderMarker EXCEPT ![Drafts] = TRUE]
                         /\ UNCHANGED mailSyncReady
                      \/ /\ mailSyncReady' = FALSE
                         /\ UNCHANGED folderMarker
                 ELSE UNCHANGED <<folderMarker, mailSyncReady>>
    /\ ReleaseAndIdle(p)
    /\ UNCHANGED <<pendingDraft, folderStale, hierarchyStale, draftInDoubt, restarts>>

\* finishDraftCreation for ReplyAllToMessage / ForwardMessage.
SendFinishCreate(p) ==
    /\ pc[p] = "sd_dispatched"
    /\ opKind[p] = "draft"
    /\ CASE opOut[p] = "ok" ->
              \* sendCreatedDraft: AdvancePendingSend(create -> draft_ready).
              \/ /\ pendingSend' = "ready"
                 /\ sendInDoubt' = FALSE
                 /\ Goto(p, "sd_ready")
                 /\ UNCHANGED <<localVars, resAccount, resFolder>>
              \/ /\ ReleaseAndIdle(p)
                 /\ UNCHANGED <<pendingSend, sendInDoubt>>
         [] opOut[p] = "rejected" ->
              /\ ClearOrKeepSendMarker
              /\ ReleaseAndIdle(p)
              /\ UNCHANGED sendInDoubt
         [] OTHER ->
              /\ ReleaseAndIdle(p)
              /\ UNCHANGED <<pendingSend, sendInDoubt>>
    /\ UNCHANGED <<mailSyncReady, folderMarker, pendingDraft, folderStale, hierarchyStale,
                   draftInDoubt, restarts>>

\* prepareDraft (SetReplyAllDraftRecipients): any failure is SendDraftNotSent
\* with the marker left at draft_ready.
SendPrepareDraft(p) ==
    /\ pc[p] = "sd_ready"
    /\ \/ /\ Goto(p, "sd_prepared")
          /\ UNCHANGED <<localVars, resAccount, resFolder>>
       \/ ReleaseAndIdle(p)
    /\ UNCHANGED <<mailSyncReady, durableVars, ghostVars, restarts>>

\* AdvancePendingSend(draft_ready -> send_may_have_dispatched) before SendDraft.
SendAdvanceToSending(p) ==
    /\ pc[p] = "sd_prepared"
    /\ \/ /\ pendingSend' = "sending"
          /\ Goto(p, "sd_send_staged")
          /\ UNCHANGED <<localVars, resAccount, resFolder>>
       \/ /\ ReleaseAndIdle(p)
          /\ UNCHANGED pendingSend
    /\ UNCHANGED <<mailSyncReady, folderMarker, pendingDraft, ghostVars, restarts>>

SendDraftDispatch(p) ==
    /\ pc[p] = "sd_send_staged"
    /\ \E o \in Outcomes :
          /\ opOut' = [opOut EXCEPT ![p] = o]
          /\ sendInDoubt' = (sendInDoubt \/ MayHaveChanged(o))
    /\ Goto(p, "sd_send_dispatched")
    /\ UNCHANGED <<opFolder, opKind, afterFolderWrite, syncIdx, resAccount, resFolder,
                   mailSyncReady, durableVars, folderStale, hierarchyStale, draftInDoubt, restarts>>

\* finishAcceptedSend, keep on unknown, or finishRejectedDraftSend moving the
\* marker back to draft_ready (which may fail and keep it at send phase).
SendDraftFinish(p) ==
    /\ pc[p] = "sd_send_dispatched"
    /\ CASE opOut[p] = "ok" ->
              /\ ClearOrKeepSendMarker
              /\ sendInDoubt' = FALSE
         [] opOut[p] = "rejected" ->
              /\ \/ pendingSend' = "ready"
                 \/ UNCHANGED pendingSend
              /\ UNCHANGED sendInDoubt
         [] OTHER -> UNCHANGED <<pendingSend, sendInDoubt>>
    /\ ReleaseAndIdle(p)
    /\ UNCHANGED <<mailSyncReady, folderMarker, pendingDraft, folderStale, hierarchyStale,
                   draftInDoubt, restarts>>

\* ResolvePendingSend: the user confirmed the outcome; ReserveAccount, then
\* LoadPendingSend and ClearPendingSend.
ResolveReserve(p) ==
    /\ pc[p] = "idle"
    /\ pendingSend /= "none"
    /\ ReserveAccount(p)
    /\ Goto(p, "rs_reserved")
    /\ UNCHANGED <<localVars, resFolder, mailSyncReady, durableVars, ghostVars, restarts>>

ResolveClear(p) ==
    /\ pc[p] = "rs_reserved"
    /\ \/ /\ pendingSend' = "none"
          /\ sendInDoubt' = FALSE
       \/ UNCHANGED <<pendingSend, sendInDoubt>>   \* absent marker or cache failure
    /\ ReleaseAndIdle(p)
    /\ UNCHANGED <<mailSyncReady, folderMarker, pendingDraft, folderStale, hierarchyStale,
                   draftInDoubt, restarts>>

-----------------------------------------------------------------------------
\* SaveNewDraft, UpdateServerDraft with files, and mail_pending_draft_save
\* (drafts.go, pending_draft.go). The marker has three phases. "create" is a
\* create whose draft is not known (create_uncertain). "step" names a draft with
\* a write that may have reached the server (step_uncertain). "incomplete" names
\* a draft whose save stopped, with every write confirmed or refused after a
\* read (incomplete). Only a complete save, FinishDraftSave, a discard or the
\* user's word releases it. SendSavedDraft refuses any marker.

DraftReserve(p) ==
    /\ pc[p] = "idle"
    /\ ReserveAccount(p)
    /\ Goto(p, "dc_reserved")
    /\ UNCHANGED <<localVars, resFolder, mailSyncReady, durableVars, ghostVars, restarts>>

\* ensureNoPendingDraftSave for a new save, and beginDraftEdit for an update:
\* any marker refuses it, except that an update adopts the incomplete marker of
\* its own draft.
DraftCheckPending(p) ==
    /\ pc[p] = "dc_reserved"
    /\ IF pendingDraft /= "none"
       THEN ReleaseAndIdle(p)
       ELSE /\ Goto(p, "dc_checked")
            /\ UNCHANGED <<localVars, resAccount, resFolder>>
    /\ UNCHANGED <<mailSyncReady, durableVars, ghostVars, restarts>>

\* beginDraftEdit adopts an incomplete marker: AdvancePendingDraftSave moves it to
\* step before the update is dispatched.
DraftAdopt(p) ==
    /\ pc[p] = "dc_reserved"
    /\ pendingDraft = "incomplete"
    /\ \/ /\ pendingDraft' = "step"
          /\ opKind' = [opKind EXCEPT ![p] = "adopt"]
          /\ Goto(p, "dc_staged")
          /\ UNCHANGED <<opFolder, opOut, afterFolderWrite, syncIdx, resAccount, resFolder>>
       \/ /\ ReleaseAndIdle(p)   \* the advance failed: refused before dispatch
          /\ UNCHANGED <<pendingDraft, opKind>>
    /\ UNCHANGED <<mailSyncReady, folderMarker, pendingSend, ghostVars, restarts>>

\* stageDraftSaveMarker -> StagePendingDraftSave (INSERT OR IGNORE). A create has
\* no draft yet. An update that changes files names its draft, so its marker is
\* already a step.
DraftStage(p) ==
    /\ pc[p] = "dc_checked"
    /\ IF pendingDraft = "none"
       THEN \/ /\ pendingDraft' \in {"create", "step"}
               /\ Goto(p, "dc_staged")
               /\ UNCHANGED <<localVars, resAccount, resFolder>>
            \/ /\ ReleaseAndIdle(p)
               /\ UNCHANGED pendingDraft
       ELSE /\ ReleaseAndIdle(p)
            /\ UNCHANGED pendingDraft
    /\ UNCHANGED <<mailSyncReady, folderMarker, pendingSend, ghostVars, restarts>>

\* CreateServerDraft or UpdateServerDraft, with the files as later writes of the
\* same call. Never retried, and no step is repeated.
DraftDispatch(p) ==
    /\ pc[p] = "dc_staged"
    /\ \E o \in DraftOutcomes :
          /\ opOut' = [opOut EXCEPT ![p] = o]
          /\ draftInDoubt' = (draftInDoubt \/ MayHaveChanged(o) \/ o = "stopped")
    /\ Goto(p, "dc_dispatched")
    /\ UNCHANGED <<opFolder, opKind, afterFolderWrite, syncIdx, resAccount, resFolder,
                   mailSyncReady, durableVars, folderStale, hierarchyStale, sendInDoubt, restarts>>

\* A confirmed save reads the draft and clears the marker (clearDraftSaveMarker may
\* fail). A refusal of the first write clears a staged marker, and returns an
\* adopted one to incomplete. An uncertain first write keeps the marker. A save
\* that stopped after a write advances the marker to step or incomplete
\* (draftSaveStopped), and the draft stays in doubt.
DraftFinish(p) ==
    /\ pc[p] = "dc_dispatched"
    /\ CASE opOut[p] = "ok" ->
              /\ \/ pendingDraft' = "none"
                 \/ UNCHANGED pendingDraft
              /\ draftInDoubt' = FALSE
         [] opOut[p] = "rejected" ->
              /\ IF opKind[p] = "adopt"
                    THEN pendingDraft' = "incomplete"
                    ELSE \/ pendingDraft' = "none"
                         \/ UNCHANGED pendingDraft
              /\ UNCHANGED draftInDoubt
         [] opOut[p] = "stopped" ->
              /\ pendingDraft' \in {"step", "incomplete"}
              /\ UNCHANGED draftInDoubt
         [] OTHER -> UNCHANGED <<pendingDraft, draftInDoubt>>
    /\ opKind' = [opKind EXCEPT ![p] = "none"]
    /\ ReleaseAndIdle(p)
    /\ UNCHANGED <<mailSyncReady, folderMarker, pendingSend, folderStale, hierarchyStale,
                   sendInDoubt, restarts>>

\* RecoverPendingDraftSave, FinishDraftSave or DismissPendingDraftSave:
\* ReserveAccount, then matchingDraftSave.
RecoverDraftReserve(p) ==
    /\ pc[p] = "idle"
    /\ pendingDraft /= "none"
    /\ ReserveAccount(p)
    /\ Goto(p, "rd_reserved")
    /\ UNCHANGED <<localVars, resFolder, mailSyncReady, durableVars, ghostVars, restarts>>

\* A conclusive tag lookup with no match, a draft that is gone, FinishDraftSave
\* over a draft equal to the server's, or the user's dismissal clears the marker.
\* A read of a draft that exists moves a create or a step to incomplete and
\* writes nothing. A failed read keeps the marker.
RecoverDraftResolve(p) ==
    /\ pc[p] = "rd_reserved"
    /\ \/ /\ pendingDraft' = "none"
          /\ draftInDoubt' = FALSE
       \/ /\ pendingDraft \in {"create", "step"}
          /\ pendingDraft' = "incomplete"
          /\ UNCHANGED draftInDoubt
       \/ UNCHANGED <<pendingDraft, draftInDoubt>>
    /\ ReleaseAndIdle(p)
    /\ UNCHANGED <<mailSyncReady, folderMarker, pendingSend, folderStale, hierarchyStale,
                   sendInDoubt, restarts>>

-----------------------------------------------------------------------------
\* Process crash and restart: every goroutine, reservation, and the in-memory
\* AccountRecovery are lost; the encrypted cache keeps every durable marker.
\* A request in flight keeps whatever effect it already had on the server.
Restart ==
    /\ restarts < MaxRestarts
    /\ restarts' = restarts + 1
    /\ pc' = [p \in Procs |-> "idle"]
    /\ opFolder' = [p \in Procs |-> None]
    /\ opKind' = [p \in Procs |-> "none"]
    /\ opOut' = [p \in Procs |-> None]
    /\ afterFolderWrite' = [p \in Procs |-> FALSE]
    /\ syncIdx' = [p \in Procs |-> 0]
    /\ resAccount' = None
    /\ resFolder' = [f \in Folders |-> None]
    /\ mailSyncReady' = FALSE     \* NewAccountRecovery in the next process
    /\ UNCHANGED <<durableVars, ghostVars>>

-----------------------------------------------------------------------------

Next ==
    \/ \E p \in Procs :
        \/ \E f \in Folders : FolderWriteReserve(p, f)
        \/ FolderWriteCheckSyncReady(p)
        \/ FolderWriteCheckWritable(p)
        \/ FolderWriteRequireMarker(p)
        \/ FolderWriteDispatch(p)
        \/ FolderWriteFinish(p)
        \/ EmptyToDeletedReserve(p)
        \/ EmptyToDeletedCheck(p)
        \/ EmptyToDeletedMarkSource(p)
        \/ EmptyToDeletedMarkDestination(p)
        \/ EmptyToDeletedDispatch(p)
        \/ EmptyToDeletedFinish(p)
        \/ HierarchyWriteReserve(p)
        \/ HierarchyWriteCheck(p)
        \/ HierarchyWriteDispatch(p)
        \/ HierarchyWriteFinish(p)
        \/ HierarchyWriteSync(p)
        \/ SyncReserve(p)
        \/ SyncMarkRequired(p)
        \/ SyncFail(p)
        \/ SyncFolderTree(p)
        \/ SyncFolderRound(p)
        \/ SyncMarkReady(p)
        \/ \E kind \in {"single", "saved", "draft"} : SendReserve(p, kind)
        \/ SendLoadPending(p)
        \/ SendStage(p)
        \/ SendDispatch(p)
        \/ SendFinishSingle(p)
        \/ SendFinishCreate(p)
        \/ SendPrepareDraft(p)
        \/ SendAdvanceToSending(p)
        \/ SendDraftDispatch(p)
        \/ SendDraftFinish(p)
        \/ ResolveReserve(p)
        \/ ResolveClear(p)
        \/ DraftReserve(p)
        \/ DraftCheckPending(p)
        \/ DraftAdopt(p)
        \/ DraftStage(p)
        \/ DraftDispatch(p)
        \/ DraftFinish(p)
        \/ RecoverDraftReserve(p)
        \/ RecoverDraftResolve(p)
    \/ Restart

Spec == Init /\ [][Next]_vars

-----------------------------------------------------------------------------
\* Safety properties.

AccountPhases == {"hw_reserved", "hw_ready", "hw_dispatched",
                  "s_reserved", "s_tree", "s_folders", "s_done",
                  "sd_reserved", "sd_checked", "sd_staged", "sd_dispatched",
                  "sd_ready", "sd_prepared", "sd_send_staged", "sd_send_dispatched",
                  "rs_reserved", "dc_reserved", "dc_checked", "dc_staged", "dc_dispatched",
                  "rd_reserved"}
EmptyToDeletedPhases == {"ed_reserved", "ed_checked", "ed_src_marked", "ed_marked", "ed_dispatched"}
FolderPhases == {"fw_reserved", "fw_ready", "fw_writable", "fw_marked", "fw_dispatched"}
                \cup EmptyToDeletedPhases

\* An account reservation never overlaps another account reservation or any
\* folder reservation, and two writes never hold the same folder. An EmptyFolder
\* holds both folders for its whole run, so no other folder write overlaps it.
ReservationMutualExclusion ==
    \A p, q \in Procs :
        /\ (p /= q /\ pc[p] \in AccountPhases) => pc[q] \notin AccountPhases \cup FolderPhases
        /\ (p /= q /\ pc[p] \in FolderPhases /\ pc[q] \in FolderPhases) => opFolder[p] /= opFolder[q]
        /\ (p /= q /\ pc[p] \in EmptyToDeletedPhases) => pc[q] \notin FolderPhases
        /\ pc[p] \in EmptyToDeletedPhases => (resFolder[Drafts] = p /\ resFolder[DeletedItems] = p)

\* A folder write is dispatched only while the account synced since the last
\* uncertain write and the folder has no unreconciled earlier write.
NoFolderWriteOnUnreconciledFolder ==
    \A p \in Procs :
        pc[p] = "fw_marked" =>
            /\ ~folderStale[opFolder[p]]
            /\ ~hierarchyStale
            /\ folderMarker[opFolder[p]]

\* EmptyFolder is dispatched only with both folders reconciled and both markers
\* committed.
NoEmptyToDeletedOnUnreconciledFolders ==
    \A p \in Procs :
        pc[p] = "ed_marked" =>
            /\ \A f \in Folders : ~folderStale[f] /\ folderMarker[f]
            /\ ~hierarchyStale

\* A folder whose server state may differ from the cache stays blocked, by its
\* durable marker or by an unready account sync, across crash and restart.
UnreconciledFolderStaysBlocked ==
    \A f \in Folders :
        folderStale[f] => folderMarker[f] \/ ~mailSyncReady \/ resAccount /= None

\* An uncertain folder create, rename, or move keeps mail writes blocked until
\* an account sync commits the folder tree.
UnreconciledHierarchyBlocksWrites ==
    hierarchyStale => ~mailSyncReady \/ resAccount /= None

\* A send-like request is never dispatched while an earlier one may have been
\* delivered unseen (no automatic retry, no double send).
NoAutomaticSendRetry ==
    \A p \in Procs : pc[p] \in {"sd_staged", "sd_send_staged"} => ~sendInDoubt

\* A send whose delivery is uncertain always keeps its durable marker.
UncertainSendKeepsMarker == sendInDoubt => pendingSend /= "none"

\* A draft creation is never dispatched while an earlier creation may exist unseen.
NoDuplicateDraftCreation ==
    \A p \in Procs : pc[p] = "dc_staged" /\ opKind[p] /= "adopt" => ~draftInDoubt

\* A draft write is never dispatched without its durable marker.
DraftWriteHasMarker ==
    \A p \in Procs : pc[p] \in {"dc_staged", "dc_dispatched"} => pendingDraft /= "none"

\* An uncertain or partial draft save always keeps its durable marker.
UncertainDraftKeepsMarker == draftInDoubt => pendingDraft /= "none"

\* A draft whose save may be partial is never sent, because the send refuses any
\* marker. This holds after a restart too: the marker is durable.
PartialDraftIsNeverSent ==
    \A p \in Procs : opKind[p] = "saved" /\ pc[p] \in {"sd_staged", "sd_dispatched"} => ~draftInDoubt

====
