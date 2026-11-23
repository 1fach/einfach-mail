# Folder management

- Status: proposed design for [issue #500](https://github.com/1fach/einfach-mail/issues/500). No capability is enabled by this document. ADR 0068 governs every EWS write.
- Verification: synthetic fixtures only are planned. No Microsoft 365 tenant or live Exchange host ran these operations.
- Scope: create, rename, move, delete, and empty folders on Graph v1.0 and EWS. This amendment defines a separate fresh hierarchy read for non-destructive preflight. It leaves the existing sync listing and mapping unchanged. Only create, rename, and move may proceed to implementation after this design merges. Delete and empty remain blocked until explicit owner acceptance.

## Part 1. Design

### Decisions

| Decision | Choice | Reason |
| --- | --- | --- |
| D1 | Add separate MailAction variants CreateFolder, RenameFolder, and MoveFolder for non-destructive folder operations. Add DeleteFolder and EmptyFolder only in D-F1 after explicit owner acceptance. | Folder actions must not inherit message Move or Delete capability. |
| D2 | Split non-destructive create/rename/move from destructive delete/empty. Implement only the first part after design review. | Delete and empty may remove mail and folder structure and need explicit owner acceptance. |
| D3 | Model create with an optional parent and display name; rename with a folder reference and name; move with folder and destination references; delete and empty with one target reference after owner acceptance. | These use the account-scoped FolderReference and MailFolder parent concepts in crates/domain/src/mail.rs:171-220. Provider IDs and change keys stay outside domain types. |
| D4 | Check the account and exact action capability before markers or writes. Take a complete fresh hierarchy snapshot for the initial preflight, then take another while holding the account reservation and repeat preflight immediately before dispatch. Require a visible ordinary mail folder for every target, destination, and non-root create parent. For move, reject the target itself and any descendant as destination. | A cached or partial tree cannot prove that a folder is a safe target, parent, or destination. |
| D5 | If cached MailFolderKind is unresolved, resolve and compare all six provider identities before rename, move, or delete; if any identity is unresolved, fail closed. For Empty, resolve the Deleted Items identity and refuse if unresolved. Compare target and affected descendants against Inbox, Sent Items, Drafts, Deleted Items, Junk Email, and Archive by ID, never display name. | ADR 0067 owns these six kinds. An unresolved kind does not prove a folder is ordinary. |
| D6 | Advertise one capability only after that operation is implemented and tested. Graph uses existing delegated Mail.ReadWrite consent. EWS checks the authenticated product build and enables an action only in its final unit at or above 15.0.847.32. | ADRs 0058 and 0068 require per-operation gates; EWS uses the Exchange 2013 SP1 schema floor. |
| D7 | After a confirmed folder write, require a successful full account sync before any next mail or folder write. Do not optimistically edit the local tree. | A response does not establish the complete hierarchy, and a move may return a new ID. |
| D8 | Treat the provider-returned folder ID as authoritative. Never infer identity stability from rename or move and never rekey a cached row by display name. | Both providers return folder data, while Microsoft and the references do not settle folder-ID stability across moves. |
| D9 | Define Empty as removing direct mail messages and preserving all child folders. Graph v1.0 uses one message DELETE per item. EWS uses EmptyFolder with DeleteSubFolders=false and DeleteType=MoveToDeletedItems. Deleted Items remains outside #500. | Wino empties its mail list only. Thunderbird Graph also deletes child folders, and Thunderbird EWS sets HardDelete and DeleteSubFolders=true. Preserving children lowers the blast radius. |
| D10 | Delete uses Graph DELETE /me/mailFolders/{id} and EWS DeleteFolder with DeleteType=MoveToDeletedItems. Never use EWS HardDelete. | Microsoft Learn defines EWS DeleteType=MoveToDeletedItems as moving a folder to Deleted Items (https://learn.microsoft.com/en-us/exchange/client-developer/web-service-reference/deletefolder, read 2026-11-19). Graph DELETE returns no body and its recovery/content behavior is not documented. Require confirmation; promise no in-app undo. |
| D11 | EWS Delete and Empty run a fresh receipt preflight over every item the operation can affect. Require every item to be RealItem::Message. Refuse non-Message items, incomplete enumeration, missing IsRead, or unread messages without an explicit false IsReadReceiptRequested. | The T0 meeting-item contract accepts only Message. The bulk operation must not bypass that allowlist, and the 90-day cache is not a full inventory. |
| D12 | For EWS folder-wide Delete and Empty, one exact Success/NoError confirms only the folder-level operation. Every dispatched error, warning, malformed or mismatched response, or transport failure is uncertain because there are no per-message outcomes. Do not retry; require account sync. | ADR 0068 point 12 requires a partial-outcome rule. The response does not identify which items changed. |
| D13 | Graph Empty batches at most 20 independent message deletions. Correlate every response by request ID. On any failed, missing, duplicate, malformed, or uncertain response, stop later batches, report confirmed and unresolved counts, and require sync. Never replay a batch. | Microsoft documents a 20-request limit, unordered subresponses, and a batch-level 200 that does not mean all requests succeeded. |
| D14 | Never automatically retry. Create, Delete, and Empty are non-idempotent. Rename is an idempotent desired-state operation when the request sets the same display name. Move is a desired-state operation, but an unknown result is not proof that replay is safe. After an unknown result, a new user action requires a successful sync first. | An unknown Create result can lead to a duplicate folder if repeated; unknown Move/Delete results can leave folder state unresolved or compound a partial destructive operation. Sync must reconcile an unknown result before another attempt. |
| D15 | Destructive preflight retains and classifies raw folder types. Graph accepts only the declared base mailFolder type and rejects mailSearchFolder or any other derived/unknown type. EWS accepts only the known base Folder variant with FolderClass IPF.Note; it rejects SearchFolder and unsupported/unknown variants or classes. Delete refuses a target subtree containing any search or unsupported type; Empty refuses such a target. Search results are never treated as physical folder contents. | Graph search folders are virtual and can contain messages matching criteria in source folders. EWS SearchFolder is a distinct folder element with SearchParameters. Neither provider's folder-wide mutation semantics for search folders are established. |
| D16 | Add a read-only `MailProvider::fresh_folder_hierarchy` port beside `list_folders`. F1 owns the provider-neutral snapshot and the Create/Rename/Move preflight. Add read-only Graph G-H1 and EWS E-H1 before G-C1 and E-C1. | The 2026-11-20 owner sequencing decision recorded under #500 assigns the missing read boundary before provider writes. The issue comment remains the receipt-safety constraint for future destructive work. |
| D17 | Preserve the account-scoped mailbox-root reference in `FolderHierarchySnapshot`. F2 derives Rename's expected parent from the second snapshot under the account reservation and passes it through the application provider port. Graph validates the returned `parentFolderId` against that reference. | Microsoft Learn's Graph Update mailfolder response includes `parentFolderId`, but the current Rename request and provider port carry only the target and name. The app must retain the exact parent from fresh preflight instead of trusting cache/caller data or a hard-coded root ID. |

### Amendment 2026-11-22: carry Rename's expected parent from the fresh snapshot

Microsoft Learn's Graph Update mailfolder response example contains `id`, `displayName`, and `parentFolderId`. The current `FolderRenameRequest` contains only the target and new name (`crates/application/src/mail/folder_management.rs:35-58`), and `MailProvider::rename_folder` accepts only that request (`crates/application/src/mail/provider.rs:413-418`). The workflow currently discards the second reservation-held snapshot after preflight (`crates/application/src/mail/workflow/folder_management.rs:115-135`). G-H1 finds the Graph root sentinel, then converts root parents to `None` without retaining the sentinel (`crates/providers/microsoft-graph/src/wire/folder_hierarchy.rs:151-193`). These facts leave the design's parent-response check without an input.

F2 adds `mailbox_root: FolderReference` to the provider-neutral `FolderHierarchySnapshot`. `FolderHierarchyEntry.parent=None` continues to mean that the entry is directly under this root. The snapshot constructor requires the root and every entry to belong to the snapshot account, rejects a root ID also present as an entry, and requires every non-root parent to resolve to an entry in the same snapshot and account. G-H1 fills the root reference from its validated root sentinel. E-H1 uses the account-scoped `msgfolderroot` reference.

`FolderRenameRequest` remains caller intent with only the folder and display name. F2 updates the application workflow and `MailProvider::rename_folder` port so the workflow derives the expected parent from the target entry in the second snapshot. It passes the entry's parent, or `snapshot.mailbox_root()` when the entry's parent is `None`, to the provider. The first snapshot, cached `MailFolder`, and caller cannot supply the expected parent. F2 adds synthetic workflow tests for root and child folders and no provider write implementation or capability.

G-R1 compares Graph's response `parentFolderId` with this passed parent, including the retained mailbox-root ID for root children. A missing, malformed, or mismatched parent makes the outcome unknown; the provider does not retry, and a full account sync reconciles the hierarchy. EWS UpdateFolder retains its existing response contract: exactly one Success/NoError response with one returned folder ID. The EWS adapter does not infer a parent field that its response contract does not provide.

The alternative was to make the Graph adapter perform another hierarchy read or rely on a fixed root sentinel. Another read duplicates the application preflight and introduces another provider call; a fixed value discards the root identity G-H1 actually discovered. F2 keeps the rule with the application-owned snapshot and sends the resolved parent only to the provider operation that needs to validate it. This amendment changes no user-visible behavior and enables no capability.

### Amendment 2026-11-23: query fresh Move destinations in the application

The Move picker needs current safe destinations and display labels. `MailSession` currently exposes cached folders (`crates/application/src/account/session.rs:53-60`), while `move_folder` owns capability and sync-readiness checks, fresh hierarchy reads, and preflight (`crates/application/src/mail/workflow/folder_management.rs:151-177,215-232`). A cached `MailFolder` has the identity, parent, and display name needed for presentation (`crates/domain/src/mail.rs:215-223,281-296`), but its parent links cannot establish current eligibility. The existing Create picker is a native searchable select built from `MailFolder` rows (`apps/desktop/src/features/mail/view/folder_create.rs:97-110,157-165,197-209`).

Three designs were considered. Passing a raw `FolderHierarchySnapshot` to GPUI would move visibility, type, protected-source, and descendant rules into the view and expose a provider-neutral safety structure to presentation code. Using only cached folders would show stale destinations and rely on submit-time rejection for a picker that should not offer unsafe choices. The application-owned query is chosen: it applies the same domain rules as the workflow, returns only selectable domain folders, and the existing `move_folder` path remains authoritative at submission. Wino's message-move dialog receives a folder list and its mail-list path fetches a display hierarchy (`repos/wino-mail/src/Wino.Mail.WinUI/Dialogs/MoveMailDialog.xaml.cs:21-29`; `repos/wino-mail/src/Wino.Mail.WinUI/Views/Mail/MailListPage.xaml.cs:404-420`). These are analogous message-move UI paths; they do not implement folder moves, so they do not settle the application API or safety rules. No Graph or EWS request behavior changes.

G-M2 adds an application-owned read query with this `MailSession` shape, using the existing boxed future convention:

~~~rust
fn list_folder_move_destinations<'a>(
    &'a self,
    source: &'a FolderReference,
) -> AccountSessionFuture<'a, Result<Vec<MailFolder>, MailWorkflowError>>;
~~~

The query validates that `source` belongs to the session account, then checks `MoveFolder` capability and account sync readiness before reading provider state. It reads exactly one complete `FolderHierarchySnapshot`; it does not reserve the account, create or change a recovery marker, or write. The source must occur in that snapshot as a visible `OrdinaryMailFolder`, and all protected identities must resolve. A protected source or unresolved identity refuses the query. Eligible choices are visible ordinary folders in the same snapshot, excluding the source and every descendant. A protected identity is not excluded merely for being a destination; the move preflight protects the folder being moved, consistent with D5 and `preflight_move` (`crates/application/src/mail/workflow/folder_management.rs:215-232`).

The cache supplies display metadata only. For every eligible fresh entry, the query requires one cached `MailFolder` with the exact account-scoped `FolderReference` and the same parent reference as the fresh entry. It must return `FolderHierarchyChanged` and no candidates if any required cached row is missing or its parent differs; it must never return a partial list or use cached visibility, kind, or parent data to establish safety. G-M2 adds this dedicated user-safe `MailWorkflowError` variant; it is planned code, not present on main, where the enum is defined at `crates/application/src/mail/workflow.rs:25-51`. The desktop maps it to the existing safe `InvalidMoveDestination` copy, “The destination folder is unavailable. Sync mail and try again.” (`apps/desktop/src/features/mail/view.rs:568-571`); do not add new copy for this condition. On `FolderHierarchyChanged`, the desktop invalidates the current picker and sets an in-memory Move-picker `NeedsSync` gate. The gate prevents submit or reopening this picker until a successful full account sync clears it; it does not block unrelated writes. The application query itself remains side-effect-free and changes no account or persistence recovery marker or sync readiness because no write was dispatched. If the existing readiness check already requires sync, return `AccountSyncRequired` and use the existing sync-required handling rather than creating a query-specific copy or marker. The existing submit workflow then repeats its two fresh hierarchy reads and both preflights under the account reservation before dispatch (`crates/application/src/mail/workflow/folder_management.rs:151-172`). This closes the stale-picker gap without treating the picker result as a write authorization.

### Amendment 2026-11-23: sequence EWS Move provider and picker work

After G-M2, E-M1 is next. E-M1 adds the EWS `MoveFolder` provider path and synthetic tests for exact source and destination identities, the authoritative returned folder ID, confirmed and rejected responses, and ambiguous outcomes without replay. Keep `MailAction::MoveFolder` out of `EWS_MAIL_ACTIONS` throughout E-M1.

E-M2 follows with native picker integration and its tests. Keep the EWS action disabled through that work. Add it to `EWS_MAIL_ACTIONS` only in E-M2's final enabling change, for authenticated profiles at or above build `15.0.847.32`. The existing Graph live hierarchy pre-enable gate stays in force. DeleteFolder, EmptyFolder, and D-F1 remain stopped pending owner acceptance. This amendment changes the order only; it enables no capability.

### Data shapes and ownership

- The domain owns the three non-destructive MailAction variants. D-F1 adds DeleteFolder and EmptyFolder after owner acceptance.
- Non-destructive application requests use operation-specific values: FolderCreateRequest { parent: Option<FolderReference>, display_name: FolderDisplayName }, FolderRenameRequest { folder, display_name }, and FolderMoveRequest { folder, destination }. None parent means mailbox root.
- FolderDisplayName is a domain newtype. Reject an empty value and unrepresentable control characters before a provider call. Do not trim or rewrite text. Provider-specific maximum lengths and normalization remain unverified.
- The application owns account validation, capability checks, fresh-tree validation, well-known protection, confirmation, reservations, recovery, and sync readiness. The application port owns the provider-neutral hierarchy snapshot. Providers own Graph JSON or EWS SOAP, paging, raw-type classification, response validation, version checks, and ID conversion.
- The encrypted MailCache stays authoritative. Successful synchronize_account lists a full folder snapshot, calls replace_folders, then syncs every listed folder (crates/application/src/mail/workflow/sync.rs:50-67). The schema cascades removed folder rows to message/body and delta rows (crates/persistence/src/shared/schema/migrations.rs:8-42,58-71; crates/persistence/src/mail/store/folders.rs:29-45). If a move changes IDs, sync removes rows under missing IDs and reimports messages under provider-returned IDs; never map identities by name.
- If full sync fails after replacing the tree, AccountWorkflowRecovery remains not-ready. The next successful full sync rebuilds the current view; no write can proceed in between. The design does not promise stale messages remain visible during failed/incomplete sync.
- Use the account reservation and MailSyncReconciliationGuard pattern (crates/application/src/mail/workflow/actions.rs:849-871). Leave the guard unresolved after uncertain, partial, cancelled-after-dispatch, or confirmed-but-unsynced results. Create, Rename, and Move return ConfirmedNeedsSync, ConfirmedAndSynced, or OutcomeUnknownNeedsSync. D-F1 defines destructive result types, including PartialNeedsSync { confirmed, total }, after owner acceptance. EWS bulk calls never invent per-message counts from a folder response.

#### Fresh hierarchy port and snapshot

Add this read-only method beside `list_folders`; keep the existing `Vec<MailFolder>` contract and sync mapper unchanged. The workflow calls it once before initial preflight and again under the account reservation before repeating preflight:

~~~rust
fn fresh_folder_hierarchy(
    &self,
    _account_id: &AccountId,
) -> impl Future<Output = Result<FolderHierarchySnapshot, MailOperationError>> + Send + '_ {
    std::future::ready(Err(MailOperationError::UnsupportedOperation))
}
~~~

