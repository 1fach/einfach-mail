---- MODULE CalendarWriteSafety ----
\* Calendar write safety: view and account reservations, process-local view
\* readiness, durable view markers, the durable event creation marker, and
\* crash/restart for one account's primary calendar. Each action names the Go
\* symbol it models:
\*   - internal/application/calendar/workflow.go  (refreshView, SyncWriteRequiredViews,
\*       reserveWrite, writeReadiness, reserveMarkedWrite, finishFailedWrite,
\*       CreateEvent, RecoverEventCreation, finishCreation, clearRejectedCreation,
\*       DiscardRejectedEventCreation, UpdateEvent/DeleteEvent/UpdateSeriesMaster/DeleteSeriesMaster,
\*       RespondToInvitation: a successful response keeps the markers, which is the
\*       UNCHANGED disjunct of WriteFinish ok)
\*   - internal/persistence/calendar/writes.go    (MarkCalendarWriteSyncRequired,
\*       AccountHasActiveReplacement, AccountHasCalendarWriteSyncRequired,
\*       CalendarWriteSyncRequiredViews, ClearCalendarWriteSyncRequired,
\*       StageEventCreation, MarkEventCreationRejected, DiscardEventCreation,
\*       CommitEventCreation, CommitRecurringEventCreation, CommitEventUpdate, CommitEventDeletion,
\*       CommitSeriesMasterUpdate, CommitSeriesMasterDeletion)
\*   - internal/ui/calendar/actions.go, composer.go (the UI-only guard that offers
\*       DiscardRejectedEventCreation only for a rejected creation; see DiscardReserve)
\*   - internal/persistence/calendar/sync.go      (BeginCalendarFullResync,
\*       CommitCalendarDeltaPage, ReplaceCalendarSnapshot clear write_sync_required
\*       and replacement_active on completion)
\*   - internal/application/shared/reservations.go (ReserveAccount, ReserveCalendarView)
\*   - internal/application/shared/recovery.go     (AccountRecovery.syncedViews)

EXTENDS Naturals, FiniteSets, TLC

CONSTANTS
    Procs,          \* symmetric goroutines sharing one AccountSession, e.g. {p1, p2}
    Views,          \* primary-calendar view ranges, e.g. {v1, v2}
    Creations,      \* event creations the user submits, each with its own creation ID
    MaxRestarts     \* bound on process crash/restart

None == "none"
\* Provider answers to an event write.
WriteOutcomes == {"ok", "rejected", "changed", "unknown"}
\* Provider answers to CreateEvent / RecoverEventCreation.
CreateOutcomes == {"ok", "rejected", "unknown"}

PermutationsProcs == Permutations(Procs)

VARIABLES
    \* Per-goroutine control state.
    pc,             \* [Procs -> phase]
    opView,         \* [Procs -> Views \cup {None}]
    opCreation,     \* [Procs -> Creations \cup {None}]
    opOut,          \* [Procs -> outcome or None]
    opRebuild,      \* [Procs -> BOOLEAN] RebuildView instead of SyncView
    opSwr,          \* [Procs -> BOOLEAN] this sync runs inside SyncWriteRequiredViews
    swrCurrent,     \* [Procs -> Views \cup {None}]
    swrTodo,        \* [Procs -> SUBSET Views] the dirty views still to sync

    \* In-memory ReservationRegistry (reservations.go).
    resAccount,     \* Procs \cup {None}
    resView,        \* [Views -> Procs \cup {None}]

    \* In-memory AccountRecovery.syncedViews (recovery.go).
    syncedInProc,   \* [Views -> BOOLEAN]

    \* Durable calendar_view_sync_state columns (survive restart).
    viewSynced,     \* [Views -> BOOLEAN] synchronizedViewPredicate holds
    writeSyncRequired, \* [Views -> BOOLEAN] write_sync_required
    replacementActive, \* [Views -> BOOLEAN] replacement_active

    \* Durable calendar_pending_event_creation (one row per account).
    pendingCreation, \* Creations \cup {None}
    pendingRejected, \* BOOLEAN resolution = 'rejected'

    \* Ghost state.
    viewStale,      \* [Views -> BOOLEAN] an event write may have changed the view unseen
    serverCreated,  \* [Creations -> 0..2] events the provider holds for each creation
    creationCommitted, \* [Creations -> BOOLEAN] the confirmed event reached the cache
    lastAnswerRejected, \* [Creations -> BOOLEAN] the composer's last answer was a rejection
    submitted,      \* [Creations -> BOOLEAN] the composer built and submitted this creation

    restarts

