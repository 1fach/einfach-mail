# Blocks

Larger sections built from components.

- `window-shell.elyx`: `appRail`, and `windowShell`, the frameless
  1440×900 window: the title bar over a `body` row that starts with the
  rail. Screens insert their panes after `body.rail`.
- `sidebar.elyx`: `glassSidebar` (account, primary action, an empty
  `sidebarBody`), `mailFolders`, and `mailSidebar`.
- `message-list.elyx`: Inbox header with sync state, Focused / Other, and
  date-grouped three-line rows.
- `reading-pane.elyx`: glass command bar over the opaque reading card.
- `composer.elyx`: `composerPane`, the rich-text composer card used inline
  in the reading pane's slot and in the popped-out compose window.
