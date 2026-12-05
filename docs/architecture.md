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
