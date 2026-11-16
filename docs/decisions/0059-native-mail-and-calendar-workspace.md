# ADR 0059: Use a shared, adaptive mail and calendar workspace

- Status: Accepted; the navigation selection and destination placement are amended by [ADR 0066](0066-fluent-visual-language-and-navigation.md); the translucency decision is amended on 2026-11-16, and the same day a Settings switch replaces its environment variable (see Amendments)
- Date: 2026-11-10
- Owners: Einfach Mail maintainers

## Context

The Linux desktop currently opens Accounts first. It replaces that view with either Mail or Calendar, and each child view adds its own header and return button. The root `Workspace` owns the shared `AccountSession`; the mail and calendar views receive workflow-specific session ports. The accepted session boundary must remain intact when navigation changes. See [ADR 0043](0043-per-account-mail-and-calendar-session.md).

The supplied Wino Mail screenshots show persistent navigation, a dense message list beside a reading pane, and separate account and preference sections. Use them as references for hierarchy and density, not as pixel specifications. The screenshots use a dark theme and a custom Windows title bar; the Linux app follows GPUI Kit themes and system window decorations. The project already has native mail reading, a weekly calendar, account connection, and account details. The first release supports one active account at a time; see [ADR 0060](0060-one-active-account-first-release.md). Global mail search, People, and To Do remain out of scope.

The design should borrow the Windows mail workspace's clear hierarchy and density while keeping Linux window decorations and keyboard behavior. Windows materials do not map directly to Linux. Microsoft describes Mica as an opaque window material and Acrylic as a translucent material for transient surfaces. GPUI Kit 0.9 uses GPUI Fast 0.1.13 (the lockfile now pins 0.1.14), which exposes whole-window `Opaque`, `Transparent`, and `Blurred` backgrounds. On Linux, Wayland blur depends on compositor protocol support, while X11 exposes transparency without an application-controlled blur effect. GPUI does not provide per-element desktop backdrop blur.

## Decision

- Keep one shared desktop window with persistent destinations for Mail, Calendar, Accounts, and Settings. Show a destination only when it has working behavior. Add Settings to the visible navigation with the first persisted preference in issue #273. Store app-wide appearance in the Linux XDG config directory, separate from account credentials and the encrypted mail cache; System follows the active window's appearance. Use the system title bar on Linux.
- Use a Wino-inspired mail workspace with one contextual navigation pane, a message list, and a reading pane. Put the current account identity and its folders in the contextual pane. Keep the app destinations in that pane rather than adding a fourth permanent column.
- Use GPUI Kit semantic theme tokens in light and dark appearances. Keep hierarchy clear through spacing and grouping before color. Show navigation selection with the selected item's own surface and foreground, not a one-sided accent stripe.
- Give the main regions minimum, preferred, and maximum widths. At narrow widths, collapse the contextual pane or reading pane while preserving a clear keyboard path back to it. Keep selection and message identity stable when panes change.
- Keep the one-active-account scope from [ADR 0060](0060-one-active-account-first-release.md). Show the active account identity without a selector or add-account control.
- Place the existing weekly agenda inside the shared shell. Preserve its one-listbox keyboard behavior from [ADR 0042](0042-keyboard-navigation-for-calendar-agenda.md).
- Use GPUI Kit semantic theme tokens for surfaces and text. Keep message text and large work panes opaque. Limit translucency to transient overlays and compact navigation surfaces where it helps show their relationship to the content. Use a maintained GPUI API for any material effect. Defer the effect if Linux support needs a renderer fork or custom blur code.
- Treat a Linux blurred window backdrop as an optional platform effect, not a requirement. Keep an opaque fallback for unsupported compositors and transparency settings. Do not rely on X11 blur or ship a window effect before it has been reviewed in a real Linux session.
- Show only destinations and controls that perform a supported action. Defer People, To Do, global search, and settings that do not have real persisted behavior.

## Alternatives

