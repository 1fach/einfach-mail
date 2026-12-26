---
name: formal-verify-write-safety
description: Model-check mail and calendar write safety (reservations, sync readiness, durable recovery markers, no automatic retry, crash/restart) and the account lifecycle (single active account, sign-in cancellation, challenge-first Autodiscover origin approval) with the pinned everystate TLA+ checker. Use whenever changing internal/application/{mail,calendar,account,shared}, internal/persistence/{mail,calendar} recovery markers, or internal/providers/ews/autodiscover.
---

# Formal Verify: Write Safety and Account Lifecycle

Three TLA+ models check every interleaving, within stated bounds, of the workflows where a bug sends mail twice, writes over unseen server state, or sends credentials to the wrong host. The pinned `everystate` model checker also runs the existing cache-lifecycle model (`formal-verify-cache-lifecycle`), so one command checks all four.

## When to use this skill

Run `--check-sync` first. If it prints `SYNC STALE`, the change touches covered code. Read the diff against the coverage table below before you trust a passing run.

```sh
scripts/check-everystate.sh --check-sync
```

## Coverage record and sync commit

- **Sync commit:** `6fc9880`. The models were last confirmed to describe the covered Go code at this commit. `SYNC_COMMIT` in [scripts/check-everystate.sh](../../../scripts/check-everystate.sh) holds the same value.
- **Model checker:** `everystate` `v0.4.13`. The runner caches only the release tarball and verifies its pinned SHA-256 before every run. It extracts the binary from that verified tarball into a per-run scratch directory.

### MailWriteSafety ([formal/MailWriteSafety.tla](../../../formal/MailWriteSafety.tla))

| Go file | Covered symbols | TLA+ actions / variables |
| --- | --- | --- |
| `internal/application/shared/reservations.go` | `ReserveAccount`, `ReserveFolders`, `accountBusyLocked`, `Reservation.Release` | `ReserveAccount`, `ReserveFolder`, `ReleaseAndIdle`, `resAccount`, `resFolder` |
| `internal/application/shared/recovery.go` | `AccountRecovery.mailSyncReady`, `MarkMailSyncRequired`, `MarkMailSyncReady`, `NewAccountRecovery` | `mailSyncReady`, `Init`, `Restart` |
| `internal/application/mail/actions.go` | `reserveFolderForWrite`, `ensureFoldersWritable`, `stageMessageWrite`, `prepareMessageWrite`, `clearFolderMarkerAfter` | `FolderWriteReserve`, `FolderWriteCheckSyncReady`, `FolderWriteCheckWritable`, `FolderWriteRequireMarker`, `FolderWriteFinish` |
| `internal/application/mail/workflow.go` | `ensureAccountSyncReady`, `reconciliation` (`beginReconciliation`, `markComplete`, `finish`) | `FolderWriteCheckSyncReady`, `HierarchyWriteFinish`, `HierarchyWriteSync`, `SyncFail` |
| `internal/application/mail/permanent_delete.go` | `PermanentlyDeleteMessage` | `FolderWrite*` (generic folder write) |
| `internal/application/mail/categories.go` | `SetMessageCategories` (message category write) | `FolderWrite*` (generic folder write) |
| `internal/application/mail/classification.go` | `SetMessageInferenceClassification`, `ReclassifySender` | `FolderWrite*` (generic folder write) |
| `internal/application/mail/empty_folder.go` | `EmptyDeletedItems`, `settleEmptyFolder`, `EmptyFolder`, `stageEmptyFolder`, `settleEmptyFolderToDeletedItems` | `FolderWrite*` (`DeletedItems`), `FolderWriteFinish` keeps the marker for a partial report; `EmptyToDeleted*` (dual-folder empty into Deleted Items) |
| `internal/application/mail/drafts.go` | `UpdateServerDraft`, `DiscardServerDraft`, `prepareDraftWrite`, `SaveNewDraft`, `RecoverPendingDraftSave`, `FinishDraftSave`, `DismissPendingDraftSave`, `SendSavedDraft`, `ensureNoPendingDraftSave`, `stageDraftSaveMarker`, `beginDraftEdit`, `endDraftEdit`, `draftSaveStopped` | `FolderWrite*` (`Drafts`), `Draft*` (`DraftAdopt` for an incomplete marker), `RecoverDraft*`, `SendReserve(p, "saved")`, `SendFinishSingle` |
| `internal/application/mail/send.go` | `SendMessage`, `ReplyToMessage`, `ReplyAllToMessage`, `ForwardMessage`, `ResolvePendingSend`, `reserveSend`, `stageSendMarker`, `finishSingleRequest`, `finishDraftCreation`, `sendCreatedDraft`, `finishRejectedDraftSend`, `finishRejectedSend`, `finishAcceptedSend` | `SendReserve`, `SendLoadPending`, `SendStage`, `SendDispatch`, `SendFinishSingle`, `SendFinishCreate`, `SendPrepareDraft`, `SendAdvanceToSending`, `SendDraftDispatch`, `SendDraftFinish`, `ResolveReserve`, `ResolveClear` |
| `internal/application/mail/folders.go` | `CreateFolder`, `RenameFolder`, `MoveFolder`, `DeleteFolder`, `prepareFolderWrite`, `finishFolderWrite` | `HierarchyWriteReserve`, `HierarchyWriteCheck`, `HierarchyWriteDispatch`, `HierarchyWriteFinish`, `HierarchyWriteSync` |
| `internal/application/mail/sync.go` | `SynchronizeAccount`, `synchronizeReserved`, `syncFolder` | `SyncReserve`, `SyncMarkRequired`, `SyncFolderTree`, `SyncFolderRound`, `SyncMarkReady`, `SyncFail` |
| `internal/persistence/mail/pending_send.go` | `StagePendingSend` (INSERT OR IGNORE), `AdvancePendingSend`, `ClearPendingSend`, `validPhaseTransition` | `pendingSend` phases `single`, `create`, `ready`, `sending` |
| `internal/persistence/mail/pending_draft.go` | `StagePendingDraftSave`, `AdvancePendingDraftSave`, `ClearPendingDraftSave` | `pendingDraft` (`none`, `create`, `step`, `incomplete`), `DraftStage`, `DraftFinish`, `RecoverDraftResolve` |
| `internal/persistence/mail/messages.go` | `FolderWriteSyncRequired`, `RequireFolderWriteSync`, `ClearFolderWriteSyncRequirement`, `RemoveCachedMessage`, `RemoveCachedFolderMessages` | `folderMarker`, `FolderWriteCheckWritable`, `FolderWriteRequireMarker`, `FolderWriteFinish` |
| `internal/persistence/mail/sync.go` | `CommitMessageDeltaPage` → `updateSyncProgress` → `deleteFolderWriteSyncRequirement` | `SyncFolderRound` |

