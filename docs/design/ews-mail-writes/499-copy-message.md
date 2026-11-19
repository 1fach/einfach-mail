# Copy a message

- Status: accepted design for [issue #499](https://github.com/1fach/einfach-mail/issues/499); no provider capability is enabled by this document. [ADR 0068](../../decisions/0068-allow-ews-mail-writes-under-one-safety-contract.md) governs the EWS write.
- Verification: this is a design only. No Graph tenant or live Exchange host ran the operation.

## Part 1. Design

### Decisions

| Decision | Choice | Reason |
| --- | --- | --- |
| D1 | Add a distinct `MailAction::Copy` and `MailProvider::copy_message`. The provider returns the destination `MessageId` that it confirmed. | Copy creates another item and leaves the source in place. It is not a move, send, or generic folder action. |
| D2 | Accept one message and one destination folder per request. Validate account identity, reject identical folders, and validate visible-folder membership from the local cache before any provider call. Recheck visibility after taking reservations and before dispatch. | A single response can then confirm exactly one copy. Local validation rejects invalid references before the provider capability lookup, and the second visibility check catches a folder-tree change during that lookup. |
| D3 | Require a provider-returned, non-empty destination ID that differs from the source ID. Insert the copy under that ID in the destination folder and retain the source row and body. | Reusing the source ID would give the local copy the wrong identity. A response without the provider-assigned ID cannot safely seed the cache. |
| D4 | Treat Copy as non-idempotent. Never replay a request after a timeout, cancellation after dispatch, malformed response, or other uncertain result. Require a successful account sync before the next copy attempt. | A second request can create a second copy. `ErrorItemNotFound` on a later attempt does not prove what happened to the first request. |
| D5 | Graph uses only `POST /v1.0/me/messages/{id}/copy` with `destinationId` and the existing immutable-ID preference. Accept `200 OK` or `201 Created` only when the response contains a new ID and the requested `parentFolderId`. | The Graph Learn page says `201 Created` in its prose and shows `200 OK` in its response sample. The message identity and target are needed for safe cache insertion. |
| D6 | EWS uses one `CopyItem` with `ReturnNewItemIds=true`. Confirm only one successful response message containing exactly one `Message` with a usable new `ItemId`. | The pinned `ews` crate supplies the request, response, and shared item types. Same-mailbox scope avoids response cases where Exchange may omit new IDs. |
| D7 | Add a copy-specific cache operation. In one SQLCipher transaction, copy the source metadata and encrypted body to the destination under the confirmed ID and keep the source. If sync already inserted that destination ID, keep its metadata and body, fill only missing nullable metadata from the source, and copy the source body only when the destination has no body. | The existing `move_message` transaction removes the source and is not the right cache operation. The sync key already uses account, folder, and message ID, so a later delta upsert reconciles the same item without adding another row. |
| D8 | Rename the current `MoveReconciliationGuard` to `MailSyncReconciliationGuard` and use it for move and copy. Hold it across dispatch and cache insertion. A known failure completes the guard. `MailOperationError::CopyOutcomeUnknown`, cancellation after the guard starts, and a confirmed copy that cannot be cached leave it unresolved. | The guard controls account mail-sync readiness, not only move recovery. `AccountWorkflowRecovery` starts with mail writes blocked in each workflow factory, and a complete account sync marks it ready. |
| D9 | After local validation, query `MailProvider::mail_capabilities` for `MailAction::Copy` before reserving folders or creating the reconciliation guard. Graph enables it only in its final implementation unit. EWS keeps it out of `EWS_MAIL_ACTIONS` until the final EWS unit and only advertises it at or above build `15.0.847.32`. | Invalid references need no provider call, and unsupported Copy cannot reserve folders or write recovery state. This follows ADR 0068's per-operation gate and does not change the current EWS capability set in this design PR. |
| D10 | Offer a native `Copy to…` command for a cached message when the profile supports Copy. The folder picker lists visible folders for the active account and omits the source folder. | Users choose a concrete destination, and the picker cannot request a same-folder copy. Headless tests will cover command and destination eligibility. |

The source remains available in its original folder after a confirmed copy. The destination copy has the provider's new ID. The workflow does not call `move_message` or store the source ID as a second row.

### What the pinned `ews` crate provides

`Cargo.lock` pins `ews` 0.1.2. `types/copy_item.rs:12-19` defines `CopyItem` over `CopyMoveItemData` and binds it to `ItemResponseMessage`. `types/common.rs:257-272` supplies `to_folder_id`, `item_ids`, and `return_new_item_ids: Option<bool>`. The response uses `ItemResponseMessage` at `common.rs:298-303`; each returned item can be a `Message` whose `ItemId` has an optional change key at `common.rs:417-429`.

The crate already has `CopyItem`, `CopyMoveItemData`, `ItemResponseMessage`, `ItemId`, and the returned message payload. Set `return_new_item_ids` to `Some(true)`. No EWS type or dependency is missing for this request. The provider still needs the strict typed and raw response-code/count validation used by the current EWS move implementation. It must reject an empty or malformed ID and must not require a returned `ChangeKey`, which the cache does not store.

### Data shapes and ownership

- `MailAction::Copy` belongs in the domain. It describes provider capability, not a transport operation.
- `MailProvider::copy_message(source, message_id, destination) -> Result<MessageId, MailOperationError>` belongs to the application port. Graph and EWS translate exact confirmation into the checked domain ID and map a dispatched but unconfirmed request to `MailOperationError::CopyOutcomeUnknown`.
- `MailWorkflow::copy_message` owns account and folder validation, the Copy capability check, account-sync readiness, reservations, the recovery guard, provider dispatch, and the cache call.
- `MailCache::copy_message(source, destination, source_id, destination_id)` owns one transactional insert that retains the source.
- Graph JSON and EWS SOAP stay in their provider crates. The native GPUI view owns the command and destination picker, and calls only the workflow.

| Value | Type and owner | Meaning |
| --- | --- | --- |
| Action | `MailAction::Copy` in the domain | A provider can copy one cached message to another visible folder. |
| Source | `FolderReference` and `MessageId` in the application call | The cached item that remains in its folder. |
| Destination | `FolderReference` in the application call | A different visible folder in the same account and mailbox. |
| Provider result | `Result<MessageId, MailOperationError>` from the provider | Exact confirmation returns the copy's checked ID. A dispatched but unconfirmed request returns `MailOperationError::CopyOutcomeUnknown`. |
| Workflow result | `MessageCopyOutcome::{ConfirmedAndCached, ConfirmedNeedsSync}` in the application | `ConfirmedNeedsSync` means the provider confirmed the copy but its cache transaction failed. It is distinct from `CopyOutcomeUnknown`, which means the provider result is uncertain. |

Validate both folder references against the active account and current visible folder list before calling the provider. Return `MailWorkflowError::AccountMismatch` for a cross-account reference and `MailWorkflowError::InvalidCopyDestination` for the source folder or an invisible folder. These errors leave the source and cache unchanged. Graph's `/me` route and one EWS session bind the request to the signed-in mailbox. The application does not expose a cross-mailbox destination.

### Request flow and recovery

The caller supplies the source folder, cached message ID, and selected destination folder. The workflow first validates both accounts, rejects the source folder as the destination, checks both folders against the local visible-folder list, and confirms that the source message is cached. These local failures return `AccountMismatch` or `InvalidCopyDestination` without calling the provider or changing the cache. `MailProvider::mail_capabilities` is a provider call, and the workflow invokes it only after those checks pass. The workflow checks `MailAction::Copy` before reserving both folders. After it reserves the folders, it requires a successful account sync and rechecks folder visibility and the cached source to catch a concurrent sync. It starts the reconciliation guard and sends one provider request. After exact confirmation, it inserts the destination row with the returned ID in one transaction. The transaction leaves the source row unchanged.

Graph and EWS adapters return `MailOperationError::CopyOutcomeUnknown` when a dispatched request lacks exact confirmation. The workflow returns that error without completing the reconciliation guard. When the guard drops, it marks account mail sync as required. A confirmed provider result whose cache transaction fails returns `MessageCopyOutcome::ConfirmedNeedsSync`; it does not become `CopyOutcomeUnknown`. Both cases require a successful account sync before another copy attempt.

The current `MoveReconciliationGuard` marks account sync as required when it drops unresolved. Rename it to `MailSyncReconciliationGuard` and use it for copy as well as move. Keep the guard alive until the provider has failed definitively or the copy cache transaction has committed:

| Point in the operation | Guard action | Cache action |
| --- | --- | --- |
| Capability or local validation fails before dispatch | No guard is created. | No change. |
| Provider gives a known rejection or proves the request was not dispatched | Complete the guard. | Keep the source; insert no destination row. |
| Provider confirms a new ID and the cache transaction commits | Complete the guard. | Keep the source and insert or reconcile one destination row. |
| A dispatched provider request lacks exact confirmation | The Graph or EWS adapter returns `MailOperationError::CopyOutcomeUnknown`. The workflow leaves the guard unresolved, so its drop marks account sync required. | Keep the source; do not guess whether a destination copy exists. |
| The task is cancelled after the guard starts | Leave the guard unresolved. It marks account sync required on drop. No error can be returned from a cancelled task. | Keep the source; do not guess whether a destination copy exists. |
| Provider confirms the ID but cache insertion fails | Leave the guard unresolved and return `MessageCopyOutcome::ConfirmedNeedsSync`. | The SQL transaction rolls back; keep the source and recover through sync. This confirmed cache failure is distinct from `CopyOutcomeUnknown`. |

The guard is in memory, not a durable copy marker. If the workflow is cancelled before the guard exists, no request has started and no sync is needed. Once the guard exists, `MailOperationError::CopyOutcomeUnknown`, cancellation without a definitive provider result, or a confirmed copy with a failed cache transaction leaves the guard unresolved and requires sync. This can be conservative if cancellation arrives just before transport dispatch; the workflow cannot prove whether dispatch began. On process restart, `AccountWorkflowRecovery` has no ready mail state, so another copy cannot run until `synchronize_account` completes. The sync workflow covers all visible folders and then marks mail writes ready. If Exchange created the copy before the process stopped, destination sync can discover it. A later copy attempt uses the reconciled account state and a fresh user action; the app never replays the interrupted request.

### Graph v1.0 request and response

The Graph provider sends one request through the existing configured-authority transport and immutable-ID preference:

```http
POST https://graph.microsoft.com/v1.0/me/messages/synthetic-message-id/copy
Content-Type: application/json
Prefer: IdType="ImmutableId"

{"destinationId":"synthetic-destination-folder-id"}
```

The body contains only the destination folder ID. Do not use `/beta`, a batch request, or a second request to create the copy.

The Learn page's prose says `201 Created`, while its response example says `200 OK`. Accept either status only with a valid JSON `Message` containing a non-empty `id` different from `synthetic-message-id` and `parentFolderId` equal to `synthetic-destination-folder-id`:

```http
HTTP/1.1 201 Created
Content-Type: application/json

{"id":"synthetic-copy-message-id","parentFolderId":"synthetic-destination-folder-id"}
```

The same response body with `200 OK` is also eligible for confirmation. The API reference does not settle which status a tenant returns or whether every successful response includes both fields. If either identity field is absent, malformed, equal to the source, or names another folder, classify the dispatched request as uncertain. Do not infer success from the status alone.

Microsoft Learn's Graph errors reference says an error response contains an `error` object with string `code` and `message` fields. Treat another client-error status as a known rejection only when that envelope is valid. A missing or malformed error envelope leaves the dispatched copy uncertain. Keep `429 Too Many Requests` uncertain even when it has a valid error body because the documentation does not establish whether this copy was applied.

### EWS `CopyItem` request and response

The provider sends one `CopyItem` in the authenticated session. The source ID and destination folder ID were validated against the same mailbox before dispatch. A copy does not modify the source item, so it needs no fresh `GetItem` or `ChangeKey`.

```xml
<m:CopyItem xmlns:m="http://schemas.microsoft.com/exchange/services/2006/messages"
            xmlns:t="http://schemas.microsoft.com/exchange/services/2006/types">
  <m:ToFolderId><t:FolderId Id="synthetic-destination-folder-id"/></m:ToFolderId>
  <m:ItemIds><t:ItemId Id="synthetic-message-id"/></m:ItemIds>
  <m:ReturnNewItemIds>true</m:ReturnNewItemIds>
</m:CopyItem>
```

The provider uses the existing `Exchange2013_SP1` request schema and requires the authenticated numeric product build to meet ADR 0068's `15.0.847.32` floor. `ReturnNewItemIds` was introduced earlier, but this design does not lower the app's accepted minimum.

Confirm EWS only when the typed parse and the raw response-code parse agree on exactly one `CopyItemResponseMessage`. That message must have class `Success`, code `NoError`, and exactly one returned `Message` with a non-empty ID different from the source. A `ChangeKey` is not required. Do not use a success with no ID as confirmation.

```xml
<m:CopyItemResponse xmlns:m="http://schemas.microsoft.com/exchange/services/2006/messages"
                    xmlns:t="http://schemas.microsoft.com/exchange/services/2006/types">
  <m:ResponseMessages>
    <m:CopyItemResponseMessage ResponseClass="Success">
      <m:ResponseCode>NoError</m:ResponseCode>
      <m:Items>
        <t:Message>
          <t:ItemId Id="synthetic-copy-message-id" ChangeKey="synthetic-copy-change-key"/>
        </t:Message>
      </m:Items>
    </m:CopyItemResponseMessage>
  </m:ResponseMessages>
</m:CopyItemResponse>
```

Microsoft documents that EWS may omit copy IDs for cross-mailbox and mailbox-to-public-folder copies. Those destinations are outside this design. The application accepts only a same-account, same-mailbox folder that appears in the account's visible folder list.

### Outcomes and marker transitions

The source row stays in place in every outcome. Only exact confirmation creates a destination cache row. A cache failure after exact confirmation is reported as confirmed but needing sync.

| Provider | Outcome | Evidence | Recovery and cache action |
| --- | --- | --- | --- |
| Graph | Confirmed | One `200` or `201` response with a new non-empty `id` and `parentFolderId` equal to the selected destination. | Insert the destination row under the returned ID and retain the source. Complete the guard only after the cache transaction commits. |
| Graph | Failed | Local validation or capability lookup fails, the request is proven not dispatched, or a valid Graph error response gives a definitive rejection. | Local validation and capability failures create no guard. If the guard exists, complete it for a proven pre-dispatch failure or definitive rejection. Keep the source and insert no destination row. |
| Graph | Uncertain | The request may have dispatched but no exact confirmation arrived. The Graph adapter returns `MailOperationError::CopyOutcomeUnknown` for timeout, HTTP 429 throttling, server failure, malformed JSON, missing or same-source ID, and target mismatch. | Never replay. The workflow leaves the guard unresolved, so account sync is required. Keep the source and let sync discover any destination copy. |
| EWS | Confirmed | One response message with class `Success`, code `NoError`, exactly one `Message`, and one non-empty destination ID different from the source. The typed and raw response counts agree. | Insert the destination row under the returned ID and retain the source. Complete the guard only after the cache transaction commits. |
| EWS | Failed | Local validation, capability or build check, or transport proves no write was dispatched. A single matching, non-throttled EWS `Error` response with a non-`NoError` code is also a known rejection under ADR 0068. | Local validation and capability failures create no guard. If the guard exists, complete it for a build or transport failure proven to precede dispatch or for a definitive rejection. Keep the source and insert no destination row. |
| EWS | Uncertain | A write may have dispatched but exact confirmation is absent. The EWS adapter returns `MailOperationError::CopyOutcomeUnknown` for a throttle, `Warning`, mismatched counts, malformed or incomplete XML, missing, empty, or same-source ID, changed connection, stopped worker, or post-dispatch transport failure. | Never replay. The workflow leaves the guard unresolved, so account sync is required. Keep the source and let sync discover any destination copy. |

For both providers, a cancellation before the guard exists needs no sync. After the guard exists, cancellation without a definitive provider result is uncertain, even if transport dispatch may not have started. A valid error body is a known failure only when the provider can prove it is a non-throttled rejection; otherwise the adapter returns `MailOperationError::CopyOutcomeUnknown`. A copy whose provider result was confirmed but whose cache transaction failed is not a provider failure. Return `MessageCopyOutcome::ConfirmedNeedsSync` and keep the guard unresolved.

### Cache identity and delta reconciliation

The cache key is `(account_id, folder_id, message_id)`. The copy transaction inserts the provider-returned ID under the destination folder and leaves `(source folder, source ID)` untouched. It copies source metadata and the encrypted body when available. If destination sync has already inserted the same ID, the transaction preserves destination values, fills only missing nullable metadata from the source, and copies the body only if the destination has none.

The next delta page uses the same account, folder, and message ID key. Its upsert updates the existing destination row instead of inserting a second row. The current `STORE_MESSAGE_METADATA_SQL` clears a cached body when delta metadata is stored, so destination sync may invalidate the copied body's local cache. This follows [ADR 0034](../../decisions/0034-invalidate-cached-message-bodies-after-delta-updates.md); opening the copy fetches its body again. The original row and body remain intact.

Sync is the only recovery for an uncertain response or cache failure. Do not create a speculative destination row with the source ID. Do not treat a missing source on a later retry as proof that the copy succeeded. Test a cached message just inside the persisted account-wide 90-day cutoff so the cache insertion and later destination sync use the same retention boundary.

### Idempotency

Copy is not idempotent. The specified Graph and EWS request shapes carry no application idempotency token. A repeated request can create another destination item even when the first request succeeded. A provider error on a later attempt cannot establish whether the first attempt created a copy.

After an uncertain result, the UI offers the existing Sync mail action and blocks another write until a complete account sync succeeds. The user can inspect the destination after sync and choose whether to start a new copy. The workflow does not retry automatically at any layer.

### What the user sees

- The reader offers `Copy to…` only when the active provider advertises `MailAction::Copy` and the source message is cached.
- The destination picker lists visible folders in the active account and omits the source folder. If no eligible folder remains, the command is unavailable with an explanation.
- After confirmation and cache commit, the source stays selected. The copy appears in the destination list when the user opens that folder.
- A known rejection shows the existing provider error and leaves the source unchanged.
- An uncertain result says that the copy may have completed and asks the user to sync mail before trying again. It does not offer a retry button that sends another Copy request.
- A confirmed provider copy that cannot be cached reports that sync is required. The source remains available while sync reconciles the destination.

The picker is native GPUI. The view calls the application workflow only; it does not read Graph or EWS responses and does not access SQLite.

### Where this design differs from the references

The pinned clients are read-only evidence. This design copies no implementation.

| Topic | Reference behavior | Einfach Mail choice | Reason |
| --- | --- | --- | --- |
| EWS request | Thunderbird's generic copy path sets `ReturnNewItemIds` when supported and uses a sync fallback when IDs are unavailable (`repos/thunderbird/rust/ews_xpcom/src/client/copy_move_operations/copy_move_item.rs:121-142,160-178`). | Always set `ReturnNewItemIds=true` and require exactly one usable ID. | The product floor is already Exchange 2013 SP1, and a response without an ID cannot seed the cache safely. |
| EWS response | Thunderbird filters out response items without IDs and does not require an exact one-item count (`copy_move_item.rs:147-158`). | Require one success response and one new ID for the one requested item. | The issue asks for one copy without duplicate cache rows. Partial success cannot be reported as confirmed. |
| Graph response handling | Thunderbird batches copies and collects returned IDs (`repos/thunderbird/rust/graph_xpcom/src/client/copy_message.rs:42-68`). It requests a resync when the returned ID count differs from the request count (`:74-88`). | Send one request per user action and require a complete response with the new ID and target folder. | ADR 0068 point 12 uses one item per request; exact identity lets the cache reconcile one copy. |
| Graph request shape | The Go SDK builder defines the message `copy` route at `repos/msgraph-sdk-go/users/item_messages_item_copy_request_builder.go:26-30`, returns a `Message` at `:41-47`, and models `destinationId` at `repos/msgraph-sdk-go/users/item_messages_item_copy_post_request_body.go:50-60,110-115`. `io-msgraph` uses the same route and body (`repos/io-msgraph/src/v1/rest/users/messages/copy.rs:1-42`). | Use Graph v1.0 with that route and body through the existing immutable-ID transport. | These clients agree on the operation shape. The app adds stricter response identity checks. |
| Wino | Its generated builder uses `/me/messages/{message-id}/copy` and returns a `Message` (`repos/wino-mail/src/Wino.Core/Outlook/Generated/Me/Messages/Item/Copy/CopyRequestBuilder.cs:26-48`); its body has `DestinationId` (`CopyPostRequestBody.cs:12-24`). No copy call was found in `OutlookSynchronizer.cs`. | Use the generated request shape as route and body evidence, but do not infer sync or cache behavior from Wino. | A request builder does not prove how a caller reconciles a copy. |

### Unverified statements

1. Which status the Microsoft Graph tenant returns for a successful copy. The Learn prose says `201 Created`; its response example says `200 OK`.
2. Whether every Graph tenant returns both a non-empty immutable `id` and `parentFolderId` in the copy response. The adapter treats missing identity or destination data as uncertain.
3. Whether Graph's v1.0 copy endpoint returns an immutable ID when the existing `Prefer: IdType="ImmutableId"` header is sent.
4. Whether delta sync reports a copied item in the destination folder with metadata that satisfies the existing cutoff and whether repeated syncs keep one row. The delta documentation describes folder changes; it does not prove this copy path against a tenant.
5. Whether each supported Exchange Server build returns one new ID with `ReturnNewItemIds=true` for a same-mailbox `CopyItem`.
6. Whether EWS copies retain every message property and body representation expected by the cache. The cache initially copies the source's sanitized metadata and encrypted body; destination sync remains authoritative for server metadata.
7. Whether EWS `CopyItem` affects read state, receipt state, or other server-side message behavior. The reviewed operation references do not settle those effects.
8. Whether Graph and EWS preserve the original received timestamp on a copy near the 90-day retention boundary. Live verification must include a cached item inside that boundary.
9. Whether a Graph `429 Too Many Requests` response can follow an applied copy. Microsoft Learn documents throttling but does not establish whether this operation was applied; observe only if a `429` occurs naturally.

### Live checks

Keep #499 open after implementation, add `needs-exchange-host`, and record the Graph tenant and Exchange host checks without IDs, addresses, message text, tokens, or host names.

Graph tenant:

1. Copy one cached synthetic message to another visible folder. Record the request path, `destinationId`, response status, returned immutable ID, and `parentFolderId`.
2. Confirm the source remains in its folder and one distinct copy appears in the destination after sync.
3. Sync the destination a second time and confirm the cache still has exactly one copy row under the returned ID.
4. Repeat with a cached message just inside the persisted account-wide 90-day cutoff. Confirm its copy remains visible after destination sync.
5. If a copy request naturally receives `429 Too Many Requests`, do not retry it. Record its `Retry-After` header, then sync and record whether one destination copy exists; never induce throttling for this check.

Exchange host:

1. Record the numeric Exchange build. Confirm Copy is unavailable below `15.0.847.32` and when the version is unknown.
2. Copy one cached synthetic message to another folder in the same mailbox. Confirm one `CopyItem` request with `ReturnNewItemIds=true` and one successful response with a distinct returned ID.
3. Confirm the source remains and one destination copy appears after sync. Sync the destination again and confirm the cache still has one row for the copy.
4. Repeat with a cached message just inside the persisted account-wide 90-day cutoff.
5. Observe the copied item's read, receipt, metadata, and body behavior. Keep any behavior not established by that run marked unverified.

A failing check keeps that provider's `Copy` capability out of its advertised action set until the behavior is corrected.

## Part 2. Pull request plan

Each unit is independently mergeable. Provider capability remains off until that provider's final unit. EWS stays out of `EWS_MAIL_ACTIONS` until the final EWS code commit.

### C1. Add the domain, workflow, and cache contract

Add `MailAction::Copy`, the provider and cache port methods, the guarded application workflow, and the transactional destination insert. Rename `MoveReconciliationGuard` to `MailSyncReconciliationGuard`. Keep both provider capabilities off. Add the native `Copy to…` destination picker behind the capability check only after at least one provider advertises Copy; this unit alone must expose no action. Follow ADR 0061's feature-first module layout and place private tests beside the modules they cover. Keep cross-layer workflow tests in persistence tests.

| Test | Observable assertion | Mutation that must fail |
| --- | --- | --- |
| `copy_without_capability_returns_before_write` | With valid references and a provider profile without Copy, the workflow returns `UnsupportedOperation`, sends no Copy request, and leaves the source and cache unchanged. | Dispatch `copy_message` after the capability lookup rejects Copy. |
| `copy_rejects_same_folder_destination_before_provider` | The caller-visible workflow returns `InvalidCopyDestination`, makes zero `MailProvider` calls, including `mail_capabilities`, and leaves the source and cache unchanged. | Mutation `omit_same_folder_validation`: the request reaches the capability lookup instead of returning the validation error. |
| `copy_rejects_cross_account_destination_before_provider` | The caller-visible workflow returns `AccountMismatch`, makes zero `MailProvider` calls, including `mail_capabilities`, and leaves the source and cache unchanged. | Mutation `skip_destination_account_validation`: the request reaches the capability lookup instead of returning the validation error. |
| `copy_rejects_invisible_destination_before_provider` | The caller-visible workflow returns `InvalidCopyDestination`, makes zero `MailProvider` calls, including `mail_capabilities`, and leaves the source and cache unchanged. | Mutation `skip_visible_folder_validation`: the request reaches the capability lookup instead of returning the validation error. |
| `unsupported_copy_capability_lookup_does_not_reserve_folders` | A controllable Copy capability lookup remains suspended while a supported `set_read_state` operation runs on the same source folder. The supported operation completes without `OperationInProgress`; after the lookup resolves as unsupported, Copy sends no provider request. The test observes public workflow results and does not inspect reservation state. | Mutation `reserve_folders_before_copy_capability_lookup`: the supported operation returns `OperationInProgress` while the unsupported lookup is suspended. |
| `copy_cache_inserts_new_id_and_retains_source_and_body` | The destination row uses the returned ID and contains copied metadata/body; the source row and body remain. | Delete the source or use its ID for the destination row. |
| `copy_cache_merge_keeps_existing_destination_values` | When sync already inserted the destination ID, keep destination metadata/body and fill only missing nullable metadata/body from the source. | Overwrite the destination's existing metadata or body. |
| `copy_delta_upsert_reconciles_one_destination_row` | Applying the destination delta for the returned ID updates the same key and leaves one row. | Insert the delta row without the existing `(account, folder, message ID)` conflict key. |
| `copy_outcome_unknown_preserves_error_and_requires_account_sync` | When the provider returns `MailOperationError::CopyOutcomeUnknown`, the workflow returns that exact error and another write returns `AccountSyncRequired` until a successful account sync completes. | Mutation `complete_guard_on_copy_outcome_unknown`: the next write succeeds before sync. |
| `copy_future_dropped_after_provider_dispatch_requires_account_sync` | A controllable synthetic provider signals that its Copy method has started, then stays pending. Drop the caller-visible workflow future. Assert exactly one Copy call and unchanged source and cache. Assert the next supported write returns `AccountSyncRequired`, complete a successful account sync, then assert the supported write succeeds. Dropping the future exercises `MailSyncReconciliationGuard::Drop`; the test observes workflow results and does not inspect private guard state. | Mutation `complete_copy_guard_when_workflow_future_is_dropped`: the next supported write succeeds before sync, so the test fails. |
| `copy_confirmed_cache_failure_returns_confirmed_needs_sync` | After the provider returns an exact copy ID and the cache transaction fails, the workflow returns `MessageCopyOutcome::ConfirmedNeedsSync`, keeps the source, and blocks another write until account sync. | Mutation `map_confirmed_cache_failure_to_copy_outcome_unknown`: the caller receives the wrong result variant. |
| `copy_near_persisted_90_day_cutoff_survives_destination_delta_without_duplicate` | A synthetic cached source just inside the persisted account-wide cutoff is copied. A later destination delta returns the same copy ID and the same received timestamp. The source remains, and exactly one destination row remains after sync. | Mutation `recompute_destination_cutoff_from_later_sync_time`: the destination delta drops the just-inside-cutoff copy, so the one-row assertion fails. |

### G1. Implement Graph Copy with capability off

Add the exact Graph request, response validation, and provider mapping. Do not advertise `MailAction::Copy` yet.

| Test | Observable assertion | Mutation that must fail |
| --- | --- | --- |
| `graph_copy_posts_v1_copy_with_destination_and_immutable_id` | One request uses `/v1.0/me/messages/{id}/copy`, JSON `destinationId`, and `Prefer: IdType="ImmutableId"`. | Use `/move`, omit the destination, or omit the preference. |
| `graph_copy_accepts_200_and_201_with_matching_new_identity` | Both documented status candidates confirm only with a non-empty new ID and matching `parentFolderId`. | Reject one status or accept a same-source ID or wrong folder. |
| `graph_copy_rejects_missing_or_malformed_identity_as_copy_outcome_unknown` | Missing ID, missing target, malformed body, same-source ID, and target mismatch map to `MailOperationError::CopyOutcomeUnknown` after one provider request. | Treat status alone as success or map an unconfirmed dispatched request to a different error. |
| `graph_copy_never_retries_an_uncertain_write` | A synthetic HTTP 429 maps to `MailOperationError::CopyOutcomeUnknown` after exactly one Graph Copy request. The C1 workflow test `copy_outcome_unknown_preserves_error_and_requires_account_sync` separately verifies that this error leaves account sync required. | Retry after HTTP 429 or classify it as a known failure. |

### G2. Enable Graph Copy and the native command

Advertise `MailAction::Copy` for Graph as the last code change in the Graph unit. Show the native `Copy to…` action only when the profile supports Copy. Keep EWS out of `EWS_MAIL_ACTIONS`.

| Test | Observable assertion | Mutation that must fail |
| --- | --- | --- |
| `graph_copy_command_lists_other_visible_account_folders` | The headless picker includes only visible folders in the active account and excludes the source. | Include the source or a folder from another account. |
| `headless_copy_picker_explains_when_no_destination_is_available` | With no other visible folder, the picker offers no active destination and explains why. | Leave a selectable source folder or show an unexplained empty picker. |
| `headless_copy_picker_is_keyboard_accessible_and_cancel_sends_no_write` | Keyboard focus enters the picker, moves through destinations, and Escape returns focus to the trigger without a provider write. | Require pointer input, lose focus on dismissal, or dispatch on cancel. |
| `graph_copy_command_requires_copy_capability` | Graph exposes the command when Copy is supported; a provider profile without Copy exposes no active command. | Show the command without checking the capability. |
| `graph_copy_workflow_caches_confirmed_destination_id` | A confirmed provider ID is inserted in the destination while the source remains. | Pass the source ID or route through `move_message`. |

### E1. Implement EWS CopyItem with capability off

Add one-item `CopyItem`, typed and raw response validation, and mapping of the new ID. Use the existing `Exchange2013_SP1` schema and product build gate, but do not add Copy to `EWS_MAIL_ACTIONS`.

| Test | Observable assertion | Mutation that must fail |
| --- | --- | --- |
| `ews_copy_item_requests_new_ids_for_one_source` | SOAP names one source ID, one destination folder, and `ReturnNewItemIds=true`. | Omit or set `ReturnNewItemIds=false`, or send multiple IDs. |
| `ews_copy_item_confirms_exactly_one_new_message_id` | Only matching `Success`/`NoError` response counts with one `Message` and a non-empty ID different from the source are confirmed. | Accept a warning, empty ID, same ID, extra item, or mismatched response count. |
| `ews_copy_item_maps_one_matching_error_as_failure` | One matching `Error` response with a non-`NoError` code is a known failure; malformed or mismatched error data is uncertain. | Treat an unverified error body as a known rejection. |
| `ews_copy_item_maps_unconfirmed_dispatch_to_copy_outcome_unknown` | A synthetic post-dispatch timeout, throttle, stopped worker, or malformed response sends exactly one `CopyItem`; dispatched unconfirmed results map to `MailOperationError::CopyOutcomeUnknown` and require account sync. | Mutation `map_unconfirmed_ews_copy_to_known_failure`: retry becomes possible without reconciliation. |

### E2. Enable EWS Copy under the existing build gate

Add `MailAction::Copy` to `EWS_MAIL_ACTIONS` as the final code commit of the EWS unit, only when the authenticated numeric product version meets `15.0.847.32`. Do not add a fallback when the server cannot return IDs.

| Test | Observable assertion | Mutation that must fail |
| --- | --- | --- |
| `ews_copy_capability_requires_known_minimum_build` | Copy is absent for an unknown or lower build and present at or above `15.0.847.32`. | Remove or lower the gate. |
| `ews_copy_workflow_refuses_when_action_is_unavailable` | A provider double without Copy gets no write call and the cache remains unchanged. | Bypass the application capability check. |
| `ews_copy_provider_refuses_before_soap_when_gate_is_off` | An EWS session below the gate sends no `CopyItem`. | Bypass the provider gate. |
| `headless_ews_copy_picker_requires_capability` | The command and picker appear only when the EWS profile advertises Copy. | Expose Copy when the action is absent. |

### Progress

- 2026-11-18: C1 adds the domain, workflow, provider-port, and transactional cache contract. Graph and EWS Copy capabilities remain off; no Graph tenant or live Exchange host ran.
- 2026-11-19: G1 implements Graph Copy request and response validation while leaving Graph and EWS Copy capabilities off. No Graph tenant or live Exchange host ran.
- 2026-11-19: G2 adds the Copy-capability-gated native picker, same-account visible destinations, and copy-specific pending, failure, and sync-recovery feedback. Graph advertises Copy as the final code change; EWS stays disabled. Headless synthetic tests cover cancellation, source retention, exact returned-ID caching, and recovery. No live Graph or EWS host ran. The two final-review notes on #499 are applied: the C1 concurrency evidence uses `set_message_read_state` at `crates/persistence/src/workflow_tests/mail/write_recovery.rs:43`, InvalidCopyDestination covers both folders, and the reservation-conflict branch is cited at `crates/application/src/shared/reservations.rs:72-78`.
- 2026-11-19: E1 implements one-item EWS `CopyItem` with `ReturnNewItemIds`, typed and raw response-count validation, strict copied-ID confirmation, and known-rejection versus unknown-outcome mapping. Synthetic request, response, rejection, and uncertain-dispatch tests pass. The required mutations each fail their targeted test. EWS Copy remains disabled; no live Exchange host ran.
- 2026-11-19: E2 advertises EWS Copy only when the authenticated numeric Exchange build is at or above `15.0.847.32`. The capability, workflow refusal, provider no-SOAP, and headless picker tests use synthetic data. No live Exchange host or Graph tenant ran. EWS Send and Reply remain disabled; keep #499 open for its live checks.

## Sources

- [Issue #499: Copy a message](https://github.com/1fach/einfach-mail/issues/499), open with no comments when this design brief was prepared. Its scope is one cached message copied to another folder, with sync reconciliation and no duplicate source row.
- ADR 0068, points 1-12, identity rules 1-7, and the 2026-11-17 and 2026-11-18 amendments.
- `crates/application/src/mail/workflow/actions.rs:190-233,454-459,510-550,620-645` and `crates/application/src/shared/reservations.rs:32-64,72-78` for folder action checks, capability lookup order, confirmed-ID cache flow, reservation behavior, the folder reservation conflict check, and the in-memory recovery guard.
- `crates/application/src/mail/cache.rs:448-468` and `crates/persistence/src/mail/store.rs:603-632` for the current move cache contract and transaction entry point.
- `crates/persistence/src/mail/store/sync.rs:149-231` for sync upsert identity and body invalidation.
- `crates/application/src/mail/workflow/sync.rs:16-68` and `crates/application/src/shared/recovery.rs:24-44` for the persisted account-wide 90-day cutoff and account recovery state.
- `crates/providers/microsoft-graph/src/wire/mail.rs:246-267` and `crates/providers/microsoft-graph/src/transport.rs:100-123` for the existing Graph move request and immutable-ID preference.
- Pinned `ews` 0.1.2: `types/copy_item.rs:12-19,58-85`; `types/common.rs:257-272,298-303,417-429`.
- `crates/providers/exchange-ews/src/provider/mail/move_item.rs:49-80,92-125` for the strict one-item response validation pattern; `crates/providers/exchange-ews/src/provider/session.rs:24-31` for the capability list that this design does not change.
- `repos/thunderbird/rust/ews_xpcom/src/client/copy_move_operations/copy_move_item.rs:121-142,160-178` for EWS request construction and copy response ID handling.
- `repos/thunderbird/rust/graph_xpcom/src/client/copy_message.rs:42-68,74-88,98-110` for Graph copy request batching, ID collection, count fallback, and the operation entry point.
- `repos/msgraph-sdk-go/users/item_messages_item_copy_request_builder.go:26-30,41-47` for the Graph Go SDK route and returned `Message`; `repos/msgraph-sdk-go/users/item_messages_item_copy_post_request_body.go:50-60,110-115` for its `destinationId` field; `repos/io-msgraph/src/v1/rest/users/messages/copy.rs:1-42` for the Rust route, body, and response shape.
- Wino's generated Graph request builder uses the `copy` path (`repos/wino-mail/src/Wino.Core/Outlook/Generated/Me/Messages/Item/Copy/CopyRequestBuilder.cs:26-48`) and destination body (`repos/wino-mail/src/Wino.Core/Outlook/Generated/Me/Messages/Item/Copy/CopyPostRequestBody.cs:12-24`). No message-copy call was found in `repos/wino-mail/src/Wino.Core/Synchronizers/OutlookSynchronizer.cs`.
- Microsoft Learn: [Graph message copy v1.0](https://learn.microsoft.com/en-us/graph/api/message-copy?view=graph-rest-1.0), read 2026-11-18 and rechecked 2026-11-19; [EWS CopyItem operation](https://learn.microsoft.com/en-us/exchange/client-developer/web-service-reference/copyitem-operation), [EWS CopyItemResponseMessage](https://learn.microsoft.com/en-us/exchange/client-developer/web-service-reference/copyitemresponsemessage), [EWS ReturnNewItemIds](https://learn.microsoft.com/en-us/exchange/client-developer/web-service-reference/returnnewitemids), [EWS SyncFolderItems operation](https://learn.microsoft.com/en-us/exchange/client-developer/web-service-reference/syncfolderitems-operation), and [Graph message delta v1.0](https://learn.microsoft.com/en-us/graph/api/message-delta?view=graph-rest-1.0), read 2026-11-18.
- Microsoft Learn, read 2026-11-19: [Graph errors](https://learn.microsoft.com/en-us/graph/errors). It documents `429` throttling and retry delay, but does not establish whether a copy may already have been applied.

## Skill findings for the implementation PR

| Skill | Finding applied to this design |
| --- | --- |
| `architect` | Kept domain IDs and capability in the domain, workflow sequencing in application, protocol validation in providers, and transaction ownership in persistence. |
| `how` | Followed the current move path from workflow through provider confirmation and cache transaction before proposing the copy path. |
| `why` | Preserved ADR 0068's one-item, per-capability, no-replay rules and the existing 90-day cache policy. |
| `blast-radius` | Identified the domain capability, application port/workflow, two providers, cache transaction, sync upsert, reservation timing, account cutoff, and native picker as affected boundaries. |
| `principle-make-operations-idempotent` | Copy cannot be made idempotent at the provider boundary, so adapters return `CopyOutcomeUnknown`, the workflow keeps sync recovery unresolved, and no layer replays the write. |
| `principle-model-the-domain` | Added a distinct `Copy` action and provider ID. `CopyOutcomeUnknown` and `ConfirmedNeedsSync` represent different states instead of one generic uncertain result. |
| `principle-exhaust-the-design-space` | Compared immediate cache insertion by returned ID with relying on a later sync; selected immediate insertion plus delta upsert reconciliation. |
| `principle-type-system-discipline` | Keeps `FolderReference`, `MessageId`, and `MailAction` distinct, names the copy-specific unknown error, and does not expose Graph JSON or EWS types through application ports. |
| `technical-writing` and `unslop` | Kept decisions, request contracts, outcomes, implementation plan, and unverified facts in separate sections; used concrete names and synthetic identifiers. |
| `rust-best-practices` | No Rust code or tests changed. The proposed ports use concrete domain types and `Result`; each implementation unit names caller-visible tests. |
| `rust-comments-rules` | No Rust comments or Rustdoc changed. |
| `clean-code-guard` | No production code changed. The plan keeps provider parsing at the boundary, avoids a generic forwarding abstraction, and makes cache failure visible to recovery. |
| `gpui-kit` and `gpui-kit-design-guides` | No UI code changed. The only UI decision is a capability-gated native destination picker; headless tests cover source exclusion and account scope. |
