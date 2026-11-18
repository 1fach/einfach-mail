# ADR 0068: Allow EWS mail writes under one write-safety contract

- Status: Accepted; amends the product brief and ADRs [0053](0053-linux-read-only-exchange-ews.md) and [0058](0058-per-operation-ews-mail-capabilities.md); amended on 2026-11-17 by the design for issue #492 and on 2026-11-18 by the designs for issues #498 and #499; implementation tracked in issues #492, #493, #498, #499, and the EWS parts of epic #490
- Date: 2026-11-16
- Owners: Einfach Mail maintainers

## Context

The product brief and ADRs 0053 and 0058 limit an Exchange Server (EWS) account to one mail write, which sets the read state of a message. A user on Exchange Server cannot flag, move, delete, archive, send, or reply. On 2026-11-14 the owner decided to lift that exclusion so that EWS accounts can reach parity with Thunderbird's EWS client. [Issue #491](https://github.com/1fach/einfach-mail/issues/491) asks for this record. It blocks [issue #492](https://github.com/1fach/einfach-mail/issues/492), [issue #493](https://github.com/1fach/einfach-mail/issues/493), and the EWS parts of the later mail issues in [epic #490](https://github.com/1fach/einfach-mail/issues/490).

The decision widens the write path on on-premises servers that the project cannot all test. A wrong write can lose or duplicate mail. No Exchange host has verified any EWS write of this application yet.

### What the EWS read-state write does today

Paths in this section are under `crates/providers/exchange-ews/src/` unless they start with `crates/`.

- **Capability per operation.** `MailAction` is a closed set of mail writes, and `MailCapabilities` reports them one by one (`crates/domain/src/account.rs:82-95`, `:99-131`). The EWS profile advertises `SetReadState` only when the server version passes the gate. Otherwise the profile is read-only (`provider/session.rs:115-120`). The provider checks the capability before it sends anything (`provider/mail.rs:174-181`). Every other EWS mail write returns `UnsupportedOperation` (`provider/mail.rs:190-216`, `:234-248`).
- **Server version gate.** `ExchangeProductVersion` is the numeric tuple from `ServerVersionInfo`. A missing or non-numeric part means that the version is unknown (`wire/version.rs:12-19`, `:31-37`). The gate is build `15.0.847.32`, Exchange Server 2013 SP1 (`wire/version.rs:21-28`). The provider reads the version from the authenticated folder-hierarchy response at connect and restore (`provider/mail.rs:308-327`, `provider/account.rs:47`, `:97`). It checks the version again on the `GetItem` response that precedes the write (`provider/mail.rs:294-299`).
- **Receipt handling.** `UpdateItem` carries `SuppressReadReceipts="true"`. The `ews` crate has no field for that attribute, so a narrow `quick-xml` step adds it and fails before dispatch if the serialized request has an unexpected shape (`provider/mail/read_state.rs:297-332`).
- **Fresh version and conflict control.** The write runs in one locked request sequence (`transport.rs:100-103`, `:182-188`). It first reads the item by its exact ID and requires a non-empty `ChangeKey` (`provider/mail/read_state.rs:28-47`, `:107-137`). It then sends `MessageDisposition=SaveOnly` and `ConflictResolution=NeverOverwrite` with that `ChangeKey` and one `SetItemField` for `message:IsRead` (`provider/mail/read_state.rs:139-168`). The application and the cache never see a `ChangeKey`.
- **Confirmation.** A write is confirmed only by one response message with class `Success`, code `NoError`, one message item, the requested ID, and a non-empty `ChangeKey`. An `Error` class with a matching code other than `NoError` is a known rejection. Everything else is unknown, including a `Warning` (`provider/mail/read_state.rs:170-212`). A second parse reads each `ResponseCode` and must agree with the typed parse on the message count (`provider/mail/read_state.rs:214-235`).
- **No replay.** The transport sends a write only on a connection that is already authenticated. HTTP 401 means that the server did not accept the write, so the result is "not dispatched" and the transport stops instead of authenticating and sending the body again. A send error, another HTTP status, or a changed connection identity is "outcome unknown" (`transport/worker.rs:86-103`). A worker that stops during a write also reports "outcome unknown" (`transport.rs:290-323`, `:371-379`). The HTTP client has redirects and retries turned off (`transport/worker.rs:174-175`). The provider maps "outcome unknown" to `MessageUpdateOutcomeUnknown` and does not send again (`provider/mail.rs:251-278`).
- **Recovery marker.** Before the provider call, the application reserves the folder and commits a folder marker in SQLCipher (`crates/application/src/mail/workflow/actions.rs:312-331`). A known rejection clears the marker. An unknown outcome, or a confirmation that does not equal the request, leaves it in place (`crates/application/src/mail/workflow/actions.rs:333-358`). A complete delta round of that folder deletes the marker in the same transaction as the cursor (`crates/persistence/src/mail/store/sync.rs:402-406`). Until then the folder accepts no other message write.
- **Bounded, untrusted input.** A response body is capped at 8 MiB and a request at 1 MiB (`transport.rs:23-25`, `transport/soap.rs:74-88`). The provider has no logging calls.

### What the application ports already require of a provider

Graph mail writes go through the same application workflows that an EWS write must use.

- **Flag.** The flag write shares the folder marker and the confirmation rule with read state (ADR 0019, `crates/application/src/mail/workflow/actions.rs:105-133`). The provider must return the confirmed status or `MessageUpdateOutcomeUnknown`.
- **Move, delete, and archive.** The workflow requires a successful account sync in the current session, reserves both folders, and checks the cached source and the visible destination (`crates/application/src/mail/workflow/actions.rs:149-224`). An uncertain, cancelled, or uncommitted move blocks further moves until the next account sync (`crates/application/src/mail/workflow/actions.rs:282-310`, `:374-400`, ADRs 0020, 0039, 0040, and 0047). This guard lives in memory. Startup sync is the recovery path after a restart.
- **Send and reply.** The workflow stores one body-free pending marker per account before the request. The workflow clears the marker when the provider accepts the send, and when it returns any `MailSendProviderError` other than `OutcomeUnknown`. If that clear fails, the marker stays and the workflow reports `AcceptedNeedsResolution` or `RejectedNeedsResolution`. `OutcomeUnknown` keeps the marker. The user then resolves it with `resolve_pending_send`, which clears the marker and never sends, and must do so before another send or sign-out (`crates/application/src/mail/workflow/send.rs:37-78`, `:125-205`, ADRs 0017 and 0018).
- **Message identity.** Graph requests use `Prefer: IdType="ImmutableId"`, so a message keeps its ID across a move (`crates/providers/microsoft-graph/src/transport.rs:100-123`, `transport/worker.rs:293-294`). `MailProvider::move_message` therefore returns no ID (`crates/application/src/mail/provider.rs:258-263`), and `MailCache::move_message` keeps the message ID (`crates/application/src/mail/cache.rs:421-441`). Unit U4 of the #492 design has since replaced both with the confirmed-ID port that the amendment below records.
- **Capability checks.** The desktop gates each mail control on its `MailAction` (`apps/desktop/src/features/mail/view/message_reader.rs:260-277`, `message_move.rs:65-70`). The mail workflows do not check `MailCapabilities` themselves. The calendar workflows do, since issue #430.