### CalendarWriteSafety ([formal/CalendarWriteSafety.tla](../../../formal/CalendarWriteSafety.tla))

| Go file | Covered symbols | TLA+ actions / variables |
| --- | --- | --- |
| `internal/application/shared/reservations.go` | `ReserveAccount`, `ReserveCalendarView` | `ReserveAccount`, `ReserveCalendarView`, `Release` |
| `internal/application/shared/recovery.go` | `CalendarWriteReadiness`, `MarkCalendarViewSynchronized`, `syncedViews` | `syncedInProc`, `SyncMarkSynchronized`, `Restart` |
| `internal/application/calendar/workflow.go` | `SyncView`, `RebuildView`, `refreshView`, `syncReservedView`, `syncDelta`, `syncSnapshot`, `SyncWriteRequiredViews` | `SyncViewReserve`, `SyncWriteRequiredReserve`, `SyncBegin`, `SyncProviderReset`, `SyncFail`, `SyncComplete`, `SyncMarkSynchronized`, `SwrListDirty`, `SwrNext` |
| `internal/application/calendar/workflow.go` | `reserveWrite`, `writeReadiness`, `reserveMarkedWrite`, `finishFailedWrite`, `UpdateEvent`, `DeleteEvent`, `UpdateSeriesMaster`, `DeleteSeriesMaster`, `RespondToInvitation` | `WriteReserve`, `WriteCheckReady`, `WriteMark`, `WriteDispatch`, `WriteFinish` (a successful `RespondToInvitation` keeps the markers through the `UNCHANGED` disjunct of the `WriteFinish` ok branch) |
| `internal/application/calendar/workflow.go` | `CreateEvent`, `dispatchRecurringCreation`, `RecoverEventCreation`, `finishCreation`, `finishRecurringCreation`, `clearRejectedCreation`, `DiscardRejectedEventCreation` | `CreateReserve`, `CreateCheckReady`, `CreateStage`, `CreateDispatch`, `CreateDispatchNotCreated`, `CreateFinish`, `CreateClearRejected`, `DiscardReserve`, `DiscardMarkRejected`, `DiscardRemove` |
| `internal/persistence/calendar/writes.go` | `AccountHasActiveReplacement`, `MarkCalendarWriteSyncRequired`, `AccountHasCalendarWriteSyncRequired`, `CalendarWriteSyncRequiredViews`, `ClearCalendarWriteSyncRequired`, `StageEventCreation`, `MarkEventCreationRejected`, `DiscardEventCreation`, `CommitEventCreation`, `CommitRecurringEventCreation`, `CommitEventUpdate`, `CommitEventDeletion`, `CommitSeriesMasterUpdate`, `CommitSeriesMasterDeletion` | `writeSyncRequired`, `replacementActive`, `pendingCreation`, `pendingRejected`, `WriteReady`, `WriteMark`, `WriteFinish`, `CreateStage`, `CreateFinish`, `CreateClearRejected`, `Discard*` |
| `internal/persistence/calendar/sync.go` | `BeginCalendarFullResync`, `CommitCalendarDeltaPage`, `ReplaceCalendarSnapshot` | `SyncBegin`, `SyncProviderReset`, `SyncComplete` |
| `internal/ui/calendar/actions.go`, `internal/ui/calendar/composer.go` | `SubmitComposer` and the composer phases that offer `DiscardRejectedEventCreation` only in `phaseRejectedPending` and `phaseRejectedCleanupFailed`. This UI-only guard is load-bearing, because the workflow API does not refuse an unresolved marker. | `DiscardReserve` guard (`pendingRejected \/ lastAnswerRejected`), `DiscardMarkRejected`, `DiscardRemove` |

