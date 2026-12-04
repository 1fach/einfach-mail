# Greeting input

Greeting input lets a user enter or edit their name in the `Name` text entry and see the greeting label below it update live from `Hello!` to `Hello, <name>!` (and revert to `Hello!` when cleared).

## Sub-features

- `greeting-default` displays `Hello!` when the `Name` field is empty.
- `greeting-set` updates the greeting immediately when text is set in `Name`.
- `greeting-append` inserts additional text at the caret inside `Name`.
- `greeting-clear` restores `Hello!` when `Name` is cleared to an empty string.

## How to get to it (user POV)

- Focus the `Name` input field in the `einfach-mail` window and type characters.
- Edit or clear the `Name` input field text.

## Driving it with control-einfach-mail

Preconditions:

- `launch` and `doctor` succeeded for `<run-id>`, and `state` shows `3 entry Name` and `4 label Hello!` (re-read `<entry-idx>` dynamically if element indexes differ).

- **Capture default state.** Read and save the empty-input state first. Run `.agents/skills/verify-einfach-mail/scripts/control-einfach-mail.sh capture --run-id <run-id> --name 01-greeting-default --feature greeting-input --entry initial-window`. `01-greeting-default.a11y.txt` shows `entry Name` and `label Hello!`.
- **Replace value.** Set the `Name` entry to `Ada`. Run `.agents/skills/verify-einfach-mail/scripts/control-einfach-mail.sh set-value --run-id <run-id> --element-index <entry-idx> --value "Ada"`. JSON reports `action.verification.state == "verified"`, `action.delivery == "background"`, and `treeText` shows `entry Name Ada` and `label Hello, Ada!`.
- **Append at caret.** Insert `Grace` at the caret via `type-text`. Run `.agents/skills/verify-einfach-mail/scripts/control-einfach-mail.sh type-text --run-id <run-id> --element-index <entry-idx> --text "Grace"`. JSON reports `action.verification.state == "verified"`, `entry Name AdaGrace`, and `label Hello, AdaGrace!`.
- **Clear input.** Reset `Name` to an empty string. Run `.agents/skills/verify-einfach-mail/scripts/control-einfach-mail.sh set-value --run-id <run-id> --element-index <entry-idx> --value ""`. `treeText` reverts to `label Hello!`.
- **Proof.** Re-set `Ada` and capture post-action proof. Run `.agents/skills/verify-einfach-mail/scripts/control-einfach-mail.sh set-value --run-id <run-id> --element-index <entry-idx> --value "Ada"` followed by `.agents/skills/verify-einfach-mail/scripts/control-einfach-mail.sh capture --run-id <run-id> --name 02-greeting-updated --feature greeting-input --entry name-input`. `02-greeting-updated.a11y.txt` and `02-greeting-updated.png` show `Hello, Ada!`.

## Gotchas

- `set-value` replaces the full entry string, whereas `type-text --element-index` inserts at the existing caret position without clearing prior text.
- AT-SPI renders empty `Name` as `<idx> entry Name`, while populated `Name` appears as `<idx> entry Name <value>`.
- Pressing foreground keyboard hotkeys without focusing the window is blocked on Wayland; stick to `set-value` and `type-text --element-index`.
