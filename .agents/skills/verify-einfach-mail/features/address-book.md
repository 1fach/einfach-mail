# Address book

The Address Book is a read-only destination that lists the account's cached contacts A to Z, filters them on the device by name or address, and shows a contact's addresses with `New mail` and `Copy address`. An account that cannot read contacts, such as Exchange Server, sees an explanation instead.

## Sub-features

- `contacts-list` shows the sorted contacts under letter headers, a `+N` badge on a contact with more than one address, and `All contacts` with the total count in the sidebar.
- `contacts-jump` jumps to a letter from the `Jump to` index. Letters with no contact are disabled.
- `contacts-search` filters live by display name or any address, ignoring case, and clears with `Clear search`, `Escape` or `All contacts`.
- `contacts-detail` shows the name, `New mail`, and every address in provider order with a `Primary` pill and an icon-only `Copy address`.
- `contacts-menu` opens on a right click with `New mail` (left out without send access) and `Copy email address`, with no edit or delete.
- `contacts-compose` hands `New mail` to Mail, which opens its inline composer addressed to the contact.
- `contacts-unsupported` explains that the account has no contacts and shows no count or index.

## How to get to it (user POV)

- Click `Address Book` in the app rail, or press `Ctrl+3`.
- Pick a contact in the list, or a letter under `Jump to`, or type in `Search contacts`.
- Click `New mail` in the contact, or right-click a contact row and choose `New mail`.
- In a narrow window the list and the contact take turns, and `Back to contacts` returns to the list.

## Driving it with control-einfach-mail

Preconditions:

- Launch with contacts: `.agents/skills/verify-einfach-mail/scripts/control-einfach-mail.sh launch --run-id <run-id> --preview full-access --destination address-book`. The preview seeds `Claire Example`, `David Example`, `Elena Example` (two addresses) and `Finance Team`.
- Verify health with `.agents/skills/verify-einfach-mail/scripts/control-einfach-mail.sh doctor --run-id <run-id>`.

- **Capture the list.** Run `... capture --run-id <run-id> --name 01-address-book --feature contacts-list --entry nav-address-book`. Confirm `Search contacts`, `All contacts`, the `Jump to` letters and the four contacts in `01-address-book.snapshot.txt`.
- **Pick a contact.** Run `... ui --run-id <run-id> press key=preview-contact-elena --settle`. The diff shows `elena@example.test`, `elena.alt@example.test`, `Primary` and two `Copy address` buttons.
- **Jump to a letter.** Run `... ui --run-id <run-id> press key=contacts-jump-F --settle`. The `Finance Team` row becomes selected. `key=contacts-jump-Q` is disabled.
- **Search.** Run `... ui --run-id <run-id> fill key=contacts-search-field alt --settle` and see only `Elena Example` remain, matched by her second address, with only the letter `E` still enabled. Press `key=contacts-search-clear` to clear it.
- **Open a message to the contact.** Run `... ui --run-id <run-id> press key=contact-new-mail --settle`. The destination changes to `Mail` and the inline composer opens with the contact's address in `To`. Capture it with `--name 02-compose --feature contacts-compose --entry contact-new-mail`.
- **Unsupported account.** Launch `--preview standard --destination address-book` with a new run ID and capture `Contacts aren't available for this account` with `--feature contacts-unsupported --entry nav-address-book`. `All contacts` shows no count and the jump index is absent.
- **Clean shutdown.** Run `.agents/skills/verify-einfach-mail/scripts/control-einfach-mail.sh cleanup --run-id <run-id>` and verify `"windowStateSavedBeforeCleanup": true`.

## Gotchas

- `... ui` above stands for `.agents/skills/verify-einfach-mail/scripts/control-einfach-mail.sh ui --run-id <run-id>`.
- A preview follows the system theme. For a Light capture on a dark desktop, launch with `EINFACH_MAIL_UI_PREVIEW_APPEARANCE=light` in the environment, or `dark` for Dark.
- The preview data is the only data: it is read from the cache, so there is no Sync button here and nothing refreshes while the pane is open.
- The preview has no `Q` or `Y` contact, so `Jump to Q` and `Jump to Y` stay disabled.
- Right-click menus cannot be opened through the automation socket. Cover them with the headless tests in `internal/ui/contacts`.
- Copying uses the system clipboard, which a preview run does not read back. The `Email address copied` pill is the observable result.
