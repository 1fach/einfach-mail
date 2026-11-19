use std::sync::Arc;

use einfach_mail_application::{
    AccountProviderKind, MailOperationError, MailWorkflowError, MarkFolderReadCounts,
    MarkFolderReadOutcome, MarkFolderReadReport, MarkFolderReadStatus,
};
use einfach_mail_domain::{FolderReference, MailAction};
use gpui_kit::component::WindowExt as _;
use gpui_kit::component::{
    Disableable,
    button::Button,
    dialog::{AlertDialog, DialogAction, DialogClose, DialogFooter},
};
#[cfg(test)]
use gpui_kit::test::TestSupportExt as _;
use gpui_kit::{
    AnyElement, AsyncApp, Context, IntoElement, Role, WeakEntity, Window, div, prelude::*,
};

use crate::components::{InfoBar, keyboard_focus};

use super::{MailView, mail_error_message};

pub(super) enum FolderReadStatus {
    Idle,
    Pending {
        folder: FolderReference,
    },
    Completed {
        folder: FolderReference,
        outcome: MarkFolderReadOutcome,
    },
    Failed {
        folder: FolderReference,
        error: MailWorkflowError,
    },
}

#[derive(Clone)]
struct FolderReadConfirmation {
    folder: FolderReference,
    title: String,
    mail_view: WeakEntity<MailView>,
}

struct FolderReadFeedback {
    folder: FolderReference,
    message: String,
    kind: FolderReadFeedbackKind,
}

#[derive(Clone, Copy)]
enum FolderReadFeedbackKind {
    Status,
    Alert,
}

impl FolderReadFeedback {
    fn new(folder: &FolderReference, message: String, kind: FolderReadFeedbackKind) -> Self {
        Self {
            folder: folder.clone(),
            message,
            kind,
        }
    }
}

impl MailView {
    fn folder_name(&self, folder: &FolderReference) -> &str {
        self.folders
            .iter()
            .find(|candidate| candidate.reference() == folder)
            .map_or("this folder", |folder| folder.display_name())
    }

    pub(super) fn folder_read_command(
        &self,
        window: &Window,
        cx: &mut Context<Self>,
    ) -> Option<Button> {
        let folder = self.selected_folder.as_ref()?;
        if !self
            .profile
            .capabilities()
            .mail()
            .supports(MailAction::MarkFolderRead)
        {
            return None;
        }
        let pending = matches!(
            &self.folder_read_status,
            FolderReadStatus::Pending { folder: pending_folder } if pending_folder == folder
        );
        let mut button = keyboard_focus::button("mail-folder-read", window)
            .debug_selector(|| "mail-folder-read".to_owned())
            .label("Mark all as read")
            .loading(pending)
            .disabled(pending || !self.mail_write_allowed(MailAction::MarkFolderRead))
            .on_click(cx.listener(|view, _, window, cx| {
                view.open_folder_read_confirmation(window, cx);
            }));
        if !pending && !self.mail_write_allowed(MailAction::MarkFolderRead) {
            button = button.tooltip(self.folder_read_unavailable_reason());
        }
        Some(button)
    }

