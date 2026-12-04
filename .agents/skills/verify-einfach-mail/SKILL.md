---
name: verify-einfach-mail
description: Drive and verify Einfach Mail (pure-Go + MyGo native Linux desktop app) via AT-SPI accessibility controls and headless ui.NewTester checks. Use when proving UI behavior, window lifecycle, or native controls in go-mygo-port.
---

# Verify Einfach Mail

Use this skill to build, launch in isolation, drive, capture proof for, and tear down the `einfach-mail` native Linux desktop binary in this repository, and to run the headless `ui.NewTester` component suite.

## Surface & Isolation

- **Primary surface:** Native Linux desktop window (`einfach-mail`, built pure-Go with `CGO_ENABLED=0` using `github.com/egoist/mygo` / GTK3 on Wayland/X11) driven through Linux AT-SPI via `orca computer`.
- **Secondary surface:** Headless in-memory UI simulation (`github.com/egoist/mygo/ui.Tester`) and `go tool mygo vet` covering [main_test.go](../../../../main_test.go), [internal/ui/theme](../../../../internal/ui/theme), and [internal/ui/components](../../../../internal/ui/components).
- **Per-run isolation:** `launch` builds into `/tmp/einfach-mail-verify-<run-id>/bin/einfach-mail` and overrides `XDG_CONFIG_HOME`, `XDG_DATA_HOME`, and `XDG_CACHE_HOME` under `/tmp/einfach-mail-verify-<run-id>/xdg/` while preserving `XDG_RUNTIME_DIR`, `WAYLAND_DISPLAY`, `DISPLAY`, and `DBUS_SESSION_BUS_ADDRESS`. Never reuse a `--run-id` that already owns a live PID.
- **Single-instance note:** `RequestSingleInstanceLock` is planned for Wave 4 in `main.go`; once enabled, two concurrent verification runs without separate runtime/lock namespaces cannot run side by side unless single-instance lock scoping is configured—refuse to double-drive a shared window.
- **Foreground caution:** On Linux/Hyprland, launching `einfach-mail` opens a visible desktop window (`480x360` default or tiling size assigned by the compositor). Subsequent `set-value`, `type-text --element-index`, and `click --element-index` actions run in the background (`action.delivery: "background"`). Never pass `--restore-window` without explicit user agreement.

## Launch

Run the helper script from the repository root with a unique `--run-id`:

```sh
.agents/skills/verify-einfach-mail/scripts/control-einfach-mail.sh launch --run-id <run-id>
```

What `launch` does:
1. Compiles `CGO_ENABLED=0 go build -o /tmp/einfach-mail-verify-<run-id>/bin/einfach-mail .` and records `git rev-parse --short HEAD`.
2. Starts the binary in the background with `NO_AT_BRIDGE=0` and disposable `XDG_CONFIG_HOME`, `XDG_DATA_HOME`, and `XDG_CACHE_HOME` (empty at launch—no external account or cache files required at the current baseline).
3. Waits up to `15000ms` via `orca computer wait --app "pid:$PID" --window-title "einfach-mail"` until the AT-SPI `frame einfach-mail` window is mapped and queryable. If readiness fails, `launch` terminates the PID it started and exits non-zero.

## Doctor

Before driving any UI path (and immediately if an action fails or indexes look stale), run the read-only health check:

```sh
.agents/skills/verify-einfach-mail/scripts/control-einfach-mail.sh doctor --run-id <run-id>
```

`doctor` passes (exit `0`) only when:
- `/tmp/einfach-mail-verify-<run-id>/instance.env` exists and `PID` is alive.
- `/proc/$PID/exe` resolves to the verification binary built for `<run-id>`.
- Repository `HEAD` short SHA matches the running binary's recorded `GIT_REV`.
- Process `/proc/$PID/environ` confirms `NO_AT_BRIDGE=0` and `XDG_CONFIG_HOME`, `XDG_DATA_HOME`, `XDG_CACHE_HOME` all point inside `/tmp/einfach-mail-verify-<run-id>/xdg/`.
- `orca computer list-windows --app "pid:$PID" --json` lists a window titled `einfach-mail`.
- `orca computer get-app-state --app "pid:$PID" --no-screenshot --json` returns a non-empty AT-SPI `treeText`.

