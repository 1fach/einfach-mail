# Product brief

## Purpose

Einfach Mail is a desktop workspace for email and calendar. It aims to pair a familiar, keyboard-friendly mail client with direct Microsoft 365 integration and useful operating-system behavior.

The product name is Einfach Mail. Exchange Online uses Microsoft Graph and delegated access for the signed-in user. Milestone M7 adds a separate Linux account path for mail from Exchange Server installed on premises through EWS. M8 adds read-only EWS calendar views in the shared native agenda; see [ADR 0057](../decisions/0057-read-only-ews-calendar-snapshots.md) and [issue #266](https://github.com/1fach/einfach-mail/issues/266). M9 adds EWS read-state changes only when the authenticated server reports a product build that supports read-receipt suppression. See [ADR 0058](../decisions/0058-per-operation-ews-mail-capabilities.md) and [issue #267](https://github.com/1fach/einfach-mail/issues/267). On 2026-11-14 the owner decided that EWS accounts may also get the other mail writes that Thunderbird's EWS client performs. [ADR 0068](../decisions/0068-allow-ews-mail-writes-under-one-safety-contract.md) allows them one operation at a time under a shared write-safety contract. Flag, move, delete to Deleted Items, and archive come first under [issue #492](https://github.com/1fach/einfach-mail/issues/492), then send and reply under [issue #493](https://github.com/1fach/einfach-mail/issues/493). The follow-up flag, move, delete, and archive are implemented behind per-operation and server-version gates and checked only with synthetic fixtures; live Exchange behavior remains unverified. Send and reply are not implemented for EWS. Planned M11 adds safe EWS calendar actions for one-off timed standalone appointments after implementation and live verification; [ADR 0065](../decisions/0065-safe-ews-calendar-event-writes.md) and [issue #389](https://github.com/1fach/einfach-mail/issues/389) define the boundary. EWS calendar writes remain unavailable until then.

Issue #389 and ADR 0065 accept the request and recovery rules for planned EWS calendar actions. Their implementation and live Exchange verification remain open, so EWS stays view-only.

## First users

Develop and validate the first workflows on Linux for people who use Microsoft 365 work or school accounts or Exchange Server installed on premises. Add Windows and macOS support in later milestones. Keep Windows-specific Outlook integration in the product plan. Personal Microsoft accounts remain out of scope. EWS live-server verification remains open until a test server or sanitized recording is available.

## User outcomes

- Connect a Microsoft account with the system browser and see what access the app requests.
- Read and organize mail without waiting for every screen to make a network request.
- Mark a Microsoft 365 message as junk or restore it to Inbox with a clear explanation of the provider's action.
- Read and manage a calendar in the same application.
- Create and send mail and create, update, or delete supported calendar appointments with clear success and failure states.
- Keep recently synchronized data available when the connection is unavailable.
- Use keyboard navigation, system notifications, and native window behavior where they improve daily work.

## Product rules

- Start with a small, polished mail and calendar loop. Do not copy every Thunderbird or Outlook feature into the first release.
- Treat the Microsoft service as the authority for remote mail and events. Show pending local actions as pending until the service confirms them.
- Explain permission requests in the product and request only the delegated scopes needed for enabled features.
- Keep account secrets and tokens out of UI views and the local mail database.
- Treat message and event content as untrusted. Do not load remote content in email by default.
- Build the application interface in native GPUI views. Consider a browser engine only for rendering sanitized message HTML, with a separate security decision.
- Make sync status, offline state, and failed actions visible. Never imply that a queued action has reached the server.

## First-release scope

The first release supports one active signed-in account at a time. A user may connect a different identity after signing out through the existing account and cache removal flow; simultaneous accounts and in-app account switching are deferred. The Accounts destination shows the active identity without a selector. See [ADR 0060](../decisions/0060-one-active-account-first-release.md) and [issue #268](https://github.com/1fach/einfach-mail/issues/268).

The initial release plan also covers inbox and folder browsing, message reading, basic message actions, calendar viewing, and supported appointment editing and deletion. Calendar writes are limited to explicit timed, standalone appointments in the primary calendar with recoverable confirmation and sync states. On-premises Exchange accounts use EWS for mail and primary-calendar views. M9 adds read and unread state changes only when the server can suppress read receipts. Microsoft 365 junk status uses a Graph v1.0 folder move to Junk Email or Inbox; the app sends no sender report or explicit filter-training instruction, and passive server-side learning from folder placement remains unverified. On-premises EWS junk status uses `MarkAsJunk` at or above build `15.0.847.32`. It moves the message. Mark as junk adds its sender to the Blocked Senders List; Not junk removes it. Synthetic checks pass, but live Exchange behavior remains unverified and the #498 host checklist remains open. Planned M11 EWS calendar actions cover only one-off timed standalone appointments without attendees in the primary calendar; they remain unavailable until the implementation and live Exchange verification pass. Other EWS mail writes become available one at a time under [ADR 0068](../decisions/0068-allow-ews-mail-writes-under-one-safety-contract.md). EWS accounts do not expose unsupported calendar changes. Account setup can discover an EWS endpoint from the mailbox address or accept a manually entered HTTPS endpoint; external Autodiscover destinations require confirmation. Build and verify the first workflows on Linux. Add Windows desktop integration and macOS support in later milestones. The roadmap sequences these workflows. It does not promise all of them in the first runnable prototype.

## Out of scope until a decision changes the brief

- EWS mail writes that have no issue in [epic #490](https://github.com/1fach/einfach-mail/issues/490), and any EWS mail write before its own capability is implemented under [ADR 0068](../decisions/0068-allow-ews-mail-writes-under-one-safety-contract.md).
- EWS calendar writes before M11 implementation and live Exchange verification.
- EWS all-day, recurring, meeting, attendee, resource, online-meeting, and secondary-calendar changes.
- Full Outlook or Thunderbird feature parity.
- Multiple simultaneously connected accounts and in-app account switching; see [ADR 0060](../decisions/0060-one-active-account-first-release.md).
- Mobile clients, team administration, and server-side multi-user access.
- Add-ins, arbitrary plug-ins, and extensions that execute inside email content.
- Application permissions that let the app access mailboxes without the signed-in user.

## Open questions

- Should the first account type include personal Outlook.com accounts as well as work or school accounts?
- Which Windows-specific features matter most: notifications, taskbar unread count, startup behavior, or calendar reminders?
- Which offline actions may queue, and how should the UI explain conflicts?
- What license should the project use?
