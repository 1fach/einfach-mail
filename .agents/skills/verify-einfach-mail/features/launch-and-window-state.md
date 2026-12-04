# Launch and window state

Launch and window state covers building and starting the native Linux Einfach Mail binary with empty user data, exposing its AT-SPI window tree, and persisting window geometry to `window-state.json` on clean shutdown.

## Sub-features

- `launch-start` compiles the pure-Go binary and opens the `einfach-mail` native window from empty XDG directories.
- `launch-doctor` confirms process binary identity, git revision match, XDG isolation, AT-SPI visibility, and screenshot availability.
- `launch-persist-exit` flushes `window-state.json` under `XDG_CONFIG_HOME/einfach-mail/` when sent `SIGTERM` during cleanup.

## How to get to it (user POV)

- Start the compiled `einfach-mail` desktop executable on a Wayland or X11 Linux session.
- Close or terminate (`SIGTERM`) the window after inspecting or resizing it.

## Driving it with control-einfach-mail

Preconditions:

- Active Linux Wayland or X11 graphical session (`DISPLAY` or `WAYLAND_DISPLAY` present) and no existing live instance for `<run-id>`.

- **Launch isolated app.** Build and launch the binary from empty XDG directories. Run `.agents/skills/verify-einfach-mail/scripts/control-einfach-mail.sh launch --run-id <run-id>`. Exits `0` with JSON `"ok": true`, a non-empty `pid`, and `windows[0].title == "einfach-mail"`.
- **Health check.** Verify binary, git revision, XDG environment, and AT-SPI responsiveness. Run `.agents/skills/verify-einfach-mail/scripts/control-einfach-mail.sh doctor --run-id <run-id>`. Exits `0` with `"ok": true`, `windowCount >= 1`, and `elementCount >= 8`.
- **Proof baseline.** Capture the freshly opened window state and screenshot. Run `.agents/skills/verify-einfach-mail/scripts/control-einfach-mail.sh capture --run-id <run-id> --name 01-launch --feature launch-and-window-state --entry binary-launch`. Writes `01-launch.a11y.txt` containing `0 frame einfach-mail`, `01-launch.state.json`, `01-launch.meta.json`, and `01-launch.png`.
- **Clean shutdown and state persistence.** Stop the instance and remove scratch while preserving proof. Run `.agents/skills/verify-einfach-mail/scripts/control-einfach-mail.sh cleanup --run-id <run-id>`. Exits `0` with `"windowStateSavedBeforeCleanup": true` and lists all `01-launch.*` files under `survivingEvidenceFiles`.

## Gotchas

- Launching without `NO_AT_BRIDGE=0` hides the GTK3 accessibility tree when system-wide `org.a11y.Status.IsEnabled` is `false`; always launch through `control-einfach-mail.sh launch`.
- Tiling compositors such as Hyprland may size the opened window larger than its `480x360` default (`width`/`height` in `window-state.json` reflects compositor bounds).
- Harmless `impl_get_NActions: assertion 'ATK_IS_ACTION (user_data)' failed` lines in `app.log` are emitted by GTK/MyGo ATK queries on non-action nodes and do not indicate startup failure.
