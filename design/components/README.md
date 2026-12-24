# Components

Reusable parts. Each base registers its variants with `@variants(...)`.
Where the app already has a Go counterpart, `meta.code` links to it.

- `titlebar.elyx`: `captionButton` with hover and Close hover variants,
  `captionControls`, `restoreButton`, `sidebarToggleButton` (placed in each
  first pane header strip), `titleBar` (window title and caption controls
  only) and its variant `titleBarNoButtons` for a desktop whose title bars have
  no buttons.
- `button.elyx`: `button` (secondary), `primaryButton`, `glassButton`
  (toolbar), `iconButton`, and `pillGroup`, the translucent glass capsule of
  up to three icon buttons split by hairlines.
- `controls.elyx`: `searchPill` with its shortcut hint, the pill
  `segmentedControl` (`segment` / `selectedSegment`, plus `iconSegment` /
  `selectedIconSegment` for icon-only toggles), underline `tab` /
  `selectedTab` and `tabStrip` for list filters, `infoBar` /
  `warningInfoBar`, category chips, `countBadge`, attachment chips,
  avatars, calendar visibility toggles, `formField`, `attachmentPill`,
  the compact file pill in message rows, `recipientChip` (a person in an
  address field, with an optional Optional tag and ×) and `quietField` (a
  date, time, number or choice drawn as plain text, with hovered and focused
  variants).
- `nav-item.elyx`: sidebar row (`navItem`, `selectedNavItem`) and the
  icon-only app rail item (`railItem`, `selectedRailItem`, a solid accent
  square) with its unread dot.
- `message-row.elyx`: three-line message row with an optional fourth line
  of category chips and attachment pills, and unread and selected variants.
- `event-chip.elyx`: timed calendar event with per-calendar color variants,
  and `monthChip`, the 20 px bar of a month day, with the same variants and
  a selected one.
- `context-menu.elyx`: `menuItem` with hovered, disabled and destructive
  variants, `menuSeparator`, the frosted `menuPanel`, and `menuAnatomy`.
- `link-preview.elyx`: `linkStatus`, the hovered link's destination;
  `linkRow` with hovered and mailto variants; `linksMenu`, and
  `cappedLinksMenu` for a message with more than 100 links.
- `feedback.elyx`: the three feedback tiers. `statusPill` (loading) with
  `successPill`, `successActionPill` and `errorPill`: a frosted capsule that
  floats bottom-center. `recoveryBanner` (warning) and `authBanner` (danger):
  persistent one-line banners on the reading pane's info bar with one
  resolving action and no ×. `inlineLoading`: a quiet spinner and label in
  place of content that is still loading.
