# Phase 1 critique, the Phase 1.5 redesign and the Hybrid restyle (#709)

Phase 1 set a calm look: frosted panes on a neutral backdrop, one opaque card
for reading. It still drew no window chrome of its own, buried navigation at
the bottom of the sidebar, and repeated some app invariants inaccurately.
Phase 1.5 keeps the palette and the glass-over-backdrop idea. It changes the
chrome, the navigation and the density, and it adds the Address Book and the
context menus.

## Hybrid restyle

Phase 1.5 still read as floating WinUI cards: cool slate-blue glass panes
held 8 px apart on a gradient, text buttons in every toolbar, and status
captions repeating what the screen already showed. The Hybrid restyle takes
its structure from the second reference (edge-to-edge graphite, a leftmost
icon rail, colorful folder icons, icon-first chrome) and its depth from the
first (translucent glass pill groups). Where it supersedes a Phase 1.5 row
below, this table wins.

| Area | Hybrid |
| --- | --- |
| Palette | Pure neutral surfaces in `tokens/colors*.elyx`. Dark steps from the chrome (`#111214`) through the sidebar (`#18191c`), list (`#1a1b1e`) and reading pane (`#1f2125`) to raised pills (`#272a2f`); light runs from `#eceef1` chrome through the `#f5f6f8` sidebar to white. One accent, `#1f6be0`, carries white text at 4.9:1 or better in both appearances; `accent-text` is the link and count ink. Text stays AA; control outlines, icons and focus reach 3:1. |
| Layout | Panes sit edge to edge, split by 1 px hairlines, with no gutters inside the window. The title bar and the rail share the darkest surface, so they frame the panes as one L. |
| Title bar | Only the window title and Minimize / Maximize / Close, the same on Linux, macOS and Windows. Search and the sidebar toggle moved into the panes. There is no browser-style tab bar. |
| Header strips | Every first content pane starts with a 52 px strip: `[sidebar toggle] [Search mail] [Sync]` over the message list, `[toggle] [Search contacts]` over the contact list, `[toggle] Today [‹ ›] range … [Grid / Agenda] [Sync]` in Calendar. Settings is a dialog, not a pane, so it has no strip. There is no folder title row: the selected sidebar row names the folder, and the title bar says `Mail · Inbox` only while the sidebar is hidden. |
| Rail | The selected destination is a solid accent rounded square with a white glyph. Mail's badge is a quiet dot; the unread number lives only on the Inbox row. |
| Folder hues | Inbox blue, Drafts magenta, Sent Items sky, Archive indigo, Junk Email amber, Deleted Items coral, custom folders neutral (`folder-*` tokens, 3:1 or better on the sidebar in both appearances). Settings sections reuse them: Accounts blue, Appearance amber, Notifications coral, Experimental indigo. |
| Glass pills | `components/button.elyx#pillGroup` is a translucent, blurred capsule of icon buttons split by hairlines, with a soft drop shadow and a 1 px inner highlight. The reading pane groups `[Reply, Reply all, Forward]`, `[Archive, Flag, Mark unread]`, `[Junk, Delete, Move]`, `[Pop out]` and `[More]`; Calendar groups previous / next; the composer's Pop out / Dock back uses the same capsule. Popovers, menus and the link preview keep frosted glass. The composer's format popup, link field and toolbar are solid, because the app cannot blur behind them. |
| Message rows | Unread dot, 32 px avatar, then an optional fourth line of tinted category chips (`Planning`, `Reports`) and compact attachment pills (`Q4-plan.pdf`). A row with a pill drops the paperclip mark, which would say the same thing. |
| Settings | A modal dialog over the dimmed workspace, not a destination page. It opens centered at a fixed 840×640 on every section, moves by its header strip and resizes from its edges. A 200 px section sidebar (Accounts blue, Appearance amber, Notifications coral, Experimental indigo) sits beside the section pane; × at the top right, Esc, or a click on the scrim closes it. Preferences sit in 12 px glass inset groups with 1 px row dividers and right-aligned native controls. See Settings dialog below. |

### Settings dialog