vars == <<pc, opView, opCreation, opOut, opRebuild, opSwr, swrCurrent, swrTodo,
          resAccount, resView, syncedInProc,
          viewSynced, writeSyncRequired, replacementActive, pendingCreation, pendingRejected,
          viewStale, serverCreated, creationCommitted, lastAnswerRejected, submitted, restarts>>

localVars == <<opView, opCreation, opOut, opRebuild, opSwr, swrCurrent, swrTodo>>
viewDurable == <<viewSynced, writeSyncRequired, replacementActive>>
creationDurable == <<pendingCreation, pendingRejected>>
creationGhosts == <<serverCreated, creationCommitted, lastAnswerRejected, submitted>>

Phases == {
    "idle",
    \* refreshView / syncSecondary sub-steps for one view
    "s_reserved", "s_paging", "s_committed",
    \* SyncWriteRequiredViews between view syncs
    "swr_list", "swr_next",
    \* UpdateEvent / DeleteEvent / UpdateSeriesMaster / DeleteSeriesMaster
    "w_reserved", "w_ready", "w_marked", "w_dispatched",
    \* CreateEvent and RecoverEventCreation
    "c_reserved", "c_ready", "c_staged", "c_dispatched", "c_rejecting",
    \* DiscardRejectedEventCreation
    "d_reserved", "d_marked"
}

TypeOK ==
    /\ pc \in [Procs -> Phases]
    /\ opView \in [Procs -> Views \cup {None}]
    /\ opCreation \in [Procs -> Creations \cup {None}]
    /\ opOut \in [Procs -> WriteOutcomes \cup CreateOutcomes \cup {"new", "existing", None}]
    /\ opRebuild \in [Procs -> BOOLEAN]
    /\ opSwr \in [Procs -> BOOLEAN]
    /\ swrCurrent \in [Procs -> Views \cup {None}]
    /\ swrTodo \in [Procs -> SUBSET Views]
    /\ resAccount \in Procs \cup {None}
    /\ resView \in [Views -> Procs \cup {None}]
    /\ syncedInProc \in [Views -> BOOLEAN]
    /\ viewSynced \in [Views -> BOOLEAN]
    /\ writeSyncRequired \in [Views -> BOOLEAN]
    /\ replacementActive \in [Views -> BOOLEAN]
    /\ pendingCreation \in Creations \cup {None}
    /\ pendingRejected \in BOOLEAN
    /\ viewStale \in [Views -> BOOLEAN]
    /\ serverCreated \in [Creations -> 0..2]
    /\ creationCommitted \in [Creations -> BOOLEAN]
    /\ lastAnswerRejected \in [Creations -> BOOLEAN]
    /\ submitted \in [Creations -> BOOLEAN]
    /\ restarts \in 0..MaxRestarts

Init ==
    /\ pc = [p \in Procs |-> "idle"]
    /\ opView = [p \in Procs |-> None]
    /\ opCreation = [p \in Procs |-> None]
    /\ opOut = [p \in Procs |-> None]
    /\ opRebuild = [p \in Procs |-> FALSE]
    /\ opSwr = [p \in Procs |-> FALSE]
    /\ swrCurrent = [p \in Procs |-> None]
    /\ swrTodo = [p \in Procs |-> {}]
    /\ resAccount = None
    /\ resView = [v \in Views |-> None]
    /\ syncedInProc = [v \in Views |-> FALSE]
    /\ viewSynced = [v \in Views |-> FALSE]
    /\ writeSyncRequired = [v \in Views |-> FALSE]
    /\ replacementActive = [v \in Views |-> FALSE]
    /\ pendingCreation = None
    /\ pendingRejected = FALSE
    /\ viewStale = [v \in Views |-> FALSE]
    /\ serverCreated = [c \in Creations |-> 0]
    /\ creationCommitted = [c \in Creations |-> FALSE]
    /\ lastAnswerRejected = [c \in Creations |-> FALSE]
    /\ submitted = [c \in Creations |-> FALSE]
    /\ restarts = 0

-----------------------------------------------------------------------------
\* ReservationRegistry.

AccountBusy == resAccount /= None \/ \E v \in Views : resView[v] /= None

