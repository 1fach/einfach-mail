# Issue #296 Linux window review

This page records the integrated Linux window review of Mail, Calendar, Accounts, and Settings for [issue #296](https://github.com/1fach/einfach-mail/issues/296). The review ran on 2026-11-16 against `main` at `d43151d`. It changed no product code. Each defect is a focused follow-up issue.

## How the review ran

- Desktop: Fedora Linux 44, Wayland session, Hyprland 0.57.0 (commit `0aa6745`), one 2560×1440 monitor at scale 1.0. The bar, dock, and wallpaper come from Noctalia.
- Build: `cargo build --locked --package einfach-mail-desktop --features ui-preview --bin einfach-mail`. The `ui-preview` build shows only synthetic `example.test` data. No account signed in and no mail server was contacted.
- Capture: a guarded copy of the `scripts/preview-shots.sh` steps. Before each `grim` capture it checked that `hyprctl activewindow` named the preview process and that no layer surface other than the bar, dock, and wallpaper was open. It ran on an empty workspace, so only the wallpaper sat behind the window. `EINFACH_MAIL_UI_PREVIEW_NOW=10:30` pinned the calendar's now line.
- States covered: 1280×800 (wide), 760×700 and 640×800 (compact rail), light and dark, the `disconnected`, `exchange-form`, `mail-sync-recovery`, and `full-access` scenarios, the open navigation pane, and `EINFACH_MAIL_EXPERIMENTAL_TRANSLUCENCY=1`.
- Larger text: the app has no text size control. The review used whole-UI scaling as a stand-in. It ran the preview under XWayland with `GPUI_X11_SCALE_FACTOR` at 1.0, 1.25, and 1.5, sized so the logical width stayed 1280px.
- Input: Hyprland's `send_shortcut` dispatcher delivered keys, which `WAYLAND_DEBUG=client` confirmed. The session has no way to inject pointer clicks or wheel scrolling.
- Screen reader: deferred by owner priority. The live screen-reader pass stays with [#9](https://github.com/1fach/einfach-mail/issues/9) and [#22](https://github.com/1fach/einfach-mail/issues/22).

Evidence files are under [`../evidence/`](../evidence/) with the `review-296-` prefix. Only images that support a finding or a first capture are committed.

## Results by acceptance criterion

| Criterion | Result | Evidence |
|---|---|---|
| Review after #269, #270, #271, #272, #273, #278, #279, and #280 | Pass | All eight issues are closed and their code is on `main`. The review used `main` at `d43151d`. |
| Wide layout keeps the destination, folder, message, reader, and agenda clear | Pass | At 1280×800 the selected destination has a filled switcher item, the selected folder has a fill and pill, the selected message has a fill, and the reader shows the subject and sender. Calendar shows the hour grid, the all-day row, today, and the now line in both themes. Dense overlaps (three lanes) cut titles to a few letters, which PR #526 recorded as matching Wino and Windows Calendar. |
| Compact layout keeps the same things clear | Pass | At 760×700 and 640×800 the rail keeps the destinations, Mail switches between list and reader with a back button, and Calendar shows the agenda with the zone named once. The open navigation pane shows folders or the mini month over a scrim. |
| Message rows render cleanly | Finding | The preview line clips the descenders of g and y at scale 1.0, 1.25, and 1.5. Filed as [#530](https://github.com/1fach/einfach-mail/issues/530). Evidence: [`review-296-preview-line-clipped.png`](../evidence/review-296-preview-line-clipped.png). |
| Accounts setup and connected states, and the first Settings preference | Pass, with one finding | The connected card and the setup cards now use the 40rem column at every width, so [#444](https://github.com/1fach/einfach-mail/issues/444) and [#445](https://github.com/1fach/einfach-mail/issues/445) stay fixed. Setup disables Mail and Calendar in the switcher. Settings shows one working Appearance card. No unsupported destination, control, or empty section appears. The requested-access disclosure is a single paragraph of about 150 words. Filed as [#535](https://github.com/1fach/einfach-mail/issues/535). Evidence: [`review-296-requested-access-compact-dark.png`](../evidence/review-296-requested-access-compact-dark.png). |
| Light and dark themes | Pass | Every view was captured in both themes. Text, selection, today, unread, and notices stay distinct. |
| Text contrast | Pass by inspection | No text read as low contrast in any capture. The palette contrast tests from #451 still apply. The review measured contrast only for the translucent pane (see the translucency row). |
| Larger text | Finding | The app cannot enlarge text alone. It has no text size setting, and GPUI's Linux backend ignores the desktop text scaling factor. Filed as [#534](https://github.com/1fach/einfach-mail/issues/534). At a whole-UI scale of 1.25 and 1.5, every view kept its layout. The only defect was the clipped preview line from #530. |
| Keyboard navigation and visible focus | Finding | The window opens with no keyboard focus, so Tab, Escape, and arrow keys do nothing until a click. Hyprland delivered the Tab press and release to the surface, and a throwaway headless test confirmed that the Tab key moves focus only after something is focused. Filed as [#529](https://github.com/1fach/einfach-mail/issues/529). Native traversal after a click and the focus ring could not be checked, because the session cannot inject clicks. Headless tests cover the tab order and ring contrast. Follow-up: [PR #549](https://github.com/1fach/einfach-mail/pull/549) gives the window an initial focus and a headless test presses Tab on a new window. A native check of the focus ring is still open. |
| Scrolling | Not verified natively | The session cannot inject wheel events, and keyboard scrolling needs focus (#529). The Calendar grid opened at 08:00 with a visible scrollbar, which shows the scroll container works. Account setup continues below the viewport with a partly visible Exchange Server card and no visible scrollbar. Headless tests scroll the setup form and the permission disclosure into view. |
| Recovery states | Finding | The `mail-sync-recovery` scenario shows cached mail and a retry path. The failure is a truncated, muted caption in the header with no icon. Filed as [#532](https://github.com/1fach/einfach-mail/issues/532). The empty reader of the read-only account shows a notice about archiving, moving, and deleting, which that account cannot do. Filed as [#533](https://github.com/1fach/einfach-mail/issues/533). Evidence: [`review-296-mail-sync-recovery-light.png`](../evidence/review-296-mail-sync-recovery-light.png) and [`review-296-sync-error-compact-dark.png`](../evidence/review-296-sync-error-compact-dark.png). The preview has no offline or calendar-error scenario, so those states rely on headless tests. |
| Linux system decorations, opaque reader and calendar | Pass, with one finding | The app requests server-side decorations, and Hyprland configures them (`zxdg_toplevel_decoration_v1.configure(2)` in a `WAYLAND_DEBUG` trace). On Hyprland that means a border and shadow with no title bar, which is the compositor's convention. The reader, message list, calendar, and pages are opaque in every capture. The window sets no title and no application ID, so Hyprland reports an empty class and title. Filed as [#531](https://github.com/1fach/einfach-mail/issues/531). |
| Translucency (#274) and the opaque fallback | Pass | With `EINFACH_MAIL_EXPERIMENTAL_TRANSLUCENCY=1`, only the navigation pane and the rail show the wallpaper. Settings, Accounts, account setup, the Exchange Server form, the reader, Mail recovery, and Calendar keep opaque content. The open navigation pane uses the opaque popover surface by design. Without the variable, every view is opaque. Owner decision on 2026-11-16: the app keeps `WindowBackgroundAppearance::Transparent` with no `Blurred` mode and no compositor-specific code, so missing blur is not a defect. The blur in these captures comes from Hyprland's own `decoration.blur` setting, not from the app. Over this wallpaper, primary pane text measured at least 11.5:1 in dark and 12.3:1 in light against every sampled pane pixel. A plain see-through pane over a busy wallpaper without compositor blur was not tested, because the review did not change the Hyprland config. Settings and Accounts in this mode were captured for the first time: [`review-296-translucency-settings-accounts.png`](../evidence/review-296-translucency-settings-accounts.png). No sheet or dialog was captured in this mode, because opening one needs a click or keyboard focus (#529). |
| Synthetic data only | Pass | Every capture shows only the synthetic preview window and the wallpaper. See the privacy log below. |
| Findings recorded and fixes filed as focused issues | Pass | This page, plus the follow-up issues below. |
| Screen-reader behavior | Deferred (owner priority) | Not attempted. Tracked by #9 and #22. |

## Follow-up issues

All are sub-issues of #296 in the M10 milestone.

- [#529](https://github.com/1fach/einfach-mail/issues/529) The workspace opens with no keyboard focus, so Tab does nothing until a click (bug).
- [#530](https://github.com/1fach/einfach-mail/issues/530) The message preview line clips descenders (bug).
- [#531](https://github.com/1fach/einfach-mail/issues/531) The Linux window has no title or application ID (bug).
- [#532](https://github.com/1fach/einfach-mail/issues/532) A mail sync failure shows only as truncated header text (bug).
- [#533](https://github.com/1fach/einfach-mail/issues/533) Read-only Mail shows a sync notice about archiving, moving, and deleting (bug).
- [#534](https://github.com/1fach/einfach-mail/issues/534) Let people enlarge text on Linux (enhancement).
- [#535](https://github.com/1fach/einfach-mail/issues/535) Make the Microsoft 365 requested-access disclosure scannable (enhancement).
- [#536](https://github.com/1fach/einfach-mail/issues/536) Show multi-day timed events in the Calendar all-day row (enhancement). PR #526 recorded this limitation. The preview has no such event, so the issue rests on the source.
- [#537](https://github.com/1fach/einfach-mail/issues/537) Cap the Calendar all-day row with a "+N more" control (enhancement). PR #526 recorded this limitation too.

## Observations not filed

- In Accounts, Settings, and setup, the wide navigation pane is empty below the account identity. It reads as intentional space, not as a missing control.
- The compact agenda does not mark today's group. The week grid does, with a filled date.
- A message row with no preview keeps an empty third line so every row has the same height.

## Privacy log

- One frame was deleted. A Noctalia wallpaper-picker panel opened over the preview during an early key test. It showed wallpaper thumbnails, not personal data, but it was not the preview window. After that, the capture guard also refused to capture while any extra layer surface was open.
- Two captures were skipped by the guard, because the focused window was another application on a different workspace. No image was written for them.
- During the run the active workspace changed from the empty workspace 9 to the empty workspace 3, outside the review. Later captures opened there, still with only the wallpaper behind the window.
- Every kept frame was viewed before use. All show the preview window with `example.test` data, and the translucent captures also show the blurred wallpaper.
- The review moved the pointer to the bottom-right corner of the monitor and did not restore its earlier position. It returned the display to workspace 2, where it started. The Hyprland configuration was only read, never changed.