The Hybrid restyle drew Settings as a full-window page: a settings sidebar
beside a pane that held one form. Appearance, Notifications and Experimental
each hold one real setting today, so most of that page was empty, and
opening Settings swapped the whole workspace out. The dialog keeps the
workspace in view behind a scrim and opens over the window, as native
settings windows do, and the rail's Settings button stays highlighted
underneath. The section sidebar stays inside the dialog: four sections read
faster as a list than as tabs, and the 640 px pane still gives Accounts the
full width for the #705 Exchange Server form. The size is fixed for every
section, so the dialog does not jump when a section changes; the user can
move and resize it.

The pane shows only settings the app has: Accounts (Microsoft 365 sign-in,
the Exchange Server form, or the signed-in account with Sign out, the
Permissions card and the email signature), Appearance (System, Light or
Dark, drawn as window previews), New mail notifications (Private, Sender and
subject, Off) and the experimental translucent navigation pane switch. The
Exchange form puts Auth scheme on its own row, with Basic first and selected
as the default, as in the app. Rules the user cannot act on, such as one
active account at a time, the lock-screen privacy of Private, and the X11
compositor caveat, live in `doc:` callouts.

### Account states

Accounts has more states than the first design drew: sign-in in progress,
failures, a saved sign-in that cannot be restored, sign-out problems, the
Autodiscover approvals and the signature
(`screens/settings-signed-in.elyx`, `screens/settings-account-problems.elyx`,
`screens/settings-exchange.elyx`, pieces in `blocks/account-settings.elyx`).

| Area | Rule |
| --- | --- |
| Status | A message sits in the card it is about, as one line with a tone glyph: under the account, in the Microsoft 365 card, in the Permissions card, or above Cancel and Connect in the Exchange form. There is no banner above the cards. Text stays primary at 4.5:1. Only the glyph carries the tone. |
| Work in progress | The control that started it shows a ring and its Cancel. Microsoft 365 sign-in keeps its card with "Connecting to account…" and Cancel. A permission review shows "Waiting for Microsoft in your browser…" and Cancel in the Permissions card. |
| Saved sign-in | One card holds the reason, Remove saved sign-in in red text and Retry. When the app cannot tell whose sign-in it is, Remove stays hidden. |
| Removing data | Sign out and Remove saved sign-in ask first. The question names what leaves this device: the saved sign-in, the local mail and calendar, and the signature. The action is red and Cancel has focus. The question replaces the permanent warning row under the account and the last sentence of the signature help. When an unresolved send blocks signing out, the account card says why and no dialog opens. |
| Safety text | Every other safety message the app has stays, including "Autodiscover will contact … first." under Mail server. Approval dialogs set the host in semibold so a lookalike stands out. |
| Signature | A heading, one help line, the text field as the only box, and a normal-width Save at the right. One status line under the field says Saved, the error, or the count from 900 of 1,000 characters. The help text is shorter than the app's and keeps its facts. |
| Short labels | Review, Retry, Cancel and Save, with the app's longer names kept as accessible names. |

The "Requested access" card goes. Microsoft shows what sign-in asks for on
its own consent page, so the card said it twice.

### Feedback tiers

Feedback comes in three tiers, chosen by how long the state lasts and
whether the user must act (`components/feedback.elyx`):

1. **Status pill.** A frosted glass capsule centered 24 px above the
   window's bottom edge, clear of the reading pane's bottom-left link pill.
   Loading shows a spinner and a short verb with no ×. Success shows a check,
   a short result, at most one real follow-up such as `Show in folder`
   (never a fake Undo) and ×, and dismisses itself after a few seconds. A
   definite error shows a red glyph, a short message and ×; only safe reads
   may offer a retry, never writes. One pill at a time.
2. **Persistent banner.** A slim tinted bar pinned at the top of the affected
   pane, built on the reading pane's info bar: amber for an uncertain write,
   red for sign-in or permission trouble. One line where it fits, one
   resolving action (`Check Sent Items`, `Review permissions…`), no ×, no
   timeout. It stays while writes are blocked or auth needs attention, and the
   blocked actions show disabled. This is the write-safety rule: an uncertain
   send is never retried, and the banner clears only once the user confirms or
   the server reconciles it.
3. **In-place loading.** A quiet spinner and `Loading message…` where the
   content will appear, alongside the spinning Sync glyph; no pill.

### Icon-first rule

