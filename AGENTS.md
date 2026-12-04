# Instructions for contributors and coding agents

This workspace is the pure-Go + MyGo desktop port of **Einfach Mail** (`github.com/egoist/mygo` v0.11.1), ported from the Rust/GPUI reference implementation at `/home/frenico/Documents/development/hey-mail`.

Read `docs/port-architecture.md` and `docs/port-progress.md` before changing code.

## Reference implementation (READ-ONLY)

- `/home/frenico/Documents/development/hey-mail` contains the authoritative Rust/GPUI reference (`crates/`, `apps/desktop/`, `docs/architecture/system.md`, `docs/product/brief.md`, `docs/decisions/`).
- Treat `/home/frenico/Documents/development/hey-mail` as strictly read-only. Never edit files there.
- Preserve every domain invariant, capability gate, write-safety/no-replay contract, recovery marker flow, and security boundary while writing clean, idiomatic Go.

## Upstream protocol references (READ-ONLY)

- `/home/frenico/Documents/development/einfach-mail-refs/evolution-ews` (LGPL-2.1, `src/EWS/` — EWS mail/`camel`, calendar, contacts/addressbook, GAL/OAB, Autodiscover, auth)
- `/home/frenico/Documents/development/einfach-mail-refs/davmail` (GPL-2.0, `src/java/davmail/exchange/ews/` — `EwsExchangeSession` mail, calendar, contacts/GAL, Autodiscover, Exchange server quirks)
- `/home/frenico/Documents/development/hey-mail/repos/thunderbird` (`rust/ews_xpcom`, `rust/graph_xpcom`, `rust/ms_graph_tb`)
- `/home/frenico/Documents/development/hey-mail/repos/wino-mail` (GPL-3.0 — Graph/UI reference)
- `/home/frenico/Documents/development/hey-mail/repos/msgraph-sdk-go` and `/home/frenico/Documents/development/hey-mail/repos/io-msgraph`
- Treat all upstream references as read-only source inspection only. Never copy copyleft code or build against them. Microsoft documentation remains authoritative; cross-check EWS protocol behavior across `evolution-ews`, `davmail`, and `thunderbird` before writing EWS code.

## Hard rules

1. **`CGO_ENABLED=0` for all desktop builds and tests.**
   - Never use `import "C"`. Never add CGO-dependent libraries or native Swift/Kotlin/Rust/Zig modules in this desktop-first port.
   - Always verify with `CGO_ENABLED=0 go build ./...`, `CGO_ENABLED=0 go vet ./...`, and `CGO_ENABLED=0 go test ./...`.
   - Note: `go test -race ./...` requires CGO on Linux to link the Go race detector runtime; run `go test -race ./...` *without* `CGO_ENABLED=0` for race detection, while keeping all production code CGO-free.
2. **Architecture and layout are already decided.**
   - Follow `docs/port-architecture.md` strictly: `internal/domain` → `internal/application` ← `internal/persistence` & `internal/providers`, and `internal/ui` → `internal/application` & `internal/domain`.
   - Keep `main.go` at the repository root as expected by `mygo` CLI (`mygo.json`, `go tool mygo vet .`). Do not move `main.go` under `cmd/` and do not ask the user to re-pick layout or DI frameworks — use manual constructor dependency injection.
3. **MyGo native UI (`package ui`) rules.**
   - Locate MyGo's pinned source and docs with `go list -m -f '{{.Dir}}' github.com/egoist/mygo`, then read `ui/doc.go` and the relevant `docs/ui/*.md` guides before implementing UI code.
   - Follow `.agents/skills/mygo-maintenance/SKILL.md`:
     - Never store `ui.Element` or custom parts across build passes; store app model state and `ui.Handle`.
     - Keep `*ui.Context` out of app state and background workers; use `c.Services()` and `Window.Update` from goroutines.
     - Assign stable, unique `c.Key(key)` before building controls and configure fluent lists before `.Rows` with `.ItemKey`.
     - Run `go tool mygo vet .` whenever changing `main.go` or `internal/ui/...`.
4. **Strict package dependency direction.**
   - `internal/domain/{shared,account,mail,calendar}`: **Go stdlib only**. Zero third-party imports, zero `mygo`, zero `database/sql`, zero `net/http`.
   - `internal/application/{shared,account,mail,calendar}`: depends only on `internal/domain/...` and `github.com/microcosm-cc/bluemonday` (plus `golang.org/x/net/html` if needed for plain-text fallback). Owns provider and cache interfaces (ports) and workflows. Never imports concrete `persistence`, `providers`, or `ui`.
   - `internal/persistence/{crypto,store,account,mail,calendar}`: implements `application` cache ports using `github.com/ncruces/go-sqlite3` (`embed`, `driver`, `vfs/adiantum`) and `mygo.Secrets` (behind a `SecretStore` interface for testability). Never imports `providers` or `ui`.
   - `internal/providers/{runtime,router,msgraph,ews}`: implements `application` provider ports. Never imports `persistence` or `ui`.
   - `internal/ui/{theme,components,workspace,account,mail,calendar,settings}`: pure MyGo `ui` views. `internal/ui/theme` and `internal/ui/components` are pure reusable UI helpers and must not import `internal/domain` or `internal/application`. Feature views (`workspace`, `account`, `mail`, `calendar`, `settings`) call `application` sessions/workflows and never touch `persistence` or `providers` directly.

