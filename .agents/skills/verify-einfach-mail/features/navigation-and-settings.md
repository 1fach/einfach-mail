# Navigation and settings

Navigation and settings covers switching across the four top-level destinations (`Mail`, `Calendar`, `Address Book`, `Settings`), keeping `AccountSession` intact across switches, switching sections of the Settings dialog (`Accounts`, `Appearance`, `Notifications` and `Experimental`) and appearance preferences (`System`, `Light`, `Dark`, and `Translucent navigation pane`), and inspecting account details in `Settings > Accounts`.

## Sub-features

- `nav-destinations` switches cleanly among `Mail`, `Calendar`, `Address Book`, and `Settings` via navigation rail buttons (`nav-mail`, `nav-calendar`, `nav-address-book`, `nav-settings`) and `Ctrl+1..4` shortcuts (`Ctrl+,` toggles `Settings`).
- `settings-appearance` switches live theme preference (`System`, `Light`, `Dark`) and updates rendered palette colors.
- `settings-experimental` navigates to `Experimental` and toggles `Translucent navigation pane`.
- `accounts-connected` opens as the first `Settings` section (`Accounts`) and shows connected provider, Mail/Calendar capability summaries, and permission/sign-out actions.

## How to get to it (user POV)

- Click the destination buttons (`Mail`, `Calendar`, `Address Book`, `Settings`) in the left navigation rail/pane or compact drawer.
- Inside `Settings`, pick `Accounts`, `Appearance`, `Notifications` or `Experimental` in the section list (or the inline tab bar in compact mode); on `Appearance` click `Dark` / `Light` / `System`, or on `Experimental` toggle `Translucent navigation pane`. `Escape` or `Close settings` closes the dialog.

## Driving it with control-einfach-mail

Preconditions:

- Launch in preview mode so `Mail`, `Calendar`, `Address Book`, and `Settings` are all enabled: `.agents/skills/verify-einfach-mail/scripts/control-einfach-mail.sh launch --run-id <run-id> --preview full-access --destination mail`.
- Verify health with `.agents/skills/verify-einfach-mail/scripts/control-einfach-mail.sh doctor --run-id <run-id>`.

- **Open the Address Book.** Run `... ui press key=nav-address-book --settle`. The diff shows `Search contacts`, the contact rows and `All contacts` in the sidebar. `Ctrl+3` does the same, and `Ctrl+5` changes nothing.
- **Open Settings.** Run `... ui --run-id <run-id> press key=nav-settings --settle`. The diff shows the `Settings` dialog and the `key=settings-section-*` buttons.
- **Change the theme.** Run `... ui press key=settings-section-appearance --settle`, then `... ui click key=Dark --settle`; `Dark` becomes `checked`. Capture with `--name 03-settings --feature settings --entry nav-settings`.
- **Toggle translucency.** Run `... ui press key=settings-section-experimental --settle`, then `... ui press key=settings-translucent-navigation --settle`; the switch becomes `checked`.
- **Open Settings > Accounts.** Run `... ui press key=settings-section-accounts --settle`, check the preview account and capability labels, then capture with `--name 04-accounts --feature accounts --entry settings-section-accounts`.
- **Clean shutdown.** Run `.agents/skills/verify-einfach-mail/scripts/control-einfach-mail.sh cleanup --run-id <run-id>` and verify `"windowStateSavedBeforeCleanup": true`.

## Gotchas

- `... ui` above stands for `.agents/skills/verify-einfach-mail/scripts/control-einfach-mail.sh ui --run-id <run-id>`.
- The Settings dialog is modal; close it before pressing anything behind it.