### AccountLifecycle ([formal/AccountLifecycle.tla](../../../formal/AccountLifecycle.tla))

| Go file | Covered symbols | TLA+ actions / variables |
| --- | --- | --- |
| `internal/application/account/workflow.go` | `begin`, `end`, `setActive`, `ConnectAccount`, `RestoreAccount`, `SignOut`, `DiscoverExchangeEwsEndpoint` | `Begin`, `EndOp`, `Connect*`, `Restore*`, `SignOut*`, `DiscoverBegin`, `DiscoverEnd` |
| `internal/application/account/cancellation.go` | `OperationCancellation.Cancel`, `BeginCredentialCommit`, `phaseActive`, `phaseCancelled`, `phaseCommitStarted` | `cancelPhase`, `Cancel`, `ConnectBeginCommit` |
| `internal/application/account/session.go` | `AccountSessionFactory`, `AccountSession` (one session per active account) | `sessions` models the provider's live session |
| `internal/providers/ews/provider/account.go` | `Provider.ConnectAccount` (BeginCredentialCommit before `commitAccountSecrets`, sets `p.active`, the live session that `sessions` models), `challengeFirstPoster.Do`, `getOrBuildAuthClient` | `ConnectVerify`, `ConnectCommitSecrets`, `Post`, `PostAuthenticated`, `authClient` |
| `internal/providers/ews/autodiscover/discover.go` | `Discover`, `race`, `chain`, `approve`, `post`, `poster`, `redirectProbe` | `DiscoverBegin`, `ChainLoop`, `Approve`, `ConfirmAnswer`, `Post`, `PostAuthenticated`, `CandidateNetworkError`, `DiscoverEnd` |
| `internal/providers/ews/autodiscover/redirect.go` | `maxRedirects`, `redirectTarget`, `ErrTooManyRedirects`, `ErrRedirectCycle` | `MaxRedirects`, `ChainLoop`, `HandleAnswer` |
| `internal/providers/ews/autodiscover/seed.go` | `originKey` (trust keys) | `Trusted` |

## Properties

Each property is a TLA+ invariant. The harm column says what breaks for a user if the property fails.

