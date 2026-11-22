use std::sync::Arc;

use einfach_mail_domain::{FolderReference, MailAction, MailFolder, UnreadCount};
use gpui_kit::component::{
    ActiveTheme, ColorTokens, Disableable, StyledExt, button::Button, scroll::ScrollableElement,
};
#[cfg(test)]
use gpui_kit::test::TestSupportExt as _;
use gpui_kit::{
    AnyElement, App, AsyncApp, Context, Entity, EventEmitter, FocusHandle, IntoElement, Render,
    Role, Subscription, Window, div, prelude::*,
};

use crate::components::keyboard_focus;
use crate::components::{
    ActionPresentation, AppIcon, NavItem, NavigationChosen, PaneAction, pane_action_button,
};

use super::folder_create::FolderCreateControl;
use super::folder_kind::{folder_icon, navigation_order};
use super::{
    CompactMailPane, FollowUpFlagUpdateStatus, MailView, MessageDetailState, MessageListState,
    MessageMoveStatus, ReadStateUpdateStatus, SyncStatus, WellKnownFolderActionStatus,
    load_folder_snapshot,
};

pub(crate) struct MailFolderNavigation {
    mail_view: Entity<MailView>,
    create_folder_focus: FocusHandle,
    _subscription: Subscription,
}

impl EventEmitter<NavigationChosen> for MailFolderNavigation {}

impl MailFolderNavigation {
    pub(crate) fn new(mail_view: Entity<MailView>, cx: &mut Context<Self>) -> Self {
        let _subscription = cx.observe(&mail_view, |_, _, cx| cx.notify());
        Self {
            mail_view,
            create_folder_focus: cx.focus_handle().tab_stop(true),
            _subscription,
        }
    }
}

impl MailView {
    pub(super) fn select_folder(&mut self, folder: FolderReference, cx: &mut Context<Self>) {
        if self.message_update_in_progress() {
            return;
        }
        self.compact_pane = CompactMailPane::MessageList;
        if self.selected_folder.as_ref() == Some(&folder) {
            cx.notify();
            return;
        }
        self.message_move_status = MessageMoveStatus::Idle;
        self.well_known_folder_action_status = WellKnownFolderActionStatus::Idle;
        self.selected_folder = Some(folder.clone());
        self.selected_folder_write_sync_required = true;
        self.sync_state = None;
        self.message_list_state = MessageListState::Loading;
        self.message_detail_state = MessageDetailState::Empty;
        self.read_state_update = ReadStateUpdateStatus::Idle;
        self.follow_up_flag_update = FollowUpFlagUpdateStatus::Idle;
        self.junk_status_update = super::JunkStatusUpdateStatus::Idle;
        self.set_messages(Vec::new());
        let workflow = Arc::clone(&self.workflow);
        self.message_task = Some(cx.spawn(async move |this, cx: &mut AsyncApp| {
            let snapshot = load_folder_snapshot(workflow.as_ref(), &folder).await;
            let _ = this.update(cx, |view, cx| {
                if view.selected_folder.as_ref() != Some(&folder) {
                    return;
                }
                match snapshot {
                    Ok(snapshot) => {
                        view.set_messages(snapshot.messages);
                        view.sync_state = snapshot.sync_state;
                        view.selected_folder_write_sync_required =
                            snapshot.folder_write_sync_required;
                        view.message_list_state = MessageListState::Ready;
                        view.message_detail_state = MessageDetailState::Empty;
                    }
                    Err(error) => {
                        view.message_list_state = MessageListState::Failed(error);
                    }
                }
                view.message_task = None;
                cx.notify();
            });
        }));
        cx.notify();
    }

    /// Shows the folders a cache read returned after a write, so the unread counts follow the
    /// rows. `None` means the read failed, and the folders on screen stay.
    pub(super) fn apply_refreshed_folders(&mut self, folders: Option<Vec<MailFolder>>) {
        if let Some(folders) = folders {
            self.folders = folders;
        }
    }
}