Well-known actions are icons, each with its label as tooltip and accessible
name, recorded in the layer's `doc:`: Reply, Reply all, Forward, Archive,
Flag, Mark unread, Junk, Delete, Move, More, Sync, the sidebar toggle, Pop out
and Dock back, Copy address, Grid / Agenda, and previous / next. Text stays
only on commitments and on safety or state controls whose meaning an icon
cannot carry: `New mail`, `New event`, `Send`, `Discard`, `Save draft`,
`Accept`, `Tentative`, `Decline`, `Load HTML`, `Links`, `Connect`, `Sign in`,
`Cancel` and `Today`.

### No duplicate or boilerplate text

Each fact appears once per screen. Constraints the user cannot act on go in
`doc:` callouts outside the window, not in the app. Removed: the list folder
title, the `All contacts` list title, the `Sync` label, `3 email addresses`,
`4 attendees`, `Contacts are read-only here. They sync from your Microsoft 365
account.`, `Einfach Mail keeps one account active at a time.`, `Add one to
start syncing`, the Microsoft 365 and Exchange sentences about the system browser and
Autodiscover, `On-premises Exchange`, the `EWS endpoint override` hint, the
rail's unread number, the `0` beside `All contacts` when contacts are
unsupported, and the pop-out window's title (the composer header already says
`New message`).

### Message links

`Links` opens a frosted popover under the button with each distinct
destination in body order: the host in semibold above the path, which is cut
in the middle (`mailLinksOpen`). The sample message now has four links, one of
them a very long report URL. The bottom-left status pill appears only while a
body link is hovered or keyboard-focused (`mailLinkHover`), never while the
popover is open, because the hovered row already shows the destination. The
brief asked for the pill in the open state too; the owner dropped it there so
the same URL never shows twice.

### Attachment viewer

Attachments could only be saved or opened in another app, so checking a
chart or a config file meant writing it to disk first. The viewer previews
it in the app instead, in pure Go (`CGO_ENABLED=0`) with no web view and no
temp file (`screens/attachment-viewer.elyx`, `blocks/attachment-viewer.elyx`).

| Area | Rule |
| --- | --- |
| Quick Look first | A click on an attachment chip, or Preview in its menu, opens a 1120×740 frosted dialog (the Settings dialog glass, radius and shadow) over a scrim that starts below the 44 px title bar. Window drag and Minimize / Maximize / Close stay one click away. The header moves it, the edges resize it, and Esc, the scrim or × close it. |
| Pop out | `Pop out` moves the decoded preview into a 960×740 frameless window with caption controls only, without fetching it again, so it can sit beside the inline composer. There it flips to `Dock back` and the dialog × goes away. |
| Cycling | With two or more attachments a `‹ 1 / 4 ›` pager pill (and ← / →) steps through them. Stepping onto a file the app does not preview keeps the viewer open on its download-only card. With one attachment there is no pager. |
| Header | The 52 px strip is icon-first: a 28 px type-tinted tile, the file name and a muted size line on the left. The middle holds only that format's controls: zoom, Actual size / Fit and Rotate for images, Rendered / Source for Markdown, Table / Source for CSV, Find for text. Then the pager, `Save as…`, Pop out and ×. Loading, fallback and mismatch states leave the middle empty. |
| Formats | Raster images (PNG, JPEG, GIF, WebP, BMP) through `ui.Image`, text and code in the read-only editor, Markdown through `ui/markdown` with HTML off and no image loading, CSV and TSV through `encoding/csv` into `ui.Table`. Everything else, PDF included, gets the calm download-only card, and no bytes are fetched until `Save as…`. PDF is left out on purpose: no CGO PDF library and no bundled web view to patch. |
| Fail closed | After the fetch the bytes are checked against the claimed type (magic bytes, UTF-8, no NUL). A mismatch drops the bytes at once and shows a warning card with `Save as…` only. Save as… still runs the open policy on the server name and the chosen name. |
| Type tints | Image blue (`info`), Markdown violet (`calendar-team`), code amber (`calendar-deadlines`), CSV green (`success`), PDF and other files red (`danger`), on the chip, the header tile and the fallback card. |

## Findings and what changed