| Model | Invariant | Promise | Harm if broken |
| --- | --- | --- | --- |
| all three | `TypeOK` | Every variable stays in its declared domain. | The model describes states the code cannot reach, and every other result means nothing. |
| mail | `ReservationMutualExclusion` | An account reservation never overlaps another account or folder reservation, two writes never hold one folder, and an empty into Deleted Items holds both folders for its whole run. | A sync or send runs while a folder write is in flight, and they overwrite each other's cache state. |
| mail | `NoFolderWriteOnUnreconciledFolder` | A folder write is sent only after its marker is committed, while mail sync is ready and no earlier uncertain write on that folder or the folder tree is unreconciled. | A write is computed from cached state that an earlier uncertain write may already have changed on the server. |
| mail | `NoEmptyToDeletedOnUnreconciledFolders` | An empty into Deleted Items is sent only after both the folder and Deleted Items have their durable markers, with both reconciled. | A recoverable empty runs while Deleted Items holds unsettled messages, or without the marker that blocks the next write until a sync lists the moved messages. |
| mail | `UnreconciledFolderStaysBlocked` | A folder that an uncertain write may have changed stays blocked by its durable marker or by mail sync being required, across crash and restart. | After a crash, the app writes to a folder whose server state it never reconciled. |
| mail | `UnreconciledHierarchyBlocksWrites` | An uncertain or unsynced folder create, rename, or move keeps mail writes blocked until a sync commits the folder tree. | Mail writes target folders whose position or existence the cache gets wrong. |
| mail | `NoAutomaticSendRetry` | No send, reply, forward, or draft send goes out while an earlier one may have been delivered unseen. | The recipient gets the same message twice. |
| mail | `UncertainSendKeepsMarker` | A send that may have been delivered keeps its `mail_pending_send` marker until the user resolves it. | The app forgets an uncertain send and lets the user send it again without warning. |
| mail | `NoDuplicateDraftCreation` | No new draft is created on the server while an earlier creation may exist unseen. | Drafts fills with duplicate drafts. |
| mail | `UncertainDraftKeepsMarker` | A draft save that may have happened or stopped part way keeps its `mail_pending_draft_save` marker until a read, a complete save, a discard or the user resolves it. | The draft created or half written by a save is lost track of and duplicated or sent partial. |
| mail | `DraftWriteHasMarker` | No draft write is dispatched without its durable marker. | A crash after an uncertain write leaves nothing to recover from. |
| mail | `PartialDraftIsNeverSent` | A saved-draft send never goes out while a draft save may be partial. | A recipient gets a draft that lacks its files. |
| calendar | `ReservationMutualExclusion` | No two operations hold one view, and an event write's account reservation excludes every view sync. | A sync commits pages while a write marks views, and a marker is cleared for a change the sync never saw. |
| calendar | `NoWriteOnUnreadyView` | An event write or creation is admitted only when its view synced in this process and no primary view has `write_sync_required` or `replacement_active`. | An event is written from a view the app has not checked since the last uncertain write or provider reset. |
| calendar | `NoWriteOnStaleView` | No event write is sent while any view may hold an unseen change from an earlier write. | The user edits a stale copy of an event that an earlier uncertain write changed. |
| calendar | `StaleViewStaysMarked` | A view that an uncertain write may have changed keeps `write_sync_required` until a sync of that view completes, across crash and restart. `SyncWriteRequiredViews` clears a marker only through a completed view sync. | A failed or partial sync clears the marker, and writes resume on stale views. |
| calendar | `NoDuplicateCreation` | The provider never holds two events for one creation. | The calendar shows a duplicate meeting, and invitees may get two invitations. |
| calendar | `CreatedEventKeepsMarker` | An event the provider may hold keeps the creation marker until the confirmed event is committed to the cache. | An uncertain creation is forgotten, and recovery by its transaction ID is never offered. |
| account | `CommitNeverAfterCancel` | A cancelled sign-in never starts or reaches the credential commit. | A credential the user cancelled is saved anyway. |
| account | `AtMostOneActiveSession` | At most one account holds a live session, and between operations the active account is that one. | Two accounts' sessions run together, which breaks the single-active-account rule. |
| account | `NoRequestToUnapprovedOrigin` | No Autodiscover request reaches an origin outside the mailbox domain unless the user approved that origin. | A redirect or SRV record steers the app to a third-party host without consent. |
| account | `NoCredentialsWithoutApprovalAndChallenge` | Credentials reach only approved origins, only after that origin answered HTTP 401, and only when the user provided them. | The user's password is sent to a host that never asked for it or that the user never approved. |
| account | `NoPromptBeforeEarlierCandidatesFailed` | A confirmation prompt for a later candidate appears only after every earlier candidate failed. | The user is asked to trust a third-party host that a higher-priority candidate would have made unnecessary. |
| account | `RedirectChainBounded` | No chain posts after more than `maxRedirects` (5) redirects, and none posts the same target and mailbox twice. | A redirect loop runs indefinitely or replays credentials around a cycle. |

