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

## Wave 2: Application Workflows & Provider Wire/Transport (Complete)
- [x] Author clean-room [docs/ews-design.md](ews-design.md) from comparative EWS audit (`evolution-ews`, `davmail`, `thunderbird`)
- [x] `internal/application/{shared,account,mail,calendar}` (`4b442067bcc`) — ports, reservations, recovery, `bluemonday` HTML sanitization, `applicationtest` fakes, 87 tests (232 subtests)
- [x] `internal/providers/msgraph` core (`a1bcabba8b4`) — config, Entra PKCE auth/credential store, hardened HTTPS transport, Graph JSON wire & tests
- [x] `internal/providers/ews` core (`506445fe74b`) — clean-room EWS per [docs/ews-design.md](ews-design.md): audited pure-Go NTLMv2+EPA + pluggable auth, HTTP/1.1 connection-pinned transport, dual-namespace Autodiscover, SOAP XML codecs (Mail, Calendar, Contacts/GAL) & tests

## Wave 3: Persistence Adapters, Provider Adapters & UI Shell (Complete)
- [x] `internal/persistence/{account,mail,calendar,settings}` (`13114ab3c17`) — concrete SQLite repository implementations, XDG appearance/EWS settings stores & workflow recovery integration tests
- [x] `internal/providers/{runtime,msgraph/provider,router}` (`33b3deac179`) — runtime coordinator, Graph provider port implementations, and `AccountProviderRouter`
- [x] `internal/providers/ews/provider` (`025deb322dc`) — clean-room EWS provider implementing `application` ports per [docs/ews-design.md](ews-design.md) + Contacts/GAL helpers
- [x] `internal/ui/{workspace,settings,account}` (`e6babcc58f1`) — persistent shell, navigation pane, settings, account setup & permission review, headless `ui.NewTester` tests

## Wave 4: Mail & Calendar UI + Final Integration (Complete)
- [x] `internal/ui/mail` (`cfba9b74af6`) — wide & compact mail panes, folder actions, HTML-sanitized reader with blocked remote images, reply/forward/compose, headless `ui.NewTester` tests
- [x] `internal/ui/calendar` (`e4e8b1e1d65`) — Monday-first week grid & agenda, mini-month, event details, guarded create/edit/delete & recovery UI, headless `ui.NewTester` tests
- [x] `main.go` + `bootstrap.go` + `main_test.go` + `verify-einfach-mail` — desktop composition root, single-instance lock, XDG appearance persistence, offline preview fixtures, headless & live Hyprland AT-SPI verification
