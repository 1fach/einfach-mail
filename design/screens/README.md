# Screens

App screens are 1440×900, in the Hybrid style: edge-to-edge neutral panes
split by hairlines, the app rail on the far left, a slim title bar with only
the window title and caption controls, and a 52 px header strip at the top of
each first content pane. Settings is a modal dialog over the workspace, not
a screen of its own.

- `mail.elyx`: `mailWorkspace`, `mailWorkspaceCollapsed` (sidebar hidden,
  wider reading pane), `mailComposerInline` (composer in the reading pane's
  slot), `mailComposerBcc` (the same composer with its Bcc row open),
  `composeWindow` (the composer popped out into a 960×760 window),
  `mailLinkHover` (a body link's destination previewed in a frosted pill at
  the pane's bottom-left) and `mailLinksOpen` (the `Links` popover open after
  a click, with a long URL's row hovered and no status pill) and
  `readerWindow` (the open message popped out into a 960×760 window by the
  reading pane's Pop out), then `mailReaderPoppedOut` and
  `mailComposerPoppedOut`: the main window while the message or a draft is
  out, its right pane laid out like the empty reader with one line saying
  where it went. Both pop-out windows carry Dock back.
- `calendar.elyx`: `calendarWorkspace`, a work week with a primary-calendar
  invitation open in the details panel, and `calendarWorkspaceCollapsed`.
- `address-book.elyx`: `addressBookWorkspace` with read-only cached
  contacts, and `addressBookUnsupported` for an account without contact
  reads.
- `settings-accounts.elyx`: the Settings dialog over the dimmed Mail
  workspace on Accounts: `settingsAccounts` (no account connected, adding an
  Exchange Server account with the #705 form) and `settingsAccountsConnected`
  (signed in, with Sign out).
- `settings-preferences.elyx`: the same dialog on its other sections:
  `settingsAppearance` (System, Light and Dark window previews),
  `settingsNotifications` (Private, Sender and subject, Off) and
  `settingsExperimental` (the translucent navigation pane switch).
- `context-menus.elyx`: every right-click menu over the surface it opens
  from. `attachmentMenu` shows both attachment menus: a previewable file
  (Preview first) and a PDF (no Preview item).
- `attachment-viewer.elyx`: the attachment viewer over the dimmed Mail
  workspace: `attachmentViewerImage` (a PNG in the Quick Look overlay),
  `attachmentViewerPopout` (the same preview in its own 960×740 window),
  `attachmentViewerMarkdown`, `attachmentViewerCode` (YAML in the read-only
  editor), `attachmentViewerCsv` (a parsed table),
  `attachmentViewerUnsupported` (a PDF on the download-only card),
  `attachmentViewerLoading` and `attachmentViewerMismatch` (a `.png` whose
  bytes are not a PNG).
- `feedback-states.elyx`: `feedbackCatalog` (every status pill, both
  persistent banners and the in-place loader), `mailFeedbackToast` (a
  Folder moved pill bottom-center over Mail) and `mailFeedbackRecovery`
  (an uncertain send: the amber recovery banner pinned at the top of the
  reading pane, with Reply, Reply all and Forward disabled).
- `composer-editor-options.elyx`: three proposals for the composer's text
  editor, none with a Plain text / Rich text switch. A is a selection popup
  (`optionAWriting`, `optionAFormatting`). B is a toolbar floating inside the
  page (`optionBWriting`, `optionBFormatting`). C has both, with the toolbar
  behind Aa (`optionCWriting`, `optionCFormatting`, `optionCToolbar`). C is
  also drawn as `recommendedEmpty`, `recommendedLink`, `recommendedMenu` and
  `recommendedWindow`. Not chosen yet, so the other screens keep today's
  format row.
- `overview.elyx`: the four destinations linked from the app rail (the
  Settings dialog's × leads back to Mail), the inline
  composer linked to the popped-out window by Pop out and Dock back, the
  reading pane linked to the popped-out reader by Pop out and Dock back, and the
  two message link states.

Two rules hold on every screen. Well-known actions are icon-only, with the
label as tooltip and accessible name recorded in `doc:`. Each fact appears
once, and constraints the user cannot act on live in `doc:` callouts outside
the window, never as status text inside it. `../CRITIQUE.md` lists both.

`calendar.elyx` is data: an event's `top` is
`13 + (start hour − 8) × 64` px and its height is `duration × 64 − 3` px.
