# Einfach Mail — Pure Go + MyGo Port Architecture

## Overview

This document defines the package architecture, dependency boundaries, pure-Go library stack, and 4-wave porting plan for **Einfach Mail** on Linux desktop using **Go (`CGO_ENABLED=0`)** and **`github.com/egoist/mygo` (v0.11.1)** `package ui`.

The authoritative Rust/GPUI specification and implementation remain read-only at `/home/frenico/Documents/development/hey-mail`.

---

## Package Structure

```text
.
├── AGENTS.md
├── CLAUDE.md
├── go.mod
├── go.sum
├── main.go                       # Single-instance lock, composition root, mygo.NewWindow
├── main_test.go                  # Top-level app smoke & composition tests
├── mygo.json
├── resources/
│   └── icon.png
├── docs/
│   ├── port-architecture.md      # This file
│   └── port-progress.md          # Wave-by-wave status & checklists
└── internal/
    ├── domain/                   # Wave 1 — pure Go stdlib only
    │   ├── shared/               # AccountID, FolderID, MessageID, EventID, OperationID, TimeRange
    │   ├── account/              # ProviderKind, MailAction, CalendarAction, AccountCapabilities, AccountProfile, EwsEndpoint
    │   ├── mail/                 # MailboxAddress, Folder, FolderKind, FolderDisplayName, MessageSummary, Preview, Draft/Reply/Forward, JunkStatus, UnreadCount
    │   └── calendar/             # Event, Occurrence, Subject, CreationDraft, EditPatch, TimeZone metadata
    ├── application/              # Wave 2 — depends on domain + bluemonday
    │   ├── shared/               # Reservations (account/folder/view locks), recovery markers, sync budget, errors
    │   ├── account/              # AccountCache port, AccountProvider port, AccountSession, AccountWorkflow, EWS settings
    │   ├── mail/                 # MailCache port, MailProvider port, SanitizedEmailHTML (bluemonday), folder management, workflows (sync/read/actions/send)
    │   └── calendar/             # CalendarCache port, CalendarProvider port, CalendarWorkflow (sync/create/update/delete/recovery)
    ├── persistence/              # Waves 1 & 3 — pure Go ncruces/go-sqlite3 + Adiantum + mygo.Secrets
    │   ├── crypto/               # SecretStore interface, MyGoSecretStore, 256-bit key lifecycle, zeroing helpers
    │   ├── store/                # Encrypted SQLite opener (Adiantum VFS + WAL), XDG paths, account lifecycle locks, migrations 1..15, safe removal
    │   ├── account/              # AccountCache implementation (markers, capabilities, recovery queries)
    │   ├── mail/                 # MailCache implementation (folders, 90-day cutoff, sparse delta, bodies, previews, unread counts, checkpoints)
    │   └── calendar/             # CalendarCache implementation (views, occurrences, delta/snapshot replacement, recovery markers)
    ├── providers/                # Waves 2 & 3 — pure Go HTTP/XML/OAuth/NTLM
    │   ├── runtime/              # Isolated cancellable worker queue / request execution & timeout/shutdown lifecycle
    │   ├── msgraph/              # Graph v1.0 wire, Entra OAuth PKCE loopback, SecretStore credential binding, transport, Account/Mail/Calendar provider
    │   ├── ews/                  # Clean-room Exchange EWS core & provider (see docs/ews-design.md): SOAP XML (Mail, Calendar, Contacts/GAL), Autodiscover, HTTP/1.1 EPA NTLMv2/Bearer/Basic transport
    │   └── router/               # Selects active Graph or EWS provider and enforces declared AccountCapabilities
    └── ui/                       # Waves 1, 3, & 4 — pure MyGo package ui
        ├── theme/                # Fluent light & dark palette, spacing, typography, translucent nav support
        ├── components/           # Reusable domain-agnostic MyGo widgets & keyboard/accessibility helpers
        ├── workspace/            # Persistent shell, navigation rail/pane, single AccountSession lifecycle, preview harness
        ├── settings/             # Theme, reduced-motion/translucent nav preferences, persisted appearance
        ├── account/              # Account setup (Microsoft 365 + EWS Autodiscover/manual), permission review, sign-out
        ├── mail/                 # Three-pane / compact Mail view, folder create/rename/move, message actions, sanitized reader, composer
        └── calendar/             # Week agenda (wide/compact), event details, guarded create/edit/delete & recovery UI
```