The default returns `UnsupportedOperation` so F1 does not require provider changes and callers fail closed until G-H1 or E-H1 overrides it. The fake provider overrides the method in workflow tests. The application port owns `FolderHierarchySnapshot`, `FolderHierarchyEntry`, and the closed `FolderHierarchyEntryKind` enum. Each entry contains an account-scoped `FolderReference`, an optional parent `FolderReference`, `hidden: bool`, and one kind: `OrdinaryMailFolder`, `SearchFolder`, or `Unsupported`. The snapshot also contains the account-scoped `mailbox_root: FolderReference`. `None` means that the entry is a direct child of this root. Every non-root parent must resolve to an entry in the same account and snapshot. Do not expose Graph `@odata.type`, EWS `Folder` variants, `FolderClass`, SOAP, or JSON through this type.

Keep snapshot fields private. A fallible constructor such as `FolderHierarchySnapshot::try_new(account_id, mailbox_root, entries)` rejects duplicate folder IDs, a root ID that also occurs as an entry, references from another account, missing or dangling parents, self-parenting, and cycles. Adapter parsing rejects absent or malformed required fields before construction. Adapters own paging, repeated-cursor checks, and work limits. Return a snapshot only after the full walk completes. A malformed response or incomplete walk is an error, never an empty or partial snapshot.

F1 adds the port method, the snapshot and entry types, and non-destructive application preflight. Test the workflow through a fake `MailProvider` that records fresh-read and provider-write calls. F1 adds no Graph or EWS provider implementation. F2 adds the snapshot's mailbox-root reference, derives Rename's expected parent from the second snapshot, and passes it through the provider port. The Graph and EWS hierarchy adapters populate the root reference from their completed read; they do not change `list_folders` or its visible-only sync mapping. Today Graph's `WireFolder::into_domain` omits hidden entries (`crates/providers/microsoft-graph/src/wire/mail.rs:438-462`), and EWS maps only selected ordinary folders (`crates/providers/exchange-ews/src/provider/mail.rs:527-585`). The new read is separate from both mappings.

### Validation and failure mapping

Validate locally before contacting a provider. Check the exact operation capability before provider reads or marker creation. Refuse without cache mutation for:

