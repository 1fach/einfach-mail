# Launch and window state

Launch and window state covers building and starting the native Linux Einfach Mail desktop binary in production mode with empty XDG directories, exposing its `Einfach Mail` AT-SPI window tree, landing on `Settings > Accounts` with Microsoft 365 setup guidance alongside Exchange Server sign-in, and persisting window geometry to `window-state.json` on clean shutdown.

## Sub-features

- `launch-start` compiles the pure-Go binary and opens the `Einfach Mail` native window (`1200x800` default) from empty XDG directories.
- `launch-doctor` confirms process binary identity, git revision match, XDG isolation, AT-SPI visibility, and screenshot availability.
- `launch-accounts-landing` renders the initial `Settings > Accounts` setup state cleanly when no saved account or Entra client env vars exist.
- `launch-persist-exit` flushes `window-state.json` under `XDG_CONFIG_HOME/einfach-mail/` when sent `SIGTERM` during cleanup.

## How to get to it (user POV)

- Start the compiled `einfach-mail` desktop executable on a Wayland or X11 Linux session without preview environment variables.
- Close or terminate (`SIGTERM`) the window after inspecting the Settings > Accounts landing view.

## Driving it with control-einfach-mail

Preconditions:

- Active Linux Wayland or X11 graphical session (`DISPLAY` or `WAYLAND_DISPLAY` present), no existing live instance for `<run-id>`, and no other production instance holding the single-instance lock.

- **Launch isolated production app.** Build and launch the binary from empty XDG directories. Run `.agents/skills/verify-einfach-mail/scripts/control-einfach-mail.sh launch --run-id <run-id>`. Exits `0` with JSON `"ok": true`, a non-empty `pid`, and `windows[0].title == "Einfach Mail"`.
- **Health check.** Verify binary, git revision, XDG environment, and AT-SPI responsiveness. Run `.agents/skills/verify-einfach-mail/scripts/control-einfach-mail.sh doctor --run-id <run-id>`. Exits `0` with `"ok": true`, `windowCount >= 1`, and `elementCount > 0`.
- **Capture Settings > Accounts landing proof.** Capture the initial production AT-SPI tree and screenshot. Run `.agents/skills/verify-einfach-mail/scripts/control-einfach-mail.sh capture --run-id <run-id> --name 01-prod-accounts --feature launch-and-window-state --entry binary-launch`. Writes `01-prod-accounts.a11y.txt` containing `0 frame Einfach Mail`, `Mail`/`Calendar`/`Settings` destination controls, the `Accounts` section, Microsoft 365 setup notice, and `Exchange Server`, plus `.state.json`, `.meta.json`, and `.png`.
- **Clean shutdown and state persistence.** Stop the instance and remove scratch while preserving proof. Run `.agents/skills/verify-einfach-mail/scripts/control-einfach-mail.sh cleanup --run-id <run-id>`. Exits `0` with `"windowStateSavedBeforeCleanup": true` and lists all `01-prod-accounts.*` files under `survivingEvidenceFiles`.

## Gotchas

- Launching without `NO_AT_BRIDGE=0` hides the GTK3 accessibility tree when system-wide `org.a11y.Status.IsEnabled` is `false`; always launch through `control-einfach-mail.sh launch`.
- Production mode calls `mygo.App.RequestSingleInstanceLock()`; if another production instance is already open on the desktop, a second production launch exits cleanly without opening a second window.
- Tiling compositors such as Hyprland may size the opened window to tiling bounds rather than `1200x800` (`window-state.json` records the actual compositor bounds).
- Harmless `impl_get_NActions: assertion 'ATK_IS_ACTION (user_data)' failed` lines in `app.log` are emitted by GTK/MyGo ATK queries on non-action nodes and do not indicate startup failure.