---

## Rust Crate to Go Package Mapping

| Rust Crate / Path (`hey-mail`) | Go Package (`go-mygo-port`) | Wave |
|---|---|---|
| `crates/domain` | `internal/domain/{shared,account,mail,calendar}` | Wave 1 |
| `crates/persistence/src/{platform,shared}` | `internal/persistence/{crypto,store}` | Wave 1 |
| `apps/desktop/src/components` | `internal/ui/{theme,components}` | Wave 1 |
| `crates/application` | `internal/application/{shared,account,mail,calendar}` | Wave 2 |
| `crates/providers/microsoft-graph/src/{config,auth,transport,wire}` | `internal/providers/msgraph` (wire, auth, transport) | Wave 2 |
| `crates/providers/exchange-ews/src/{auth,transport,wire}` | `internal/providers/ews` (clean-room redesign per `docs/ews-design.md`, superseding Rust EWS bugs) | Wave 2 |
| `crates/persistence/src/{account,mail,calendar}` | `internal/persistence/{account,mail,calendar}` | Wave 3 |
| `crates/providers/runtime` | `internal/providers/runtime` | Wave 3 |
| `crates/providers/microsoft-graph/src/provider` | `internal/providers/msgraph` (provider adapters) | Wave 3 |
| `crates/providers/exchange-ews/src/provider` | `internal/providers/ews` (provider adapters) | Wave 3 |
| `crates/providers/account-router` | `internal/providers/router` | Wave 3 |
| `apps/desktop/src/app/{workspace,bootstrap,preview}` & `features/{settings,account}` | `internal/ui/{workspace,settings,account}` | Wave 3 |
| `apps/desktop/src/features/{mail,calendar}` & `apps/desktop/src/main.go` | `internal/ui/{mail,calendar}` + root `main.go` | Wave 4 |

---

## Pure-Go Dependency Choices (`CGO_ENABLED=0`)

Every dependency must compile cleanly with `CGO_ENABLED=0` on Linux (`linux/amd64`, `linux/arm64`) and stay actively maintained:

| Capability | Rust Reference | Approved Go Package | Rationale |
|---|---|---|---|
| Desktop Windowing, GPU UI, Secrets, Single-Instance, Headless Tests | `gpui-kit`, `keyring`, `std::fs::File::try_lock` | `github.com/egoist/mygo` + `ui` + `mygo.Secrets` + `mygo.App.RequestSingleInstanceLock()` | Pure Go via `purego`, fast incremental builds, built-in `ui.NewTester` + `tt.Access` |
| Encrypted Local Cache (SQLite + WAL) | `async-sqlite` + SQLCipher 4.20 | `github.com/ncruces/go-sqlite3` (`embed`, `driver`, `vfs/adiantum`) | Pure Go (Wasm2Go), zero CGO, supports Adiantum 4 KiB block + WAL encryption at rest |
| HTML Sanitization | `ammonia` + `html2text` | `github.com/microcosm-cc/bluemonday` + `golang.org/x/net/html` | Allowlist sanitizer using `x/net/html`, strips scripts/styles/remote loads |
| NTLMv2 + TLS Channel Binding + Auth (EWS) | `sspi` + `x509-parser` + `reqwest` | Custom audited pure-Go NTLMv2+EPA builder (`internal/providers/ews/auth`, using `golang.org/x/crypto/md4` + Go stdlib crypto) | Wave 2 audit found `bodgit/ntlmssp` omits `MsvAvTargetName` (`0x0009`) and `go-channelbinding` hashes Ed25519/PSS certificates incorrectly; replaced with byte-for-byte tested pure-Go EPA (`MsvAvTargetName`, RFC 5929 `MsvAvChannelBindings`, `MsvAvFlags`, MIC) + pluggable `Bearer` / TLS `Basic` |
| Microsoft Graph HTTP & OAuth PKCE | `huskarl` + `reqwest` | Go stdlib `net/http`, `crypto/sha256`, `net`, `encoding/json` | Direct PKCE loopback listener + custom `CheckRedirect` disabling authed redirects |
| EWS SOAP XML & Autodiscover | `ews` + `quick-xml` + `hickory-resolver` | Go stdlib `encoding/xml`, `net.LookupSRV`, `net/http` | Explicit XML namespaces/attributes, zero CGO DNS SRV lookup |
| Timezones & Calendar Math | `jiff` + `chrono` + `windows-timezones` | Go stdlib `time` + `time/tzdata` | IANA TZ database embedded cleanly when needed, explicit UTC vs all-day date handling |

