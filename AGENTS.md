# Instructions for contributors and coding agents

This repository contains **Einfach Mail**, a native Linux desktop mail and calendar client built in pure Go (`CGO_ENABLED=0`) using [`github.com/egoist/mygo`](https://github.com/egoist/mygo) (`v1.0.0-beta.15`).

Read `docs/architecture.md` and `docs/ews-design.md` before changing code.

## Upstream protocol references (READ-ONLY)

- `/home/frenico/Documents/development/einfach-mail-refs/evolution-ews` (LGPL-2.1, `src/EWS/` — EWS mail/`camel`, calendar, contacts/addressbook, GAL/OAB, Autodiscover, auth)
- `/home/frenico/Documents/development/einfach-mail-refs/davmail` (GPL-2.0, `src/java/davmail/exchange/ews/` — `EwsExchangeSession` mail, calendar, contacts/GAL, Autodiscover, Exchange server quirks)
- Treat upstream protocol references as read-only source inspection only. Never copy copyleft code or build against them. Microsoft documentation remains authoritative; cross-check EWS protocol behavior across `evolution-ews` and `davmail` when Exchange server quirks arise.

Preserve every domain invariant, capability gate, write-safety/no-replay contract, recovery marker flow, and security boundary while writing clean, idiomatic Go.

## Hard rules

1. **`CGO_ENABLED=0` for all desktop builds and tests.**
   - Never use `import "C"`. Never add CGO-dependent libraries or native bridge modules; keep production desktop builds 100% pure Go.
   - Always verify with `CGO_ENABLED=0 go build ./...`, `CGO_ENABLED=0 go vet ./...`, and `CGO_ENABLED=0 go test ./...`.
   - Note: `go test -race ./...` requires CGO on Linux to link the Go race detector runtime; run `go test -race ./...` *without* `CGO_ENABLED=0` for race detection, while keeping all production code CGO-free.
   - These rules cover the desktop app. A phone build through MyGo would need cgo to link and is not set up.
2. **Architecture and layout are already decided.**
   - Follow `docs/architecture.md` strictly: `internal/domain` → `internal/application` ← `internal/persistence` & `internal/providers`, and `internal/ui` → `internal/application` & `internal/domain`.
   - Keep `main.go` at the repository root as expected by `mygo` CLI (`mygo.json`, `go tool mygo vet .`). Do not move `main.go` under `cmd/` and do not ask the user to re-pick layout or DI frameworks — use manual constructor dependency injection.
3. **MyGo native UI (`package ui`) rules.**
   - Locate MyGo's pinned source and docs with `go list -m -f '{{.Dir}}' github.com/egoist/mygo`, then read `ui/doc.go` and the relevant `docs/ui/*.md` guides before implementing UI code.
   - Follow `.agents/skills/mygo-skills/SKILL.md`; for UI work read `go tool mygo skills get maintenance`.
     - A view runs once. Keep its state in plain fields, change them only in the view's one commit function, which bumps a `components.Revision`, and read them in bindings that `Follow` it (or through `components.Derive`). Text inputs and open flags are signals. Pattern: `internal/ui/account/commit.go`.
     - Background results reach a view through its post path (`postUI` or the `PostUI` option, then `c.Post`). `Invalidate` only repaints.
     - No untracked reads: never read a signal or followed state in a view body outside a binding.
     - Use `ui.Dynamic` only around small subtrees: it remounts them and loses focus, scroll and text.
     - A parallel test using a Tester calls `ui.TakeTurn(t)` right after `t.Parallel()`.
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
- **Single active account & single process:** Enforce one active account at a time. Acquire `mygo.App.RequestSingleInstanceLock()` at desktop startup.
- **EWS transport safety:** Follow `docs/ews-design.md`. Autodiscover probes concurrently (challenge-first HTTPS POX + unauthenticated plain-HTTP Step 3 redirect/SRV), pauses for user confirmation before third-party/redirect origins, and sends credentials only when provided and challenged with HTTP 401. Authenticated EWS uses connection-pinned HTTP/1.1 with full EPA NTLMv2 (`MsvAvTargetName`, RFC 5929 `MsvAvChannelBindings`, `MsvAvFlags`, MIC) / pluggable `Bearer` / TLS `Basic`, cookie jar, no automatic redirects, per-operation server version gating (`RequestServerVersion` starting at `Exchange2007_SP1` upgraded from `ServerVersionInfo`), and safe 1x re-auth on `401` before dispatch.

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
- `mygo-skills` — loads MyGo's own guides from the pinned CLI (`go tool mygo skills`): maintenance, automation, native modules.
- `golang-code-style` — idiomatic Go formatting, naming, small cohesive packages/functions.
- `golang-project-layout` — package boundaries (respecting `docs/architecture.md` decisions).
- `golang-error-handling` — explicit error wrapping (`%w`), sentinel/typed domain errors, no swallowed errors.
- `golang-concurrency` — safe goroutine lifecycles, context cancellation, mutex/channel discipline.
- `golang-security` — input validation, TLS/crypto hygiene, secret handling.
- `golang-testing` — table-driven tests, fakes, subtests, race-safe assertions.
- `clean-code-guard` — review every non-trivial change before finishing/reporting.
- `verify-einfach-mail` — build, launch in isolation, drive an offline preview through MyGo's automation socket, read its AT-SPI tree, capture proof, and run headless `ui.NewTester` + `mygo vet` checks (keep synced via `/maintain-verification-skill`).
- `formal-verify-cache-lifecycle` — TLA+/TLC model check (`formal/CacheLifecycle.*`, `scripts/check-cache-lifecycle.sh`) and `--check-sync` guard for encrypted cache lifecycle, locking, and safe cache removal in `internal/persistence/store` and `internal/persistence/crypto` (read results with `/statechart`; keep synced via `/maintain-formal-verification-skill`).
- `formal-verify-write-safety` — pinned `everystate` TLA+ models (`formal/*.tla`, `scripts/check-everystate.sh`) and `--check-sync` guard for mail/calendar write safety (reservations, sync readiness, durable recovery markers, no automatic retry, crash/restart) and the account lifecycle (single active account, sign-in cancellation, challenge-first Autodiscover origin approval); also re-runs the cache-lifecycle model (read results with `/statechart`; keep synced via `/maintain-formal-verification-skill`).

## Verification commands

Run the local gate from the worktree root while you work and before you commit or report completion:

```sh
scripts/check-linux-local.sh
```

It compares the working tree with the merge base of `HEAD` and `origin/main`. Shell syntax, build, vet, `mygo vet`, import boundaries, both sync checks and the pure-Go tests always run in full. Race tests run only for the packages with a changed file and the packages that depend on them. The everystate models run only when `formal/` or `scripts/check-everystate.sh` changed. Each stage prints how long it took, and the last line says whether the run was full or affected-only.

The gate runs everything when `go.mod`, `go.sum` or the gate script changed, when `origin/main` is missing, or when a changed path maps to no package. `scripts/check-linux-local.sh --plan` prints the scope and exits.

Run `scripts/check-linux-local.sh --all` once before a release. A gate that ends with `PASSED (full run ...)` already ran everything. These are the commands behind the stages:

```sh
CGO_ENABLED=0 go build ./...
CGO_ENABLED=0 go vet ./...
CGO_ENABLED=0 go test -count=1 ./...
go test -race -count=1 ./...
go tool mygo vet .
```