- AccountMismatch: target, parent, or destination belongs to another account.
- FolderNotFound: target or destination is absent from the current complete visible tree.
- InvalidFolderName: empty or invalid boundary input.
- InvalidFolderDestination: self or descendant move, or destination outside the same tree.
- WellKnownFolder: rename, move, or delete targets a protected identity; Empty targets Deleted Items (which is outside #500).
- FolderKindsUnresolved: an identity could not be resolved or confirmed absent.
- UnsupportedFolderType: destructive preflight finds a search folder or a folder type/class that is not explicitly supported.
- UnsupportedOperation: exact capability is unavailable.
- OperationInProgress: account reservation is already held.
- FolderHierarchyChanged: fresh provider relationship differs from the caller's expected relationship, or a required cached display row is missing or has a different parent; return no partial destination list, sync, and require a new action.
- ReadReceiptRisk: an unread EWS message requests a receipt or its receipt state is unknown.
- UnsupportedItemKind: EWS preflight encounters any non-Message item.
- InvalidResponse: malformed external hierarchy or response.

Only a refusal proven to occur before dispatch is a definite failure. Never show raw Graph/EWS text, IDs, SOAP, or tokens.

### Fresh hierarchy and well-known-folder preflight

1. Check the signed-in account and exact operation capability before provider hierarchy reads, recovery markers, or writes. Validate every request reference against that account.
2. Obtain one complete `FolderHierarchySnapshot` from `fresh_folder_hierarchy` before preflight. The snapshot includes hidden folders and provider-neutral type classifications. A read or validation error refuses the operation without a write.
3. For Create, allow `parent: None` at mailbox root. Require any non-root parent to be visible and `OrdinaryMailFolder`. For Rename, require the target to be visible and `OrdinaryMailFolder`. For Move, require both the target and destination to be visible and `OrdinaryMailFolder`. A hidden, search, or unsupported entry refuses before dispatch.
4. For Rename and Move, resolve all six protected aliases. An explicitly absent optional Archive is distinct from unresolved. Any unresolved result disables the operation. Compare folder IDs, not display names. A protected identity cannot be renamed or moved; a folder's display name does not make it protected.
5. For Move, reject a target equal to the destination and any destination in the target's descendant set. Require both references to resolve in the same fresh snapshot and account.
6. Keep destructive type checks in the accepted D-F1 work. Delete still requires a supported ordinary type throughout its target subtree; Empty still requires an ordinary type for its target and refuses Deleted Items. Those checks do not enter F1.
7. Acquire the account reservation. Recheck the account and exact capability before calling `fresh_folder_hierarchy` for a second complete snapshot. Then repeat steps 3-6 against the second snapshot immediately before dispatch. For Rename, derive the provider's expected parent from the target entry in this second snapshot, using `mailbox_root` when the entry has `parent=None`; do not take it from the request or cache. Pass it through `MailProvider::rename_folder`. Do not create the recovery marker until this second preflight passes. A provider-read or validation error sends no write and changes no recovery marker. An external client can still change the tree after this second read. No provider conditional write binds the mutation to the snapshot, so that remaining race is unverified and belongs in the live checks.

### Graph v1.0 requests and responses

Use the configured Graph authority. Add `Prefer: IdType="ImmutableId"` only to message and event requests. Do not add it to folder hierarchy reads or folder create, rename, and move requests. Microsoft Learn says `mailFolder` container types do not support immutable IDs and their regular IDs are already constant (https://learn.microsoft.com/en-us/graph/outlook-immutable-id, read 2026-11-21). The existing `GraphReadOperation::Folders` case also returns `false` from `uses_immutable_ids` (`crates/providers/microsoft-graph/src/transport.rs:104-123`). Any new folder operation must use an explicit `false` arm in that match. G-H1's request test must assert that the folder hierarchy read sends no `Prefer` header. Never use beta. IDs below are synthetic and path-encoded by the existing authority builder.

#### Fresh folder hierarchy read (G-H1)

G-H1 implements the read-only adapter for the application snapshot. It adds no write method and changes no capability. Keep the existing `list_folders` and its visible-only mapping unchanged. The new traversal must retain hidden folders and raw `@odata.type` long enough to classify each entry.

The first request reads the mailbox `mailFolders` collection. Microsoft Learn's prose says that this collection contains direct children of the mailbox root. Example 1 says the same response includes a `mailSearchFolder` under Inbox and gives that folder Inbox's `parentFolderId`. These claims conflict. Preserve every entry's actual `parentFolderId`; do not normalize every entry from the root collection to `None`. Require `id`, `parentFolderId`, and Boolean `isHidden` on every entry. For a child collection, require each `parentFolderId` to match the requested parent ID. Keep raw parent IDs until the root pages and every recursive child collection finish.

Reconcile entries by ID after the full traversal. The same folder may appear in the root collection and again in its parent's `childFolders` collection. Deduplicate those records only when the ID, raw `@odata.type` annotation, `parentFolderId`, and `isHidden` value all match. Treat an absent annotation and an explicit annotation as different raw values. If any record with the same ID differs in one of these fields, return `InvalidResponse`; do not choose one version or discard the other.

After deduplication, find the single unresolved parent ID reported by the root collection. Treat that ID as the mailbox-root sentinel and map it to `parent: None`. Every other parent ID must resolve to an account-scoped reference in the complete snapshot. Missing parent IDs, multiple unresolved parent IDs, an unresolved parent that is not the root sentinel, self-parenting, cycles, or any other inconsistent ancestry invalidate the whole snapshot. The exact collection enumeration semantics and root sentinel are not settled by Learn's conflicting prose and example, so G-H1's rule remains subject to a Graph host check.

~~~
GET /v1.0/me/mailFolders?includeHiddenFolders=true

HTTP/1.1 200 OK
Content-Type: application/json

{"value":[
  {"id":"synthetic-inbox-id","parentFolderId":"synthetic-root-id","displayName":"Synthetic Inbox","isHidden":false},
  {"id":"synthetic-sent-id","parentFolderId":"synthetic-root-id","displayName":"Synthetic folder","isHidden":false},
  {"@odata.type":"#microsoft.graph.mailSearchFolder","id":"synthetic-search-id","parentFolderId":"synthetic-inbox-id","displayName":"Synthetic search","isHidden":false}
]}
~~~

This synthetic root response follows the shape in Learn Example 1: root-level folders share one synthetic root parent ID, and the search folder keeps Inbox as its parent. Learn does not show the corresponding `childFolders` response. The synthetic response below models the same search folder appearing in Inbox's child collection so the adapter can test reconciliation; it does not claim that every tenant publishes the record twice.

~~~
GET /v1.0/me/mailFolders/synthetic-inbox-id/childFolders?includeHiddenFolders=true

HTTP/1.1 200 OK
Content-Type: application/json

{"value":[
  {"@odata.type":"#microsoft.graph.mailSearchFolder","id":"synthetic-search-id","parentFolderId":"synthetic-inbox-id","displayName":"Synthetic search","isHidden":false}
]}
~~~

Recursively page `childFolders` for every unique folder entry, including hidden and search folders. In this fixture, the synthetic sibling and search-folder child collections return empty pages. Follow every `@odata.nextLink` as an opaque URL through the configured authority validator. Do not add or rewrite query parameters on a continuation URL. Apply the Graph page-count and response-byte limits to the whole traversal. The complete fixture produces three entries: Inbox and the synthetic sibling have no parent, while the search folder occurs once with Inbox as its parent. Return no snapshot until every page and child collection completes.

Reject repeated links, malformed or missing required fields, parent mismatches, unresolved parents, invalid ancestry, and incomplete walks. Microsoft Learn's collection response includes an unannotated base folder and an explicit `#microsoft.graph.mailSearchFolder`. Treat an absent `@odata.type` as `OrdinaryMailFolder` only as an inference from the base collection type and Learn examples. Map explicit `#microsoft.graph.mailFolder` to `OrdinaryMailFolder`, `#microsoft.graph.mailSearchFolder` to `SearchFolder`, and every other string type to `Unsupported`. A present but null or non-string annotation is malformed and invalidates the response.

#### Create

Root request:

~~~
POST /v1.0/me/mailFolders
Content-Type: application/json

{"displayName":"Projects"}
~~~

Child request:

~~~
POST /v1.0/me/mailFolders/synthetic-parent-id/childFolders
Content-Type: application/json

{"displayName":"Projects"}
~~~

Microsoft's root Create page says 201 Created in both its response text and example. Confirm root creation only on 201. The child Create page says 201 Created in its response text but shows 200 OK in its example. Confirm child creation on either 200 or 201, because both appear on that operation page. The documentation does not establish which status a tenant returns.

Microsoft's [Graph error response documentation](https://learn.microsoft.com/en-us/graph/errors), read 2026-11-21, defines 401 as missing or invalid authentication information and 403 as access denied. It does not establish whether either response proves that Graph left a dispatched Create unchanged. Treat a dispatched 401 or 403 as `MailOperationError::FolderWriteOutcomeUnknown`. The application returns `OutcomeUnknownNeedsSync`. Do not replay Create. Require a successful full account sync before the user can start another write action.

For either request, require a non-empty `id` and the exact `displayName`. For child creation, also require the requested `parentFolderId`. Map any other dispatched status, a missing or mismatched body, or transport uncertainty to `MailOperationError::FolderWriteOutcomeUnknown`. Do not pass a dispatched 401 or 403 through generic `map_mail_result` as `SignInRequired` or `AccessDenied` before preserving the unknown result (`crates/providers/microsoft-graph/src/provider/mail.rs:349-379`).

Keep access-token invalidation separate from the write outcome. Follow the folder-read batch pattern:

- The response handler returns `GraphError::FolderReadBatchOutcomeUnknownInvalidateAccessToken` for 401 or 403 (`crates/providers/microsoft-graph/src/transport/response.rs:226-235`).
- The wire handler records uncertainty and carries token invalidation in a separate progress flag (`crates/providers/microsoft-graph/src/wire/mark_folder_read.rs:97-100`).
- The provider invalidates the token after it collects the report (`crates/providers/microsoft-graph/src/provider/mail.rs:183-204`).
- The session invalidates only the matching current token (`crates/providers/microsoft-graph/src/provider/session.rs:119-136`).

ADR 0068's HTTP 401 pre-dispatch rule describes the EWS transport. It does not establish Graph behavior (`docs/decisions/0068-allow-ews-mail-writes-under-one-safety-contract.md:22,103-117`). Root parent is established by the next full sync.

Example root response:

~~~
HTTP/1.1 201 Created
Content-Type: application/json

{"id":"synthetic-created-folder-id","displayName":"Projects"}
~~~

#### Rename

~~~
PATCH /v1.0/me/mailFolders/synthetic-folder-id
Content-Type: application/json

{"displayName":"Projects"}
~~~

Require 200 OK and a mailFolder body with a valid non-empty `id`, the requested `displayName`, and a valid `parentFolderId` equal to the expected parent passed from the second snapshot. For a folder directly under mailbox root, compare with the retained `mailbox_root` reference; do not hard-code a Graph root value. Any missing, malformed, or mismatched field is `FolderWriteOutcomeUnknown`. Never retry; the full account sync reconciles the result. The returned `id` is authoritative. Microsoft documents `displayName` as writable and shows `parentFolderId` in the response, but does not establish ID stability or live-host parent behavior.

~~~
HTTP/1.1 200 OK
Content-Type: application/json

{"id":"synthetic-folder-id","displayName":"Projects","parentFolderId":"synthetic-parent-id"}
~~~

#### Move

~~~
POST /v1.0/me/mailFolders/synthetic-folder-id/move
Content-Type: application/json

{"destinationId":"synthetic-destination-id"}
~~~

Require 200 OK and a mailFolder with non-empty id and parentFolderId equal to destination. Treat the returned ID as authoritative even if it differs from the source. Full sync reconciles descendants and messages.

~~~
HTTP/1.1 200 OK
Content-Type: application/json

{"id":"synthetic-moved-folder-id","displayName":"Projects","parentFolderId":"synthetic-destination-id"}
~~~

#### Delete

~~~
DELETE /v1.0/me/mailFolders/synthetic-folder-id
~~~

Before dispatch, use the fresh raw hierarchy to confirm that the target and every descendant are base mailFolder entries. Refuse without a DELETE if any entry is a mailSearchFolder or has an unsupported/unknown derived type. Microsoft documents that this endpoint can delete a mailSearchFolder, but it does not establish that deleting one affects only the virtual folder or its search results; this design does not allow that operation.

Microsoft documents 204 No Content. It has no body or ID. Confirm only endpoint-level folder deletion; do not infer descendant, message, or recovery effects. Then require full account sync.

~~~
HTTP/1.1 204 No Content
~~~

#### Empty direct messages

Before requesting messages, require the fresh raw hierarchy to identify the target as the base mailFolder type. Refuse a mailSearchFolder or unsupported/unknown derived type before listing messages. A mailSearchFolder is virtual and returns matching messages, which may come from its configured source folders; deleting those results cannot be described as removing only messages physically contained by the selected folder. Child folders remain preserved and are not part of this target-type check.

First enumerate every page:

~~~
GET /v1.0/me/mailFolders/synthetic-folder-id/messages?$select=id,isRead,isReadReceiptRequested
~~~

Follow each @odata.nextLink until absent. Every item must have a non-empty ID and explicit state. Malformed/incomplete enumeration prevents all deletes. This is provider-side inventory outside the 90-day cache. Conservatively refuse an unread message whose receipt-request state is true or missing until a Graph tenant check confirms safe behavior.

Delete each message through JSON batching at POST /v1.0/$batch. A batch has at most 20 unique request IDs:

~~~
POST /v1.0/$batch
Accept: application/json
Content-Type: application/json

{"requests":[
  {"id":"delete-1","method":"DELETE","url":"/me/mailFolders/synthetic-folder-id/messages/synthetic-message-id"},
  {"id":"delete-2","method":"DELETE","url":"/me/mailFolders/synthetic-folder-id/messages/synthetic-message-id-2"}
]}
~~~

Responses may be reordered. In this example delete-1 is confirmed and delete-2 is uncertain; the client stops before the next batch:

~~~
HTTP/1.1 200 OK
Content-Type: application/json

{"responses":[
  {"id":"delete-2","status":429,"headers":{"Retry-After":"10"},"body":{"error":{"code":"TooManyRequests"}}},
  {"id":"delete-1","status":204}
]}
~~~

Require one matching response for each request ID and status 204 for each confirmed deletion. Responses may be reordered; batch-level 200 is not enough. A 429 response identifies a failed subrequest, but the documentation does not establish that no server-side effect occurred, so classify it as uncertain. A missing/duplicate response, malformed body, any other non-204 status, or lost transport is also uncertain for that item. Stop before another batch; retain confirmed and unresolved counts; never replay. DELETE has no response ID. Full account sync reconciles the current provider-visible folder and message state. The design makes no claim about whether a deleted message appears in Deleted Items; confirm that on a Graph tenant. Children stay in place.

Do not offer Empty for Deleted Items. Emptying Inbox, Sent Items, Drafts, Junk Email, or Archive remains allowed after confirmation because #500 prohibits rename/move/delete of well-known folders and #501 alone owns emptying Deleted Items.

#### Future destructive message inventory

G-H1 returns the fresh provider-neutral folder snapshot. D-F1 and the later destructive provider units may use it only after owner acceptance. They must still enumerate every direct message page in each affected folder. Do not treat folder counts as an inventory. Request only ID and the properties needed by the receipt guard; absent required values fail closed.

Enumerate every direct message page in each affected folder. Request only ID and the properties needed by the receipt guard; absent required values fail closed.

~~~
GET /v1.0/me/mailFolders/synthetic-folder-1/messages?$select=id,isRead,isReadReceiptRequested&$top=2

HTTP/1.1 200 OK
Content-Type: application/json

{"value":[
  {"id":"synthetic-message-1","isRead":false,"isReadReceiptRequested":false},
  {"id":"synthetic-message-2","isRead":true}
],"@odata.nextLink":"https://graph.example.test/v1.0/me/mailFolders/synthetic-folder-1/messages?$select=id,isRead,isReadReceiptRequested&$skiptoken=synthetic-message-page-2"}
~~~

The unread item is eligible only because its receipt state is explicitly false; the read item does not need that property. On later pages, retain the original operation's required selected fields as represented by the returned link. Never fetch or log message content.

### EWS requests and pinned types

Cargo.lock pins ews 0.1.2 under ~/.cargo/registry/src/index.crates.io-1949cf8c6b5b557f/ews-0.1.2/src/types/.

- create_folder.rs:12-18 defines CreateFolder with parent_folder_id and folders; FolderResponseMessage contains the returned folders.
- update_folder.rs:18-38 defines SetFolderField, FolderChange(s), and UpdateFolder; UpdateFolderResponseMessage contains Folders.
- move_folder.rs:12-19 defines MoveFolder over CopyMoveFolderData; the typed response contains folders.
- delete_folder.rs:12-30 and empty_folder.rs:12-35 define the requests and typed empty response messages.
- sync_folder_hierarchy.rs:18-33,40-47 supports full descendant enumeration with no SyncState and paginated state.
- find_item.rs:12-40,47-79 supports Shallow and Associated traversal, ItemShape, and the RootFolder paging response; common.rs:1268-1348 defines IndexedPageItemView and BasePoint.
- common.rs:35-55 defines ItemShape with item additional properties; common.rs:57-131 defines PathToElement; common.rs:141 onward defines ExtendedFieldURI. These request types do not add `AdditionalProperties` to FolderShape. common.rs:305-363 provides distinguished and concrete folder IDs; common.rs:388-392 provides DeleteType; common.rs:430-580 provides folder variants; common.rs:593-605 provides RealItem; common.rs:812-830 contains IsReadReceiptRequested and IsRead.
- `FolderShape` at common.rs:26-29 exposes only `base_shape`; it has no `AdditionalProperties` field. Do not claim the pinned request type can set this field. The response `Folder` variants already carry `FolderClass` and `ExtendedProperty` at common.rs:427-568, and `SyncFolderHierarchy` carries the returned state and last-page flag at sync_folder_hierarchy.rs:18-52.
- FindFolder is absent from ews 0.1.2 but unnecessary here. Existing provider already uses SyncFolderHierarchy (crates/providers/exchange-ews/src/provider/mail.rs:471-524). Destructive preflight must retain all folder IDs and classes; the ordinary mapper deliberately drops non-mail types (provider/mail.rs:540-585).
- The application already has a custom read-request path. `ReadRequest::rewrite` accepts only a request initially built from a sealed `ReadOperation` (crates/providers/exchange-ews/src/transport/read_operation.rs:21-56), and `execute_xml_read` sends that request through the read transport (crates/providers/exchange-ews/src/transport.rs:323-341). The calendar recovery adapter uses a namespace-aware `quick-xml` rewriter on this path (crates/providers/exchange-ews/src/provider/calendar/recovery.rs:43-75). E-H1 can use an adapter-local rewriter that adds only the required `AdditionalProperties` element to the serialized `SyncFolderHierarchy` request, checks that the operation and folder shape remain intact, and then calls `execute_xml_read`. A fixture must assert the exact SOAP request and that no other operation reaches the read path. Keep the pinned dependency unchanged.
- The response types needed for hierarchy paging and classification exist. The missing request field requires the custom adapter-local SOAP rewrite above; no direct FindFolder request or dependency change is proposed.

#### Fresh folder hierarchy read (E-H1)

E-H1 implements the read-only EWS adapter for `FolderHierarchySnapshot`. It does not add or change a capability. Keep the response `Folder` variant, `FolderClass`, and hidden property in the adapter until each entry has a provider-neutral kind. The current ordinary mapper filters non-mail classes and may project an IPF.Note `SearchFolder` to `MailFolder` (`crates/providers/exchange-ews/src/provider/mail.rs:539-611`); the new adapter must not call that mapper.

The initial `SyncFolderHierarchy` request starts at distinguished `msgfolderroot` with no `SyncState`. Use `BaseShape=AllProperties` so the response includes `ParentFolderId` and `FolderClass`, then request the exact `PidTagAttributeHidden` extended property. Microsoft Learn defines this tag as `0x10F4`, Boolean, allows `AdditionalProperties` in the `FolderShape` used by `SyncFolderHierarchy`, and does not list `ParentFolderId` or `FolderClass` among `BaseShape=Default` properties. The pinned crate cannot serialize the extra field, so the EWS adapter rewrites only the serialized read request as described above.

~~~
<soap:Envelope xmlns:soap="http://schemas.xmlsoap.org/soap/envelope/"
               xmlns:m="http://schemas.microsoft.com/exchange/services/2006/messages"
               xmlns:t="http://schemas.microsoft.com/exchange/services/2006/types">
  <soap:Header>
    <t:RequestServerVersion Version="Exchange2013_SP1"/>
  </soap:Header>
  <soap:Body>
    <m:SyncFolderHierarchy>
      <m:FolderShape>
        <t:BaseShape>AllProperties</t:BaseShape>
        <t:AdditionalProperties>
          <t:ExtendedFieldURI PropertyTag="0x10F4" PropertyType="Boolean"/>
        </t:AdditionalProperties>
      </m:FolderShape>
      <m:SyncFolderId><t:DistinguishedFolderId Id="msgfolderroot"/></m:SyncFolderId>
    </m:SyncFolderHierarchy>
  </soap:Body>
</soap:Envelope>
~~~

There is no `SyncState` element in the first request. Require one successful response message with `NoError`, a non-empty new `SyncState`, a Boolean `IncludesLastFolderInRange`, and complete folder changes. Continue with the same request and the returned state until the response says `IncludesLastFolderInRange=true`:

~~~
<m:SyncFolderHierarchy>
  <m:FolderShape>
    <t:BaseShape>AllProperties</t:BaseShape>
    <t:AdditionalProperties>
      <t:ExtendedFieldURI PropertyTag="0x10F4" PropertyType="Boolean"/>
    </t:AdditionalProperties>
  </m:FolderShape>
  <m:SyncFolderId><t:DistinguishedFolderId Id="msgfolderroot"/></m:SyncFolderId>
  <m:SyncState>synthetic-hierarchy-state-1</m:SyncState>
</m:SyncFolderHierarchy>
~~~

Response excerpt:

~~~
<m:SyncFolderHierarchyResponse xmlns:m="http://schemas.microsoft.com/exchange/services/2006/messages"
                               xmlns:t="http://schemas.microsoft.com/exchange/services/2006/types">
  <m:ResponseMessages>
    <m:SyncFolderHierarchyResponseMessage ResponseClass="Success">
      <m:ResponseCode>NoError</m:ResponseCode>
      <m:SyncState>synthetic-hierarchy-state-1</m:SyncState>
      <m:IncludesLastFolderInRange>false</m:IncludesLastFolderInRange>
      <m:Changes>
        <t:Create><t:Folder>
          <t:FolderId Id="synthetic-folder-id"/>
          <t:ParentFolderId Id="synthetic-root-id"/>
          <t:FolderClass>IPF.Note</t:FolderClass>
          <t:DisplayName>Synthetic folder</t:DisplayName>
          <t:ExtendedProperty>
            <t:ExtendedFieldURI PropertyTag="0x10F4" PropertyType="Boolean"/>
            <t:Value>false</t:Value>
          </t:ExtendedProperty>
        </t:Folder></t:Create>
      </m:Changes>
    </m:SyncFolderHierarchyResponseMessage>
  </m:ResponseMessages>
</m:SyncFolderHierarchyResponse>
~~~

For each entry, require a non-empty folder ID, a parent ID, and exactly one well-formed Boolean value for the requested property tag. The single parent ID outside the returned folder IDs is the `msgfolderroot` parent from this complete hierarchy request and maps to `None`; every other parent must resolve to a folder in the same snapshot and account. Reject a second external parent ID, a duplicate ID, a cycle, or a child whose parent is absent. Map `Folder::Folder` with exact class `IPF.Note` to `OrdinaryMailFolder`; map `Folder::SearchFolder` to `SearchFolder`; map every other variant, missing class, or other class to `Unsupported`. The hidden property sets `hidden`. Missing or malformed hidden-property data invalidates the response; no safe default is established.

Accumulate all pages in memory and return only after `IncludesLastFolderInRange=true`. Reject warning/error responses, repeated or oversized SyncState values, malformed changes, missing IDs/parents, duplicate IDs, invalid ancestry, or a page/folder/response-byte limit. The existing provider uses 100 pages, 10,000 folders, 32 MiB of hierarchy responses, and a 128 KiB SyncState limit (`crates/providers/exchange-ews/src/provider/mail.rs:49-53,471-524`). E-H1 keeps bounded work and adds synthetic SOAP fixtures for the request and every result kind. No SOAP request is sent to a live host in this design PR.

#### Future destructive item inventory

After owner acceptance, destructive EWS preflight uses the same fresh provider-neutral snapshot. Before `DeleteFolder`, require every folder in the target subtree to be an ordinary supported mail folder. Before `EmptyFolder`, require the target to be ordinary. Refuse unsupported, search, hidden, or incomplete hierarchy before `FindItem` or a folder write. The #500 issue comment remains the receipt-safety constraint for this later work; EWS Delete and Empty must keep ADR 0068's fresh receipt checks and stay in D-F1/later destructive units.

For each affected folder, run FindItem twice, once with `Traversal="Shallow"` for normal items and once with `Traversal="Associated"` for associated items. Page each traversal from Offset 0, then use the returned IndexedPagingOffset. Continue until IncludesLastItemInRange is true; a non-terminal response without a strictly advancing offset refuses. Include only ItemId, IsRead, and IsReadReceiptRequested. Every returned object must deserialize as `RealItem::Message`.

First-page request (repeat with `Traversal="Associated"`):

~~~
<m:FindItem xmlns:m="http://schemas.microsoft.com/exchange/services/2006/messages"
            xmlns:t="http://schemas.microsoft.com/exchange/services/2006/types"
            Traversal="Shallow">
  <m:ItemShape><t:BaseShape>IdOnly</t:BaseShape><t:AdditionalProperties>
    <t:FieldURI FieldURI="message:IsRead"/>
    <t:FieldURI FieldURI="message:IsReadReceiptRequested"/>
  </t:AdditionalProperties></m:ItemShape>
  <m:IndexedPageItemView MaxEntriesReturned="1" BasePoint="Beginning" Offset="0"/>
  <m:ParentFolderIds><t:FolderId Id="synthetic-folder-id"/></m:ParentFolderIds>
</m:FindItem>
~~~

Response excerpt (one returned message):

~~~
<m:FindItemResponse xmlns:m="http://schemas.microsoft.com/exchange/services/2006/messages"
                    xmlns:t="http://schemas.microsoft.com/exchange/services/2006/types">
  <m:ResponseMessages><m:FindItemResponseMessage ResponseClass="Success">
    <m:ResponseCode>NoError</m:ResponseCode>
    <m:RootFolder TotalItemsInView="2" IndexedPagingOffset="1" IncludesLastItemInRange="false">
      <t:Items><t:Message>
        <t:ItemId Id="synthetic-message-id"/>
        <t:IsRead>false</t:IsRead>
        <t:IsReadReceiptRequested>false</t:IsReadReceiptRequested>
      </t:Message></t:Items>
    </m:RootFolder>
  </m:FindItemResponseMessage></m:ResponseMessages>
</m:FindItemResponse>
~~~

The next request uses `Offset="1"`; repeat independently for Associated traversal. Accept only one exact Success/NoError response per page. A read message may omit IsReadReceiptRequested. An unread message must include the property with false; true or missing returns ReadReceiptRisk. Missing ID or IsRead, a non-Message item, a page gap, or incomplete terminal state refuses the folder operation.

#### Create

~~~
<m:CreateFolder xmlns:m="http://schemas.microsoft.com/exchange/services/2006/messages"
                xmlns:t="http://schemas.microsoft.com/exchange/services/2006/types">
  <m:ParentFolderId><t:FolderId Id="synthetic-parent-id"/></m:ParentFolderId>
  <m:Folders>
    <t:Folder><t:FolderClass>IPF.Note</t:FolderClass><t:DisplayName>Projects</t:DisplayName></t:Folder>
  </m:Folders>
</m:CreateFolder>
~~~

For root, use distinguished msgfolderroot. Confirm one Success/NoError response and exactly one Folder::Folder with a non-empty returned ID.

Microsoft Learn's [CreateFolder success example](https://learn.microsoft.com/en-us/exchange/client-developer/web-service-reference/createfolder-operation) returns `FolderId` and omits `ParentFolderId`. The [Folder type](https://learn.microsoft.com/en-us/exchange/client-developer/web-service-reference/folder) lists `ParentFolderId` as a child field but does not say whether CreateFolder responses include it. The design infers from the success example that omission is acceptable. If a child response includes `ParentFolderId`, require it to equal the requested parent ID. A root response with `ParentFolderId` cannot be compared with distinguished `msgfolderroot`, so treat it as an unknown outcome. The E-C1 adapter implements this inference by accepting omission, validating a returned child parent, and mapping a returned root parent to unknown (`crates/providers/exchange-ews/src/provider/mail/create_folder.rs:131-152,181-187`). Verify actual root and child placement through a full hierarchy sync. Do not retry an uncertain Create until a successful account sync reconciles whether the folder exists. See Unverified statement 21 and Exchange host check 5.

~~~
<m:CreateFolderResponse xmlns:m="http://schemas.microsoft.com/exchange/services/2006/messages"
                         xmlns:t="http://schemas.microsoft.com/exchange/services/2006/types">
  <m:ResponseMessages>
    <m:CreateFolderResponseMessage ResponseClass="Success">
      <m:ResponseCode>NoError</m:ResponseCode>
      <m:Folders><t:Folder><t:FolderId Id="synthetic-created-folder-id"/></t:Folder></m:Folders>
    </m:CreateFolderResponseMessage>
  </m:ResponseMessages>
</m:CreateFolderResponse>
~~~

#### Rename

~~~
<m:UpdateFolder xmlns:m="http://schemas.microsoft.com/exchange/services/2006/messages"
                xmlns:t="http://schemas.microsoft.com/exchange/services/2006/types">
  <m:FolderChanges><t:FolderChange><t:FolderId Id="synthetic-folder-id"/>
    <t:Updates><t:SetFolderField><t:FieldURI FieldURI="folder:DisplayName"/>
      <t:Folder><t:DisplayName>Projects</t:DisplayName></t:Folder>
    </t:SetFolderField></t:Updates>
  </t:FolderChange></m:FolderChanges>
</m:UpdateFolder>
~~~

Confirm one Success/NoError and exactly one returned folder with non-empty ID. Use the ID as authoritative. Any warning, response count mismatch, missing ID, or parse disagreement is not confirmation.

The provider port also receives the expected parent from F2. EWS's UpdateFolder response contract above returns only the folder ID, so E-R1 validates that response contract and does not claim to compare a parent field.

~~~
<m:UpdateFolderResponse xmlns:m="http://schemas.microsoft.com/exchange/services/2006/messages"
                        xmlns:t="http://schemas.microsoft.com/exchange/services/2006/types">
  <m:ResponseMessages>
    <m:UpdateFolderResponseMessage ResponseClass="Success">
      <m:ResponseCode>NoError</m:ResponseCode>
      <m:Folders><t:Folder><t:FolderId Id="synthetic-folder-id"/></t:Folder></m:Folders>
    </m:UpdateFolderResponseMessage>
  </m:ResponseMessages>
</m:UpdateFolderResponse>
~~~

#### Move

~~~
<m:MoveFolder xmlns:m="http://schemas.microsoft.com/exchange/services/2006/messages"
              xmlns:t="http://schemas.microsoft.com/exchange/services/2006/types">
  <m:ToFolderId><t:FolderId Id="synthetic-destination-id"/></m:ToFolderId>
  <m:FolderIds><t:FolderId Id="synthetic-folder-id"/></m:FolderIds>
</m:MoveFolder>
~~~

Confirm one Success/NoError and exactly one returned folder with a non-empty ID. Full hierarchy sync establishes final parent and descendant IDs.

~~~
<m:MoveFolderResponse xmlns:m="http://schemas.microsoft.com/exchange/services/2006/messages"
                      xmlns:t="http://schemas.microsoft.com/exchange/services/2006/types">
  <m:ResponseMessages>
    <m:MoveFolderResponseMessage ResponseClass="Success">
      <m:ResponseCode>NoError</m:ResponseCode>
      <m:Folders><t:Folder><t:FolderId Id="synthetic-moved-folder-id"/></t:Folder></m:Folders>
    </m:MoveFolderResponseMessage>
  </m:ResponseMessages>
</m:MoveFolderResponse>
~~~

#### Delete

Before FindItem receipt preflight or DeleteFolder dispatch, inspect the complete fresh raw target subtree. Refuse if the target or any descendant is SearchFolder, an unsupported Folder variant, or has a missing/unsupported/unknown FolderClass. A DeleteFolder request is never sent for a subtree whose folder types are ambiguous.

~~~
<m:DeleteFolder xmlns:m="http://schemas.microsoft.com/exchange/services/2006/messages"
                xmlns:t="http://schemas.microsoft.com/exchange/services/2006/types"
                DeleteType="MoveToDeletedItems">
  <m:FolderIds><t:FolderId Id="synthetic-folder-id"/></m:FolderIds>
</m:DeleteFolder>
~~~

Never serialize HardDelete. The typed DeleteFolderResponseMessage has no folder ID. Success/NoError confirms only the folder-level operation. A dispatched error, warning, response mismatch, or transport failure is uncertain for the subtree; do not retry.

~~~
<m:DeleteFolderResponse xmlns:m="http://schemas.microsoft.com/exchange/services/2006/messages">
  <m:ResponseMessages>
    <m:DeleteFolderResponseMessage ResponseClass="Success">
      <m:ResponseCode>NoError</m:ResponseCode>
    </m:DeleteFolderResponseMessage>
  </m:ResponseMessages>
</m:DeleteFolderResponse>
~~~

#### Empty direct messages

Before FindItem receipt preflight, require the fresh raw target to be Folder::Folder with the supported IPF.Note class. Refuse a SearchFolder or unsupported/unknown variant/class before enumerating items. Then, using that same fresh hierarchy, enumerate every affected item page. For the target folder use FindItem with Traversal=Shallow and Traversal=Associated, ItemShape IdOnly plus message:IsRead and message:IsReadReceiptRequested, IndexedPageItemView with a bounded page size, Beginning base point, and increasing Offset, and that folder's ParentFolderIds. Continue until IncludesLastItemInRange=Some(true). Missing paging state, repeated offset, missing ID/property, resource limit, unsupported folder class, or any item except RealItem::Message refuses before the write. An unread message is eligible only when IsReadReceiptRequested is explicitly false. True or missing returns ReadReceiptRisk.

~~~
<m:EmptyFolder xmlns:m="http://schemas.microsoft.com/exchange/services/2006/messages"
               xmlns:t="http://schemas.microsoft.com/exchange/services/2006/types"
               DeleteType="MoveToDeletedItems"
               DeleteSubFolders="false">
  <m:FolderIds><t:FolderId Id="synthetic-folder-id"/></m:FolderIds>
</m:EmptyFolder>
~~~

The response has no item IDs. Only one exact Success/NoError confirms the folder-level call, not a per-item list. Any dispatched non-success or response anomaly is uncertain for the whole folder. Never retry; leave account sync required.

~~~
<m:EmptyFolderResponse xmlns:m="http://schemas.microsoft.com/exchange/services/2006/messages">
  <m:ResponseMessages>
    <m:EmptyFolderResponseMessage ResponseClass="Success">
      <m:ResponseCode>NoError</m:ResponseCode>
    </m:EmptyFolderResponseMessage>
  </m:ResponseMessages>
</m:EmptyFolderResponse>
~~~

### Outcomes and recovery

| Operation | Provider | Confirmed | Failed | Uncertain or partial | Marker/cache action |
| --- | --- | --- | --- | --- | --- |
| Create | Graph | Root: 201 with non-empty ID and exact name. Child: 200 or 201 with non-empty ID, exact name, and requested parent ID. | Proven before dispatch only | Any other dispatched status, including 401 or 403; missing or mismatched body; transport uncertainty | No optimistic cache write; return `FolderWriteOutcomeUnknown` and `OutcomeUnknownNeedsSync`; signal token invalidation separately for 401 or 403; require full account sync before another write; no replay |
| Create | EWS | One Success/NoError and one returned folder ID, with typed/raw counts agreeing; a present child `ParentFolderId` matches the requested parent, and a root response has no `ParentFolderId` | One matching Error response and raw code with no returned folder | Warning, count/parse disagreement, missing/extra response or ID, mismatched present child parent, any root `ParentFolderId`, or transport loss | No optimistic cache write; require full account sync; no replay |
| Rename | Graph | 200 with exact folder body/name | Proven before dispatch only | Missing/mismatched response or ambiguous post-dispatch result | No optimistic cache write; require full account sync; no replay |
| Rename | EWS | One Success/NoError and one returned folder ID, with typed/raw counts agreeing | One valid single matching typed/raw Error with a non-NoError code and no returned folder; only the three throttle forms recognized by ADR 0068 point 4 are additionally Failed | Warning, count/parse disagreement, missing/extra response or ID, malformed or ambiguous post-dispatch response, an unrecognized post-dispatch HTTP status, or transport loss | No optimistic cache write. A Failed result permits a new user-initiated attempt; an Unknown result requires full account sync. One request per attempt; never replay |
| Move | Graph | 200, non-empty returned ID, requested parent | Proven before dispatch only | Missing/mismatched response or ambiguous post-dispatch result | Returned ID is authoritative; require full account sync; no replay |
| Move | EWS | One Success/NoError and one returned folder ID, with typed/raw counts agreeing | One matching Error response and raw code with no returned folder | Warning, count/parse disagreement, missing/extra response or ID, or transport loss | Returned ID is authoritative; require full account sync; no replay |
| Delete | Graph | 204 confirms endpoint-level deletion only | Proven before dispatch only | Any other or lost response leaves folder/content status uncertain | No optimistic cache write; require full account sync; no replay |
| Delete | EWS | One exact Success/NoError confirms the folder-level operation only | Proven before dispatch only | Any dispatched error, warning, mismatch, or transport loss leaves the whole subtree uncertain | No per-message count; require full account sync; no replay |
| Empty | Graph | Each message has a matching 204 subresponse | Preflight rejection before dispatch only | 429, any other non-204 status, malformed/missing response, or lost request is uncertain for that item | Keep confirmed/uncertain counts; stop later batches; require full account sync; no replay |
| Empty | EWS | One exact Success/NoError confirms the folder-level operation only | Proven before dispatch only | Any dispatched non-success or response mismatch leaves the whole folder uncertain | No per-message count; require full account sync; no replay |

For Graph Create, root success requires 201. Child success accepts 200 or 201 because Microsoft Learn lists both on the child-operation page. Both require the exact identity fields above. A response that does not meet its operation's contract is uncertain unless it is proven to precede dispatch. For Graph Rename, Move, and Delete, the design requires the exact documented success status and response checks. For EWS Create, Rename, and Move, ADR 0068 point 3 classifies a response as Failed only when exactly one valid typed Error response has a matching raw non-NoError code and no returned folder.

For Rename, ADR 0068 point 4 additionally classifies only its three recognized throttle forms as Failed: HTTP 500 with `ErrorServerBusy`, HTTP 503, and schema-based HTTP 200 with `ErrorInternalServerError`, with or without an inner `ErrorServerBusy`. No other HTTP status or post-dispatch transport failure becomes Failed by this rule. Microsoft Learn identifies these throttle forms but does not establish whether a throttled write was processed. This is the accepted outcome rule in [ADR 0068, points 3–4](../../decisions/0068-allow-ews-mail-writes-under-one-safety-contract.md), not a claim about server-side effects. Because setting the same requested display name is idempotent under D14, a Failed Rename lets the user start a new attempt without syncing first. The provider sends once per attempt and never automatically retries or replays a Rename request. After an Unknown result, a new user action may start another attempt only after a successful full account sync. A warning, malformed response, typed/raw disagreement, transport loss, or other ambiguous post-dispatch result stays Unknown.

This differs from non-idempotent Create: its adapter excludes `ErrorServerBusy` and `ErrorInternalServerError` from definitive rejection (`crates/providers/exchange-ews/src/provider/mail/create_folder.rs:271-279,323-327`). The point 12 exception for folder-wide EWS Delete/Empty treats every dispatched non-success as uncertain. A successful response never proves receipt behavior. A full account sync is the only cache reconciliation path.

### EWS receipt preflight and item allowlist

The binding issue comment extends ADR 0068 point 10 to folder removal. Delete affects the target and descendants; Empty affects only direct contents and preserves children.

- Start SyncFolderHierarchy at msgfolderroot with SyncState=None. Keep all folder IDs, parents, and classes, including non-mail types; do not use the 90-day cache or ordinary MailFolder mapper as full inventory.
- Run FindItem over every affected folder with both Shallow and Associated traversals and every indexed page. Any incomplete page, unresolved folder class, malformed hierarchy, unsupported item, or resource limit refuses before dispatch.
- Each returned item must be RealItem::Message per the T0 allowlist. A meeting request, response, cancellation, meeting message, or any other type returns UnsupportedItemKind.
- Require IsRead. Read messages proceed regardless of receipt flag. An unread item proceeds only when IsReadReceiptRequested is false. True or missing returns ReadReceiptRisk before any folder write.
- Run this fresh check under the account reservation immediately before dispatch. The cache cannot establish the full affected set. Another client can change items between preflight and operation; EWS has no conditional folder-wide write tied to the inventory.
- It remains unverified that FindItem covers every object DeleteFolder or EmptyFolder can affect, especially associated items and changes during preflight. If the Exchange host reveals an omitted item class or unsafe race, these operations stay unimplementable until a safe path exists.

### User experience

- Put commands in the folder navigation context and gate each by its exact MailAction. No inert interactive-looking controls.
- Create uses a name field and parent picker. Rename begins with the current name. Move loads destinations through the application query from one complete fresh hierarchy, excludes the source and descendants, and uses cached rows only for labels after exact-reference and parent agreement. Show a loading state while querying, an explanation when no destinations remain, and a safe error with no submit action when the query fails. The picker remains keyboard and pointer accessible and restores focus to the invoking folder.
- All dialogs are keyboard accessible, show focus, support Escape, restore focus to the invoking folder, disable submit while pending, and preserve user-entered names on error. No provider response text appears.
- Create/Rename/Move show progress and refresh the full account tree. While Rename is pending, its close action says “Close”; closing the dialog with that action or Escape does not cancel the dispatched request. The mail view keeps safe completion, definite failure, and unknown outcome feedback accessible after dismissal. If refresh fails: “The folder change was accepted, but the folder list could not be refreshed. Sync before changing folders again.”
- Delete confirmation names the folder and warns its contents/descendants may be removed from the current tree and recovery is not guaranteed. Example: “Delete ‘Projects’ and everything inside it? This may be permanent.” Buttons: Cancel and Delete folder.
- Empty confirmation names the folder and says direct messages are removed while child folders stay. Example: “Empty ‘Projects’? Its messages will be removed. Child folders will stay.” Buttons: Cancel and Empty folder.
- If fresh type preflight finds a search folder or unsupported/unknown type, do not show a destructive confirmation. Explain that the Empty target cannot be safely emptied, or that the Delete target or one of its descendants cannot be safely deleted.
- Partial or uncertain Empty says: “Some messages may have been removed. Sync before trying again.” Show confirmed progress only; no one-click retry.
- EWS receipt refusal explains that unread messages request a receipt or the server did not provide enough information. Marking a message read cannot make an unsupported item type safe.

### Reference behavior and differences

| Topic | References | Decision |
| --- | --- | --- |
| EWS create | Thunderbird uses IPF.Note and requires one returned ID (repos/thunderbird/rust/ews_xpcom/src/client/create_folder.rs:32-80). | Follow request shape; use checked ID and exact counts. |
| EWS rename | Thunderbird uses UpdateFolder with `folder:DisplayName` and `FolderId` without a ChangeKey (`repos/thunderbird/rust/ews_xpcom/src/client/update_folder.rs:35-68`). It returns unit to its caller and does not validate the returned folder identity. Its response parser returns a backoff continuation for ServerBusy response messages and faults (`repos/thunderbird/rust/ews_xpcom/src/response_parser.rs:73-83,105-118`); the operation sender waits and continues the send loop (`repos/thunderbird/rust/protocol_shared/src/operation_sender.rs:480-513`). Microsoft Learn's UpdateFolder request example sets `folder:DisplayName`; its success example includes a returned `FolderId` and `ChangeKey`, and says that ID represents the updated folder. The FolderId page says ChangeKey is optional (both read 2026-11-22). | Use the ID-only UpdateFolder request because ChangeKey is optional and Thunderbird uses no ChangeKey. Follow the stricter design/ADR response contract: one typed/raw agreeing Success/NoError, one returned folder, and one non-empty returned ID as authoritative. Microsoft Learn examples do not prove all-host cardinality or ParentFolderId presence; do not compare ParentFolderId. For this same-display-name idempotent Rename, recognized throttles follow ADR 0068 points 3–4: Failed, never automatically replayed, and a repeat remains user-initiated. Thunderbird retries throttled requests; Einfach Mail does not because Microsoft Learn does not establish whether the write was processed. No code or comments are copied. |
| EWS move | Thunderbird MoveFolder helper expects IDs stable (repos/thunderbird/rust/ews_xpcom/src/client/copy_move_operations/copy_move_folder.rs:119-140). | Do not assume stable IDs; returned ID is authoritative and full sync reconciles. |
| EWS erase | Thunderbird uses HardDelete and deletes children during Empty (repos/thunderbird/rust/ews_xpcom/src/client/erase_folder.rs:89-104). | Do not follow destructive settings: use MoveToDeletedItems and preserve child folders. |
| EWS hierarchy and hidden folders | Thunderbird starts SyncFolderHierarchy at `msgfolderroot`, passes each returned SyncState, and stops at IncludesLastFolderInRange (repos/thunderbird/rust/ews_xpcom/src/client/sync_folder_hierarchy.rs:52-75,123-130). It retains only Folder::Folder variants (same file:83-103). Microsoft Learn's hidden-folder example requests PidTagAttributeHidden as an extended property (https://learn.microsoft.com/en-us/exchange/client-developer/exchange-web-services/how-to-work-with-hidden-folders-by-using-ews-in-exchange). | Follow the paging and mail-root behavior. Keep and classify every EWS variant instead of copying Thunderbird's lossy projection. Request the hidden property in E-H1. |
| EWS distinguished root | The Microsoft Learn synchronization how-to uses distinguished `root` (https://learn.microsoft.com/en-us/exchange/client-developer/exchange-web-services/how-to-synchronize-folders-by-using-ews-in-exchange). Thunderbird selects `msgfolderroot` and explains that `root` includes calendars and contacts (repos/thunderbird/rust/ews_xpcom/src/client/sync_folder_hierarchy.rs:56-64). | Use `msgfolderroot` because Einfach Mail's hierarchy is mail-only. `root` covers the wider mailbox tree. |
| Graph hidden hierarchy | Thunderbird's generated root and child collection docs say hidden folders are excluded by default and use `includeHiddenFolders` to include them (repos/thunderbird/rust/ms_graph_tb/src/paths/me/mail_folders.rs:26; repos/thunderbird/rust/ms_graph_tb/src/paths/me/mail_folders/mail_folder_id/child_folders.rs:28). Wino adds `includehiddenfolders=true` to its initial folder delta request (repos/wino-mail/src/Wino.Core/Synchronizers/OutlookSynchronizer.cs:3201-3211) and maps `IsHidden` (repos/wino-mail/src/Wino.Core/Extensions/OutlookIntegratorExtensions.cs:19-30). | Use the owner's fresh recursive root/child contract and Graph v1.0 `includeHiddenFolders=true`. Wino uses delta synchronization, which does not supply this fresh recursive read contract. |
| Graph hierarchy typing | Microsoft Learn's root collection example includes an unannotated base mailFolder and an explicit `#microsoft.graph.mailSearchFolder` (https://learn.microsoft.com/en-us/graph/api/user-list-mailfolders?view=graph-rest-1.0). The existing WireFolder drops `@odata.type` (crates/providers/microsoft-graph/src/wire/mail.rs:436-462). | Preserve explicit annotations in G-H1. Treat a missing annotation as the base type only as an inference from the collection type and Learn examples. |
| EWS hierarchy typing | Pinned ews 0.1.2 has a distinct `Folder::SearchFolder` variant (common.rs:430-568). Thunderbird's hierarchy sync keeps only `Folder::Folder` variants (repos/thunderbird/rust/ews_xpcom/src/client/sync_folder_hierarchy.rs:83-103). | Preserve and classify every raw variant in E-H1. Thunderbird's projection does not prove that search folders are absent or safe. |
| Graph create/rename/move/delete | Thunderbird has each v1 operation; its move helper filters missing IDs (repos/thunderbird/rust/graph_xpcom/src/client/create_folder.rs:33-53, update_folder.rs:34-50, move_folder.rs:37-82, delete_folder.rs:32-55). | Follow v1.0 request routes but demand exact confirmation and sync recovery. |
| Graph folder Rename response | Microsoft Learn's Update mailfolder request sets `displayName` and its response example includes `id`, `displayName`, and `parentFolderId` (https://learn.microsoft.com/en-us/graph/api/mailfolder-update?view=graph-rest-1.0, read 2026-11-22). The `mailFolder` resource defines `parentFolderId` as the parent folder's unique ID (https://learn.microsoft.com/en-us/graph/api/resources/mailfolder?view=graph-rest-1.0, read 2026-11-22). Thunderbird sends `displayName` and ignores the response (`repos/thunderbird/rust/graph_xpcom/src/client/update_folder.rs:34-48`). Wino sends the same PATCH body and its generated builder returns a MailFolder model (`repos/wino-mail/src/Wino.Core/Synchronizers/OutlookSynchronizer.cs:3932-3942`; `repos/wino-mail/src/Wino.Core/Outlook/Generated/Me/MailFolders/Item/MailFolderItemRequestBuilder.cs:131-135`). | The clients do not validate the returned parent. Require it to match the parent from the second fresh snapshot, and use the returned ID as authoritative. This app-specific confirmation remains stricter than the clients. No code or comments are copied. |
| Graph Create status | Microsoft's [root Create page](https://learn.microsoft.com/en-us/graph/api/user-post-mailfolders?view=graph-rest-1.0) says 201 in its response text and example. Its [child Create page](https://learn.microsoft.com/en-us/graph/api/mailfolder-post-childfolders?view=graph-rest-1.0) says 201 in its response text but shows 200 in its example. Wino's generated root and child builders return `MailFolder` models (repos/wino-mail/src/Wino.Core/Outlook/Generated/Me/MailFolders/MailFoldersRequestBuilder.cs:97-109; repos/wino-mail/src/Wino.Core/Outlook/Generated/Me/MailFolders/Item/ChildFolders/ChildFoldersRequestBuilder.cs:97-109). The Go SDK root builder returns a parsed folder model (repos/msgraph-sdk-go/users/item_mail_folders_request_builder.go:120-137). io-msgraph parses a folder model and accepts any success status (repos/io-msgraph/src/v1/rest/users/mail_folders/create.rs:1-54; repos/io-msgraph/src/v1/send.rs:157-163,300-325). | Require 201 for root Create. Accept 200 or 201 for child Create only with the exact required body fields. The generated clients do not enforce status-specific contracts, and none resolves the Learn discrepancy or establishes a tenant's response. |
| Graph Create 401 or 403 | Microsoft Learn defines 401 as missing or invalid authentication information and 403 as access denied, but gives no Create side-effect guarantee (https://learn.microsoft.com/en-us/graph/errors, read 2026-11-21). Wino handles 401 or 403 as authentication attention in these synchronizer paths (repos/wino-mail/src/Wino.Core/Synchronizers/OutlookSynchronizer.cs:247-253; repos/wino-mail/src/Wino.Core/Synchronizers/Errors/Outlook/OutlookAuthenticationFailedHandler.cs:22-44). | Preserve an unknown Create outcome and signal token invalidation separately. Wino's authentication handling does not settle whether Create changed the folder tree. |
| Graph Empty | Thunderbird deletes child folders and messages (repos/thunderbird/rust/graph_xpcom/src/client/empty_folder.rs:38-79). Wino empties only MailsToDelete (repos/wino-mail/src/Wino.Core/Synchronizers/OutlookSynchronizer.cs:3944-3945). | Follow the narrower direct-message scope and preserve children. |
| Search-folder behavior | Graph folder listings include mailSearchFolder; the type is virtual, and the generic Delete endpoint accepts it. EWS SearchFolder is a separate element with SearchParameters. | The clients do not establish safe physical-content semantics. Reject search-folder targets and Delete subtrees containing them before writes. |
| Folder moves in Graph | Thunderbird implements Graph MoveFolder (repos/thunderbird/rust/graph_xpcom/src/client/move_folder.rs:37-82); no Wino folder move was found. | Follow Microsoft Graph v1.0 and Thunderbird behavior. |
| Move destination picker | The app owns cached `MailFolder` reads and fresh move preflight (`crates/application/src/account/session.rs:53-60`; `crates/application/src/mail/workflow/folder_management.rs:151-177,215-232`). Its native Create picker uses `MailFolder` in a searchable select (`apps/desktop/src/features/mail/view/folder_create.rs:97-110,157-165,197-209`). Wino's cited paths show analogous message-move UI only (`repos/wino-mail/src/Wino.Mail.WinUI/Dialogs/MoveMailDialog.xaml.cs:21-29`; `repos/wino-mail/src/Wino.Mail.WinUI/Views/Mail/MailListPage.xaml.cs:404-420`). | Return eligible destinations from an application-owned query over one fresh hierarchy, joined to exact cached labels. Do not pass the snapshot to GPUI or trust cached eligibility. Wino does not implement folder-move behavior in these paths. |

The 2026-11-20 owner sequencing decision under #500 is the scope source for this amendment. The #500 issue comment remains the receipt-safety constraint for future destructive work. No code or comments are copied from reference trees. Microsoft Learn is authoritative for requests; reference clients show observed behavior only.

### Unverified statements

No live provider run confirms these. Microsoft Learn sources for the existing folder-write design were read 2026-11-19. The Graph error response page and fresh hierarchy sources below were read 2026-11-21. Graph Update mailfolder and mailFolder property sources below were read 2026-11-22. EWS UpdateFolder and FolderId pages were read 2026-11-22.

1. Graph folder DELETE's effect on descendants/messages and whether folder or content is recoverable. The API documents 204 with no body.
2. Graph message DELETE's Deleted Items behavior and read-receipt behavior for unread messages.
3. Whether Graph list-messages plus all pages includes every item type that server deletion affects; mailFolder may contain other Outlook items.
4. Graph folder ID stability across move; always use returned IDs and full sync.
5. Whether Graph returns isRead and isReadReceiptRequested for every listed message.
6. Whether EWS SyncFolderHierarchy plus FindItem Shallow and Associated traversals enumerate every item DeleteFolder/EmptyFolder can remove.
7. Whether EWS MoveToDeletedItems behavior for DeleteFolder/EmptyFolder is consistent across supported Exchange builds and nested content.
8. Whether EWS EmptyFolder Success/NoError proves every direct message moved; response has no item IDs.
9. Whether a dispatched EWS folder-wide error can follow partial mutation; treat it as uncertain.
10. Whether another client can change tree/items during EWS preflight.
11. Provider folder-name normalization and maximum lengths.
12. Whether all six well-known aliases resolve, except an explicit absent Archive.
13. Whether Graph emits @odata.type for every derived folder in every root/child page and tenant response. G-H1 treats an omitted annotation as the base type only as an inference from the base collection and Learn examples; it fails closed on explicit unknown or derived types.
14. Graph permits Delete on mailSearchFolder, but the API and resource documentation do not establish whether listing/deleting its matching messages or deleting the virtual folder can affect only the virtual folder. This design rejects the operation.
15. Whether EWS SyncFolderHierarchy returns every SearchFolder node with its parent relation on all supported Exchange builds. The Learn operation example shows a full initial hierarchy but does not settle search-folder coverage.
16. Whether Graph returns required `parentFolderId` and `isHidden` fields on every root/child page, and how the root collection enumerates folders. Microsoft's List mailFolders prose says the collection contains direct root children, while Example 1 includes a `mailSearchFolder` whose `parentFolderId` is Inbox. Learn does not reconcile this conflict. G-H1 preserves each parent ID, maps only the single unresolved root sentinel to `None`, and rejects multiple unresolved parents or conflicting repeated records. A Graph host must verify the collection shape, sentinel, and repeated publication across root and child collections before any Graph folder-write capability is enabled; see the pre-enable gate in Live checks.
17. Whether EWS SyncFolderHierarchy returns the requested PidTagAttributeHidden value for every relevant Folder variant, whether any variant omits that property, and whether root-level parent IDs consistently identify one mailbox-folder-root parent. Missing or malformed hidden values remain invalid; no absent-value default is assumed.
18. Whether EWS root/child ancestry, search-folder parent IDs, full paging, and configured resource limits behave as required on every supported Exchange build.
19. Which status a real Graph tenant returns for child-folder Create. Microsoft Learn's child-operation page says 201 in its response text but shows 200 OK in its example. Accept either status only with a non-empty returned ID, the exact name, and the requested parent ID. Record the status during the Graph tenant check.
20. Whether a dispatched root or child Graph Create that returns 401 or 403 can still create a folder. Microsoft Learn defines the authentication and access errors but does not state their mutation effects.
21. Whether supported Exchange hosts include `ParentFolderId` in successful root or child CreateFolder responses. The Microsoft Learn success example returns `FolderId` without `ParentFolderId`. The Folder type page lists `ParentFolderId` as a child field but does not establish whether CreateFolder responses include it. The design infers that omission is acceptable, requires any returned child parent to match the requested parent, and treats any returned root parent as an unknown outcome. Exchange host check 5 records field presence and uses hierarchy sync to verify placement.
22. Whether a Graph host's Update mailfolder response includes `parentFolderId` and returns the same parent as the second fresh hierarchy snapshot for both root and child folders. The Learn example includes the field but does not establish its live-host behavior during a concurrent move. A missing, malformed, or mismatched field makes Rename uncertain and requires a full account sync; no retry is allowed.
23. Whether supported Exchange hosts return exactly one `UpdateFolderResponseMessage` with one folder and one non-empty `FolderId` after a successful Rename. Microsoft Learn shows that shape in its success example but does not establish response cardinality across supported hosts. Whether those responses include `ParentFolderId` is also unverified. E-R1 follows the approved one-response/one-folder/one-ID contract and does not depend on `ParentFolderId`.
24. Amendment 2026-11-23: Whether supported Exchange hosts return exactly one `MoveFolderResponseMessage`, one returned folder, and one non-empty `FolderId` after a successful move, and whether the move changes its ID. Microsoft Learn's success example shows one response message with class `Success`, code `NoError`, one folder, and one `FolderId`. The page says the returned ID represents the moved folder. It does not guarantee response cardinality across supported Exchange builds or say whether the ID changes. E-M1 keeps the strict contract: one response message whose typed and raw values agree on class `Success` and code `NoError`, one returned folder, and one non-empty ID. The returned ID remains authoritative. A full `SyncFolderHierarchy` read and a successful full account sync reconcile the hierarchy and cache.

### Live checks

Record only date, provider/build, operation result, response-field presence, hierarchy-sync result, and receipt result. Never record IDs, addresses, mail content, or tokens.

Graph tenant:
1. **Pre-enable gate.** The [binding owner comment on #500](https://github.com/1fach/einfach-mail/issues/500#issuecomment-7067482422) requires this live hierarchy check before enabling a folder write. Verify the fresh root and child reads request `includeHiddenFolders=true`, follow opaque `@odata.nextLink` values, return required parent and hidden fields, and preserve hidden and search-folder entries. Check the actual `parentFolderId` values from the root and child collections, identify one consistent root-parent sentinel, and confirm that any search-folder record repeated across the root collection and a parent's `childFolders` collection matches on ID, raw `@odata.type`, `parentFolderId`, and `isHidden`. Learn's root-list prose and Example 1 disagree about whether root results can include a nested search folder; do not treat the design's synthetic duplicate fixture as host evidence. The gate passes only when this check succeeds and its result is recorded. Until then, keep `CreateFolder`, `RenameFolder`, and `MoveFolder` out of `GRAPH_MAIL_ACTIONS`. After a recorded pass, enable each capability only in a separate final commit.
2. Create at root and under a child. Record each returned status. Require 201 at the root and accept 200 or 201 for the child; check the non-empty ID and exact name, the requested child parent ID, and full-sync convergence.
3. Rename/move; record ID changes, descendant identities, and cache convergence. For Rename, verify the response `parentFolderId` is present and matches the target's expected parent from the second fresh hierarchy snapshot, including the retained root reference for a direct child of mailbox root. Record a missing or mismatched parent as an unknown outcome and do not retry before full sync.
4. Verify client rejects self/descendant moves before dispatch.
5. Verify all six aliases and ensure well-known folders cannot be renamed/moved/deleted; Empty is allowed with confirmation for a non-Deleted well-known folder and refused for Deleted Items (#501). Unresolved kinds disable the relevant actions.
6. Verify full raw root/child inventory returns a synthetic mailSearchFolder annotation and preserves it through preflight. An Empty target or a Delete subtree containing that type must refuse before message enumeration or any Graph message DELETE request.
7. Delete a synthetic ordinary folder with messages and child folders; record exact remaining objects and recovery behavior.
8. Empty ordinary folders with 0, 1, >20 messages and child folders; check direct-only scope, subresponse counts, batch stopping, Deleted Items, and sync.
9. Check receipt behavior for an unread message requesting one; until confirmed, the conservative Graph Empty preflight refuses it.
10. Interrupt after dispatch; confirm no replay and full account sync convergence.
11. Record accepted display-name characters, normalization, and length.
12. For each dispatched root or child Create in the approved non-production Microsoft 365 tenant that returns 401 or 403, record the status. Restore authorization if needed, then run a read-only full hierarchy sync before deciding whether the folder exists. Never retry Create before that sync.

Exchange host:
1. Record numeric build; verify unknown/older versions keep each action unavailable and enabled actions use expected schema.
2. Verify each initial SyncFolderHierarchy request starts at `msgfolderroot` without SyncState; verify each continuation sends the previous response state until IncludesLastFolderInRange=true.
3. Verify FolderShape.AdditionalProperties returns PidTagAttributeHidden (`0x10F4`, Boolean) for every relevant Folder variant. The parser accepts the documented hexadecimal or decimal tag representation; record which representation the host returns, and whether the value is present and parsed as true/false. A missing or malformed value fails closed.
4. Verify SearchFolder coverage and parent IDs, the single root-parent normalization, complete paging, repeated-state rejection, and resource limits.
5. Create at root and under a child. For each response, record whether `ParentFolderId` is present, verify the returned ID, and confirm actual placement through a full `SyncFolderHierarchy` read. If a child response includes `ParentFolderId`, require it to match the requested parent. If a root response includes `ParentFolderId`, treat the provider result as unknown because it cannot be compared with distinguished `msgfolderroot`. Run a successful account sync to reconcile whether the folder exists before any retry.
6. For Rename, record whether the response includes `Folders`, `FolderId`, `ChangeKey`, and `ParentFolderId`. Record whether Rename returns exactly one non-empty folder ID.
   For Move, record whether the response includes `MoveFolderResponse`, `ResponseMessages`, `MoveFolderResponseMessage`, `Folders`, `Folder`, `FolderId`, `ChangeKey`, and `ParentFolderId`. Count the response messages, returned folders, and `FolderId` elements. Record yes or no whether the returned ID differs from the source ID.
   Keep the strict contract: one response message whose typed and raw values agree on class `Success` and code `NoError`. Require one returned folder and one non-empty ID. Confirm final parent and descendant relationships through a full `SyncFolderHierarchy` read and a successful full account sync. Record field presence, counts, and yes or no results only. Never record IDs. No live Exchange host has run these checks.
7. Resolve Inbox, Sent, Drafts, Deleted, Junk, Archive; test absent Archive and unresolved results.
8. Confirm well-known folders cannot be renamed, moved, or deleted and self/descendant moves are refused before SOAP dispatch. Empty is allowed with confirmation for Inbox or another non-Deleted well-known folder and refused for Deleted Items (#501).
9. Verify SyncFolderHierarchy exposes SearchFolder variants and their parent relations. Confirm Empty refuses a SearchFolder target and Delete refuses a subtree containing one before FindItem, EmptyFolder, or DeleteFolder.
10. Verify IsRead and IsReadReceiptRequested on unread/read messages; requested/unknown unread messages send no destructive request.
11. Verify meeting request/response/cancellation, other item types, and associated items refuse before Delete/Empty.
12. Empty ordinary mail-folder direct messages; verify DeleteSubFolders=false, child folders stay, intended messages move, and no receipt is sent.
13. Delete a nested ordinary mail folder; record affected content, Deleted Items behavior, and recovery.
14. Exercise success, error, warning, malformed/multiple response, transport-loss, and partial outcomes; confirm uncertain outcomes are not replayed and require full sync.
15. Change an unread message/tree from another client during preflight; record whether unchecked content can be affected.
16. Verify full sync removes old IDs, refreshes tree, reimports within the 90-day scope, and leaves no orphan rows.

### Sources

Microsoft Learn links for the existing operation design read 2026-11-19. The hierarchy links below were read 2026-11-21. EWS UpdateFolder and FolderId were read 2026-11-22:

- Graph root Create, read 2026-11-21: https://learn.microsoft.com/en-us/graph/api/user-post-mailfolders?view=graph-rest-1.0
- Graph child Create, read 2026-11-21: https://learn.microsoft.com/en-us/graph/api/mailfolder-post-childfolders?view=graph-rest-1.0
- Graph error responses and resource types, read 2026-11-21: https://learn.microsoft.com/en-us/graph/errors
- Graph Rename response, read 2026-11-22: https://learn.microsoft.com/en-us/graph/api/mailfolder-update?view=graph-rest-1.0
- Graph mailFolder `parentFolderId` property, read 2026-11-22: https://learn.microsoft.com/en-us/graph/api/resources/mailfolder?view=graph-rest-1.0
- Graph Move folder: https://learn.microsoft.com/en-us/graph/api/mailfolder-move?view=graph-rest-1.0
- Graph Delete folder: https://learn.microsoft.com/en-us/graph/api/mailfolder-delete?view=graph-rest-1.0
- Graph root folder listing and hidden folders: https://learn.microsoft.com/en-us/graph/api/user-list-mailfolders?view=graph-rest-1.0. Its prose says the collection contains direct root children, but Example 1 includes a `mailSearchFolder` with Inbox as its `parentFolderId`; Learn does not resolve this conflict.
- Graph child folder list / hidden folders: https://learn.microsoft.com/en-us/graph/api/mailfolder-list-childfolders?view=graph-rest-1.0
- Graph mailSearchFolder type and virtual/search semantics: https://learn.microsoft.com/en-us/graph/api/resources/mailsearchfolder?view=graph-rest-1.0
- Graph Delete mailFolder (including mailSearchFolder): https://learn.microsoft.com/en-us/graph/api/mailfolder-delete?view=graph-rest-1.0
- Graph list messages: https://learn.microsoft.com/en-us/graph/api/mailfolder-list-messages?view=graph-rest-1.0
- Graph Delete message: https://learn.microsoft.com/en-us/graph/api/message-delete?view=graph-rest-1.0
- Graph JSON batch (20 request max and per-request response correlation): https://learn.microsoft.com/en-us/graph/json-batching
- Graph throttling in JSON batches (Microsoft says 429 subrequests fail and includes Retry-After; it does not establish that no server-side effect occurred, so this design classifies 429 as uncertain): https://learn.microsoft.com/en-us/graph/throttling
- Graph paging: https://learn.microsoft.com/en-us/graph/paging
- Graph mailFolder and message types: https://learn.microsoft.com/en-us/graph/api/resources/mailfolder?view=graph-rest-1.0 and https://learn.microsoft.com/en-us/graph/api/resources/message?view=graph-rest-1.0
- EWS CreateFolder success response example, read 2026-11-22: https://learn.microsoft.com/en-us/exchange/client-developer/web-service-reference/createfolder-operation
- EWS throttling in Exchange (Microsoft Learn), read 2026-11-22: https://learn.microsoft.com/en-us/exchange/client-developer/exchange-web-services/ews-throttling-in-exchange. It documents `ErrorServerBusy` and the HTTP 500, 503, and schema-based HTTP 200 forms. The page recommends delaying resubmission but does not establish whether a throttled write was processed; outcome classification follows ADR 0068 points 3–4.
- EWS Folder type and ParentFolderId field, read 2026-11-22: https://learn.microsoft.com/en-us/exchange/client-developer/web-service-reference/folder
- EWS UpdateFolder operation, read 2026-11-22: https://learn.microsoft.com/en-us/exchange/client-developer/web-service-reference/updatefolder-operation. The example shows a display-name request and a successful response containing a FolderId with ChangeKey; it says the returned ID represents the updated folder, but does not establish all-host response cardinality or ParentFolderId presence.
- EWS FolderId, read 2026-11-22: https://learn.microsoft.com/en-us/exchange/client-developer/web-service-reference/folderid. The ChangeKey attribute is optional.
- EWS MoveFolder operation, read 2026-11-23: https://learn.microsoft.com/en-us/exchange/client-developer/web-service-reference/movefolder-operation. The success example shows one `MoveFolderResponseMessage` with one folder and one `FolderId`. It says the returned ID represents the moved folder. The page does not guarantee response cardinality across supported Exchange builds or state whether the ID changes.
- EWS DeleteFolder/DeleteType: https://learn.microsoft.com/en-us/exchange/client-developer/web-service-reference/deletefolder
- EWS EmptyFolder: https://learn.microsoft.com/en-us/exchange/client-developer/web-service-reference/emptyfolder-operation
- EWS SearchFolder and SearchParameters: https://learn.microsoft.com/en-us/exchange/client-developer/web-service-reference/searchfolder
- EWS FolderClass parent variants: https://learn.microsoft.com/en-us/exchange/client-developer/web-service-reference/folderclass
- EWS SyncFolderHierarchy: https://learn.microsoft.com/en-us/exchange/client-developer/web-service-reference/syncfolderhierarchy
- EWS SyncFolderHierarchy operation and paged response fields: https://learn.microsoft.com/en-us/exchange/client-developer/web-service-reference/syncfolderhierarchy-operation
- EWS FolderShape AdditionalProperties, including SyncFolderHierarchy: https://learn.microsoft.com/en-us/exchange/client-developer/web-service-reference/foldershape
- EWS ExtendedFieldURI tag representations (hexadecimal or short integer): https://learn.microsoft.com/en-us/exchange/client-developer/web-service-reference/extendedfielduri
- EWS BaseShape values and returned properties: https://learn.microsoft.com/en-us/exchange/client-developer/web-service-reference/baseshape
- EWS SyncFolderHierarchy initial request and `root` example: https://learn.microsoft.com/en-us/exchange/client-developer/exchange-web-services/how-to-synchronize-folders-by-using-ews-in-exchange
- EWS hidden folders and PidTagAttributeHidden (`0x10F4`, Boolean): https://learn.microsoft.com/en-us/exchange/client-developer/exchange-web-services/how-to-work-with-hidden-folders-by-using-ews-in-exchange
- EWS FindItem/indexed paging: https://learn.microsoft.com/en-us/exchange/client-developer/web-service-reference/finditem-operation and https://learn.microsoft.com/en-us/exchange/client-developer/web-service-reference/indexedpageitemview
- EWS item shape and FieldURI: https://learn.microsoft.com/en-us/exchange/client-developer/web-service-reference/itemshape and https://learn.microsoft.com/en-us/exchange/client-developer/web-service-reference/fielduri
- EWS IsRead and receipt behavior: https://learn.microsoft.com/en-us/exchange/client-developer/web-service-reference/isread and https://learn.microsoft.com/en-us/exchange/client-developer/web-service-reference/isreadreceiptrequested

## Part 2. Pull request plan

The non-destructive implementation plan uses three MailAction capabilities: CreateFolder, RenameFolder, and MoveFolder. Each provider keeps each capability off until that operation's final unit. Graph also requires the pre-enable gate in Live checks item 1; its capabilities activate only in separate final commits after that gate passes. DeleteFolder and EmptyFolder variants and request and result types enter in D-F1 after owner acceptance. All tests use synthetic fixtures and assert exact requests, provider-call counts, results, and cache state per ADR 0061.

| Unit | Scope | Capability |
| --- | --- | --- |
| F1 | Non-destructive domain requests and results, the application hierarchy port and snapshot, Create/Rename/Move preflight, and fake-provider call-count tests; no provider implementation. | All three off. |
| G-H1 | Read-only Graph fresh hierarchy adapter: root and child paging with `includeHiddenFolders=true`, raw type classification, and synthetic request/response tests. | No capability change. |
| E-H1 | Read-only EWS fresh hierarchy adapter: `SyncFolderHierarchy` from `msgfolderroot`, adapter-local SOAP rewrite for PidTagAttributeHidden, raw variant/classification, and synthetic SOAP tests. | No capability change. |
| G-C1 | Graph Create v1.0 implementation and synthetic response tests. | Create off. |
| G-C2 | Native Create command and headless tests. | Keep CreateFolder off through implementation, UI, and test work. After Live checks item 1 passes, enable it only in a separate final commit. |
| E-C1 | EWS CreateFolder, build gate, response checks, synthetic fixtures. | Create off. |
| E-C2 | Native command and capability/build tests, final EWS Create unit. | Enable CreateFolder only at/above 15.0.847.32. |
| F2 | Add the account-scoped mailbox-root reference to `FolderHierarchySnapshot`; update Graph and EWS hierarchy adapters; pass Rename's expected parent from the second snapshot through the application provider port. Cover root and child parents with synthetic workflow tests. No write provider implementation. | No capability change; RenameFolder stays off. |
| G-R1 / G-R2 | Graph PATCH implementation with exact response parent validation from F2, then native rename and headless tests. | Keep RenameFolder off through implementation, UI, and test work. After Live checks item 1 passes, enable it only in a separate final commit. |
| E-R1 / E-R2 | EWS UpdateFolder implementation using its existing one-ID response contract, then native rename and final enablement. The shared port supplies F2's parent context. | Rename off until E-R2. |
| G-M1 / G-M2 | Graph MoveFolder with fresh tree/cycle tests, then an application query returning fresh eligible destinations joined to exact cached labels, native picker, headless tests, and a connection-close/no-replay regression. | Keep MoveFolder off through implementation, UI, and test work. After Live checks item 1 passes, enable it only in a separate final commit. |
| E-M1 / E-M2 | EWS MoveFolder with fresh identities/returned ID tests, then picker and final enablement. | Move off until E-M2; EWS version gate applies. |

### Future destructive units

These units are a plan only. None may start until the owner explicitly accepts destructive implementation after this design merges. Each provider action stays absent from capabilities and UI until its own final enablement unit.

| Unit | Scope | Status | Capability |
| --- | --- | --- | --- |
| D-F1 | After owner acceptance, add DeleteFolder and EmptyFolder MailAction variants, FolderDeleteRequest and FolderEmptyRequest, destructive result types including PartialNeedsSync { confirmed, total }, sync recovery, and workflow tests that consume the F1 hierarchy snapshot. Keep provider-specific response types in adapters. Do not call a destructive provider method in this unit. | Not started; owner acceptance required. | Both provider capabilities remain absent. |
| G-D1 | Graph Delete v1.0 adapter and workflow: fresh raw type inventory, target/subtree guards, request/outcome validation, sync recovery, and synthetic tests. | Not started; owner acceptance required. | Graph MailAction::DeleteFolder remains absent. |
| G-E1 | Graph Empty v1.0 adapter and workflow: direct message inventory, search-folder target guard, batch correlation/partial outcomes, sync recovery, and synthetic tests. | Not started; owner acceptance required. | Graph MailAction::EmptyFolder remains absent. |
| E-D1 | EWS DeleteFolder adapter and workflow: raw hierarchy variants/classes, search-folder subtree guard, full affected-item receipt preflight, response checks, sync recovery, and synthetic tests. | Not started; owner acceptance required. | EWS MailAction::DeleteFolder remains absent. |
| E-E1 | EWS EmptyFolder adapter and workflow: raw target type guard, direct-item receipt preflight, child preservation, response checks, sync recovery, and synthetic tests. | Not started; owner acceptance required. | EWS MailAction::EmptyFolder remains absent. |
| D-UI1 | Native GPUI confirmation and outcome states for Delete and Empty, with keyboard access, focus restoration, loading, unavailable-type reasons, and no action exposed while capabilities are absent. | Not started; owner acceptance required. | All DeleteFolder and EmptyFolder actions remain absent. |
| G-D2 | Final Graph Delete enablement and capability tests. This is the last Graph Delete unit and adds MailAction::DeleteFolder for Graph only after G-D1, D-UI1, and required tests pass. | Not started; owner acceptance required. | Enable Graph DeleteFolder only; EWS DeleteFolder and both EmptyFolder actions remain absent. |
| G-E2 | Final Graph Empty enablement and capability tests. This is the last Graph Empty unit and adds MailAction::EmptyFolder for Graph only after G-E1, D-UI1, and required tests pass. | Not started; owner acceptance required. | Enable Graph EmptyFolder only; EWS EmptyFolder and both DeleteFolder actions remain absent. |
| E-D2 | Final EWS Delete enablement and capability/build tests. This is the last EWS Delete unit and adds MailAction::DeleteFolder for EWS only after E-D1, D-UI1, and required tests pass. | Not started; owner acceptance required. | Enable EWS DeleteFolder only at or above 15.0.847.32; Graph DeleteFolder and both EmptyFolder actions remain absent. |
| E-E2 | Final EWS Empty enablement and capability/build tests. This is the last EWS Empty unit and adds MailAction::EmptyFolder for EWS only after E-E1, D-UI1, and required tests pass. | Not started; owner acceptance required. | Enable EWS EmptyFolder only at or above 15.0.847.32; Graph EmptyFolder and both DeleteFolder actions remain absent. |

### Required tests and mutations

Tests live beside workflow/provider behavior and observe outputs, exact synthetic bytes, provider call counts, capability sets, and cache state after sync.

- F1 default-method test asserts that a provider which has not implemented `fresh_folder_hierarchy` gets `UnsupportedOperation`. The fake provider overrides the default with synthetic snapshots for workflow tests. G-H1 and E-H1 override the default only in their read-only adapter units.
- F1 fake-provider tests assert fresh-hierarchy and write call counts, and inspect recovery markers after refusals. Unsupported capability and account mismatch refuse before hierarchy reads, markers, or writes. A hidden/search/unsupported entry in the initial snapshot reads once and sends zero writes. A refusal against the reservation-held snapshot reads twice, sends zero writes, and leaves the recovery marker unchanged. A valid Create, Rename, or Move reads two complete snapshots, revalidates under the reservation, then calls one matching provider write. Test root Create and child Create with a visible ordinary parent, Rename with a visible ordinary target, and Move with visible ordinary target and destination.
- F1 type and identity tests refuse hidden, search, or unsupported targets, destinations, and non-root create parents. They refuse unresolved protected folder identities. Compare protected IDs, not names. A visible ordinary folder named `Inbox` is not protected by its name, while a protected ID remains protected after a rename. Self and descendant Move destinations refuse with zero writes.
- F1 stale-tree tests give the fake provider a valid first snapshot and then a second snapshot that changes the destination into a descendant of the Move target; the cycle check refuses with two reads and zero writes. A separate test makes the second hierarchy read return an error and asserts two reads and zero writes. Mutation: remove the second fresh read or skip the repeated checks; both tests must fail.
- F2 snapshot tests assert that the mailbox root belongs to the snapshot account, does not duplicate an entry ID, and is retained by both Graph and EWS hierarchy adapters. Fake-provider workflow tests assert that child Rename passes the parent from the second snapshot and root-child Rename passes `snapshot.mailbox_root()`; the caller request and cache do not supply either value. Mutations that use the first snapshot parent or drop the root reference must fail these tests.
- G-R1 synthetic tests assert the exact PATCH path and `displayName` body, one request, a 200 response with valid returned ID, exact name, and the expected `parentFolderId` from F2. A missing, malformed, or mismatched parent returns `FolderWriteOutcomeUnknown`; the provider does not retry. A returned ID may differ from the requested ID and remains authoritative. Mutation: remove the response-parent comparison; the mismatched-parent test must fail.
- G-M2 application-query tests assert one fresh hierarchy read; source account, exact capability, and sync-readiness refusals before that read; and only visible ordinary same-snapshot destinations excluding the source and descendants. They assert protected or unresolved source refusal, exact-reference and parent agreement when joining fresh entries to cached labels, and `FolderHierarchyChanged` with no partial list when a required cache row is missing or stale. The query creates no reservation or recovery marker and makes no provider write. Mutations that use cached-only eligibility, omit the source/descendant filter, use cached parents for safety, or return partial candidates when one label row is stale must fail the corresponding query test.
- G-M2 headless picker tests assert that the command is hidden without `MoveFolder`, candidates come only from the application query, keyboard and pointer selection submit the exact `FolderMoveRequest`, pending submits cannot duplicate, confirmed moves refresh the full tree, safe failures and unknown outcomes are shown, and focus returns to the invoking folder. Loading, empty, and query-error states expose no invalid submit path. A `FolderHierarchyChanged` caused by a stale or missing cached label closes or invalidates the picker, reuses the `InvalidMoveDestination` copy, leaves no submit action, and sets an in-memory Move-picker `NeedsSync` gate. Assert reopening remains blocked until the next successful full account sync clears the gate, while unrelated writes remain available and no account/persistence recovery marker or sync readiness changes.
- G-M2 transport regression closes the connection after dispatching a synthetic Graph MoveFolder POST and asserts `FolderWriteOutcomeUnknown` with exactly one POST. Mutation: replay after connection close; this test must fail. This also fulfills the #612 review note before any capability-enabling commit.
- E-R1 tests the EWS UpdateFolder response contract: exactly one Success/NoError result and one valid returned ID, with no ParentFolderId requirement. A valid single typed/raw matching Error with a non-NoError code and no returned folder is Failed. Cover only the three ADR 0068 point 4 throttle forms: HTTP 500 with `ErrorServerBusy`, HTTP 503, and HTTP 200 with `ErrorInternalServerError`, with and without an inner `ErrorServerBusy`; each maps to Failed and observes exactly one UpdateFolder request. Other post-dispatch HTTP statuses not proven to precede dispatch and transport failures remain Unknown. A Failed result permits a new user-started attempt, but the client never resends. Warning, malformed, count-disagreeing, or ambiguous post-dispatch outcomes require successful full sync before a new attempt. Mutations that map a recognized throttle to Unknown or send a second request must fail the throttle test.
- G-H1 tests assert the exact root URL and each child URL, with `includeHiddenFolders=true` on both. They follow each synthetic `@odata.nextLink` unchanged, recurse into hidden/search parents, and classify ordinary, search, unsupported, and hidden entries. Fixtures assert that an absent `@odata.type` maps to ordinary only under the documented inference, an explicit unknown type maps to unsupported, and a null/non-string annotation fails.
- A synthetic fixture matching Microsoft Learn List mailFolders Example 1 gives root-level folders one synthetic root parent ID and gives a `mailSearchFolder` the Inbox parent ID. Inbox's `childFolders` response repeats the exact search-folder record. Assert that the complete snapshot maps Inbox and its sibling to `None`, contains the search folder once with Inbox as its parent, and returns no snapshot before every child collection completes. The Learn example documents the root response shape; the duplicate child response is synthetic test input.
- G-H1 malformed-response tests reject missing or malformed IDs, parent IDs, or `isHidden`; a child whose parent does not match the requested parent; unresolved or dangling parents; multiple unresolved parent IDs; cycles; repeated links; incomplete pages; and page, response-byte, or folder limits. Exact repeats with matching ID, raw type annotation, parent ID, and hidden value are deduplicated. A repeated ID with a different raw type annotation, parent ID, or hidden value returns `InvalidResponse` and no snapshot. No fixture may yield a partial snapshot.
- E-H1 request tests assert `BaseShape=AllProperties`, `msgfolderroot`, no initial SyncState, the exact AdditionalProperties `ExtendedFieldURI` with `PropertyTag="0x10F4"` and `PropertyType="Boolean"`, and continuation using each returned SyncState until last=true. They assert one read operation per page and no capability change.
- E-H1 response tests classify `Folder` with exact `FolderClass=IPF.Note` as ordinary, `SearchFolder` as search, and other variants/classes or a missing class as unsupported. They check true and false hidden values, root-parent normalization, and resolved child parents. Missing/malformed hidden properties, missing IDs/parents, duplicate IDs, bad parents, cycles, repeated states, warning/error responses, and page/folder/byte/state limits fail closed without a partial snapshot.

Each hierarchy guard has a mutation that must fail its named test:

| Mutation | Test that fails |
| --- | --- |
| Change the default hierarchy method from `UnsupportedOperation` to a successful empty snapshot. | F1 default-method test. |
| Remove the account or exact-capability check before hierarchy reads and marker creation. | F1 unsupported-capability or account-mismatch call-count test. |
| Create a recovery marker before the reservation-held snapshot passes preflight. | F1 reservation-stage refusal test and its marker-state assertion. |
| Use the cached sync tree or skip the first `fresh_folder_hierarchy` call. | F1 fresh-read call-count and stale-tree test. |
| Skip the reservation-held fresh read or its repeated preflight. | F1 changed-destination and second-read-error tests. |
| Drop the mailbox root from a snapshot, accept a root ID that duplicates an entry, or skip Graph/EWS root-reference population. | F2 snapshot constructor and provider-adapter root identity tests. |
| Pass the first snapshot, cached, or caller-supplied parent to Rename instead of the second snapshot parent. | F2 root and child parent-propagation workflow tests. |
| Skip Graph Rename's returned-parent comparison. | G-R1 mismatched-parent response test. |
| Build Move choices from cached folders alone, or pass the raw hierarchy snapshot to GPUI and let the view filter it. | G-M2 application-query one-fresh-read and eligibility tests; G-M2 headless test that candidates come from the application query. |
| Keep a stale/missing-label picker open or allow it to reopen before sync, retain the gate after successful sync, or block unrelated writes. | G-M2 headless stale-label error test; it asserts picker invalidation, the in-memory gate lifecycle, no submit path, release after full sync, unrelated writes available, and no account/persistence recovery marker or sync-readiness change. |
| Accept a hidden, search, or unsupported target, destination, or create parent. | F1 type-refusal test for that role, including its expected fresh-read and zero-write counts. |
| Treat an unresolved protected identity as ordinary or compare display names instead of IDs. | F1 protected-identity test. |
| Remove self/descendant checks for Move. | F1 self/descendant destination test. |
| Omit source/descendant exclusion from the Move destination query. | G-M2 application-query source/descendant filtering test. |
| Skip exact-reference or parent agreement when joining a fresh candidate to a cached label, or return candidates accumulated before a stale/missing row. | G-M2 application-query stale-label test; it asserts `FolderHierarchyChanged` and no partial list. |
| Retry a Graph MoveFolder POST after the connection closes. | G-M2 connection-close regression; it asserts unknown outcome and exactly one POST. |
| Omit `includeHiddenFolders=true` from the Graph root or child URL. | G-H1 exact-URL test for that collection. |
| Stop paging or skip recursive child requests. | G-H1 `nextLink`/child traversal test and incomplete-snapshot test. |
| Normalize every root-collection `parentFolderId` to `None`. | G-H1 Learn-shaped fixture; the search-folder parent and complete snapshot assertion fail. |
| Reject all repeated IDs instead of deduplicating exact records. | G-H1 duplicate Learn-shaped fixture; the search folder must appear once under Inbox. |
| Keep the first/last record for a conflicting ID or ignore a differing raw type, parent, or hidden value. | G-H1 conflicting-duplicate fixture; the adapter must return `InvalidResponse` and no snapshot. |
| Drop Graph `@odata.type`, map an explicit unknown type to ordinary, treat a null annotation as absent, or default missing `isHidden` to false. | G-H1 search/unknown/malformed-field classification test. |
| Remove Graph root-sentinel, unresolved-parent, repeated-link, or work-limit checks. | G-H1 root-parent, dangling-parent, repeated-link, or limit test. |
| Remove the EWS SOAP rewrite, request the wrong property tag/type, or use `BaseShape=Default`. | E-H1 exact-request test. |
| Include SyncState in the first EWS request, omit a returned state from a continuation, or stop before last=true. | E-H1 request-sequence test. |
| Map every EWS variant to ordinary or default missing hidden data to false. | E-H1 type-classification or missing-hidden-property test. |
| Remove EWS duplicate, parent, repeated-state, response-class, or work-limit checks. | E-H1 duplicate, bad-parent, repeated-state, warning-response, or limit test. |

- Create: root/child request shapes; exactly one valid ID; malformed/empty/wrong-parent response uncertain; unsupported capability and old/unknown EWS build cause zero writes; full sync shows created folder.
- The G-C1 test `graph_create_auth_errors_preserve_unknown_outcome_and_invalidate_token` covers four synthetic cases. Test root and child Create with dispatched HTTP 401 and 403 responses. For each case, assert one POST to the matching route, no replay, and `MailOperationError::FolderWriteOutcomeUnknown`. Keep token invalidation separate from the write outcome. Use the request token as the current session token and assert that the session clears that matching token after the response. Do not put token values in fixtures or logs. The F1 fake-provider workflow test asserts that this provider error maps to `FolderMutationOutcome::OutcomeUnknownNeedsSync`. It also asserts that writes remain blocked until a successful full account sync. A 401 or 403 does not prove that Graph left the folder tree unchanged. G-C1 keeps `CreateFolder` off. G-C2 implements and tests the native Create command with `CreateFolder` still off; activation is a separate final commit after Live checks item 1 passes.
- Mutations for the G-C1 auth-response test must each fail `graph_create_auth_errors_preserve_unknown_outcome_and_invalidate_token`:
  - Route dispatched 401 and 403 responses through generic `map_mail_result`, mapping them to `SignInRequired` and `AccessDenied` before preserving the unknown Create outcome.
  - Drop or ignore the separate invalidation signal for dispatched 401 and 403 responses.
- Rename: only displayName changes; protected folder refuses; wrong response is uncertain; sync converges.
- Move: cross-account/invisible/self/descendant destinations refuse; all six identities remain protected with unresolved cached kinds; server-returned ID is used; cache cascades old IDs and sync reimports new content; uncertain result blocks writes.
- G-M2 Move destination query: one fresh complete hierarchy; only visible ordinary non-source/non-descendant candidates; protected or unresolved source refuses; exact cached reference and parent agreement is required for labels; any mismatch returns no partial list; no reservation, marker, or write. Its transport test asserts one POST and unknown outcome after connection close. MoveFolder stays off until Live checks item 1 passes and a separate final commit adds the capability.
- Delete: confirmation required; subtree + all pages inventoried; unsafe or incomplete preflight sends zero writes; EWS non-Message and unread receipt risk refuse; folder-level response requires sync.
- Empty well-known scope: synthetic workflow test allows Empty on a non-Deleted well-known folder only after confirmation, and rejects Deleted Items with zero provider writes as #501 scope.
- Empty: direct messages only, children stay; Graph response ID correlation, counts and stop-on-partial behavior; EWS preflight covers direct items and never sends HardDelete or DeleteSubFolders=true.
- Search-folder refusal: synthetic Graph root/child responses preserve mailSearchFolder @odata.type, and EWS fixtures preserve Folder::SearchFolder. Empty rejects a search-folder target; Delete rejects a target or any descendant search folder; both providers reject unknown/unsupported derived types or classes. Assert exactly zero calls to the destructive provider operation and zero Graph folder/message DELETE, EWS DeleteFolder, or EWS EmptyFolder requests. Read-only hierarchy inventory calls needed to classify the folder are allowed. Empty target refusals also happen before message/FindItem enumeration.
- Future write and destructive mutations must each fail their named test: remove either provider's search-folder/type guard; treat unresolved well-known kind as ordinary; remove the move-cycle validation; trust cached hierarchy; treat missing EWS receipt flags as false; allow MeetingRequest; skip a destructive continuation page; change DeleteType to HardDelete; set DeleteSubFolders=true; treat Graph batch 200 as all-success; continue batches after a failed subresponse; drop the account-sync guard before convergence. These tests remain future implementation requirements.

### Progress

- [x] Research issue, current code, pinned EWS types, references, and Microsoft Learn.
- [x] Create/rename/move design complete; destructive design complete but implementation blocked on explicit owner acceptance.
- [x] No implementation or capability enablement in this design PR.
- [x] G-H1 adds the read-only Graph hierarchy adapter and synthetic request/response coverage. No folder capability changed; no live Graph tenant or Exchange host ran this read.
- [x] E-H1 adds the read-only EWS hierarchy adapter and synthetic SOAP request/response coverage. No folder capability changed; no live Exchange host ran this read.
- [x] G-C1 adds Graph v1.0 root/child Create provider groundwork with exact request/status handling, response validation, unknown-outcome preservation, separate 401/403 token invalidation, and synthetic request/response tests. Create remains off and no folder capability changed; no live Microsoft 365 tenant or Exchange host ran Create.
- [x] G-C2 adds the native keyboard-accessible Create command and root/visible-parent dialog, preserves safe pending, failure, and unknown-outcome behavior, and reloads cached folders only after confirmed full sync. The implementation and UI groundwork are ready, but Graph `MailAction::CreateFolder` remains off pending a passing live hierarchy check whose result is recorded. EWS Create and all other folder capabilities remain off. Headless tests cover keyboard submission, focus restoration, request identity, refresh, and recovery states. No live Microsoft 365 tenant or Exchange host ran Create.
- [x] E-C1 adds the EWS `CreateFolder` provider path with exact synthetic root and child SOAP requests, strict one-result response validation, explicit-rejection mapping, unknown-outcome preservation, no-replay transport handling, and capability-refusal tests. Graph Create remains off pending the recorded live hierarchy gate. No live Exchange host or Microsoft 365 tenant ran Create.
- [x] E-C2 advertises EWS `MailAction::CreateFolder` only for authenticated profiles at or above build `15.0.847.32`. Profile-boundary, provider-refusal, supported-profile SOAP sequence, and existing headless capability-gating tests cover the path. Graph Create and every other folder capability remain off; no live Exchange host or Microsoft 365 tenant ran Create.
- [x] F2 preserves the account-scoped mailbox-root reference in Graph and EWS snapshots and passes Rename's expected parent from the second reservation-held snapshot through the application port. Synthetic constructor, adapter, and workflow tests cover root validation and child/root parent propagation. No capability changed and no provider rename write was added; G-R1 and E-R1 were next.
- [x] G-R1 adds the Graph v1.0 Rename provider path with one PATCH that changes only `displayName`, validates the returned ID, exact name, and expected parent, and preserves uncertain outcomes without replay. Synthetic wire and provider tests cover the request, response, new returned ID, invalid parent responses, and capability refusal. Graph `RenameFolder` remains off; no live Microsoft 365 tenant ran Rename. G-R2 is next.
- [x] G-R2 adds the native per-folder Rename command behind the exact capability, with keyboard and pointer access, a prefilled validated-name dialog, focus restoration, safe pending/failure/recovery handling, and refreshed full-tree display after confirmed rename. Nine headless tests cover capability gating, keyboard submission and focus, exact target/name, duplicate prevention, safe failure and preserved input, confirmed refresh, refresh failure, and uncertain outcomes. Graph `MailAction::RenameFolder` remains off pending the recorded live hierarchy pre-enable gate; no live Microsoft 365 tenant ran Rename. E-R1 is next.
- [x] E-R1 adds the EWS `UpdateFolder` provider path with an exact one-request `folder:DisplayName` SOAP body, strict typed/raw response confirmation, authoritative non-empty returned ID handling, matching Error refusal, recognized throttle mapping to Failed without replay, and unknown-outcome preservation. Synthetic tests cover exact bytes, success/error, missing/empty IDs, warning/count/malformed ambiguity, dispatch loss, throttle no-replay, account checks, and capability refusal. `MailAction::RenameFolder` remained out of `EWS_MAIL_ACTIONS` in E-R1; no live Exchange host ran Rename.
- [x] E-R2 advertises EWS `MailAction::RenameFolder` only for authenticated profiles at or above build `15.0.847.32`. Synthetic profile tests cover unknown, below-minimum, minimum, and newer builds, the exact EWS action set, and provider refusal before dispatch when the capability is absent. Three additional headless GPUI tests cover the truthful pending Close label, retained success and definite failure feedback after explicit dismissal, and retained unknown outcome feedback after Escape. No live Exchange host ran Rename; G-M1 is next.
- [x] G-M1 adds the Graph v1.0 `POST /me/mailFolders/{folder-id}/move` provider path with the exact `destinationId` body, no ImmutableId header, strict HTTP 200 and returned identity/parent validation, no replay for uncertain outcomes, and separate 401/403 token invalidation. Synthetic wire, provider, and transport tests cover those outcomes and zero-call capability/account refusals. Graph `MoveFolder` remains off pending the recorded live hierarchy pre-enable gate; no live Microsoft 365 tenant ran Move. G-M2 is next.
- [x] G-M2 adds the application-owned fresh destination query and native Move picker. The query reads one complete fresh hierarchy, uses `MailCache::list_folders` exactly once for labels, makes no cache mutations, and returns no partial list when an eligible row is stale or missing. The bounded GPUI Kit List supports explicit keyboard and pointer selection; eight headless tests cover the picker, exact request, safe outcomes, refresh, focus, and stale-gate lifecycle. The synthetic Graph close-after-dispatch regression asserts `FolderWriteOutcomeUnknown` and exactly one POST; the replay mutation fails as expected. This covers #612's transport note and #613's cache-read contract. Graph and EWS `MoveFolder` remain off; the Graph live hierarchy pre-enable check is outstanding, and no live Microsoft 365 tenant or Exchange host ran Move. E-M1 is next.
- [x] E-M1 adds the EWS `MoveFolder` provider path with one source ID, the requested destination ID, authoritative returned-ID handling, strict typed/raw response confirmation, and unknown outcomes for ambiguous responses. Recognized throttles and post-dispatch loss remain unknown without replay. Thirteen focused synthetic tests cover exact requests, success/refusal/anomaly outcomes, typed/raw agreement, throttles, disconnect, account checks, and zero-call capability refusal. `EWS_MAIL_ACTIONS` is unchanged: EWS `MoveFolder` remains off, and no live Exchange host ran Move. E-M2 is next.
- [x] E-M2 advertises EWS `MailAction::MoveFolder` only for authenticated profiles at or above build `15.0.847.32`. Synthetic profile-boundary and exact action-set tests cover the gate and keep `Send` and `Reply` absent. The existing native folder Move picker uses the application’s fresh destination query; a headless test with the EWS supported action set confirms `Move…`, the eligible destination, explicit keyboard selection, and the exact `FolderMoveRequest`. The provider still refuses a missing capability before dispatch with zero requests, and E-M1 request and response behavior is unchanged. Graph `MoveFolder` remains off pending its live hierarchy gate. No live Exchange host ran Move. Delete, Empty, and D-F1 remain stopped pending owner acceptance.

## ADR 0068 amendment

The dated 2026-11-19 amendment in ADR 0068 extends point 10 to folder Delete/Empty and defines the point 12 rule for folder-wide responses.