    fn folder_read_unavailable_reason(&self) -> &'static str {
        if self.selected_folder_write_sync_required {
            "Sync this folder before marking its messages as read."
        } else if self.message_update_in_progress() {
            "Wait for the current mail change to finish."
        } else {
            "Complete a successful mail sync before marking messages as read."
        }
    }

    fn open_folder_read_confirmation(&mut self, window: &mut Window, cx: &mut Context<Self>) {
        let Some(folder) = self.selected_folder.clone() else {
            return;
        };
        if !self.mail_write_allowed(MailAction::MarkFolderRead) {
            return;
        }
        let folder_name = self.selected_folder_name().to_owned();
        let confirmation = FolderReadConfirmation {
            folder,
            title: format!("Mark all as read in “{folder_name}”?"),
            mail_view: cx.entity().downgrade(),
        };
        window.open_alert_dialog(cx, move |alert, window, _| {
            build_folder_read_confirmation(alert, window, confirmation.clone())
        });
    }

    fn start_folder_read(&mut self, folder: FolderReference, cx: &mut Context<Self>) {
        if self.selected_folder.as_ref() != Some(&folder)
            || !self.mail_write_allowed(MailAction::MarkFolderRead)
        {
            return;
        }
        self.folder_read_status = FolderReadStatus::Pending {
            folder: folder.clone(),
        };
        let workflow = Arc::clone(&self.workflow);
        self.message_update_task = Some(cx.spawn(async move |this, cx: &mut AsyncApp| {
            let action_result = workflow.mark_folder_read(&folder).await;
            let folder_write_sync_required = workflow
                .folder_write_sync_required(&folder)
                .await
                .unwrap_or(true);
            let _ = this.update(cx, |view, cx| {
                view.finish_folder_read(folder, action_result, folder_write_sync_required);
                cx.notify();
            });
        }));
        cx.notify();
    }

    fn finish_folder_read(
        &mut self,
        folder: FolderReference,
        action_result: Result<MarkFolderReadOutcome, MailWorkflowError>,
        folder_write_sync_required: bool,
    ) {
        self.message_update_task = None;
        if self.selected_folder.as_ref() == Some(&folder) {
            self.selected_folder_write_sync_required = folder_write_sync_required;
        }
        self.folder_read_status = match action_result {
            Ok(outcome) => FolderReadStatus::Completed { folder, outcome },
            Err(error) => FolderReadStatus::Failed { folder, error },
        };
    }

    pub(super) fn render_folder_read_feedback(&self) -> Option<AnyElement> {
        let feedback = self.folder_read_feedback()?;
        if self.selected_folder.as_ref() != Some(&feedback.folder) {
            return None;
        }
        let bar = if matches!(feedback.kind, FolderReadFeedbackKind::Alert) {
            InfoBar::alert("folder-read-feedback", feedback.message.clone())
        } else {
            InfoBar::status("folder-read-feedback", feedback.message.clone())
        };
        Some(bar.accessible_label(feedback.message).into_any_element())
    }

    fn folder_read_feedback(&self) -> Option<FolderReadFeedback> {
        match &self.folder_read_status {
            FolderReadStatus::Idle => None,
            FolderReadStatus::Pending { folder } => Some(FolderReadFeedback::new(
                folder,
                format!(
                    "Marking all currently unread messages in {} as read…",
                    self.folder_name(folder)
                ),
                FolderReadFeedbackKind::Status,
            )),
            FolderReadStatus::Completed { folder, outcome } => {
                let (message, kind) = folder_read_outcome_feedback(
                    self.provider_kind,
                    self.folder_name(folder),
                    *outcome,
                );
                Some(FolderReadFeedback::new(folder, message, kind))
            }
            FolderReadStatus::Failed { folder, error } => Some(FolderReadFeedback::new(
                folder,
                folder_read_error_feedback(self.provider_kind, self.folder_name(folder), *error),
                FolderReadFeedbackKind::Alert,
            )),
        }
    }
}

fn build_folder_read_confirmation(
    alert: AlertDialog,
    window: &mut Window,
    confirmation: FolderReadConfirmation,
) -> AlertDialog {
    let FolderReadConfirmation {
        folder,
        title,
        mail_view,
    } = confirmation;
    alert
        .title(folder_read_confirmation_title(title))
        .description(folder_read_confirmation_description())
        .footer(folder_read_confirmation_footer(window))
        .on_ok(move |_, _, cx| {
            let folder = folder.clone();
            let _ = mail_view.update(cx, |view, cx| {
                view.start_folder_read(folder, cx);
            });
            true
        })
}

fn folder_read_confirmation_title(title: String) -> AnyElement {
    let element = div()
        .id("mail-folder-read-title")
        .debug_selector(|| "mail-folder-read-title".to_owned())
        .role(Role::Heading)
        .aria_label(title.clone())
        .child(title);
    #[cfg(test)]
    let element = element.test_support();
    element.into_any_element()
}

fn folder_read_confirmation_description() -> AnyElement {
    let description = "All currently unread messages in this folder will be marked as read.";
    let element = div()
        .id("mail-folder-read-description")
        .debug_selector(|| "mail-folder-read-description".to_owned())
        .role(Role::Paragraph)
        .aria_label(description)
        .child(description);
    #[cfg(test)]
    let element = element.test_support();
    element.into_any_element()
}

fn folder_read_confirmation_footer(window: &Window) -> DialogFooter {
    DialogFooter::new()
        .child(DialogClose::new().trigger(|button| {
            keyboard_focus::keyboard_ring(
                button
                    .debug_selector(|| "mail-folder-read-cancel".to_owned())
                    .label("Cancel"),
                window,
            )
        }))
        .child(
            DialogAction::new().child(
                keyboard_focus::button("mail-folder-read-confirm", window)
                    .debug_selector(|| "mail-folder-read-confirm".to_owned())
                    .label("Mark all as read"),
            ),
        )
}

