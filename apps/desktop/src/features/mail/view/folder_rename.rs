use std::{cell::Cell, rc::Rc, sync::Arc};

use einfach_mail_application::{FolderMutationOutcome, FolderRenameRequest, MailWorkflowError};
use einfach_mail_domain::{FolderDisplayName, FolderReference, MailAction, MailFolder};
use gpui_kit::component::{
    Disableable, WindowExt,
    button::ButtonVariants,
    dialog::{Dialog, DialogAction, DialogClose, DialogFooter},
    form::{Field, Form},
    input::InputState,
};
use gpui_kit::{
    AnyElement, App, AsyncApp, ClickEvent, Context, Entity, FocusHandle, Focusable, IntoElement,
    Render, Subscription, WeakEntity, Window, div, prelude::*,
};

use crate::components::{InfoBar, keyboard_focus};

use super::folder_change::{
    FOLDER_CHANGE_REFRESH_FAILED_MESSAGE, refreshed_folder_list_after_confirmed_change,
};
use super::{MailView, MailWriteRecoveryReason, mail_error_message};

pub(super) const FOLDER_RENAME_OUTCOME_UNKNOWN_MESSAGE: &str =
    "The folder name may have changed. Sync mail before trying again.";

#[derive(Clone, Copy, Debug, Eq, PartialEq)]
pub(super) enum FolderRenameStatus {
    Ready,
    Pending,
    Failed(&'static str),
    Confirmed,
    NeedsSync,
    OutcomeUnknown,
}

impl FolderRenameStatus {
    fn should_close_dialog(self) -> bool {
        matches!(
            self,
            Self::Confirmed | Self::NeedsSync | Self::OutcomeUnknown
        )
    }
}

struct FolderRenameDialogTarget {
    folder: FolderReference,
    current_name: String,
}

#[derive(Clone, Copy)]
pub(super) struct FolderRenameControl {
    pub(super) disabled: bool,
    pub(super) loading: bool,
}

struct FolderRenameDialog {
    mail_view: Entity<MailView>,
    folder: FolderReference,
    name: Entity<InputState>,
    _subscription: Subscription,
}

impl FolderRenameDialog {
    fn new(
        mail_view: Entity<MailView>,
        target: FolderRenameDialogTarget,
        window: &mut Window,
        cx: &mut Context<Self>,
    ) -> Self {
        let name = cx.new(|cx| InputState::new(window, cx).default_value(&target.current_name));
        let _subscription = cx.observe(&mail_view, |_, _, cx| cx.notify());
        Self {
            mail_view,
            folder: target.folder,
            name,
            _subscription,
        }
    }

    fn request(&self, cx: &App) -> Result<FolderRenameRequest, &'static str> {
        let display_name =
            FolderDisplayName::new(self.name.read(cx).value().to_string()).map_err(|error| {
                match error {
                    einfach_mail_domain::InvalidFolderDisplayName::Empty => "Enter a folder name.",
                    einfach_mail_domain::InvalidFolderDisplayName::ControlCharacter => {
                        "Folder names cannot contain control characters."
                    }
                }
            })?;
        Ok(FolderRenameRequest::new(self.folder.clone(), display_name))
    }
}

impl Render for FolderRenameDialog {
    fn render(&mut self, _window: &mut Window, cx: &mut Context<Self>) -> impl IntoElement {
        let status = self.mail_view.read(cx).folder_rename_status;
        let mut form = Form::new().child(folder_rename_name_field(&self.name, status));
        if let Some((message, informational)) = folder_rename_status_message(status) {
            let feedback = if informational {
                InfoBar::status("mail-folder-rename-progress", message)
            } else {
                InfoBar::alert("mail-folder-rename-feedback", message)
            };
            form = form.footer(feedback.accessible_label(message));
        }
        div()
            .id("mail-folder-rename-dialog")
            .debug_selector(|| "mail-folder-rename-dialog".to_owned())
            .w_80()
            .p_4()
            .child(form)
    }
}

fn folder_rename_name_field(name: &Entity<InputState>, status: FolderRenameStatus) -> Field {
    let disabled = matches!(
        status,
        FolderRenameStatus::Pending
            | FolderRenameStatus::Confirmed
            | FolderRenameStatus::NeedsSync
            | FolderRenameStatus::OutcomeUnknown
    );
    Field::new().label("Folder name").required(true).child(
        keyboard_focus::input(name)
            .id("mail-folder-rename-name")
            .aria_label("Folder name")
            .disabled(disabled)
            .w_full(),
    )
}

impl MailView {
    pub(super) fn render_folder_rename_feedback(&self) -> Option<AnyElement> {
        if self.folder_rename_dialog_open {
            return None;
        }
        let (message, informational) = folder_rename_status_message(self.folder_rename_status)?;
        let feedback = if informational {
            InfoBar::status("mail-folder-rename-feedback", message)
        } else {
            InfoBar::alert("mail-folder-rename-feedback", message)
        };
        Some(feedback.accessible_label(message).into_any_element())
    }