## Drive

Read fresh element indexes from `state` (or the preceding action's returned `snapshot.treeText`) before every control interaction. AT-SPI lines in `treeText` have the form `<indent><index> <role> <name>` (e.g. `3 entry Name`, `4 label Hello!`, `5 button −`, `7 button +`).

```sh
# Read current tree and inspect indexes
.agents/skills/verify-einfach-mail/scripts/control-einfach-mail.sh state --run-id <run-id> --no-screenshot

# Replace an editable field value (reports action.verification.state = "verified")
.agents/skills/verify-einfach-mail/scripts/control-einfach-mail.sh set-value --run-id <run-id> --element-index <entry-idx> --value "Ada"

# Append/insert text at the caret inside a field
.agents/skills/verify-einfach-mail/scripts/control-einfach-mail.sh type-text --run-id <run-id> --element-index <entry-idx> --text "Grace"

# Click a button via AT-SPI action
.agents/skills/verify-einfach-mail/scripts/control-einfach-mail.sh click --run-id <run-id> --element-index <button-idx>

# Run headless ui.NewTester + mygo vet suite (no desktop window opened)
.agents/skills/verify-einfach-mail/scripts/control-einfach-mail.sh headless
```

Driving rules:
- `set-value` replaces field text and reports `action.verification.state: "verified"`. `type-text --element-index` inserts at the caret without clearing prior text.
- `click --element-index` invokes GTK ATK `DoAction` in the background and reports `action.verification.state: "unverified"` (`accessibility_action_unasserted`); always verify the resulting state in the returned or refreshed `treeText` (or a PNG capture) rather than trusting the click return code alone.
- The decrement button label is Unicode minus `−` (`U+2212`), not ASCII `-`.
- Never pass `--restore-window`. If background AT-SPI actions return `background_unavailable`, report the gap or ask the user before foregrounding.

## Evidence

Proof artifacts are saved outside scratch in `/tmp/einfach-mail-verify-evidence/<run-id>/` (overridable via `--evidence-dir` on `launch`). Capture baseline, post-action, and side-effect states rather than only the final screen:

```sh
.agents/skills/verify-einfach-mail/scripts/control-einfach-mail.sh capture --run-id <run-id> --name <label> --feature <feature-id> --entry <entry-point>
```

Each `capture` writes:
- `<evidence-dir>/<label>.state.json` — full `orca computer get-app-state --json` response.
- `<evidence-dir>/<label>.a11y.txt` — extracted `result.snapshot.treeText`.
- `<evidence-dir>/<label>.png` — copied window screenshot PNG (when `result.screenshot.path` is captured).
- `<evidence-dir>/<label>.meta.json` — run ID, git revision, PID, feature ID, entry point, UTC timestamp, and artifact paths.

Proof standards:
- Drive real UI elements through `control-einfach-mail.sh`; do not substitute internal state setters.
- Capture both initial state and post-action resulting state (and inspect saved files such as `window-state.json` where persistence is part of the feature).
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

- [control-einfach-mail.sh](scripts/control-einfach-mail.sh) — executable harness wrapping `CGO_ENABLED=0` build, isolated XDG launch, `doctor`, AT-SPI `state`/`wait`/`click`/`set-value`/`type-text`/`capture`, `cleanup`, and `headless`.
  Invoke subcommands directly: `.agents/skills/verify-einfach-mail/scripts/control-einfach-mail.sh <subcommand> ...`.

## Feature Map

Read [features/README.md](features/README.md) first, then follow the matching feature recipe under `features/`. As Wave 3 and Wave 4 wire Account, Settings, Mail, and Calendar views into `main.go`, update this skill and its feature recipes with `/maintain-verification-skill`.
