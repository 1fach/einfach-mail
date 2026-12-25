# Einfach Mail design

Elyx sources for the Einfach Mail desktop look (Hybrid): edge-to-edge
neutral charcoal or crisp light panes split by hairlines, a leftmost icon
rail, color-coded folder icons, and translucent glass pills grouping the
icon-only toolbar actions. The app draws its own title bar with the Minimize,
Maximize and Close buttons the desktop's own title bars have, so the window
looks the same on Linux, macOS and Windows. A tiling desktop such as Hyprland
or Sway has none, and the bar then keeps its title and still drags the window.

[CRITIQUE.md](CRITIQUE.md) records what Phase 1 got wrong, what Phase 1.5
changed, what the Hybrid restyle changed and why, and the context menu
specification.

The project root is the repository root (`elyx.json`), so imports are bare
paths such as `design/tokens/colors.elyx`. Icons come from the app's own
Phosphor set in `internal/ui/icons/assets`, with Phosphor-style additions
in `design/assets/icons`.

| Folder | Holds |
| --- | --- |
| [`tokens/`](tokens/README.md) | Colors (light and dark), lengths, type scale |
| [`components/`](components/README.md) | Title bar, buttons, controls, nav and rail items, message rows, event chips, context menu |
| [`blocks/`](blocks/README.md) | Window shell with the app rail, sidebar, message list, reading pane, composer |
| [`screens/`](screens/README.md) | Mail, Calendar, Address Book, Settings, context menus and the flow overview |
| [`assets/`](assets/README.md) | Icons the Phosphor set in the app does not ship |

## Motion

Four timings, in `internal/ui/theme/motion.go`. None bounces or overshoots.
A feature view names the timing and never writes a number.

| Name | Time | Curve | Used for |
| --- | --- | --- | --- |
| Quick | 120 ms | ease-out | Hover, pressed and selected colors |
| Move | 180 ms | ease-in-out | A selection moving between choices |
| Open | 200 ms | ease-out | Something appearing |
| Close | 150 ms | ease-in-out | Something going away |

- The sidebar opens and closes with Open and Close. Its edge is clipped at the
  rail, and the list and reader move with it as one.
- The narrow-window drawer is uncovered from the rail the same way, and its
  scrim fades.
- The pill switch slides one selected background to the new choice with Move,
  and the background takes the new segment's width.
- The underline of the tabs slides to the chosen tab with Move, as the switch
  does.
- A dialog and the attachment viewer fade in with Open and rise a few pixels.
  They fade out with Close. The scrim fades with them.
- A banner opens and closes its height with Open and Close, so the content
  below moves with it. The mail composer's banners are still instant.
- Buttons, nav items and list options change color with Quick on hover, press
  and selection. The message list and the contact list stay instant, so no row
  fades while the list scrolls, syncs or reuses a row, and a held arrow key
  leaves no trail. The app rail and the title bar buttons stay instant too.
- The status toast comes in with Open and goes with Close.
- A state applies at once. Reversing halfway goes on from where it is.
- What leaves takes no input and no focus.
- These are instant: the saved sidebar state at start, the first paint, a theme
  or text-size change made in the app, a window resize and a pane with no
  sidebar.
- Reduced motion shows the end state at once. Nothing slides, rises or
  resizes. Colors and fades still play in place.

## Working with it

```sh
elyx diagnostics
elyx render design/screens/mail.elyx --ref mailWorkspace -o /tmp/mail.png
elyx render design/screens/mail.elyx --ref mailWorkspace --context appearance=dark -o /tmp/mail-dark.png
```

Write renders outside the repository. All names, addresses and hosts are
synthetic (`@example.test`, `mail.example.test`).

Layout uses stacks throughout. Elyx asserts on stacks mixed with grids, so
the calendar week is freeform hour marks under a stack of day columns that
are 20% wide each, with events stretched between 4 px insets. That is what
lets the grid reflow when the sidebar collapses.
