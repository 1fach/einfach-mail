# Phase 1 critique and the Phase 1.5 redesign (#709)

Phase 1 set a calm look: frosted panes on a neutral backdrop, one opaque card
for reading. It still drew no window chrome of its own, buried navigation at
the bottom of the sidebar, and repeated some app invariants inaccurately.
Phase 1.5 keeps the palette and the glass-over-backdrop idea. It changes the
chrome, the navigation and the density, and it adds the Address Book and the
context menus.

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
| Switches | One square-cornered segmented control served every choice, including Focused / Other, and its white thumb almost vanished in dark mode. | Choices that change how content is drawn (calendar period, Plain / Rich text, the Exchange auth scheme) use a pill track with a raised pill thumb on a new `segment-thumb` token, lighter than the track in both themes. Focused / Other filters the list, so it is a pair of underline tabs. The calendar's Grid / Agenda toggle is icon-only, with a tooltip and accessible name per segment. |
| Typography | The type ramp was sound. | Unchanged: Adwaita Sans with weight, not size, for emphasis. Display names use 24 px, panes 20 px and captions 12 px. |

## New surfaces

- **Address Book** (`screens/address-book.elyx`) shows only what
  `internal/domain/mail/contact.go` caches: a display name, which may be
  empty, and 1 to 16 addresses in provider order, at most 2,000 contacts,
  read through `MailActionReadContacts`. It has a sidebar summary with an A–Z
  jump index, a searchable list in which a nameless contact falls back to its
  address, and a detail pane with `New mail` and per-address
  `Copy address`. There is no create, edit or delete. `addressBookUnsupported`
  shows an Exchange Server account, which has no contact read capability.
- **Context menus** (`components/context-menu.elyx`,
  `screens/context-menus.elyx`): a frosted panel with icon, label and
  shortcut slots, plus hover, disabled and destructive rows.
- **Message links** (`components/link-preview.elyx`, `mailLinkHover`,
  `mailLinksMenu`): body links are underlined in the accent ink. Hovering or
  focusing one shows its destination at the reading card's bottom-left, like
  a browser's status line. The host stays whole and emphasized so a lookalike
  domain stands out, and a long path is cut in the middle so its last segment
  stays readable. `Links` opens a menu with each distinct destination in body
  order, host above path. It keeps the app's rules (`body.go`,
  `email_html.go`): only `https` links with a host and `mailto` addresses, at
  most 100, then a disabled "Additional links omitted.", and choosing one opens
  the system browser.

## Context menu specification

No menu item has a key binding in the app today, so no shortcut hints show.
A destructive item is red, comes last, and always opens a confirmation.

| Surface | Items, in order (`—` is a separator) | Destructive | App rules |
| --- | --- | --- | --- |
| Ordinary folder | Rename… · Move… — Empty folder… · Delete folder… | Delete folder… | Delete moves the folder and its subfolders to Deleted Items after confirmation. |
| Well-known folder other than Deleted Items | Empty folder… | — | Well-known folders cannot be renamed, moved or deleted. |
| Deleted Items | Empty Deleted Items… | Empty Deleted Items… | Permanent; confirmed by "Empty Deleted Items permanently?". |
| Folder inside Deleted Items | Rename… · Move… — Empty folder… | — | No Delete folder… there. |
| Message row | Reply · Reply all · Forward — Mark as unread · Flag · Categories… · Move to Other — Archive · Move to… · Copy to… · Mark as junk — Delete | Delete | Labels follow state: Mark as read, Complete flag, Move to Focused. |
| Attachment chip | Save as… · Open… · Show in folder | — | Open… appears only when the open policy allows the file's name and saved extension, and it confirms first. Blocked types keep Save as… and Show in folder. |
| Own event, primary calendar | Open details · Edit event… — Delete event… | Delete event… | Needs write capability; a repeating event asks whether to change this occurrence or the series. |
| Invitation, primary calendar | Open details — Accept · Tentative · Decline | — | Answered once, never edited or deleted. |
| Event on a secondary calendar | Open details | — | Read-only here. |
| Empty time slot | New event… · New all-day event… — Go to Today · Sync calendars | — | New events go to the primary calendar. |
| Address Book contact | New mail · Copy email address | — | Read-only: no Edit or Delete. Both act on the primary address. |

Today the app's folder options menu disables Rename… and Move… where they are
not allowed. This design hides any item that can never apply to that folder.
Phase 2 should implement it that way.

## Left for Phase 2

- Wire `WindowOptions.TitleBarStyle`, `c.TitleBar()` and `MaximizeButton()` in
  MyGo `v0.11.1` to the title bar, and use the empty bar for window dragging.
- Add the app rail, the collapsible sidebar and the context menus to
  `internal/ui/components`.
- The Address Book and the composer pop-out window are new UI; they need
  application support before they ship.
- The link preview is new, and the Links menu rows replace today's
  `Link N — host` labels with host and path; both change
  `internal/ui/mail/body.go`.
