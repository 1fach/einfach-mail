# Blocks

Larger sections built from components. Panes are flush: no radius, no outer
shadow, a 1 px hairline on the edge they share with the next pane.

- `window-shell.elyx`: `appRail`, and `windowShell`, the frameless
  1440×900 window: the title bar over a `body` row that starts with the
  rail. Screens insert their panes after `body.rail`.
- `sidebar.elyx`: `glassSidebar` (primary action, account, an empty
  `sidebarBody`), `mailFolders` with a hue per built-in folder, and
  `mailSidebar`.
- `message-list.elyx`: a header strip of sidebar toggle, search and Sync,
  then Focused / Other and date-grouped rows with inline chips and
  attachment pills.
- `reading-pane.elyx`: a header strip of glass pill groups over the opaque
  reading surface; its Pop out pill opens the message in its own
  window. `readingPlaceholder` is the pane with nothing to show, laid out
  like the app's empty reader.
- `composer.elyx`: `composerPane`, the rich-text composer used inline in the
  reading pane's slot and in the popped-out compose window.
- `settings-dialog.elyx`: `settingsOverlay`, the scrim with the centered
  `settingsDialog` (a fixed 840×640 frame: section sidebar of `navItem` rows,
  then a pane with the close button and a `content` slot), plus the pieces
  its sections use: `insetGroup`, `preferenceRow`, `rowDivider`, `iconTile`,
  `toggleSwitch` / `onSwitch`, `radioMark` / `selectedRadio`, and
  `themeCard` / `selectedThemeCard` over `themeThumbnail` /
  `darkThemeThumbnail`. Screens insert the overlay over
  `shell.windowShell.body`. The dialog is the one floating surface here: it
  keeps a 16 px radius and a layered shadow.
