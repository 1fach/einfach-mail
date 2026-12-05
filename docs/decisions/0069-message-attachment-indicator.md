# ADR 0069: Mark messages that have attachments from the provider's flag

- Status: Accepted; implementation tracked in issue #461
- Date: 2026-12-05
- Owners: Einfach Mail maintainers

## Context

The message list does not show which messages carry attachments (issue #461). The Fluent restyle reserved the slot: the data follow-up table in `docs/design/fluent-workspace/candidate-a.md` lists "Attachments: Graph `hasAttachments`, EWS `HasAttachments`, a domain flag, a cache column, a paperclip in row lane 2". The files named there are not in this tree. They come from the earlier Rust history, as do ADRs 0001 to 0068. This is the first ADR in the Go tree, and it continues that numbering.

Facts that shape the decision:

- Graph v1.0 `message.hasAttachments` "doesn't include inline attachments, so if a message contains only inline attachments, this property is false".
- EWS `item:HasAttachments` is a read-only boolean that is true when an item has at least one visible attachment. Exchange computes it from the `AllAttachmentsHidden` MAPI property, so an item whose only attachments are inline (`IsInline` true) reports false. Both providers therefore share one meaning: at least one non-inline attachment.
- Both providers are server-defined. A sender's client may mark an image inline or not, and Einfach Mail does not parse bodies or attachment lists to reconcile that. The flag is a hint for the list. The reader stays the authority on a message's attachments.
- EWS already requests the field. `messageMetadataPaths` in `internal/providers/ews/wire/item.go` lists `item:HasAttachments`, and the `GetItem` metadata call follows each `SyncFolderItems` `Create` or `Update`. It is a base `Item` property, so no `FindItem` or `AdditionalProperties` change and no server version gate is needed. `evolution-ews` requests it in its summary shapes (`camel-ews-folder.c`). Its parser reads the value case-insensitively and treats anything but `true` as false. That conflates "absent" and "invalid" with "no attachments", so this design does not copy it.
- `wire.Item.HasAttachments` is a `bool` today. An absent element decodes as false, and an invalid value fails the whole response. The forward path (`mail_send.go`) reads it to warn that a forward drops attachments.
- Graph needs `hasAttachments` in `MessageSelect`. Graph's delta link stores the `$select` projection.
- Cached rows have no value, and neither Graph delta nor EWS `SyncFolderItems` re-sends an unchanged message.
- Provider responses are untrusted input (AGENTS.md).

## Decision

### 1. One user-facing meaning

A paperclip means "the server reports at least one non-inline attachment". Graph and EWS agree on it, so the UI makes no provider distinction.

### 2. The domain holds a tri-state

`MessageMetadata` gains `HasAttachments() shared.Option[bool]`, and `MessageMetadataPatch` gains `SetHasAttachments`. `None` means unknown. A false value means the server said no. `CompleteMessage` leaves an unset value as `None`, as it does for the follow-up status and the preview. Application ports pass `domain/mail.Message` and need no new DTO.

### 3. Validate at the provider boundary

A missing or invalid value means unknown, never true, and it never fails a sync.

- Graph decodes `hasAttachments` as a raw JSON value. Only the literals `true` and `false` count. A string, number, object, or `null` becomes `None`. An omitted key leaves the patch field unset, so a sparse delta record keeps the cached value.
- EWS decodes the element text. Only the `xs:boolean` forms `true`, `false`, `1`, and `0`, trimmed, count. An absent or other value is `None`. `wire.Item.HasAttachments` becomes a small type with that rule, and the forward path reads `true` from it, so its behavior is unchanged.
- Graph adds `hasAttachments` to `MessageSelect`. The EWS shape does not change.

### 4. A nullable cache column

Migration 21 adds `mail_messages.has_attachments INTEGER CHECK (has_attachments IS NULL OR has_attachments IN (0, 1))`. `NULL` is unknown. The column joins `messageColumns`, so the store, read, and move statements all carry it. A cached value outside 0 and 1 cannot exist under the constraint, and a decode that meets one returns `ErrCacheInvalidData`.

### 5. Backfill by a forced metadata rescan

Migration 21 follows migration 15, which added the preview. It sets `mail_account_sync_scope.query_version` to 4 (`store.MessageQueryVersion`) and resets every folder's checkpoint: it clears the delta and next links and the last-sync time, zeroes the full-sync generation, clears the active flag, increments `checkpoint_revision`, and clears each row's `full_sync_generation`. The next sync of each folder is a replacement scan from the initial query. Cached rows stay visible while it runs and give way to what the server still holds when it completes. Graph returns the field in the initial delta, and EWS `SyncFolderItems` from an empty state returns every item as a `Create`, which the metadata call fills.

Old rows are `NULL` until their folder's scan reaches them, and `NULL` shows no icon. A user never sees a wrong icon, only a missing one that appears after the scan. No user action is needed. The incremented revision makes a page in flight from the old checkpoint stale.

Every upserted message discards its cached body, as every metadata upsert does today. Opened messages reload their bodies on the next open.

The migration only adds a column and rewrites checkpoint state. Existing caches stay readable, and no row is deleted. A cache cannot be downgraded (`MigrateToVersion` rejects it), so rollback means restoring from the server by dropping the cache.

### 6. UI

The message row shows a paperclip icon in the subject line, after the subject, at the caption size and in the muted color. It appears only when the flag is known and true. The row's accessible details gain "Has attachments", placed after the flag status and before the preview. The row height is unchanged. `internal/ui/components` stays domain-free, and the icon lives in `internal/ui/mail` beside the flag icon.

Synthetic preview screenshots (the offline preview workspace, headless `ui.Tester` render, no real mailbox data): [light](0069-message-attachment-indicator/message-list-attachments-light.png) and [dark](0069-message-attachment-indicator/message-list-attachments-dark.png). The first row has attachments and a follow-up flag, the second has neither, the third has attachments only.

## Alternatives

| Option | Benefits | Costs and risks |
| --- | --- | --- |
| Nullable column, query version bump, checkpoint reset (chosen) | Existing caches fill in without user action. Unknown shows nothing. It reuses the mechanism of migration 15. | Every folder rescans its metadata once and drops cached bodies once. |
| Column `NOT NULL DEFAULT 0` | No rescan. | Old rows show no icon when they have attachments. A false negative is indistinguishable from a real one. |
| Wait for natural updates | No rescan. | Unchanged old mail never gets the value. |
| Fetch the value when a message is opened | Cheap. | The list never shows it for unopened mail, which is the problem. |
| A separate backfill job that calls the providers | No body discards. | A second sync path with its own state, checkpoints, and failure handling. |
| Derive it from `GetItem` attachment lists or bodies | Handles the inline cases. | One request per message, and body parsing of untrusted HTML in the list path. |
| Lenient parse, as `evolution-ews` does | Less code. | An invalid value reads as "no attachments", and an invalid Graph value fails the page. |

## Consequences

- After the upgrade, each folder rescans its message metadata once. The rescan costs one initial delta per Graph folder and one `SyncFolderItems` run plus metadata batches per EWS folder.
- A message whose only attachments are inline shows no icon. That matches both providers' documented behavior. A client that fails to mark an inline image can still produce an icon, and live Exchange behavior is unverified here.
- Verify with the Graph and EWS fixtures (valid, missing, and invalid values), the domain patch tests, the persistence round trip, a migration test that opens a populated version 20 cache and checks its rows and reset checkpoints, a rescan test that fills `NULL` rows, a headless row test, and synthetic preview screenshots. The cache lifecycle model check (`formal-verify-cache-lifecycle`, including `--check-sync`) runs because the store changes.
- Do not claim live provider behavior until a test tenant or a sanitized recorded fixture shows it.

## Sources

- [Microsoft Graph message resource](https://learn.microsoft.com/en-us/graph/api/resources/message?view=graph-rest-1.0), `hasAttachments`
- [EWS HasAttachments element](https://learn.microsoft.com/en-us/exchange/client-developer/web-service-reference/hasattachments)
- [Attachments and EWS in Exchange](https://learn.microsoft.com/en-us/exchange/client-developer/exchange-web-services/attachments-and-ews-in-exchange)
- `evolution-ews`: `src/EWS/camel/camel-ews-folder.c` and `src/EWS/common/e-ews-item.c`, read for behavior only
- `davmail` requests `hasAttachments` only for Graph events and does not read it for EWS mail
- Migration 15 in `internal/persistence/store/migrations.go`, the precedent for the rescan
- `docs/architecture.md` and `docs/ews-design.md`