### What Thunderbird's EWS client does

Paths are under `repos/thunderbird/`. `client/` means `rust/ews_xpcom/src/client/`. The snapshot is upstream commit `177df5d51f7`. The code is MPL-licensed and read-only here. This ADR follows its behavior and copies none of its code.

ADR 0058 says that the pinned snapshot has no EWS mail `UpdateItem` workflow. The snapshot has two, `client/change_read_status.rs` and `client/change_flag_status.rs`.

| Write | Request | Minimum server version | What the response returns | Failed or ambiguous response |
| --- | --- | --- | --- | --- |
| Follow-up flag | `UpdateItem` with `SaveOnly`. Two `SetItemField` updates: `item:Flag` with only `FlagStatus`, and extended property tag 4240 (`PidTagFlagStatus`) set to 2 for flagged or 0 for not flagged. No `ChangeKey`, and `ConflictResolution=AlwaysOverwrite` (`client/change_flag_status.rs:43-57`, `:69-75`, `:82-131`). | No gate in the client. Microsoft documents `Flag` as introduced in Exchange Server 2013. | The `ItemId` of each updated item. The client reads the ID and ignores the `ChangeKey` (`:142-150`). | The client checks the response count (`rust/ews_xpcom/src/client.rs:401-416`). It reports the IDs that succeeded and returns one combined error for the rest (`client/change_flag_status.rs:136-173`). |
| Move | `MoveItem` to a `FolderId`. Item IDs carry no `ChangeKey`. `ReturnNewItemIds` is true unless the stored version is `Exchange2010` or older (`client/copy_move_operations/copy_move_item.rs:121-145`). | `ReturnNewItemIds` needs Exchange Server 2010 SP1. | The new `ItemId` of each moved item, when requested. | The first `Error` fails the call, and the count is not checked (`client/copy_move_operations/move_generic.rs:84-107`, `rust/ews_xpcom/src/client.rs:508-523`). A response message without an ID is dropped (`client/copy_move_operations/copy_move_item.rs:147-158`). When the server cannot return IDs, the folder code runs a sync. Otherwise it requires one ID per source, gives the copied rows the new IDs, and deletes the source rows (`mailnews/protocols/exchange/src/ExchangeFolder.cpp:780-815`). |
| Delete to Deleted Items | The same `MoveItem` path with the trash folder as destination (`mailnews/protocols/exchange/src/ExchangeFolder.cpp:1036-1086`, `:1186-1195`). `DeleteItem` is used only for permanent deletion, with `HardDelete` (`client/delete_messages.rs:51-57`). | As for move. | As for move. | As for move. |
| Archive | The Rust client has no archive operation. The folder code marks the folder whose distinguished ID is `archive` (`mailnews/protocols/exchange/src/ExchangeFolder.cpp:189-190`). | Not determined. | Not determined. | Not determined. The generic archive code was not traced. |
| Send and reply | `CreateItem` with `MessageDisposition=SendOnly` and no `SavedItemFolderId`. One `Message` with base64 `MimeContent`, `IsDeliveryReceiptRequested`, `InternetMessageId`, and `BccRecipients` (`client/send_message.rs:41-80`). The client has no `ReplyToItem`, `ForwardItem`, or `SendItem` request, so a reply is a new MIME message. | No gate in the client. | Nothing that the client uses. Thunderbird saves its own Sent copy (`client/send_message.rs:74-78`). | The client takes the first response message and only warns when there are more (`rust/ews_xpcom/src/client.rs:375-395`, `:493-504`). The error goes to the send listener. There is no marker and no reconciliation. |
| Save a message, for [#495](https://github.com/1fach/einfach-mail/issues/495) | `CreateItem` with `SaveOnly`, a `SavedItemFolderId`, MIME content, `IsRead`, and `PR_MESSAGE_FLAGS` as tag 3591 (`client/create_message.rs:37-89`). | No gate in the client. | The new `ItemId`. A missing ID is an error (`:96-105`). | As for send. |
| Junk, for [#498](https://github.com/1fach/einfach-mail/issues/498) | `MarkAsJunk` with `MoveItem=true` when the stored version is `Exchange2013` or later. Otherwise `MoveItem` to the junk folder (`client/mark_as_junk.rs:37-93`). | Exchange Server 2013 for `MarkAsJunk`. | `MovedItemId` for each item (`:65-71`). | The client checks the count, and the first error fails the call. |
| Permanent delete, for [#501](https://github.com/1fach/einfach-mail/issues/501) | `DeleteItem` with `HardDelete`, in batches of 1000, with no `ChangeKey` and no `SuppressReadReceipts` (`client/delete_messages.rs:26`, `:50-57`). | No gate in the client. | Status only. | The client checks the count. `ErrorItemNotFound` counts as deleted (`:63-98`). |

Five behaviors apply to every Thunderbird request.

- A `Warning` response class counts as success (`rust/ews_xpcom/src/client.rs:432-446`, `:508-523`).
- The version comes from the `ServerVersionInfo` `Version` string. The default is `Exchange2007_SP1`, and an unknown string becomes `Exchange2013_SP1` (`rust/ews_xpcom/src/server_version.rs:26-27`, `:162-185`). The client sends that value as `RequestServerVersion` (`rust/ews_xpcom/src/client.rs:141-146`).
- When the server answers `ErrorServerBusy` with `BackOffMilliseconds`, the client waits and sends the same request again, with no limit on attempts. This covers writes, including `CreateItem` with `SendOnly` (`rust/ews_xpcom/src/response_parser.rs:40-45`, `:73-96`, `:109-122`, `rust/protocol_shared/src/operation_sender.rs:399-515`).
- After HTTP 401 the client authenticates again and sends the same request again (`rust/protocol_shared/src/operation_sender.rs:400-417`, `:535-538`). It returns a network failure without another attempt (`:554-602`).
- A log line contains EWS item IDs (`client/delete_messages.rs:83`).

Wino Mail has no EWS client. Its Exchange path is Microsoft Graph in `repos/wino-mail/src/Wino.Core/Synchronizers/OutlookSynchronizer.cs`, so it is not a reference for this decision and the two reference clients cannot disagree on EWS.

### What Microsoft documents

These statements were read on 2026-11-16 from the Microsoft pages in Sources, except the `MarkAsJunk` request and response details, read on 2026-11-18.

- A move can change the item ID, because Exchange copies the item and deletes the original. Item IDs are case-sensitive. Each change to an item produces a new change key. Folder IDs do not change.
- `MoveItem` returns the item identifier of the new item. It does not return one for a move across mailboxes or into a public folder. `ReturnNewItemIds` was introduced in Exchange Server 2010 SP1.
- `CreateItem` with `SendOnly` sends the item, saves no copy in Sent Items, and returns no item identifier. `SendAndSaveCopy` saves a copy in the folder that `SavedItemFolderId` names and also returns no item identifier. `SaveOnly` returns an item identifier.
- `Flag` was introduced in Exchange Server 2013, and so was `MarkAsJunk`. The `MarkAsJunk` operation uses its `IsJunk` and `MoveItem` attributes, moves to Junk Email or Inbox, adds or removes the sender from the blocked sender list, and returns `MovedItemId`.
- `DeleteItem` with `MoveToDeletedItems` moves the item to Deleted Items. It has an optional `SuppressReadReceipts` attribute. The documented `DeleteItem` success response holds only `ResponseClass` and `ResponseCode`, and its element list has no item identifier.
- `MoveItem` takes `ToFolderId` and `ItemIds`. The reference documents no `SuppressReadReceipts` attribute and says nothing about read receipts.
- A throttled request can arrive as HTTP 500 with `ErrorServerBusy` and a `BackOffMilliseconds` hint, as HTTP 503, or as HTTP 200 with `ErrorInternalServerError`, where an inner `ErrorServerBusy` may be present. Microsoft tells the client to wait and to resubmit the request after `BackOffMilliseconds`. It does not say whether the server processed the throttled request.

## Decision

Allow EWS mail writes that Thunderbird's EWS client performs. Each write ships on its own issue, behind its own capability, and only when its pull request satisfies the write-safety contract below. The contract belongs to the EWS provider and the application workflows. Graph behavior does not change.

### 1. Scope

| Issue | EWS writes | State under this decision |
| --- | --- | --- |
| [#267](https://github.com/1fach/einfach-mail/issues/267) | Set read state | Implemented under ADR 0058. Unchanged. It already meets the contract. |
| [#492](https://github.com/1fach/einfach-mail/issues/492) | Follow-up flag, move, delete to Deleted Items, archive | Allowed now. It is the next EWS write issue. |
| [#493](https://github.com/1fach/einfach-mail/issues/493) | Send a new plain-text message, reply | Allowed now, after #492. |
| [#494](https://github.com/1fach/einfach-mail/issues/494) | Reply all, forward | Allowed. It uses the send rules of this contract. |
| [#497](https://github.com/1fach/einfach-mail/issues/497) | Mark all messages in a folder read | Allowed. It is a batch write, so its pull request must define partial outcomes and receipt suppression first. |
| [#498](https://github.com/1fach/einfach-mail/issues/498) | Junk and not junk | Allowed. It changes the item ID, so the identity rules apply. |
| [#499](https://github.com/1fach/einfach-mail/issues/499) | Copy a message | Allowed. A copy is not idempotent. |
| [#500](https://github.com/1fach/einfach-mail/issues/500) | Create, rename, delete, move, and empty a folder | Allowed. Delete and empty cannot be undone, so they need explicit confirmation and a named recovery marker. |
| [#501](https://github.com/1fach/einfach-mail/issues/501) | Permanent delete, empty Deleted Items | Allowed. The same conditions as #500 apply. |
| [#495](https://github.com/1fach/einfach-mail/issues/495), [#496](https://github.com/1fach/einfach-mail/issues/496), [#506](https://github.com/1fach/einfach-mail/issues/506) | Server drafts, attachment sends, HTML compose | Allowed only after the ADR that each issue already requires. This contract applies in addition. |

These stay out.

- EWS calendar writes. They stay under M11, ADR 0065, issue #389, and the live verification issues #406 to #408.
- EWS for Exchange Online. Exchange Online stays on Microsoft Graph v1.0.
- Any EWS mail write that has no issue in epic #490. Examples are categories, send-as aliases, delegate and shared mailboxes, public folders, moves across mailboxes, and `SoftDelete`.
- `HardDelete` outside issue #501.
- An offline queue for writes, and any automatic resend.
- The reads in the same issues, such as listing or downloading attachments. They are not writes, and this decision does not govern them.

### 2. The write-safety contract

A pull request that adds or enables an EWS mail write must show each numbered point. The points restate the pattern of the read-state write and extend it to writes that change an item ID or send mail.

1. **A capability per operation, off until implemented.** The write has one `MailAction`. Flag, move and archive, delete, send, and reply have variants today. A later write adds its own variant. The EWS profile advertises the action only when the implementation and its fixtures are merged and the version gate passes on the authenticated connection. Without the capability, the provider method returns `UnsupportedOperation` before any request, and the desktop hides the control or explains why it is unavailable.
2. **A server version gate per operation.** The gate uses `ExchangeProductVersion` from the authenticated connection. An unknown version fails the gate. The minimum for every write is build `15.0.847.32`, because the provider asks for the `Exchange2013_SP1` schema in every request (`crates/providers/exchange-ews/src/transport/soap.rs:9-18`) and no fixture covers an older schema. A write may raise that minimum. It may not lower it without a new decision. `ServerVersionInfo.Version` and `RequestServerVersion` are never version evidence. A write that targets an existing item checks the version again on the read that precedes it, inside the same request sequence (point 9).
3. **Three outcomes, defined per operation.**
   - *Confirmed.* The response has exactly one response message for a request with one item, class `Success`, and code `NoError`. It also has the identity that the operation promises. That is the requested ID with a non-empty `ChangeKey` for `UpdateItem`, and exactly one item with a new non-empty ID for `MoveItem`. A send returns no ID, so class and code are all the evidence. A confirmed send means that Exchange accepted the message, not that it was delivered.
   - *Failed.* The response is a valid `Error` class with a matching code other than `NoError`. An error that is proven to happen before dispatch is also a failure. Examples are no authenticated connection, HTTP 401, and a request over the size limit. A throttled response is not proven to happen before dispatch. For a write that is not idempotent, it is Uncertain (point 4). A throttled response to an idempotent state write, in any of the three shapes including HTTP 500 and HTTP 503, is Failed, because repeating the write converges to the same state, and the user starts any repeat (point 4).
   - *Uncertain.* Everything else. That includes a `Warning`, a class and code that contradict each other, a missing or extra response message or item, malformed XML, a missing or wrong ID, a response over the size limit, any transport failure after dispatch, an HTTP status other than 200 or 401 (a throttled response to an idempotent state write excepted), a changed connection identity, and a worker that stops during the write.

   Each response falls in exactly one class. The classes are checked in this order. A failure that is proven to happen before dispatch is Failed. A response that meets every Confirmed requirement is Confirmed. A throttled response to a write that is not idempotent is Uncertain, even when it is one `Error` message with a matching code. Otherwise, a response that is exactly one message of class `Error` with a matching code other than `NoError`, with no item, and with the same message count in the typed parse and the response-code parse, is Failed. Everything else is Uncertain. Any anomaly therefore wins over a Failed reading. An `Error` class response with two response messages, or with a count that differs between the two parses, is Uncertain. The read-state write already applies this order (`provider/mail/read_state.rs:170-184`, `:214-235`).

   Uncertain maps to a different variant per write. A flag or read-state write returns `MailOperationError::MessageUpdateOutcomeUnknown`. A move, delete to Deleted Items, or archive returns `MailOperationError::MoveOutcomeUnknown`, because the move workflow tests that variant to block further moves (`crates/application/src/mail/provider.rs:41`, `:53`, `crates/application/src/mail/workflow/actions.rs:294`). A send or reply returns `MailSendProviderError::OutcomeUnknown` (`crates/application/src/mail/provider.rs:88`). A later write that has no such variant names its own before it ships.
4. **Never replay an uncertain write.** No layer sends the request again. The HTTP client does not retry, the transport does not authenticate and resend, and a throttled write is not resent after a wait. A throttled response has three shapes: HTTP 500 with `ErrorServerBusy`, HTTP 503, and HTTP 200 with `ErrorInternalServerError`, with or without an inner `ErrorServerBusy`. Microsoft does not say that the server did not process a throttled request (see Unverified statements). For a write that is not idempotent, a throttled response in any of the three shapes is therefore Uncertain. That covers move, delete, archive, junk, copy, send, reply, permanent delete, and every write that the table in point 6 marks as not idempotent. It stays so until a recorded host run or a Microsoft statement shows that the server did not process the request. For an idempotent state write, which is read state or flag, a throttled response is Failed, because repeating the write converges to the same state. The user starts that retry, and no layer resends it. The EWS transport implements this split (issue #509). Its read entry points accept only operation types that implement the sealed `ReadOperation` marker (`crates/providers/exchange-ews/src/transport/read_operation.rs`), so a write cannot reach the retry loop. A write goes through the write entry points, which send once. A new write operation does not implement the marker. A throttled read-state write returns `MailOperationError::RateLimited`, which the workflow treats as a known rejection and which clears the folder marker. The user may start a new attempt after a failure.

   The transport sends only reads again after a throttled response. The type of the command decides this: a read and a write are different command types, and the loop that waits and sends again accepts a read only. A read is sent at most 3 times and waits at most 30 seconds in total. The wait is the `BackOffMilliseconds` value, or 2 seconds doubling when the server sent none or a value that is not a non-negative integer. A wait that would pass the total limit ends the retries. The hint kept from the server is capped at 5 minutes, so a huge value ends the retries at once and the user sees a plausible interval. When the retries end, the read fails with `RateLimited`, and the mail sync message tells the user to try again later. The values copy the Graph provider's one attempt plus two retries (`crates/providers/microsoft-graph/src/transport/retry.rs:13`). Microsoft documents no ceiling. The 30 seconds keep the worker, which serves one request at a time, from holding every queued request behind a busy server. Thunderbird sends again without a limit (see the section on its EWS client), and Einfach Mail does not. The wait stops when the caller drops its request or the transport shuts down, so it never blocks sign-out. After an uncertain outcome, the user may act on that message again only after reconciliation.
5. **A recovery marker before dispatch, and a sync that can reconcile it.** The application commits or sets the marker before the provider call. A field update on one message uses the folder marker, which a complete delta round of that folder clears. A write that moves a message holds both folder reservations and requires a successful account sync after an uncertain, cancelled, or uncommitted result. A send uses the pending send marker. The workflow clears it when the provider accepts the send or returns any error except `OutcomeUnknown`. It keeps the marker on `OutcomeUnknown`, and only the user resolves it, without a new send. A new kind of write names its marker and its reconciliation before implementation. The next sync must be able to observe what the write changed. The EWS sync shape does not request `item:Flag` today (`crates/providers/exchange-ews/src/provider/mail.rs:465-486`), so issue #492 must add it before EWS advertises the flag capability.
6. **Idempotency reasoning, written down.** The pull request states what a second identical request would do.

   | Write | Idempotent | Reason |
   | --- | --- | --- |
   | Set read state, set flag status | Yes, for the state | The request sets an absolute value. The contract still forbids a resend, because the first result is unknown and another client may have changed the item. |
   | Move, delete to Deleted Items, archive, junk | No | The first success ends the source ID. A second request returns `ErrorItemNotFound`, which does not prove that the first one moved the item. |
   | Copy, save a draft | No | A second request creates a second item. |
   | Send, reply, reply all, forward | No | A second request sends a second message. Sending cannot be undone. EWS documents no client idempotency key for `CreateItem` (ADR 0065). |
   | Permanent delete, empty a folder, delete a folder | No | The result cannot be undone, and a second request cannot tell who removed the item. |
7. **Responses are untrusted.** Parsing, validation, and error mapping stay in `crates/providers/exchange-ews`. The provider bounds the response size, validates the SOAP header, compares IDs with case sensitivity, checks counts exactly, and builds domain IDs through their checked constructors. EWS types, XML, and change keys do not enter application or domain APIs. Server message text is not shown or stored.
8. **No tokens, addresses, or content in logs.** That covers passwords, NTLM tokens, mailbox addresses, recipients, subjects, bodies, MIME, item and folder IDs, and raw SOAP. Fixtures and pull requests follow the same rule.
9. **A fresh read and conflict control, for a write that targets an existing item.** The write reads the item by its exact ID in the same request sequence and uses the `ChangeKey` from that read. `UpdateItem` uses `ConflictResolution=NeverOverwrite`. A conflict is a failure, not a reason to overwrite. A write with no existing item to change, such as a send, a copy, a new draft, or a new folder, has nothing to read and nothing to conflict with. Its precondition is that every ID the request names is checked before dispatch. The workflow checks the source and destination folders against the visible cache, and the provider applies the version gate to the authenticated connection (point 2). The pull request states these checks and what stops a second identical request (point 6).
10. **Receipt safety.** A write that can mark a message read, or move an unread message, suppresses read receipts or shows that the server sends none. A send requests no read or delivery receipt. `UpdateItem` and `DeleteItem` have a `SuppressReadReceipts` attribute. `MoveItem` and `MarkAsJunk` have no documented receipt suppression option, and neither reference says whether the operation sends a receipt. ADR 0058 enabled read state only after the server could suppress receipts, and a move follows the same rule. Delete to Deleted Items and archive are `MoveItem` requests (identity rule 6); junk uses `MarkAsJunk` with `MoveItem=true` (the 2026-11-18 amendment below). Until a host run shows that a move sends no receipt, the provider reads `IsRead` and `IsReadReceiptRequested` in the fresh read that precedes `MoveItem` or `MarkAsJunk`. A message that is already read proceeds, whatever its receipt value, because Microsoft ties a read receipt to setting `IsRead`. An unread message proceeds only when `IsReadReceiptRequested` is explicitly false. The provider sends no write for an unread message that requests a receipt or has no receipt value, and none when `IsRead` is missing. Each refusal is a failure before dispatch. The user can mark the message read first, because that write suppresses the receipt.
11. **One connection.** The write goes only to the authenticated connection that supplied the version evidence.
12. **One item per request.** A batch write needs its own rule for partial outcomes before implementation.

### 3. Identity rules that differ from Graph

1. The EWS `ItemId` is the message ID in the cache. It is case-sensitive. The cache never stores a `ChangeKey`.
2. Every write invalidates the change keys read before it. No request reuses a `ChangeKey` from an earlier request.
3. A confirmed `MoveItem` or `MarkAsJunk` operation with `MoveItem=true` must return the destination `ItemId`. `MoveItem` sets `ReturnNewItemIds` to true and confirms only when the response has exactly one item with a non-empty ID. `MarkAsJunk` confirms only when one response message has class `Success`, code `NoError`, and one non-empty `MovedItemId`. A success without a usable ID is uncertain for the cache, so the source row stays and the account needs a sync. Thunderbird runs a sync when the server cannot return IDs.
4. The local row follows the message. After a confirmed move, one cache transaction moves the metadata and the encrypted body from the source folder and old ID to the destination folder and new ID. The old ID is not used again.
5. After an uncertain move, the old ID may be dead. The application sends no further write for that message until the account sync completes. EWS sync then reports a delete in the source folder and a create with the new ID in the destination folder (`crates/providers/exchange-ews/src/provider/mail.rs:488-510`). `ErrorItemNotFound` on a later attempt is a failure of that attempt. It is never proof that the earlier move happened.
6. Delete to Deleted Items and archive are `MoveItem` requests to the folder that the folder-kind lookup resolved, as in Thunderbird. `DeleteItem` with `MoveToDeletedItems` returns status only, so the row could not follow. The `archive` distinguished ID is missing from Microsoft's list (`crates/providers/exchange-ews/src/provider/mail/folder_kinds.rs:13-21`). Archive has no `MailAction` of its own. The desktop gates the archive command by `MailAction::Move` (`apps/desktop/src/features/mail/view/message_reader.rs:263-266`, `apps/desktop/src/features/mail/view/message_move.rs:63-70`). The workflow reports an unresolved folder only later, as `WellKnownFolderUnavailable` (`crates/application/src/mail/workflow/actions.rs:211-213`, `:236`). So `MailCapabilities` cannot say today that EWS offers archive only when the lookup resolves a folder. Issue #492 must resolve this before it enables a move capability, either with a separate capability or with a move destination that is absent when the archive folder is unresolved. This ADR does not choose.
7. A send returns no `ItemId`. The sent message reaches the cache only through sync of Sent Items.

Issue #492 must design these parts before it enables a capability.

- The return type of `MailProvider::move_message`. It returns nothing today, which fits Graph only.
- The cache transaction that changes the message ID, including the case where sync already created the destination row.
- Whether the in-memory sync guard is enough for EWS after a restart. The cached body under the old ID is lost when sync deletes the old row.
- What happens to an open reader, a selection, and a pending reply marker that hold the old ID.
- Whether `MoveItem` sends the fresh `ChangeKey`, and how the server answers a stale one.
- Whether a move of an unread message to Deleted Items sends a read receipt, and how to suppress it. Until a host run answers that, point 10 applies.
- How archive is advertised, as identity rule 6 describes.
- How the flag write keeps the dates of an existing flag, and whether it needs the `PidTagFlagStatus` property that Thunderbird sets. Thunderbird's value 0 is undocumented by its own comment.
- Whether the mail workflows check `MailCapabilities` before they commit a marker, as the calendar workflows do.

Issue #493 must design these parts.

- `SendOnly` or `SendAndSaveCopy`. The issue asks for `SendOnly` and for a Sent Items copy that sync reconciles. `SendOnly` saves no copy. One user send must stay one write request, so a second `SaveOnly` request is not an option.
- MIME content or typed item fields. MIME needs a reviewed library (ADR 0017 rejected two for Graph). Typed fields need none.
- The reply request. ADR 0018 lets Graph select the recipients. A MIME reply, as in Thunderbird, makes the client select them and set the threading headers.
- How the user resolves an unresolved send when Sent Items has no copy.

### 4. Verification policy

- Tests use recorded-style synthetic SOAP fixtures only. A fixture holds no real mailbox data, address, token, or message text. A sanitized recording from a real server is added only after review.
- The fixtures for a write cover success, an explicit rejection, a `Warning`, a malformed response, an incomplete response, a mismatched ID, a conflict where the operation has one, a transport failure after dispatch, a cache failure after confirmation, and recovery after a restart. A test also shows that a server below the gate, or with an unknown version, receives no write request.
- No document, pull request, or status line claims that a write works on Exchange Server until the owner's Exchange host has verified it. Until then the wording is "implemented and checked against synthetic fixtures, live Exchange unverified".
- Each write issue records verification in four steps.
  1. The pull request lists the fixtures under **Checks and evidence** and states that no live Exchange host ran. It references the issue without a closing keyword.
  2. When the code merges, the issue stays open and gets the `needs-exchange-host` label. A comment lists the live checks for each operation: the request is accepted, the response has the expected ID and change key, the cache follows the item, and no read receipt is sent, including for a move of an unread message that requests one.
  3. The person who runs the checks on the host comments with the date, the Exchange build from `ServerVersionInfo`, the operations run, and each result. The comment holds no address, message content, or item ID.
  4. A passing run removes the label, closes the issue, and updates `docs/project/status.md`. A failing run turns the capability off in a pull request until the cause is fixed.
- `docs/project/status.md` lists every merged, unverified EWS write under its blockers.

### 5. What Einfach Mail takes from Thunderbird, and where it is stricter

Einfach Mail takes the operation for each write from Thunderbird: `UpdateItem` for the flag, `MoveItem` with `ReturnNewItemIds` for move, delete, and archive, and `CreateItem` for send and reply. It also takes the sync as the fallback when a move returns no ID.

It is stricter in seven places, because a wrong write costs more than an unavailable one. It reads a fresh `ChangeKey` and never overwrites a conflict, where Thunderbird sends no `ChangeKey` and `AlwaysOverwrite`. It treats a `Warning` as uncertain. It checks response counts exactly. It never resends a write after throttling or HTTP 401. It gates on the numeric product build, not on the `Version` string. It keeps item IDs out of logs. It requests no delivery receipt on a send, where Thunderbird sets `IsDeliveryReceiptRequested` when its caller asks for one (`client/send_message.rs:65`).

### Amendment 2026-11-17: rules settled by the design for issue #492

The [design for issue #492](../design/ews-mail-writes/492-flag-move-delete-archive.md) settles the parts that section 3 left to that issue. These rules bind its pull requests. The design holds the reasons and the evidence. Point 10 of section 2 is reworded in place to match rule 6.

1. **Archive is a move destination, not a capability.** This rule resolves identity rule 6. `MailAction::Move` gates archive. The desktop offers Archive only when the cached folder list has a visible folder whose kind is `Archive`, for both providers. A capability describes the provider for a whole session, and the presence of an Archive folder is mailbox data that each sync refreshes.
2. **One move port for both providers.** `MailProvider::move_message` returns the `MessageId` that the provider confirmed in the destination folder. `MailCache::move_message` takes the source ID and the destination ID and moves the row and the body in one transaction. Graph returns the requested ID, and its confirmation does not change.
3. **A returned ID need not differ from the source ID.** In contract point 3, "a new non-empty ID" means the ID of the item after the move.
4. **Field writes wait for the account sync guard.** A read-state or flag write requires the same successful account sync that a move requires. The workflow enforces identity rule 5 this way, and the guard is enough after a restart because it starts unset in every process. This is the one place where Graph behavior changes: after an uncertain move, a Graph account must also sync before its next read-state or flag write.
5. **The flag write sends only the documented `Flag` element.** It sends no `PidTagFlagStatus` property and accepts only `Flagged` and `NotFlagged`. It sends nothing when the fresh read already shows the requested status. Until a host run shows that the update applies, Confirmed also requires a read of the item after the update that shows the requested status. That requirement adds to contract point 3 and removes nothing.
6. **A receipt refusal has its own error.** Under contract point 10, a message that is already read moves whatever its receipt value. An unread message moves only when `IsReadReceiptRequested` is explicitly false. An unread message that requests a receipt, or that has no receipt value, returns `MailOperationError::ReadReceiptRisk`. A missing `IsRead` returns `InvalidResponse`. Each is a failure before dispatch. The user can mark the message read and try again. A host run can relax the case of an unread message with no receipt value.
7. **Every mail write workflow checks `MailCapabilities` first.** The check comes before a marker or a provider write, and before a reservation wherever the action is known from the arguments. It covers send and reply.
8. **A move checks the action of its destination.** `MailAction::for_move_to` maps Deleted Items to `Delete` and every other destination, Archive included, to `Move`. The generic move workflow and the desktop Move menu apply it, so `Move` alone never reaches delete to Deleted Items. A destination with no cached kind needs `Move`, and an account without `Delete` also asks the provider for its Deleted Items folder and refuses a move into it. This keeps contract point 1 true for the generic move. Graph advertises both actions, so its behavior does not change.

### Amendment 2026-11-18: junk operations for issue #498

The [design for issue #498](../design/ews-mail-writes/498-junk-not-junk.md) settles the EWS and Graph behavior for junk and not junk. These rules bind its implementation pull requests.

1. `MailAction::SetJunkStatus` gates the explicit junk command. It is separate from generic `MailAction::Move` because EWS `MarkAsJunk` changes the sender’s Blocked Senders List.
2. EWS uses `MarkAsJunk` with `IsJunk=true` and `MoveItem=true` for junk, and `IsJunk=false` and `MoveItem=true` for not junk. Its capability uses the existing build `15.0.847.32` gate; there is no `MoveItem` fallback below the gate. Such a fallback would contradict point 2 and would not have the sender-list behavior.
3. Point 10 applies to EWS `MarkAsJunk`. The provider uses the same fresh-read receipt rule as a move until a host run shows that the operation sends no receipt.
4. Identity rule 3 includes `MarkAsJunk`. The response’s `MovedItemId` is the destination ID used by the existing cache transaction. Any non-exact response is uncertain and requires account sync; it is never replayed.
5. Microsoft documents that EWS does not expose the Blocked Senders List for reading and that removing a sender needs a message from that sender that still exists. The `NotJunk` operation uses its selected source message; if it is absent, the fresh read refuses the operation.
6. Graph uses the v1.0 folder move only. It sends no `reportMessage` request or explicit filter-training instruction. Whether the service applies passive filter learning from folder placement remains unverified.

### Amendment 2026-11-18: copy a message for issue #499

The [design for issue #499](../design/ews-mail-writes/499-copy-message.md) settles copy identity, cache behavior, and recovery. These rules apply ADR 0068's write-safety contract to Copy; they do not change the accepted scope or the existing build floor.

1. Add `MailAction::Copy` as a distinct per-operation capability. A copy leaves the source item in place, so it is not `MailAction::Move`.
2. Copy one message to one different, visible folder in the same account and mailbox. Validate account identity, reject the source folder as its own destination, and check cached folder visibility before any provider call. Cross-account, cross-mailbox, and public-folder copies remain out of scope.
3. Graph uses v1.0 `POST /me/messages/{id}/copy` with `destinationId` and the existing immutable-ID preference. Accept `200 OK` or `201 Created` only when the response has a non-empty ID different from the source and `parentFolderId` matching the requested destination. The API reference conflicts on the success status and does not establish that every tenant returns both fields; both details remain unverified until a tenant check.
4. EWS uses one `CopyItem` with `ReturnNewItemIds=true`. Confirm only one `Success` response with `NoError`, one message item, and a non-empty ID different from the source. The typed and raw response counts must agree. Require a same-mailbox destination because EWS can omit new IDs for cross-mailbox and public-folder copies. Keep the existing `15.0.847.32` EWS write floor.
5. The provider returns the confirmed destination ID. One cache transaction inserts the copy under that ID and retains the source row and body. If sync already inserted the destination row, preserve its existing values and reconcile by `(account_id, folder_id, message_id)`. Never store a destination row with the source ID.
6. Copy is non-idempotent and is never replayed after an uncertain result. Graph and EWS map a dispatched request without exact confirmation to `MailOperationError::CopyOutcomeUnknown`. The application returns that error without completing `MailSyncReconciliationGuard`, so account sync is required before another copy attempt. A known rejection completes the guard. A confirmed provider copy whose cache transaction fails returns `MessageCopyOutcome::ConfirmedNeedsSync`; it remains distinct from `CopyOutcomeUnknown` and also leaves the guard unresolved. Both unresolved cases keep the source row.
7. The guard is not a durable copy marker. After restart, account recovery begins with mail writes not ready; a successful account sync must finish before Copy is available. The sync delta may reconcile a completed copy by its returned ID without creating a duplicate row.
8. Do not add Copy to `EWS_MAIL_ACTIONS` in the design or provider implementation unit. Add it only in the final EWS implementation commit, after the request and synthetic response checks pass. Graph advertises Copy only in its final implementation unit.

## Alternatives

| Option | Benefits | Costs and risks |
| --- | --- | --- |
| Allow EWS mail writes one issue at a time under this contract | Users on Exchange Server get the same actions as Graph users. Each write is reviewed against one checklist and can be turned off alone. | Every write needs its own design for identity and recovery. The move port and the cache must change for EWS. Live behavior stays unverified until a host run. |
| Keep EWS mail read-only except for read state | No new write risk. | Users on Exchange Server must use another client to flag, file, delete, or send. The owner rejected this on 2026-11-14. |
| Follow Thunderbird's requests exactly | Less design work, and the behavior matches a client that runs against real servers. | `AlwaysOverwrite` without a `ChangeKey` can overwrite another client's change. A `Warning` counts as success. A throttled send is sent again without a limit. These break ADR 0058 and the no-replay rule. |
| Keep each capability off until the Exchange host verifies it, as ADR 0065 does for calendar writes | No user can run a write that never met a real server. | The owner asked for the read-state guards, and that write is enabled before live verification. Nothing reaches users until a host is available. This remains the safer choice for writes that cannot be undone, and the owner can still select it. |
| One broad EWS write capability | One gate to add. | It cannot express a server that supports one write and not another. ADR 0058 already rejected it. |
| `DeleteItem` with `MoveToDeletedItems` for delete | One purpose-built request with a documented `SuppressReadReceipts` attribute. | The response has no new ID, so the cached row cannot follow the message, and every delete would need an account sync. |
| Store change keys or an ID map in the cache | Fewer `GetItem` requests. | A stored `ChangeKey` is stale after any change by another client. ADR 0058 keeps provider versions out of the cache. |

## Consequences

- EWS supports read state, flag, move, delete to Deleted Items, and archive after #492. Send and reply remain off until #493 is implemented. Junk and not junk remain off until #498 finishes its implementation units and enables its capability. Their live behavior stays unverified until a host runs the checks.
- The product brief no longer excludes EWS mail writes. ADRs 0053 and 0058 keep their decisions for the provider boundary, authentication, and read state.
- `MailProvider::move_message` and `MailCache::move_message` must change, or gain EWS variants, so that a moved message can change its ID. That change crosses the application port and needs the `architect` and `blast-radius` passes in issue #492.
- A capability can be on while live behavior is unverified. The risk is a write that passes the fixtures and behaves differently on a real server. The contract limits the damage: every uncertain result stops and reconciles through sync, and no request is sent twice.
- Each EWS write that targets an existing item costs at least two requests, a read and a write, on one connection. A send, copy, or new draft is one write request.
- A throttled or interrupted write is reported and not resent. The user sees more "outcome unknown" states than a Thunderbird user does.
- The application has no durable marker for an uncertain move. An uncertain EWS move followed by a crash recovers through startup sync, as on Graph, and loses the cached body of that message.
- Reviewers check each EWS write pull request against section 2, section 3, and section 4.

## Unverified statements

These statements are not fully confirmed by a document read for this ADR or by a server. Entries note Microsoft pages read on 2026-11-16 or 2026-11-18 where relevant. Each open part needs a check against Microsoft's documentation or the Exchange host before the write that depends on it is enabled.

- A server older than Exchange Server 2013 SP1 rejects a request that names the `Exchange2013_SP1` schema.
- `UpdateItem` accepts `item:Flag` as a `SetItemField` path, and a `Flag` with only `FlagStatus` keeps or clears the existing dates in a defined way.
- The flag needs `PidTagFlagStatus` by property tag to apply on the server, as Thunderbird's comment says.
- `MoveItem` accepts a fresh `ChangeKey` and rejects a stale one.
- `MarkAsJunk` accepts a fresh `ChangeKey` and treats a stale one as a known failure.
- `MarkAsJunk` with `MoveItem=true` sends no read receipt or "deleted without being read" notice when moving an unread message. Microsoft's operation page, read 2026-11-18, documents the folder and Blocked Senders List effects but says nothing about receipts. Point 10 keeps the unread refusal until a host run answers this.
- A move or delete of an unread message can send a read receipt or a "deleted without being read" notice, and `MoveItem` has a way to suppress it. Microsoft's `MoveItem` reference documents no suppression attribute and no statement about receipts, so it neither confirms nor rules out a receipt. The `IsRead` and `IsReadReceiptRequested` pages, read 2026-11-17, tie a receipt to setting `IsRead` and say nothing about a move. A knowledge base article, Q222163, describes a "deleted without being read" notice without saying which operation or which side sends it. The `DeleteItem` page documents `SuppressReadReceipts` without the version that introduced it. Point 10 refuses the unread cases that are not explicitly safe until a host run shows that a move sends no receipt.
- A server returns `IsReadReceiptRequested` for every ordinary unread message. Microsoft's page does not say that a server always returns it. Point 10 refuses an unread message without the value, and a host run can relax that one case.
- A throttled request that returns HTTP 500 with `ErrorServerBusy`, HTTP 503, or HTTP 200 with `ErrorInternalServerError` changed nothing on the server. Microsoft's throttling page, read 2026-11-16, tells the client to resubmit after `BackOffMilliseconds`. It does not state that the throttled request had no effect, and it ties `ErrorInternalServerError` to throttling only when an inner `ErrorServerBusy` is present. Point 4 therefore classes a throttled response to a write that is not idempotent as Uncertain, and only a recorded host run or a Microsoft statement can change that. A throttled read-state or flag write is Failed, because repeating it converges to the same state. The transport reads an HTTP 200 response with `ErrorInternalServerError` as throttling whether or not an inner `ErrorServerBusy` is present, following the HTTP status table on that page. A real server may return that code for a fault that is not throttling. The cost is up to two extra reads and a "wait" message, and no write is sent again.
- The back-off limits of 3 sends and 30 seconds of waiting suit a real server. Microsoft sets no limit, and no Exchange host has shown how long a throttled on-premises server asks clients to wait.
- `DeleteItem` with `MoveToDeletedItems` returns status only. Microsoft's `DeleteItem` operation page, read 2026-11-16, shows a success response with only `ResponseClass` and `ResponseCode`, and its element list has no item identifier. That example is a `HardDelete` request, so a `MoveToDeletedItems` response on a real server is not shown. If a real server returns an identifier, the reason in Alternatives for rejecting `DeleteItem` weakens.
- The `archive` distinguished folder ID resolves on the supported on-premises versions. Microsoft's `DistinguishedFolderId` list does not include it.
- On-premises EWS has no option that keeps an item ID stable across a move, as Graph's immutable IDs do.
- `ReplyToItem` in `CreateItem` lets the server select reply recipients.
- `MarkAllItemsAsRead` was introduced in Exchange Server 2013, and `CopyItem` and `MoveItem` exist since Exchange Server 2007.
- A `CreateItem` response for `SendOnly` or `SendAndSaveCopy` has exactly one response message without an item.
- Thunderbird archives an EWS message with a move. Issue #492 says so, and the generic archive code was not traced.

## Sources

- [Issue #491: Allow EWS mail writes following Thunderbird's EWS client](https://github.com/1fach/einfach-mail/issues/491)
- [Epic #490: Mail and calendar feature gaps](https://github.com/1fach/einfach-mail/issues/490)
- [Feature gap research, November 2026](../research/feature-gaps-2026-11.md)
- [ADR 0015: Add idempotent message read-state updates](0015-idempotent-message-read-state-update.md)
- [ADR 0017: Send one plain-text message through Microsoft Graph](0017-safe-plain-text-mail-sending.md)
- [ADR 0018: Reply to one message through Microsoft Graph](0018-native-plain-text-message-reply.md)
- [ADR 0019: Set follow-up flags on cached messages](0019-follow-up-flags-on-cached-messages.md)
- [ADR 0020: Move cached messages between visible folders](0020-move-cached-messages-between-folders.md)
- [ADR 0039: Move messages to Deleted Items](0039-move-messages-to-deleted-items.md)
- [ADR 0040: Move messages to the default Archive folder](0040-move-messages-to-the-default-archive-folder.md)
- [ADR 0047: Share write readiness across account sessions](0047-share-write-recovery-across-account-sessions.md)
- [ADR 0053: Add Linux read-only Exchange Server mail through EWS](0053-linux-read-only-exchange-ews.md)
- [ADR 0058: Gate EWS mail actions by operation](0058-per-operation-ews-mail-capabilities.md)
- [ADR 0065: Define safe EWS calendar event writes](0065-safe-ews-calendar-event-writes.md)
- [EWS read-state write](../../crates/providers/exchange-ews/src/provider/mail/read_state.rs)
- [EWS transport worker](../../crates/providers/exchange-ews/src/transport/worker.rs)
- [Application mail action workflow](../../crates/application/src/mail/workflow/actions.rs)
- [Application send workflow](../../crates/application/src/mail/workflow/send.rs)
- [Thunderbird EWS client operations](../../repos/thunderbird/rust/ews_xpcom/src/client/)
- [Thunderbird operation sender](../../repos/thunderbird/rust/protocol_shared/src/operation_sender.rs)
- [Thunderbird Exchange folder](../../repos/thunderbird/mailnews/protocols/exchange/src/ExchangeFolder.cpp)
- [Microsoft: EWS identifiers in Exchange](https://learn.microsoft.com/en-us/exchange/client-developer/exchange-web-services/ews-identifiers-in-exchange)
- [Microsoft: MoveItem operation](https://learn.microsoft.com/en-us/exchange/client-developer/web-service-reference/moveitem-operation)
- [Microsoft: ReturnNewItemIds](https://learn.microsoft.com/en-us/exchange/client-developer/web-service-reference/returnnewitemids)
- [Microsoft: CreateItem](https://learn.microsoft.com/en-us/exchange/client-developer/web-service-reference/createitem)
- [Microsoft: Flag](https://learn.microsoft.com/en-us/exchange/client-developer/web-service-reference/flag)
- [Microsoft: MarkAsJunk operation](https://learn.microsoft.com/en-us/exchange/client-developer/web-service-reference/markasjunk-operation)
- [Microsoft: MarkAsJunkResponseMessage](https://learn.microsoft.com/en-us/exchange/client-developer/web-service-reference/markasjunkresponsemessage)
- [Microsoft: DeleteItem](https://learn.microsoft.com/en-us/exchange/client-developer/web-service-reference/deleteitem)
- [Microsoft: EWS throttling in Exchange](https://learn.microsoft.com/en-us/exchange/client-developer/exchange-web-services/ews-throttling-in-exchange)
