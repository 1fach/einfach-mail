# Mail and calendar preview

Mail and calendar preview covers verifying the integrated native MyGo Mail view (folder tree, Day-grouped message list, HTML-sanitized message reader with remote content blocking) and Calendar view (Monday-first week grid, Agenda view, event details) end-to-end in an offline desktop window via `--preview full-access`.

## Sub-features

- `mail-preview-folders-and-list` renders seeded folders (`Inbox`, `Drafts`, `Sent Items`, `Archive`, `Junk Email`, `Deleted Items`) and Today/Yesterday messages (`Q4 release checklist`, `Weekly engineering digest`, `Lunch notes from yesterday`).
- `mail-preview-safe-reader` opens a message safely as sanitized native blocks while blocking remote images (`https://tracker.example.test/pixel.png`).
- `calendar-preview-week` renders current-week synthetic occurrences (`Weekly Team Standup`, `Release Prep`, `Design Review`) and switches between `Grid` and `Agenda`.

## How to get to it (user POV)

- Launch Einfach Mail with `--preview full-access --destination mail` (or click `Mail` / `Calendar` after launch).
- Click messages in the message list to open the reader, or switch Calendar between `Grid` and `Agenda`.

## Driving it with control-einfach-mail

Preconditions:

- Active graphical session (`DISPLAY` or `WAYLAND_DISPLAY`) and no existing live instance for `<run-id>`.

- **Launch preview at Mail.** Run `.agents/skills/verify-einfach-mail/scripts/control-einfach-mail.sh launch --run-id <run-id> --preview full-access --destination mail`, then verify `.agents/skills/verify-einfach-mail/scripts/control-einfach-mail.sh doctor --run-id <run-id>`.
- **Capture Mail view.** Run `.agents/skills/verify-einfach-mail/scripts/control-einfach-mail.sh capture --run-id <run-id> --name 01-mail --feature mail-preview --entry destination-mail`. Confirm `01-mail.snapshot.txt` contains `Inbox` and `Q4 release checklist` plus the `Calendar` and `Settings` navigation buttons.
- **Open a message.** Run `... ui --run-id <run-id> press key=msg-inbox-1 --settle`. The diff shows the reader with `Showing text only. HTML, scripts, and remote images are blocked.` and a `Load HTML` button.
- **Switch to Calendar.** Run `... ui --run-id <run-id> press key=nav-calendar --settle`, then `capture --run-id <run-id> --name 02-calendar --feature calendar-preview --entry nav-calendar`. Confirm `Grid`, `Agenda` and the seeded events in `02-calendar.snapshot.txt`, then `... ui --run-id <run-id> press key=layout-agenda --settle` shows `Agenda` checked.
- **Clean shutdown.** Run `.agents/skills/verify-einfach-mail/scripts/control-einfach-mail.sh cleanup --run-id <run-id>` and verify `"windowStateSavedBeforeCleanup": true`.

## Gotchas

- Preview mail has no server: a write such as `key=message-delete` answers with an error banner and a `Dismiss` button.
- Offline preview data uses `@example.test` synthetic addresses and never touches keychain credentials or SQLite files on disk.
