# Port Progress

Target branch: `feat/go-mygo-port`
Reference tree (read-only): `/home/frenico/Documents/development/hey-mail`

## Phase 0: Workspace, Skills & Architecture Setup
- [x] Create Orca worktree `go-mygo-port` on branch `feat/go-mygo-port`
- [x] Seed worktree from `/home/frenico/Documents/development/einfach-mail`
- [x] Remove unused skills (`mygo-native-modules`, no Rust/GPUI skills) and install Go + `clean-code-guard` skills
- [x] Author `AGENTS.md`, `CLAUDE.md`, `docs/port-architecture.md`, `docs/port-progress.md`
- [x] Verify baseline (`CGO_ENABLED=0 go build/vet/test`, `go test -race`, `go tool mygo vet .`) and commit

## Wave 1: Foundations (Parallel)
- [ ] `internal/domain/{shared,account,mail,calendar}` — stdlib-only domain types, invariants, capabilities, unit tests
- [ ] `internal/persistence/{crypto,store}` — `ncruces/go-sqlite3` Adiantum encrypted SQLite store, `SecretStore`, lifecycle locks, migrations 1..15, tests
- [ ] `internal/ui/{theme,components}` — MyGo `package ui` Fluent light/dark theme tokens, reusable widgets, `ui.NewTester` + `tt.Access` tests

## Wave 2: Application Workflows & Provider Wire/Transport (Parallel)
- [ ] `internal/application/{shared,account,mail,calendar}` — ports, reservations, recovery, `bluemonday` HTML sanitization, workflows & tests
- [ ] `internal/providers/msgraph` (core) — config, Entra PKCE auth/credential store, HTTPS transport, Graph JSON wire & tests
- [ ] `internal/providers/ews` (core) — Autodiscover, HTTP/1.1 NTLMv2+CBT transport, SOAP XML wire & version parser & tests

## Wave 3: Persistence Adapters, Provider Adapters & UI Shell (Parallel)
- [ ] `internal/persistence/{account,mail,calendar}` — concrete SQLite repository implementations & workflow recovery tests
- [ ] `internal/providers/{runtime,router}` + Graph/EWS provider implementations — full provider port implementations & mock HTTP tests
- [ ] `internal/ui/{workspace,settings,account}` — persistent shell, navigation pane, settings, account setup & permission review, headless tests

## Wave 4: Mail & Calendar UI + Final Integration
- [ ] `internal/ui/mail` — wide & compact mail panes, folder actions, reader, reply/forward/compose, headless tests
- [ ] `internal/ui/calendar` — week agenda, event details, guarded create/edit/delete & recovery UI, headless tests
- [ ] `main.go` + `main_test.go` — composition root, single-instance lock, end-to-end headless & build verification
