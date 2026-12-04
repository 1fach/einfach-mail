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
    │   ├── store/                # Encrypted SQLite opener (Adiantum VFS + WAL), XDG paths, lifecycle locks, migrations 1..17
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
