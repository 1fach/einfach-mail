---
name: verify-einfach-mail
description: Drive and verify Einfach Mail (pure-Go + MyGo native Linux desktop app) through MyGo's automation socket, AT-SPI tree reads and headless ui.NewTester checks. Use when proving UI behavior, window lifecycle, or native controls in this repository.
---

# Verify Einfach Mail

Use this skill to build, launch in isolation, drive, capture proof for, and tear down the `einfach-mail` native Linux desktop binary in this repository, and to run the headless `ui.NewTester` + `go tool mygo vet` suite across `.`, `internal/app`, and all `internal/ui/*` packages.

## Surface & Isolation

- **Primary surface:** the native window `Einfach Mail` (pure-Go, `CGO_ENABLED=0`, MyGo on GTK 4).
  - **Drive** a preview instance with `ui`, which runs `mygo-automation` against that instance's private socket.
  - **Read** the AT-SPI tree with `state` (`orca computer`). It proves what assistive technology sees.
- **Secondary surface:** headless `ui.NewTester` and `go tool mygo vet` over [internal/app/app_test.go](../../../../internal/app/app_test.go) and `internal/ui/{theme,icons,components,settings,account,workspace,mail,calendar,contacts}`.
- **Per-run isolation:** `launch` builds into `/tmp/einfach-mail-verify-<run-id>/` and points `XDG_CONFIG_HOME`, `XDG_DATA_HOME` and `XDG_CACHE_HOME` under its `xdg/`. Never reuse a `--run-id` that owns a live PID.
- **Modes:**
  - `--preview <scenario>` (`standard`, `full-access`, `disconnected`, `exchange-form`, `mail-sync-recovery`), with optional `--destination <settings|mail|calendar|address-book>`: synthetic `@example.test` fixtures, no single-instance lock, keychain or network. Only these instances can be driven.
  - Without `--preview`: production wiring (real providers, encrypted SQLite, the OS credential store, the single-instance lock). Read and capture only. It exits at once if another production instance is running.
- **Desktop safety:** all input goes through the app's own socket, so it cannot reach another window. Send no desktop input (compositor, `ydotool`, `wtype`, Orca pointer or keyboard): the owner may be using the desktop. The new window is visible and can take focus when it opens.

## Launch

Run the helper script from the repository root with a unique `--run-id`:

```sh
# Production mode (Settings > Accounts landing, Entra setup notice / Exchange EWS setup)
.agents/skills/verify-einfach-mail/scripts/control-einfach-mail.sh launch --run-id <run-id>

# Offline preview mode seeded with synthetic mail & calendar data
.agents/skills/verify-einfach-mail/scripts/control-einfach-mail.sh launch --run-id <run-id> --preview full-access --destination mail
```

What `launch` does:
1. Compiles `CGO_ENABLED=0 go build` into the scratch `bin/` and records `git rev-parse --short HEAD`. For a preview, a build overlay adds `github.com/egoist/mygo/plugins/automation` to `package main` without a file in the repository, and builds `mygo-automation` from the pinned module. Nothing is installed.
2. Starts the binary with the disposable XDG directories and, for a preview, the `EINFACH_MAIL_UI_PREVIEW_*` variables and `MYGO_AUTOMATION=<scratch>/automation.sock`.
3. Waits up to `15000ms` for the AT-SPI `frame Einfach Mail`, then opens the automation session. On failure it stops the PID it started and exits non-zero.

## Doctor

Run the read-only health check before driving, and again when an action fails:

```sh
.agents/skills/verify-einfach-mail/scripts/control-einfach-mail.sh doctor --run-id <run-id>
```

It passes (exit `0`) only when the PID is alive and runs this run's binary, `HEAD` matches the recorded `GIT_REV`, the XDG variables point inside the run, the AT-SPI window and tree are present, and, for a preview, the automation session lists the window.

## Drive

`ui` takes any of `snapshot`, `diff`, `windows`, `window`, `press`, `focus`, `fill`, `act`, `click`, `pointer`, `wheel`, `type`, `key`, `menu`, `wait` and `screenshot`. Selectors, refs and flags are in `go tool mygo skills get automation`.

```sh
C=.agents/skills/verify-einfach-mail/scripts/control-einfach-mail.sh
$C ui --run-id <run-id> snapshot -i                        # elements with refs and keys
$C ui --run-id <run-id> press key=nav-calendar --settle    # prints what changed
$C ui --run-id <run-id> fill key=mail-search-field release --settle
$C ui --run-id <run-id> key Ctrl+3 --settle
$C ui --run-id <run-id> snapshot --window w2               # a pop-out window
$C state --run-id <run-id>                                 # AT-SPI tree, read only
$C headless                                                # no window opened
```

Driving rules:
- Prefer `key=<key>` selectors; refs (`@e7`) go stale when their element goes.
- Act with `--settle` and check the diff it prints. `ok` alone only means the app took the input.
- After background work use `wait <selector>` or `wait --text <s>`; `--settle` does not wait for it.
- AT-SPI cannot drive this app: GTK 4 gives MyGo's elements no Action or EditableText interface (see `internal/linux/surface_access.go` in the MyGo module), and Orca cannot tell where the window sits, so it refuses pointer clicks.
- Automation does not choose items of context menus.

## Evidence

Proof artifacts are saved outside scratch in `/tmp/einfach-mail-verify-evidence/<run-id>/` (overridable via `--evidence-dir` on `launch`). Capture baseline, post-action, and side-effect states rather than only the final screen:

```sh
.agents/skills/verify-einfach-mail/scripts/control-einfach-mail.sh capture --run-id <run-id> --name <label> --feature <feature-id> --entry <entry-point>
```

Each `capture` writes:
- `<label>.state.json` and `<label>.a11y.txt`: the AT-SPI state and its tree.
- `<label>.snapshot.txt` and `<label>.png`, preview only: the automation snapshot and the app's own rendering of its window. Orca screenshots are not used, because Orca cannot place a GTK 4 window.
- `<label>.meta.json`: run ID, git revision, PID, feature, entry point, UTC time and artifact paths.

Proof standards:
- Drive real UI through `control-einfach-mail.sh`; never substitute internal state setters.
- The preview binary carries the automation plugin, which the shipped build does not. Say so when reporting.
- Capture the initial and the resulting state, and inspect saved files (`window-state.json`, `preferences.json`) where persistence is part of the feature.
- Never delete `<evidence-dir>` during cleanup.

## Cleanup

Always tear down after completing or aborting a run:

```sh
.agents/skills/verify-einfach-mail/scripts/control-einfach-mail.sh cleanup --run-id <run-id>
```

What `cleanup` guarantees:
- Checks `/proc/$PID/exe` against the exact binary built for `<run-id>` before sending `SIGTERM` (never kills by process name). Waits for graceful exit so MyGo flushes `window-state.json` before cleanup removes scratch.
- Deletes only `/tmp/einfach-mail-verify-<run-id>/` (binary, XDG sandbox, logs, `instance.env`).
- Preserves `/tmp/einfach-mail-verify-evidence/<run-id>/` intact and prints `survivingEvidenceFiles` so you can verify proof files survived.

## Helpers

- [control-einfach-mail.sh](scripts/control-einfach-mail.sh): `build`, `launch`, `doctor`, `state`, `wait`, `ui`, `capture`, `cleanup` and `headless`.

## Feature Map

Read [features/README.md](features/README.md) first, then follow the matching feature recipe under `features/`.