Every model also checks for deadlock (`CHECK_DEADLOCK TRUE`). These models leave a protected operation (sync, resolve, discover) enabled in every state, so no artificial end state is needed.

### Known baseline findings

None. At sync commit `6fc9880`, every invariant above holds in all three models. The cache-lifecycle model keeps its own open finding (`NoRemovalOfReplacedDatabase`). See `formal-verify-cache-lifecycle`.

## Bounds, assumptions, and exclusions

A pass covers these models within these bounds. It does not cover the whole system.

- **Updater restart:** The update reservation only restricts admission in the account, mail, and calendar models. While held, no modeled operation can acquire a reservation and change the modeled state. The models already allow crashes and restarts at a superset of the updater's guarded quit points. Attachment exports and Calendar visibility saves use the shared local reservation without adding provider transitions. The Go regression tests cover restart exclusion in both admission orders, cancellation, and composer protection.
- **Mail:** two goroutines (`p1`, `p2`, symmetric), two folders (`Drafts`, `DeletedItems`), and at most one crash/restart. Every provider request answers `ok`, `rejected`, or `unknown`. Every cache write may fail where Go handles that failure. One generic folder write stands for `EmptyDeletedItems`, `UpdateServerDraft`, `DiscardServerDraft`, and message writes (`prepareMessageWrite`), because all of them reserve, check, mark, dispatch once, and finish the same way. The `checkFolderWrite` pre-check before the reservation changes no state and is left out. Each folder sync is one atomic complete delta round, because only the final page clears the marker. A confirmed write whose cache row is only refreshed by the next delta round (for example `UpdateServerDraft`) counts as reconciled once its marker clears. Message category writes (`SetMessageCategories`), message classification writes (`SetMessageInferenceClassification`, `ReclassifySender`), and `PermanentlyDeleteMessage` follow the same pattern and are covered by the generic folder write. `EmptyFolder` is modelled as an empty of `Drafts` into `DeletedItems` with the extra outcome `noop`, two atomic reservations, and a second marker whose failure rolls back the first; a partial report behaves like `unknown`. `DeleteFolder` shares the hierarchy-write path with create, rename, and move, and the model does not distinguish them. Emptying Deleted Items through `EmptyFolder` is refused before any state changes and is not modelled. Excluded: message copy/move between folders (`confirmAndCacheMove`), account master category list management (`ListMasterCategories`, `syncMasterCategories`), contacts, attachments, and the folder hierarchy contents.
- **Calendar:** two goroutines, two primary-calendar view ranges (`v1`, `v2`), one creation ID (`c1`), and at most one crash/restart. Writes go through the primary calendar only, as `reserveWrite` requires. Secondary calendars and `discoverCalendars` are excluded, because a secondary sync never makes writes ready and `writeReadiness` reads only primary views. Each view sync is one atomic final page or snapshot. Partial initial syncs are excluded. The provider's `RecoverEventCreation` is idempotent by creation ID (transaction ID) and never adds a second event. The UI calls `DiscardRejectedEventCreation` only for a rejected marker or right after a rejection (`internal/ui/calendar/actions.go` `SubmitComposer`). The workflow API itself does not refuse an unresolved marker. `submitCreation` builds a new creation ID for each submit, so a resolved creation is never submitted again. A second concurrent creation ID (`ErrCreationAlreadyPending`) is excluded to keep the run short.
- **Account:** two UI goroutines, two accounts, one discovery at a time, two race turns, two hosts (the trusted mailbox domain and one other host), and three mailbox addresses. Turn 0 is the `https://autodiscover.<domain>` chain and does not explore `RedirectAddr`. Turn 1 is the plain-HTTP `redirectProbe`, which lands outside the domain and continues as `chain(target, hops 1)`, and it explores HTTP, RedirectUrl, and RedirectAddr redirects. The SRV candidate runs the same `chain` from hops 0 and is covered by turn 1 with one hop less. The seed URL (one more trusted origin, run before the race) is excluded. `Provider.ConnectAccount`'s own `opMu` and `requireAnySession` guards are left out on purpose, so the check shows that `AccountWorkflow.begin` alone keeps one active session. `ReauthorizeAccount`, `RemoveCacheAndSignOut`, and cache removal are excluded. In Go, `DiscoverExchangeEwsEndpoint(Start)` releases `AccountWorkflow.busy` while it waits for confirmation (`awaitDiscoveryStep` returns `DiscoveryConfirmationRequired`), and `Provider.p.discovery` with `setPendingDiscovery` and `clearPendingDiscovery` enforces one discovery at a time. The model keeps `busy` held across the whole discovery as a simplification. This is safe for the checked invariants, because Connect, Restore, and SignOut touch sessions and a discovery does not.

