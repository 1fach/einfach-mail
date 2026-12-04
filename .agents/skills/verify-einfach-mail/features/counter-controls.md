# Counter controls

Counter controls let a user increment (`+`) and decrement (`−`) the integer count displayed between the two buttons in the `einfach-mail` window.

## Sub-features

- `counter-initial` starts at `0` on window launch.
- `counter-increment` increases the count by `1` on each `+` button click.
- `counter-decrement` decreases the count by `1` on each `−` button click, including negative integers.

## How to get to it (user POV)

- Activate the `+` primary button to increment the displayed count.
- Activate the `−` button to decrement the displayed count.

## Driving it with control-einfach-mail

Preconditions:

- `launch` and `doctor` succeeded for `<run-id>`, and fresh `state` shows `5 button −`, `6 label 0`, and `7 button +` (parse `<minus-idx>` and `<plus-idx>` from the latest `treeText`).

- **Capture initial count.** Save baseline state before clicking. Run `.agents/skills/verify-einfach-mail/scripts/control-einfach-mail.sh capture --run-id <run-id> --name 01-counter-zero --feature counter-controls --entry initial-window`. `01-counter-zero.a11y.txt` contains `label 0`.
- **Increment count.** Click the `+` button via AT-SPI. Run `.agents/skills/verify-einfach-mail/scripts/control-einfach-mail.sh click --run-id <run-id> --element-index <plus-idx>`. `action.delivery` is `"background"` and the returned `treeText` changes `label 0` to `label 1`.
- **Proof increment.** Save the incremented state and screenshot. Run `.agents/skills/verify-einfach-mail/scripts/control-einfach-mail.sh capture --run-id <run-id> --name 02-counter-one --feature counter-controls --entry plus-button`. `02-counter-one.a11y.txt` shows `label 1`.
- **Decrement back to zero and negative.** Re-read `<minus-idx>` from fresh state and click `−` twice. Run `.agents/skills/verify-einfach-mail/scripts/control-einfach-mail.sh click --run-id <run-id> --element-index <minus-idx>` twice and verify `treeText` updates from `label 1` -> `label 0` -> `label -1`.

## Gotchas

- `click --element-index` reports `action.verification.state: "unverified"` (`accessibility_action_unasserted`); always verify the updated counter label in the returned or refreshed `treeText`.
- The decrement button uses Unicode minus `−` (`U+2212`, `button −`), so regex/substring lookups with ASCII `-` will miss it.
- Do not double-send the same click on suspicion before refreshing `state`, because a single click already mutates `count`.