    pub(super) fn folder_rename_control(&self) -> Option<FolderRenameControl> {
        self.profile
            .capabilities()
            .mail()
            .supports(MailAction::RenameFolder)
            .then(|| {
                let loading = self.folder_rename_status == FolderRenameStatus::Pending;
                FolderRenameControl {
                    disabled: loading || !self.account_write_allowed(MailAction::RenameFolder),
                    loading,
                }
            })
    }

    pub(super) fn open_folder_rename_dialog(
        &mut self,
        folder: FolderReference,
        trigger_focus: FocusHandle,
        window: &mut Window,
        cx: &mut Context<Self>,
    ) {
        let Some(target) = self.folder_rename_target(folder) else {
            return;
        };
        self.folder_rename_status = FolderRenameStatus::Ready;
        self.folder_rename_dialog_open = true;
        let mail_view = cx.entity();
        let form = cx.new(|cx| FolderRenameDialog::new(mail_view, target, window, cx));
        trigger_focus.focus(window, cx);
        self.present_folder_rename_dialog(form, trigger_focus, window, cx);
        cx.notify();
    }

    fn folder_rename_target(&self, folder: FolderReference) -> Option<FolderRenameDialogTarget> {
        if !self.account_write_allowed(MailAction::RenameFolder) {
            return None;
        }
        let current = self
            .folders
            .iter()
            .find(|current| current.reference() == &folder)?;
        Some(FolderRenameDialogTarget {
            folder,
            current_name: current.display_name().to_owned(),
        })
    }

    fn present_folder_rename_dialog(
        &mut self,
        form: Entity<FolderRenameDialog>,
        trigger_focus: FocusHandle,
        window: &mut Window,
        cx: &mut Context<Self>,
    ) {
        let focus_name = form.read(cx).name.clone();
        let weak_view = cx.entity().downgrade();
        window.open_dialog(
            cx,
            folder_rename_dialog_builder(form, focus_name, weak_view, trigger_focus),
        );
    }

    fn submit_folder_rename(
        &mut self,
        form: &Entity<FolderRenameDialog>,
        cx: &mut Context<Self>,
    ) -> bool {
        if self.folder_rename_status.should_close_dialog() {
            return true;
        }
        if self.folder_rename_status == FolderRenameStatus::Pending
            || !self.account_write_allowed(MailAction::RenameFolder)
        {
            return false;
        }
        self.submit_folder_rename_form(form, cx)
    }

    fn submit_folder_rename_form(
        &mut self,
        form: &Entity<FolderRenameDialog>,
        cx: &mut Context<Self>,
    ) -> bool {
        let request = match form.read(cx).request(cx) {
            Ok(request) => request,
            Err(message) => {
                self.folder_rename_status = FolderRenameStatus::Failed(message);
                cx.notify();
                return false;
            }
        };
        self.start_folder_rename(request, cx);
        false
    }

    fn start_folder_rename(&mut self, request: FolderRenameRequest, cx: &mut Context<Self>) {
        self.folder_rename_status = FolderRenameStatus::Pending;
        let workflow = Arc::clone(&self.workflow);
        self.message_update_task = Some(cx.spawn(async move |this, cx: &mut AsyncApp| {
            let outcome = workflow.rename_folder(request).await;
            let refreshed_folders =
                refreshed_folder_list_after_confirmed_change(workflow.as_ref(), &outcome).await;
            let _ = this.update(cx, |view, cx| {
                view.finish_folder_rename(outcome, refreshed_folders);
                cx.notify();
            });
        }));
        cx.notify();
    }

    fn finish_folder_rename(
        &mut self,
        outcome: Result<FolderMutationOutcome, MailWorkflowError>,
        refreshed_folders: Option<Vec<MailFolder>>,
    ) {
        self.message_update_task = None;
        match outcome {
            Ok(outcome) => self.finish_folder_rename_outcome(outcome, refreshed_folders),
            Err(error) => {
                self.folder_rename_status = FolderRenameStatus::Failed(mail_error_message(error))
            }
        }
    }

    fn finish_folder_rename_outcome(
        &mut self,
        outcome: FolderMutationOutcome,
        refreshed_folders: Option<Vec<MailFolder>>,
    ) {
        match outcome {
            FolderMutationOutcome::ConfirmedAndSynced(_) => {
                self.finish_confirmed_folder_rename(refreshed_folders);
            }
            FolderMutationOutcome::ConfirmedNeedsSync(_) => self.require_folder_rename_sync(
                FolderRenameStatus::NeedsSync,
                MailWriteRecoveryReason::FolderRenameNeedsSync,
            ),
            FolderMutationOutcome::OutcomeUnknownNeedsSync => self.require_folder_rename_sync(
                FolderRenameStatus::OutcomeUnknown,
                MailWriteRecoveryReason::FolderRenameOutcomeUnknown,
            ),
        }
    }

