use gpui_kit::component::{ActiveTheme, ColorTokens, Disableable};
use gpui_kit::{Context, IntoElement, Render, Window, div, prelude::*, rems};

use crate::components::{InfoBar, NavigationPaneMode, keyboard_focus};
use crate::features::{
    SettingsSection, SettingsViewState, account_cache_open_error_message, render_settings,
};
use einfach_mail_application::AccountCacheOpenError;

use super::Workspace;
use super::navigation_pane::{FocusAfterClose, PanePresentation};
use super::state::WorkspaceContent;

impl<P: einfach_mail_application::AccountProvider + 'static> Workspace<P> {
    fn render_workspace_content(
        &self,
        colors: ColorTokens,
        window: &Window,
        cx: &mut Context<Self>,
    ) -> impl IntoElement {
        match &self.content {
            WorkspaceContent::Mail { view, .. } => {
                div().size_full().child(view.clone()).into_any_element()
            }
            WorkspaceContent::Calendar { view, .. } => {
                div().size_full().child(view.clone()).into_any_element()
            }
            WorkspaceContent::Settings(section) => {
                self.render_settings_workspace_content(*section, window, cx)
            }
            WorkspaceContent::Accounts | WorkspaceContent::Opening(_) => {
                self.render_account_workspace_content(colors, window)
            }
        }
    }

    fn render_account_workspace_content(
        &self,
        colors: ColorTokens,
        window: &Window,
    ) -> gpui_kit::AnyElement {
        let notices = self.account_workspace_notices(window);
        div()
            .size_full()
            .flex()
            .flex_col()
            .bg(colors.background)
            .child(div().flex_1().min_h_0().child(self.account_view.clone()))
            .children(notices)
            .into_any_element()
    }

    fn account_workspace_notices(&self, window: &Window) -> Option<gpui_kit::Div> {
        let error = self.session_open_error;
        let opening = self.content.opening_kind();
        if error.is_none() && opening.is_none() {
            return None;
        }
        Some(
            div()
                .w_full()
                .max_w(rems(44.))
                .mx_auto()
                .flex()
                .flex_col()
                .gap_3()
                .px_8()
                .pb_8()
                .children(error.map(Self::render_session_open_error))
                .children(opening.map(|opening| Self::render_opening_progress(opening, window))),
        )
    }

    fn render_session_open_error(error: AccountCacheOpenError) -> impl IntoElement {
        InfoBar::alert(
            "account-cache-error",
            account_cache_open_error_message(error),
        )
    }

    fn render_opening_progress(
        opening: super::state::OpeningContent,
        window: &Window,
    ) -> impl IntoElement {
        let label = match opening {
            super::state::OpeningContent::Mail => "Opening mail…",
            super::state::OpeningContent::Calendar => "Opening calendar…",
        };
        div().flex().child(
            keyboard_focus::button("account-operation-progress", window)
                .debug_selector(|| "account-operation-progress".to_owned())
                .label(label)
                .loading(true)
                .disabled(true),
        )
    }

    fn render_settings_workspace_content(
        &self,
        section: SettingsSection,
        window: &Window,
        cx: &mut Context<Self>,
    ) -> gpui_kit::AnyElement {
        let state = SettingsViewState::new(
            section,
            self.appearance_settings.settings(),
            self.appearance_settings.notice(),
        );
        let on_appearance_change = cx.listener(|workspace, appearance, window, cx| {
            workspace.change_appearance(*appearance, window, cx);
        });
        let on_navigation_surface_change = cx.listener(|workspace, surface, window, cx| {
            workspace.change_navigation_surface(*surface, window, cx);
        });
        div()
            .size_full()
            .child(render_settings(
                state,
                window,
                move |appearance, window, cx| on_appearance_change(&appearance, window, cx),
                move |surface, window, cx| on_navigation_surface_change(&surface, window, cx),
            ))
            .into_any_element()
    }
}

impl<P: einfach_mail_application::AccountProvider + 'static> Workspace<P> {
    /// The element that tracks `focus_anchor`. It has no size, so no click lands on it and GPUI's
    /// click-to-focus cannot move focus to it.
    fn render_focus_anchor(&self) -> impl IntoElement {
        div()
            .id("focus-anchor")
            .track_focus(&self.focus_anchor)
            .absolute()
            .size_0()
    }
}

impl<P: einfach_mail_application::AccountProvider + 'static> Render for Workspace<P> {
    fn render(&mut self, window: &mut Window, cx: &mut Context<Self>) -> impl IntoElement {
        let colors = cx.theme().semantic_tokens().colors;
        let mode =
            NavigationPaneMode::for_window_width(window.bounds().size.width, window.rem_size());
        if mode == NavigationPaneMode::Expanded {
            self.navigation_pane.reset();
        }
        #[cfg(feature = "ui-preview")]
        self.navigation_pane.open_for_preview_if_requested(mode);
        if self.navigation_pane.focus_left_overlay(window, cx) {
            self.close_navigation_overlay(FocusAfterClose::Elsewhere, cx);
        }
        if self.navigation_pane.take_toggle_focus_request() {
            let toggle = self.navigation_pane.toggle_focus.clone();
            window.defer(cx, move |window, cx| toggle.focus(window, cx));
        }
        let presentation = PanePresentation::new(mode, self.navigation_pane.is_open());
        div()
            .id("workspace")
            .relative()
            .size_full()
            .flex()
            .child(self.render_focus_anchor())
            .when(
                presentation == PanePresentation::RailWithOverlay,
                |workspace| workspace.child(self.render_navigation_overlay(cx)),
            )
            .child(self.render_navigation(presentation, window, cx))
            .child(
                div()
                    .flex_1()
                    .min_w_0()
                    .min_h_0()
                    .h_full()
                    .overflow_hidden()
                    .bg(colors.background)
                    .child(self.render_workspace_content(colors, window, cx)),
            )
            .into_any_element()
    }
}