fn folder_read_outcome_feedback(
    provider: AccountProviderKind,
    folder_name: &str,
    outcome: MarkFolderReadOutcome,
) -> (String, FolderReadFeedbackKind) {
    match outcome.report() {
        MarkFolderReadReport::NoUnread => (
            "This folder has no unread messages.".to_owned(),
            FolderReadFeedbackKind::Status,
        ),
        MarkFolderReadReport::FolderLevel(status) => {
            folder_level_feedback(provider, folder_name, status)
        }
        MarkFolderReadReport::Items(counts) => folder_read_counts_feedback(folder_name, counts),
        _ => (
            format!("Sync {folder_name} before trying this action again."),
            FolderReadFeedbackKind::Alert,
        ),
    }
}

fn folder_level_feedback(
    provider: AccountProviderKind,
    folder_name: &str,
    status: MarkFolderReadStatus,
) -> (String, FolderReadFeedbackKind) {
    match (provider, status) {
        (_, MarkFolderReadStatus::Confirmed) => (
            confirmed_folder_read_message(folder_name),
            FolderReadFeedbackKind::Status,
        ),
        (AccountProviderKind::ExchangeEws, MarkFolderReadStatus::Failed) => (
            format!(
                "The server reported a failure for {folder_name}. Some messages may have changed. Sync this folder before trying again."
            ),
            FolderReadFeedbackKind::Alert,
        ),
        (_, MarkFolderReadStatus::Failed) => (
            format!("The server reported a failure for {folder_name}."),
            FolderReadFeedbackKind::Alert,
        ),
        (_, MarkFolderReadStatus::Uncertain) => (
            format!(
                "Some messages in {folder_name} may have changed. Sync this folder before trying again."
            ),
            FolderReadFeedbackKind::Alert,
        ),
        _ => (
            format!("Sync {folder_name} before trying this action again."),
            FolderReadFeedbackKind::Alert,
        ),
    }
}

fn folder_read_counts_feedback(
    folder_name: &str,
    counts: MarkFolderReadCounts,
) -> (String, FolderReadFeedbackKind) {
    if counts.confirmed() == counts.total() {
        return (
            confirmed_folder_read_message(folder_name),
            FolderReadFeedbackKind::Status,
        );
    }
    let (summary, recovery) = if all_attempted_folder_read_items_failed(counts) {
        (
            "Each attempted request failed and no message was confirmed.".to_owned(),
            "",
        )
    } else if counts.confirmed() == 0 && counts.uncertain() == 0 {
        (
            "No message was confirmed. Some messages were not attempted.".to_owned(),
            " Sync this folder before trying again.",
        )
    } else {
        (
            format!("Some messages in {folder_name} may have changed."),
            " Sync this folder before trying again.",
        )
    };
    (
        format!("{summary} {}{recovery}", folder_read_counts_message(counts)),
        FolderReadFeedbackKind::Alert,
    )
}

fn all_attempted_folder_read_items_failed(counts: MarkFolderReadCounts) -> bool {
    counts.failed() == counts.total()
        && counts.confirmed() == 0
        && counts.uncertain() == 0
        && counts.not_attempted() == 0
}

fn confirmed_folder_read_message(folder_name: &str) -> String {
    format!(
        "The server confirmed the request for {folder_name}. Sync this folder to update cached unread counts."
    )
}

fn folder_read_counts_message(counts: MarkFolderReadCounts) -> String {
    format!(
        "Total: {}; confirmed: {}; failed: {}; uncertain: {}; not attempted: {}.",
        counts.total(),
        counts.confirmed(),
        counts.failed(),
        counts.uncertain(),
        counts.not_attempted()
    )
}

fn folder_read_error_feedback(
    provider: AccountProviderKind,
    folder_name: &str,
    error: MailWorkflowError,
) -> String {
    match error {
        MailWorkflowError::Provider(MailOperationError::ReadReceiptRisk) => {
            "Nothing changed. At least one unread message requested a read receipt or its receipt setting could not be verified.".to_owned()
        }
        MailWorkflowError::Provider(_)
            if provider == AccountProviderKind::MicrosoftGraph =>
        {
            format!(
                "The unread messages in {folder_name} could not be read. Nothing changed through this action, and you can retry without syncing."
            )
        }
        _ => mail_error_message(error).to_owned(),
    }
}