ReserveAccount(p) ==
    /\ ~AccountBusy
    /\ resAccount' = p

ReserveCalendarView(p, v) ==
    /\ resAccount = None
    /\ resView[v] = None
    /\ resView' = [resView EXCEPT ![v] = p]

Release(p) ==
    /\ resAccount' = IF resAccount = p THEN None ELSE resAccount
    /\ resView' = [v \in Views |-> IF resView[v] = p THEN None ELSE resView[v]]

ResetLocals(p) ==
    /\ opView' = [opView EXCEPT ![p] = None]
    /\ opCreation' = [opCreation EXCEPT ![p] = None]
    /\ opOut' = [opOut EXCEPT ![p] = None]
    /\ opRebuild' = [opRebuild EXCEPT ![p] = FALSE]
    /\ opSwr' = [opSwr EXCEPT ![p] = FALSE]
    /\ swrCurrent' = [swrCurrent EXCEPT ![p] = None]
    /\ swrTodo' = [swrTodo EXCEPT ![p] = {}]

ReleaseAndIdle(p) ==
    /\ Release(p)
    /\ pc' = [pc EXCEPT ![p] = "idle"]
    /\ ResetLocals(p)

Goto(p, phase) == pc' = [pc EXCEPT ![p] = phase]

-----------------------------------------------------------------------------
\* View sync: refreshView (SyncView / RebuildView) and SyncWriteRequiredViews.

\* refreshView -> ReserveCalendarView. A refused reservation inside
\* SyncWriteRequiredViews stops it with the remaining views still marked.
StartViewSync(p, v, rebuild, swr) ==
    /\ ReserveCalendarView(p, v)
    /\ Goto(p, "s_reserved")
    /\ opView' = [opView EXCEPT ![p] = v]
    /\ opRebuild' = [opRebuild EXCEPT ![p] = rebuild]
    /\ opSwr' = [opSwr EXCEPT ![p] = swr]

SyncViewReserve(p, v, rebuild) ==
    /\ pc[p] = "idle"
    /\ StartViewSync(p, v, rebuild, FALSE)
    /\ UNCHANGED <<opCreation, opOut, swrCurrent, swrTodo, resAccount, syncedInProc,
                   viewDurable, creationDurable, viewStale, creationGhosts, restarts>>

\* SyncWriteRequiredViews(current) starts with SyncView(current).
SyncWriteRequiredReserve(p, v) ==
    /\ pc[p] = "idle"
    /\ StartViewSync(p, v, FALSE, TRUE)
    /\ swrCurrent' = [swrCurrent EXCEPT ![p] = v]
    /\ UNCHANGED <<opCreation, opOut, swrTodo, resAccount, syncedInProc,
                   viewDurable, creationDurable, viewStale, creationGhosts, restarts>>

\* syncReservedView: RebuildView first runs BeginCalendarFullResync, which sets
\* replacement_active; any cache or strategy failure returns an error.
SyncBegin(p) ==
    /\ pc[p] = "s_reserved"
    /\ \/ /\ replacementActive' = IF opRebuild[p]
                                  THEN [replacementActive EXCEPT ![opView[p]] = TRUE]
                                  ELSE replacementActive
          /\ Goto(p, "s_paging")
          /\ UNCHANGED <<localVars, resAccount, resView>>
       \/ /\ ReleaseAndIdle(p)
          /\ UNCHANGED replacementActive
    /\ UNCHANGED <<syncedInProc, viewSynced, writeSyncRequired, creationDurable,
                   viewStale, creationGhosts, restarts>>

\* syncDelta: a provider reset of a resumed request starts a replacement scan
\* (BeginCalendarFullResync with the reset link).
SyncProviderReset(p) ==
    /\ pc[p] = "s_paging"
    /\ viewSynced[opView[p]]
    /\ ~replacementActive[opView[p]]
    /\ replacementActive' = [replacementActive EXCEPT ![opView[p]] = TRUE]
    /\ UNCHANGED <<pc, localVars, resAccount, resView, syncedInProc, viewSynced,
                   writeSyncRequired, creationDurable, viewStale, creationGhosts, restarts>>

\* Any page, request, or commit failure returns an error, and
\* SyncWriteRequiredViews stops at the first failing view. Earlier committed
\* pages never clear the markers.
SyncFail(p) ==
    /\ pc[p] = "s_paging"
    /\ ReleaseAndIdle(p)
    /\ UNCHANGED <<syncedInProc, viewDurable, creationDurable, viewStale, creationGhosts, restarts>>

