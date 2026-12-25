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
  attachment pills. `readOnlyMessageList` adds the Read-only badge.
- `reading-pane.elyx`: a header strip of glass pill groups over the opaque
  reading surface; its Pop out pill opens the message in its own
  window. `readingPlaceholder` is the pane with nothing to show, laid out
  like the app's empty reader. `classifiedReadingPane` names the message's
  view beside the subject. Under the sender, a `recipientLine` each for To
  and Cc, and Bcc on mail the user sent (`sentReadingPane`). A line with no
  one on it is left out. A long list shows three names and "and 12 more"
  (`collapsedRecipientsPane`). Opened, it wraps and ends with Show less
  (`openRecipientsPane`), and past six lines it scrolls inside the header
  (`scrolledRecipientsPane`). Each name is a `recipient`, with
  `hoveredRecipient` and `focusedRecipient`. `addressTooltip` shows its real
  address. The pop-out reuses the pane, so it shows the same lines.
- `composer.elyx`: `composerPane`, the composer used inline in the reading
  pane's slot and in the popped-out compose window. Its Bcc row is hidden
  until the Bcc button on the Cc row opens it. The text page (`editor`)
  starts right under Subject, with no format row. It holds three hidden
  layers that screens turn on: `selectionPopup` (character formats and
  Link), `formatToolbar` (every format, opened by Aa in the footer) and
  `linkEditor`. The file also exports `formatTool` / `activeFormatTool`,
  `formatButton` / `activeFormatButton` (Aa), `textCaret` and
  `composerMenu`, the right-click menu of the text.
- `settings-dialog.elyx`: `settingsOverlay`, the scrim with the centered
  `settingsDialog`. The 840×640 dialog has a sidebar of `navItem` rows for
  Accounts, Appearance, Notifications, Updates and Experimental, beside a
  pane with the close button and a `content` slot. The block also provides `insetGroup`, `preferenceRow`, `rowDivider`, `iconTile`,
  `toggleSwitch` / `onSwitch`, `radioMark` / `selectedRadio`, and
  `themeCard` / `selectedThemeCard` over `themeThumbnail` /
  `darkThemeThumbnail`. Screens insert the overlay over
  `shell.windowShell.body`. The dialog is the one floating surface here: it
  keeps a 16 px radius and a layered shadow.
- `attachment-viewer.elyx`: the in-app attachment viewer. `viewerHeader` is
  its 52 px strip (file tile and name, a middle slot for format controls,
  then the pager, Save as…, Pop out and ×); `imageZoomControls` fills the
  middle slot for images; `imageStage` holds a decoded image (a synthetic
  chart); `unsupportedFallback` is the calm download-only card.
  `attachmentViewer` is the header over a `viewport` slot with no chrome,
  `attachmentViewerDialog` wraps it in frosted glass at 1120×740, and
  `attachmentViewerOverlay` is the scrim that screens place below the
  44 px title bar.
- `event-editor.elyx`: `eventEditor`, the event editor as a frosted 640 px
  dialog laid out like the composer: a header strip, 44 px `editorRow`s with
  a 120 px label column, and a footer with Delete…, the attendee email note,
  Cancel and the commitment. Screens hide the rows an event or account does
  not offer and turn on `scopeNote`, `pendingBlock`, `validationRow` and the
  repeat rule rows (`everyRow`, `daysRow` of `dayToggle`s, `repeatEndsRow`,
  `repeatSummaryRow`). `responseDialog` is Respond to invitation on the same
  rows. `alertDialog` is the short question before a write, and
  `editorOverlay` is the scrim that centers any of them over the window.
- `event-details.elyx`: `eventDetails`, the details panel for every kind of
  event: one `factRow` per fact (when, repeat, reminder, online meeting,
  cancelled, organizer, your response), `attendeeLine`s, and an action bar
  pinned at the bottom with Edit… and Delete…, the three answers, or a note.
- `account-settings.elyx`: the pieces of Settings › Accounts. `accountCard`
  (avatar, name, provider badge, address and Sign out, with optional notice
  and access rows), `permissionsCard` (Review, then
  the disclosure, the waiting row or a failure), `signatureEditor`,
  `microsoftCard`, `exchangeCard`, `restoreCard`
  (a saved sign-in that could not be restored), `cardNotice` with
  `warningNotice` and `progressNotice`, `cardNote`, `cardActions`,
  `quietPill` / `dangerPill`, a drawn `spinner`, and `confirmDialog` on its
  own `confirmOverlay`, with `removeConfirmOverlay` for Sign out, Remove
  saved sign-in and closing the window over an unsaved message.
- `update-window.elyx` contains `updateWindow`, the 520×440 standalone
  window with Hybrid title bar, a scrollable plain-text release notes inset,
  an inline notice slot and footer actions. It also exports `progressBar`
  for download progress and `updatesGroup` for the installed version,
  manual checks and automatic-check preference in Settings.