| Area | Phase 1 | Phase 1.5 |
| --- | --- | --- |
| Title bar | None: the OS frame differed on Linux, macOS and Windows, and the top 8 px inset was dead space. | One integrated 44 px translucent bar (`components/titlebar.elyx`): the sidebar toggle centred over the rail column, the destination title on the sidebar's content edge, a contextual centre slot, and monochrome Minimize / Maximize / Close at the top right. Close alone turns red on hover. Every platform draws the same bar. |
| Navigation | Mail / Calendar / Settings tabs sat at the bottom of the folder sidebar, about 800 px from the content they switch, and took up the sidebar's own height. | A 56 px glass app rail on the far left (`blocks/window-shell.elyx`): Mail, Calendar and Address Book at the top, Settings anchored at the bottom. The active item has an accent pill and an edge indicator. Mail carries the Inbox unread badge, which is hidden when no account is connected. |
| Space | The sidebar was always on, so the reading pane and the week grid could not grow. | The secondary sidebar collapses from the title bar toggle. Collapsed, mail gives the 256 px to the reading pane and the calendar grid reflows: columns are 20% wide and events stretch between insets. |
| Search | A pill inside the message list took a row above the first message. | Search moved to the title bar centre with the real `Ctrl+F` hint (Cmd+F on macOS; the app's only key binding). The list starts a row higher. |
| Triage density | Two lines per message: subject and snippet shared one line, so previews cut off after about 25 characters. | Three lines (sender and time, subject, preview) at about the same row height, with 32 px avatars. The list adds an "Earlier this week" group. |
| Hierarchy | Folder title, sync state and unread count were spread over three places. | Each fact appears once per screen. The unread count sits on the sidebar row and the rail badge, so the list header is just `Inbox` with Sync beside it, and the Address Book list header is just `All contacts`. |
| Calendar legibility | 68 px stacked day headers, 72 px hours, and a clipped grid (8 AM to 6 PM did not fit). | Inline `Mon 11` headers (48 px), 64 px hours and a 32 px all-day row, so 8 AM to 6 PM fits. A sync button joins the toolbar. |
| Calendar truth | The open event sat on the secondary Team calendar yet offered Accept / Tentative / Decline. The app answers invitations only on the primary calendar (`responder.go`). | The open event is a primary-calendar invitation. The calendar list shows a visibility checkbox per calendar, marks secondary calendars `Read-only`, and includes one hidden calendar. |
| Composer | A modal over a dimmed, blurred workspace hid the mail being answered. | The composer opens inline in the reading pane's slot (`mailComposerInline`). `Pop out` moves it into its own window with the same title bar (`composeWindow`), and `Dock back` returns it. It adds `From` and `Cc`, and `Discard` replaces Cancel. |
| Glass depth | Every pane used the same rim and shadow, and the window had no edge. | Three layers: the window (12 px radius, hairline edge), the glass rail, sidebar, list and toolbars, then opaque cards for reading, composing and contact details. Menus float above all of them with a stronger two-part shadow. |
| Contrast | Inputs and the search field had 15% hairline borders, about 1.3:1. | A new `control-border` token: `#7d8592` in light (3.7:1 on white) and `#737a87` in dark (3.8 to 4.3:1 on graphite). Focus stays on the accent at 5.7:1 or higher. Text pairs are unchanged and stay AA. |
| Switches | One square-cornered segmented control served every choice, including Focused / Other, and its white thumb almost vanished in dark mode. | Choices that change how content is drawn (calendar period, the Exchange auth scheme) use a pill track with a raised pill thumb on a new `segment-thumb` token, lighter than the track in both themes. Focused / Other filters the list, so it is a pair of underline tabs. The calendar's Grid / Agenda toggle is icon-only, with a tooltip and accessible name per segment. |
| Typography | The type ramp was sound. | Unchanged: Adwaita Sans with weight, not size, for emphasis. Display names use 24 px, panes 20 px and captions 12 px. |

## New surfaces

- **Address Book** (`screens/address-book.elyx`) shows only what
  `internal/domain/mail/contact.go` caches: a display name, which may be
  empty, and 1 to 16 addresses in provider order, at most 2,000 contacts,
  read through `MailActionReadContacts`. It has a sidebar summary with an A–Z
  jump index, a searchable list in which a nameless contact falls back to its
  address, and a detail pane with `New mail` and an icon-only
  Copy address per address. There is no create, edit or delete. `addressBookUnsupported`
  shows an Exchange Server account, which has no contact read capability.
- **Context menus** (`components/context-menu.elyx`,
  `screens/context-menus.elyx`): a frosted panel with icon, label and
  shortcut slots, plus hover, disabled and destructive rows.
- **Message links** (`components/link-preview.elyx`, `mailLinkHover`,
  `mailLinksOpen`): body links are underlined in the accent ink. Hovering or
  focusing one shows its destination at the reading card's bottom-left, like
  a browser's status line. The host stays whole and emphasized so a lookalike
  domain stands out, and a long path is cut in the middle so its last segment
  stays readable. `Links` opens a menu with each distinct destination in body
  order, host above path. It keeps the app's rules (`body.go`,
  `email_html.go`): only `https` links with a host and `mailto` addresses, at
  most 100, then a disabled "Additional links omitted.", and choosing one opens
  the system browser.

