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
