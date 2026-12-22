# Components

Reusable parts. Each base registers its variants with `@variants(...)`.
Where the app already has a Go counterpart, `meta.code` links to it.

- `button.elyx`: `button` (secondary), `primaryButton`, `glassButton`
  (toolbar), `iconButton`.
- `controls.elyx`: `searchPill`, `segment` / `selectedSegment` and
  `segmentedControl`, `infoBar` / `warningInfoBar`, category chips,
  `countBadge`, attachment chips, avatars, calendar toggles, `formField`.
- `nav-item.elyx`: folder row with a selected state (accent pill and vertical
  indicator), and the bottom destination tab.
- `message-row.elyx`: two-line message row with unread and selected variants.
- `event-chip.elyx`: timed calendar event with per-calendar color variants.