impl Render for MailFolderNavigation {
    fn render(&mut self, window: &mut Window, cx: &mut Context<Self>) -> impl IntoElement {
        let state = self.folder_navigation_state(cx);
        let colors = cx.theme().semantic_tokens().colors;
        let folder_list = self.render_folder_list(&state, colors, cx);
        self.render_folder_navigation(&state, folder_list, colors, window, cx)
    }
}

struct FolderNavigationState {
    folders: Vec<MailFolder>,
    selected_folder: Option<FolderReference>,
    folder_actions_disabled: bool,
    empty_state_label: &'static str,
    new_mail: Option<NewMailControl>,
    create_folder: Option<FolderCreateControl>,
}

/// The "New mail" button, present only when the account can send.
struct NewMailControl {
    label: &'static str,
    disabled: bool,
}

fn new_mail_button(
    control: &NewMailControl,
    presentation: ActionPresentation,
    window: &Window,
) -> Button {
    let action = PaneAction {
        id: "new-mail-message",
        icon: AppIcon::NewMail,
        label: control.label,
        disabled: control.disabled,
    };
    pane_action_button(&action, presentation, window)
        .debug_selector(|| "new-mail-message".to_owned())
}

fn new_mail_control(mail_view: &MailView) -> Option<NewMailControl> {
    mail_view
        .profile
        .capabilities()
        .mail()
        .supports(MailAction::Send)
        .then(|| NewMailControl {
            label: if matches!(&mail_view.pending_send, Ok(Some(_))) {
                "Resolve send"
            } else {
                "New mail"
            },
            disabled: mail_view.sync_status.is_sync_active(),
        })
}

impl MailFolderNavigation {
    fn folder_navigation_state(&self, cx: &mut Context<Self>) -> FolderNavigationState {
        self.mail_view
            .read_with(cx, |mail_view, _| FolderNavigationState {
                folders: navigation_order(mail_view.folders.clone()),
                selected_folder: mail_view.selected_folder.clone(),
                folder_actions_disabled: mail_view.message_update_in_progress(),
                empty_state_label: match &mail_view.sync_status {
                    SyncStatus::LoadingCache | SyncStatus::Syncing | SyncStatus::Rebuilding => {
                        "Loading folders…"
                    }
                    SyncStatus::Failed(_) => "Folders unavailable.",
                    SyncStatus::Idle | SyncStatus::UpToDate => "No visible folders.",
                },
                new_mail: new_mail_control(mail_view),
                create_folder: mail_view.folder_create_control(),
            })
    }

    /// New mail as an icon-only button for the navigation rail, or `None` when the account cannot
    /// send. The rail has no folder list, so nothing in it needs to hear that the button was used.
    pub(crate) fn render_rail_action(&self, window: &Window, cx: &App) -> Option<AnyElement> {
        let control = new_mail_control(self.mail_view.read(cx))?;
        let mail_view = self.mail_view.downgrade();
        Some(
            new_mail_button(&control, ActionPresentation::IconOnly, window)
                .on_click(move |_, window, cx| {
                    if let Some(mail_view) = mail_view.upgrade() {
                        mail_view.update(cx, |view, cx| view.open_composer(window, cx));
                    }
                })
                .into_any_element(),
        )
    }

    fn render_new_mail_button(
        &self,
        control: &NewMailControl,
        window: &Window,
        cx: &mut Context<Self>,
    ) -> impl IntoElement {
        new_mail_button(control, ActionPresentation::Labeled, window).on_click(cx.listener(
            |navigation, _, window, cx| {
                navigation
                    .mail_view
                    .update(cx, |view, cx| view.open_composer(window, cx));
                let chosen = NavigationChosen::after_action(window, cx);
                cx.emit(chosen);
            },
        ))
    }

