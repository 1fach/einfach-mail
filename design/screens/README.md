# Screens

App screens are 1440×900.

- `mail.elyx`: `mailWorkspace`, `mailWorkspaceCollapsed` (sidebar hidden,
  wider reading pane), `mailComposerInline` (composer in the reading pane's
  slot), `composeWindow` (the composer popped out into a 960×760 window),
  `mailLinkHover` (a body link's destination previewed at the card's
  bottom-left) and `mailLinksMenu` (the Links menu open, one row hovered).
- `calendar.elyx`: `calendarWorkspace`, a work week with a primary-calendar
  invitation open in the details panel, and `calendarWorkspaceCollapsed`.
- `address-book.elyx`: `addressBookWorkspace` with read-only cached
  contacts, and `addressBookUnsupported` for an account without contact
  reads.
- `settings-accounts.elyx`: `settingsAccounts`, adding an Exchange Server
  account with the simplified #705 form.
- `context-menus.elyx`: every right-click menu over the surface it opens
  from.
- `overview.elyx`: the four destinations linked from the app rail, and the
  inline composer linked to the popped-out window by Pop out and Dock back,
  and the two message link states.

`calendar.elyx` is data: an event's `top` is
`13 + (start hour − 8) × 64` px and its height is `duration × 64 − 3` px.
