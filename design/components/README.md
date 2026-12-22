# Components

Reusable parts. Each base registers its variants with `@variants(...)`.
Where the app already has a Go counterpart, `meta.code` links to it.

- `titlebar.elyx`: `captionButton` with hover and Close hover variants,
  `captionControls`, `restoreButton`, and `titleBar`.
- `button.elyx`: `button` (secondary), `primaryButton`, `glassButton`
  (toolbar), `iconButton`.
- `controls.elyx`: `searchPill` with its shortcut hint, the pill
  `segmentedControl` (`segment` / `selectedSegment`, plus `iconSegment` /
  `selectedIconSegment` for icon-only toggles), underline `tab` /
  `selectedTab` and `tabStrip` for list filters, `infoBar` /
  `warningInfoBar`, category chips, `countBadge`, attachment chips,
  avatars, calendar visibility toggles, `formField`.
- `nav-item.elyx`: sidebar row (`navItem`, `selectedNavItem`) and the
  icon-only app rail item (`railItem`, `selectedRailItem`) with its unread
  badge.
- `message-row.elyx`: three-line message row with unread and selected
  variants.
- `event-chip.elyx`: timed calendar event with per-calendar color variants.
- `context-menu.elyx`: `menuItem` with hovered, disabled and destructive
  variants, `menuSeparator`, the frosted `menuPanel`, and `menuAnatomy`.
- `link-preview.elyx`: `linkStatus`, the hovered link's destination;
  `linkRow` with hovered and mailto variants; `linksMenu`, and
  `cappedLinksMenu` for a message with more than 100 links.