## Composer editor

The format row is gone. It held a Plain text / Rich text switch and a bar of
nine buttons between Subject and the text, so the text read as one more form
field. Now the text starts right under Subject and tools stay out of the way
until they are wanted. Option C of three was chosen. A (popup only) and B
(toolbar always on) are in the git history.

- **Page.** A 600 px text column (about 75 characters) at 15 px on a 1.6
  line height, 12 px between paragraphs. Links are underlined in the accent
  ink, quotes have a 3 px rule and muted text. The 64 px bottom padding lets
  the last line scroll above the toolbar.
- **Popup.** A finished selection, by pointer or Shift+arrows, shows a small
  popup with Bold, Italic, Underline, Strikethrough, Code and Link. It never
  shows while dragging. Typing, Esc, a click away or an empty selection
  hides it. It sits 8 px outside the selection: below its end when selecting
  forward, above its start when selecting backward. It flips where that side
  has no room and stays inside the editor. The editor reports only the
  caret's box, so it never centers on the whole selection.
- **Aa.** Aa in the footer opens the full toolbar: character formats,
  Heading, lists, Quote, Link. It floats 12 px above the page bottom,
  centered on the text column. It starts closed in every new message. While
  it is open the popup stays away, so no tool shows twice.
- **Typing.** `- `, `1. ` and `> ` at the start of a line make a bulleted
  list, a numbered list and a quote, and `# ` a heading. Ctrl+B, I, U and K
  work everywhere.
- **Plain text.** There is no format switch. A message with no formatting is
  sent as plain text. Send as plain text in the right-click menu turns
  formatting off for one message. Then the popup, the toolbar and Aa go away.