\* The final page (CommitCalendarDeltaPage) or ReplaceCalendarSnapshot: the view
\* is synchronized, and write_sync_required and replacement_active clear in the
\* same transaction.
SyncComplete(p) ==
    /\ pc[p] = "s_paging"
    /\ LET v == opView[p] IN
          /\ viewSynced' = [viewSynced EXCEPT ![v] = TRUE]
          /\ writeSyncRequired' = [writeSyncRequired EXCEPT ![v] = FALSE]
          /\ replacementActive' = [replacementActive EXCEPT ![v] = FALSE]
          /\ viewStale' = [viewStale EXCEPT ![v] = FALSE]
    /\ Goto(p, "s_committed")
    /\ UNCHANGED <<localVars, resAccount, resView, syncedInProc, creationDurable,
                   creationGhosts, restarts>>

\* refreshView: MarkCalendarViewSynchronized, then the deferred Release.
\* Inside SyncWriteRequiredViews the next step lists or syncs the dirty views.
SyncMarkSynchronized(p) ==
    /\ pc[p] = "s_committed"
    /\ syncedInProc' = [syncedInProc EXCEPT ![opView[p]] = TRUE]
    /\ Release(p)
    /\ IF opSwr[p]
       THEN /\ Goto(p, IF opView[p] = swrCurrent[p] THEN "swr_list" ELSE "swr_next")
            /\ opView' = [opView EXCEPT ![p] = None]
            /\ UNCHANGED <<opCreation, opOut, opRebuild, opSwr, swrCurrent, swrTodo>>
       ELSE /\ Goto(p, "idle")
            /\ ResetLocals(p)
    /\ UNCHANGED <<viewDurable, creationDurable, viewStale, creationGhosts, restarts>>

\* CalendarWriteSyncRequiredViews after SyncView(current) succeeded; the
\* current view is skipped. A cache failure returns an error.
SwrListDirty(p) ==
    /\ pc[p] = "swr_list"
    /\ \/ /\ swrTodo' = [swrTodo EXCEPT ![p] =
                {v \in Views : writeSyncRequired[v]} \ {swrCurrent[p]}]
          /\ Goto(p, "swr_next")
          /\ UNCHANGED <<opView, opCreation, opOut, opRebuild, opSwr, swrCurrent, resAccount, resView>>
       \/ ReleaseAndIdle(p)
    /\ UNCHANGED <<syncedInProc, viewDurable, creationDurable, viewStale, creationGhosts, restarts>>

\* SyncView for the next dirty view; a refused reservation stops the loop.
SwrNext(p) ==
    /\ pc[p] = "swr_next"
    /\ IF swrTodo[p] = {}
       THEN /\ ReleaseAndIdle(p)
            /\ UNCHANGED <<syncedInProc, viewDurable, creationDurable, viewStale, creationGhosts, restarts>>
       ELSE \E v \in swrTodo[p] :
              /\ swrTodo' = [swrTodo EXCEPT ![p] = @ \ {v}]
              /\ IF resAccount = None /\ resView[v] = None
                 THEN /\ StartViewSync(p, v, FALSE, TRUE)
                      /\ UNCHANGED <<opCreation, opOut, swrCurrent, resAccount>>
                 ELSE /\ Goto(p, "idle")
                      /\ ResetLocals(p)
                      /\ UNCHANGED <<resAccount, resView>>
              /\ UNCHANGED <<syncedInProc, viewDurable, creationDurable, viewStale,
                             creationGhosts, restarts>>

-----------------------------------------------------------------------------
\* Event writes: reserveWrite / reserveMarkedWrite and finishFailedWrite.

\* writeReadiness: no replacement scan and no write marker on any view of the
\* account, and the view synced in this process.
WriteReady(v) ==
    /\ \A u \in Views : ~replacementActive[u] /\ ~writeSyncRequired[u]
    /\ syncedInProc[v]

\* reserveWrite: ReserveAccount (the capability check changes no state).
WriteReserve(p, v) ==
    /\ pc[p] = "idle"
    /\ ReserveAccount(p)
    /\ Goto(p, "w_reserved")
    /\ opView' = [opView EXCEPT ![p] = v]
    /\ UNCHANGED <<opCreation, opOut, opRebuild, opSwr, swrCurrent, swrTodo, resView,
                   syncedInProc, viewDurable, creationDurable, viewStale, creationGhosts, restarts>>

