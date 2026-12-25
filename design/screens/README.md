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
  `mailComposerSelection` (text selected, with the format popup),
  `mailComposerToolbar` (Aa open, with the full toolbar),
  `mailComposerLink` (editing a link), `mailComposerMenu` (the text's
  right-click menu) and `mailComposerEmpty` (an empty new message, so no
  draft note and Save draft enabled). `mailComposerInline` is the writing
  state.
  `mailComposerReply` and `mailComposerReplyAll` are the same composer for a
  reply: who it goes to, the original subject, and one quiet line above the
  footer where the original will go. The original itself is not shown.
  `mailComposerReplyLong` says only its start is added, and
  `mailComposerReplyUnreadable` is a send stopped because the original could
  not be read. `mailCloseConfirm` is the question before the window closes
  over a message that is not saved.
  `mailLinkHover` (a body link's destination previewed in a frosted pill at
  the pane's bottom-left) and `mailLinksOpen` (the `Links` popover open after
  a click, with a long URL's row hovered and no status pill) and
  `readerWindow` (the open message popped out into a 960×760 window by the
  reading pane's Pop out), then `mailReaderPoppedOut` and
  `mailComposerPoppedOut`: the main window while the message or a draft is
  out, its right pane laid out like the empty reader with one line saying
  where it went. Both pop-out windows carry Dock back.
  `mailWorkspaceNoButtons` and `readerWindowNoButtons` show the main window and
  the reader pop-out on a desktop whose title bars have no buttons, such as
  Hyprland or Sway.
- `calendar.elyx`: `calendarWorkspace`, a work week with a primary-calendar
  invitation open in the details panel, and `calendarWorkspaceCollapsed`.
  Day and the 7-day Week are this work week grid with one or seven columns.
- `calendar-views.elyx`: the calendar's other layouts and states, built on
  `calendarWorkspace`. `calendarMonth` (January 2027 with multi-day bars,
  today, days of other months, two days with +2 more, and your own event open
  with Edit… and Delete…), `calendarMonthOverflow` (a day's +2 more opened
  into a frosted list), `calendarAgenda` (the work week as a list),
  `calendarEmpty` (an empty month in the agenda), `calendarSyncError` (the
  red sync banner over saved events), `calendarAllDayMore` (a day with four
  all-day events) and `calendarLoading` (the first load of an empty week).
- `calendar-events.elyx`: one event at a time. The details panel for
  `calendarEventRepeating`, `calendarEventReadOnly` (a Team calendar event)
  `calendarEventAnswered` (an accepted invitation) and
  `calendarEventCancelled` (an invitation the organizer cancelled). The event
  editor as
  `eventEditorNew`, `eventEditorSeries` (the whole weekly series, with the
  repeat rule), `eventEditorInvalid`, `eventEditorPending` (a create whose
  outcome is unknown) and `eventEditorLimited` (an account without reminders,
  online meetings or invitations) and `eventEditorDenied` (a create the
  server refused, with the notice to review calendar access). The questions: `calendarScopeChoice`
  (this occurrence or the series), `calendarDeleteConfirm`,
  `calendarSendInvites` and `calendarRespond` (Respond to invitation).
  `calendarEventCreated` shows the success toast after a save.
- `address-book.elyx`: `addressBookWorkspace` with read-only cached
  contacts, and `addressBookUnsupported` for an account without contact
  reads.
- `settings-accounts.elyx`: the Settings dialog over the dimmed Mail
  workspace on Accounts: `settingsAccounts` (no account connected, adding an
  Exchange Server account with the #705 form), `settingsAccountsConnected`
  (signed in with full access: the account with Sign out, Permissions and an
  empty signature).
- `settings-signed-in.elyx`: `settingsAccountsExchange` (an Exchange Server
  account that can only read, with the access note, while the signature is
  typed), `settingsPermissionReview` (Review pressed), the Permissions card
  while waiting (`permissionStepWaiting`) and after a failed review
  (`permissionStepFailed`), the signature near the limit, saved and too
  long, and `settingsSignOutConfirm` (Sign out asks first), with
  `settingsSignOutConfirmUnsaved` adding that the message being written is
  closed.
- `settings-account-problems.elyx`: `settingsSignInExpired`,
  `settingsSignInUnverified` (no Remove), `settingsRemovingSignIn`,
  `settingsConnecting` (with Cancel), `settingsConnectionFailed`,
  `settingsSignOutFailed`, `settingsSignOutBlocked` (an unresolved send),
  `settingsMissingKey`, the two Autodiscover approvals
  (`settingsApproveRedirect` and `settingsApproveServer`), and
  `settingsRemoveSignInConfirm` (Remove saved sign-in asks first).
- `settings-exchange.elyx`: the Exchange Server form with Advanced open
  (`settingsExchangeAdvanced`), an invalid mail server
  (`settingsExchangeInvalid`), a server Autodiscover could not find
  (`settingsExchangeNotFound`) and a sign-in the server refused
  (`settingsExchangeDenied`).
- `settings-preferences.elyx`: the same dialog on its other sections:
  `settingsAppearance` (System, Light and Dark window previews),
  `settingsNotifications` (Private, Sender and subject, Off) and
  `settingsExperimental` (the translucent navigation pane switch).
- `settings-updates.elyx` shows Settings on Updates. `settingsUpdates`
  shows the installed version, last check and automatic checks on.
  `settingsUpdatesChecking`, `settingsUpdatesUpToDate`,
  `settingsUpdatesAvailable` and `settingsUpdatesError` cover manual check
  states. `settingsUpdatesManaged` shows the installed version for a package
  or development build.
- `updates.elyx` shows the standalone 520×440 Update window.
  `updateAvailable` offers the new release, `updateDownloading` shows
  progress with Cancel, and `updateReadyToRestart` asks when to restart.
  `updateRestartBlockedWrite` waits for an active write, while
  `updateRestartConfirmDraft` asks before closing an unsaved message.
  `updateFailed` shows safe failure copy and retry. `mailUpdateRolledBack`
  shows the one-time dismissible rollback banner in Mail.
- `context-menus.elyx`: every right-click menu over the surface it opens
  from. `attachmentMenu` shows both attachment menus: a previewable file
  (Preview first) and a PDF (no Preview item). `recipientMenu` is a name on
  the reader's To, Cc or Bcc line with the Address Book's New mail and Copy
  email address. `recipientTooltip` shows the address tooltip on hover and
  on keyboard focus, and a person with no address.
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