- **Drafts.** Drafts keep their formatting (#746), so formatting never blocks
  Save draft. With a file attached the footer says "Remove attachments to
  save a draft." and Save draft is off. With no file there is no note.

## Calendar views and the event editor

`calendar.elyx` drew only the work week with an open invitation.
`calendar-views.elyx` and `calendar-events.elyx` add every other layout,
event and question the app has (`internal/ui/calendar`), on the same tokens,
chips and pills. They show nothing the app lacks and leave out none of its
safety messages.

| Area | Rule |
| --- | --- |
| Month | Only the weeks the month needs. A day shows three events, or two and `+N more`. Days of other months are shaded and have no menu. Today's number sits in the accent circle. The open event keeps its soft fill and gets a 1.5 px border in its calendar's color, on a bar too. It has no shadow, which would gray the small chip. |
| Multi-day events | One bar across the days it covers, in the first row of each day, cut at the week's edge. Today the app draws one chip per day. Phase 2 should draw the bar. |
| Week all-day row | Up to three all-day events a day. With more it shows two and `+N more`, which opens the day's all-day list. |
| Overflow list | `+N more` opens a frosted list of the whole day: dot, title and start time. A click selects the event and opens it in the panel. |
| Agenda | One list per period, grouped by day under a caption, today's in accent ink. A row is the calendar dot, the time, then the title over its location. The selected row has the selection wash. |
| Empty and failed periods | An empty agenda says why it is empty in the middle of the pane. The grid shows no message, except a spinner and "Loading events…" at its top while a first load runs. The Sync icon spins meanwhile. Sync trouble is a red banner at the top of the calendar, with no × and no timeout, over the saved events. |
| Details panel | One icon row per fact: when, repeat, reminder, online meeting, organizer, your answer. Location is a quiet line under the title, because the icon set has no pin. The action bar at the bottom holds Edit… and Delete…, the three answers, or the reason nothing can change. An answered invitation states the answer once and keeps all three answers as plain buttons. The organizer is named once, so the attendee list leaves them out. A cancelled invitation says so in red and has no action bar. |
| Event editor | A frosted dialog laid out like the composer: header strip, 44 px rows with a 120 px label column and hairlines, a footer with the commitments. Rows: Title, All day, Starts, Ends with the zone, Repeat with its rule rows, Reminder, Online meeting, Attendees. Every value is plain text, like the composer's fields: a soft wash on hover and the focus ring on keyboard focus (`quietField`). A choice from a list keeps a small caret. Weekdays stay pills. Attendees are recipient chips. Type and Enter adds one, the pill switch picks Required or Optional, and a room keeps no ×. The email note sits in the footer like the composer's draft note. There is no Location or notes row. Issues #762 and #761 track them. |
| Editor states | The scope note sits in a tinted strip under the header. A validation message turns its value and label red and sits under it. A create whose outcome is unknown hides the fields, keeps the saved draft, and offers only Check event status. An account without a capability says so in place of that row's control. A write the server refused shows its error and a notice to review calendar access. |
| Toasts | A saved create, change, delete or answer, and a sync you asked for, end in one success toast at the bottom center. It has no Undo. |
| Questions | Short frosted alerts with the confirming answer last: This occurrence or Entire series, the delete confirmation with a red Delete, and Send invitations or Send updates. Respond to invitation reuses the editor's rows. |

Decisions:

- The editor is a centered dialog, as the app has it. The composer opens in a
  pane, but an event has no pane of its own to replace.
- Dialog titles are short: New event and Edit event, not New calendar event
  and Edit calendar event.
- Month chips show only the title, like the app. The overflow list adds the
  start time.
- The details panel shows no notes until the app loads them (#761).

## Context menu specification

Only the composer's text menu shows shortcut hints, because its commands
are the editor's own keys. No other menu item has a key binding today.
A destructive item is red, comes last in its group, and always opens a
confirmation.

| Surface | Items, in order (`—` is a separator) | Destructive | App rules |
| --- | --- | --- | --- |
| Ordinary folder | Rename… · Move… · Mark all as read — Empty folder… · Delete folder… — New folder… | Delete folder… | Delete moves the folder and its subfolders to Deleted Items after confirmation. |
| Well-known folder other than Deleted Items | Mark all as read — Empty folder… — New folder… | — | Well-known folders cannot be renamed, moved or deleted. |
| Deleted Items | Mark all as read — Empty Deleted Items… — New folder… | Empty Deleted Items… | Permanent; confirmed by "Empty Deleted Items permanently?". |
| Folder inside Deleted Items | Rename… · Move… · Mark all as read — Empty folder… — New folder… | — | No Delete folder… there. |
| Message row | Reply · Reply all · Forward — Mark as unread · Flag · Categories… · Move to Other — Archive · Move to… · Copy to… · Mark as junk — Delete | Delete | Labels follow state: Mark as read, Complete flag, Move to Focused. |
| Attachment chip | Preview — Save as… · Open… · Show in folder | — | Preview appears only for a type the viewer draws (image, text, Markdown, CSV) and is left out, not disabled, for anything else. Open… appears only when the open policy allows the file's name and saved extension, and it confirms first. Blocked types keep Save as… and Show in folder. |
| Own event, primary calendar | Open details · Edit event… — Delete event… | Delete event… | Needs write capability; a repeating event asks whether to change this occurrence or the series. |
| Invitation, primary calendar | Open details — Accept · Tentative · Decline | — | Answered once, never edited or deleted. |
| Event on a secondary calendar | Open details | — | Read-only here. |
| Empty time slot | New event… · New all-day event… — Go to Today · Sync calendars | — | New events go to the primary calendar. |
| Address Book contact | New mail · Copy email address | — | Read-only: no Edit or Delete. Both act on the primary address. |
| Composer text | Cut · Copy · Paste — Add link · Bulleted list · Numbered list · Quote — Send as plain text | — | Add link reads Edit link in a link. Send as plain text is a check item for this message only, and turning it on with formatting in the text asks first. |

Today the app's folder options menu disables Rename… and Move… where they are
not allowed. This design hides any item that can never apply to that folder.
Phase 2 should implement it that way.

## Left for Phase 2

Done. The app draws its own title bar with only the buttons the desktop has
(#752), the app rail, the collapsible sidebar, the context menus, the
Address Book (#757), the composer and reader pop-out windows and the link
preview.
