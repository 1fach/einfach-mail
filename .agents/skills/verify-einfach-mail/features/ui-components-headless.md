# UI components headless

UI components headless verifies the Fluent theme tokens, accessible MyGo widgets, workspace shell, settings, account management, Mail view, Calendar view, and desktop composition root deterministically without opening a desktop window, using `github.com/egoist/mygo/ui.NewTester` and `go tool mygo vet`.

## Sub-features

- `ui-main-composition` verifies `internal/app/app_test.go` Entra setup validation, preview config parsing, XDG settings adapter round-trips, production workspace assembly, and end-to-end preview navigation across Mail, Calendar, and Settings (Accounts, Appearance, and Experimental sections).
- `ui-theme-tokens` verifies light/dark Fluent palettes, spacing/radius tokens, and contrast checks under `internal/ui/theme`.
- `ui-icons` verifies that every embedded Phosphor icon under `internal/ui/icons` parses, has no unsupported SVG features, matches the exported icon catalog one to one, and renders tinted pixels in light and dark themes at 1.0x, 1.25x and 1.5x text scale.
- `ui-components` verifies reusable widgets (`CommandBar`, `Focus`, `InfoBar`, `ListOption`, `NavItem`, `Page`, `Pane`, `SettingsCard`, `Shell`, `LocalTime`, `SyncAge`) under `internal/ui/components`.
- `ui-feature-views` verifies `internal/ui/workspace`, `internal/ui/settings`, `internal/ui/account`, `internal/ui/mail`, `internal/ui/calendar`, and `internal/ui/contacts` via headless `ui.NewTester` + `tt.AccessByRole`.
- `ui-mygo-vet` runs `go tool mygo vet` separately on `.`, `internal/app`, and every package under `internal/ui/`.

## How to get to it (user POV)

- Exercise root composition and all `internal/ui/*` views via simulated clicks, keyboard navigation, focus restoration, and accessibility queries during local verification or CI.

## Driving it with control-einfach-mail

Preconditions:

- Go toolchain (`go` 1.27+) and pure-Go build environment (`CGO_ENABLED=0`) in the repository root.

- **Run headless tests and mygo vet.** Execute `CGO_ENABLED=0 go test -count=1 . ./internal/app ./internal/ui/...` and per-package `mygo vet` checks. Run `.agents/skills/verify-einfach-mail/scripts/control-einfach-mail.sh headless`. Exits `0` with `.` (no test files), `internal/app`, and all 9 `internal/ui/*` packages reporting `ok` and all 11 `go tool mygo vet` invocations exiting `0`.
- **Inspect race safety.** Run `go test -race -count=1 . ./internal/app ./internal/ui/...` when checking goroutine synchronization across Mail/Calendar/Account background workers and the post path (`postUI`).

## Gotchas

- `go tool mygo vet` takes a single package path per invocation and rejects `./internal/ui/...`; `control-einfach-mail.sh headless` invokes `.`, `internal/app`, and all eight `internal/ui/*` packages individually.
- Passing `headless` tests prove widget logic and `ui.Tester` accessibility metadata, not the live Wayland/GTK 4 window or AT-SPI: pair them with a live launch capture when window wiring or roles/labels change.
- A parallel test that uses a Tester calls `ui.TakeTurn(t)` right after `t.Parallel()`.
