# Assets

`icons/` holds the icons the app's Phosphor set in
`internal/ui/icons/assets` does not ship:

- window chrome: `window-minimize`, `window-maximize`, `window-restore`,
  `window-close`, `sidebar-collapse`, `sidebar-expand`
- navigation and menus: `address-book`, `download`, `open-external`,
  `dock-in`, `folder-minus`, `folder-move` for the reading pane Move
  action, `question`, and `grid-four` for the calendar Grid view
- composer formatting: bold, italic, underline, strikethrough, code,
  heading (`text-h`), bulleted and numbered lists, quote and link, plus
  `check` for calendar checkboxes
- feedback: `spinner`, the open arc for loading pills and in-place loading
- attachment viewer: `eye` for the Preview menu item, `image` and `table`
  for the image and CSV file tiles, `corners-out` for Actual size / Fit, and
  `arrow-clockwise` for Rotate 90°

They use a 256 viewBox with black strokes, so an Elyx `fill` tints them like
the Phosphor glyphs. The caption glyphs use a 20 unit stroke, so they draw
crisp at 11 px.

`logo/app-icon.svg` is the source of the app icon. To regenerate
`resources/icon.png`, which keeps a transparent margin around the tile:

```sh
magick -background none -density 309 design/assets/logo/app-icon.svg \
  -resize 824x824 -gravity center -extent 1024x1024 PNG32:resources/icon.png
```
