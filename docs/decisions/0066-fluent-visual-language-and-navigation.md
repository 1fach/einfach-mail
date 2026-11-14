# ADR 0066: Use a Fluent visual language and a destination switcher

- Status: Accepted; implementation tracked in issues #452–#457. Amended 2026-11-14 by the compact navigation rail ([#477](https://github.com/1fach/einfach-mail/issues/477), decision 9) and by the static-weight UI font on Linux ([#521](https://github.com/1fach/einfach-mail/issues/521), decision 10).
- Date: 2026-11-13
- Owners: Einfach Mail maintainers

## Context

The repository owner wants Einfach Mail to look and feel like a Windows 11 app, modeled on Wino Mail and the Windows Mail client. The work uses only data the app has today. Preview text, unread counts, folder kinds, attachments, and importance follow in separate issues ([#458](https://github.com/1fach/einfach-mail/issues/458)–[#462](https://github.com/1fach/einfach-mail/issues/462)), each with its own ADR.

[ADR 0059](0059-native-mail-and-calendar-workspace.md) fixes the shared workspace and says to show navigation selection with the selected item's own surface and foreground, not a one-sided accent stripe. It keeps the app destinations inside the one contextual pane. The design guide also warns against edge bars. The Fluent navigation view marks the selected item with a short accent pill on a filled surface, and it places the destination icons at the bottom of the pane.

Today the desktop uses GPUI Kit defaults and one runtime patch. `Workspace::apply_appearance` calls `Theme::change` and then sets `ring = primary`. Every screen builds its own header, card, notice, and selection styling.

Constraints from the code:

- `Theme::change` reloads `Theme.light_theme` and `Theme.dark_theme`. A patch made after the reload must be repeated on every change. A config installed in those two fields applies on every change.
- `ThemeConfig` expresses every color role the design needs, plus `radius` and `radius.lg`. An unparsable color falls back to the default without an error, so tests must pin the values. `list.active.background` is clamped to an alpha of 0.2 or less, so the selected-row fill must be a translucent accent tint.
- `gpui_kit::assets::Assets` embeds 106 icons. It lacks Reply, Archive, Flag, Trash, MailOpen, FolderInput, and SquarePen. `AllAssets` embeds all 1,830 Lucide icons (about 749 KB of SVG).
- `gpui_kit::assets::icon_assets!` embeds a named subset as a separate `AssetSource`. The gpui-kit-assets `extra_assets` example composes it with `Assets`.
- `SidebarMenuItem` has no focus handle, debug selector, or pill, and it exposes tree-item semantics. It cannot keep the `nav-*` focus and test contract.
- [ADR 0024](0024-keyboard-navigation-for-cached-messages.md) and [ADR 0042](0042-keyboard-navigation-for-calendar-agenda.md) fix the listbox contract for message and agenda rows.

The full design, token table, and per-screen layout live in [the Fluent workspace design](../design/fluent-workspace.md).

## Decision

1. **Palette.** One ThemeSet file, `apps/desktop/src/components/theme/einfach-fluent.json`, holds the "Einfach Fluent Light" and "Einfach Fluent Dark" themes. It is the only place in `apps/desktop/src` with raw colors. `components/theme.rs` installs both themes once, in `initialize_application` before the window opens, as `Theme.light_theme` and `Theme.dark_theme`. `Workspace::apply_appearance` keeps only `Theme::change(mode)`. The `ring = primary` patch is deleted because `ring` is in the JSON. No second writer of theme state exists. A unit test fails when `apps/desktop/src` contains `rgb(`, `rgba(`, `hsla(`, or a `#RRGGBB` literal outside the theme files.
2. **Shape.** Radius is 4 px for controls, rows, and nav items. `radius.lg` is 8 px for cards, notices, and popovers. The base font stays 16 px and uses the platform UI font, except on Linux when that font is variable-only (decision 10). Spacing keeps the GPUI rem scale. Only overlays carry a shadow.
3. **Selection.** The selected navigation item uses a filled rounded surface plus a short, centered, fully rounded accent pill inside the item's silhouette. The pill is 3 px by 16 px at the base size. Icon-only items in the bottom switcher show selection with the fill alone, as Wino Mail's bottom bar does. It does not touch the item corners and does not form a second edge, so it differs from the full-height one-sided border that ADR 0059 and the design guide reject. Message and agenda rows use fill only. Unread state never relies on color alone: it adds semibold weight and an accent dot, and the row's accessible description says "Unread".
4. **Destinations.** A bottom icon switcher for Mail, Calendar, Accounts, and Settings sits inside the one contextual pane, above a hairline. It is not a fourth column. Each item has a tooltip and an accessible name. The `nav-*` ids and focus handles stay. The brand row goes, because the system title bar names the app. The pane is 16 rem wide when the window is wide enough, and an icon rail below that (decision 9).
5. **Compose.** Compose moves from the Mail header into the pane as a primary "New mail" button, keeping the `new-mail-message` id. Delete becomes a neutral ghost button because it moves the message to Deleted Items and can be undone.
6. **Icons.** One icon family, Lucide, through an app `AppIcon` enum. An app `AssetSource` composes `gpui_kit::assets::Assets` with an `icon_assets!` set listing only the icons `AppIcon` needs. The full `AllAssets` bundle is not used.
7. **Primitives.** Feature code builds screens from small app components (navigation item, page, settings card, info bar, command bar, group header, list option, pane header) in `apps/desktop/src/components/`. Only these primitives read theme slots. Status tints come from one `status_colors` function.
8. **Scope.** This decision adds no data. People, To Do, Focused/Other, search, select-all, a rich-text toolbar, and an inert hamburger stay out. Translucency stays the opt-in from [ADR 0059](0059-native-mail-and-calendar-workspace.md) and issue #274.
9. **Compact rail (amendment).** The earlier fixed 16 rem pane kept a third of a 760 px window. `NavigationPaneMode { Expanded, Rail }` in `components/shell.rs` is derived from the window width in one function, and the pane, Mail and Calendar all read it, so no feature compares widths itself.
    - **Breakpoint.** The mode is `Expanded` at 69 rem (1104 px at the 16 px rem) and wider, and `Rail` below. 69 rem is the 16 rem pane plus Mail's default list (22 rem), minimum reader (30 rem) and split handle reserve (1 rem). The pane therefore turns into a rail exactly where it would force Mail into one column, and Mail keeps its list and reader side by side down to 56.25 rem (900 px) beside the rail. A test pins the relation. Windows' NavigationView switches at 641 and 1008 px; Wino sets the same two values (`repos/wino-mail/src/Wino.Mail.WinUI/Views/Settings/ContactEditPage.xaml:169-171`), but this app has no hamburger-only mode below the rail, so only one threshold is needed.
    - **Widths.** The rail is 3.25 rem: one 2.25 rem navigation item and 0.5 rem of padding on each side. Mail's compact breakpoint, the reader command bar overflow and Calendar's grid threshold subtract the width of the current mode.
    - **Calendar grid.** The week grid needs 50 rem (800 px) of content beside the pane. At 44 rem a 760 px window (708 px of content beside the rail) truncated event titles, so it now reads as the agenda, while the default 1280 px window keeps the grid. A test pins the value and one pixel below. The window minimum stays at 16 rem plus Mail's narrowest layout (560 px), so the full pane remains usable when it opens over the content.
    - **Rail contents.** Top to bottom: the pane toggle, the section's primary action as an icon (New mail or New event, only when the account can do it), and the four destinations stacked at the bottom above the same hairline. Every control has an accessible name and a tooltip. The toggle is named "Open navigation" or "Close navigation", as the Windows pane button is.
    - **Contextual content.** Mail folders and the Calendar mini month do not fit in a rail, so they live only in the full pane that the toggle opens. Folder icons in the rail were rejected (see Alternatives). The Mail header already names the open folder.
    - **Full pane over the rail.** The toggle opens the same pane, 16 rem wide, over the content and the rail. It takes no width, so the content does not move. A scrim dims the content. The pane has the popover elevation (`popover` surface and shadow ring) and the theme's `overlay` token for the scrim, set to 30% black in both themes, the value of WinUI's `SmokeFillColorDefault`. The pane's popover surface and shadow ring separate it in both themes. The toggle has its own header row, above the account identity, so a typical account name and address fit; it keeps its place and handle. The pane is the first element in the tab order, so Tab runs toggle, primary action, folders or mini month, destinations.
    - **Closing and focus.** The pane closes on Escape (key context `NavigationPane`), on choosing a folder, a destination, a mini month day, New mail or New event, on a click on the scrim, on the toggle, and when focus moves out of the pane (the workspace checks it each frame, because GPUI keeps one focus listener per window). Every close the user asked for returns focus to the toggle. A close caused by focus leaving does not move focus again. New mail and New event open a sheet that takes focus, so they close the pane without restoring focus to the toggle (`NavigationChosen::OpenedSheet`); an unavailable action opens no sheet and returns focus to the toggle. Widening the window past the breakpoint drops the pane, and narrowing it again shows the rail, not a pane that was open before.
    - **Reference.** Wino hides the toggle, uses `PaneDisplayMode="Auto"` (`Views/WinoAppShell.xaml:85,94`), renders a closed pane as an icon-only strip and starts a narrow window with the pane closed because an open compact pane covers the content (`Views/WinoAppShell.xaml.cs:585-590,614`). This decision follows the same overlay behavior. It differs by listing only destinations and the primary action in the strip, because Wino's strip lists folders and accounts.
10. **UI font on Linux (amendment).** Semibold and bold must show, because decision 3 and the page, folder and row styles rely on weight for emphasis.
    - **Cause.** GPUI's Linux text system (`gpui-pre-wgpu` 0.3.12, the renderer `gpui-kit` 0.9.1 selects on Linux) loads each font file once at `Weight::NORMAL` and never passes a `wght` variation to the glyph rasterizer, so every weight of a variable font draws as Regular. `.SystemUIFont` resolves to `IBM Plex Sans` on Linux. Where that family is missing, GPUI's fallback stack picks the first installed family. On Fedora 44 that is Adwaita Sans, which ships as variable-only files.
    - **Upstream.** No release fixes it. `gpui-pre` 0.3.12 is the latest, `gpui-fast-wgpu` 0.1.15 has the same `cosmic_text_system.rs` (GPUI Fast is not in the Linux build graph), and Zed's `main` has no variation handling. [zed-industries/zed#64783](https://github.com/zed-industries/zed/issues/64783) tracks the same root cause for fonts added through `add_fonts`.
    - **Rule.** After `Theme::change` has resolved `.SystemUIFont`, `components/theme/ui_font.rs` asks GPUI's text system whether the theme's UI family returns different faces for NORMAL, SEMIBOLD and BOLD. If it does, the platform font stays. If it does not, the theme's `font_family` becomes the first installed family from Noto Sans, Cantarell, Ubuntu, DejaVu Sans and Liberation Sans that does. If none does, the family stays. Only Linux runs this, and only the decision, a pure function over each family's weight support, is unit-tested; the probe reads GPUI's own font resolution, so no font parser or fontconfig binding is added.
    - **Exit.** Delete `ui_font.rs` and this decision when a GPUI release applies variable-font weights. The probe compares face identity, and a variable font is one face, so it would keep overriding a font that renders weights correctly after such a release.

This ADR amends the navigation-selection bullet and the destination placement in ADR 0059. The rest of ADR 0059 stands.

## Alternatives

| Option | Benefits | Costs and risks |
| --- | --- | --- |
| Registered ThemeSet installed once, fill plus pill selection, bottom switcher, curated icon subset | One owner for the palette. Appearance changes need no extra code. Matches the Windows Mail reference. The icon set stays small. | Departs from ADR 0059's selection rule, so this ADR amends it. Tests that rely on default theme values need updating. Each new icon needs one line in the `icon_assets!` list. |
| Fill-only selection (ADR 0059 as is) | No amendment. Matches the design guide. | Loses the cue that makes Fluent navigation recognizable. |
| Separate app rail beside the folder pane | Separates destinations from folders. | Four permanent regions leave less room for the message list and reader. ADR 0059 already rejected it. |
| gpui-component `Sidebar` | Ready-made. | No focus handle, debug selector, or pill, and tree-item semantics. It would break the `nav-*` contract. |
| Runtime `Theme::update` patches after each `change` (the current pattern, extended) | No new files. | Two writers of theme state. Every new role needs a repeat call. Easy to forget on a new appearance path. |
| Rail with every folder as an icon (Wino's closed pane) | One click to a folder at any width. | Custom folders share one generic icon, unread counts disappear, and the mini month has no icon form. The rail would grow with the folder list. Rejected. |
| Rail with destinations only, New mail and New event inside the full pane | The smallest rail. | Composing takes two steps at compact widths, where it took one. Rejected. |
| Full pane that pushes the content instead of covering it | No scrim. | The content reflows each time the pane opens, and Mail's list would drop to a single column. Rejected. |
| Full `AllAssets` bundle | No icon list to maintain. | Embeds about 749 KB of SVG for 25 icons. |
| Keep the platform UI font and accept Regular for every weight on variable-only desktops | Matches GNOME's own look. No code. | Unread rows, the selected folder and every page title lose their emphasis on GNOME 47 and later. Rejected. |
| Bundle one static UI font with the app | The same look on every Linux desktop. | Adds font files and their license to the app, and ignores the user's desktop font even when it renders weights. Rejected for now. |
| Read each font file's `fvar` table with `fontdb` or `ttf-parser` to detect variable fonts | Names the cause directly. | Adds a direct dependency and a second font scan, and still needs a file path for the family. Asking GPUI whether weights resolve to different faces tests the symptom with the same API that draws the text. |

## Consequences

- Every color in `apps/desktop/src` comes from the theme JSON. A source scan test enforces it. Light and dark values are pinned by exact-value and contrast tests, because a bad color silently falls back to the default.
- GPUI Kit paints a half-opacity halo around the focus ring, and the existing accessibility test requires that halo to keep 3:1 contrast against every surface. The JSON therefore sets `ring` apart from the accent. It is a deep navy in light mode and a slightly lighter blue in dark mode. Control outlines (`input.border`) use a stronger stroke than hairlines so unselected radios and inputs keep 3:1.
- Existing layouts pick up the palette in the foundation unit and change structure in later units (#453–#457). Behavior, ids, roles, labels, and keyboard paths stay unchanged. Tests that read row heights or click collapsed actions get deliberate updates in those units.
- The selected row fill is a translucent accent tint, because GPUI Kit clamps `list.active.background` to an alpha of 0.2.
- Message times use a 24-hour clock with English date labels until localization exists.
- Wino Mail is GPL-3.0 and is a visual reference only. No source or asset is copied.
- The design depends on a GPUI Kit pin. Re-run the theme tests on each GPUI Kit upgrade.
- Mail and Calendar breakpoints no longer subtract a fixed pane width. They subtract the width of the current mode, so tests that resize a window must pick the mode they mean. Mail goes to one column below 900 px, not 1104 px.
- On a Linux desktop whose UI font is variable-only, the app draws in a static family (Noto Sans first) instead of the desktop font. A desktop whose UI font renders weights keeps it. `docs/project/evidence/font-weights-*.png` shows the result at 1280x800.
- Verify by running `scripts/preview-shots.sh` on Hyprland and by reading the screenshots under `docs/project/evidence/`, plus the headless desktop tests.

## Sources

- [Fluent workspace design](../design/fluent-workspace.md) and its [synthesis](../design/fluent-workspace/synthesis.md)
- [ADR 0059: Use a shared, adaptive mail and calendar workspace](0059-native-mail-and-calendar-workspace.md)
- [Wino Mail source repository](https://github.com/bkaankose/Wino-Mail), used as a reference only
- [GPUI Kit design guides](../../.agents/skills/gpui-kit-design-guides/references/design-guides.md)
- `gpui-component` 0.9.1 `ThemeConfig` and `Theme::change`, and `gpui-kit-assets` 0.9.1 `icon_assets!`, read from the locked crate sources
