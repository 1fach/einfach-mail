# ADR 0032: Recover expired message delta cursors

- Status: Accepted for Linux implementation; live Graph verification remains open
- Date: 2026-11-02
- Owners: Einfach Mail maintainers

## Context

Microsoft Graph can invalidate a message delta token. The documented reset response is `410 Gone` with a `Location` URL that contains an empty `$deltatoken`. The client must replace its local folder snapshot with a full synchronization. Outlook delta-token lifetime has no fixed upper limit.

Einfach Mail commits each message page and its continuation link to SQLCipher. A reset must survive process exit. Clearing a folder before the replacement scan finishes would hide usable mail and discard cached bodies if Graph or the network fails.

## Decision

Return a reset result only for message delta requests that receive `410 Gone`. Require the `Location` URL to use the configured Graph authority, target the requested folder's message delta path, and contain the initial message projection with an empty `$deltatoken`. Store the validated URL as the resumable next link.

Start a replacement generation in one cache transaction. Preserve the current delta link and cached messages. Mark each message returned by the replacement pages with the active generation. During the rebuild, treat removals and cutoff exclusions as unseen records instead of deleting them. Commit each page and its next link atomically.

When the final page arrives, delete messages that were not seen in the replacement generation, clear the remaining generation markers, and save the new delta link in the same transaction. If the process stops before the final page, resume from the saved link and keep the previous snapshot available. Show rebuild progress in the native mail view.

Allow one reset response per synchronization attempt. If Graph resets the replacement cursor again, save its new reset link and return a safe error. The next attempt resumes from that checkpoint.

## Alternatives

| Option | Benefit | Cost |
| --- | --- | --- |
| Keep the old snapshot until a generation-tagged replacement completes | Offline mail and cached bodies remain available after interruptions. The final replacement commits atomically. | Adds generation state and reconciliation logic to SQLCipher. |
| Delete the cached folder when Graph resets its cursor | Avoids replacement-generation tracking. | A failed scan removes usable offline mail and bodies. |
| Return the Graph error and require the user to clear the cache | Keeps reset handling out of the workflow. | Does not recover automatically and asks users to delete valid local data. |

## Consequences

- The application distinguishes a message page from a delta reset. Other Graph operations keep their existing status handling.
- A persistence migration adds active-generation state to folder checkpoints and a generation marker to cached messages. The desktop uses the existing Tokio workspace dependency for its progress channel.
- The workflow bounds reset attempts, page traversal, and response bytes. The provider validates the reset URL before it uses the signed-in user's token.
- Synthetic Graph and SQLCipher tests cover reset mapping, URL validation, interruption, restart, cached-body retention, repeated resets, and final reconciliation.
- No Microsoft 365 test tenant is available. Issue #8's full initial-sync proof remains open.

## Amendment 2026-11-16: Exchange Web Services

The reset rules above also cover an EWS account. They apply to the port signal, so the workflow and the cache needed no change.

- EWS reports a rejected sync state as a `SyncFolderItems` response of class `Error` with `ErrorInvalidSyncStateData`. Microsoft says to fix it by resynchronizing without the sync state. The provider maps it to `MessageDeltaResponse::Reset` for any request, whether the rejected state came from a completed round or from a page in progress (`crates/providers/exchange-ews/src/provider/mail.rs`).
- The reset link is an EWS cursor for the same folder with no sync state. A request built from it carries no `SyncState` element, so the server enumerates the folder from the start. The provider adds no other reset code. Any other error response stays an error.
- The one-reset bound, the replacement generation, the final reconcile, and the cache checkpoints are the Graph rules. A second rejected state in one attempt saves its checkpoint and fails with `RepeatedDeltaReset`. The next attempt resumes the saved rescan.
- The rescan is a read, so it inherits the throttle back-off of [ADR 0068](0068-allow-ews-mail-writes-under-one-safety-contract.md). The reset adds no retry layer.
- A reset leaves the folder's write-recovery marker in place, and the final page of the rescan clears it like any complete round. Pending send markers and calendar rebuild state are not written by a mail reset.
- The unread count follows the cached rows during the rescan. The final page re-baselines `unread_uncached` from the folder count of the same attempt ([ADR 0067](0067-message-previews-folder-unread-counts-and-kinds.md)).
- `SyncFolderHierarchy` stores no sync state, so it has nothing to reset. Each listing starts without one.
- A full EWS enumeration returns every item in the folder, not only the last 90 days. The cache applies the cutoff, as in the first synchronization. The per-attempt page and response limits bound the work, and a limit leaves a resumable checkpoint.
- Live Exchange behavior is unverified. Fixtures and tests are synthetic, and no Exchange host has confirmed the response or the rescan.

## Sources

- [Microsoft Graph delta query overview](https://learn.microsoft.com/en-us/graph/delta-query-overview#synchronization-reset)
- [ADR 0004: Local cache and synchronization](0004-local-data-and-sync.md)
- [ADR 0011: Initial mail synchronization scope](0011-initial-mail-sync-scope.md)
- [EWS ResponseCode](https://learn.microsoft.com/en-us/exchange/client-developer/web-service-reference/responsecode) and [SyncFolderItems operation](https://learn.microsoft.com/en-us/exchange/client-developer/web-service-reference/syncfolderitems-operation)
- Thunderbird lists `ErrorInvalidSyncStateData` and does not recover (`repos/thunderbird/third_party/rust/ews/src/types/common/response.rs`, `repos/thunderbird/rust/ews_xpcom/src/client/sync_messages_for_folder.rs`), read for behavior only
