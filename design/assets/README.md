# Assets

`icons/` holds the icons the app's Phosphor set in
`internal/ui/icons/assets` does not ship:

- window chrome: `window-minimize`, `window-maximize`, `window-restore`,
  `window-close`, `sidebar-collapse`, `sidebar-expand`
- navigation and menus: `address-book`, `download`, `open-external`,
  `dock-in`, `folder-minus`, `folder-move` for the reading pane Move
  action, `question`, and `grid-four` for the calendar Grid view
- composer formatting: bold, italic, underline, strikethrough, code, bulleted
  and numbered lists, quote and link, plus `check` for calendar checkboxes
- feedback: `spinner`, the open arc for loading pills and in-place loading

They use a 256 viewBox with black strokes, so an Elyx `fill` tints them like
the Phosphor glyphs. The caption glyphs use a 20 unit stroke, so they draw
crisp at 11 px.
