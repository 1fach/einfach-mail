# Junk and not junk

- Status: accepted design for [issue #498](https://github.com/1fach/einfach-mail/issues/498); J1 Graph implementation is complete. EWS junk status remains disabled. [ADR 0068](../../decisions/0068-allow-ews-mail-writes-under-one-safety-contract.md) governs every EWS write.
- Verification: implementation and tests use synthetic fixtures only. No live Exchange host or Microsoft 365 tenant ran.

## Part 1. Design

### Decisions

| Decision | Choice | Reason |
| --- | --- | --- |
| D1 | Add a distinct `JunkStatus` domain enum with `Junk` and `NotJunk`, and a distinct `MailAction::SetJunkStatus`. | A status enum states intent without a context-dependent boolean. Junk is not a generic move: EWS `MarkAsJunk` also changes the sender’s Blocked Senders List. |
| D2 | Graph uses only the v1.0 message `move` endpoint, to the resolved Junk Email folder for `Junk` and Inbox for `NotJunk`. | The issue excludes beta `reportMessage`. Einfach Mail sends a folder-move request with no sender report or explicit filter-training signal. Whether Microsoft applies passive learning from folder placement is unverified. |
| D3 | EWS uses `MarkAsJunk` with `MoveItem=true` for both statuses on every supported EWS build. It sets `IsJunk=true` for `Junk` and `false` for `NotJunk`. | Microsoft documents that this moves to Junk Email or Inbox and adds or removes the sender from the Blocked Senders List. A plain `MoveItem` changes only the folder. |
| D4 | Do not use Thunderbird’s pre-2013 `MoveItem` fallback. Keep the EWS capability off below build `15.0.847.32`, the existing `Exchange2013_SP1` schema floor. | ADR 0068 point 2 disables every EWS write below that floor and does not allow lowering it without a new decision. An older fallback would contradict the accepted gate and omit sender blocking. |
| D5 | Resolve the destination before dispatch. The application maps `Junk` to `MailFolderKind::JunkEmail` and `NotJunk` to `MailFolderKind::Inbox`. | Graph needs the destination ID in its request. EWS chooses the destination from `IsJunk`, but the cache needs the matching folder reference. If the folder is absent or unresolved, fail before dispatch. |
| D6 | The workflow checks `SetJunkStatus` before any reservation, reserves the source, checks account sync readiness and the cached message, resolves the target, reserves it, and checks folder write readiness before dispatch. It then moves the cached row with the confirmed ID. | Reuse existing move recovery and cache transaction rules without routing the request through generic `Move` or `Delete` capability checks. |
| D7 | EWS applies ADR 0068 point 10 before `MarkAsJunk`. The fresh read requests `IsRead`, `IsReadReceiptRequested`, and the current `ChangeKey`; unsafe unread cases are refused before dispatch. | `MarkAsJunk` moves unread messages. Microsoft Learn does not document whether it sends a read receipt, so the conservative move rule remains. |
| D8 | Confirm a write only with exact provider evidence and one usable destination ID. On uncertainty, do not replay; require account sync and reconcile through normal deltas. | EWS returns `MovedItemId`; Graph returns the moved message resource. Both can end the source ID, and a second error would not establish what happened first. |
| D9 | The reader shows `Not junk` in Junk Email. It shows `Mark as junk` only for a non-draft message in a known folder other than Sent Items. Hide both for unresolved folder kinds. | This avoids treating an unresolved folder as Inbox or Junk Email and follows the reference command’s exclusion of drafts and sent messages. Both commands perform their stated action. |
| D10 | Explain provider behavior beside the real command. Graph says it moves to Junk Email and that Einfach Mail sends no sender report or explicit filter-training signal. EWS says it also adds or removes the sender in Exchange’s Blocked Senders List. | A folder move and sender blocking are different outcomes. Passive server-side learning from folder placement remains unverified. The list is not discoverable through EWS, and removing a sender requires a message from that sender to remain in the mailbox. The UI must not imply that Graph reports spam or EWS merely changes one folder. |

A generic move to Junk Email remains governed by `MailAction::Move`; it does not become a junk report. The dedicated junk command requires `SetJunkStatus`. This keeps EWS `MarkAsJunk` out of the generic Move menu.

### What the pinned `ews` crate provides

`Cargo.lock` pins `ews` 0.1.2. Its `types/mark_as_junk.rs:17-31` defines `MarkAsJunk` with `is_junk`, `move_item`, and `item_ids`; lines 41-90 define the typed response and `moved_item_id`. `types/common/response.rs:34-88` parses an EWS `Error` response into the generic response error without deserializing the success payload. No new dependency or EWS type is needed.

The operation still needs a second response-code/count parse like `provider/mail/move_item.rs:79-90,101-125`. Require one response message, `Success`, `NoError`, and one non-empty `MovedItemId`; compare the typed and response-code message counts.

### Data shapes and ownership

- `JunkStatus::{Junk, NotJunk}` belongs in `crates/domain`. The application maps it to `JunkEmail` or `Inbox`; provider XML and Graph JSON stay inside provider crates.
- `MailAction::SetJunkStatus` is distinct. Graph advertises it with its full-access mail actions. EWS adds it to `EWS_MAIL_ACTIONS` only after implementation is complete and only when the existing `meets_mail_write_minimum` gate passes.
- Add a dedicated `MailProvider::set_junk_status` operation accepting the source, message ID, status, and already-resolved destination folder ID, then returning the confirmed destination `MessageId`. Graph uses the folder ID in `move`; EWS uses the status in `MarkAsJunk` and the workflow uses the folder reference for cache placement.
- The application owns account and folder reservations, capability and sync checks, folder resolution, recovery transitions, and cache updates. It validates the destination before dispatch.
- `MailCache::move_message` receives the returned ID and moves the row and encrypted body in one transaction, as for `MoveItem`.
- The desktop owns the reader commands and provider-specific explanation. It does not call either provider directly.

| Value | Type and owner | Meaning |
| --- | --- | --- |
| Requested state | `JunkStatus::{Junk, NotJunk}` in the domain | Absolute user intent, not an untyped boolean. |
| Capability | `MailAction::SetJunkStatus` in the domain | Gates the dedicated junk command, independent of generic moves. |
| Destination | `MailFolderKind` selected by the application | `Junk` maps to Junk Email; `NotJunk` maps to Inbox. |
| Provider result | Checked `MessageId` from the provider | Graph returns its confirmed immutable ID; EWS returns `MovedItemId`. |

If the source folder is Junk Email, offer `Not junk`. In a known non-junk folder, offer `Mark as junk` only for a non-draft message outside Sent Items. With an unresolved source kind, sync must resolve the kind before either command appears. If the target folder is unavailable, the workflow returns the existing well-known-folder failure before a provider write.

### Graph v1.0 request and response

The application resolves Junk Email or Inbox first, then Graph sends one request through the existing immutable-ID transport:

```http
POST https://graph.microsoft.com/v1.0/me/messages/synthetic-message-id/move
Content-Type: application/json
Prefer: IdType="ImmutableId"

{"destinationId":"synthetic-junk-folder-id"}
```

For `NotJunk`, `destinationId` is `synthetic-inbox-folder-id`. The request contains no sender report, spam classification, or beta endpoint. The v1.0 move operation documents `201 Created` and a message resource; the adapter requires returned immutable `id` to match the source ID and `parentFolderId` to match the resolved destination.

Expected response shape:

```http
HTTP/1.1 201 Created
Content-Type: application/json

{"id":"synthetic-message-id","parentFolderId":"synthetic-junk-folder-id"}
```

The fields are the identifiers used by the adapter; no message content is requested or stored in the fixture. Existing Graph move parsing and `MessageMoveOutcomeUnknown` behavior remain the basis for response validation and recovery.

### EWS requests and responses

All requests use the existing `Exchange2013_SP1` SOAP header and one `EwsRequestSequence`. The provider first performs a fresh read for the exact item ID:

```xml
<m:GetItem xmlns:m="http://schemas.microsoft.com/exchange/services/2006/messages"
           xmlns:t="http://schemas.microsoft.com/exchange/services/2006/types">
  <m:ItemShape>
    <t:BaseShape>IdOnly</t:BaseShape>
    <t:AdditionalProperties>
      <t:FieldURI FieldURI="message:IsRead"/>
      <t:FieldURI FieldURI="message:IsReadReceiptRequested"/>
    </t:AdditionalProperties>
  </m:ItemShape>
  <m:ItemIds><t:ItemId Id="synthetic-message-id"/></m:ItemIds>
</m:GetItem>
```

The response must contain one `Message`, the requested ID, a non-empty `ChangeKey`, and `IsRead`. The receipt check follows [Receipts and the move](#receipts-and-the-move). Missing `IsRead` is `InvalidResponse`; unread with receipt `true` or no receipt value is `ReadReceiptRisk`. No `MarkAsJunk` request is dispatched in either case.

One synthetic read response used by the receipt tests is:

```xml
<m:GetItemResponse xmlns:m="http://schemas.microsoft.com/exchange/services/2006/messages"
                   xmlns:t="http://schemas.microsoft.com/exchange/services/2006/types">
  <m:ResponseMessages>
    <m:GetItemResponseMessage ResponseClass="Success">
      <m:ResponseCode>NoError</m:ResponseCode>
      <m:Items>
        <t:Message>
          <t:ItemId Id="synthetic-message-id" ChangeKey="synthetic-change-key"/>
          <t:IsRead>false</t:IsRead>
          <t:IsReadReceiptRequested>false</t:IsReadReceiptRequested>
        </t:Message>
      </m:Items>
    </m:GetItemResponseMessage>
  </m:ResponseMessages>
</m:GetItemResponse>
```

For `Junk`, the operation attributes and body are:

```xml
<m:MarkAsJunk xmlns:m="http://schemas.microsoft.com/exchange/services/2006/messages"
              xmlns:t="http://schemas.microsoft.com/exchange/services/2006/types"
              IsJunk="true" MoveItem="true">
  <m:ItemIds>
    <t:ItemId Id="synthetic-message-id" ChangeKey="synthetic-change-key"/>
  </m:ItemIds>
</m:MarkAsJunk>
```

For `NotJunk`, the same request uses the root attributes `IsJunk="false" MoveItem="true"`. The fresh `ChangeKey` is sent with the item ID. The operation moves the item to the server-selected Junk Email or Inbox folder; the request has no `ToFolderId`.

Expected one-item success shape:

```xml
<m:MarkAsJunkResponse xmlns:m="http://schemas.microsoft.com/exchange/services/2006/messages"
                      xmlns:t="http://schemas.microsoft.com/exchange/services/2006/types">
  <m:ResponseMessages>
    <m:MarkAsJunkResponseMessage ResponseClass="Success">
      <m:ResponseCode>NoError</m:ResponseCode>
      <m:MovedItemId Id="synthetic-moved-message-id" ChangeKey="synthetic-moved-change-key"/>
    </m:MarkAsJunkResponseMessage>
  </m:ResponseMessages>
</m:MarkAsJunkResponse>
```

The provider validates the SOAP response boundary and exact response count, maps the non-empty `MovedItemId` through the checked domain constructor, then returns that ID. It does not expose the EWS `ChangeKey` outside the provider. An `Error` response is handled under ADR 0068 point 3. A warning, malformed or incomplete body, unexpected response count, or unusable ID is uncertain.

### Receipts and the move

The [MarkAsJunk operation reference](https://learn.microsoft.com/en-us/exchange/client-developer/web-service-reference/markasjunk-operation), read 2026-11-18, documents `IsJunk`, `MoveItem`, the Junk Email/Inbox destinations, and the Blocked Senders List effect. It does not document read-receipt behavior. The same date’s [MarkAsJunkResponseMessage reference](https://learn.microsoft.com/en-us/exchange/client-developer/web-service-reference/markasjunkresponsemessage) documents the returned moved item ID. The [MoveItem reference](https://learn.microsoft.com/en-us/exchange/client-developer/web-service-reference/moveitem-operation) also gives no receipt suppression attribute or statement about receipts.

Apply the existing EWS receipt table before either junk status:

| Fresh `GetItem` state | Result |
| --- | --- |
| `IsRead=true` | Continue; receipt value may be absent. |
| `IsRead=false`, receipt value `false` | Continue. |
| `IsRead=false`, receipt value `true` | `ReadReceiptRisk`; send no write. |
| `IsRead=false`, receipt value absent | `ReadReceiptRisk`; send no write. |
| `IsRead` absent or malformed | `InvalidResponse`; send no write. |

A read message is allowed regardless of receipt value. No host evidence relaxes the unread cases. Graph retains its existing v1.0 move behavior; it does not update `IsRead` or request receipt suppression.

Microsoft Learn also states that EWS cannot enumerate the Blocked Senders List and that `IsJunk=false` needs an existing message from that sender. This workflow supplies the selected source message; if it is already gone, the fresh read fails and no write is sent.

### Outcomes

The classes and their order follow ADR 0068 point 3. Pre-dispatch failures are `Failed`; exact success is `Confirmed`; a throttled non-idempotent write and every other ambiguous post-dispatch result are `Uncertain`.

| Provider operation | Outcome | Evidence and result | Recovery marker and cache |
| --- | --- | --- | --- |
| Graph `Junk` or `NotJunk` | Confirmed | One `201` message resource, immutable `id` equal to the source ID, and `parentFolderId` equal to the resolved target. Return the source ID. | Move the cache row and body to the target; clear the move reconciliation guard after commit. |
| Graph `Junk` or `NotJunk` | Failed | A known rejection before dispatch or a valid error response. Return the mapped provider error. | Cache unchanged; no account sync required. |
| Graph `Junk` or `NotJunk` | Uncertain | Dispatch may have occurred, response is absent or malformed, or identity does not match. Return `MessageMoveOutcomeUnknown`; never replay. | Keep the source row and require complete account sync. Sync reconciles source deletion and destination creation. |
| EWS `Junk` or `NotJunk` | Confirmed | One `Success` response with `NoError` and one usable `MovedItemId`. Return that ID. | Move the cache row and body to the pre-resolved target; clear the move reconciliation guard after commit. |
| EWS `Junk` or `NotJunk` | Failed | Capability/version refusal, missing target, unsafe receipt state, invalid fresh read, pre-dispatch failure, or exactly one matching EWS `Error` response. | Cache unchanged; account sync guard stays ready. Receipt refusal sends no write. |
| EWS `Junk` or `NotJunk` | Uncertain | Throttled write, `Warning`, malformed or incomplete response, wrong response count, missing/invalid `MovedItemId`, post-dispatch transport failure, changed connection, or stopped worker. Return `MoveOutcomeUnknown`; never replay. | Keep source row and require complete account sync. Sync reconciles source deletion and destination creation. |

If the provider confirms the move but the cache transaction fails, return the existing confirmed-needs-sync outcome and require account sync. The cache must not guess the returned EWS ID.

### Recovery and cache identity

A confirmed result carries the destination message ID. Graph uses the immutable source ID; EWS uses `MovedItemId`. The application updates cache only after exact confirmation. The source ID is not used again after the transaction.

On uncertainty, the account sync guard blocks later writes until every folder completes a sync. The cache keeps its source row until sync reconciles it. If the operation succeeded, delta sync removes the source row and creates the moved row in Junk Email or Inbox. A second call with the old ID is never used to decide whether the first succeeded. This is the existing move recovery path in `crates/application/src/mail/workflow/actions.rs:355-385` and `crates/application/src/shared/recovery.rs`.

### Idempotency

Junk status is not safe to replay as a network write. Although `IsJunk` names a desired value, both operations move the source item, and EWS also changes the sender’s Blocked Senders List. After first success the source ID may no longer exist. `ErrorItemNotFound` on a second call does not prove whether the first call succeeded. No provider, transport, or workflow layer retries an uncertain write. After sync, the user can inspect the resulting folder and start a new action if needed.

### What the user sees

- In Junk Email, the reader offers `Not junk`. In a known non-junk folder, it offers `Mark as junk` only for a non-draft message outside Sent Items. With an unresolved source kind, sync must resolve the kind first.
- Graph moves to the selected folder with a v1.0 request. Its explanation says Einfach Mail sends no sender report or explicit filter-training signal and does not call beta `reportMessage`; passive server-side learning from folder placement remains unverified.
- EWS moves the item and changes the sender’s Blocked Senders List: marking junk adds the sender, and marking not junk removes the sender. Attach this explanation to the real command, not a separate control that does nothing.
- The EWS `Not junk` action uses the selected message as the reference for removing its sender. It cannot remove a blocked sender when no message from that sender remains in the mailbox.
- An unavailable destination or unsupported capability produces the existing typed failure before a write. An uncertain outcome shows the existing sync-required state and its working Sync mail action.
- The generic Move menu remains separate. Moving to Junk Email through that menu is an ordinary move and does not invoke EWS `MarkAsJunk`.

### Where this design differs from the references

The references are read-only behavior evidence; no code, comments, or file layout is copied.

| Topic | Reference behavior | Einfach Mail choice | Reason |
| --- | --- | --- | --- |
| EWS junk action | Thunderbird uses `MarkAsJunk` with `MoveItem=true` on Exchange 2013 and later, and falls back to a move on older versions (`repos/thunderbird/rust/ews_xpcom/src/client/mark_as_junk.rs:37-93,104-118`). | Use `MarkAsJunk` only when the existing 2013 SP1 capability floor passes. Below it, EWS junk status is unavailable. | ADR 0068 disables all EWS writes below build `15.0.847.32`; a `MoveItem` fallback would violate that contract and omit sender blocking. |
| Graph junk action | Thunderbird’s Graph helper moves to a caller-selected folder (`repos/thunderbird/rust/graph_xpcom/src/client/mark_as_junk.rs:34-38,61-73`). Wino uses beta `reportMessage` (`repos/wino-mail/src/Wino.Core/Synchronizers/OutlookSynchronizer.cs:3427-3441`). | Use the v1.0 move to Junk Email or Inbox; never call beta `reportMessage`. | The issue requires Graph v1.0. A folder move carries no explicit report/training instruction. |
| Target folder | Wino selects Junk Email or Inbox (`repos/wino-mail/src/Wino.Core/Services/WinoRequestProcessor.cs:279-311`). | Resolve the well-known folder before dispatch and use it for the Graph request and cache transaction. EWS uses the server-selected folder and matching resolved cache reference. | The cache must know the destination before a write whose outcome may be uncertain. |
| Reader command | Wino maps its junk command to “not junk” in Junk Email and “move to junk” elsewhere, except for drafts and Sent Items (`repos/wino-mail/src/Wino.Core.Domain/Models/Reader/ReaderCommandLayout.cs:136-138`). | Show one real command based on a resolved folder kind; hide both for unresolved kinds, drafts and Sent Items. | Do not guess the current state or expose a control that will refuse every click. |
| Sender blocking | Microsoft documents that EWS `MarkAsJunk` adds or removes the sender from the Blocked Senders List. The Graph request names a destination folder and contains no sender report or explicit training signal. | Explain the provider difference in the command surface. | Graph must not be described as reporting the sender. Passive server-side learning from folder placement remains unverified. |

### Unverified statements

1. Whether EWS `MarkAsJunk` with `MoveItem=true` sends a read receipt or a “deleted without being read” notice for unread mail. Microsoft Learn pages read 2026-11-18 describe the move and Blocked Senders List effects but do not discuss receipts. Keep ADR 0068 point 10’s refusal for unread messages that request a receipt or omit the receipt value. A live Exchange check is required before relaxing it.
2. Whether Exchange accepts the fresh `ChangeKey` in `MarkAsJunk` and rejects a stale one as a known failure. The typed request can carry it; Microsoft’s operation reference does not state conflict behavior.
3. Whether all supported Exchange hosts return exactly one `MarkAsJunkResponseMessage` with a usable `MovedItemId` for one item. The response reference documents `MovedItemId`, but no host has been tested.
4. Whether a Graph tenant returns the immutable ID and requested `parentFolderId` for both destinations. The adapter enforces this for its move path, but issue #34 tracks tenant verification.
5. Whether Microsoft Graph performs passive filter learning from Junk Email folder placement. Einfach Mail sends no report or training instruction and does not call `reportMessage`; only a test tenant or Microsoft documentation can establish server-side effects beyond the v1.0 move.
6. Whether every supported EWS mailbox exposes both Junk Email and Inbox through the well-known folder lookup. The workflow fails before dispatch when either is unavailable.

### Live checks

After the final implementation unit, leave #498 open, add `needs-exchange-host`, and post this checklist. Use synthetic test messages and omit addresses, IDs, tokens, and message text.

Graph test tenant:

1. Mark a synthetic message as junk. Confirm `POST /v1.0/me/messages/{id}/move`, the resolved Junk Email destination, `201`, and cache follow-through for the immutable ID.
2. Mark a synthetic message in Junk Email as not junk. Confirm a v1.0 move to Inbox and cache reconciliation.
3. Confirm no request uses `/beta/reportMessage` or sends sender-report or training data. Record passive server-side filter learning from folder placement as unverified unless Microsoft documents or confirms it.
4. Repeat sync after both operations and confirm the cache remains in the destination folder.

Exchange host:

1. Record the host build. Confirm `SetJunkStatus` is absent below `15.0.847.32` or for an unknown version, and present at or above the existing gate.
2. Mark a synthetic message as junk. Confirm one `MarkAsJunk` request with `IsJunk=true`, `MoveItem=true` and fresh `ChangeKey`; one `NoError` response with `MovedItemId`; the Junk Email location; cache follow-through; and the Blocked Senders List effect through an Exchange client.
3. Mark that test message as not junk. Confirm `IsJunk=false`, `MoveItem=true`, Inbox location, returned ID and cache follow-through, and removal from the Blocked Senders List.
4. Test read and unread synthetic messages. Record the receipt fields; confirm read messages proceed, unread messages with receipt `true` or missing are refused with no `MarkAsJunk`, and missing `IsRead` is invalid. Confirm no receipt for allowed unread cases.
5. In the approved test mailbox, observe whether moving an unread receipt-requesting message with `MarkAsJunk` sends a receipt. Keep the production guard until a reviewed change uses the result.
6. Interrupt one test write after dispatch. Confirm no replay, account sync requirement, and sync reconciliation of source and destination.
7. Repeat sync after each confirmed status change and confirm the cache stays reconciled.

## Part 2. Pull request plan

Each unit is independently mergeable. A provider capability stays off until the final code commit of that provider’s unit.

### J1. Add Graph junk status

Add `JunkStatus`, `MailAction::SetJunkStatus`, the application workflow and provider port, then Graph v1.0 moves and reader commands. Keep EWS out of `EWS_MAIL_ACTIONS`; its provider method returns `UnsupportedOperation` while the capability is absent. Turn on the Graph action only in the final code commit of J1. Update current-state docs to describe Graph’s v1.0 folder-move request and its unverified tenant check.

Planned synthetic tests and mutation checks:

| Test | Observable assertion | Mutation that must fail the test |
| --- | --- | --- |
| `graph_junk_status_moves_to_resolved_junk_email` | The captured request is `POST /v1.0/me/messages/{id}/move` with the immutable-ID preference and resolved Junk Email `destinationId`; the confirmed ID and destination are reflected in cache. | Map `Junk` to Inbox or omit the immutable-ID preference. |
| `graph_not_junk_status_moves_to_resolved_inbox` | The captured move names the resolved Inbox ID and the confirmed message is cached in Inbox. | Map `NotJunk` to Junk Email. |
| `graph_junk_status_uses_v1_move_without_report_message` | The only request is the v1.0 move with a destination ID; no `/beta/reportMessage`, sender report, or training field is sent. | Replace the v1.0 move with beta `reportMessage`. |
| `reader_junk_status_commands_require_resolved_eligible_source` | Headless reader actions match the resolved source kind and capability; unresolved folders, drafts, and Sent Items expose neither command. | Expose a command for an unresolved or excluded message. |
| `junk_status_write_requires_capability` | Without `SetJunkStatus`, the workflow sends zero provider writes and leaves the cached message unchanged. | Dispatch before checking the capability. |

### J2. Implement EWS MarkAsJunk with the capability off

Add the fresh read and receipt rule, one-item `MarkAsJunk` request, typed and response-code validation, and `MovedItemId` mapping. Keep the capability out of `EWS_MAIL_ACTIONS`. Use these synthetic tests and mutation checks:

| Test | Observable assertion | Mutation that must fail the test |
| --- | --- | --- |
| `ews_mark_as_junk_request_moves_item_and_returns_moved_id` | The fresh item ID and `ChangeKey` are sent with `IsJunk=true` and `MoveItem=true`; one `NoError` response returns the new ID. | Send `MoveItem=false` or the wrong `IsJunk` value. |
| `ews_mark_as_not_junk_request_moves_item_and_returns_moved_id` | The request sends `IsJunk=false` and `MoveItem=true`, and maps the returned `MovedItemId`. | Send `IsJunk=true`. |
| `ews_mark_as_junk_refuses_unread_receipt_risk_before_write` | For unread messages with receipt `true` or missing, the provider returns `ReadReceiptRisk` after the fresh read and sends zero `MarkAsJunk` requests. | Remove the receipt guard. |
| `ews_mark_as_junk_rejects_missing_read_state_before_write` | Missing `IsRead` returns `InvalidResponse` and sends zero `MarkAsJunk` requests. | Treat missing `IsRead` as a safe value. |
| `ews_mark_as_junk_requires_one_confirmed_moved_item_id` | Missing, empty, multiple, or non-`NoError` response identity is not confirmed; a valid single response exposes its `MovedItemId`. | Accept a response without exactly one usable ID and one successful response message. |
| `junk_status_with_new_provider_id_updates_cache` | A provider-returned ID different from the source ID becomes the cache key in the destination folder with the message body preserved. | Keep the source ID or discard the returned ID. |
| `ews_mark_as_junk_does_not_retry_uncertain_write` | A post-dispatch transport loss yields an uncertain result after exactly one write request. | Retry the write after an uncertain response. |

Also cover explicit EWS errors, warnings, malformed or incomplete responses, stale change keys, and the allowed read/unread receipt cases with synthetic responses and request-count assertions.

### J3. Enable EWS junk status

After J2 passes review, add only `MailAction::SetJunkStatus` to `EWS_MAIL_ACTIONS` under the existing `meets_mail_write_minimum` gate as the last code commit. Update status, architecture, product brief, roadmap, README, and this design’s Progress list to say the feature is implemented and remains unverified against a live Exchange host. Merge with `Refs #498`, leave the issue open, then add `needs-exchange-host` and the live checklist above.

Planned synthetic tests and mutation checks:

| Test | Observable assertion | Mutation that must fail the test |
| --- | --- | --- |
| `ews_profile_advertises_junk_status_only_at_or_above_minimum_build` | The capability is absent for unknown and below-minimum builds and present at and above `15.0.847.32`. | Remove or lower the `meets_mail_write_minimum` gate. |
| `ews_junk_status_with_capability_off_sends_no_write` | An application workflow queries capabilities from a provider double that omits `MailAction::SetJunkStatus`. The double's `set_junk_status` write method records the call and returns success if invoked. The workflow returns `UnsupportedOperation` after the read-only capability query, makes zero calls to that write method, and leaves the cached message unchanged. | Remove or bypass the application's `SetJunkStatus` check. The double records the unexpected write call, so this workflow test fails. |
| `ews_mark_as_junk_provider_gate_refuses_when_capability_off` | Build the concrete EWS session profile with `profile_for(..., None)` so it omits `MailAction::SetJunkStatus`. The synthetic `GetItem` SOAP reply has a successful `IsRead=true` item and an outer `ServerVersionInfo` at the minimum supported build. Assert that the provider returns `UnsupportedOperation` and sends zero `MarkAsJunk` SOAP requests. | Remove or bypass the provider's `require_mail_action(MailAction::SetJunkStatus)` gate. The fresh read then passes the version and receipt checks, so the test observes a `MarkAsJunk` request and fails. |
| `headless_ews_junk_status_commands_require_the_capability` | With the EWS capability present, the eligible reader command appears; without it, neither junk command appears. | Remove `SetJunkStatus` from the EWS action set or show the command without the capability. |

### Progress

- 2026-11-18: Design proposed and ADR 0068 amended. No live Exchange host or Microsoft 365 tenant ran.
- 2026-11-18: J1 implements a dedicated Graph `SetJunkStatus` capability and reader command. Graph sends a v1.0 move to the resolved Junk Email or Inbox folder through immutable-ID transport and caches the confirmed message ID. Synthetic provider, cache, capability, EWS-off, and headless reader checks pass. EWS `SetJunkStatus` remains absent from `EWS_MAIL_ACTIONS`, and its provider returns `UnsupportedOperation`. No live Microsoft 365 tenant ran; the app sends no sender report or explicit filter-training instruction, and passive server-side learning from folder placement remains unverified.
- 2026-11-18: J2 adds EWS `MarkAsJunk` behind the existing `SetJunkStatus` provider gate. The provider reads fresh item identity and receipt state, sends one write, and returns only the validated destination ID. Synthetic tests cover receipt refusals, response outcomes, cache identity, behavior when the capability is off, and no retry. `EWS_MAIL_ACTIONS` remains unchanged, so EWS still returns `UnsupportedOperation`. No live Exchange host ran.
- 2026-11-18: J3 adds `SetJunkStatus` to `EWS_MAIL_ACTIONS` under the existing `15.0.847.32` build gate. Eligible reader commands explain that Mark as junk adds the sender to the Blocked Senders List and Not junk removes it. Synthetic tests cover capability thresholds, workflow and provider refusals, cache state, and headless command eligibility. No live Exchange host ran; #498 remains open and its host checklist is still outstanding.

## Sources

- [Issue #498: Junk and not junk](https://github.com/1fach/einfach-mail/issues/498), including its 2026-11-18 comment requiring point 10 to name `MarkAsJunk`.
- ADR 0068 and the #492 design sections on operation capabilities, returned IDs, receipts, outcomes, recovery, and verification.
- `repos/thunderbird/rust/ews_xpcom/src/client/mark_as_junk.rs:37-93,104-118`.
- `repos/thunderbird/rust/graph_xpcom/src/client/mark_as_junk.rs:34-38,61-73`.
- `repos/wino-mail/src/Wino.Core/Services/WinoRequestProcessor.cs:279-311`.
- `repos/wino-mail/src/Wino.Core.Domain/Models/Reader/ReaderCommandLayout.cs:136-138`.
- `repos/wino-mail/src/Wino.Core/Synchronizers/OutlookSynchronizer.cs:3427-3441`.
- Pinned crate `ews 0.1.2`: `types/mark_as_junk.rs:17-31,41-90`; `types/common/response.rs:34-88`.
- Microsoft Learn, read 2026-11-18: [MarkAsJunk operation](https://learn.microsoft.com/en-us/exchange/client-developer/web-service-reference/markasjunk-operation), [MarkAsJunkResponseMessage](https://learn.microsoft.com/en-us/exchange/client-developer/web-service-reference/markasjunkresponsemessage), [Graph message move v1.0](https://learn.microsoft.com/en-us/graph/api/message-move?view=graph-rest-1.0).
- `crates/providers/microsoft-graph/src/transport/worker.rs:293-295` and `transport.rs:100-123` for existing immutable-ID request handling.
- `crates/providers/exchange-ews/src/transport/soap.rs:9-18` for the `Exchange2013_SP1` request schema.
- `crates/providers/exchange-ews/src/provider/mail/move_item.rs:79-90,101-125` for typed and response-code/count validation.
- `crates/application/src/mail/workflow/actions.rs:355-385` and `crates/application/src/shared/recovery.rs` for move reconciliation.
