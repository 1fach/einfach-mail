# EWS flag, move, delete, and archive

Status: proposed design for [issue #492](https://github.com/1fach/einfach-mail/issues/492), written on 2026-11-17. It changes no product code. [ADR 0068](../../decisions/0068-allow-ews-mail-writes-under-one-safety-contract.md) is the contract that each unit below is reviewed against, and its amendment of 2026-11-17 records the rules that this design settles.

An Exchange Server (EWS) account can set read state and nothing else. A Microsoft 365 account can also flag, move, delete to Deleted Items, and archive. This design gives EWS the same four actions. Part 1 is the design. Part 2 is the plan of nine pull requests, U1 to U9, each small enough to verify alone. No capability turns on before the unit that completes it, and no folder menu can reach a write whose capability is off (D13).

Nothing here is verified against an Exchange host. Until the owner's host runs the checks in [Live checks for the Exchange host](#live-checks-for-the-exchange-host), the wording for every write is "implemented and checked against synthetic fixtures, live Exchange unverified".

## Part 1. Design

### Decisions

Each decision names the ADR 0068 rule that it answers. "Contract" means ADR 0068 section 2, and "identity rule" means section 3.

| # | Decision | Reason |
| --- | --- | --- |
| D1 | `MailProvider` gains `mail_capabilities`. Every mail write workflow checks its `MailAction` before it reserves a folder, commits a marker, or calls the provider. Send and reply are included. A move checks the action of its destination (D13). | The calendar workflows already work this way (`crates/application/src/calendar/workflow.rs:688-702`). Without the check, a workflow commits a folder marker for a write that the provider then refuses. |
| D2 | EWS sync requests `item:Flag`. An item without a `FlagStatus` is not flagged. The EWS cursor version goes from 1 to 2, and a version 1 cursor that holds a sync state resets its folder once. | Contract point 5 requires sync to observe a flag before EWS advertises the flag write. Without the reset, a flag that was set before the upgrade stays invisible until the item changes. The owner accepted the same one-time rescan for previews on 2026-11-14. The provider cursor carries the reset, where ADR 0067 section 8 bumped `MESSAGE_QUERY_VERSION` in a migration, because only EWS lacks the flag. The migration resets the checkpoint of every folder of every account, so Graph accounts would rescan for nothing. The cursor version resets only the EWS folders that hold a sync state, needs no migration, and uses the `Reset` result that EWS sync already returns for an invalid sync state (`crates/providers/exchange-ews/src/provider/mail.rs:544-548`). |
| D3 | The flag write accepts `Flagged` and `NotFlagged`. It returns `UnsupportedOperation` for `Complete` before any request. | The desktop requests only those two values (`apps/desktop/src/features/mail/view/follow_up_flag.rs:99-101`), and so does Thunderbird. `Complete` needs a `CompleteDate` rule that no source read for this design states. |
| D4 | The flag write sends one documented `SetItemField` for `item:Flag`. It sends no `PidTagFlagStatus` property. A narrow `quick-xml` step qualifies the `FlagStatus` element as `t:FlagStatus`. | The pinned `ews` crate writes `FlagStatus` without a prefix, which puts it in the wrong XML namespace. See [What the `ews` crate provides](#what-the-ews-crate-provides). Thunderbird sends the same malformed element plus the property, so its statement that the property is required does not show what a well-formed `Flag` does. Value 0 of the property is undocumented. If the server does not apply a well-formed `Flag` alone, D5's read-back reports the write as not confirmed. The user sees a failure, the folder marker stays until the next sync, and the cache never holds a flag that the server did not apply. |
| D5 | The flag write sends nothing when the fresh read already shows the requested status. After an update it reads the item again, and it confirms only when that read shows the requested status. | Skipping the write keeps the dates of a flag that another client set. The read-back turns "accepted but not applied" into an uncertain outcome. D4 rests on two unverified statements, and an `UpdateItem` response does not return the flag. |
| D6 | `MailProvider::move_message` returns the `MessageId` that the provider confirmed. `MailCache::move_message` takes the source ID and the destination ID. Graph returns the requested ID. | EWS `MoveItem` returns a new ID. One port and one cache method fit both providers, because Graph's immutable ID is the case where the two IDs are equal. |
| D7 | Read-state and flag writes require the account sync guard that moves already require. The rule applies to both providers. | Identity rule 5 forbids a further write for a message whose move is uncertain. The guard starts unset in every process, so the rule also holds after a restart. |
| D8 | Archive has no capability of its own. It is a move, gated by `MailAction::Move`, to the visible folder whose kind is `Archive`. The desktop hides the Archive command when no cached folder has that kind. | A capability describes what the provider can do for the whole session. Whether a mailbox has an Archive folder is mailbox data that changes during a session, and the cache already stores it after each sync (ADR 0067). |
| D9 | The fresh read before a move requests `message:IsRead` and `message:IsReadReceiptRequested`. A message that is already read moves, whatever its receipt value. An unread message moves only when `IsReadReceiptRequested` is explicitly false. An unread message that requests a receipt, or that has no receipt value, is refused with the new `MailOperationError::ReadReceiptRisk`. A missing `IsRead` is `InvalidResponse`. Nothing is sent in any refusal. | Contract point 10. Microsoft ties a read receipt to setting `IsRead` (see [Receipts and the move](#receipts-and-the-move)), so a read message cannot send one. No Microsoft page says what a move of an unread message does, so every unread case that is not explicitly safe is refused. The user can mark the message read first, because the read-state write suppresses the receipt (ADR 0058). A missing `IsRead` has no such action, so it gets a different error. |
| D10 | `MoveItem` carries the fresh `ChangeKey` and `ReturnNewItemIds=true`, and it goes through `execute_xml_write`. | Microsoft's `MoveItem` example carries a `ChangeKey`. A stale key then fails instead of moving a changed item. How a server answers a stale key is unverified, and each possible answer has a class in the outcome table. |
| D11 | EWS resolves a well-known folder with the existing batched `GetFolder` request. A kind that the server confirms missing is an absent result (`Ok(None)` on the port). Every failure is an error. | The request and its parser exist and have fixtures (`crates/providers/exchange-ews/src/provider/mail/folder_kinds.rs:24-66`). The Graph workflow also resolves the folder at the time of the move. |
| D12 | One list, `EWS_MAIL_ACTIONS`, names the enabled EWS mail writes. A unit enables a write by adding one entry. | The contract has one minimum build for every write. A table of builds per action would hold the same value four times. |
| D13 | A move checks the action of its destination. `MailAction::for_move_to` maps the destination folder's kind to `Delete` for Deleted Items and to `Move` for every other destination, Archive included. A destination with no cached kind needs `Move`. If the account also lacks `Delete`, the workflow asks the provider for its Deleted Items folder and refuses the move when that folder is the destination. The desktop Move menu omits a destination whose action the profile lacks. | A move to Deleted Items is the delete write (identity rule 6). Without this rule, `Move` would enable `Delete` through the folder menu, and contract point 1 would not hold between U8 and U9. A kind of `None` means unresolved or ordinary (`MailFolder::kind`), and kinds stay unresolved after a failed resolution (ADR 0067 section 5), so the cached kind alone cannot rule out Deleted Items. The extra lookup is one read, and only an account without `Delete` pays for it. |

### What the `ews` crate provides

`Cargo.lock` pins `ews` 0.1.2. The types below were read in `~/.cargo/registry/src/index.crates.io-1949cf8c6b5b557f/ews-0.1.2/src/types/`. A scratch program serialized the three new requests with that crate on 2026-11-16, and the shapes in [Requests and responses](#requests-and-responses) come from its output.

| Need | Type in `ews` 0.1.2 | Result |
| --- | --- | --- |
| `UpdateItem` with `NeverOverwrite` | `update_item::UpdateItem`, `ConflictResolution::NeverOverwrite` (`update_item.rs:17-66`) | Present. The read-state write already uses it. |
| Flag value | `Message::flag` (`common.rs:879`), `Flag`, `FlagStatus` (`common.rs:1358-1373`) | Present, with one defect. See below. |
| `PidTagFlagStatus`, tag 4240 | `PathToElement::ExtendedFieldURI` (`common.rs:60-101`), `ExtendedProperty` (`common.rs:888-895`) | Present. This design does not use it. |
| `MoveItem` with `ReturnNewItemIds` | `move_item::MoveItem`, `CopyMoveItemData::return_new_item_ids` (`move_item.rs:15-21`, `common.rs:257-272`) | Present. |
| Move response | `ItemResponseMessage { items }` (`common.rs:296-300`) | Present. |
| Receipt state | `Message::is_read_receipt_requested` (`common.rs:812`), `Message::is_read` (`common.rs:830`) | Present. |
| Remove a property | `ItemChangeDescription` has only `SetItemField` (`update_item.rs:101`) | `DeleteItemField` is missing. This design does not need it. |

The defect is in serialization. `Flag` has no namespace prefix on its fields, and the crate's own test expects `<t:Flag><FlagStatus>Flagged</FlagStatus></t:Flag>` (`common.rs:1559-1575`). Inside `<UpdateItem xmlns=".../messages">` the bare `FlagStatus` belongs to the messages namespace. Microsoft puts `Flag` and its children in the types namespace. Deserialization is not affected, so sync reads a flag correctly.

Thunderbird vendors the same crate version and sends the same element. Its test server reads the bare `FlagStatus` (`repos/thunderbird/mailnews/test/fakeserver/EwsServer.sys.mjs:1291-1295`).

The options for the defect were these.

- Rewrite the element with `quick-xml` after typed serialization. This design chooses it. ADR 0058 set the precedent with `SuppressReadReceipts` (`crates/providers/exchange-ews/src/provider/mail/read_state.rs:297-332`). It needs no dependency change.
- Wait for an upstream release that adds the prefix. The rewrite accepts an already qualified element, so a later crate upgrade needs no code change.
- Send the request as Thunderbird does. That depends on an undocumented property value and on a server that tolerates the malformed element.

If the host run shows that a well-formed `item:Flag` does not change the flag, the flag capability goes off until a new decision is made. One fallback exists, and this design does not specify it. The write would also set `PidTagFlagStatus` (tag 4240) to 2 to flag a message. Clearing the flag in the documented way would need `DeleteItemField`, which the pinned crate lacks, so the clear request would be raw XML or wait for an upstream release. Thunderbird's value 0 for clearing is undocumented.

### Data shapes

The sketches name the types and signatures. They are not complete code.

Domain, in `crates/domain/src/account.rs`:

```rust
impl MailAction {
	/// Returns the action that a move into a folder of `kind` needs. `None` is a folder whose
	/// kind is unresolved or ordinary.
	pub const fn for_move_to(kind: Option<MailFolderKind>) -> Self {
		match kind {
			Some(MailFolderKind::DeletedItems) => Self::Delete,
			Some(
				MailFolderKind::Inbox
				| MailFolderKind::SentItems
				| MailFolderKind::Drafts
				| MailFolderKind::Archive
				| MailFolderKind::JunkEmail,
			)
			| None => Self::Move,
		}
	}
}
```

It replaces `well_known_folder_mail_action` in `apps/desktop/src/features/mail/view/message_move.rs:63-70`. U1 moves the callers and deletes the desktop function. The generic move and its menu use the same function (D13).

Application port, in `crates/application/src/mail/provider.rs`:

```rust
pub enum MailOperationError {
	// existing variants
	/// The provider cannot rule out a read receipt for this unread message and sent nothing.
	#[error("moving this unread message could send a read receipt")]
	ReadReceiptRisk,
}

pub trait MailProvider: Send + Sync {
	/// Returns the mail actions that the provider supports for `account_id`.
	fn mail_capabilities(
		&self,
		account_id: &AccountId,
	) -> impl Future<Output = Result<MailCapabilities, MailOperationError>> + Send + '_;

	/// Moves one message and returns its ID in `destination_folder`.
	fn move_message(
		&self,
		source_folder: &FolderReference,
		message_id: &MessageId,
		destination_folder: &FolderReference,
	) -> impl Future<Output = Result<MessageId, MailOperationError>> + Send + '_;
}
```

`mail_capabilities` has no default implementation. A default would let a new provider skip the statement, and a wrong default either blocks every write or allows one that the provider cannot do. `Ok` from `move_message` always carries an ID, so a success without an ID cannot reach the cache. The provider returns `MoveOutcomeUnknown` for that response.

Cache port, in `crates/application/src/mail/cache.rs`:

```rust
fn move_message(
	&self,
	source_folder: &FolderReference,
	destination_folder: &FolderReference,
	source_message_id: &MessageId,
	destination_message_id: &MessageId,
) -> impl Future<Output = Result<(), MailCacheError>> + Send + '_;
```

`MessageMoveOutcome` and `WellKnownFolderMoveOutcome` do not change. The desktop removes the moved message from its list by the source ID and then shows the completion state, so it never needs the new ID (`apps/desktop/src/features/mail/view/message_move.rs:218-236`).

Workflow, in `crates/application/src/mail/workflow/actions.rs`:

```rust
async fn ensure_mail_action(&self, action: MailAction) -> Result<(), MailWorkflowError>;
```

It returns `MailOperationError::UnsupportedOperation` when the capability set lacks `action`. The send workflow has the same check with `MailSendProviderError::UnsupportedOperation`.

EWS capability list, in `crates/providers/exchange-ews/src/provider/session.rs`:

```rust
/// The EWS mail writes that are implemented and enabled.
const EWS_MAIL_ACTIONS: &[MailAction] = &[MailAction::SetReadState];
```

`profile_for` advertises the list when the version passes `ExchangeProductVersion::meets_mail_write_minimum`. That method is `supports_read_receipt_suppression` under a new name, with the same build `15.0.847.32` (`crates/providers/exchange-ews/src/wire/version.rs:21-28`). U3 renames it and its two callers.

EWS fresh read, in `crates/providers/exchange-ews/src/provider/mail/read_state.rs` and `mail.rs`:

```rust
/// Builds the `GetItem` request that precedes a write. `properties` are field URIs.
pub(crate) fn get_item_request(message_id: &MessageId, properties: &[&'static str]) -> GetItem;

/// Returns the version evidence, the ID with its change key, and the message.
pub(crate) fn fresh_message(
	response: ParsedGetItemResponse,
	requested_id: &MessageId,
) -> Result<(Option<ServerVersionInfo>, CurrentEwsItemVersion, Message), GetItemError>;

/// Reads the item in `sequence` and checks the version gate again.
pub(super) async fn fresh_message_for_write(
	sequence: &EwsRequestSequence<'_>,
	message_id: &MessageId,
	properties: &[&'static str],
) -> Result<(CurrentEwsItemVersion, Message), MailOperationError>;
```

`fresh_message` is `current_item_version` (`read_state.rs:107-137`) with the message added to its result. `fresh_message_for_write` is `current_message_version_for_write` (`mail.rs:280-301`) with the property list added. The read-state write passes an empty list. The `ews` `Message` stays inside the provider crate.

EWS flag write, in a new `crates/providers/exchange-ews/src/provider/mail/flag.rs`:

```rust
const FLAG_PROPERTIES: &[&str] = &["item:Flag"];

/// Maps the flag of a message. A message without a `FlagStatus` is not flagged.
pub(crate) fn follow_up_flag_status(message: &Message) -> FollowUpFlagStatus;

pub(crate) fn serialize_flag_update_request(
	current: &CurrentEwsItemVersion,
	requested: FollowUpFlagStatus,
) -> Result<Vec<u8>, EwsError>;
```

Sync uses `follow_up_flag_status` too, so the write and sync read a flag with one rule. `confirm_update` (`read_state.rs:170-212`) loses its `requested` parameter and returns `()`, because both state writes share it.

EWS move, in a new `crates/providers/exchange-ews/src/provider/mail/move_item.rs`:

```rust
const MOVE_PROPERTIES: &[&str] = &["message:IsRead", "message:IsReadReceiptRequested"];

/// Why the provider sent no `MoveItem` after the fresh read.
pub(crate) enum MoveRefusal {
	/// The message is unread, and it requests a read receipt or has no receipt value.
	ReadReceiptRisk,
	/// The server returned no `IsRead`.
	ReadStateMissing,
}

pub(crate) fn receipt_safe_to_move(message: &Message) -> Result<(), MoveRefusal>;

pub(crate) fn serialize_move_item_request(
	current: &CurrentEwsItemVersion,
	destination: &FolderId,
) -> Result<Vec<u8>, EwsError>;

pub(crate) struct ParsedMoveItemResponse { /* typed response and the response codes */ }

pub(crate) enum MoveConfirmationError {
	Rejected(ResponseCode),
	Unknown,
}

pub(crate) fn parse_move_item_response(document: &[u8]) -> Result<ParsedMoveItemResponse, EwsError>;
pub(crate) fn confirm_move(response: ParsedMoveItemResponse) -> Result<MessageId, MoveConfirmationError>;

/// Runs the fresh read and the move in one request sequence.
pub(super) async fn move_message_in_session(
	session: &EwsSession,
	message_id: &MessageId,
	destination: &FolderId,
) -> Result<MessageId, MailOperationError>;
```

`receipt_safe_to_move` applies the table in [Receipts and the move](#receipts-and-the-move). `ReadReceiptRisk` maps to `MailOperationError::ReadReceiptRisk`, and `ReadStateMissing` maps to `InvalidResponse`.

### Which action a move checks

A move into Deleted Items is the delete write, so the action depends on the destination (D13).

- `move_message_to_well_known_folder` knows the destination kind from its argument. It calls `ensure_mail_action(MailAction::for_move_to(destination))` first, before it reserves anything.
- `move_message` takes a folder reference, so it reads the kind from the visible folder list that it already loads. It calls `ensure_mail_action(MailAction::for_move_to(kind))` after `validate_visible_move_folders` and before `ensure_move_folders_writable`. A destination with no cached kind needs `Move`. The call comes after the in-memory reservation and before any marker, cache write, or provider write. The workflow takes no marker for a refused move.
- When the destination has no cached kind and the profile lacks `Delete`, `move_message` also calls `well_known_folder(DeletedItems)` on the provider. If that returns the destination folder, the move is refused with `UnsupportedOperation`. If it returns no folder, the mailbox confirmed that it has none, and the move goes on. Any error ends the move, `UnsupportedOperation` included, so an uncertain lookup never allows a delete. The lookup is a read.
- The desktop builds the Move menu from the folders whose `MailAction::for_move_to(folder.kind())` the profile supports. It omits the others, as the command bar already omits a command whose action the profile lacks (`message_reader.rs:259-279`). `prepare_message_move` checks the same action for its destination, and the menu is disabled when no destination remains.

Graph is not affected. Its profile is `AccountCapabilities::full_access()` (`crates/providers/microsoft-graph/src/wire.rs:72`), and `MailCapabilities::full_access()` holds both `Move` and `Delete` (`crates/domain/src/account.rs:116-124`). Every destination passes the check, the extra lookup never runs, and the Graph menu keeps every folder.

With this rule the claims about staging hold. From U8 to U9 an EWS profile has `Move` and not `Delete`. The Delete command is hidden. A generic move to Deleted Items is refused by the workflow and not offered by the menu. Archive is a move to the Archive folder and needs `Move`. A move into a subfolder of Deleted Items is an ordinary move to a folder with no kind, and the receipt rule applies to it as to every move.

### Requests and responses

Every request has the `Exchange2013_SP1` header that `serialize_soap_request` adds (`crates/providers/exchange-ews/src/transport/soap.rs:9-18`). Each write names one item (contract point 12). The read and the write of one operation run in one `EwsRequestSequence`, so they use the one authenticated connection (contract points 9 and 11). Fixtures live in `crates/providers/exchange-ews/src/fixtures/` and hold synthetic IDs only.

#### Sync, changed in U2

`SyncFolderItems` keeps its shape (`mail.rs:471-506`) and adds `item:Flag` to `AdditionalProperties`. `map_message` sets the flag from `follow_up_flag_status` on every `Create` and `Update`. A `ReadFlagChange` still sets only the read state, and the cache keeps the stored flag.

`EwsSyncCursor.version` becomes 2. `request_sync_state` treats a stored cursor in this way.

| Stored cursor | Result |
| --- | --- |
| Version 2 | Used as today. |
| Version 1 without a sync state | Used as a full enumeration. The enumeration uses the new shape. |
| Version 1 with a sync state | `message_delta_page` returns `MessageDeltaResponse::Reset` with a version 2 cursor that has no sync state. It sends no request. |
| Any other version | `InvalidResponse`, as today. |

The reset goes through the replacement generation of ADR 0032, so cached messages stay visible during the rescan. A replacement upsert clears the cached body of that message, and the body loads again when the user opens the message.

Fixture to create: `sync-folder-items-flags.xml`. It holds a `Create` with `Flagged`, an `Update` with `NotFlagged`, a `Create` without a `Flag` element, an `Update` with `Complete`, and a `ReadFlagChange`.

#### Flag write, added in U3

1. `GetItem` with `BaseShape=IdOnly` and `item:Flag`. The provider requires `NoError`, one `Message` item, the requested ID, and a non-empty `ChangeKey`, and it checks the version gate.
2. If the item already has the requested status, the provider returns that status and sends nothing more.
3. `UpdateItem` through `execute_xml_state_write`:

	```xml
	<UpdateItem xmlns=".../messages" MessageDisposition="SaveOnly" ConflictResolution="NeverOverwrite">
		<ItemChanges>
			<t:ItemChange>
				<t:ItemId Id="synthetic-id" ChangeKey="synthetic-ck"/>
				<t:Updates>
					<t:SetItemField>
						<t:FieldURI FieldURI="item:Flag"/>
						<t:Message><t:Flag><t:FlagStatus>Flagged</t:FlagStatus></t:Flag></t:Message>
					</t:SetItemField>
				</t:Updates>
			</t:ItemChange>
		</ItemChanges>
	</UpdateItem>
	```

4. The response must pass `confirm_update`.
5. `GetItem` with the same shape as step 1. The provider confirms only when the item has the requested status.

The serializer builds the typed request and then qualifies `FlagStatus`. It fails before dispatch unless the document has exactly one `Flag` element in the types namespace with exactly one `FlagStatus` child. A child that is already in the types namespace passes unchanged. The request has no `StartDate`, `DueDate`, or `CompleteDate`, and no `SuppressReadReceipts`, because a flag change does not mark a message read.

Fixtures to create: `get-item-flag-flagged.xml`, `get-item-flag-not-flagged.xml`, and `get-item-flag-absent.xml`. The update responses reuse `update-item-success.xml`, `update-item-conflict.xml`, and `update-item-warning.xml`. Tests build the other response variants in code, as `read_state/tests.rs` does.

#### Move, added in U7

1. `GetItem` with `BaseShape=IdOnly`, `message:IsRead`, and `message:IsReadReceiptRequested`. The checks of the flag read apply.
2. `receipt_safe_to_move` decides. A refusal ends the operation.
3. `MoveItem` through `execute_xml_write`:

	```xml
	<MoveItem xmlns=".../messages">
		<ToFolderId><t:FolderId Id="synthetic-folder"/></ToFolderId>
		<ItemIds><t:ItemId Id="synthetic-id" ChangeKey="synthetic-ck"/></ItemIds>
		<ReturnNewItemIds>true</ReturnNewItemIds>
	</MoveItem>
	```

4. `confirm_move` returns the ID of the one returned item.

`parse_move_item_response` parses the document twice, as the update parser does (`read_state.rs:214-235`). The typed parse and the response-code parse must agree on the message count.

Fixtures to create: `get-item-receipt-read-requested.xml`, `get-item-receipt-read-no-value.xml`, `get-item-receipt-unread-not-requested.xml`, `get-item-receipt-unread-requested.xml`, `get-item-receipt-unread-no-value.xml`, `get-item-receipt-no-read-state.xml`, `move-item-success.xml`, `move-item-rejected.xml`, `move-item-stale-change-key.xml`, `move-item-warning.xml`, `move-item-success-without-id.xml`, `move-item-two-items.xml`, `move-item-two-messages.xml`, `move-item-incomplete.xml`, and `move-item-malformed.xml`.

#### Delete and archive, added in U8 and U9

Delete and archive are the move above (identity rule 6). They are never `DeleteItem`. The workflow asks `well_known_folder` for the destination, and EWS answers with the batched `GetFolder` of `folder_kinds_request`, mapped by `map_folder_kinds`. The existing fixtures `get-folder-kinds-resolved.xml` and `get-folder-kinds-archive-missing.xml` cover the response.

### Receipts and the move

Contract point 10 asks whether a move sends a read receipt. No host run answers it, and the Microsoft pages that this design read leave it open. Read on 2026-11-17:

- The [IsReadReceiptRequested](https://learn.microsoft.com/en-us/exchange/client-developer/web-service-reference/isreadreceiptrequested) and [IsRead](https://learn.microsoft.com/en-us/exchange/client-developer/web-service-reference/isread) pages both say that if `IsReadReceiptRequested` is true, setting `IsRead` to true sends a read receipt. The recipient can suppress it with the `SuppressReadReceipt` response object before setting `IsRead`. Neither page says that the element is always returned.
- No page that this design read, the `MoveItem` page included, says that a move or a delete sends a receipt.
- A Microsoft knowledge base article, [Q222163](https://jeffpar.github.io/kbarchive/kb/222/Q222163/), describes a "was deleted without being read" notice for a sender who tracks reads. It does not say whether Outlook or the server sends the notice or which operation causes it. A [Microsoft Q&A thread](https://learn.microsoft.com/en-us/answers/questions/4701005/outlook-issue) shows a user on Exchange who got the same notice from an internal recipient, and it holds no Microsoft answer.

So the documentation ties a receipt to setting `IsRead`, and it neither confirms nor rules out a receipt or a not-read notice when an unread message moves or goes to Deleted Items. The design keeps the refusal for an unread message that requested a receipt, and it lists the question as an unverified statement and a live check. This rule decides each case at the fresh read.

| Message state at the fresh read | Result |
| --- | --- |
| `IsRead` true | Moves. `IsReadReceiptRequested` does not matter and may be missing. |
| `IsRead` false, `IsReadReceiptRequested` false | Moves. |
| `IsRead` false, `IsReadReceiptRequested` true | `ReadReceiptRisk`. Nothing is sent. |
| `IsRead` false, `IsReadReceiptRequested` missing | `ReadReceiptRisk`. Nothing is sent, until a host run shows what servers return. |
| `IsRead` missing | `InvalidResponse`. Nothing is sent. |

The user action that helps is to mark the message read first. That write suppresses the receipt (ADR 0058), and the message then moves whatever its receipt value. The case that a host run can relax is an unread message with a missing receipt value. If servers return `false` for every message that requests no receipt, the case never occurs. If they omit the element, a pull request with that evidence can treat a missing value as false.

### Outcomes

The classes and their order come from contract point 3. A failure before dispatch is checked first, then Confirmed, then the throttled case, then Failed. Everything else is Uncertain.

The transport classifies a throttled response before the provider parses anything (`crates/providers/exchange-ews/src/transport/worker.rs:149-151`). `execute_xml_state_write` reports it as `Throttled`. `execute_xml_write` reports it as `OutcomeUnknown` (`transport.rs:105-116`). The provider adds no second throttle check.

#### Flag write

| Outcome | Condition | Provider result | Folder marker | Cache |
| --- | --- | --- | --- | --- |
| Failed before dispatch | No capability, `Complete` requested, a rejected or invalid fresh read, a version below the gate or unknown, an unexpected serialized shape, a request over the size limit, no authenticated connection, or HTTP 401 on the update | The mapped error. `UnsupportedOperation` for the capability, `Complete`, and the version. | Cleared | Unchanged |
| Confirmed without a write | The fresh read shows the requested status | `Ok(requested)` | Cleared with the cache update | Flag set |
| Confirmed | One `Success` message with `NoError`, one `Message` item, the requested ID, and a non-empty `ChangeKey`. Then the read-back shows the requested status. | `Ok(requested)` | Cleared with the cache update | Flag set |
| Failed | One `Error` message with a matching code other than `NoError` and equal message counts. A conflict is one of these. | `map_response_code(code)` | Cleared | Unchanged |
| Failed, throttled | Any of the three throttled shapes on the update | `RateLimited` | Cleared | Unchanged |
| Uncertain | A `Warning`, a mismatched or missing ID, a missing or extra message or item, malformed XML, a transport failure after dispatch, another HTTP status, a changed connection, a stopped worker, or a read-back that fails, is throttled, or shows another status | `MessageUpdateOutcomeUnknown` | Kept until a complete delta round of the folder | Unchanged |

The workflow already implements the marker column (`crates/application/src/mail/workflow/actions.rs:312-358`). A confirmed write whose cache update fails returns `ConfirmedNeedsSync` and keeps the marker.

#### Move, delete, and archive

| Outcome | Condition | Provider result | Account sync guard | Cache |
| --- | --- | --- | --- | --- |
| Failed before dispatch | No capability, folders in different accounts, an unresolved well-known folder, a rejected or invalid fresh read, a version below the gate or unknown, a receipt refusal (`ReadReceiptRisk`), a missing `IsRead`, a request over the size limit, no authenticated connection, or HTTP 401 on the move | The mapped error. `ReadReceiptRisk` for an unread message that requests a receipt or has no receipt value. `InvalidResponse` for a missing `IsRead`. | Stays ready | Unchanged |
| Confirmed | One `Success` message with `NoError` and exactly one `Message` item whose ID is not empty and passes `MessageId::try_from` | `Ok(id)` | Stays ready when the cache transaction commits | Row and body move to the destination folder under the returned ID |
| Uncertain, throttled | Any of the three throttled shapes | `MoveOutcomeUnknown` | Sync required | Unchanged |
| Failed | One `Error` message with a matching code other than `NoError` and equal message counts. A stale `ChangeKey` and a missing item are among these. | `map_response_code(code)` | Stays ready | Unchanged |
| Uncertain | A `Warning`, a `Success` without a usable ID, a missing or extra message or item, an item that is not a `Message`, malformed XML, a transport failure after dispatch, another HTTP status, a changed connection, or a stopped worker | `MoveOutcomeUnknown` | Sync required | Unchanged |

A throttled EWS move is Uncertain, so it forces an account sync. With D7 that sync also blocks read-state and flag writes until it completes. The user sees the existing notice with **Sync mail**, and the sync adds load to a server that was already busy.

`MoveReconciliationGuard` already implements the guard column (`actions.rs:282-310`, `:374-400`). It also requires a sync when the caller drops the operation and when the cache transaction fails after a confirmed move. The workflow holds both folder reservations for the whole operation.

The contract says "exactly one item with a new non-empty ID". This design reads "new" as "of the item after the move". It does not require the ID to differ from the source ID, because Microsoft says that a move can change the ID, not that it always does.

### Recovery after an uncertain move

1. The provider returns `MoveOutcomeUnknown`. The guard marks the account as needing a sync (`crates/application/src/shared/recovery.rs:34-36`). The cache keeps the source row.
2. The desktop shows the existing notice with **Sync mail** and blocks further moves (`message_move.rs:252-268`).
3. With D7, `prepare_message_write` returns `AccountSyncRequired` for a read-state or flag write until the sync completes. The desktop disables both commands while the notice is shown.
4. `synchronize_account` clears the guard only after every folder completes (`crates/application/src/mail/workflow/sync.rs:45`, `:66`). If the move happened, EWS reports a `Delete` in the source folder and a `Create` in the destination folder (`mail.rs:508-530`). The cache drops the source row and stores the new one.
5. The cached body of the old row is lost. It loads again when the user opens the message. ADR 0068 accepts this loss.

The guard lives in memory, and that is enough after a restart. `AccountWorkflowRecovery` starts with the guard unset (`recovery.rs:24-32`), so a new process allows no move, and with D7 no field write, before one complete account sync.

`ErrorItemNotFound` on a later attempt is a failure of that attempt. No code treats it as proof that an earlier move happened.

Two more holders of an ID were checked.

- The open reader and the selection drop the source ID when a move is confirmed (`message_move.rs:218-236`). After an uncertain move they keep the source row, which is still the cached truth until the sync.
- A pending reply marker stores a source message ID (`crates/persistence/src/shared/schema/migrations.rs:217-243`). An EWS account cannot hold one, because EWS has no send or reply, and after U1 the workflow rejects both before it stages a marker. Issue #493 must decide what the marker means after its source moves.

### Cache transaction for the new ID

`move_cached_message` (`crates/persistence/src/mail/store/writes.rs:3-83`) stays one transaction with three steps.

1. Require that the destination folder exists. Otherwise return `InvalidData`.
2. Copy the source row to the destination. The statement is the existing `MOVE_CACHED_MESSAGE_SQL` with one more parameter:

	```sql
	INSERT INTO mail_messages (account_id, folder_id, message_id, {columns}, body_type, body_content)
	SELECT account_id, ?4, ?5, {columns}, body_type, body_content
	FROM mail_messages
	WHERE account_id = ?1 AND folder_id = ?2 AND message_id = ?3
	ON CONFLICT (account_id, folder_id, message_id) DO UPDATE SET
		{filled_columns},
		body_type = COALESCE(mail_messages.body_type, excluded.body_type),
		body_content = COALESCE(mail_messages.body_content, excluded.body_content)
	```

	`?3` is the source ID and `?5` is the destination ID. If the statement changes no row, return `MessageNotCached`.
3. Delete the source row by `?1`, `?2`, and `?3`. If it deletes no row, return `MessageNotCached`.

A failure in any step rolls back all three. The primary key is `(account_id, folder_id, message_id)` (`migrations.rs:20-36`), so a row with the destination ID in the destination folder is a conflict. That row exists only if a sync stored the moved message first. The existing merge rule then applies. The destination row keeps its values, takes a source value only where its own is `NULL`, and takes the source body only when it has none. The source row is deleted in both cases, and the source ID is never written again.

No other table needs a change. `mail_folder_write_sync_requirement` is keyed by folder, and `mail_pending_send` is covered above. The schema does not change, so the unit needs no migration.

### What the user sees

- **A server below the gate, or with an unknown version.** The profile has no mail write, and the reader shows no command bar, as today (`message_reader.rs:246-256`).
- **Each enabled write.** The reader shows a command only for an action in the profile (`message_reader.rs:259-279`). After U3 an EWS account shows the flag command. After U8 it shows Move and Archive, and the Move menu lists every visible folder except Deleted Items. After U9 it shows Delete, and the menu lists Deleted Items. A hidden command satisfies "hidden or explained" in the acceptance criteria of the issue.
- **Archive.** The command needs `MailAction::Move` and a cached folder whose kind is `Archive`. Without that folder the command is hidden, for both providers, and the Move menu still lists every folder whose action the profile supports. If the folder disappears between the last sync and the click, the workflow returns `WellKnownFolderUnavailable` or the provider error, and the existing message is shown.
- **A move that Exchange Server might report to the sender.** Move, Archive, and Delete of an unread message that requests a receipt, or that has no receipt value, fail with new copy for `ReadReceiptRisk`: "Exchange might send a read receipt when this unread message moves. Mark the message as read, then try again." The read-state write suppresses the receipt, and the message then moves.
- **A move to Deleted Items before U9.** The Move menu omits Deleted Items. A workflow call for it returns `UnsupportedOperation`, which the desktop shows as the existing unsupported-action copy.
- **An uncertain move.** The existing notice asks the user to sync. Read-state and flag commands are disabled until the sync completes.
- **The account sync copy.** `ACCOUNT_SYNC_REQUIRED_MESSAGE` (`apps/desktop/src/features/mail/view.rs:63`) names only archiving, moving, and deleting. U5 changes it to cover read state and flag.
- **The account summary.** `mail_access_summary` already lists each action (`apps/desktop/src/features/account/copy.rs:128-145`). It needs no change.

A Graph account whose folder kinds are not resolved yet shows no Archive command until the next sync resolves them. Before this design the command was shown and the move then failed or resolved the folder at that moment.

### What a second identical request would do

No layer sends a second request. The table states what one would do, as contract point 6 requires.

| Write | Idempotent | A second identical request |
| --- | --- | --- |
| Flag | Yes, for the status | It carries the `ChangeKey` of the first read. If the first request changed the item, the key is stale and `NeverOverwrite` rejects the second. If the first changed nothing, the second sets the same status. A new attempt by the user starts with a new fresh read, and D5 then sends nothing when the status is already set. |
| Move, delete, archive | No | The first success ends the source ID. A second request fails with an item-not-found error, which does not prove that the first one moved the item. That is why a throttled move is Uncertain and why only an account sync reconciles it. |
| `GetItem`, `GetFolder` | Reads | The transport may send a read again after a throttled response (`crates/providers/exchange-ews/src/transport/read_operation.rs:15-32`). A read changes nothing. |

`MoveItem` and `UpdateItem` do not implement `ReadOperation`, and a compile-time test already holds that (`read_operation.rs:63-84`). The provider serializes both to bytes and passes them only to the two write entry points.

### Where this design differs from Thunderbird

Paths are under `repos/thunderbird/`. The code is a read-only reference, and this design copies none of it.

| Topic | Thunderbird | Einfach Mail | Why |
| --- | --- | --- | --- |
| Flag request | `item:Flag` plus property tag 4240, no `ChangeKey`, `AlwaysOverwrite` (`rust/ews_xpcom/src/client/change_flag_status.rs:43-57`, `:82-131`) | `item:Flag` alone with a qualified `FlagStatus`, the fresh `ChangeKey`, `NeverOverwrite`, and a read-back | D4, D5, and contract point 9 |
| Flag in sync | Requests `item:Flag` on Exchange 2013 or later and reads `Flagged` (`rust/ews_xpcom/src/client/sync_messages_for_folder.rs:125-128`, `:179-181`) | Requests it in every sync and stores all three statuses | Every request already names the 2013 SP1 schema |
| Move request | No `ChangeKey`. `ReturnNewItemIds` unless the version is 2010 or older (`rust/ews_xpcom/src/client/copy_move_operations/copy_move_item.rs:121-145`) | The fresh `ChangeKey`. `ReturnNewItemIds` always, behind the 2013 SP1 gate | D10 |
| Move response | A message without an ID is dropped, and the count is not checked (`copy_move_item.rs:147-158`) | Exactly one message and one item, or the outcome is Uncertain | Contract point 3 |
| Local rows | Copies the header, sets the new ID, and deletes the source. It syncs when the server returns no IDs (`mailnews/protocols/exchange/src/ExchangeFolder.cpp:780-815`) | One SQL transaction with the same result. A missing ID is Uncertain and needs a sync. | Identity rules 3 and 4 |
| Receipts | No check before a move | Moves a read message, and refuses an unread message unless the server says it requests no receipt | Contract point 10 |
| Throttling and HTTP 401 | Sends the write again | Never sends a write again | Contract point 4 |

### Unverified statements

No Exchange host and no Microsoft page read for this design confirms these. The Microsoft pages for `MoveItem`, `Flag`, and `FieldURI` were read on 2026-11-16.

1. A well-formed `SetItemField` for `item:Flag` with only `FlagStatus` changes the flag. Microsoft lists `item:Flag` as a field URI and `SetItemField` as a parent of `FieldURI`. It shows no flag update example. Thunderbird's test server says that Microsoft 365 needed the `PidTagFlagStatus` property too (`repos/thunderbird/mailnews/test/fakeserver/EwsServer.sys.mjs:1288-1291`), though Thunderbird observed that with the malformed element. U3 turns the flag capability on before a host run. If the statement is false, the read-back reports every flag attempt as not confirmed, and the user sees a failure. No wrong state reaches the cache.
2. Exchange accepts a `Flag` that has only `FlagStatus`, and it clears the dates when the status becomes `NotFlagged`. The `Flag` page states no rule for dates.
3. A flag change produces an `Update` in `SyncFolderItems`.
4. `GetItem` returns a `Flag` element for a flagged message. What it returns for a message that was never flagged is unknown, so this design reads a missing `FlagStatus` as not flagged.
5. `GetItem` returns `IsRead` for every ordinary message when the request names it. The same may not hold for `IsReadReceiptRequested`. If a server omits it for an unread message that requests no receipt, every move of that message is refused with `ReadReceiptRisk`, and marking the message read is the only way out. A read message is not affected. A host run can relax this one case, as [Receipts and the move](#receipts-and-the-move) says.
6. `MoveItem` accepts a fresh `ChangeKey`, and it rejects a stale one with an `Error` message. Microsoft's example carries a `ChangeKey` and says nothing about validation.
7. `MoveItem` of an unread message that requested a receipt sends no read receipt and no "deleted without being read" notice, whether the destination is Deleted Items or another folder. Microsoft's `MoveItem` page does not mention receipts. The `IsRead` and `IsReadReceiptRequested` pages tie a receipt to setting `IsRead`. A knowledge base article describes a "deleted without being read" notice without saying which operation or which side sends it. This design cannot confirm the statement either way, so it refuses the case.
8. `MoveItem` returns exactly one `Message` item with the ID in the destination folder for a move inside one mailbox. Microsoft states that the response returns the ID of the new item, and that it returns none for a move across mailboxes or into a public folder.
9. The `archive` distinguished ID resolves on the supported versions. ADR 0067 and ADR 0068 already list it.
10. Graph keeps a message ID across a move when the request carries `Prefer: IdType="ImmutableId"`. The Graph transport sends that header for a move (`crates/providers/microsoft-graph/src/transport/worker.rs:293-295`, selected by `uses_immutable_ids` in `transport.rs:100-123`), and the adapter rejects a response whose ID differs from the request (`confirmed_message_move`, `crates/providers/microsoft-graph/src/wire/mail.rs:679-692`). Issue #34 tracks the tenant check.
11. An EWS `GetItem` response may contain a `MeetingRequest`, `MeetingResponse`, or `MeetingCancellation`; no Exchange host run has confirmed the server response shape. T0 recognizes these variants and returns `UnsupportedItemKind` before read-state, flag, or `MoveItem` writes. This does not establish whether meeting-item writes can be supported safely. Owner decision on 2026-11-17: land this narrow refusal and explanation before U9, while full #554 support remains design-only until owner acceptance at T10 ([PR #566](https://github.com/1fach/einfach-mail/pull/566)). Other `RealItem` variants retain `InvalidResponse`; live Exchange behavior remains unverified.

### Live checks for the Exchange host

When U9 merges, issue #492 stays open with the `needs-exchange-host` label and gets this list as a comment (ADR 0068 section 4). The person who runs the checks records the date, the build from `ServerVersionInfo`, and each result, with no address, content, or item ID.

Flag:

1. A well-formed `Flag` alone applies the flag. This is the first check, because U3 enables the flag write before any host run. Flag an unflagged message. The read-back shows `Flagged`, and Outlook or OWA shows the flag. If every attempt ends as an unknown outcome and the flag never appears, the element alone does not apply, and the flag capability goes off until the fallback in [What the `ews` crate provides](#what-the-ews-crate-provides) is designed.
2. Clear the flag. The read-back shows no flag, and Outlook or OWA shows none.
3. Flag a message in Outlook with a start date and a due date. Flag it again in Einfach Mail. No `UpdateItem` is sent, and the dates remain.
4. Change a message in Outlook between the fresh read and the update, if the timing can be arranged. The update is rejected and nothing is overwritten.
5. Flag a message in Outlook. The next sync shows the flag. Clear it in Outlook. The next sync clears it.
6. After the upgrade, the first sync rescans each folder once and shows flags that were set before.
7. Record what `GetItem` returns for a message that was never flagged.

Move, delete, and archive:

1. Move a read message. The response has one item with an ID, the cached row follows it, and the next sync changes nothing for that message.
2. Record whether the returned ID differs from the source ID.
3. Record whether `GetItem` returns `IsReadReceiptRequested` for an unread message that requests no receipt, and for a read message. If the element is missing for an unread message, a pull request with this result decides whether to treat a missing value as false.
4. Move an unread message that requests no receipt, where the server returns `false`. The move succeeds and the message stays unread. Move a read message that requests a receipt. The move succeeds.
5. Try to move, archive, and delete an unread message that requests a receipt. Each is refused, and the server receives no `MoveItem`.
6. Mark that message read in Einfach Mail and move it. The sender receives no receipt.
7. In a test mailbox, send `MoveItem` by hand for an unread message that requests a receipt, to Deleted Items and to another folder. Record whether the sender receives a read receipt or a "deleted without being read" notice. This result decides whether D9 can be relaxed.
8. Send `MoveItem` by hand with a stale `ChangeKey`. Record the response class and code.
9. Delete a message. It is in Deleted Items and can be restored.
10. Archive a message on a mailbox with an Archive folder. On a mailbox without one, the Archive command is hidden.
11. Interrupt the connection during a move. The application reports an unknown outcome, sends nothing again, and the next sync shows the true folder.
12. If the host can throttle, throttle a move. The application reports an unknown outcome and requires one account sync, and read-state and flag commands stay disabled until it completes. Record how long the server asks the client to wait.
13. Record the answer of the batched `GetFolder` for the six distinguished IDs, `archive` included. On a mailbox without an Archive folder, record the response code of the `archive` entry. The lookup reads only `ErrorFolderNotFound` and `ErrorSchemaValidation` as absent, so any other code makes every move to a folder without a cached kind fail while Delete is off. If the server rejects the whole batch because of `archive`, kinds stay unresolved and the same failure follows.
14. Delete a message in Outlook after the last sync, then move it in Einfach Mail. The user sees the copy for a message that changed or moved elsewhere, and the next sync removes the row.

A failing check turns the capability off in a pull request that removes its entry from `EWS_MAIL_ACTIONS`.

## Part 2. Pull request plan

The units merge in number order, one at a time. U2, U5, and U6 have no code dependency on their predecessors, so the order among independent units can change if a review stalls. Each unit runs `bash scripts/check-linux-local.sh`, `cargo depgraph-check check`, and the `clean-code-guard`, `rust-best-practices`, and `rust-comments-rules` passes. Each pull request references #492 without a closing keyword and states "no live Exchange host ran".

| Unit | Outcome | Depends on | Enables | Difficulty |
| --- | --- | --- | --- | --- |
| U1 | Mail workflows check capabilities before a marker | None | Nothing | Sonnet high |
| U2 | EWS sync observes the follow-up flag | None | Nothing | Sonnet medium |
| U3 | EWS flag write | U1, U2 | `SetFollowUpFlagStatus` | Sonnet high, escalate to Fable if a test contradicts the design |
| U4 | The move port returns the confirmed ID, and the cache follows it | U1 | Nothing | Sonnet high |
| U5 | Field writes wait for the account sync guard | U1 | Nothing | Sonnet medium |
| U6 | The Archive command needs a visible Archive folder | None | Nothing | Sonnet medium |
| U7 | EWS `MoveItem` with receipt safety, not reachable | U4 | Nothing | Fable high |
| U8 | EWS well-known folders, move, and archive | U5, U6, U7 | `Move` | Sonnet high |
| U9 | EWS delete to Deleted Items | U8 | `Delete` | Sonnet medium |

Progress:

- 2026-11-17: U1a done, the capability check for read state, flag, send and reply ([PR #555](https://github.com/1fach/einfach-mail/pull/555)). U1b remains, with `MailAction::for_move_to`, the generic-move check and its Deleted Items lookup, and the Move menu.
- 2026-11-17: U1b done, the destination action check for the generic move, its Deleted Items lookup, and the Move menu ([PR #556](https://github.com/1fach/einfach-mail/pull/556)). `for_move_to` takes `Option<MailFolderKind>`, so the rule for a folder with no kind lives in one place. U1 is complete.
- 2026-11-17: U2 done, EWS sync requests `item:Flag`, maps `FlagStatus` to the follow-up flag, and moves the sync cursor to version 2 ([PR #557](https://github.com/1fach/einfach-mail/pull/557)). Each EWS folder rescans once after the upgrade. The flag write stays off.
- 2026-11-17: U3 done, the EWS follow-up flag write ([PR #558](https://github.com/1fach/einfach-mail/pull/558)). `SetFollowUpFlagStatus` is in `EWS_MAIL_ACTIONS` above the 2013 SP1 gate, and the write is implemented and checked against synthetic fixtures, live Exchange unverified. The write takes a small `FlagWrite` type (`Flagged` or `NotFlagged`) where the sketch takes `FollowUpFlagStatus`, so `Complete` is refused before any request and the serializer has no unreachable arm.
- 2026-11-17: U4 done, the move port returns the confirmed ID and the cache follows it ([PR #560](https://github.com/1fach/einfach-mail/pull/560)). `MailCache::move_message` takes the source and destination IDs and re-keys the row, body and state in one transaction. Graph returns the requested ID, and EWS still returns `UnsupportedOperation`. A pending reply marker is not rewritten, because #493 owns it and no provider returns a new ID yet.
- 2026-11-17: U5 done, read-state and flag writes wait for the account sync guard ([PR #561](https://github.com/1fach/einfach-mail/pull/561)). Graph also waits for a sync after an uncertain move. The sync-required copy now covers read state and flag.
- 2026-11-17: U6 done, the desktop offers Archive only when a visible cached folder has kind `Archive` ([PR #562](https://github.com/1fach/einfach-mail/pull/562)). One view rule gates the reader command bar and the action. A Graph account with unresolved folder kinds shows no Archive until a sync resolves them.
- 2026-11-17: U7 done, the EWS `MoveItem` write with the read-receipt rule, not reachable by users ([PR #564](https://github.com/1fach/einfach-mail/pull/564)). EWS still advertises no `Move` or `Delete`. A move needs the account sync guard, so it never lands in a folder whose rescan is open, where its row would lose the replacement generation. A workflow test pins this.
- 2026-11-17: U8 done, EWS well-known folders, move, and archive ([PR #565](https://github.com/1fach/einfach-mail/pull/565)). The port answers a well-known folder lookup with `Option`, where `None` means that the provider confirmed the mailbox has no such folder, and every error, `UnsupportedOperation` included, refuses the action that needs the answer. EWS resolves a kind with the batched `GetFolder` and reads only a per-folder `ErrorFolderNotFound` or `ErrorSchemaValidation` as absent. `Move` is in `EWS_MAIL_ACTIONS` as the last commit, so an EWS user can move and archive mail, and Delete stays off. A rejection that means the message changed or moved elsewhere has its own error, `MessageChanged`, and its own copy. Move and archive are implemented and checked against synthetic fixtures, live Exchange unverified.
- 2026-11-17: U9 implemented in this change. It adds only `Delete` to the existing EWS capability set above the current build gate and reuses the receipt-safe `MoveItem` path to Deleted Items. Synthetic tests cover capability gating, receipt refusal, returned-ID cache handling, and the desktop action and menu. Live Exchange remains unverified; issue #492 stays open for the host checks.

U7 starts on Fable at high effort, because it is the first write that cannot be repeated and the owner uses no Opus for this work. U3 stays on Sonnet at high effort. Its riskiest parts are the `quick-xml` rewrite and the read-back, so escalate it to Fable if a test contradicts the design. Give each pull request an independent verifier. The verifier of U3 reads the serialized request bytes, not only the test results.

### U1. Check mail capabilities in the workflows

**Scope.** Add `MailAction::for_move_to` and `MailProvider::mail_capabilities`. Add `ensure_mail_action` and call it first in `set_message_read_state`, `set_message_follow_up_flag_status`, `move_message_to_well_known_folder` (with `for_move_to(destination)`), `send_message`, and `reply_to_message`. The call comes after the account check and before any reservation, marker, or provider write. `move_message` needs the destination kind, so it calls `ensure_mail_action(for_move_to(kind))` after the visible-folder validation and before `ensure_move_folders_writable`, with the extra Deleted Items lookup that [Which action a move checks](#which-action-a-move-checks) describes (D13). The desktop Move menu lists only destinations whose action the profile supports, and `prepare_message_move` checks the same action. `resolve_pending_send` gets no check. Graph returns `MailCapabilities::full_access()`. EWS returns the mail capabilities of the session profile and applies the account check of `session_for_mail`. The router forwards to the selected provider.

**Files.** `crates/domain/src/account.rs`, `crates/application/src/mail/provider.rs`, `crates/application/src/mail/workflow/actions.rs`, `crates/application/src/mail/workflow/send.rs`, `crates/providers/microsoft-graph/src/provider/mail.rs`, `crates/providers/exchange-ews/src/provider/mail.rs`, `crates/providers/account-router/src/lib.rs`, `crates/persistence/src/test_support/provider.rs`, `apps/desktop/src/app/preview.rs`, `apps/desktop/src/test_support/mail/providers.rs`, `apps/desktop/src/features/mail/view/message_move.rs`, `apps/desktop/src/features/mail/view/message_actions.rs`, `apps/desktop/src/features/mail/view.rs`, `apps/desktop/src/test_support/mail/fixtures.rs` (a Deleted Items folder in the fixture folders), and a new `crates/persistence/src/workflow_tests/mail/capabilities.rs`.

**Acceptance tests.**

- `unsupported_read_state_write_commits_no_marker_and_calls_no_provider_write`. With read-only capabilities the workflow returns `UnsupportedOperation`, `folder_write_sync_required` is false, and the provider log is empty.
- `unsupported_flag_write_commits_no_marker_and_calls_no_provider_write`. The same for the flag.
- `unsupported_move_resolves_no_folder_and_calls_no_provider_move`. Move and the well-known move return `UnsupportedOperation`, and the provider records no folder resolution and no move.
- `delete_needs_the_delete_action_and_archive_needs_the_move_action`. With only `Move`, delete is rejected and archive proceeds. With only `Delete`, the reverse holds.
- `generic_move_to_deleted_items_is_refused_before_any_marker_when_only_move_is_available`. The destination is a cached folder with the `DeletedItems` kind. `move_message` returns `UnsupportedOperation`, `folder_write_sync_required` is false for both folders, the provider records no move, and no reservation outlives the call.
- `generic_move_to_a_kindless_folder_needs_the_move_action`. With only `Delete`, a move to a folder with no kind is refused. With only `Move`, it proceeds.
- `generic_move_to_the_archive_folder_needs_only_the_move_action`.
- `generic_move_to_an_unresolved_deleted_items_folder_is_refused_when_delete_is_unsupported`. The cached kind is `None`, and the fixture provider's `well_known_folder(DeletedItems)` returns the destination. The result is `UnsupportedOperation`, with no marker and no move. A second case lets the lookup report the folder absent and shows that the move proceeds. A third lets it return an error, `UnsupportedOperation` included, and shows that the move ends with that error (changed in U8, which first read `UnsupportedOperation` as absent).
- `generic_move_with_every_action_never_looks_up_deleted_items`. With `full_access`, the provider records no `well_known_folder` call, so Graph behavior does not change.
- `unsupported_send_and_reply_stage_no_pending_marker`. Both return `MailSendProviderError::UnsupportedOperation`, the cache has no pending marker, and the send count is 0.
- `pending_send_resolution_stays_available_without_the_send_action`.
- `move_action_is_delete_only_for_deleted_items`, in the domain crate.
- `reports_the_selected_provider_mail_capabilities`, in the router, next to the calendar test at `lib.rs:624`.
- `ews_mail_capabilities_follow_the_session_profile` and `ews_mail_capabilities_require_the_signed_in_account`.
- Desktop tests, headless: `move_menu_omits_deleted_items_without_the_delete_action`, `move_menu_lists_every_folder_with_move_and_delete`, `move_menu_is_disabled_when_no_destination_remains`, and `prepare_message_move_checks_the_destination_action`.
- Every existing workflow and desktop test passes with the fixture providers at full access.

**Stays off.** Every EWS write except read state. No behavior changes for an account whose profile already matches its provider. Graph advertises `Move` and `Delete`, so its checks, its menu, and its requests do not change.

### U2. Observe the follow-up flag in EWS sync

**Scope.** Add `item:Flag` to `message_metadata_shape`. Add `follow_up_flag_status` and call it from `map_message`. Move `EwsSyncCursor` to version 2 with the table in [Sync, changed in U2](#sync-changed-in-u2). The function lives in `mail.rs` until U3 moves it to `flag.rs`.

**Files.** `crates/providers/exchange-ews/src/provider/mail.rs`, `crates/providers/exchange-ews/src/provider/tests/mail.rs`, `crates/providers/exchange-ews/src/fixtures/sync-folder-items-flags.xml`, `docs/architecture/system.md`.

**Acceptance tests.**

- `message_requests_ask_for_the_follow_up_flag`. The serialized `SyncFolderItems` names `item:Flag`.
- `message_changes_set_the_follow_up_flag_and_read_flag_changes_keep_it`. The fixture maps to `Flagged`, `NotFlagged`, `NotFlagged` for the missing element, and `Complete`. The `ReadFlagChange` patch sets no flag.
- `a_version_1_cursor_with_a_sync_state_resets_the_folder_without_a_request`. The result is `Reset` with a version 2 cursor that has no sync state, and the mock server receives nothing.
- `a_version_1_cursor_without_a_sync_state_continues_the_enumeration`.
- `new_cursors_carry_version_2`, and `cursor_is_scoped_to_one_folder_and_rejects_unknown_versions` now rejects version 3.
- In `crates/persistence/src/workflow_tests/mail/`, `a_provider_reset_keeps_cached_rows_visible_and_a_read_flag_change_keeps_the_stored_flag`. A provider that answers a version 1 cursor with `Reset` keeps the cached rows visible through the replacement round (ADR 0032), and a `ReadFlagChange` in a full round leaves the stored flag unchanged.
- The existing sync tests pass with the new shape.

**Stays off.** Every EWS write except read state. The flag is displayed, and the flag command stays hidden.

### U3. Add the EWS flag write

**Scope.** Rename `supports_read_receipt_suppression` to `meets_mail_write_minimum`. Introduce `EWS_MAIL_ACTIONS`. Generalize the fresh read as in [Data shapes](#data-shapes). Add `flag.rs` with the request, the rewrite, and the five steps of [Flag write, added in U3](#flag-write-added-in-u3). Rename `read_state_write_failure` to `state_write_failure` and use it for both state writes. Implement `set_message_follow_up_flag_status` with the capability check before any request. Add `SetFollowUpFlagStatus` to `EWS_MAIL_ACTIONS` as the last commit. Update `docs/project/status.md` to list the flag write as merged and unverified. The pull request body says that a well-formed `Flag` alone may not apply on a real server (unverified statement 1), and that the user would then see a failed flag write and the folder would wait for a sync.

**Files.** `crates/providers/exchange-ews/src/wire/version.rs`, `provider/session.rs`, `provider/mail.rs`, `provider/mail/read_state.rs`, a new `provider/mail/flag.rs` with `flag/tests.rs`, `provider/tests/mail.rs`, `transport/tests.rs`, three `get-item-flag-*.xml` fixtures, `apps/desktop/src/features/mail/view/tests/`, `docs/project/status.md`, `docs/architecture/system.md`.

**Acceptance tests.**

- `serializes_one_flag_update_with_a_qualified_flag_status_and_no_overwrite`. The document has `SaveOnly`, `NeverOverwrite`, the fresh `ChangeKey`, one `SetItemField` for `item:Flag`, `t:FlagStatus`, no date element, and no `ExtendedFieldURI`.
- `flag_request_fails_before_dispatch_when_the_serialized_shape_is_unexpected`. Two `Flag` elements, no `FlagStatus`, and two `FlagStatus` children each return an error.
- `an_already_qualified_flag_status_passes_unchanged`.
- `the_rewrite_renames_the_flag_status_end_tag_with_the_start_tag`. The output holds `<t:FlagStatus>` and `</t:FlagStatus>`, and no bare `FlagStatus` tag.
- `the_rewrite_changes_nothing_outside_the_flag_status_tags`. The test serializes the typed request, replaces only the two tag names in the expected bytes, and compares the result with the output byte for byte. The item ID and change key hold `+`, `/`, `=`, and `&amp;`.
- `fresh_read_requests_the_flag_and_reads_a_missing_status_as_not_flagged`.
- `a_message_already_at_the_requested_status_receives_no_update`. The mock server sees one `GetItem` and no `UpdateItem`.
- `sets_the_flag_after_a_fresh_read_and_confirms_it_with_a_read_back`. The mock server sees `GetItem`, `UpdateItem`, and `GetItem`, each once in that order.
- `a_read_back_with_another_status_is_an_unknown_outcome` and `a_failed_read_back_after_dispatch_is_an_unknown_outcome`.
- `a_transport_failure_after_the_flag_update_is_dispatched_is_unknown`. The provider returns `MessageUpdateOutcomeUnknown`, sends no second request, and the workflow keeps the folder marker.
- `a_flag_conflict_is_rejected_and_a_warning_is_unknown`, with the mismatched ID, extra message, extra item, incomplete, and malformed variants in the same table.
- `a_throttled_flag_write_is_a_known_failure`. Each of the three shapes returns `RateLimited`, and the update is sent once.
- `http_401_on_the_flag_update_is_not_dispatched_and_not_resent`.
- `complete_status_is_unsupported_before_network_access`.
- `ews_flag_write_rejects_accounts_without_capability_before_network_access`.
- `a_server_below_the_gate_or_with_an_unknown_version_receives_no_flag_update`. The version check on the fresh read returns `UnsupportedOperation`, and the mock server sees no `UpdateItem`.
- `mail_capabilities_hold_each_enabled_action_only_at_or_above_the_minimum_build`.
- In `crates/persistence/src/workflow_tests/mail/write_recovery.rs`, the existing flag tests cover the marker for a rejection, an unknown outcome across a restart, and a marker that cannot be committed. Add `confirmed_flag_with_a_cache_failure_keeps_the_marker` if no test covers it.
- A headless desktop test shows the flag command for a profile with `SetReadState` and `SetFollowUpFlagStatus`, and no Move, Archive, or Delete command.

**Stays off.** `Move` and `Delete`.

### U4. Return the confirmed ID from a move and follow it in the cache

**Scope.** Change `MailProvider::move_message` and `MailCache::move_message` as in [Data shapes](#data-shapes). `confirm_and_cache_move` passes the returned ID to the cache. Graph's `confirmed_message_move` returns the requested ID after its unchanged checks. EWS still returns `UnsupportedOperation`. Change the SQL as in [Cache transaction for the new ID](#cache-transaction-for-the-new-id). `FixtureProvider` gains a configurable moved ID that defaults to the source ID. Run the `blast-radius` skill before editing, because the change crosses the port, the cache, and both providers.

**Files.** `crates/application/src/mail/provider.rs`, `mail/cache.rs`, `mail/workflow/actions.rs`, `crates/persistence/src/mail/store.rs`, `mail/store/writes.rs`, `mail/store/tests/message_metadata.rs`, `mail/store/tests/unread_counts.rs`, `test_support/provider.rs`, `workflow_tests/mail/moves.rs`, `crates/providers/microsoft-graph/src/wire/mail.rs`, `provider/mail.rs`, their tests, `crates/providers/exchange-ews/src/provider/mail.rs`, `crates/providers/account-router/src/lib.rs`, `apps/desktop/src/app/preview.rs`, `apps/desktop/src/test_support/mail/providers.rs`, `apps/desktop/src/test_support/mail/cache.rs`.

**Acceptance tests.**

- `move_rekeys_the_row_and_the_body_to_the_destination_id`. After the move the source ID is absent from both folders, and the destination ID holds the metadata and the body.
- `move_into_an_existing_destination_id_keeps_destination_values_and_fills_gaps`.
- `move_with_a_missing_source_row_changes_nothing`. The result is `MessageNotCached`, and a pre-existing destination row is unchanged.
- `confirmed_move_with_a_new_id_follows_the_message_and_survives_a_reopen`, a workflow test with a provider that returns another ID.
- `confirmed_message_move_reconciles_duplicate_cache_rows_and_preserves_body`, `message_move_cache_failure_rolls_back_and_requests_sync`, and `unknown_message_move_does_not_change_the_cached_folder` pass with the same assertions.
- Graph's `message_move_confirmation_requires_matching_message_and_folder` asserts `Ok` with the requested ID and still rejects another ID or folder.
- The unread-count tests for a move pass with equal IDs and with different IDs.

**Stays off.** Every EWS write except read state and flag. Graph behavior is unchanged.

### U5. Hold field writes until the account sync guard is ready

**Scope.** `prepare_message_write` calls `ensure_account_sync_ready` after the reservation and before it reads or writes the marker. `can_update_message_in` also requires `move_recovery_reason.is_none()`. `ACCOUNT_SYNC_REQUIRED_MESSAGE` currently says "before archiving, moving, or deleting messages", and the recovery notice reuses it (`message_actions.rs:477`). Change it to cover read state and flag, for example "Complete a successful mail sync for this account before changing messages." Check the `FolderSyncRequired` copy at `view.rs:543` the same way.

**Files.** `crates/application/src/mail/workflow/actions.rs`, `apps/desktop/src/features/mail/view.rs`, `crates/persistence/src/workflow_tests/mail/write_recovery.rs`, `apps/desktop/src/features/mail/view/tests/`, `docs/architecture/system.md`.

**Acceptance tests.**

- `field_writes_wait_for_an_account_sync_after_an_unknown_move`. After `MoveOutcomeUnknown`, the read-state and flag workflows return `AccountSyncRequired`, commit no marker, and call no provider write. After `synchronize_account` both succeed.
- `field_writes_need_one_account_sync_in_a_new_session`.
- `read_state_and_flag_commands_are_disabled_while_a_move_awaits_sync`, a headless desktop test.
- `account_sync_required_copy_covers_read_state_and_flag`. A read-state write and a flag write that return `AccountSyncRequired` show text that names no move-only action, and the move recovery notice shows the same text.
- Existing write tests pass. A test that wrote before any sync gains the sync that the desktop already performs.

**Stays off.** Every EWS write except read state and flag. This unit changes Graph in one way. A read-state or flag write now waits for the sync after an uncertain move.

### U6. Offer Archive only with a visible Archive folder

**Scope.** `message_command_bar` adds the Archive command only when `Move` is supported and a folder in `self.folders` has `kind() == Some(MailFolderKind::Archive)`. `prepare_well_known_folder_action` returns `None` for Archive in the same case. Delete is unchanged.

**Files.** `apps/desktop/src/features/mail/view/message_reader.rs`, `message_move.rs`, `apps/desktop/src/test_support/mail/fixtures.rs`, `apps/desktop/src/features/mail/view/tests/`.

**Acceptance tests.**

- `archive_command_is_hidden_without_a_visible_archive_folder`. The Move menu still lists the folders.
- `archive_command_is_shown_when_a_folder_has_the_archive_kind`.
- `archive_command_follows_a_folder_refresh`. The command appears after a refresh adds the kind and disappears after a refresh removes it.
- `delete_command_does_not_depend_on_a_folder_kind`.
- Existing archive tests pass after their fixture folders gain the `Archive` kind.

**Stays off.** Every EWS write except read state and flag.

### U7. Add EWS `MoveItem` with receipt safety

**Scope.** Add `MailOperationError::ReadReceiptRisk` with its desktop copy. Add `move_item.rs` as in [Data shapes](#data-shapes) and [Move, added in U7](#move-added-in-u7). `move_message_in_session` maps `EwsWriteError::NotDispatched` through `MailOperationError::from` and `OutcomeUnknown` to `MoveOutcomeUnknown`. It maps `ReadReceiptRisk` to the new variant and `ReadStateMissing` to `InvalidResponse`. The provider method `move_message` checks that both folders belong to the session account and that the profile supports `Move` or `Delete`, then calls it. No profile has either action yet, so the method still returns `UnsupportedOperation`. Tests call `move_message_in_session` with a session built in the test.

**Files.** `crates/application/src/mail/provider.rs`, `crates/providers/exchange-ews/src/provider/mail.rs`, a new `provider/mail/move_item.rs` with `move_item/tests.rs`, `transport/tests.rs`, the fifteen fixtures named above, `apps/desktop/src/features/mail/view.rs`.

**Acceptance tests.**

- `serializes_one_move_with_the_fresh_change_key_and_new_ids_requested`. The document has one `ItemId` with the `ChangeKey`, the destination `FolderId`, and `ReturnNewItemIds` set to `true`.
- `fresh_read_requests_read_state_and_the_receipt_request`.
- `receipt_rule_allows_and_refuses_each_combination`, a table test over the five rows of the table in [Receipts and the move](#receipts-and-the-move), with a read message that has no receipt value moving and an unread message that has none refused.
- `confirms_only_one_message_with_one_item_and_a_usable_id`.
- `a_success_without_a_usable_id_is_unknown`. A missing `ItemId`, an empty ID, and an ID that `MessageId` rejects are each unknown.
- `a_warning_an_extra_message_an_extra_item_or_a_count_mismatch_is_unknown`.
- `one_error_message_with_a_matching_code_is_rejected`, with the item-not-found and stale-key fixtures.
- `malformed_and_incomplete_move_responses_are_unknown`.
- `moves_a_message_after_a_fresh_read_and_returns_the_new_id`. The mock server sees one `GetItem` and one `MoveItem` on one connection.
- `an_unread_message_that_requests_a_receipt_receives_no_move_item`, `an_unread_message_with_no_receipt_value_receives_no_move_item`, and `a_message_with_no_read_state_receives_no_move_item`. The first two return `ReadReceiptRisk`, and the third returns `InvalidResponse`.
- `a_read_message_with_no_receipt_value_is_moved`.
- `a_server_below_the_gate_or_with_an_unknown_version_receives_no_move_item`.
- `a_throttled_move_is_unknown_in_every_shape_and_sent_once`.
- `http_401_on_the_move_is_not_dispatched_and_not_resent`.
- `a_transport_failure_after_the_move_is_dispatched_is_unknown`.
- `ews_move_rejects_accounts_without_capability_before_network_access`.
- A desktop test shows the receipt copy for `ReadReceiptRisk`.

**Stays off.** `Move` and `Delete`. No user can reach `MoveItem`.

### U8. Resolve EWS well-known folders and enable move and archive

**Scope.** Implement `well_known_folder` for EWS with `folder_kinds_request` and the folder-kind parser. The port answers with `Option<FolderReference>`, and only a per-folder `ErrorFolderNotFound` or `ErrorSchemaValidation` is `None` (absent). Every other response, a transport, parse or throttle failure, and a count mismatch is an error, and the workflow refuses a move on any lookup error, `UnsupportedOperation` included (review of U1b). Add `Move` to `EWS_MAIL_ACTIONS` as the last commit. Update `docs/project/status.md`, `docs/architecture/system.md`, and `docs/product/brief.md` where they describe the EWS mail writes.

**Files.** `crates/providers/exchange-ews/src/provider/session.rs`, `provider/mail.rs`, `provider/tests/mail.rs`, `crates/persistence/src/workflow_tests/mail/folder_actions.rs`, `apps/desktop/src/features/mail/view/tests/`, the three documents.

**Acceptance tests.**

- `ews_well_known_folder_resolves_deleted_items_and_archive_with_one_get_folder`.
- `ews_well_known_folder_reports_a_folder_the_server_confirms_missing_as_absent`, with `get-folder-kinds-archive-missing.xml` and `get-folder-kinds-deleted-items-schema-validation.xml`.
- `ews_well_known_folder_fails_on_every_unconfirmed_answer_and_never_reads_it_as_absent`.
- `ews_well_known_folder_requires_the_signed_in_account_before_network_access`.
- `ews_profile_advertises_move_only_at_or_above_the_minimum_build`.
- `ews_move_through_the_provider_port_returns_the_new_id`, and the same call returns `AccountMismatch` for a destination in another account before any request.
- `archive_with_a_provider_that_returns_a_new_id_follows_the_message`, a workflow test.
- `unknown_archive_outcome_requires_sync_and_keeps_the_source_row`, and the same after a cache reopen.
- A headless desktop test shows Move and Archive, and no Delete, for a profile with `Move`, and a Move menu that lists every visible folder except Deleted Items.
- `ews_generic_move_to_deleted_items_is_refused_while_delete_is_off`, a workflow test with the EWS capability set and a resolvable Deleted Items folder, in the cases of a cached kind and of no cached kind.

**Stays off.** `Delete`. The Delete command is hidden, the Move menu omits Deleted Items, and the workflow refuses a generic move to it (D13).

### U9. Enable EWS delete to Deleted Items

**Scope.** Add `Delete` to `EWS_MAIL_ACTIONS`. Update the three documents. After the merge, add the `needs-exchange-host` label to #492 and post the live checks as a comment. The issue stays open.

**Files.** `crates/providers/exchange-ews/src/provider/session.rs`, `provider/tests/mail.rs`, `crates/persistence/src/workflow_tests/mail/delete_recovery.rs`, `apps/desktop/src/features/mail/view/tests/`, the three documents.

**Acceptance tests.**

- `ews_profile_advertises_delete_only_at_or_above_the_minimum_build`.
- `delete_with_a_provider_that_returns_a_new_id_follows_the_message_into_deleted_items`.
- `delete_of_an_unread_message_that_requests_a_receipt_is_refused_and_explained`. The workflow returns `ReadReceiptRisk`, the guard stays ready, and the desktop shows the copy.
- The existing delete recovery tests pass with a provider that returns a new ID.
- A headless desktop test shows Delete for a profile with `Delete`, and a Move menu that lists Deleted Items.
- `ews_generic_move_to_deleted_items_follows_the_delete_capability`, the U8 workflow test with `Delete` added. The move is not refused for the capability and runs the receipt rule.

**Stays off.** Nothing in issue #492. Send, reply, and every other EWS write stay off.

## Sources

- [ADR 0068: Allow EWS mail writes under one write-safety contract](../../decisions/0068-allow-ews-mail-writes-under-one-safety-contract.md)
- [ADR 0058: Gate EWS mail actions by operation](../../decisions/0058-per-operation-ews-mail-capabilities.md)
- [ADR 0067: Show message previews, folder unread counts, and folder kinds](../../decisions/0067-message-previews-folder-unread-counts-and-kinds.md)
- [ADR 0032: Recover expired message delta cursors](../../decisions/0032-recover-expired-message-delta-cursors.md)
- [ADR 0053: Add Linux read-only Exchange Server mail through EWS](../../decisions/0053-linux-read-only-exchange-ews.md)
- [EWS mail provider](../../../crates/providers/exchange-ews/src/provider/mail.rs)
- [EWS read-state write](../../../crates/providers/exchange-ews/src/provider/mail/read_state.rs)
- [EWS transport](../../../crates/providers/exchange-ews/src/transport.rs)
- [Application mail action workflow](../../../crates/application/src/mail/workflow/actions.rs)
- [Cached message move](../../../crates/persistence/src/mail/store/writes.rs)
- [Graph mail wire](../../../crates/providers/microsoft-graph/src/wire/mail.rs)
- [Thunderbird flag change](../../../repos/thunderbird/rust/ews_xpcom/src/client/change_flag_status.rs)
- [Thunderbird item move](../../../repos/thunderbird/rust/ews_xpcom/src/client/copy_move_operations/copy_move_item.rs)
- [Thunderbird Exchange folder](../../../repos/thunderbird/mailnews/protocols/exchange/src/ExchangeFolder.cpp)
- [Microsoft: MoveItem operation](https://learn.microsoft.com/en-us/exchange/client-developer/web-service-reference/moveitem-operation)
- [Microsoft: Flag](https://learn.microsoft.com/en-us/exchange/client-developer/web-service-reference/flag)
- [Microsoft: FieldURI](https://learn.microsoft.com/en-us/exchange/client-developer/web-service-reference/fielduri)
- [Microsoft: IsRead](https://learn.microsoft.com/en-us/exchange/client-developer/web-service-reference/isread)
- [Microsoft: IsReadReceiptRequested](https://learn.microsoft.com/en-us/exchange/client-developer/web-service-reference/isreadreceiptrequested)
- [Microsoft knowledge base Q222163: Your message was deleted without being read](https://jeffpar.github.io/kbarchive/kb/222/Q222163/)
- [Issue #554: EWS writes for meeting requests, responses, and cancellations](https://github.com/1fach/einfach-mail/issues/554)
