# Navigation and settings

Navigation and settings covers switching across the three top-level destinations (`Mail`, `Calendar`, `Settings`), keeping `AccountSession` intact across switches, toggling Settings sections (`Accounts`, `Appearance`, and `Experimental`) and appearance preferences (`System`, `Light`, `Dark`, and `Translucent navigation pane`), and inspecting account details in `Settings > Accounts`.

## Sub-features

- `nav-destinations` switches cleanly among `Mail`, `Calendar`, and `Settings` via navigation bar buttons and `Cmd+1..3` shortcuts.
- `settings-appearance` switches live theme preference (`System`, `Light`, `Dark`) and updates rendered palette colors.
- `settings-experimental` navigates to `Experimental` and toggles `Translucent navigation pane`.
- `accounts-connected` opens as the first `Settings` section (`Accounts`) and shows connected provider, Mail/Calendar capability summaries, and permission/sign-out actions.

## How to get to it (user POV)

- Click the destination buttons (`Mail`, `Calendar`, `Settings`) in the left navigation rail/pane or compact drawer.
- Inside `Settings`, pick `Accounts`, `Appearance`, or `Experimental` in the section list (or the inline tab bar in compact mode); on `Appearance` click `Dark` / `Light` / `System`, or on `Experimental` and toggle `Translucent navigation pane`.

## Driving it with control-einfach-mail

Preconditions:

- Launch in preview mode so `Mail`, `Calendar`, and `Settings` are all enabled: `.agents/skills/verify-einfach-mail/scripts/control-einfach-mail.sh launch --run-id <run-id> --preview full-access --destination mail`.
- Verify health with `.agents/skills/verify-einfach-mail/scripts/control-einfach-mail.sh doctor --run-id <run-id>`.

- **Open Settings.** Read button index for `Settings` from fresh `state --no-screenshot` output, then run `.agents/skills/verify-einfach-mail/scripts/control-einfach-mail.sh click --run-id <run-id> --element-index <settings-idx>`. Verify the `Accounts`, `Appearance`, and `Experimental` section buttons and `Einfach Mail Preview` appear in `treeText`, then click `Appearance`, verify `System`/`Light`/`Dark` radio controls, then capture proof with `capture --run-id <run-id> --name 03-settings --feature settings --entry nav-settings`.
- **Open Settings > Accounts.** Read the fresh index for the `Accounts` section button from `state --no-screenshot`, click it, verify `Einfach Mail Preview` and capability summary labels appear in `treeText`, then capture proof with `capture --run-id <run-id> --name 04-accounts --feature accounts --entry settings-section-accounts`.
- **Clean shutdown.** Run `.agents/skills/verify-einfach-mail/scripts/control-einfach-mail.sh cleanup --run-id <run-id>` and verify `"windowStateSavedBeforeCleanup": true`.

## Gotchas

- AT-SPI element indexes change whenever the destination or active card changes; always re-read `state --no-screenshot` or the preceding action's `treeText` before clicking the next button.
- In `Experimental`, `"Translucent navigation pane"` appears both in the card heading text and on the toggle switch (`RoleSwitch` / `check box` or `toggle button` in AT-SPI); target the interactive toggle node index from `treeText`.
