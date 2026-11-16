use std::sync::Arc;

mod actions;
mod navigation_pane;
#[cfg(feature = "ui-preview")]
mod preview_start;
mod render;
mod state;

#[cfg(test)]
mod test_access;

#[cfg(test)]
mod tests;

use einfach_mail_application::{
    AccountCacheOpenError, AccountProvider, AccountSession, AccountSessionFactory,
};
use gpui_kit::{App, AppContext, Context, Entity, FocusHandle, Subscription, Task, Window};

use crate::features::{
    AccountServices, AccountView, AccountViewEvent, AppearancePreference, AppearanceSettingsState,
    MailPermissionRequester, SetupIssue,
};

pub(super) use navigation_pane::bind_navigation_pane_keys;
use state::WorkspaceContent;
#[cfg(test)]
pub(crate) use test_access::{WorkspaceTestContent, WorkspaceTestSection};

pub(crate) struct Workspace<P: AccountProvider + 'static> {
    account_view: Entity<AccountView<P>>,
    account_session_factory: Option<Arc<dyn AccountSessionFactory>>,
    mail_permission_requester: Option<Arc<dyn MailPermissionRequester>>,
    account_session: Option<Arc<dyn AccountSession>>,
    session_open_error: Option<AccountCacheOpenError>,
    content: WorkspaceContent,
    appearance_settings: AppearanceSettingsState,
    _appearance_subscription: Option<Subscription>,
    _account_view_subscription: Subscription,
    _account_view_observation: Subscription,
    /// The workspace's own focus target. It paints no ring and is no Tab stop, so focus can rest
    /// here without showing anything, and Tab then reaches the first control.
    focus_anchor: FocusHandle,
    _focus_lost_subscription: Option<Subscription>,
    mail_navigation_focus: FocusHandle,
    calendar_navigation_focus: FocusHandle,
    accounts_navigation_focus: FocusHandle,
    settings_navigation_focus: FocusHandle,
    navigation_pane: navigation_pane::PaneOverlayState,
    task: Option<Task<()>>,
    #[cfg(feature = "ui-preview")]
    preview_start: Option<preview_start::PreviewStartStep>,
    #[cfg(feature = "ui-preview")]
    _preview_message_observation: Option<Subscription>,
    #[cfg(feature = "ui-preview")]
    _preview_exchange_form_observation: Option<Subscription>,
}

impl<P: AccountProvider + 'static> Workspace<P> {
    /// Creates a workspace with no saved settings, so a settings change reports that it was not
    /// saved.
    #[cfg(test)]
    pub(crate) fn new(
        services: Result<AccountServices<P>, SetupIssue>,
        cx: &mut Context<Self>,
    ) -> Self {
        Self::build(services, AppearanceSettingsState::default(), cx)
    }

    fn build(
        services: Result<AccountServices<P>, SetupIssue>,
        appearance_settings: AppearanceSettingsState,
        cx: &mut Context<Self>,
    ) -> Self {
        let account_view = cx.new(|cx| AccountView::new(services, cx));
        let account_session_factory = account_view.read(cx).session_factory();
        let mail_permission_requester: Option<Arc<dyn MailPermissionRequester>> = account_view
            .read(cx)
            .workflow()
            .map(|workflow| -> Arc<dyn MailPermissionRequester> { workflow });
        let account_view_subscription = cx.subscribe(
            &account_view,
            |workspace, _, event: &AccountViewEvent, cx| workspace.on_account_view_event(event, cx),
        );
        let account_view_observation = cx.observe(&account_view, |_workspace, _, cx| {
            #[cfg(feature = "ui-preview")]
            _workspace.advance_preview_start(cx);
            cx.notify();
        });

        Self {
            account_view,
            account_session_factory,
            mail_permission_requester,
            account_session: None,
            session_open_error: None,
            content: WorkspaceContent::Accounts,
            appearance_settings,
            _appearance_subscription: None,
            _account_view_subscription: account_view_subscription,
            _account_view_observation: account_view_observation,
            focus_anchor: cx.focus_handle(),
            _focus_lost_subscription: None,
            mail_navigation_focus: cx.focus_handle().tab_stop(true),
            calendar_navigation_focus: cx.focus_handle().tab_stop(true),
            accounts_navigation_focus: cx.focus_handle().tab_stop(true),
            settings_navigation_focus: cx.focus_handle().tab_stop(true),
            navigation_pane: navigation_pane::PaneOverlayState::new(cx),
            task: None,
            #[cfg(feature = "ui-preview")]
            preview_start: None,
            #[cfg(feature = "ui-preview")]
            _preview_message_observation: None,
            #[cfg(feature = "ui-preview")]
            _preview_exchange_form_observation: None,
        }
    }
}

impl<P: AccountProvider + 'static> Workspace<P> {
    /// Creates the workspace for `window` and applies the theme of `appearance_settings`. The
    /// System appearance then follows the window's appearance.
    ///
    /// Focus starts on the workspace's anchor. When the focused element is no longer rendered,
    /// focus moves to its nearest rendered focusable ancestor, or to the anchor. GPUI starts key
    /// dispatch at the tree root while nothing has focus, so the root's Tab handling needs one of
    /// the two to run.
    pub(crate) fn new_for_window(
        services: Result<AccountServices<P>, SetupIssue>,
        appearance_settings: AppearanceSettingsState,
        window: &mut Window,
        cx: &mut Context<Self>,
    ) -> Self {
        let mut workspace = Self::build(services, appearance_settings, cx);
        workspace.apply_appearance(window, cx);
        workspace.focus_anchor.focus(window, cx);
        workspace._focus_lost_subscription =
            Some(cx.on_focus_lost(window, |workspace, window, cx| {
                workspace.restore_focus(window, cx);
            }));
        workspace._appearance_subscription = Some(cx.observe_window_appearance(
            window,
            |workspace, window, cx| {
                if workspace.appearance_settings.settings().appearance
                    == AppearancePreference::System
                {
                    workspace.apply_appearance(window, cx);
                }
            },
        ));
        workspace
    }

    #[cfg(test)]
    pub(crate) fn new_with_appearance_store_for_test(
        services: Result<AccountServices<P>, SetupIssue>,
        store: std::io::Result<crate::features::AppearanceSettingsStore>,
        window: &mut Window,
        cx: &mut Context<Self>,
    ) -> Self {
        Self::new_for_window(services, AppearanceSettingsState::load(store), window, cx)
    }

    fn restore_focus(&self, window: &mut Window, cx: &mut App) {
        window
            .focus_lost_restore_target(cx)
            .unwrap_or_else(|| self.focus_anchor.clone())
            .focus(window, cx);
    }

    fn apply_appearance(&mut self, window: &mut Window, cx: &mut Context<Self>) {
        let mode = self
            .appearance_settings
            .settings()
            .appearance
            .theme_mode(window.appearance());
        gpui_kit::component::Theme::change(mode, Some(window), cx);
    }
}
