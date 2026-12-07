# Einfach Mail verification map

This directory is the maintained source for verifying the user-facing behavior of Einfach Mail in this repository. Read this index before driving the app, then follow the matching feature recipe.

## Baseline preconditions

- Launch `einfach-mail` with a unique `--run-id` using `.agents/skills/verify-einfach-mail/scripts/control-einfach-mail.sh launch --run-id <run-id>` (add `--preview <scenario>` and `--destination <dest>` when verifying offline seeded mail/calendar flows).
- Do not drive an app window that was not started for the current `--run-id`.
- Ensure isolated XDG directories live under `/tmp/einfach-mail-verify-<run-id>/xdg/` with `NO_AT_BRIDGE=0`.
- Run `.agents/skills/verify-einfach-mail/scripts/control-einfach-mail.sh doctor --run-id <run-id>` and confirm `ok: true`, matching git revision, window `Einfach Mail`, and non-empty `treeText`.

## Driving conventions

- Start every live feature journey from the baseline state unless its preconditions specify prior state.
- Address AT-SPI elements by role and accessible name parsed from fresh `treeText` lines (`<index> <role> <name>`), never hardcode indexes across runs or after mutations without re-reading.
- Capture proof to `/tmp/einfach-mail-verify-evidence/<run-id>/` and leave it untouched during `cleanup`.

## Proof and skip reporting

- Capture both the initial/action context and the resulting UI or side-effect state, not just the final screen.
- Live desktop proof requires the `capture` bundle (`.a11y.txt`, `.state.json`, `.meta.json`, and `.png` when screenshot capture succeeds).
- Headless component proof requires verbatim `go test` and `go tool mygo vet` output across `.`, `internal/app`, and all 8 `internal/ui/*` packages (10 `go tool mygo vet` invocations).
- Side-effect persistence proof (such as `window-state.json` on clean exit) reports the observed `cleanup` JSON (`windowStateSavedBeforeCleanup: true`).
- Record the `feature` ID and `entry` name with every `capture` call; never mark a skipped entry point as verified via a different path.

## Feature entry contract

Each feature file starts with an H1 title and one paragraph describing the user-visible behavior. It then uses exactly four H2 sections in this order:

1. `Sub-features` lists short IDs with one line for each behavior.
2. `How to get to it (user POV)` lists every user entry point.
3. `Driving it with control-einfach-mail` starts with `Preconditions:` and uses labeled bullets pairing each user action with an exact command and observable result.
4. `Gotchas` lists real traps observed in the binary or harness.

## Features

- [Launch and window state](./launch-and-window-state.md) covers pure-Go startup in production mode, `Einfach Mail` frame mapping, single-instance locking, Settings > Accounts landing / Entra setup notice, isolated XDG storage, and `window-state.json` persistence on exit.
- [Navigation and settings](./navigation-and-settings.md) covers top-level destination navigation (`Mail`, `Calendar`, `Settings`; `Cmd+1..3`), compact drawer toggling, Settings sections (`Accounts`, `Appearance`, `Experimental`), theme selection (`System`/`Light`/`Dark`), translucent navigation toggle, and account management controls inside `Settings > Accounts`.
- [Mail and calendar preview](./mail-and-calendar-preview.md) covers end-to-end Mail (folders, grouped messages, sanitized message reader with remote content blocking) and Calendar (Monday-first week grid, Agenda switch, event details) using offline `--preview full-access`.
- [UI components headless](./ui-components-headless.md) covers testing shared Fluent theme tokens, embedded Phosphor icons (`internal/ui/icons`), reusable widgets, workspace shell, settings, accounts, mail, calendar, and `internal/app/app_test.go` composition via headless `ui.NewTester` and `go tool mygo vet`.