## How to run

From the repository root, run all four models (the cache model without its known finding, then mail, calendar, and account):

```sh
scripts/check-everystate.sh --model all
```

Expect one `EVERYSTATE PASS: <model> (<n> distinct states, <s>s)` line per model and exit status `0`. At the sync commit, on one worker: cache `30657`, mail `80412`, calendar `228357`, account `345039` distinct states, about 7 seconds in total. The cache count matches TLC's `30,657`.

Other runs:

```sh
# one model
scripts/check-everystate.sh --model mail
# a scratch spec or config; reproduce the open cache finding
scripts/check-everystate.sh \
  --spec formal/CacheLifecycle.tla \
  --config formal/CacheLifecycle.cfg
# more threads (the result is the same)
scripts/check-everystate.sh --model all --workers auto
```

The last cache run exits `12` with `Invariant NoRemovalOfReplacedDatabase is violated` after 16 steps, as TLC does. Exit statuses come from `everystate`: `0` pass, `11` deadlock, `12` safety violation, `75` evaluation error, `150` parse error, `151` config error. The runner exits `2` for its own errors, including a SHA-256 mismatch, a missing option value, and a non-Linux host.

Requirements: `curl`, `tar`, `sha256sum`, and Linux x86-64 or arm64 (other systems must set `EVERYSTATE_BIN`). The first run downloads the pinned tarball to `${XDG_CACHE_HOME:-$HOME/.cache}/einfach-mail-formal/everystate-0.4.13/`, and that tarball is the only cached file. Every run verifies its SHA-256 and extracts the `everystate` binary into `/tmp/einfach-mail-everystate.*`. Set `EVERYSTATE_BIN` to use another binary. Each run also copies the spec directory there and deletes the whole scratch directory afterwards, so no generated file reaches git.

## Reading results

Read every result with the pstack `/statechart` skill, together with the model's `.tla`, `.cfg`, and plain-English view module ([formal/MailWriteSafety.view.mjs](../../../formal/MailWriteSafety.view.mjs), [formal/CalendarWriteSafety.view.mjs](../../../formal/CalendarWriteSafety.view.mjs), [formal/AccountLifecycle.view.mjs](../../../formal/AccountLifecycle.view.mjs)). `/statechart` turns a counterexample into its shortest sequence of steps in plain words. For a pass, it draws the state chart.

## A real bug or a modeling error

1. **Check sync.** If `--check-sync` is stale, read the Go diff of each listed file against the coverage table, and update the matching actions before you trust any result.
2. **Replay every new violation in Go.** Walk the numbered trace step by step against the named Go symbols. If convenient, replay it in a synthetic test (`example.test` data only, `go test -v -race`).
   - If Go forbids a step (a lock, a reservation, a check the model lacks), the model is wrong. Fix the action so that it matches Go, one indivisible Go step per action.
   - If every step can happen in Go, it is a bug. Never weaken the invariant or hide the step. Record it under Known baseline findings with the trace in the code's words and its harm, and add a `<Model>.without-known-finding.cfg` that omits only that invariant so the gate keeps checking the rest. Fix the Go code in its own change.
3. **Prove the check can still fail.** After any model change, break the guarded behavior with a one-line scratch edit (for example, drop `ensureFoldersWritable` from `FolderWriteCheckWritable`), confirm that the run exits `12` and names the invariant, then revert the edit.
4. **Advance the sync commit.** Move `SYNC_COMMIT` in [scripts/check-everystate.sh](../../../scripts/check-everystate.sh) and in this file only after the models describe the Go code at the new commit and `--model all` passes.

For drift that built up across commits that skipped this skill, use `/maintain-formal-verification-skill`.
