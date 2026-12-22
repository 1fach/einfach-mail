# Einfach Mail design

Elyx sources for the Einfach Mail desktop look: a calm neutral backdrop,
frosted glass navigation and toolbars, and opaque cards for reading. The
design is the same on Linux, macOS and Windows; it draws no OS titlebar or
window buttons.

The project root is the repository root (`elyx.json`), so imports are bare
paths such as `design/tokens/colors.elyx`. Icons come from the app's own
Phosphor set in `internal/ui/icons/assets`.

| Folder | Holds |
| --- | --- |
| [`tokens/`](tokens/README.md) | Colors (light and dark), lengths, type scale |
| [`components/`](components/README.md) | Buttons, controls, nav items, message rows, event chips |
| [`blocks/`](blocks/README.md) | Window shell, sidebar, message list, reading pane, composer |
| [`screens/`](screens/README.md) | Mail, Calendar, Settings and the flow overview |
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
the calendar week is a stack of hour rows under a stack of day columns, with
events placed freeform inside each day.
