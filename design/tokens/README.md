# Tokens

- `colors.elyx`: light values, which are the context-free ones. It registers
  `colors-dark.elyx` with `@variants(dark.darkColors)`.
- `colors-dark.elyx`: `@context(appearance=dark)` values derived from
  `colors`.
- `lengths.elyx`: the 4 px spacing grid, radii (6, 8, 12, 16, pill), window,
  title bar, rail, pane, pane header (52) and menu sizes, and icon and avatar
  sizes. `window-inset` is 0: panes sit edge to edge.
- `typography.elyx`: Adwaita Sans sizes and line heights.

## Hybrid palette

Pure neutral surfaces, no blue cast, split by 1 px `hairline` rules:

| Role | Light | Dark |
| --- | --- | --- |
| Title bar and rail (`glass-titlebar`, `glass-rail`) | `#eceef1` | `#111214` |
| Sidebar (`glass-sidebar`) | `#f5f6f8` | `#18191c` |
| Message and contact lists (`surface-list`) | `#fbfbfc` | `#1a1b1e` |
| Reading pane, composer, details (`surface-card`) | white | `#1f2125` |
| Raised pills and menus (`surface-elevated`) | white | `#272a2f` |

`glass-pill` and `glass-pill-rim` paint the translucent capsules that group
toolbar icons; `glass-menu` and `glass-rim` paint popovers, menus and the
link preview. One accent, `#1f6be0`, is shared by both appearances and
carries white text at 4.9:1 or more; `accent-text` is the link and count ink.

`folder-*` gives each built-in folder its icon hue (Inbox blue, Drafts
magenta, Sent Items sky, Archive indigo, Junk Email amber, Deleted Items
coral, custom folders neutral), and the Settings sections reuse them. Every
hue reaches 3:1 on the sidebar in both appearances.

Spacing and the caption, body, subtitle and title sizes follow
`internal/ui/theme/tokens.go`. Text and fill pairs are chosen for WCAG AA in
both appearances. `control-border` keeps input and search outlines at 3:1 or
more, and `caption-close` is the red the Close button shows on hover.
`focus-ring` is the app's keyboard focus ring (`Ring` in
`internal/ui/theme/palette.go`).
`segment-thumb` is the raised pill of a segmented control: white in light,
and lighter than the track in dark.
