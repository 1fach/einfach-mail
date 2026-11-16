//! Renders the navigation pane in each of its presentations.

use gpui_kit::component::{ActiveTheme, ColorTokens, StyledExt, ThemeStyled as _, avatar::Avatar};
#[cfg(test)]
use gpui_kit::test::TestSupportExt as _;
use gpui_kit::{
    AnyElement, Context, IntoElement, MouseButton, Role, Window, deferred, div, prelude::*,
};

use crate::components::{AppIcon, NavItem, NavigationPaneMode};
use crate::features::render_section_navigation;

use super::super::Workspace;
use super::super::state::{WorkspaceContent, WorkspaceSection};
use super::{CloseNavigationPane, FocusAfterClose, NAVIGATION_PANE_CONTEXT, PanePresentation};

/// Where the destination switcher puts its items.
#[derive(Clone, Copy)]
enum SwitcherLayout {
    /// Side by side across the full pane.
    Row,
    /// Stacked in the rail.
    Column,
}

/// Where the full pane sits.
#[derive(Clone, Copy)]
enum FullPanePlacement {
    /// Beside the content, taking width from it.
    Beside,
    /// Over the content and the rail, taking no width.
    Overlay,
}

impl<P: einfach_mail_application::AccountProvider + 'static> Workspace<P> {
    pub(in crate::app::workspace) fn render_navigation(
        &self,
        presentation: PanePresentation,
        window: &Window,
        cx: &mut Context<Self>,
    ) -> AnyElement {
        match presentation {
            PanePresentation::Expanded => self.render_full_pane(FullPanePlacement::Beside, cx),
            PanePresentation::Rail => self.render_rail(window, cx),
            PanePresentation::RailWithOverlay => self.render_rail_behind_overlay(cx),
        }
    }

    /// The full pane over the content and a scrim that closes it when clicked.
    ///
    /// It is the first child of the workspace so that its controls come first in the tab order,
    /// and deferred so that it paints above the content that follows it.
    pub(in crate::app::workspace) fn render_navigation_overlay(
        &self,
        cx: &mut Context<Self>,
    ) -> AnyElement {
        let scrim = div()
            .id("workspace-navigation-scrim")
            .absolute()
            .top_0()
            .left_0()
            .size_full()
            .bg(cx.theme().overlay)
            .occlude()
            .on_mouse_down(
                MouseButton::Left,
                cx.listener(|workspace, _, _, cx| {
                    workspace.close_navigation_overlay(FocusAfterClose::Toggle, cx)
                }),
            );
        deferred(
            div()
                .absolute()
                .top_0()
                .left_0()
                .size_full()
                .child(scrim)
                .child(self.render_full_pane(FullPanePlacement::Overlay, cx)),
        )
        .with_priority(1)
        .into_any_element()
    }

    fn render_full_pane(&self, placement: FullPanePlacement, cx: &mut Context<Self>) -> AnyElement {
        let theme = cx.theme();
        let pane = div()
            .id("workspace-navigation")
            .role(Role::Navigation)
            .aria_label("Main navigation")
            .w(NavigationPaneMode::Expanded.width())
            .h_full()
            .flex()
            .flex_col()
            .flex_shrink_0()
            .text_color(theme.sidebar_foreground);
        let pane = match placement {
            FullPanePlacement::Beside => pane
                .border_r_1()
                .border_color(theme.sidebar_border)
                .bg(self.navigation_background(theme.tokens.sidebar.into())),
            FullPanePlacement::Overlay => pane
                .popover_style(cx)
                .rounded_tl_none()
                .rounded_bl_none()
                .absolute()
                .top_0()
                .left_0()
                .occlude()
                .key_context(NAVIGATION_PANE_CONTEXT)
                .track_focus(&self.navigation_pane.overlay_focus)
                .on_action(cx.listener(|workspace, _: &CloseNavigationPane, _, cx| {
                    workspace.close_navigation_overlay(FocusAfterClose::Toggle, cx);
                })),
        };
        #[cfg(test)]
        let pane = pane.test_support();
        pane.child(self.render_pane_header(placement, cx))
            .child(self.render_contextual_navigation(cx))
            .child(self.render_destination_switcher(SwitcherLayout::Row, cx))
            .into_any_element()
    }

    /// The account identity, with the pane toggle in front of it in the overlay.
    fn render_pane_header(
        &self,
        placement: FullPanePlacement,
        cx: &mut Context<Self>,
    ) -> impl IntoElement {
        let identity = self
            .account_view
            .read(cx)
            .navigation_profile()
            .map(|profile| Self::render_active_account_identity(&profile, cx).into_any_element());
        match placement {
            FullPanePlacement::Beside => div().w_full().children(identity).into_any_element(),
            FullPanePlacement::Overlay => div()
                .w_full()
                .child(
                    div()
                        .w(NavigationPaneMode::Rail.width())
                        .p_2()
                        .child(self.render_pane_toggle(cx)),
                )
                .children(identity)
                .into_any_element(),
        }
    }

    /// The rail: the pane toggle, the section's primary action, and the destinations.
    fn render_rail(&self, window: &Window, cx: &mut Context<Self>) -> AnyElement {
        let rail = self
            .rail_shell(cx)
            .id("workspace-navigation")
            .role(Role::Navigation)
            .aria_label("Main navigation")
            .p_2()
            .gap_2();
        #[cfg(test)]
        let rail = rail.test_support();
        rail.child(self.render_pane_toggle(cx))
            .children(self.render_rail_action(window, cx))
            .child(div().flex_1())
            .child(self.render_destination_switcher(SwitcherLayout::Column, cx))
            .into_any_element()
    }

    /// The rail's footprint while the overlay covers it. The toggle and the destinations are in
    /// the overlay, so none of them is drawn twice.
    fn render_rail_behind_overlay(&self, cx: &mut Context<Self>) -> AnyElement {
        self.rail_shell(cx)
            .id("workspace-navigation-rail")
            .into_any_element()
    }

    fn rail_shell(&self, cx: &mut Context<Self>) -> gpui_kit::Div {
        let theme = cx.theme();
        div()
            .w(NavigationPaneMode::Rail.width())
            .h_full()
            .flex()
            .flex_col()
            .flex_shrink_0()
            .bg(self.navigation_background(theme.tokens.sidebar.into()))
            .text_color(theme.sidebar_foreground)
            .border_r_1()
            .border_color(theme.sidebar_border)
    }

    fn render_pane_toggle(&self, cx: &mut Context<Self>) -> NavItem {
        let label = if self.navigation_pane.is_open() {
            "Close navigation"
        } else {
            "Open navigation"
        };
        NavItem::icon_only("nav-pane-toggle", label, AppIcon::Menu)
            .track_focus(&self.navigation_pane.toggle_focus)
            .on_click(cx.listener(|workspace, _, window, cx| {
                workspace.toggle_navigation_overlay(window, cx);
            }))
    }

    /// The primary action of the open section, as an icon, when the account can do it.
    fn render_rail_action(&self, window: &Window, cx: &mut Context<Self>) -> Option<AnyElement> {
        match &self.content {
            WorkspaceContent::Mail {
                folder_navigation, ..
            } => folder_navigation.read(cx).render_rail_action(window, cx),
            WorkspaceContent::Calendar { navigation, .. } => {
                navigation.read(cx).render_rail_action(window, cx)
            }
            WorkspaceContent::Accounts
            | WorkspaceContent::Settings(_)
            | WorkspaceContent::Opening(_) => None,
        }
    }

    fn navigation_background(&self, sidebar: gpui_kit::Background) -> gpui_kit::Background {
        self.appearance_settings
            .settings()
            .navigation_surface
            .navigation_background(sidebar)
    }

    fn render_contextual_navigation(&self, cx: &mut Context<Self>) -> AnyElement {
        match &self.content {
            WorkspaceContent::Mail {
                folder_navigation, ..
            } => folder_navigation.clone().into_any_element(),
            WorkspaceContent::Calendar { navigation, .. } => navigation.clone().into_any_element(),
            WorkspaceContent::Settings(section) => {
                let on_select = cx.listener(|workspace, section, _, cx| {
                    workspace.close_navigation_overlay(FocusAfterClose::Toggle, cx);
                    workspace.select_settings_section(*section, cx);
                });
                render_section_navigation(
                    *section,
                    move |section, window, cx| on_select(&section, window, cx),
                    cx,
                )
            }
            WorkspaceContent::Accounts | WorkspaceContent::Opening(_) => {
                div().flex_1().into_any_element()
            }
        }
    }

    pub(in crate::app::workspace) fn render_active_account_identity(
        profile: &einfach_mail_domain::AccountProfile,
        cx: &mut Context<Self>,
    ) -> impl IntoElement {
        let colors = cx.theme().semantic_tokens().colors;
        let identity = div()
            .id("active-account-identity")
            .role(Role::Group)
            .aria_label(format!("Active account: {}", profile.label()))
            .w_full()
            .flex()
            .items_center()
            .gap_3()
            .px_5()
            .py_3()
            .child(Avatar::new().name(profile.label().to_owned()).size_8())
            .child(Self::render_active_account_details(profile, colors));
        #[cfg(test)]
        let identity = identity.test_support();
        identity
    }

    fn render_active_account_details(
        profile: &einfach_mail_domain::AccountProfile,
        colors: ColorTokens,
    ) -> impl IntoElement {
        let mailbox_address = profile
            .mailbox()
            .map(|mailbox| mailbox.address().to_owned())
            .filter(|address| !profile.label().eq_ignore_ascii_case(address));
        div()
            .min_w_0()
            .flex()
            .flex_col()
            .child(
                div()
                    .w_full()
                    .text_sm()
                    .font_semibold()
                    .truncate()
                    .child(profile.label().to_owned()),
            )
            .when_some(mailbox_address, |details, address| {
                details.child(
                    div()
                        .w_full()
                        .text_xs()
                        .text_color(colors.muted_foreground)
                        .truncate()
                        .child(address),
                )
            })
    }

    fn render_destination_switcher(
        &self,
        layout: SwitcherLayout,
        cx: &mut Context<Self>,
    ) -> impl IntoElement {
        let switcher = div()
            .id("workspace-destination-switcher")
            .role(Role::Group)
            .aria_label("Destinations")
            .flex()
            .gap_1()
            .border_t_1()
            .border_color(cx.theme().sidebar_border);
        let switcher = match layout {
            SwitcherLayout::Row => switcher.p_2(),
            SwitcherLayout::Column => switcher.flex_col().pt_2(),
        };
        #[cfg(test)]
        let switcher = switcher.test_support();
        switcher.children(
            [
                WorkspaceSection::Mail,
                WorkspaceSection::Calendar,
                WorkspaceSection::Accounts,
                WorkspaceSection::Settings,
            ]
            .map(|section| {
                let item = self.render_navigation_item(section, cx);
                match layout {
                    SwitcherLayout::Row => div().flex_1().min_w_0().child(item).into_any_element(),
                    SwitcherLayout::Column => item.into_any_element(),
                }
            }),
        )
    }

    fn render_navigation_item(&self, section: WorkspaceSection, cx: &mut Context<Self>) -> NavItem {
        let (id, label, icon) = section.navigation_identity();
        NavItem::icon_only(id, label, icon)
            .selected(self.content.selected_section() == section)
            .unavailable(self.navigation_disabled_reason(section, cx))
            .track_focus(self.navigation_focus(section))
            .on_click(cx.listener(move |workspace, _, _, cx| {
                workspace.close_navigation_overlay(FocusAfterClose::Toggle, cx);
                workspace.navigate_to(section, cx);
            }))
    }
}
