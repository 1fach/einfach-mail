# UI components headless

UI components headless verifies the reusable Fluent theme tokens, accessible MyGo widgets, and root view behavior deterministically without opening a desktop window, using `github.com/egoist/mygo/ui.NewTester` and `go tool mygo vet`.

## Sub-features

- `ui-main-view` verifies root `main.go` counter and name-input behavior in memory via `ui.NewTester`.
- `ui-theme-tokens` verifies light/dark Fluent palettes, spacing/radius tokens, and contrast checks under `internal/ui/theme`.
- `ui-components` verifies `CommandBar`, `Focus`, `InfoBar`, `ListOption`, `NavItem`, `Page`, `Pane`, `SettingsCard`, `Shell`, `LocalTime`, and `SyncAge` under `internal/ui/components`, including `tt.Access` / `tt.AccessByRole` checks.
- `ui-mygo-vet` verifies native UI build lifetimes and `go vet` rules on all UI packages.

## How to get to it (user POV)

- Exercise `ui` package views via simulated clicks, typing, focus changes, and accessibility tree queries (`ui.NewTester`) during local verification or CI.

## Driving it with control-einfach-mail

Preconditions:

- Go toolchain (`go` 1.27+) and pure-Go build environment (`CGO_ENABLED=0`) in `go-mygo-port`.

- **Run headless tests and mygo vet.** Execute both `go test` across UI packages and per-package `mygo vet` checks. Run `.agents/skills/verify-einfach-mail/scripts/control-einfach-mail.sh headless`. Exits `0` with every test under `.`, `internal/ui/theme`, and `internal/ui/components` reporting `PASS` and all three `go tool mygo vet` invocations exiting `0`.
- **Inspect individual component assertions.** Run `CGO_ENABLED=0 go test -v -count=1 ./internal/ui/components` if a widget change fails. Output names the failing component test (`TestShell*`, `TestNavItem*`, `TestListOption*`, `TestCommandBar*`, `TestInfoBar*`, `TestPane*`, `TestSettingsCard*`, etc.).

## Gotchas

- `go tool mygo vet` takes a single package path per invocation and rejects `./internal/ui/...`; invoke `.`, `internal/ui/theme`, and `internal/ui/components` separately (`headless` already handles this).
- Passing `headless` tests prove in-memory MyGo UI widget logic and `ui.Tester` accessibility metadata, NOT live Wayland/GTK3 AT-SPI rendering — always run a live launch proof when changing window options or desktop wiring.
