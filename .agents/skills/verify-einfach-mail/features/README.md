# Einfach Mail verification map

This directory is the maintained source for verifying the user-facing behavior of Einfach Mail in the `go-mygo-port` workspace. Read this index before driving the app, then follow the matching feature recipe.

> **Current port scope:** The desktop binary in `main.go` currently runs the Wave 2 baseline MyGo shell while Wave 3/4 views (`internal/ui/{workspace,settings,account,mail,calendar}`) are integrated. Add Account, Settings, Mail, and Calendar feature entries via `/maintain-verification-skill` as each surface connects to `main.go`.

## Baseline preconditions

- Launch `einfach-mail` with a unique `--run-id` using `.agents/skills/verify-einfach-mail/scripts/control-einfach-mail.sh launch --run-id <run-id>`.
- Do not drive an app window that was not started for the current `--run-id`.
- Ensure isolated XDG directories live under `/tmp/einfach-mail-verify-<run-id>/xdg/` with `NO_AT_BRIDGE=0`.
- Run `.agents/skills/verify-einfach-mail/scripts/control-einfach-mail.sh doctor --run-id <run-id>` and confirm `ok: true`, matching git revision, window `einfach-mail`, and non-empty `treeText`.

## Driving conventions

- Start every live feature journey from the baseline state unless its preconditions specify prior state.
- Address AT-SPI elements by role and accessible name parsed from fresh `treeText` lines (`<index> <role> <name>`), never hardcode indexes across runs or after mutations without re-reading.
- Treat every command as literal and keep exact Unicode labels intact (the decrement button uses Unicode minus `−`, `U+2212`).
- Capture proof to `/tmp/einfach-mail-verify-evidence/<run-id>/` and leave it untouched during `cleanup`.

## Proof and skip reporting

- Capture both the initial/action context and the resulting UI or side-effect state, not just the final screen.
- Live desktop proof requires the `capture` bundle (`.a11y.txt`, `.state.json`, `.meta.json`, and `.png` when screenshot capture succeeds).
- Headless component proof requires verbatim `go test` and `go tool mygo vet` output with test counts.
- Side-effect persistence proof (such as `window-state.json` on clean exit) reports the observed `cleanup` JSON (`windowStateSavedBeforeCleanup: true`).
- Record the `feature` ID and `entry` name with every `capture` call; never mark a skipped entry point as verified via a different path.

## Feature entry contract

Each feature file starts with an H1 title and one paragraph describing the user-visible behavior. It then uses exactly four H2 sections in this order:

1. `Sub-features` lists short IDs with one line for each behavior.
2. `How to get to it (user POV)` lists every user entry point.
3. `Driving it with control-einfach-mail` starts with `Preconditions:` and uses labeled bullets pairing each user action with an exact command and observable result.
4. `Gotchas` lists real traps observed in the binary or harness.

## Features

- [Launch and window state](./launch-and-window-state.md) covers pure-Go startup, window frame mapping, isolated XDG config/log creation, and `window-state.json` persistence on exit.
- [Greeting input](./greeting-input.md) covers replacing and appending text in the `Name` field and observing live greeting updates (`Hello!` -> `Hello, Ada!`).
- [Counter controls](./counter-controls.md) covers incrementing (`+`) and decrementing (`−`) the displayed counter, including negative counts.
- [UI components headless](./ui-components-headless.md) covers testing shared Fluent theme tokens and components (`Shell`, `NavItem`, `CommandBar`, `InfoBar`, `ListOption`, `Pane`, `SettingsCard`, `Focus`) via headless `ui.NewTester` and `mygo vet`.