WriteCheckReady(p) ==
    /\ pc[p] = "w_reserved"
    /\ IF WriteReady(opView[p])
       THEN /\ Goto(p, "w_ready")
            /\ UNCHANGED <<localVars, resAccount, resView>>
       ELSE ReleaseAndIdle(p)
    /\ UNCHANGED <<syncedInProc, viewDurable, creationDurable, viewStale, creationGhosts, restarts>>

\* MarkCalendarWriteSyncRequired: the source view must be synchronized, then
\* every synchronized view of the account is marked in one transaction.
WriteMark(p) ==
    /\ pc[p] = "w_ready"
    /\ IF viewSynced[opView[p]]
       THEN \/ /\ writeSyncRequired' = [u \in Views |-> writeSyncRequired[u] \/ viewSynced[u]]
               /\ Goto(p, "w_marked")
               /\ UNCHANGED <<localVars, resAccount, resView>>
            \/ /\ ReleaseAndIdle(p)
               /\ UNCHANGED writeSyncRequired
       ELSE /\ ReleaseAndIdle(p)
            /\ UNCHANGED writeSyncRequired
    /\ UNCHANGED <<syncedInProc, viewSynced, replacementActive, creationDurable, viewStale,
                   creationGhosts, restarts>>

\* The single UpdateEvent / DeleteEvent request; the event may sit in any
\* synchronized view's range.
WriteDispatch(p) ==
    /\ pc[p] = "w_marked"
    /\ \E o \in WriteOutcomes :
          /\ opOut' = [opOut EXCEPT ![p] = o]
          /\ viewStale' = [u \in Views |->
                viewStale[u] \/ (viewSynced[u] /\ o \in {"ok", "unknown"})]
    /\ Goto(p, "w_dispatched")
    /\ UNCHANGED <<opView, opCreation, opRebuild, opSwr, swrCurrent, swrTodo, resAccount, resView,
                   syncedInProc, viewDurable, creationDurable, creationGhosts, restarts>>

\* ok: CommitEventUpdate / CommitEventDeletion rewrite every cached copy and
\* clear the markers atomically, or fail and keep them. rejected:
\* finishFailedWrite clears the markers (ClearCalendarWriteSyncRequired may
\* fail). changed (ErrEventChanged) and unknown keep them. Then Release.
WriteFinish(p) ==
    /\ pc[p] = "w_dispatched"
    /\ CASE opOut[p] = "ok" ->
              \/ /\ writeSyncRequired' = [u \in Views |-> FALSE]
                 /\ viewStale' = [u \in Views |-> FALSE]
              \/ UNCHANGED <<writeSyncRequired, viewStale>>
         [] opOut[p] = "rejected" ->
              /\ \/ writeSyncRequired' = [u \in Views |-> FALSE]
                 \/ UNCHANGED writeSyncRequired
              /\ UNCHANGED viewStale
         [] OTHER -> UNCHANGED <<writeSyncRequired, viewStale>>
    /\ ReleaseAndIdle(p)
    /\ UNCHANGED <<syncedInProc, viewSynced, replacementActive, creationDurable, creationGhosts, restarts>>

-----------------------------------------------------------------------------
\* Event creation: CreateEvent, RecoverEventCreation, finishCreation.

\* CreateEvent(creation) or RecoverEventCreation(creation) -> reserveWrite.
\* The composer submits a creation it built (submitted) or the pending one it
\* shows after a restart; a resolved creation is never submitted again because
\* submitCreation builds a new EventCreation with a new ID each time.
CreateReserve(p, c, recover) ==
    /\ pc[p] = "idle"
    /\ IF recover THEN pendingCreation = c /\ ~pendingRejected
                  ELSE ~creationCommitted[c] /\ (pendingCreation = c \/ ~submitted[c])
    /\ \E v \in Views :
          /\ ReserveAccount(p)
          /\ Goto(p, "c_reserved")
          /\ opView' = [opView EXCEPT ![p] = v]
          /\ opCreation' = [opCreation EXCEPT ![p] = c]
          /\ opOut' = [opOut EXCEPT ![p] = IF recover THEN "existing" ELSE None]
    /\ submitted' = [submitted EXCEPT ![c] = TRUE]
    /\ UNCHANGED <<opRebuild, opSwr, swrCurrent, swrTodo, resView, syncedInProc,
                   viewDurable, creationDurable, viewStale, serverCreated, creationCommitted,
                   lastAnswerRejected, restarts>>

