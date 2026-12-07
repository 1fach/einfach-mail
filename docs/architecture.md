# Einfach Mail — Architecture

## Overview

**Einfach Mail** is a native Linux desktop mail and calendar client written in pure Go (`CGO_ENABLED=0`) using [`github.com/egoist/mygo`](https://github.com/egoist/mygo) (v0.11.1, `package ui`). It supports Microsoft 365 via Microsoft Graph v1.0 and Exchange Server via Exchange Web Services (EWS), backed by an Adiantum-encrypted local SQLite cache.

---

## Package Structure

```text
.
├── AGENTS.md
├── CLAUDE.md
├── README.md
├── go.mod
├── go.sum
├── bootstrap.go
├── main.go                       # Single-instance lock, composition root, mygo.NewWindow
├── main_test.go                  # Top-level app smoke & composition tests
├── mygo.json
├── preview_env.go
├── settings_adapter.go
├── scripts/
│   └── check-linux-local.sh      # Full pure-Go build, vet, boundary, sync, and race gate
├── resources/
│   └── icon.png
├── docs/
│   ├── architecture.md           # This file
│   └── ews-design.md             # Exchange EWS transport, auth, Autodiscover, and SOAP design
└── internal/
    ├── domain/                   # Pure Go stdlib only
    │   ├── shared/               # AccountID, FolderID, MessageID, EventID, OperationID, TimeRange
    │   ├── account/              # ProviderKind, MailAction, CalendarAction, AccountCapabilities, Profile
    │   ├── mail/                 # MailboxAddress, Folder, FolderKind, MessageSummary, Preview, Draft/Reply/Forward
    │   └── calendar/             # Event, Occurrence, SeriesTemplate, Subject, CreationDraft, EditPatch, TimeZone metadata
    ├── application/              # Domain + bluemonday only (ports and workflows)
    │   ├── shared/               # Reservations (account/folder/view locks), recovery markers, sync budget, errors
    │   ├── applicationtest/      # Shared test fakes for application workflows
    │   ├── account/              # AccountCache port, AccountProvider port, AccountSession, AccountWorkflow, EWS settings
    │   ├── mail/                 # MailCache port, MailProvider port, SanitizedEmailHTML (bluemonday), workflows
    │   └── calendar/             # CalendarCache port, CalendarProvider port, CalendarWorkflow
    ├── persistence/              # ncruces/go-sqlite3 + Adiantum + mygo.Secrets + XDG settings
    │   ├── crypto/               # SecretStore interface, MyGoSecretStore, 256-bit key lifecycle, zeroing helpers
    │   ├── store/                # Encrypted SQLite opener (Adiantum VFS + WAL), XDG paths, lifecycle locks, migrations 1..23
    │   ├── account/              # AccountCache implementation and EWS non-secret connection settings store
    │   ├── mail/                 # MailCache implementation (folders, 90-day cutoff, delta, bodies, previews, unread counts)
    │   ├── calendar/             # CalendarCache implementation (views, occurrences, recurring-series templates, instances and exception links, delta/snapshot replacement, recovery markers)
    │   └── settings/             # XDG appearance settings store (0700/0600)
    ├── providers/                # Pure Go HTTP/XML/OAuth/NTLM
    │   ├── runtime/              # Isolated cancellable worker queue and request execution lifecycle
    │   ├── msgraph/              # Graph v1.0 wire, Entra OAuth PKCE loopback, SecretStore credential binding, provider adapters
    │   ├── ews/                  # Exchange EWS SOAP XML, challenge-first Autodiscover, HTTP/1.1 EPA NTLMv2/Bearer/Basic transport
    │   └── router/               # Selects active Graph or EWS provider and enforces declared AccountCapabilities
    └── ui/                       # Pure MyGo package ui
        ├── theme/                # Fluent light & dark palette, spacing, typography, translucent nav support
        ├── components/           # Reusable domain-agnostic MyGo widgets & keyboard/accessibility helpers
        ├── workspace/            # Persistent shell, Mail/Calendar/Settings destinations (Cmd+1..3), single AccountSession lifecycle, preview harness
        ├── settings/             # Settings sections (Accounts host slot, Appearance, Experimental), theme and translucent nav preferences, persisted appearance
        ├── account/              # Account setup (Microsoft 365 + EWS Autodiscover/manual), permission review, sign-out
        ├── mail/                 # Three-pane / compact Mail view, folder create/rename/move, sanitized reader, composer
        └── calendar/             # Week grid & agenda, mini-month, event details, guarded create/edit/delete & recovery UI
```

---

## Pure-Go Dependency Choices (`CGO_ENABLED=0`)

Every dependency must compile cleanly with `CGO_ENABLED=0` on Linux (`linux/amd64`, `linux/arm64`) and stay actively maintained:

| Capability | Package | Rationale |
|---|---|---|
| Desktop Windowing, GPU UI, Secrets, Single-Instance, Headless Tests | `github.com/egoist/mygo` + `ui` + `mygo.Secrets` + `mygo.App.RequestSingleInstanceLock()` | Pure Go via `purego`, fast incremental builds, built-in `ui.NewTester` + `tt.Access` |
| Encrypted Local Cache (SQLite + WAL) | `github.com/ncruces/go-sqlite3` (`embed`, `driver`, `vfs/adiantum`) | Pure Go (Wasm2Go), zero CGO, supports Adiantum 4 KiB block + WAL encryption at rest |
| HTML Sanitization | `github.com/microcosm-cc/bluemonday` + `golang.org/x/net/html` | Allowlist sanitizer using `x/net/html`, strips scripts/styles/remote loads |
| NTLMv2 + TLS Channel Binding + Auth (EWS) | Pure-Go NTLMv2+EPA builder (`internal/providers/ews/auth`, using `golang.org/x/crypto/md4` + Go stdlib crypto) | Emits `MsvAvTargetName`, RFC 5929 `MsvAvChannelBindings` (including Ed25519/PSS digests), `MsvAvFlags`, and MIC, plus pluggable `Bearer` / TLS `Basic` |
| Microsoft Graph HTTP & OAuth PKCE | Go stdlib `net/http`, `crypto/sha256`, `net`, `encoding/json` | Direct IPv4 loopback PKCE listener + custom `CheckRedirect` disabling authed redirects |
| EWS SOAP XML & Autodiscover | Go stdlib `encoding/xml`, `net.LookupSRV`, `net/http` | Explicit XML namespaces/attributes and pure-Go DNS SRV lookup |
| Timezones & Calendar Math | Go stdlib `time` + `time/tzdata` | IANA TZ database embedded when needed, explicit UTC vs all-day date handling |
| Linux desktop notifications | `github.com/egoist/mygo` (`NewNotification`, `ShowContext`, `OnClick`, `ClearNotifications`, `NotificationsSupported`) | Already a dependency: no new module and no CGO. Its Linux backend sends `org.freedesktop.Notifications.Notify` and listens for `ActionInvoked` on the session bus through the GLib/GIO that MyGo already loads for its windows. Reviewed for issue #508 and rejected: `libnotify` through CGO (breaks `CGO_ENABLED=0`), a hand-written `libnotify` binding through `purego` (a second native library and binding that duplicates MyGo's), and a separate D-Bus client such as `godbus/dbus` (a new dependency and a second session-bus connection that would have to rebuild the click signal MyGo already routes) |

---

## Text Size

**Decision (issue #534).** The app follows the desktop's text size setting. It adds no *Text size* preference to Settings in this change. A later Settings override can multiply the same factor without changing the theme or any view.

**Sources.** MyGo reads the setting into `ui.Preferences.TextScale` (1 is usual, and it follows changes while the window is open):

| Platform | Setting MyGo reads |
| --- | --- |
| Linux (GNOME, and desktops whose settings portal serves it) | `org.gnome.desktop.interface` `text-scaling-factor` through the settings portal, which GNOME's *Large Text* switch and *Text Scaling* control. A desktop whose portal does not serve it reports 1. |
| Windows | The `TextScaleFactor` registry value of the *Text size* accessibility setting, as a percentage. |
| macOS | None. macOS has no system-wide text size setting, so MyGo reports 1 and the app follows nothing there until the Settings override exists. |

The app does not scale the whole window (`GDK_SCALE`, `Xft.dpi`). That would enlarge icons, spacing and borders, and on X11 and Wayland it applies to the display rather than to this app's text.

**Where it is applied.** Once, in `theme.Install`, which every root build calls. It builds the Fluent theme and passes it through `ui.Theme.WithPreferences` with only `TextScale` set, so the theme's `FontSize` is the body size times the factor. The desktop's accent and high contrast setting are not passed: the Fluent palette owns colour.

Everything else reads the size back from the theme (`theme.Scale`), so there is one source:

- `theme.Caption`, `Body`, `Subtitle` and `Title` are the type scale at the window's text size. The base sizes (12, 14, 20 and 24 px) are unexported.
- `theme.Scaled(c, px)` scales a length that must hold a line of text: row, header, chip and hour heights, the hour-grid label column, avatar sizes and the width of the icon rail. Spacing, radii and borders keep their size.

Views never read `ui.Preferences` themselves, and `internal/ui/theme` and `internal/ui/components` still import neither `domain` nor `application`.

**Layout at larger text.** Rows in the message list are not fixed-height: each row is as tall as its text, so list offsets follow the text size with no table of constants. Fixed heights that hold text are scaled as above. The expanded navigation pane keeps its 256 px, because a wider pane would take room from the content beside it, and the rail grows with its icons. The breakpoints that choose the rail and the one-pane mail layout are unchanged. A single-line title, name or event that no longer fits its column is truncated with an ellipsis, as it already was at the usual size; wrapping text wraps.

**Verification.** `textscale_test.go` runs the preview Mail, Calendar (grid, agenda, all-day overflow), Accounts, account setup, Settings and both composers under factors 1.25 and 1.5 in a 1280×800 and a compact window. It fails when a single-line text does not grow with the factor (a fixed box clips it) or when two texts cross where they did not at the usual size. Theme tests cover the factor in `Install`, the type scale and live changes.

## Message Attachment Indicator

**Decision (issue #461).** A message row shows a paperclip when the server reports that the message has at least one non-inline attachment. The flag is a hint for the list. The reader stays the authority on a message's attachments, and Einfach Mail does not parse bodies or attachment lists to reconcile it.

**Field meaning.** Both providers agree, so the UI makes no provider distinction:

| Provider | Field | Inline-only messages |
| --- | --- | --- |
| Microsoft Graph | [`message.hasAttachments`](https://learn.microsoft.com/en-us/graph/api/resources/message?view=graph-rest-1.0) | The property "doesn't include inline attachments", so it is false. |
| EWS | [`item:HasAttachments`](https://learn.microsoft.com/en-us/exchange/client-developer/web-service-reference/hasattachments), see also [Attachments and EWS](https://learn.microsoft.com/en-us/exchange/client-developer/exchange-web-services/attachments-and-ews-in-exchange) | True when the item has at least one visible attachment, computed from the `AllAttachmentsHidden` MAPI property. |

Both values are server-defined, and Graph states the inline-only case while the EWS page does not. That an EWS item with only inline attachments reports false is inferred from "visible" and is unverified. A sender's client may or may not mark an image inline, so a message can still get an icon that the user would not call an attachment. Live Graph and Exchange behavior is unverified. `evolution-ews` requests `item:HasAttachments` in its summary shapes and `davmail` does not read it for EWS mail, both read for behavior only.

**Domain.** `MessageMetadata.HasAttachments()` is an `Option[bool]`. `None` is unknown and never means false. `MessageMetadataPatch.SetHasAttachments` follows the other sparse fields, and an unset value on a new message stays unknown. Ports carry `domain/mail.Message`, so no application DTO is needed.

**Boundary validation.** Provider data is untrusted, so a missing or invalid value means unknown, never true, and never fails a sync.

- Graph reads `hasAttachments` as a raw JSON value. Only the literals `true` and `false` are known. `null`, a string, a number, an object or an array makes the flag unknown. An omitted key leaves a cached value unchanged. `hasAttachments` is added to `MessageSelect`.
- EWS already requests `item:HasAttachments` in the `GetItem` metadata call that follows each `SyncFolderItems` change, on every server version, so its request shape does not change. `wire.Item.HasAttachments` becomes `OptionalBool`, which knows only the `xs:boolean` forms `true`, `false`, `1` and `0` (whitespace trimmed). The forward path (`ReadReplyContext`) reads the same value and fails closed: only a known false hides the "attachments are not included" notice, and a missing or invalid value shows it, as an invalid value failed the decode before. Graph's reply context does not use the flag. `evolution-ews` treats anything but `true` as false, which this design does not copy.

**Cache.** Migration 21 adds `mail_messages.has_attachments INTEGER CHECK (has_attachments IS NULL OR has_attachments IN (0, 1))`. `NULL` is unknown. The column joins `messageColumns`, so the store, read and move statements all carry it, and a move merges it like the other nullable columns. A decoded value outside 0 and 1 returns `ErrCacheInvalidData`.

**Backfill.** Cached rows have no value, and neither Graph delta nor EWS `SyncFolderItems` re-sends an unchanged message. Migration 21 follows migration 15, which added the preview, and adds a real replacement scan:

- It sets `mail_account_sync_scope.query_version` to 4 (`store.MessageQueryVersion`) and resets each folder's checkpoint: delta and next links and last-sync time are cleared, the full-sync generation and active flag are zeroed, `checkpoint_revision` is incremented, and each row's `full_sync_generation` is cleared.
- A folder that caches messages then gets the state `BeginMessageFullResync` sets: `full_sync_active = 1` with generation 1 and no link, because its first request is the initial query (`RestoreSyncState` accepts a replacement that has neither link yet). A folder with no cached message stays a plain initial sync.
- The discarded delta link would have carried any removal that happened before the upgrade, so only a replacement scan can drop a message the server deleted or moved in that window. Rows are pruned by `reconcileFullSync` only when a complete round commits. An interrupted scan has saved its next link, resumes from it after a restart, and prunes nothing. Cached rows stay visible while it runs. Graph returns the field in the initial delta, and EWS returns every item as a `Create` that the metadata call fills. Migration 15 did not start a replacement scan, so rows the server dropped before that upgrade can remain.
- Pending sends, folder write markers and recovery markers are untouched. A folder write marker clears when the first complete round commits, as it does after any sync.
- Old rows are `NULL` until the scan reaches them, and `NULL` shows no icon. A user never sees a wrong icon, only a missing one that appears after the scan, with no user action. The incremented revision makes a page in flight from the old checkpoint stale.
- Every upserted message discards its cached body, as every metadata upsert does, so opened messages reload their body once.
- The migration only adds a column and rewrites checkpoint state. It deletes no row, and existing caches stay readable. A cache cannot be downgraded.

Rejected: a `NOT NULL DEFAULT 0` column (old mail with attachments would show no icon, and a false negative looks like a real one), waiting for natural updates (unchanged old mail never gets the value), fetching the value on open (the list never shows it), a separate backfill job (a second sync path), and deriving it from bodies or attachment lists (a request per message and untrusted HTML in the list path).

**UI.** The paperclip sits in the subject line after the subject, at the caption size in the muted color, and appears only when the flag is known and true. The row's accessible details gain "Has attachments" after the flag status and before the preview. The row height is unchanged. `internal/ui/components` stays domain-free, and the icon lives in `internal/ui/mail` beside the flag icon. The offline preview workspace seeds one row with attachments and a follow-up flag, one with neither, and one with attachments alone.

**Verification.** Synthetic Graph and EWS fixtures cover true, false, missing and invalid values. Persistence tests cover the round trip, a move, a populated schema 20 cache that migrates with its rows intact and its scan state set, a migrated cache whose first complete round prunes a row the server dropped, and an interrupted scan that prunes nothing and resumes after a reopen. The EWS forward notice has a fail-closed test. A headless `ui.NewTester` test compares row pixels for known true, known false and unknown, and checks the accessible description. The cache lifecycle model check runs because the store changes: `--check-sync` reports no drift, and TLC finds no error.

## Message Importance Indicator

**Decision (issue #462).** A message row and the reader header mark a message that the server reports as high importance. Low and normal importance show nothing. The sender sets the value, so it is a hint and never a priority the client acts on. This follows the attachment indicator above and reuses its patterns.

The issue points at a reserved slot in `docs/design/fluent-workspace.md` and its `candidate-a.md`. Neither file exists in this tree, so the placement below is decided here, in the same line as the paperclip and the flag.

**Field meaning.** Both providers agree, so the UI makes no provider distinction:

| Provider | Field | Values |
| --- | --- | --- |
| Microsoft Graph | [`message.importance`](https://learn.microsoft.com/en-us/graph/api/resources/message?view=graph-rest-1.0) | "The possible values are: low, normal, and high." |
| EWS | [`item:Importance`](https://learn.microsoft.com/en-us/exchange/client-developer/web-service-reference/importance), type `ImportanceChoicesType` | `Low`, `Normal`, `High` |

The Graph page lists lowercase values and does not say how a client should treat another case. The decoder accepts any case as a tolerance, not as a documented guarantee. Live Graph and Exchange behavior is unverified. `evolution-ews` requests `item:Importance` in its summary shape, maps `High` to its flagged state, and reads every other value, including an unknown one, as low. `davmail` reads it for calendar and task priority only. Both are read for behavior only, and this design does not copy their fallback: an unknown value is unknown, not low.

**Domain.** `domain/mail.Importance` is an enum with `ImportanceLow`, `ImportanceNormal` and `ImportanceHigh`, and its zero value is none of them. `ParseImportance` accepts the three names in any case, with no trimming, and reports false for anything else. `MessageMetadata.Importance()` is an `Option[Importance]`: `None` is unknown and never means normal. `MessageMetadataPatch.SetImportance` follows the other sparse fields, and an unset value on a new message stays unknown.

**Boundary validation.** Provider data is untrusted, so a missing or invalid value means unknown, never high, and never fails a sync.

- Graph reads `importance` as a raw JSON value. Only a JSON string that `ParseImportance` accepts is known. `null`, a number, a boolean, an object, an array and an unlisted string make it unknown. An omitted key leaves a cached value unchanged. `importance` is added to `MessageSelect`.
- EWS already requests `item:Importance` in the `GetItem` metadata call that follows each `SyncFolderItems` change, on every server version, so its request shape does not change and a test now pins it. The element text is trimmed as XML text and then parsed with `ParseImportance`. An absent or invalid element makes the value unknown.

**Cache.** Migration 22 adds `mail_messages.importance TEXT CHECK (importance IS NULL OR importance IN ('low', 'normal', 'high'))`, the encoding `flag_status` already uses for its enum. `NULL` is unknown. The column joins `messageColumns`, so the store, read and move statements all carry it, and a move merges it like the other nullable columns. A decoded value outside the three names returns `ErrCacheInvalidData`.

**Backfill.** Cached rows have no value, and neither Graph delta nor EWS `SyncFolderItems` re-sends an unchanged message, so migration 22 restarts every folder as the replacement scan that migration 21 starts, for the same reasons: it sets `mail_account_sync_scope.query_version` to 5 (`store.MessageQueryVersion`), clears the delta and next links, last-sync time, row generations and the active flag, increments `checkpoint_revision`, and then sets `full_sync_active = 1` with generation 1 on each folder that caches a message. A folder with none stays a plain initial sync. Rows are pruned only when a complete round commits, an interrupted scan resumes from its saved link and prunes nothing, and cached rows stay visible and show no icon until the scan reaches them. Pending sends, folder write markers and recovery markers are untouched. The migration deletes no row, and a cache cannot be downgraded.

**Composing with migration 21.** A cache that goes from schema 20 to 22 runs both migrations in one open. Migration 21 leaves every folder with messages as a generation 1 replacement scan awaiting its initial query. Migration 22 resets the checkpoint columns it sets and sets the same state again, so the result is one scan, not two, and the cache is rescanned once. The revision rises by two, which only makes a page in flight from an older checkpoint stale. The same reset also covers a cache at schema 21 whose scan is still running: 22 discards its next link and row generations and restarts it from the initial query, so nothing prunes until a complete round of the new scan.

Rejected: a boolean `IsHighImportance` (the issue asks for the enum, and low and normal stay available for sorting or filtering later), reading an unknown value as normal (a false negative looks like a real one), a `NOT NULL DEFAULT` column (old high-importance mail would show no icon and look like normal mail), and the same alternatives to a replacement scan that the attachment decision rejected.

**UI.** Only `ImportanceHigh` shows an icon. In the row it is an exclamation mark in the danger color at the caption size, placed in the subject line after the subject and before the paperclip. The row's accessible details gain "High importance" after the time and before the follow-up flag status. The row height is unchanged. In the reader, the header's metadata line shows the same icon with the visible text "High importance", so assistive technology reads the text and the icon is never the only signal. `internal/ui/components` stays domain-free, and the icon lives in `internal/ui/mail` beside the flag icon. The offline preview workspace seeds one high-importance row.

**Verification.** Synthetic Graph and EWS fixtures cover each level, mixed case, missing, null and invalid values. Persistence tests cover the round trip, a move, a damaged column, a populated schema 21 cache and a schema 20 cache that migrate with their rows intact and their scan state set, a first complete round that prunes a row the server dropped, and an interrupted scan that prunes nothing and resumes after a reopen. A headless `ui.NewTester` test compares row pixels and the accessible description for each level and checks the reader header. The cache lifecycle model check runs because the store changes: `--check-sync` reports no drift, because the covered lifecycle files are unchanged and the schema migrations are outside the model, and TLC finds no error over the baseline state space. Its default config still stops at the known `NoRemovalOfReplacedDatabase` finding that the skill records.

## Account Signature

**Decision (issue #507).** Each account has one plain-text signature. The app inserts it into the editable body when a composer opens, so the user sees it and can edit or delete it per message. It is app-local: nothing stores it on the server, and a send carries it only as part of the body text the user left.

**Storage.** A signature is user-authored personal data, so it lives in the encrypted per-account cache and not in the plaintext XDG appearance settings. Migration 23 adds `mail_signature (account_id TEXT PRIMARY KEY, body TEXT NOT NULL CHECK (length(body) BETWEEN 1 AND 1000))`. The empty signature is no row, so an existing cache needs no backfill and no cached message, checkpoint or marker changes. A cache cannot be downgraded. Signing out removes the cache, and the signature with it; Settings says so. The ports are `MailCache.LoadSignature` and `SaveSignature`, reached through `MailWorkflow`. A save is a local write, not a provider write, so it takes no reservation or recovery marker.

**Value type.** `domain/mail.Signature` parses user text: line endings become `\n`, edge whitespace is dropped (blank input is the empty signature), invalid UTF-8, control characters other than line break and tab, line separators and bidirectional overrides are `ErrSignatureInvalid`, and more than `MaxSignatureRunes` (1000) characters is `ErrSignatureTooLong`. The cache re-parses what it reads, so a damaged row is `ErrCacheInvalidData` and never reaches a composer. `Signature` prints as redacted for every verb, and no code logs its text.

**Insertion.** `Signature.InitialBody` is `"\n\n-- \n" + text` (the standard delimiter has a trailing space), or empty for no signature. The Mail view loads the signature once when it opens and the composer takes it in `openComposerState`. A composer that opened before the load finished gets it on arrival. It goes only into an untouched body of an editable composer with no send awaiting resolution, so it is never inserted twice (a new composer always starts from an empty body), never over typed text, and never while recovering a send. Bodies are not persisted, so reopening from a recovery marker starts a fresh body. Reply, reply all and forward bodies are the user's note, which the provider places above the quoted or forwarded content, so the signature follows the note and precedes the quote. The caret starts above the signature, and the select-all that Tab into the body applies collapses to the start so the first typed character does not replace it.

**Settings.** `ui/mail.SignatureEditor` is a Settings > Accounts card with a multi-line field labeled "Signature", a character count, validation messages and an explicit "Save signature" button that is disabled until the draft is valid and changed. Saving an empty field removes the signature. A failed load disables saving so an unreadable signature is never overwritten, and error text never carries the cause. The editor needs the account's cache, so while Settings shows and an account is connected the workspace opens the account session on its own (`ensureSettingsSession`), without mounting Mail or starting a sync. It goes through the same `beginSessionOpen` as Mail and Calendar, so there is one `OpenSession` per account: opening Mail later reuses the session, and `opening` keeps navigation and sign-out from racing the open. A failed open sets the existing session error state, shown in Settings > Accounts, and is not retried until Mail or Calendar is opened. The store, lock and key semantics are unchanged.

Rejected: plaintext appearance settings (PII outside the encrypted cache), injecting at send time (the user could not see or remove it), a rich-text or per-folder signature (the issue keeps the stored format plain text first), and a per-provider server signature (the signature must stay off the server).

**Verification.** Domain tests cover parsing, the limit and the delimiter. Persistence tests cover the round trip, overwrite, clearing, reopen, an on-disk plaintext scan, account scoping and damaged rows, and migration tests cover a populated schema 22 cache. Composer tests cover each mode inserting once and in place, the empty signature, a late load, typed text, a pending send, a failed load, caret placement and the body sent as the user left it. Headless `ui.NewTester` tests cover the editor and its Settings placement. The cache lifecycle model check runs because the store changes: `--check-sync` reports no drift because only the migration list changed, and TLC finds no error with the known `NoRemovalOfReplacedDatabase` finding excluded. Live Graph and Exchange behavior is unverified.

## Message Search

**Decision (issue #502).** The message list header gets a search field that searches the **selected folder**. The cache answers first, instantly, and the server then adds what the 90-day cache does not hold. Search is read-only: it never writes the cache, never touches a checkpoint, and never takes a reservation. The issue asks for an ADR, and this section is the repository's form of one (as for #461, #462 and #507). Nothing exists today in either layer, so this is the whole feature.

**Scope: current folder.** Rejected: all folders. A folder is what the user is looking at, and it is how both servers scope a cheap query (Graph `/me/mailFolders/{id}/messages`, EWS `ParentFolderIds`). All-folders would pull in Deleted Items and Junk Email, would need ordering and paging that span folders (Graph `/me/messages`, an EWS folder list), and the issue's gap is age, not folder. A cross-folder scope can be added later without changing the types below, because `SearchHit` already carries its folder.

**Flow.** One keystroke stream, one generation counter in the view, one `context` per run:

1. Typing restarts a 250 ms debounce. Enter runs at once. Clearing the field, changing folder or closing the view cancels the run and restores the folder list.
2. The run first lists **cached** matches (`MailCache.SearchMessages`, a bounded SQLite read) and shows them. It then asks the provider (`MailProvider.SearchMessages`) once the query has at least 2 characters, and merges the answer into the list. Both steps use the run's context, and a result whose generation is stale is dropped.
3. Hits merge by `MessageID`. The provider must return the same id sync stores: Graph translates its search ids to immutable ids (see Microsoft Graph below), and EWS ids are the sync ids. A message the cache has is shown as cached whatever the server says. The list stays newest first. Local and server matching differ (substring in the cache, word match on the server), so the list is a union and never claims to be exhaustive.
4. Paging is explicit: 50 hits per request, a "Show more results" row follows the provider cursor, and the list stops at 200 hits with a "refine your search" notice. Cached hits are bounded by the same 200.

**Types.**

- `domain/mail.SearchQuery` is the only way query text enters the system. `ParseSearchQuery` collapses whitespace runs, trims, and rejects invalid UTF-8 and control characters (`ErrSearchQueryInvalid`), the empty string (`ErrSearchQueryEmpty`) and more than `MaxSearchQueryRunes` = 128 runes (`ErrSearchQueryTooLong`, shown as "Search is limited to 128 characters" while the field stays editable). `SearchQuery` prints as redacted for every verb, like `Signature`.
- `application/mail.SearchHit` is `{Message domainmail.Message; Folder FolderReference; Cached bool}`. `SearchPage` is `{Hits []SearchHit; Next Option[SearchCursor]}`. `SearchCursor` is opaque and redacted, because a Graph `@odata.nextLink` carries the query text.
- `MailCache.SearchMessages(ctx, folder, query, limit)` is a read. `MailProvider.SearchMessages(ctx, folder, query, cursor)` is a read and returns `appshared.ErrUnsupportedOperation` where a provider cannot. `MailWorkflow.SearchCached`, `SearchServer` and, from slice (b), `OpenSearchHit` are the only entry points the UI uses.
- `domainaccount.MailActionSearchServer` is a new capability. Graph declares it always (slice (b)) and EWS declares it for `Exchange2013` and later (slice (c), see Exchange Web Services below); for an older EWS server the router refuses the call before it reaches the provider, which returns `ErrUnsupportedOperation` as well, and the view shows the local-only notice. It is a read capability: `Capabilities.IsReadOnly` ignores it, so a view-only account still searches. The view reads it to choose between a server run and the "local results only" notice, so the UI never knows the provider.

**What the cache searches.** `subject`, sender and from name and address, and the stored preview, all with `fold_search(column) LIKE ? ESCAPE '\'` over the folder's rows, newest first, `LIMIT 200`. The `%`, `_` and `\` of the query are escaped in the bound parameter after folding. Bodies are cached only for opened messages, so they are not searched, and the notice says matches in text bodies need the server. No FTS table is added: it would need a new migration and a second copy of mail text in the encrypted file, for a window of 90 days. The query text is a bound parameter and never part of SQL text, so a SQL error cannot echo it.

**Case folding (Unicode).** SQLite's `LIKE` and `lower()` fold ASCII only, so `CAFÉ` would not match `café`. `domainmail.FoldSearchText` is the one definition of "same text": each rune maps to the lower case of the smallest rune of its Unicode simple-folding orbit (`unicode.SimpleFold`), so `É`/`é`, `Ö`/`ö` and Σ/σ/ς agree, and `ß`/`ẞ` fold to `ss`, which is *full* folding for the one letter German speakers expect to match (`STRASSE` finds `Straße`, and `gross` finds `groß`). The price is that a query of `ß` also matches `ss` inside words. The persistence layer registers it as the deterministic SQL function `fold_search` on the connection a search runs on (`go-sqlite3` `CreateFunction`, pure Go, no CGO), and applies it to every searched column and, in Go, to the query. The preview cache and the test fakes call the same function, so cache and preview cannot disagree. There is no Unicode normalization (`golang.org/x/text/unicode/norm` would add a dependency), so a letter written as a base letter plus a combining mark does not match its precomposed form; mail rarely carries that form. Tests pin `é`, `ö` and `ß` in the cache, the preview and the domain function.

**The 90-day window.** The cache holds `appshared.MailSyncWindow` (90 days) from the first sync, so local results are always inside it. A status line under the field says where results come from, with `Role(ui.RoleStatus)`:

| State | Text |
| --- | --- |
| Local run | "Searching this device (last 90 days)…" |
| Server run | "Showing results from this device. Searching the server…" |
| Done, with older hits | "N results. M older results are only on the server." (M counts the hits with `Cached == false`) |
| Done, no older hits | "N results from this device and the server." or "No results on this device or the server." |
| Local only | "N results from the last 90 days on this device. Older mail on the server is not searched for this account." (or "No results on this device in the last 90 days. …" for none) |
| Server capable, 1 character | the local-only line with "Type at least 2 characters to search the server." in place of the notice |
| Cache failed | "Search failed. Try again." (the folder list stays) |
| Server failed | "Server search failed. Showing N results from the last 90 days on this device." |
| Too long | "Search is limited to 128 characters." (the folder list stays) |
| Capped | "Showing the first 200 results. Refine your search to narrow them." |

No line repeats the query. Results replace the folder list only once the cache answers, so the list never blinks empty while a run is pending.

A hit that is not cached carries a "Not on this device" chip, and its accessible details gain "Not on this device" after the time. The chip is text, never color alone.

**Opening a hit that is not cached (slice (b)).** `MailWorkflow.OpenSearchHit(ctx, hit)` fetches the body once with the existing `MailProvider.FetchMessageBody` and prepares it with the same display policy and the same `bluemonday` sanitizer as `OpenMessage` (`PrepareMessageBodyForDisplay`), then returns an `OpenedMessage` whose `LoadedFromCache` is false and whose message is the hit's own metadata. It **stores nothing**: no row, no body, no `StoreMessageBody`, no folder reservation, no sync state, and it calls no cache method at all. It refuses a hit whose folder is not the account's or does not match its message. The opt-in HTML view works the same way: `LoadSearchHitHTML(ctx, hit)` fetches the body again (nothing was kept) and sanitizes it with the rich policy on demand. The row shows the hit's own preview and the "Not on this device" chip, and activating it, by click or by keyboard, opens the reader. The reader shows it read-only. Read state, flag, move, copy, junk, delete, reply and forward are shown disabled, and the reader says "Sync this message first: it is not on this device", because every one of them is cache-backed (`ErrMessageNotCached`, `ErrReplySourceNotCached`) and writing around the cache is the failure mode this design exists to avoid. The disabled buttons are not the only guard: the reader's flag, junk, move, copy, picker, archive and delete handlers return without starting anything for a message that is not in the shown cached list, and every cache-backed `MailWorkflow` write refuses an uncached message before it stages a marker or dispatches (a table test covers each). The narrow-window "More" menu is built from the same commands, so its write items are disabled too, and a headless test chooses each one to prove it. A hit that is cached opens through `OpenMessage` as today. A body that cannot be fetched shows the reader's usual failure text, which never carries the cause, and an answer that arrives after the search changed is dropped like any stale result.

**Sync isolation (#670).** The delta and replacement-scan pruning of #670 trusts that the cache holds what sync wrote. Search therefore has no path to a write: `SearchHit` is a separate type from `domain/mail.DeltaChange`, the cache port exposes no search-result insert, the provider never calls `session.rememberItemID` for a search, and `OpenSearchHit` calls no cache method that writes. A persistence test seeds a cache, runs a server search that returns uncached IDs, opens one, and asserts that row counts, `full_sync_generation`, `checkpoint_revision`, delta links and bodies are byte-identical. A removed or moved server message cannot confuse a scan, because no scan ever sees a hit.

**Microsoft Graph.** v1.0 only, as the transport already enforces (`GraphAPIPathPrefix`). One new read, `ReadSearchMessages`, through the same `Client.Get` (pinned authority, no redirects, response cap, bounded `Retry-After` retry, redacted `URL`):

`GET /v1.0/me/mailFolders/{id}/messages?$search="<phrase>"&$select=<MessageSelect>&$top=50`, with no `Prefer` header, followed by one id translation per page.

- The documented message `$search` ([Use the $search query parameter](https://learn.microsoft.com/en-us/graph/search-query-parameter)) searches `from`, `subject` and `body` by default, sorts results by sent time, and "returns up to 1,000 results". The page requires `ConsistencyLevel: eventual` for directory objects only, so the header is not sent for messages. Folder-scoped `$search` is the form the documented list-messages page does not show, so it is unverified live. If a tenant rejects it, the fallback is `/me/messages` filtered on `parentFolderId` client-side, which is not built until needed.
- **Ids: translate, do not trust `Prefer`.** Delta sync asks for `Prefer: IdType="ImmutableId"` and stores immutable ids. A live check on Outlook.com showed that `$search` does not honor that header: every message the cache held also appeared as a "Not on this device" hit, so the ids differed. Microsoft documents the header on the [immutable identifier](https://learn.microsoft.com/en-us/graph/outlook-immutable-id) page for the requests it names and does not promise it for `$search`; the live answer is that the search response carries the other format. The request therefore sends no `Prefer`, and `wire.API.SearchMessages` converts the page's ids with one `POST /v1.0/me/translateExchangeIds` ([API](https://learn.microsoft.com/en-us/graph/api/user-translateexchangeids), `sourceIdType: restId`, `targetIdType: restImmutableEntryId`) for all of a page's ids, and rebuilds each hit with its immutable id. Nothing is sent for an empty page. The request carries message ids only, never the query. The answer must hold exactly one target per distinct requested id, matched by `sourceId`; a missing, repeated, unrequested or empty entry fails the page as `ErrInvalidResponse`, because a guessed id would merge the wrong message. The cost is one extra request per non-empty page, which the debounce and the 50-hit page bound. The translation is a read: it is never retried by the transport and carries no recovery marker; a 429 reports `ErrRateLimited`, and 401, 403 and every other failure map as for search.
- **Rejected: `internetMessageId` as the match key.** It would avoid the extra request, but it is not unique (a message copied or moved within a mailbox, or a sent item and its inbox copy, share it), it is absent from the `MessageSelect` that sync stores and from the cache schema (a migration for a join key), and it would make the merge a heuristic where `MessageID` is exact.
- **Permission.** The [API page](https://learn.microsoft.com/en-us/graph/api/user-translateexchangeids) lists `User.Read` as the least privileged delegated permission for personal accounts and `User.ReadBasic.All` for work or school accounts, with `User.Read` among the higher ones, so the scopes the app already requests (`Mail.ReadWrite`, `User.Read`, `offline_access`, in `msgraph/config`) cover it and no new consent is needed. That is the documentation's word, not a live result on a work or school tenant. If a tenant answered 403, the server step would fail as `ErrAccessDenied` and the local results would stay.
- **No `$orderby`, `$filter` or `$skip`.** `$search` fixes the order, so the request sends none of them. Paging follows only the opaque `@odata.nextLink`, validated by `Authority.SearchOpaqueLink` (`OpaqueLink` after a 8 KiB cap, `MaxSearchLinkBytes`, checked before the link is parsed, so an oversized link is `ErrResourceLimitExceeded` and a cursor over the cap sends nothing) as every other link ([list messages](https://learn.microsoft.com/en-us/graph/api/user-list-messages) says to apply the whole returned URL and not to extract `$skip`). The 1,000-result ceiling is above our 200 cap, so the cap is the limit users meet.
- **Escaping.** The user's text is always a single KQL phrase: backslash and double quote are escaped with a backslash, the result is wrapped in double quotes, and the whole value is percent-encoded with `%20` for space ("The whole clause must be enclosed in double quotes. If it contains double quotes or backslash, escape it with a backslash. All other special characters must be URL encoded", same page, as documented for directory objects and applied here as the KQL phrase rule). Text such as `a" OR from:x`, `AND`, `*`, `(`, `)` and `subject:` reaches Graph as literal phrase text, never as an operator. The cost is that users cannot type `from:` or `OR`; a later field chooser can add them without trusting free text.
- Results decode through the delta decoder (`WireMessageChange.ToDomain`), so missing and invalid fields mean unknown exactly as in sync. A record that cannot form a message (a required field missing) is dropped, as sync drops it, and does not fail the page. A `nextLink` that fails `SearchOpaqueLink` is `ErrInvalidResponse`, and so is a cursor handed back to the provider that fails it, before any request is sent. Each request is one page, so the pagination budget (which bounds a multi-page traversal) does not apply; the client's response cap does.
- **Errors.** Every failure is a category, never Graph's message. HTTP 400 (a tenant or mailbox that rejects folder-scoped `$search`, or a phrase it cannot parse) is `ErrUnsupportedOperation`. The client retries 429 within its `Retry-After` bound as for every read, and then reports `ErrRateLimited`. An unreachable server or a 5xx is `ErrServiceUnavailable`, a malformed page `ErrInvalidResponse`, and cancellation is the context's error. A 401 from the translation is `ErrSignInRequired` and a 403 `ErrAccessDenied`. The view shows its one "Server search failed" line for all of them.

**Exchange Web Services.** `FindItem` with `<m:QueryString>` over one folder, as in [Perform an AQS search by using EWS](https://learn.microsoft.com/en-us/exchange/client-developer/exchange-web-services/how-to-perform-an-aqs-search-by-using-ews-in-exchange) and [QueryString](https://learn.microsoft.com/en-us/exchange/client-developer/web-service-reference/querystring-querystringtype): `Traversal="Shallow"`, `ItemShape` `IdOnly`, `IndexedPageItemView` (`MaxEntriesReturned="50"`, `Offset`, `BasePoint="Beginning"`), `SortOrder` `item:DateTimeReceived` descending, `ParentFolderIds`, then `QueryString`, in the schema order of the sample.

- **Version gate (docs/ews-design.md §4).** `QueryString` is a string in Exchange 2010 and `QueryStringType` from Exchange 2013, and the AQS guide builds its request at `Exchange2013`. Search is gated at `>= Exchange2013`: `wire.FindItem.MinVersion` returns `Exchange2013` when a query string is set (the existing per-value pattern of `CreateAttachment`), `OperationSupport` gains `QueryStringSearch`, and `CapabilitiesForVersion` adds `MailActionSearchServer` only then. The transport already refuses an operation above the negotiated version with `VersionError` before dispatch, which is the backstop if a caller forgets the capability. Older servers get local results with the notice above, never a downgraded server restriction. Exchange 2010 behavior is unverified, so it is treated as unsupported.
- **A query string excludes restrictions** ("The QueryString element excludes the use of EWS restrictions"), so `FindItem.Body` rejects a request with both, like it already rejects a `CalendarView` with a restriction.
- **Two steps, one parser.** `FindItem` returns only ids and `IndexedPagingOffset`, `TotalItemsInView` and `IncludesLastItemInRange`. The provider then runs the existing chunked `GetMessageMetadata` and the same `mapWireMessageToDelta` that sync uses, so search results get the same bounds, tolerant mapping, Exchange 2013 `item:Preview` gating and unknown-means-unknown rules, and are no more trusted than synced mail. The cursor is the next offset, JSON like the sync cursor (`{version, folder_id, offset}`), and carries no query text: the caller repeats the query with it. A cursor for another folder, with an unknown field, or with an offset outside `1..1000` is refused before any request is sent, and a page that is incomplete but does not move the offset forward, or holds more than 50 items, is `ErrInvalidResponse`, so a repeating server cannot loop the list.
- **Ids.** Sync stores the `ItemId/@Id` of the `GetItem` answer and never the `ChangeKey`, which changes with every edit and is session state for writes. A hit's id is the `Id` of the same metadata `GetItem` (requested by `Id` alone, mapped by `mapWireMessageToDelta`), not the `Id` of the `FindItem` item, so it comes out of the same call shape sync uses and an edited message still merges into its cached row. A test syncs a message, searches for it with a different ChangeKey, and asserts one merged cached row. Unlike Graph `$search` there is no second id format to translate, but that EWS returns one `Id` for one item across `SyncFolderItems`, `FindItem` and `GetItem` is the documented behavior and is unverified live. The search reads metadata with `remember` false, so it never calls `session.rememberItemID`.
- **Errors.** `ErrorQueryFilterTooLong`, `ErrorInvalidIndexedPagingParameters` and `ErrorSchemaValidation` mean the server cannot run this search and are `ErrUnsupportedOperation`, like a Graph 400. `ErrorFolderNotFound` is `ErrFolderNotFound`. Everything else goes through the mapper the sync reads use (throttling retried within the read budget and then `ErrRateLimited`, 401 `ErrSignInRequired`, 403 and access codes `ErrAccessDenied`, 5xx and network `ErrServiceUnavailable`, malformed `ErrInvalidResponse`) and cancellation is the context's error. Those errors carry only the response code, never `MessageText`, so a server that echoes the query does not put it in an error. Text that is only quotes and backslashes leaves no phrase, so the provider answers an empty page without a request.
- **Escaping.** AQS documents no escape for a double quote, so the encoder replaces `"`, `\` and `*` in the user's text with a space (the documentation defines `*` only after the closing quote, so one inside is unverified), wraps the result as one phrase followed by `*` (`"project plan"*`, the documented ordered prefix match, so typing a word prefix finds it), and sends it as element text through `encoding/xml`, which escapes `<`, `&` and `>`. Inside quotes `from:`, `OR`, parentheses and `..` are phrase text. The lossy handling of `"`, `\` and `*` is stated in the UI help and the tests pin it. Text that leaves no word (`*`, `"*"`, only quotes or backslashes) sends no request and gives an empty page without an error, so the local results stand. Matching follows the docs: "Word phase restriction match is always case insensitive", and prefix match is the default.
- **Reference clients, read only.** `evolution-ews` builds `Restriction` search filters in `e_ews_connection_find_folder_items_sync` and has no `QueryString`, and `davmail` builds `Contains` conditions with `ContainmentMode` in `searchMessages` over `FindItem(IdOnly)`. Neither validates AQS, and both support older servers through restrictions. That path is rejected here because a `Contains` restriction scans properties without the content index, and the issue names `QueryString`. No code was copied.

**Safety.**

- **Query text is private.** It lives in the view's input and in one `SearchQuery` for the life of a run. It is never logged, never persisted (no history, no recovery marker, no cache row, no setting, no draft), never in an error: every search error is a category from `appshared` (`ErrUnsupportedOperation`, `ErrServiceUnavailable` for offline and network failures, `ErrRateLimited`, `ErrInvalidResponse`), mapped by the existing provider error mappers, and the UI message never carries a cause. Redacted `Format` on `SearchQuery`, `SearchCursor` and the Graph `URL` covers accidental `%v`. Search is a read, so `AccountRecovery` and reservations are untouched.
- **Bounds.** 128-rune query, 50 per page, 200 hits, the existing response-size caps, and `PaginationBudget` for Graph pages.
- **Untrusted results.** Every hit passes the provider decoders and the delta field validation. Subjects, senders and previews are text, never HTML. Bodies pass `SanitizedEmailHTML` on open, and the opt-in HTML view is available because it too sanitizes on demand and never persists.
- **Transport.** No new client, no new origin, no redirect, and no search request header except `Authorization` and the user agent (the id translation adds a JSON content type). EWS keeps connection-pinned auth and the safe single `401` re-auth.

**Cancellation and lifecycle.** Each run has a child `context` of the view's root context and a generation number. A new query, a folder change, `Close` or sign-out cancels the old context, and any result with a stale generation is dropped on the UI thread. Both providers are context-aware (`runtime.Run` for Graph, `Session.Call` for EWS), so cancel aborts the HTTP request. Results reach the view through `postUI` and `Window.Update`; no `*ui.Context`, element or part is stored across passes, the search field is an app-owned `string` bound with `c.Key("mail-search-field")` plus a `ui.Handle` for focus, and the result list reuses the folder list's keyed `ListBox` rows. Search holds no `ReservationRegistry` entry and does not call `beginReconciliation`, so a sync, a move or a send never waits on it, and it never waits on them. The provider call goes through the same worker queue as other reads, so a long search can wait behind sync but does not block it, and cancelling frees its slot. `CanNavigateAway` ignores search.

**UI.** The search field sits in the message list header with the accessible name "Search messages", a clear button ("Clear search"), and `Ctrl+F` (focus), `Enter` (run now) and `Esc` (clear and return focus to the list) shortcuts. Results use the existing `ListBox` and row, with the chip above. The list shows "No messages match your search." when nothing matches, and the status line carries the local-only notice. A sync that lands while a search is shown reruns it over the refreshed cache, and a folder change clears it. A cache-backed write (read state, flag, move, junk, delete) on an opened result patches or removes that row in the shown results, in the cached and the server list alike, through the same path that updates the folder list, so the two lists never disagree. A removed message is remembered until the search is cleared, so a server page that was in flight, or a later one, does not bring it back. "Show more results" runs on the search's own context, so a new query, Esc, Clear search or a folder change aborts a page request. The offline preview workspace searches its synthetic messages in its cache and keeps server search unsupported, so it shows the local-only notice; the chip and the server merge are covered by headless tests with a fake provider that declares the capability.

**Verification.** Failing tests come first, with synthetic data only: `SearchQuery` parsing (quotes, operators, control characters, non-ASCII, length); Graph URL building (golden strings for escaping and `%20`) and decoding; the EWS request XML (element order, escaping, the `FindItem` restriction conflict), the `Exchange2013` gate and the capability flag, and response parsing; the cache search (`LIKE` escapes, folder scope, limit, account mismatch); merge and labelling; the unchanged-cache test above; cancellation and stale-generation drops under `-race`; a log-capture test with a canary query across every layer and error path; and headless `ui.NewTester` tests for typing, Enter, Esc, `Ctrl+F`, the accessible names, the status line and the chip. Mutations flip each of these guards. A live check of #680 on Outlook.com confirmed folder-scoped `$search` and read-only opening, and found the id mismatch fixed above; the fixed behavior needs the same check again. Work or school Graph tenants and Exchange behavior are unverified until a Microsoft 365 tenant (Graph) or a real or recorded Exchange 2013+ server (EWS) runs it, and no document or issue claims it before then.

**Delivery.** The change is larger than one review reads well, so it ships in three slices that each pass the gates alone: (a) the domain query, the application workflow and ports, the cache search, the UI and preview, with both providers returning `ErrUnsupportedOperation` and `MailActionSearchServer` false for every provider, so the UI shows the local-only notice (this slice); (b) Graph server search, `OpenSearchHit`, the read-only reader and the slice (a) fixes (shipped, #502 stays open); (c) EWS server search, its gate and the capability (shipped, closes #502).

Rejected: server-first with the cache as an offline fallback (slow on every keystroke, and offline search would be a degraded mode instead of the base case), all-folders scope (above), inserting server hits into the cache (breaks #670 and expands the write surface), a new search-folder or `SearchFolder` server object (a write), local-only FTS5 (a second copy of mail text and a migration, and it still cannot reach older mail), `$search` operators from free text (injection by accident, see escaping), and the Microsoft Search API `/search/query` (a separate service with its own scopes and ranking, not the mailbox `$search` the issue names).

## Permanent Delete

**Decision (issue #501).** The user can permanently delete one message that is already in Deleted Items, and (second slice) empty Deleted Items, on both providers. Nothing else is deletable permanently: no Shift+Delete from Inbox, no folder deletion. Both actions are irreversible, so they follow the write-safety contract below and never run without an explicit confirmation.

**Slices.** (a) Single-message permanent delete on both providers (shipped, #682). (b) Empty Deleted Items (shipped, closes #501). Slice (b) was a separate PR: the Graph enumerate-and-batch path alone is most of a PR (pagination, `$batch` building, per-item partial-failure reports, tally copy), and slice (a) is independently shippable and verifiable.

### Provider semantics (cited)

| | Single message | Empty Deleted Items |
| --- | --- | --- |
| Graph v1.0 | `POST /me/messages/{id}/permanentDelete`, no body, `204 No Content` | No empty-folder call in v1.0. Enumerate then `$batch` of `permanentDelete`, at most 20 per batch |
| EWS | `DeleteItem DeleteType="HardDelete"` (`>= Exchange2007_SP1`) | `EmptyFolder DeleteType="HardDelete" DeleteSubFolders="false"` (`>= Exchange2010`) |

- **Graph `permanentDelete` goes to Purges, not to a state the user can recover.** The v1.0 reference says the message is placed in the Purges folder of the mailbox's Recoverable Items ("dumpster"), which Outlook and OWA cannot open; it is removed after the retention period unless a hold applies. It is therefore "cannot be undone" for the user, but not instantly erased from the service. The confirmation copy says "cannot be undone" and does not say "erased from Microsoft servers". The v1.0 endpoint exists, so the issue's "v1.0 only, never beta" rule holds. [message: permanentDelete (v1.0)](https://learn.microsoft.com/en-us/graph/api/message-permanentdelete?view=graph-rest-1.0)
- **EWS uses `HardDelete`, not `SoftDelete`.** EWS `HardDelete` permanently removes the item and `SoftDelete` moves it to the Recoverable Items dumpster, where the user can still recover it with "Recover Deleted Items". `SoftDelete` would make the dialog's "cannot be undone" false. `HardDelete` also matches Graph's Purges outcome, matches the references (Thunderbird `delete_messages.rs`, evolution-ews `camel-ews-folder.c`, DavMail `EwsExchangeSession`, all `HardDelete`), and `DeleteItem` is `Exchange2007_SP1` so it needs no per-operation version gate beyond the baseline already in [ews-design.md](ews-design.md) §4. [DeleteItem operation](https://learn.microsoft.com/en-us/exchange/client-developer/web-service-reference/deleteitem-operation), [Deleting items by using EWS](https://learn.microsoft.com/en-us/previous-versions/office/developer/exchange-server-2010/dn424877(v=exchg.140))
- **EWS `ErrorItemNotFound` is a definite failure here, not idempotent success.** The existing `wire.DeleteOutcome` treats it as success, which is right for "move to Deleted Items" retries that never happen. For permanent delete an unknown id usually means another client moved the item, and claiming it was deleted would be false. It maps to `ErrMessageChanged`, the cache row stays, and the next sync reconciles it.
- **EWS `EmptyFolder` version.** Microsoft's [Deleting items by using EWS in Exchange](https://learn.microsoft.com/en-us/exchange/client-developer/exchange-web-services/deleting-items-by-using-ews-in-exchange) table lists the `EmptyFolder` operation (`Folder.Empty` in the Managed API) under **Exchange 2010**, next to `DeleteItem` under Exchange 2007. The [EmptyFolder operation](https://learn.microsoft.com/en-us/exchange/client-developer/web-service-reference/emptyfolder-operation) page states no minimum itself; its example asks for `Exchange2010_SP1`, which is a sample header and not a floor. The issue's "SP1" is therefore not a requirement, and the gate is `Exchange2010` as [ews-design.md](ews-design.md) §4 states. `wire.EmptyFolder.MinVersion` refuses a request below it before any bytes exist, and `CapabilitiesForVersion` withholds `MailActionEmptyDeletedItems` below it, so the action is hidden on Exchange 2007 SP1 rather than emulated with `FindItem` + `DeleteItem`: an emulation is a multi-request write with no server-side atomicity.

### Where it is offered

**In Deleted Items only.** Rejected: a Shift+Delete style secondary action anywhere. The message is already in the user's trash, so the user has expressed "I do not want this" and the extra step is the confirmation, not a new gesture. A Shift+Delete from Inbox would put an irreversible action one modifier key away from Delete, and it needs a second path through reservation, folder-kind and well-known-folder logic. The `MailWorkflow` enforces the scope as well as the UI: a folder whose cached kind is not Deleted Items returns `ErrPermanentDeleteScope`. An unresolved folder kind is not Deleted Items. The reader shows "Delete permanently" (command id `message-permanent-delete`) only for a selected message in Deleted Items on an account that supports `MailActionPermanentDelete`. It is a secondary command, so a short command bar moves it into the overflow menu first.

### Capabilities

`domainaccount.MailActionPermanentDelete` is a new action, separate from `MailActionDelete` ("move to Deleted Items"). `FullMailCapabilities` includes it; the Graph provider declares it (v1.0 endpoint); the EWS provider declares it (`DeleteItem` is baseline). The router and the workflow both check it before reserving anything or writing a marker. A provider that lacks it makes the command disappear, and a direct call returns `ErrUnsupportedOperation`.

### Confirmation

A `ui.AlertDialogWith` with the buttons `Cancel` and `Delete permanently` (`Destructive: true`). MyGo gives the focus, which Enter clicks, to the last button that is not destructive, so the default is `Cancel`. The title names the action, never the message subject (a subject is private content that may reach logs and screenshots, and it is on screen already). The text says: "This message is deleted permanently. This cannot be undone." Escape and closing the dialog cancel. The Empty dialog is covered under [Empty Deleted Items](#empty-deleted-items-slice-b).

### Write safety

The same order as every other mail write ([contract 4](#security--reliability-contracts)):

1. Check the capability and the Deleted Items scope. Nothing is reserved or written if either fails.
2. Reserve the folder, require account sync readiness, refuse a folder that already has a write marker (`ErrFolderSyncRequired`), and refuse a message that is **not cached** (`ErrMessageNotCached`). This is the #502 guard: a message opened from a server search hit has no cache row, so it cannot be permanently deleted. `prepareMessageWrite` already does all of these.
3. Commit the folder's durable write marker (`RequireFolderWriteSync`) **before** dispatch. The marker is the recovery marker: it survives a crash and blocks further writes in the folder until a complete delta round commits.
4. Dispatch exactly one provider request. No retry on any path: Graph's POST client and the EWS transport already refuse to replay a write, and the workflow never calls the provider twice.
5. Interpret the result:
   - **Definite failure** (4xx, auth, rate limit before dispatch, `ErrorItemNotFound`): clear the marker, leave the cache untouched, return the error.
   - **Uncertain** (timeout, connection loss after the body was sent, 5xx, unexpected 2xx, cancelled context): keep the marker, leave the cache **untouched**, return `ErrPermanentDeleteOutcomeUnknown`. The message stays visible.
   - **Confirmed** (Graph `204`, EWS `Success`): remove the row **after** confirmation with `RemoveCachedMessage`, which deletes the row (and its body) and the folder marker in one transaction. If that cache write fails, the marker stays and the folder is blocked until a sync removes the row; the workflow reports `CacheErr`.
6. **Reconciliation is the existing delta sync.** The next complete delta round for the folder either reports the message removed (Graph `@removed`, EWS `Delete`), which deletes the row and clears the marker: confirmed. Or it reports nothing, the row stays, and the marker clears: the delete did not happen. The UI keeps a notice while the outcome is unknown and, after the folder syncs, says when the message is still there. No new marker table or migration is needed, so the cache-lifecycle model and `--check-sync` are unaffected.

Nothing about the message (subject, address, body, id) goes to a log, an error string, or the marker. The marker holds the folder only.

### Empty Deleted Items (slice b)

The action is `MailWorkflow.EmptyDeletedItems` (capability `MailActionEmptyDeletedItems`, hidden unless the account can do it). It is a folder operation: it does not require cached messages, because the server holds messages the 90-day cache never downloaded, and the per-message uncached guard of slice (a) does not apply. Scope, capability, reservation, account sync readiness and the existing-marker refusal are the same as for one message. The folder marker is committed before the provider call and the reservation is held until it returns.

- **Where.** A button in the Mail header, beside "Mark all as read", visible only while Deleted Items is the selected folder on an account that supports it. It is disabled while the account has not synced, the folder has a marker, or another write runs. The result and progress appear as a notice above the panes; the window keeps rendering while the request runs.
- **Confirmation.** `AlertDialogWith`, `Cancel` focused, destructive button "Empty permanently". The text says every message in Deleted Items is deleted permanently, including older ones this device has not downloaded, that it cannot be undone, and that subfolders and their messages are not deleted. It adds "This device lists N messages as of the last sync; the server may hold more" only when the cache lists any. The count is the cache's, never the server's: the folder has no server total in the cache, and a live count would be one more request before the user decides.
- **Graph enumeration.** `GET /v1.0/me/mailFolders/{id}/messages?$select=id&$top=100`, following only validated `@odata.nextLink`s, on the server, not the cache. Message content is never requested.
- **Graph budget.** At most `wire.EmptyFolderMaxMessages` = 5000 messages per run (250 sequential `$batch` calls). The 5001st listed message stops the listing and the run returns `EmptyFolderTooLargeError{Limit: 5000}` before any request that deletes. The user sees "more than 5000 messages ... Nothing was deleted." A bounded partial delete was rejected: the confirmation promised the folder, and a silent or half-announced partial is worse than a clear refusal. The limit is a constant of the Graph provider because it is the number of irreversible requests one confirmation may authorize.
- **Graph batches.** `$batch` of at most 20 `POST /me/messages/{id}/permanentDelete` sub-requests. permanentDelete takes no body, but Microsoft's [JSON batching](https://learn.microsoft.com/en-us/graph/json-batching) page shows its own body-less POST action sub-request as `"body": {}` with `"headers": {"Content-Type": "application/json"}`, and requires that header whenever a body is supplied, so each sub-request is exactly `{"id","method":"POST","url","headers":{"Content-Type":"application/json"},"body":{}}` (pinned by a golden test; the mark-all-read PATCH sub-requests carry both too). Every batch is built, and the whole listing validated (id present, no duplicate id), before the first dispatch, as `buildFolderReadBatches` does for mark-all-read (#655). Both share `dispatchBatch`.
- **Graph outcomes, per sub-request.** `204` deleted. `404` is "already gone", counted as deleted, **only** when the sub-response's error body has code `ErrorItemNotFound` (the Outlook/Exchange code for a missing item, [ResponseCode](https://learn.microsoft.com/en-us/exchange/client-developer/web-service-reference/responsecode)); Graph's [error page](https://learn.microsoft.com/en-us/graph/errors) defines 404 only as "the requested resource doesn't exist" and names no mail-item code, so the live batch check confirms the string. Any other 404 (an unrouted URL, no body, a malformed body) deleted nothing: it is a definite failure, the row stays, and it is not counted as deleted. Any other 4xx except `408`, including `429`, is a definite failure: Microsoft says a request in a batch that exceeds throttling limits "fails with a status of 429", i.e. it was not executed, as mark-all-read also treats it. `408`, `5xx`, an unexpected `2xx`, a missing, extra, duplicate or foreign sub-response id, a malformed envelope, a non-200 envelope (including `401`/`403`/`429` on the batch itself) or a lost connection are uncertain. A rejected token also invalidates the cached token. A batch that did not confirm every sub-request ends the run, so later batches count as not attempted. No batch or sub-request is ever resent.
- **Report and cache.** The provider returns counts (deleted, failed, uncertain, not attempted), or `NothingToEmptyReport` for a folder that lists nothing, or `FolderEmptiedReport` for EWS. When every message is settled as deleted (or the folder was empty), the workflow removes all cached rows of the folder and the marker in one transaction (`RemoveCachedFolderMessages`); rows the server no longer has are stale anyway. When nothing was deleted and nothing is uncertain, only the marker is cleared and the cache stays. Any other mix keeps the marker and every cached row, and the next complete delta round decides each message (`@removed` / EWS `Delete` removes it; one it does not remove stays). A cache failure after confirmation keeps the marker and reports `CacheErr`.
- **Uncertain request.** A timeout, cancellation, lost connection or `5xx` keeps the marker and the rows and returns `ErrEmptyFolderOutcomeUnknown`; a second empty is refused with `ErrFolderSyncRequired`. The UI keeps a notice until a complete sync, and the command stays disabled.
- **Subfolders: out of scope.** Graph has no recursive empty and a recursive walk multiplies the irreversible calls; EWS `EmptyFolder` is sent with `DeleteSubFolders="false"` for the same meaning. The confirmation says "Subfolders and their messages are not deleted."
- **EWS.** One `EmptyFolder DeleteType="HardDelete" DeleteSubFolders="false"` on Exchange 2010 and later. The response must hold exactly one folder message; anything else, or a lost connection after the request was sent, is uncertain. `ErrorFolderNotFound` and `ErrorAccessDenied` are definite. EWS reports no per-message counts, so the notice says only that Deleted Items was emptied.
- **Not verified live.** No Microsoft 365 tenant or recorded Exchange server was used, and Empty is not run against a real mailbox without the owner's consent.

## New-Mail Desktop Notifications

**Decision (issue #508).** A sync that adds unread mail to the Inbox shows one desktop notification. There is no push subscription, so notifications follow the syncs the app already runs (opening Mail and the Sync button). Both providers use the same path: the delta sync already reports every added message.

**Detection** (`MailWorkflow.SynchronizeAccount`, `SyncReport.NewInboxMessages`).

- The Inbox is found from the cached folders *after* `resolveFolderKinds`, because EWS lists folders without kinds.
- Only an incremental round is eligible: the Inbox has a completed delta link and is not rebuilding. The first sync (the 90-day backfill) and a replacement scan report nothing, and so does a round where the provider resets the cursor part-way (`syncFolder` reports `rebuilt`).
- The report holds messages that were not in the cached Inbox before the round, are unread now, and no earlier sync of this `MailWorkflow` reported. A message that is read on arrival, only updated, or in another folder is not new mail.
- Failure is partial: if a folder after the Inbox fails, `SynchronizeAccount` returns the report with the Inbox mail already committed *and* the error, because the next sync no longer sees those messages as new. The Mail view notifies in both cases.
- Listing the cache for this is best effort. If it fails, the sync still runs and no notification is shown.

**Once only.** `notifiedMessages` remembers reported message IDs for the life of the account session, so a message moved out of the Inbox and back does not repeat. It holds at most 4096 IDs and starts over when full, so memory stays bounded; a message that returns after that many others may notify again. It is memory only: a restart forgets it, and the first sync after a restart is incremental, so it reports only mail that arrived since the last sync.

**Privacy.** `NotificationDetail` has `Private` as its zero value, `SenderAndSubject`, and `Off`; the Settings *Notifications* section persists it as `new_mail_notifications` (`private`, `sender_and_subject`, `off`) in `preferences.json`. A file without the field loads as private. The setting is read at each notification, so a change applies at once.

| Mode | One new message | Several |
| --- | --- | --- |
| Private (default) | `New mail` / `You have a new message in Inbox.` | `New mail` / `You have N new messages in Inbox.` |
| Sender and subject | Sender display name (else address, else `New mail`) / subject (else `(No subject)`) | Same as Private |
| Off | none | none |

No mode shows a body or preview. Sender and subject are untrusted provider text: control characters, Unicode bidirectional overrides and isolates, and `<` `>` (a daemon may read the body as markup) are dropped, whitespace collapses, and titles and bodies are capped at 100 and 160 runes with an ellipsis. The notification ID is `new-mail-` plus 16 hex characters of a SHA-256 over the account and the sorted message IDs, so it carries no mailbox data, and showing the same set again replaces the notification. `SyncReport`, `NewInboxMessage` and `NewMailNotification` print redacted for every verb.

**Delivery** (`desktop_notifier.go`). The notifier runs off the UI thread with a 5 second timeout, and its failure is dropped: a notification the desktop cannot show is not a mail error. MyGo panics when a notification call runs before `App.Run`, so the notifier does nothing until `App.WhenReady` marks it ready and does nothing again after `App.OnWillQuit` closes it. Settings shows *Desktop notifications are unavailable in this session.* when the desktop reports no notification service, and still saves the choice. Clicking a notification shows the window and opens Mail. Offline previews pass no notifier, so they and the tests never reach the session bus.

**Clearing.** Notifications are removed when the account signs out, when a restore starts, and when the app quits, so a signed-out account's mail does not stay on screen.

**Not verified live.** Delivery on a real desktop session and against a Microsoft 365 or Exchange mailbox is not claimed. The tests use synthetic fixtures and fakes for the notification service.

## Security & Reliability Contracts

1. **Dependency direction:** Enforced by `internal/` package layout and verified automatically in `scripts/check-linux-local.sh`.
2. **Encryption & Secret Service:**
   - 256-bit random database keys generated via `crypto/rand` and stored via `SecretStore` (`mygo.Secrets` in production; in-memory fake in tests).
   - Missing key on an existing database file returns a typed error and **never** regenerates a replacement key.
   - Safe removal closes SQLite, unlinks `-wal` and `-shm` sidecars before the main database file, and deletes the secret key only after file deletion succeeds.
3. **HTML body rendering:**
   - Application layer produces `SanitizedEmailHTML` via `bluemonday` allowlist (`b`, `strong`, `i`, `em`, `u`, `p`, `br`, `ul`, `ol`, `li`, `blockquote`, `pre`, `code`, `a[href]` with `https`/`mailto` only, `h1`-`h6`). Remote images, `<script>`, `<style>`, `<iframe>`, `object`, `embed`, data URIs, and event handlers are stripped.
   - Oversized content falls back to bounded escaped plain text.
   - The reader is text-first: `SanitizedEmailHTML` renders as native text blocks, and HTML rendering needs an explicit per-message "Load HTML".
   - The opt-in view uses `SanitizedRichHTML` (`PrepareMessageHTMLForDisplay`, `MailWorkflow.LoadMessageHTML`): a wider `bluemonday` allowlist adds email layout elements, validated legacy attributes, and inline styles whose values cannot load resources. `img` stays disallowed. `Document` wraps the fragment under a Content-Security-Policy that forbids every fetch and script.
   - The desktop shows that document in one untrusted, ephemeral-session MyGo `ui.WebView` whose WebKit content rules block remote loads. WebKitGTK loads only on the first opt-in. The page never navigates; a link the user clicks opens externally after `AllowedExternalMessageURL` and `ui.SafeToOpen` revalidate it. Switching messages, "Show text", or closing the view clears the web view.
   - Sanitized HTML is never persisted in SQLite; both views sanitize on demand from the raw cached body.
4. **Provider write-safety & no-replay:**
   - Check `AccountCapabilities` before acquiring reservations or writing recovery markers.
   - Never auto-retry uncertain POST/PATCH/DELETE/Move/Create/Rename/Copy/MarkAsJunk calls.
   - Graph follows opaque `@odata.nextLink`/`@odata.deltaLink` only after verifying HTTPS and configured Graph authority; redirects are disabled on bearer-authenticated requests.
   - EWS follows [docs/ews-design.md](ews-design.md): HTTPS endpoint validation, challenge-first origin-confirmed Autodiscover, per-operation server version negotiation (`Exchange2007_SP1` baseline upgraded from `ServerVersionInfo`), full EPA NTLMv2 / pluggable auth, safe `401` re-auth before dispatch, and batched/no-replay write semantics.