| Layout | Benefits | Costs |
| --- | --- | --- |
| One Wino-style contextual pane, message list, and reader | Keeps the main mail task visible and fits the supplied screenshots without adding another permanent column. | The pane must combine app destinations with the current account's folders. Its narrow-width behavior needs deliberate design. |
| Separate app rail, account/folder pane, message list, and reader | Separates global destinations from mail folders. | Four permanent regions leave less room for the message list and reader at ordinary desktop sizes. |
| Two-pane list and separate message screen | Works at narrow widths with little resizing. | Hides the message list while reading and makes desktop scanning slower. |

Choose the first layout for a comfortable desktop window. Use the third layout as the narrow-window fallback. Do not keep the second layout expanded at all widths.

## Consequences

- The app shell owns destination selection, session-open errors, and the shared account session. The account feature owns account operations and requests sign-out through the workspace. Mail and Calendar remain application workflow clients.
- Mail and Calendar share navigation and window chrome. Their feature state stays in their existing views until implementation shows a clear owner for a shared state value.
- Mail pane splits need user-resizable limits and a sensible compact-width transition. Persist split sizes only after the layout proves they represent a useful user preference.
- Account navigation shows the one active identity and cannot imply that multiple accounts can be connected or switched. Issue #272 owns the account-detail UI.
- Translucency is progressive enhancement. If GPUI or the compositor cannot provide it, the app uses the same theme-aware opaque surface and remains readable.
- Real-window layout and compositor behavior still need local Linux review. Do not use real mailbox or calendar data for screenshots or tests.

## Implementation sequence