CreateCheckReady(p) ==
    /\ pc[p] = "c_reserved"
    /\ IF WriteReady(opView[p])
       THEN /\ Goto(p, "c_ready")
            /\ UNCHANGED <<localVars, resAccount, resView>>
       ELSE ReleaseAndIdle(p)
    /\ UNCHANGED <<syncedInProc, viewDurable, creationDurable, viewStale, creationGhosts, restarts>>

\* StageEventCreation stores a new marker or identifies the matching unresolved
\* one; any other marker is ErrCreationAlreadyPending. RecoverEventCreation
\* instead loads the pending creation and refuses a rejected or different one.
CreateStage(p) ==
    /\ pc[p] = "c_ready"
    /\ LET c == opCreation[p] IN
       IF opOut[p] = "existing"
       THEN IF pendingCreation = c /\ ~pendingRejected
            THEN /\ Goto(p, "c_staged")
                 /\ UNCHANGED <<localVars, resAccount, resView, creationDurable>>
            ELSE /\ ReleaseAndIdle(p)
                 /\ UNCHANGED creationDurable
       ELSE CASE pendingCreation = None ->
                   \/ /\ pendingCreation' = c
                      /\ pendingRejected' = FALSE
                      /\ opOut' = [opOut EXCEPT ![p] = "new"]
                      /\ Goto(p, "c_staged")
                      /\ UNCHANGED <<opView, opCreation, opRebuild, opSwr, swrCurrent, swrTodo,
                                     resAccount, resView>>
                   \/ /\ ReleaseAndIdle(p)
                      /\ UNCHANGED creationDurable
              [] pendingCreation = c /\ ~pendingRejected ->
                   /\ opOut' = [opOut EXCEPT ![p] = "existing"]
                   /\ Goto(p, "c_staged")
                   /\ UNCHANGED <<opView, opCreation, opRebuild, opSwr, swrCurrent, swrTodo,
                                  resAccount, resView, creationDurable>>
              [] OTHER ->
                   /\ ReleaseAndIdle(p)
                   /\ UNCHANGED creationDurable
    /\ UNCHANGED <<syncedInProc, viewDurable, viewStale, creationGhosts, restarts>>

\* provider.CreateEvent for a newly staged creation, or the provider's
\* RecoverEventCreation (same creation ID and transaction ID) for an existing
\* one, which never adds a second event. ErrEventCreationRejected means the
\* provider proved it created nothing.
CreateDispatch(p) ==
    /\ pc[p] = "c_staged"
    /\ LET c == opCreation[p] IN
       \E o \in CreateOutcomes :
          /\ o = "rejected" => serverCreated[c] = 0
          /\ opOut' = [opOut EXCEPT ![p] = o]
          /\ serverCreated' =
                IF opOut[p] = "new"
                THEN IF o = "ok" THEN [serverCreated EXCEPT ![c] = @ + 1]
                     ELSE IF o = "unknown"
                          THEN [serverCreated EXCEPT ![c] = @ + 1] \* may have created it
                          ELSE serverCreated
                ELSE IF o = "ok" /\ serverCreated[c] = 0
                     THEN [serverCreated EXCEPT ![c] = 1]
                     ELSE serverCreated
          /\ lastAnswerRejected' = [lastAnswerRejected EXCEPT ![c] = (o = "rejected")]
    /\ Goto(p, "c_dispatched")
    /\ UNCHANGED <<opView, opCreation, opRebuild, opSwr, swrCurrent, swrTodo, resAccount, resView,
                   syncedInProc, viewDurable, creationDurable, viewStale, creationCommitted,
                   submitted, restarts>>

\* An uncertain CreateEvent that in fact created nothing.
CreateDispatchNotCreated(p) ==
    /\ pc[p] = "c_staged"
    /\ opOut[p] = "new"
    /\ opOut' = [opOut EXCEPT ![p] = "unknown"]
    /\ lastAnswerRejected' = [lastAnswerRejected EXCEPT ![opCreation[p]] = FALSE]
    /\ Goto(p, "c_dispatched")
    /\ UNCHANGED <<opView, opCreation, opRebuild, opSwr, swrCurrent, swrTodo, resAccount, resView,
                   syncedInProc, viewDurable, creationDurable, viewStale, serverCreated,
                   creationCommitted, submitted, restarts>>

