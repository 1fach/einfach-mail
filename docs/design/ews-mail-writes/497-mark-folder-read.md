# Mark all messages in a folder as read

- Status: accepted design for [issue #497](https://github.com/1fach/einfach-mail/issues/497), written on 2026-11-19. This document enables no provider capability. [ADR 0068](../../decisions/0068-allow-ews-mail-writes-under-one-safety-contract.md) governs the EWS write.
- Scope: one explicit mark-read action for one selected folder on Graph and EWS. This design adds no code, tests, dependencies, or cache state.

People can confirm a folder-wide action, see whether the provider confirmed it, and sync the folder before cached unread counts change. Graph reports per-message counts. EWS reports only the folder-level response. No live Graph tenant or Exchange host ran this action.

## Part 1. Design

### Decisions

| # | Decision | Reason |
| --- | --- | --- |
| D1 | Add `MailAction::MarkFolderRead` as a distinct provider-neutral action. Graph and EWS advertise it only in their final implementation units. The design and earlier implementation units leave both capabilities off. | `SetReadState` changes one message. A separate action lets the workflow and UI gate the folder-wide write independently. |
| D2 | Mark only the selected folder. Do not include child folders, and do not derive the target set from cached messages or the cached unread count. | The request names one folder. The persisted message cache has a 90-day window and may omit older server-side unread messages. |
| D3 | Use EWS `MarkAllItemsAsRead` once with one folder ID, `ReadFlag=true`, and `SuppressReadReceipts=true`. Keep the authenticated numeric product-version floor at `15.0.847.32`, request the existing `Exchange2013_SP1` schema, and add no older-server fallback. | Microsoft added the operation in Exchange Server 2013. ADR 0068 keeps every EWS write above the existing 2013 SP1 numeric floor. The request itself supports receipt suppression. |
| D4 | For Graph, enumerate the complete server-side unread set before sending any write. Use Graph v1.0 `GET /me/mailFolders/{folder-id}/messages` with `$filter=isRead eq false`, `$select=id,isReadReceiptRequested`, and `$top=1000`. Follow validated `@odata.nextLink` values through the existing 1,000-page and 64 MiB response budget. | Writing while paging would change the filter being traversed. The full ID set and receipt state must be known before the first PATCH. Microsoft documents the message-list page-size range as 1 to 1,000. |
| D5 | Send Graph updates in sequential JSON batches of at most 20 subrequests. Each subrequest is a v1.0 `PATCH /me/messages/{id}` with `{"isRead":true}`. Correlate responses by the unique batch request ID, validate the complete response set, and inspect each status and body. | Microsoft Graph limits JSON batches to 20 requests and permits response order to differ from request order. An outer batch `200` does not confirm every subrequest. |
| D6 | After the first Graph batch with a failed or uncertain subresponse, send no later batch. Never retry a dispatched write, including a `429`. Count later messages as not attempted. | A state-setting PATCH is idempotent, but ADR 0068 leaves retries to a new user action. A failure can stop work without hiding which messages were never sent. |
| D7 | Before any Graph PATCH, refuse the whole action with `ReadReceiptRisk` if any unread item has `isReadReceiptRequested=true` or the property is missing, null, or invalid. Send zero PATCH requests and never change `isReadReceiptRequested`. | The Graph update reference documents `isRead` but no receipt-suppression control. A confirmation does not remove this safety gate. |
| D8 | Return a provider-neutral report that distinguishes no unread messages, folder-level status, and item counts. Keep provider operation status separate from whether folder sync is still required. | EWS returns one folder-level response without message IDs or counts. Graph can count each enumerated message. The two facts should not be collapsed into one status. |
| D9 | Commit the existing folder write marker before provider dispatch. Do not update cached messages or unread counts optimistically. The existing folder delta transaction remains authoritative and clears the marker only when the folder's page chain completes. | The server is the source of read state. The current persistence adapter already applies delta changes and clears a marker in the completion transaction. No new durable state or migration is needed. |
| D10 | Clear the marker for a Graph no-unread result, receipt-risk refusal, complete preflight failure, or complete all-failed result where every unread item has an explicit failure (`failed = total`, `not_attempted = 0`) and no item is confirmed or uncertain. Keep it after any confirmation, uncertainty, partial or unattempted result, or full provider confirmation until a complete folder delta sync. Keep it after every dispatched EWS result, including a well-formed error, until that sync. | Graph can identify known per-item failures. EWS cannot tell which messages changed, and Microsoft does not document atomicity for the folder operation. |
| D11 | Treat an explicit EWS `Error` with a non-`NoError` code as `Failed`; treat a malformed response, warning, lost response, or response-count mismatch as `Uncertain`. In both cases, retain the marker after dispatch. | The folder response does not report per-item results. The design does not claim that an EWS error left every message unchanged. |
| D12 | Use a capability-gated, keyboard-accessible folder command and an explicit confirmation that names the selected folder and states that all currently unread messages in it will be marked read. The buttons are `Cancel` and `Mark all as read`. | The scope is broad and the action is not an ordinary one-message toggle. Users must be able to see the target and consequence before dispatch. |
| D13 | Do not add meeting accept, reply, or cancel behavior. EWS `MarkAllItemsAsRead` applies to folder items. The precise effect on meeting-message read state remains unverified and gets a live host check. | `MeetingRequest` has an `IsRead` property, but the reviewed operation documentation does not state how the operation handles meeting-message item types. Issue #554 keeps meeting actions out of scope. |

### What the pinned `ews` crate provides

`Cargo.lock` pins `ews` 0.1.2. Its `src/types/mark_all_read.rs` defines `MarkAllItemsAsRead { read_flag, suppress_read_receipts, folder_ids }` and an empty `MarkAllItemsAsReadResponseMessage` type at lines 9-28. The operation type is present; the response type is not missing. The provider must still parse and validate the raw response code and compare the typed and raw response-message counts.

| Need | `ews` 0.1.2 type | Result |
| --- | --- | --- |
| One folder with read and receipt settings | `mark_all_read::MarkAllItemsAsRead` | Present. `folder_ids` accepts one `BaseFolderId`; no change key is required by the operation. |
| Typed response message | `MarkAllItemsAsReadResponseMessage` | Present and empty. `ResponseClass` carries the typed success, warning, or error class. |
| Raw response code and count | Provider-side response parsing | Must be checked against the typed response, following the existing strict EWS response parsers. |

### Data shapes and ownership

The sketches show contracts, not complete code.

| Value | Type and owner | Meaning |
| --- | --- | --- |
| Capability | `MailAction::MarkFolderRead` in `crates/domain` | A provider supports an explicit folder-wide mark-read operation. |
| Target | `FolderReference` in the application call | The one visible folder selected by the user. |
| Provider report | `MarkFolderReadReport` in `crates/application` | `NoUnread`, `FolderLevel(MarkFolderReadStatus)`, or `Items(MarkFolderReadCounts)`. EWS returns `FolderLevel`; Graph returns `Items`. |
| Graph counts | `MarkFolderReadCounts` in `crates/application` | `total`, `confirmed`, `failed`, `uncertain`, and `not_attempted`. These counts partition the server unread set: `total = confirmed + failed + uncertain + not_attempted`. |
| Reconciliation | `MarkFolderReadReconciliation` in `crates/application` | `NotRequired` or `FolderDeltaRequired`. This reports cache recovery separately from the provider result. |
| Workflow result | `MarkFolderReadOutcome { report, reconciliation }` in `crates/application` | The user-visible provider report and whether a complete folder delta sync is still required. |

```rust
pub enum MarkFolderReadReport {
	NoUnread,
	FolderLevel(MarkFolderReadStatus),
	Items(MarkFolderReadCounts),
}

pub enum MarkFolderReadStatus {
	Confirmed,
	Failed,
	Uncertain,
}

pub struct MarkFolderReadCounts {
	total: usize,
	confirmed: usize,
	failed: usize,
	uncertain: usize,
	not_attempted: usize,
}

pub enum MarkFolderReadReconciliation {
	NotRequired,
	FolderDeltaRequired,
}

pub struct MarkFolderReadOutcome {
	report: MarkFolderReadReport,
	reconciliation: MarkFolderReadReconciliation,
}
```

The application port takes one `FolderReference` and returns `Result<MarkFolderReadReport, MailOperationError>`. `MailWorkflow::mark_folder_read` returns `Result<MarkFolderReadOutcome, MailWorkflowError>`. Graph preflight errors such as `ReadReceiptRisk` remain errors because no item write has started. Graph and EWS reports cover dispatched results. Keep a provider-neutral type public only when a provider adapter or the desktop needs it across the application boundary. Keep struct fields private and expose only the read-only accessors the desktop needs.

The domain owns the capability. The application owns capability checks, folder reservations, marker transitions, and the workflow result. Each provider parses its own external responses and returns the provider-neutral report. Persistence owns the existing folder marker and delta transaction. The desktop renders the selected folder, confirmation, pending state, and result. It does not call a provider or write the cache directly.

### Request and result flow

1. The desktop offers the action only when the account profile supports `MailAction::MarkFolderRead`. It uses the selected folder reference and does not inspect the cached unread count to decide visibility.
2. The confirmation names that folder and warns that every currently unread message in it will be marked read. Cancel closes the dialog and calls no mark-folder-read workflow.
3. The application validates the account and selected-folder reference, checks the capability before reserving or writing a marker, checks account and folder sync guards, and commits the folder marker.
4. The provider performs its preflight and write. A Graph preflight or receipt refusal dispatches no PATCH. A Graph no-unread result dispatches no PATCH. EWS sends one folder request.
5. The application keeps or clears the marker using D10. It never mutates cached message read state for this action.
6. A complete delta page chain applies server read-state changes and clears the folder marker in the same cache transaction. An incomplete or interrupted chain leaves the marker in place.

The existing single-message workflow checks capability before its reservation and marker (`crates/application/src/mail/workflow/actions.rs:79-99`), then commits the marker in `prepare_message_write` (`:675-695`). A complete delta round clears the marker with the delta link (`crates/persistence/src/mail/store/sync.rs:380-406`). Folder-wide work needs a separate workflow branch because EWS failure and Graph item counts have different marker rules.

### Graph v1.0 request and response

Enumerate the selected server folder before the first update:

```http
GET /v1.0/me/mailFolders/folder-a/messages?$filter=isRead%20eq%20false&$select=id,isReadReceiptRequested&$top=1000
```

```json
{
  "value": [
    { "id": "message-a", "isReadReceiptRequested": false },
    { "id": "message-b", "isReadReceiptRequested": false }
  ],
  "@odata.nextLink": "https://graph.microsoft.com/v1.0/me/mailFolders/folder-a/messages?$filter=isRead%20eq%20false&$select=id,isReadReceiptRequested&$top=1000&$skiptoken=synthetic-continuation-token-01"
}
```

The IDs, receipt values, and continuation token are synthetic. This `@odata.nextLink` is an opaque example that retains the initial `$filter`, `$select`, and `$top` parameters. Follow the entire server-provided URL unchanged through the existing `PageTraversal` and `GraphAuthority::opaque_link` checks (`crates/providers/microsoft-graph/src/wire/pagination.rs:13-120`). Do not extract or construct `$skip` or other continuation values. A repeated or invalid link, response parse failure, or page/byte limit failure stops before any PATCH and clears the marker. Do not start writes until every page has been collected and every unread record passes receipt preflight.

Send sequential batches of at most 20:

```http
POST /v1.0/$batch
Content-Type: application/json
```

```json
{
  "requests": [
    {
      "id": "1",
      "method": "PATCH",
      "url": "/me/messages/message-a",
      "headers": { "Content-Type": "application/json" },
      "body": { "isRead": true }
    }
  ]
}
```

```json
{
  "responses": [
    { "id": "1", "status": 200, "body": { "id": "message-a", "isRead": true } }
  ]
}
```

The response body is a required confirmation shape for this design, not a verified tenant response. Count a request as confirmed only when its unique matching batch ID appears once, its subresponse is `200`, and its body parses with `isRead=true`. The Graph update reference documents a `200` response with an updated message object but does not show this exact field in its response example. Until a Graph tenant check confirms it, any absent, malformed, or mismatched `isRead` value is `Uncertain`.

| Graph response | Classification | Stop and recovery |
| --- | --- | --- |
| Complete response set; matching `200`; body has `isRead=true` | Confirmed | Continue to the next batch. Keep the marker until folder delta sync. |
| Complete response set; matching known `4xx`, including `429` | Failed | Stop later batches. Count queued messages as not attempted. Clear the marker only when every unread item has an explicit failure and `not_attempted = 0`; otherwise keep it. |
| Matching `5xx`, unknown status, or `200` without exact read-state confirmation | Uncertain | Stop later batches. Keep the marker. |
| Missing, duplicate, unexpected, or malformed subresponse, malformed response set, non-`200` outer response, or lost response after dispatch | Uncertain | Treat every request in the affected batch as uncertain. Stop later batches and keep the marker. |
| Graph request is proven not dispatched | No report | Clear the marker and return the provider error. |

When the complete response set is valid, classify each subresponse separately. If the response-set integrity check fails, classify the whole affected batch as uncertain rather than trusting a partial set. The service may return subresponses in a different order, so response array position never identifies a message.

Graph returns `NoUnread` for an empty enumeration and `Items(counts)` for a non-empty set. Report full confirmation only when every item is confirmed. A complete all-failed result has `failed = total`, `not_attempted = 0`, and no confirmed or uncertain items. Keep the marker for every other result, including a failed first batch with later messages not attempted. Show all five counts so the user can distinguish known failures from work the provider never received.

### EWS request and response

Send one typed request for the selected folder:

```xml
<s:Envelope xmlns:s="http://schemas.xmlsoap.org/soap/envelope/"
            xmlns:m="http://schemas.microsoft.com/exchange/services/2006/messages"
            xmlns:t="http://schemas.microsoft.com/exchange/services/2006/types">
  <s:Header>
    <t:RequestServerVersion Version="Exchange2013_SP1" />
  </s:Header>
  <s:Body>
    <m:MarkAllItemsAsRead>
      <m:ReadFlag>true</m:ReadFlag>
      <m:SuppressReadReceipts>true</m:SuppressReadReceipts>
      <m:FolderIds>
        <t:FolderId Id="folder-a" />
      </m:FolderIds>
    </m:MarkAllItemsAsRead>
  </s:Body>
</s:Envelope>
```

`folder-a` is synthetic. The authenticated session must have numeric `ServerVersionInfo` at or above `(15, 0, 847, 32)`. Keep the existing `Exchange2013_SP1` request schema (`crates/providers/exchange-ews/src/transport/soap.rs:9-18` and `wire/version.rs:21-32`). Do not use `RequestServerVersion` as product-version evidence, lower the floor, or fall back to per-message updates.

```xml
<s:Envelope xmlns:s="http://schemas.xmlsoap.org/soap/envelope/"
            xmlns:m="http://schemas.microsoft.com/exchange/services/2006/messages"
            xmlns:t="http://schemas.microsoft.com/exchange/services/2006/types">
  <s:Body>
    <m:MarkAllItemsAsReadResponse>
      <m:ResponseMessages>
        <m:MarkAllItemsAsReadResponseMessage ResponseClass="Success">
          <m:ResponseCode>NoError</m:ResponseCode>
        </m:MarkAllItemsAsReadResponseMessage>
      </m:ResponseMessages>
    </m:MarkAllItemsAsReadResponse>
  </s:Body>
</s:Envelope>
```

Confirm success only when the typed and raw parsers each report exactly one response message, the typed class is `ResponseClass::Success`, and the raw response code is `NoError`. A single matching `ResponseClass::Error` with the same non-`NoError` code is `Failed`. Treat warnings, contradictory class and code, missing or extra messages, malformed XML, response-count mismatch, and post-dispatch transport loss as `Uncertain`. Ignore server-provided message text. Do not claim that a failed folder request left all messages unchanged.

### Receipt safety, cache state, and retries

Graph must finish enumeration and inspect every unread item's `isReadReceiptRequested` before dispatch. If any value is true, missing, null, or invalid, return `ReadReceiptRisk` and send zero PATCH requests. Do not alter the receipt property. The refusal changes no message through this operation and clears its marker.

EWS does not enumerate individual items. It sends `SuppressReadReceipts=true` in the folder request. Graph's documented update body has no suppression setting. The Graph receipt behavior for an unread message whose receipt property is false remains unverified until a controlled tenant check.

The provider report describes what the server returned. The reconciliation value describes the cache. Graph keeps the marker after any confirmed or uncertain item, any `not_attempted` item, and full confirmation. It clears the marker after no unread messages, a refusal or read failure before dispatch, or a complete all-failed result where every unread item has an explicit failure and `not_attempted = 0`. EWS keeps the marker after every dispatched outcome because one folder response cannot identify changed messages. In both cases, the next complete folder delta sync is the only cache reconciliation path.

Setting `isRead=true` is an absolute, idempotent state change. No layer replays a dispatched request. Once sync clears the marker, the user may explicitly try again. Graph enumerates the unread set again. A Graph page chain is not an atomic snapshot, so changes made by another client during enumeration may race with this operation. Counts describe the set observed by the completed enumeration; the later delta sync reconciles the cache.

### What the user sees

Show a labeled action in the selected folder's native pane, only when the account profile supports `MarkFolderRead`. Do not hide it because the cached unread count is zero; that count may not include server messages outside the 90-day cache. Keep the action keyboard accessible and do not use a disabled-looking control without an explanation.

The confirmation names the selected folder and says: “All currently unread messages in this folder will be marked as read.” The actions are `Cancel` and `Mark all as read`. Cancel closes the dialog and makes no provider write call.

| Result | Feedback |
| --- | --- |
| Graph has no unread items | “This folder has no unread messages.” |
| A provider request is in flight | “Marking all currently unread messages in {folder} as read…” |
| Provider confirms the request | “The server confirmed the request for {folder}. Sync this folder to update cached unread counts.” |
| Graph has a complete all-failed result | Say that each attempted request failed and no message was confirmed. Show all five counts. |
| Graph returns confirmed or uncertain items | Say that some messages may have changed. Show total, confirmed, failed, uncertain, and not-attempted counts. Require folder sync before a retry. |
| Graph has only failed and not-attempted items, with none confirmed or uncertain | Say that no message was confirmed, show all five counts, and state that some messages were not attempted. Require folder sync before a retry. |
| EWS returns a valid error | “The server reported a failure for {folder}. Some messages may have changed. Sync this folder before trying again.” |
| EWS or Graph returns an uncertain dispatched result | Say that some messages may have changed and require folder sync before a retry. Show Graph counts when available. |
| Graph refuses for receipt risk | Say that nothing changed and that at least one unread message requested a receipt or had an unverified receipt setting. |
| Graph read or pagination fails before dispatch | “The unread messages in {folder} could not be read. Nothing changed through this action, and you can retry without syncing.” |

Keep pending, error, and completed feedback near the selected folder. Do not show updated unread counts until sync applies provider deltas. While the marker remains, the application blocks another write to that folder.

### Where this design differs from the references

| Topic | Reference behavior | Einfach Mail choice | Reason |
| --- | --- | --- | --- |
| EWS operation | Thunderbird sends `MarkAllItemsAsRead`, checks for Exchange 2013, and has a legacy fallback (`repos/thunderbird/rust/ews_xpcom/src/client/change_read_status_all.rs:40-76,90-102`). | Send one folder ID, set `SuppressReadReceipts=true`, require ADR 0068's authenticated numeric floor, and add no fallback. | The existing floor and per-operation capability contract stay in force. |
| Graph folder action | Wino expands the action into per-message `IsRead` requests for the `MailsToMarkRead` collection (`repos/wino-mail/src/Wino.Core/Synchronizers/OutlookSynchronizer.cs:3485-3495,3947-3948`; `MarkReadRequest.cs:13-30`). This path does not establish a complete server-side unread enumeration or the JSON batch limit. | Enumerate the complete server unread set, then use Graph v1.0 JSON batches of at most 20. | Cached messages do not cover the full server folder. Microsoft Learn defines the batch size and response correlation rules. |
| EWS response | Thunderbird requires one response class but uses a generic fallback framework. | Compare exactly one typed and raw response message, class, and code. Retain the marker after every dispatched folder result. | The project must distinguish explicit errors from uncertain responses and cannot infer per-item atomicity. |

The Thunderbird file carries an MPL-2.0 header. Wino Mail is GPL-3.0. These trees informed behavior only; no code was copied. Microsoft Learn remains authoritative for request and response contracts.

### Alternatives

| Option | Benefits | Costs and risks |
| --- | --- | --- |
| Use the EWS folder operation and enumerate then batch Graph messages. | Uses EWS receipt suppression and reports Graph's individual statuses without relying on the local cache. | The providers return different levels of detail. The shared report must preserve that difference. |
| Enumerate unread items and write each item separately on both providers. | Both providers could report per-message outcomes. | EWS would need a fresh read and receipt check for every message, then many writes, even though its folder operation suppresses receipts and returns a folder status directly. |
| Use only locally cached unread messages for Graph. | Avoids a separate server enumeration. | It can miss server unread messages outside the 90-day cache, so it does not meet issue #497. |
| Send one Graph PATCH per message without JSON batching. | Each response is a direct request response. | It increases request count and ignores the documented 20-request batch wrapper that Graph provides. |

### Unverified statements and live checks

1. Whether Graph `PATCH isRead=true` returns `isRead=true` in each JSON batch subresponse. Microsoft documents `200 OK` and an updated message object but does not show this exact body. Treat a missing or different body as `Uncertain` until verified.
2. Whether Graph PATCH of an unread message with `isReadReceiptRequested=false` can send a receipt. Before enabling Graph, verify the behavior in a controlled tenant with synthetic messages. Do not dispatch when the property is true or unavailable.
3. Whether the Graph folder-list filter, select, and continuation chain behave together as specified for a large real folder. Run a tenant check and record only aggregate counts and sanitized statuses.
4. Whether Exchange returns the documented `MarkAllItemsAsRead` response through the supported authenticated connection at the existing build floor. Run the host checklist before enabling EWS.
5. Whether `MarkAllItemsAsRead` changes `IsRead` on `MeetingRequest` items. Microsoft documents that the folder operation sets `IsRead` for folder items and that `MeetingRequest` has `IsRead`, but does not state the operation's behavior for that item type. Verify with a synthetic meeting request on an Exchange host. Do not add meeting accept, reply, or cancel behavior.
6. Whether an EWS error after dispatch can follow partial folder changes. The docs do not establish atomicity. Keep the marker and require sync rather than claiming that no item changed.
7. Whether Graph pagination gives a snapshot while another client changes read state. Microsoft documents continuation links but not an atomic snapshot. Counts describe the enumerated set, and the subsequent delta sync reconciles cache state.

The owner should run the Graph tenant and Exchange host checks during G2 and E2, before each provider's capability-enabling commit. Keep issue #497 open until both checklists pass. Do not add tokens, addresses, subjects, message content, real IDs, or real host names to evidence.

## Part 2. Implementation plan

Every implementation unit keeps both provider capabilities off until that provider's final unit. The capability-enabling code commit is the last code commit of its unit. Use synthetic data only. Follow ADR 0061's feature-first test placement. No test runs or new tests belong to this design PR.

| Unit | Outcome | Capability state |
| --- | --- | --- |
| A1 | Add the domain action, application provider port and report types, folder workflow, marker rules, and application/persistence workflow tests. | Graph and EWS off. |
| G1 | Add Graph unread enumeration, receipt preflight, bounded batching, response classification, and synthetic provider tests. | Graph and EWS off. |
| E1 | Add the typed EWS request, strict typed/raw response parsing, and synthetic SOAP tests. | Graph and EWS off. |
| G2 | Add the capability-gated desktop command, confirmation, pending and result feedback, and headless tests. Run the synthetic tenant checks for receipt behavior, paging, and the exact batch response body before enabling Graph. Enable Graph in the final code commit only after those checks and the request and response tests pass. | Graph on only in the final commit; EWS off. |
| E2 | Add the EWS capability at or above the existing authenticated numeric floor, provider refusal tests, and capability tests. Run the synthetic host checklist for the operation response and meeting-message read state before enabling EWS. Enable EWS in the final code commit only after those checks and the typed/raw response tests pass. | EWS on only in the final commit. |

### Required implementation tests

| Test | Caller-observable assertion | Mutation that must fail |
| --- | --- | --- |
| `mark_folder_read_refuses_missing_capability_before_marker_or_write` | An unsupported provider report leaves cache and marker unchanged and makes no `mark_folder_read` call. The capability lookup is the only permitted provider interaction. | Move the marker write or folder operation before the capability check. |
| `mark_folder_read_no_unread_clears_marker_without_cache_changes` | Graph returns `NoUnread`, sends no PATCH, clears the marker, and leaves cached rows and counts unchanged. | Send a batch for an empty unread set or retain the marker. |
| `mark_folder_read_receipt_risk_sends_no_patch_and_clears_marker` | A true, missing, null, or invalid receipt property returns `ReadReceiptRisk`, sends zero PATCH requests, and leaves cached state unchanged. | Dispatch any PATCH or mutate `isReadReceiptRequested`. |
| `mark_folder_read_reports_confirmed_partial_failed_and_uncertain_results` | The workflow returns each report with the correct folder-sync requirement. Graph all-failed clears the marker only when `failed = total` and `not_attempted = 0`; any confirmed, uncertain, or not-attempted item keeps it. EWS keeps it after every dispatched report. | Collapse outcome and reconciliation state, clear a marker for a dispatched EWS result or an unattempted Graph item, or retain it after a complete Graph all-failed response. |
| `mark_folder_read_cancellation_after_dispatch_keeps_marker` | Drop a pending caller-visible workflow future after provider dispatch; after reopening the cache, the folder remains blocked until a complete delta sync. | Clear the marker when the future is dropped. |
| `graph_folder_read_lists_v1_messages_and_receipt_state` | Requests use the selected folder, `isRead eq false`, `$select=id,isReadReceiptRequested`, and `$top=1000`; all validated next links are followed. | Use cached IDs, omit receipt state, or skip a continuation page. |
| `graph_folder_read_collects_every_page_before_the_first_patch` | No PATCH occurs until the final unread page has been parsed and receipt-checked. | Start a write while a page request remains. |
| `graph_folder_read_pagination_limit_sends_no_patch` | A repeated/unsafe continuation link, page limit, byte limit, or read error sends no PATCH and clears the marker. | Dispatch after a failed or incomplete enumeration. |
| `graph_folder_read_batches_at_most_twenty_and_correlates_by_id` | Every batch has at most 20 PATCH requests; out-of-order responses map to the correct request IDs. | Send 21 requests in one batch or pair responses by array position. |
| `graph_folder_read_requires_exact_read_state_confirmation` | Only a matching `200` with a parsed `isRead=true` body counts as confirmed. | Treat outer `200`, subresponse `200`, missing body, or `isRead=false` as confirmation. |
| `graph_folder_read_classifies_known_errors_and_does_not_retry_429` | A valid known 4xx, including `429`, is failed; one dispatched batch is never resent. | Retry after `429` or classify the valid subresponse as confirmed. |
| `graph_folder_read_stops_after_failed_or_uncertain_batch` | Later batches are not sent; their messages increment `not_attempted` and keep the marker, even when every dispatched request failed explicitly. | Continue to another batch after a failure or uncertainty, omit queued messages from the counts, or clear the marker with unattempted messages. |
| `graph_folder_read_invalid_response_set_is_uncertain` | Missing, duplicate, unexpected, malformed, or lost subresponses classify the affected batch as uncertain and retain the marker. | Accept a partial or duplicate response set as complete. |
| `ews_folder_read_serializes_one_receipt_suppressed_folder_request` | One SOAP request names one folder and sets `ReadFlag=true` and `SuppressReadReceipts=true`. | Omit receipt suppression, use another folder, or send more than one folder. |
| `ews_folder_read_requires_one_matching_typed_and_raw_response` | Only one typed/raw `Success` and `NoError` response confirms. A matching non-`NoError` `Error` is failed; warning, mismatch, malformed, or lost response is uncertain. | Accept extra/missing responses or classify a warning as success. |
| `ews_folder_read_gate_off_sends_no_soap` | A provider without `MarkFolderRead` refuses before SOAP dispatch. | Send the operation when the capability is absent. |
| `ews_folder_read_uses_authenticated_numeric_version_floor` | Unknown or lower numeric product versions do not advertise or send the operation; `15.0.847.32` and later may. | Use `RequestServerVersion`, lower the floor, or add a fallback. |
| `headless_folder_read_command_requires_capability` | The selected-folder command is visible only with `MarkFolderRead`, regardless of cached unread count. | Gate it by the count or expose it without the capability. |
| `headless_folder_read_confirmation_names_folder_and_cancel_sends_no_write` | The dialog names the selected folder, states the unread scope, exposes `Cancel` and `Mark all as read`, and cancel makes no write call. | Omit the folder name or unread scope, or dispatch on cancel. |
| `headless_folder_read_confirmation_is_keyboard_reachable_and_cancel_sends_no_write` | Tab reaches the folder command and shows visible focus. Enter opens confirmation. Keyboard activation of `Cancel` closes it with no provider write call. | Remove the command's keyboard reachability, visible focus, or keyboard activation. |
| `headless_folder_read_no_unread_feedback` | Graph `NoUnread` displays “This folder has no unread messages.” | Replace the no-unread message with write-success or write-failure feedback. |
| `headless_folder_read_pending_feedback` | While the provider future is pending, show the pending message near the folder and prevent duplicate submission. | Hide the pending message or allow another submission while the request is in flight. |
| `headless_folder_read_feedback_covers_confirmed_failed_partial_and_receipt_refusal` | Success requires sync for cached counts; a complete Graph failure reports no confirmation; partial and uncertain copy shows Graph counts and requires sync before retry; receipt refusal says nothing changed. | Claim the cache changed optimistically, omit counts, or omit recovery instructions. |
| `headless_folder_read_ews_error_feedback` | A dispatched EWS `Error` says the server reported a failure, some messages may have changed, and folder sync is required before retry. | Show a no-change message or omit the folder-sync instruction for a valid EWS error. |
| `headless_folder_read_pre_dispatch_failure_feedback` | Graph read and pagination failures before dispatch say that this action changed nothing and can be retried without folder sync. | Claim that messages may have changed or require sync after a pre-dispatch failure. |
| `folder_delta_applies_read_changes_and_clears_marker_on_completion` | A complete next delta updates read state and unread count and clears the marker in the same transaction. | Clear the marker before the complete page chain or skip the read-state update. |
| `interrupted_folder_delta_retains_mark_read_marker` | An interrupted or incomplete page chain retains the marker and blocks another write. | Clear the marker after a partial delta. |

### Sources

- [Issue #497: Mark all messages in a folder as read](https://github.com/1fach/einfach-mail/issues/497), read 2026-11-19.
- [Issue #491: Allow EWS mail writes under one safety contract](https://github.com/1fach/einfach-mail/issues/491), closed; its accepted decision is recorded in ADR 0068.
- [Issue #492 design: EWS flag, move, delete, and archive](492-flag-move-delete-archive.md), including T0's meeting-item boundary.
- [Issue #499 design: Copy a message](499-copy-message.md), used for the design and implementation-plan layout.
- [ADR 0058: Gate EWS mail actions by operation](../../decisions/0058-per-operation-ews-mail-capabilities.md).
- [ADR 0061: Feature-first module layout and test placement](../../decisions/0061-feature-first-module-layout-and-test-placement.md).
- [ADR 0068: Allow EWS mail writes under one safety contract](../../decisions/0068-allow-ews-mail-writes-under-one-safety-contract.md), points 1-12 and amendments through 2026-11-19.
- [Microsoft: `MarkAllItemsAsRead`](https://learn.microsoft.com/en-us/exchange/client-developer/web-service-reference/markallitemsasread), read 2026-11-19.
- [Microsoft: `MarkAllItemsAsRead` operation](https://learn.microsoft.com/en-us/exchange/client-developer/web-service-reference/markallitemsasread-operation), read 2026-11-19.
- [Microsoft: List messages in a folder, Graph v1.0](https://learn.microsoft.com/en-us/graph/api/mailfolder-list-messages?view=graph-rest-1.0), read 2026-11-19.
- [Microsoft: List messages and `$top` limits, Graph v1.0](https://learn.microsoft.com/en-us/graph/api/user-list-messages?view=graph-rest-1.0), read 2026-11-19.
- [Microsoft: Filter query parameter, Graph v1.0](https://learn.microsoft.com/en-us/graph/filter-query-parameter), read 2026-11-19.
- [Microsoft: Update a message, Graph v1.0](https://learn.microsoft.com/en-us/graph/api/message-update?view=graph-rest-1.0), read 2026-11-19.
- [Microsoft: Message resource, Graph v1.0](https://learn.microsoft.com/en-us/graph/api/resources/message?view=graph-rest-1.0), read 2026-11-19.
- [Microsoft: JSON batching](https://learn.microsoft.com/en-us/graph/json-batching), read 2026-11-19.
- [Microsoft: Graph throttling](https://learn.microsoft.com/en-us/graph/throttling), read 2026-11-19.
- [Microsoft: Graph paging](https://learn.microsoft.com/en-us/graph/paging), read 2026-11-19.
- [Microsoft: EWS `MeetingRequest`](https://learn.microsoft.com/en-us/exchange/client-developer/web-service-reference/meetingrequest), read 2026-11-19.
- `repos/thunderbird/rust/ews_xpcom/src/client/change_read_status_all.rs:1-3,40-76,90-102` (MPL-2.0 header).
- `repos/wino-mail/src/Wino.Core/Synchronizers/OutlookSynchronizer.cs:3485-3495,3947-3948` and `repos/wino-mail/src/Wino.Core/Requests/Mail/MarkReadRequest.cs:13-30` (Wino Mail is GPL-3.0).
- Current workflow and sync ownership: `crates/application/src/mail/workflow/actions.rs:79-99,675-695`; `crates/persistence/src/mail/store/sync.rs:380-406`.
- Current Graph pagination bounds and URL validation: `crates/providers/microsoft-graph/src/wire/pagination.rs:13-120`.
- Current EWS request schema and authenticated numeric gate: `crates/providers/exchange-ews/src/transport/soap.rs:9-18`; `crates/providers/exchange-ews/src/wire/version.rs:21-32`.
- Meeting item boundary: `docs/design/ews-mail-writes/492-flag-move-delete-archive.md:460`; full issue #554 support remains design-only under `docs/project/status.md:149`.

### Skill findings

| Skill | Finding applied to this design |
| --- | --- |
| `architect` | Kept capability in the domain, sequencing and recovery in the application, protocol parsing in each provider, and marker ownership in persistence. Compared folder-level EWS, per-message EWS, cached Graph IDs, and Graph batching. |
| `how` | Traced the existing single-message workflow, folder marker, Graph page traversal, and delta completion before assigning the new behavior. |
| `rust-best-practices` | No Rust code or tests changed. The future API uses concrete domain types, `Result`, named fields, and a separate reconciliation enum. The implementation plan specifies caller-visible tests and a failing mutation for each. |
| `rust-comments-rules` | N/A. No Rust comments or Rustdoc were added. |
| `clean-code-guard` | N/A. No production code changed, so no production-code findings apply. |
| `gpui-kit` | The future view owns presentation and async state, dispatches an application action, and keeps provider and cache calls out of the view. |
| `gpui-kit-design-guides` | The action names its folder scope, the confirmation states the consequence, and pending, success, refusal, partial, and uncertain states have distinct copy. |
| `technical-writing` | Kept design decisions, provider contracts, outcome rules, tests, and live checks in separate sections. |
| `unslop` | Used concrete provider and cache terms, identified unverified behavior directly, and removed filler and speculative UI detail. |