    fn render_create_folder_button(
        &self,
        control: &FolderCreateControl,
        window: &Window,
        cx: &mut Context<Self>,
    ) -> impl IntoElement {
        keyboard_focus::button("mail-folder-create", window)
            .track_focus(&self.create_folder_focus)
            .debug_selector(|| "mail-folder-create".to_owned())
            .label(control.label)
            .loading(control.loading)
            .disabled(control.disabled)
            .on_click(cx.listener(|navigation, _, window, cx| {
                navigation.create_folder_focus.focus(window, cx);
                navigation
                    .mail_view
                    .update(cx, |view, cx| view.open_folder_create_dialog(window, cx));
            }))
    }

    fn render_folder_list(
        &self,
        state: &FolderNavigationState,
        colors: ColorTokens,
        cx: &mut Context<Self>,
    ) -> AnyElement {
        let mut folder_list = div()
            .id("mail-folder-list")
            .flex()
            .flex_col()
            .gap_1()
            .overflow_y_scrollbar();
        if state.folders.is_empty() {
            folder_list = folder_list.child(self.render_empty_folder_status(state, colors));
        }
        for folder in &state.folders {
            folder_list = folder_list.child(self.render_folder_item(folder, state, cx));
        }
        folder_list.flex_1().min_h_0().into_any_element()
    }

    fn render_empty_folder_status(
        &self,
        state: &FolderNavigationState,
        colors: ColorTokens,
    ) -> impl IntoElement {
        div()
            .id("mail-folder-status")
            .role(Role::Status)
            .px_3()
            .py_2()
            .text_sm()
            .text_color(colors.muted_foreground)
            .child(state.empty_state_label)
    }

    fn render_folder_item(
        &self,
        folder: &MailFolder,
        state: &FolderNavigationState,
        cx: &mut Context<Self>,
    ) -> impl IntoElement {
        let reference = folder.reference().clone();
        let selector = format!("folder:{}", reference.folder_id().as_str());
        let selected = state.selected_folder.as_ref() == Some(&reference);
        NavItem::new(
            selector,
            folder.display_name().to_owned(),
            folder_icon(folder.kind()),
        )
        .selected(selected)
        .unread_count(folder.unread_count().map(UnreadCount::get))
        .unavailable(
            state
                .folder_actions_disabled
                .then_some("Wait for the current mail update to finish."),
        )
        .on_click(cx.listener(move |navigation, _, _, cx| {
            navigation.mail_view.update(cx, |view, cx| {
                view.select_folder(reference.clone(), cx);
            });
            cx.emit(NavigationChosen::Selection);
        }))
    }

    fn render_folder_navigation(
        &self,
        state: &FolderNavigationState,
        folder_list: AnyElement,
        colors: ColorTokens,
        window: &Window,
        cx: &mut Context<Self>,
    ) -> AnyElement {
        let folders = div()
            .id("mail-folders")
            .role(Role::Group)
            .aria_label("Mail folders")
            .w_full()
            .flex_1()
            .min_h_0()
            .flex()
            .flex_col()
            .gap_1()
            .child(
                div()
                    .px_3()
                    .text_xs()
                    .font_semibold()
                    .text_color(colors.muted_foreground)
                    .child("Folders"),
            )
            .child(folder_list);
        #[cfg(test)]
        let folders = folders.test_support();
        let navigation = div()
            .id("mail-folder-navigation")
            .w_full()
            .flex_1()
            .min_h_0()
            .flex()
            .flex_col()
            .gap_3()
            .px_2()
            .py_2()
            .when_some(state.new_mail.as_ref(), |navigation, control| {
                navigation.child(self.render_new_mail_button(control, window, cx))
            })
            .when_some(state.create_folder.as_ref(), |navigation, control| {
                navigation.child(self.render_create_folder_button(control, window, cx))
            })
            .child(folders);
        #[cfg(test)]
        let navigation = navigation.test_support();
        navigation.into_any_element()
    }
}