\* finishCreation / finishRecurringCreation. ok: CommitEventCreation deletes
\* the marker (CommitRecurringEventCreation also marks every synchronized view),
\* or fails (CreationConfirmedButNotCached) and keeps it. rejected:
\* clearRejectedCreation. Other errors keep the marker unresolved.
CreateFinish(p) ==
    /\ pc[p] = "c_dispatched"
    /\ LET c == opCreation[p] IN
       CASE opOut[p] = "ok" ->
              \/ /\ pendingCreation' = None
                 /\ pendingRejected' = FALSE
                 /\ creationCommitted' = [creationCommitted EXCEPT ![c] = TRUE]
                 /\ \/ UNCHANGED writeSyncRequired
                    \/ writeSyncRequired' = [u \in Views |-> writeSyncRequired[u] \/ viewSynced[u]]
                 /\ ReleaseAndIdle(p)
              \/ /\ ReleaseAndIdle(p)
                 /\ UNCHANGED <<creationDurable, creationCommitted, writeSyncRequired>>
         [] opOut[p] = "rejected" ->
              /\ Goto(p, "c_rejecting")
              /\ UNCHANGED <<localVars, resAccount, resView, creationDurable, creationCommitted,
                             writeSyncRequired>>
         [] OTHER ->
              /\ ReleaseAndIdle(p)
              /\ UNCHANGED <<creationDurable, creationCommitted, writeSyncRequired>>
    /\ UNCHANGED <<syncedInProc, viewSynced, replacementActive, viewStale, serverCreated,
                   lastAnswerRejected, submitted, restarts>>

\* clearRejectedCreation: MarkEventCreationRejected then DiscardEventCreation;
\* either may fail (CreationRejectedButPending).
CreateClearRejected(p) ==
    /\ pc[p] = "c_rejecting"
    /\ \/ /\ pendingCreation' = None
          /\ pendingRejected' = FALSE
       \/ /\ pendingRejected' = TRUE
          /\ UNCHANGED pendingCreation
       \/ UNCHANGED creationDurable
    /\ ReleaseAndIdle(p)
    /\ UNCHANGED <<syncedInProc, viewDurable, viewStale, creationGhosts, restarts>>

\* DiscardRejectedEventCreation: the composer offers it only for a rejected
\* marker or right after a rejection whose cleanup failed. ReserveCalendarView.
DiscardReserve(p, v) ==
    /\ pc[p] = "idle"
    /\ pendingCreation /= None
    /\ pendingRejected \/ lastAnswerRejected[pendingCreation]
    /\ ReserveCalendarView(p, v)
    /\ Goto(p, "d_reserved")
    /\ opView' = [opView EXCEPT ![p] = v]
    /\ opCreation' = [opCreation EXCEPT ![p] = pendingCreation]
    /\ UNCHANGED <<opOut, opRebuild, opSwr, swrCurrent, swrTodo, resAccount, syncedInProc,
                   viewDurable, creationDurable, viewStale, creationGhosts, restarts>>

\* MarkEventCreationRejected for the matching creation.
DiscardMarkRejected(p) ==
    /\ pc[p] = "d_reserved"
    /\ IF pendingCreation = opCreation[p]
       THEN \/ /\ pendingRejected' = TRUE
               /\ Goto(p, "d_marked")
               /\ UNCHANGED <<localVars, resAccount, resView, pendingCreation>>
            \/ /\ ReleaseAndIdle(p)
               /\ UNCHANGED creationDurable
       ELSE /\ ReleaseAndIdle(p)
            /\ UNCHANGED creationDurable
    /\ UNCHANGED <<syncedInProc, viewDurable, viewStale, creationGhosts, restarts>>

\* DiscardEventCreation removes the rejected marker.
DiscardRemove(p) ==
    /\ pc[p] = "d_marked"
    /\ \/ /\ pendingCreation' = None
          /\ pendingRejected' = FALSE
       \/ UNCHANGED creationDurable
    /\ ReleaseAndIdle(p)
    /\ UNCHANGED <<syncedInProc, viewDurable, viewStale, creationGhosts, restarts>>