    fn finish_confirmed_folder_rename(&mut self, refreshed_folders: Option<Vec<MailFolder>>) {
        if let Some(folders) = refreshed_folders {
            self.apply_refreshed_folders(Some(folders));
            self.folder_rename_status = FolderRenameStatus::Confirmed;
        } else {
            self.require_folder_rename_sync(
                FolderRenameStatus::NeedsSync,
                MailWriteRecoveryReason::FolderRenameNeedsSync,
            );
        }
    }

    fn require_folder_rename_sync(
        &mut self,
        status: FolderRenameStatus,
        reason: MailWriteRecoveryReason,
    ) {
        self.folder_rename_status = status;
        self.mail_write_recovery_reason = Some(reason);
    }
}

fn folder_rename_dialog_builder(
    form: Entity<FolderRenameDialog>,
    focus_name: Entity<InputState>,
    weak_view: WeakEntity<MailView>,
    trigger_focus: FocusHandle,
) -> impl Fn(Dialog, &mut Window, &mut App) -> Dialog + 'static {
    let first_render = Rc::new(Cell::new(true));
    move |dialog, window, cx| {
        let close_focus = trigger_focus.clone();
        let view_on_close = weak_view.clone();
        focus_folder_rename_name_once(&first_render, &focus_name, window, cx);
        dialog
            .title("Rename folder")
            .child(form.clone())
            .footer(folder_rename_footer(&form, window, cx))
            .on_ok(folder_rename_submit_handler(
                weak_view.clone(),
                form.clone(),
            ))
            .on_close(move |_, window, cx| {
                close_focus.focus(window, cx);
                let _ = view_on_close.update(cx, |view, cx| {
                    view.folder_rename_dialog_open = false;
                    cx.notify();
                });
            })
    }
}

fn folder_rename_footer(
    form: &Entity<FolderRenameDialog>,
    window: &Window,
    cx: &App,
) -> DialogFooter {
    let status = form.read(cx).mail_view.read(cx).folder_rename_status;
    let (close_label, action_label) = folder_rename_footer_labels(status);
    DialogFooter::new()
        .child(folder_rename_close_action(close_label, window))
        .child(folder_rename_submit_action(action_label, status, window))
}

fn folder_rename_close_action(label: &'static str, window: &Window) -> DialogClose {
    DialogClose::new().trigger(|button| keyboard_focus::keyboard_ring(button.label(label), window))
}

fn folder_rename_submit_action(
    label: &'static str,
    status: FolderRenameStatus,
    window: &Window,
) -> DialogAction {
    DialogAction::new().child(
        keyboard_focus::button("mail-folder-rename-submit", window)
            .debug_selector(|| "mail-folder-rename-submit".to_owned())
            .label(label)
            .primary()
            .loading(status == FolderRenameStatus::Pending)
            .disabled(status == FolderRenameStatus::Pending),
    )
}

fn focus_folder_rename_name_once(
    first_render: &Cell<bool>,
    name: &Entity<InputState>,
    window: &mut Window,
    cx: &mut App,
) {
    if first_render.replace(false) {
        name.focus_handle(cx).focus(window, cx);
    }
}

fn folder_rename_submit_handler(
    weak_view: WeakEntity<MailView>,
    form: Entity<FolderRenameDialog>,
) -> impl Fn(&ClickEvent, &mut Window, &mut App) -> bool + 'static {
    move |_, _, cx| {
        weak_view
            .upgrade()
            .is_some_and(|view| view.update(cx, |view, cx| view.submit_folder_rename(&form, cx)))
    }
}

fn folder_rename_footer_labels(status: FolderRenameStatus) -> (&'static str, &'static str) {
    match status {
        FolderRenameStatus::Pending => ("Close", "Renaming…"),
        FolderRenameStatus::Confirmed => ("Close", "Done"),
        FolderRenameStatus::NeedsSync | FolderRenameStatus::OutcomeUnknown => ("Close", "Close"),
        FolderRenameStatus::Ready | FolderRenameStatus::Failed(_) => ("Cancel", "Rename"),
    }
}

fn folder_rename_status_message(status: FolderRenameStatus) -> Option<(&'static str, bool)> {
    match status {
        FolderRenameStatus::Ready => None,
        FolderRenameStatus::Pending => Some((
            "Renaming folder… Closing this dialog will not cancel the request.",
            true,
        )),
        FolderRenameStatus::Failed(message) => Some((message, false)),
        FolderRenameStatus::Confirmed => Some(("Folder renamed.", true)),
        FolderRenameStatus::NeedsSync => Some((FOLDER_CHANGE_REFRESH_FAILED_MESSAGE, false)),
        FolderRenameStatus::OutcomeUnknown => Some((FOLDER_RENAME_OUTCOME_UNKNOWN_MESSAGE, false)),
    }
}