---

## Security & Reliability Contracts

1. **Dependency direction:** Enforced by Go package layout (`internal/`) and package boundaries in `AGENTS.md`.
2. **Encryption & Secret Service:**
   - 256-bit random database keys generated via `crypto/rand` and stored via `SecretStore` (`mygo.Secrets` in production; in-memory fake in headless tests).
   - Missing key on an existing database file returns a typed error and **never** regenerates a replacement key.
   - Removal closes SQLite, removes `-wal` and `-shm` sidecars before the main database file, and deletes the secret key only after file deletion succeeds (ADR 0029).
3. **HTML body rendering:**
   - Application layer produces `SanitizedEmailHTML` via `bluemonday` allowlist (`b`, `strong`, `i`, `em`, `u`, `p`, `br`, `ul`, `ol`, `li`, `blockquote`, `pre`, `code`, `a[href]` with `https`/`mailto` only, `h1`-`h6`). Remote images, `<script>`, `<style>`, `<iframe>`, `object`, `embed`, data URIs, and event handlers are stripped.
   - Oversized content falls back to bounded escaped plain text.
   - Sanitized HTML is never persisted in SQLite.
4. **Provider write-safety & no-replay:**
   - Check `AccountCapabilities` before acquiring reservations or writing recovery markers.
   - Never auto-retry uncertain POST/PATCH/DELETE/Move/Create/Rename/Copy/MarkAsJunk calls.
   - Graph follows opaque `@odata.nextLink`/`@odata.deltaLink` only after verifying HTTPS and configured Graph authority; redirects are disabled on bearer-authenticated requests.
   - EWS follows [docs/ews-design.md](ews-design.md) cleanly (superseding Rust `exchange-ews` bugs): HTTPS endpoint validation, origin-confirmed Autodiscover, per-operation server version negotiation (`Exchange2007_SP1` baseline upgraded from `ServerVersionInfo`), full EPA NTLM / pluggable auth, safe `401` re-auth before dispatch, and batched/no-replay write semantics.

---

## 4-Wave Porting Plan

- **Wave 1 (Foundations — Parallel):**
  - `w1-domain`: `internal/domain/{shared,account,mail,calendar}` (`claude` Opus, high)
  - `w1-store`: `internal/persistence/{crypto,store}` (`antigravity` Gemini 4 Neon High, high)
  - `w1-ui-kit`: `internal/ui/{theme,components}` (`claude` Sonnet, high)
- **Wave 2 (Application & Protocol Core — Parallel after Wave 1 merges):**
  - `w2-application`: `internal/application/{shared,account,mail,calendar}`
  - `w2-graph-core`: `internal/providers/msgraph` (config, OAuth PKCE, transport, Graph JSON wire types)
  - `w2-ews-core`: `internal/providers/ews` (clean-room redesign per `docs/ews-design.md`: auth, HTTP/1.1 transport, Autodiscover, SOAP XML codecs for Mail, Calendar & Contacts/GAL) (`claude` Opus, high)
- **Wave 3 (Concrete Adapters & App Shell — Parallel after Wave 2 merges):**
  - `w3-persistence-adapters`: `internal/persistence/{account,mail,calendar}`
  - `w3-provider-adapters`: `internal/providers/{runtime,router}` + Graph & EWS provider methods
  - `w3-ui-shell`: `internal/ui/{workspace,settings,account}`
- **Wave 4 (Feature Views, Integration, & E2E — After Wave 3 merges):**
  - `w4-ui-mail`: `internal/ui/mail`
  - `w4-ui-calendar`: `internal/ui/calendar`
  - `w4-integration`: root `main.go`, `main_test.go`, cross-layer headless integration tests & full Linux gate.