-----------------------------------------------------------------------------
\* Process crash and restart: goroutines, reservations, the in-memory
\* AccountRecovery, and the composer's last answer are lost; durable view
\* markers and the creation marker stay.
Restart ==
    /\ restarts < MaxRestarts
    /\ restarts' = restarts + 1
    /\ pc' = [p \in Procs |-> "idle"]
    /\ opView' = [p \in Procs |-> None]
    /\ opCreation' = [p \in Procs |-> None]
    /\ opOut' = [p \in Procs |-> None]
    /\ opRebuild' = [p \in Procs |-> FALSE]
    /\ opSwr' = [p \in Procs |-> FALSE]
    /\ swrCurrent' = [p \in Procs |-> None]
    /\ swrTodo' = [p \in Procs |-> {}]
    /\ resAccount' = None
    /\ resView' = [v \in Views |-> None]
    /\ syncedInProc' = [v \in Views |-> FALSE]
    /\ lastAnswerRejected' = [c \in Creations |-> FALSE]
    /\ UNCHANGED <<viewDurable, creationDurable, viewStale, serverCreated, creationCommitted,
                   submitted>>

-----------------------------------------------------------------------------

Next ==
    \/ \E p \in Procs :
        \/ \E v \in Views, rebuild \in BOOLEAN : SyncViewReserve(p, v, rebuild)
        \/ \E v \in Views : SyncWriteRequiredReserve(p, v)
        \/ SyncBegin(p)
        \/ SyncProviderReset(p)
        \/ SyncFail(p)
        \/ SyncComplete(p)
        \/ SyncMarkSynchronized(p)
        \/ SwrListDirty(p)
        \/ SwrNext(p)
        \/ \E v \in Views : WriteReserve(p, v)
        \/ WriteCheckReady(p)
        \/ WriteMark(p)
        \/ WriteDispatch(p)
        \/ WriteFinish(p)
        \/ \E c \in Creations, recover \in BOOLEAN : CreateReserve(p, c, recover)
        \/ CreateCheckReady(p)
        \/ CreateStage(p)
        \/ CreateDispatch(p)
        \/ CreateDispatchNotCreated(p)
        \/ CreateFinish(p)
        \/ CreateClearRejected(p)
        \/ \E v \in Views : DiscardReserve(p, v)
        \/ DiscardMarkRejected(p)
        \/ DiscardRemove(p)
    \/ Restart

Spec == Init /\ [][Next]_vars

-----------------------------------------------------------------------------
\* Safety properties.

AccountPhases == {"w_reserved", "w_ready", "w_marked", "w_dispatched",
                  "c_reserved", "c_ready", "c_staged", "c_dispatched", "c_rejecting"}
ViewPhases == {"s_reserved", "s_paging", "s_committed", "d_reserved", "d_marked"}

\* No two operations hold the same view, and an account reservation (every
\* event write) never overlaps any other reservation.
ReservationMutualExclusion ==
    \A p, q \in Procs :
        p /= q =>
            /\ pc[p] \in AccountPhases => pc[q] \notin AccountPhases \cup ViewPhases
            /\ (pc[p] \in ViewPhases /\ pc[q] \in ViewPhases) => opView[p] /= opView[q]

\* An event write or creation is admitted only when its view synced in this
\* process and no view has write_sync_required or replacement_active.
NoWriteOnUnreadyView ==
    \A p \in Procs :
        pc[p] \in {"w_ready", "c_ready"} =>
            /\ syncedInProc[opView[p]]
            /\ \A u \in Views : ~writeSyncRequired[u] /\ ~replacementActive[u]

\* No event write is dispatched while any view may hold an unseen change from an
\* earlier write.
NoWriteOnStaleView ==
    \A p \in Procs : pc[p] \in {"w_marked", "c_staged"} => \A u \in Views : ~viewStale[u]

\* A view an uncertain write may have changed keeps write_sync_required until a
\* sync of that view completes, across crash and restart.
StaleViewStaysMarked ==
    \A v \in Views : viewStale[v] => writeSyncRequired[v] \/ resAccount /= None

\* The provider never holds two events for one creation.
NoDuplicateCreation == \A c \in Creations : serverCreated[c] <= 1

\* An event the provider may hold for a creation keeps the creation marker
\* until the confirmed event is committed to the cache.
CreatedEventKeepsMarker ==
    \A c \in Creations :
        (serverCreated[c] >= 1 /\ ~creationCommitted[c]) =>
            \/ pendingCreation = c
            \/ \E p \in Procs : opCreation[p] = c /\ pc[p] \in AccountPhases

====
