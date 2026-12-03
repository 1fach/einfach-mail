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
- [x] `internal/domain/{shared,account,mail,calendar}` (`94a352a890e`) — stdlib-only domain types, invariants, capabilities, 104 unit test functions
- [x] `internal/persistence/{crypto,store}` (`0136c1e59ae`) — `ncruces/go-sqlite3` Adiantum encrypted SQLite store, `SecretStore`, lifecycle locks + flock, migrations 1..17, tests
- [x] `internal/ui/{theme,components}` (`515c8103b68`) — MyGo `package ui` Fluent light/dark theme tokens, reusable widgets, 94 headless `ui.NewTester` + `tt.Access` tests

## Wave 2: Application Workflows & Provider Wire/Transport (In Progress)
- [x] Author clean-room [docs/ews-design.md](ews-design.md) from comparative EWS audit (`evolution-ews`, `davmail`, `thunderbird`)
- [ ] `internal/application/{shared,account,mail,calendar}` — ports, reservations, recovery, `bluemonday` HTML sanitization, workflows & tests
- [ ] `internal/providers/msgraph` (core) — config, Entra PKCE auth/credential store, HTTPS transport, Graph JSON wire & tests
- [ ] `internal/providers/ews` (core) — clean-room EWS per [docs/ews-design.md](ews-design.md): full EPA NTLMv2 + pluggable auth, HTTP/1.1 connection-pinned transport, dual-namespace Autodiscover, SOAP XML codecs (Mail, Calendar, Contacts/GAL primitives) & tests

## Wave 3: Persistence Adapters, Provider Adapters & UI Shell (Parallel)
- [ ] `internal/persistence/{account,mail,calendar}` — concrete SQLite repository implementations & workflow recovery tests
- [ ] `internal/providers/{runtime,router}` + Graph/EWS provider implementations — full provider port implementations & mock HTTP tests
- [ ] `internal/ui/{workspace,settings,account}` — persistent shell, navigation pane, settings, account setup & permission review, headless tests

## Wave 4: Mail & Calendar UI + Final Integration
- [ ] `internal/ui/mail` — wide & compact mail panes, folder actions, reader, reply/forward/compose, headless tests
- [ ] `internal/ui/calendar` — week agenda, event details, guarded create/edit/delete & recovery UI, headless tests
- [ ] `main.go` + `main_test.go` — composition root, single-instance lock, end-to-end headless & build verification