## Security and provider safety rules

- **Untrusted content:** Treat Graph/EWS responses, downloaded attachments, email bodies, calendar descriptions, and persisted cache rows as untrusted input.
- **HTML sanitization:** Sanitize email HTML via `bluemonday` allowlist in `internal/application/mail` on render prep (`SanitizedEmailHTML`); never persist sanitized output. Strip scripts, remote images/loads, styles, frames, and active content. Revalidate links on activation.
- **No secrets or PII in code/logs/tests:** Never put OAuth tokens, passwords, cache keys, message bodies, addresses, or calendar details in logs, UI error messages, SQLite plaintext, or test fixtures. Use synthetic test data only.
- **Encryption at rest:** Encrypt local SQLite caches (including WAL/SHM pages) using `ncruces/go-sqlite3` Adiantum VFS with a 256-bit random key stored in the OS credential store (`mygo.Secrets`). Never auto-replace a missing key for an existing DB file.
- **Write safety & no automatic retry:** Never retry uncertain provider writes (send, reply, event create/update/delete, read-state, flag, move, junk, folder create/rename/move). Persist durable recovery markers before dispatch and keep them until server reconciliation confirms outcome.
- **Single active account & single process:** Enforce one active account at a time (ADR 0060). Acquire `mygo.App.RequestSingleInstanceLock()` in desktop startup (ADR 0028).
- **EWS transport safety:** Follow `docs/ews-design.md` (clean-room design superseding Rust `exchange-ews` bugs). Autodiscover probes concurrently (authenticated HTTPS + unauthenticated plain-HTTP Step 3 redirect/SRV) and pauses for user confirmation before third-party/redirect origins. Authenticated EWS uses connection-pinned HTTP/1.1 with full EPA NTLMv2 (`MsvAvTargetName`, RFC 5929 `MsvAvChannelBindings`, `MsvAvFlags`, MIC) / pluggable `Bearer` / TLS `Basic`, cookie jar, no automatic redirects, per-operation server version gating (`RequestServerVersion` starting at `Exchange2007_SP1` upgraded from `ServerVersionInfo`), and safe 1x re-auth on `401` before dispatch.

## pstack workflow

- **Orca harness and model config:** Read `/home/frenico/.pstack-orca-sync/docs/harness/orca.md` once per session and `/home/frenico/.pstack-orca-sync/pstack-models.md` before choosing worker models. Re-run `/setup-pstack` to change role models or reasoning budget.
- **Orca delegation rule:** Route work that writes code, reviews, judges, or produces artifacts to Orca workers (`orchestration`) using the model mapped in `pstack-models.md`. Keep read-only codebase searches in the current session or its own read-only subagents.
- **Workflow skills:** Use `/poteto-mode` for rigorous non-trivial tasks, and reach for specific pstack skills as needed:
  - `/architect` for new boundaries, ownership, and data flow.
  - `/how` and `/why` to inspect existing behavior and rationale.
  - `/blast-radius` for changes crossing callers, persistence, providers, or lifecycle boundaries.
  - `/interrogate` and `/arena` for cross-vendor adversarial review and parallel bakeoffs.
  - `/swarm` for parallel independent slices.
  - `/deslop` before commit and `/unslop` for prose; apply relevant `principle-*` skills when their design problem appears.

## Installed project skills

Apply these skills in `.agents/skills/` (also linked in `.claude/skills/`) as appropriate:
- `mygo-maintenance` — MyGo `package ui` lifetime, handles, threading, and `ui.NewTester` testing.
- `golang-code-style` — idiomatic Go formatting, naming, small cohesive packages/functions.
- `golang-project-layout` — package boundaries (respecting `docs/port-architecture.md` decisions).
- `golang-error-handling` — explicit error wrapping (`%w`), sentinel/typed domain errors, no swallowed errors.
- `golang-concurrency` — safe goroutine lifecycles, context cancellation, mutex/channel discipline.
- `golang-security` — input validation, TLS/crypto hygiene, secret handling.
- `golang-testing` — table-driven tests, fakes, subtests, race-safe assertions.
- `clean-code-guard` — review every non-trivial change before finishing/reporting.
- `verify-einfach-mail` — build, launch in isolation, drive the native Linux MyGo desktop app via AT-SPI, capture proof, and run headless `ui.NewTester` + `mygo vet` checks (keep synced via `/maintain-verification-skill`).
- `formal-verify-cache-lifecycle` — TLA+/TLC model check and `--check-sync` guard for encrypted cache lifecycle, locking, and ADR 0029 removal in `internal/persistence/store` and `internal/persistence/crypto` (read results with `/statechart`; keep synced via `/maintain-formal-verification-skill`).

## Verification commands

Run from the worktree root before committing or reporting completion:

```sh
CGO_ENABLED=0 go build ./...
CGO_ENABLED=0 go vet ./...
CGO_ENABLED=0 go test ./...
go test -race ./...
go tool mygo vet .
```
