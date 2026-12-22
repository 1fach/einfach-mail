# Tokens

- `colors.elyx`: light values, which are the context-free ones. It registers
  `colors-dark.elyx` with `@variants(dark.darkColors)`.
- `colors-dark.elyx`: `@context(appearance=dark)` values derived from
  `colors`: graphite surfaces, brighter glass rims and a sky accent.
- `lengths.elyx`: the 4 px spacing grid, radii (6, 8, 12, 16, pill), pane
  widths and icon sizes.
- `typography.elyx`: Adwaita Sans sizes and line heights.

Spacing and the caption, body, subtitle and title sizes follow
`internal/ui/theme/tokens.go`. Text and fill pairs are chosen for WCAG AA in
both appearances.