The [synthetic layout comparison](../design/native-workspace-options.svg) sketches the three options considered here. Track acceptance criteria in [M10 milestone 9](https://github.com/1fach/einfach-mail/milestone/9):

1. [Issue #268](https://github.com/1fach/einfach-mail/issues/268) records the one-active-account first-release decision.
2. [Issue #269](https://github.com/1fach/einfach-mail/issues/269) establishes persistent navigation and is the first implementation issue.
3. [Issues #270 and #271](https://github.com/1fach/einfach-mail/milestone/9) move Mail and Calendar into the shell.
4. [Issues #278 and #279](https://github.com/1fach/einfach-mail/milestone/9) handle narrow Mail and Calendar layouts after their desktop layouts.
5. [Issue #272](https://github.com/1fach/einfach-mail/issues/272) presents connected-account details. [Issue #280](https://github.com/1fach/einfach-mail/issues/280) presents account setup and permission review.
6. [Issue #273](https://github.com/1fach/einfach-mail/issues/273) adds the first working Settings destination and appearance preference.
7. [Issue #274](https://github.com/1fach/einfach-mail/issues/274) evaluates selective Linux translucency after the shell and pane work.

## Amendments

### 2026-11-16: Plain GPUI transparency, no blur, no display-server gate

Correction: the Linux build uses `gpui-pre-linux` 0.3.12, not GPUI Fast. The `gpui-fast` file citations in this section are checked against `gpui-pre-linux` 0.3.12 in [the Settings switch amendment](#2026-11-16-a-settings-switch-replaces-the-environment-variable). The code matches, and the cited line numbers are off by one or two. The citations themselves are not rewritten.

The owner decided on [#274](https://github.com/1fach/einfach-mail/issues/274) that the opt-in translucent navigation pane uses only GPUI's own `WindowBackgroundAppearance::Transparent`. This supersedes the two bullets above about a blurred backdrop and the Wayland-only prototype. Issue [#538](https://github.com/1fach/einfach-mail/issues/538) carries it out.

- No blur. Einfach Mail does not request `Blurred`, a compositor blur protocol, or any compositor-specific effect.
- No display-server or compositor-specific handling. `EINFACH_MAIL_EXPERIMENTAL_TRANSLUCENCY=1` alone decides on every Linux session. The `WAYLAND_DISPLAY` check is removed. Opaque stays the default, and non-Linux targets stay opaque.
- The content panes stay opaque. Only the navigation pane and rail are tinted.

What gpui-fast 0.1.14 (a version that `Cargo.lock` lists and the Linux build does not use) does for `Transparent` and `Blurred` on X11, read from source and not tried in a session:

- `Transparent` and `Blurred` take the same path. `X11WindowState::is_transparent` is true for anything but `Opaque` (`gpui-fast-linux-0.1.14/src/linux/x11/window.rs:300-302`). The X11 backend has no blur.
- Every X11 window asks for a 32-bit ARGB visual at creation, whatever the appearance. It logs a warning and falls back to the inherited visual when the screen has none (`window.rs:489-497`, visual search `find_visuals` at `window.rs:173-225`).
- `Transparent` changes only the wgpu surface alpha mode: `update_transparency` switches between the transparent mode (premultiplied, else inherit) and the opaque mode (`gpui-fast-wgpu-0.1.14/src/wgpu_renderer.rs:1092-1121`, modes picked at `:436-446`).
- The backend checks for a compositing manager (`check_compositor_present`, `client.rs:2315-2382`) but uses it only to decide on client-side decorations (`client.rs:421-423`). It does not gate transparency. With no compositor the app still requests alpha, and the alpha is not composited against the desktop.
- Inference, not verified: without a compositor, the X server most likely shows the premultiplied transparent pixels over black, so the pane looks dark instead of showing the desktop. The flag is opt-in and the default stays opaque, so this affects only users who set it.

### 2026-11-16: Native `Blurred` backdrop, still no app-side compositor code

Correction: the Linux build uses `gpui-pre-linux` 0.3.12, not GPUI Fast. The `gpui-fast` file citations in this section are checked against `gpui-pre-linux` 0.3.12 in [the Settings switch amendment](#2026-11-16-a-settings-switch-replaces-the-environment-variable). The code matches, and the cited line numbers are off by one or two. The citations themselves are not rewritten.

The owner approved GPUI's native blurred backdrop on 2026-11-16, because GPUI provides it and the app adds nothing of its own. Issue [#541](https://github.com/1fach/einfach-mail/issues/541) carries it out. This supersedes the "No blur" bullet in the amendment above. The opt-in translucent navigation pane now requests `WindowBackgroundAppearance::Blurred` instead of `Transparent`.

- Einfach Mail still contains no compositor-specific code. It sets one window appearance, and GPUI decides how to ask the compositor. The `EINFACH_MAIL_EXPERIMENTAL_TRANSLUCENCY=1` opt-in, the opaque default, the opaque content panes, and the lack of a display-server gate are unchanged.
- Where the compositor lacks the protocol, `Blurred` falls back to plain see-through, the same as `Transparent` today. On X11 it is always plain see-through.

What gpui-fast 0.1.14 does for `Blurred`, read from source and not tried in a session:

- Wayland, `update_window` (`gpui-fast-linux-0.1.14/src/linux/wayland/window.rs:2476`) prefers `ext-background-effect` when the compositor offers the global (`:2520-2541`). It creates the effect object once and sets the blur region to the window area with rounded corners.
- If that global is missing, it falls back to `org_kde_kwin_blur` (`:2544-2556`). The comment at `:2514-2519` notes that KDE Plasma 6.7 no longer supports the kde-blur protocol.
- If neither global is bound, nothing is requested. The client binds both optionally (`wayland/client.rs:314-315`), so a missing protocol is not an error.
- Switching back to another appearance destroys the effect object (`:2541-2543`, `:2552-2555`).
- X11 treats `Blurred` like `Transparent`. `is_transparent` is true for anything but `Opaque` (`x11/window.rs:300-302`), and nothing else reads `Blurred` there. There is no blur on X11.
- Hyprland 0.57 support for `ext-background-effect` is unknown. Without it the pane looks as it did under `Transparent`.

### 2026-11-16: A Settings switch replaces the environment variable

The owner decided on [#545](https://github.com/1fach/einfach-mail/issues/545) that people turn the translucent navigation pane on in Settings, not with an environment variable that nobody can find. This supersedes every mention of `EINFACH_MAIL_EXPERIMENTAL_TRANSLUCENCY=1` above. The variable, its constant and its tests are removed.

- Settings has a sidebar in the navigation pane, like Mail's folders and modeled on Wino Mail's sectioned settings pane. Its sections are Appearance, with the existing theme choice, and Experimental, with one switch, **Translucent navigation pane**. A section is listed only when it holds a working setting, so Experimental is listed only on Linux.
- The switch is off by default. It is saved with the appearance in the same XDG file, `preferences.json`, as `"navigation_surface": "opaque"` or `"translucent"`. A file without the field loads as opaque. A file that cannot be read, including one with an unknown value, loads as System and opaque with the existing warning, and the file is kept until the next change saves over it.
- The switch applies at once. It sets the window background, clears or restores the GPUI Kit `Root` surface, and repaints the pane and rail. No restart is needed.
- Everything else from the amendments above stands: the `Blurred` request, no compositor-specific code, no display-server gate, and opaque content panes.
- The `ui-preview` build starts translucent with `EINFACH_MAIL_UI_PREVIEW_NAVIGATION_SURFACE=translucent`, which seeds its temporary settings file like `EINFACH_MAIL_UI_PREVIEW_APPEARANCE`.

The Linux build does not use GPUI Fast. `cargo tree -i gpui-fast` is empty for the desktop crate, and `gpui-kit` 0.9.1 takes its Linux platform from `gpui-pre-linux` 0.3.12. The two amendments above cite `gpui-fast-linux` 0.1.14, whose Linux window code matches `gpui-pre-linux` 0.3.12 in the parts they describe. Runtime changes in `gpui-pre`, read from source:

- `Window::set_background_appearance` forwards to the platform window at any time (`gpui-pre-0.3.12/src/window.rs:3295-3298`). GPUI uses the same call when it opens a window (`window.rs:1727`).
- Wayland. The window stores the new value, calls `update_window` and requests a redraw (`gpui-pre-linux-0.3.12/src/linux/wayland/window.rs:1917-1925`). `update_window` switches the renderer's alpha mode (`:2439-2444`), sets or clears the opaque region (`:2470-2476`), creates or destroys the `ext-background-effect` blur (`:2483-2505`), or uses the KDE blur protocol instead (`:2507-2519`).
- X11. The window stores the new value and calls `update_transparency` (`x11/window.rs:1625-1629`), which switches the renderer's alpha mode (`:298-307`). The ARGB visual is chosen when the window is created, whatever the background (`:487-494`), so a later switch to `Blurred` has an alpha channel to use. X11 does not request a redraw itself. The workspace notifies after the change, which redraws the window.
- The renderer reconfigures the surface with the new alpha mode and rebuilds its pipelines (`gpui-pre-wgpu-0.3.12/src/wgpu_renderer.rs:1085-1114`).
- GPUI Kit's `Root` keeps its style as a public `StyleRefinement` (`gpui-base-0.9.1/src/root.rs:120-123`, `:241-245`) and applies it on every render (`:272`). Setting `background` to transparent, or back to `None` for the theme background, takes effect on the next frame.

Headless GPUI tests pin the switch: it is off by default, it saves the setting, and it clears and restores the `Root` background. The window background itself is not observable headless, because the test platform ignores `set_background_appearance`. A real-window check of the live switch on Wayland and X11 is still open.

## Sources

- [Wino Mail source repository](https://github.com/bkaankose/Wino-Mail), used as a layout reference only
- [Microsoft: Mica material](https://learn.microsoft.com/en-us/windows/apps/design/style/mica)
- [Microsoft: Acrylic material](https://learn.microsoft.com/en-us/windows/apps/design/style/acrylic)
- [Microsoft: Windows app design best practices](https://learn.microsoft.com/en-us/windows/apps/get-started/best-practices)
- [GPUI Fast `WindowBackgroundAppearance`](https://docs.rs/gpui-fast/0.1.14/gpui/platform/enum.WindowBackgroundAppearance.html)
- [GPUI Fast Linux Wayland window source](https://github.com/longbridge/gpui-fast)
- [GPUI Kit issue #3598: Proposal for in-window backdrop materials](https://github.com/longbridge/gpui-kit/issues/3598)
- [GPUI Kit design guides](../../.agents/skills/gpui-kit-design-guides/references/design-guides.md)
- [GPUI Kit coding guides](../../.agents/skills/gpui-kit/references/coding-guides.md)
- [ADR 0042: Use one listbox for weekly agenda navigation](0042-keyboard-navigation-for-calendar-agenda.md)
- [ADR 0043: Use one per-account mail and calendar session](0043-per-account-mail-and-calendar-session.md)
- [ADR 0060: Support one active account in the first release](0060-one-active-account-first-release.md)
