use std::sync::Arc;

use einfach_mail_application::{
    AccountProviderKind, MailOperationError, MailWorkflowError, MessageMoveOutcome,
    WellKnownFolderMoveOutcome,
};
use einfach_mail_domain::{JunkStatus, MailAction, MailFolder, MailFolderKind, MessageId};
use gpui_kit::{AsyncApp, Context};

use super::message_write::{MessageWriteFeedbackText, MessageWriteRequest, MessageWriteStatus};
use super::{MailView, MailWriteRecoveryReason, MessageDetailState};
use crate::components::{AppIcon, Command};

pub(super) type JunkStatusUpdateStatus = MessageWriteStatus<JunkStatus>;
type JunkStatusUpdateRequest = MessageWriteRequest<JunkStatus>;

impl MessageWriteFeedbackText for JunkStatus {
    fn progress_message(self) -> String {
        match self {
            Self::Junk => "Moving message to Junk Email…".to_owned(),
            Self::NotJunk => "Moving message to Inbox…".to_owned(),
        }
    }

    fn confirmed_message(self) -> &'static str {
        match self {
            Self::Junk => "Marked as junk",
            Self::NotJunk => "Marked not junk",
        }
    }

    fn cache_sync_message(self) -> &'static str {
        match self {
            Self::Junk => "The message moved to Junk Email. Sync mail to update the local cache.",
            Self::NotJunk => "The message moved to Inbox. Sync mail to update the local cache.",
        }
    }

    fn failure_message(self, error: MailWorkflowError) -> String {
        match error {
            MailWorkflowError::Provider(MailOperationError::AccessDenied) => {
                "The mail server denied the change. Review mail permissions or your organization's access policies.".to_owned()
            }
            MailWorkflowError::Provider(MailOperationError::UnsupportedOperation) => {
                "This account does not support changing junk status.".to_owned()
            }
            MailWorkflowError::Provider(MailOperationError::ServiceUnavailable) => match self {
                Self::Junk => "Couldn’t move the message to Junk Email. Check your connection and try again.".to_owned(),
                Self::NotJunk => "Couldn’t move the message to Inbox. Check your connection and try again.".to_owned(),
            },
            _ => match self {
                Self::Junk => "Couldn’t mark the message as junk. Sync mail and try again.".to_owned(),
                Self::NotJunk => "Couldn’t mark the message as not junk. Sync mail and try again.".to_owned(),
            },
        }
    }
}

impl MailView {
    pub(super) fn junk_status_command(
        &self,
        message_id: &MessageId,
        status: JunkStatus,
        cx: &mut Context<Self>,
    ) -> Command {
        let (label, pending_label) = match status {
            JunkStatus::Junk => ("Mark as junk", "Moving to Junk Email…"),
            JunkStatus::NotJunk => ("Not junk", "Moving to Inbox…"),
        };
        let pending = self.junk_status_update.is_pending_for(message_id);
        Command::invoke(
            "message-junk-status",
            if pending { pending_label } else { label },
            AppIcon::JunkEmail,
            cx.listener(|view, _, _, cx| view.update_selected_junk_status(cx)),
        )
        .tooltip(junk_status_explanation(self.provider_kind, status))
        .secondary()
        .loading(pending)
        .disabled(
            self.selected_message_id() != Some(message_id)
                || self.selected_junk_status_request().is_none(),
        )
    }

    pub(super) fn selected_junk_status(&self) -> Option<JunkStatus> {
        let super::MessageDetailState::Opened(opened) = &self.message_detail_state else {
            return None;
        };
        let selected = self.selected_folder.as_ref()?;
        if opened.message().folder() != selected {
            return None;
        }
        let kind = self
            .folders
            .iter()
            .find(|folder| folder.reference() == selected)
            .and_then(MailFolder::kind)?;
        junk_status_for_folder(kind)
    }

    pub(super) fn render_junk_status_feedback(
        &self,
        message_id: &MessageId,
        window: &gpui_kit::Window,
        cx: &mut Context<Self>,
    ) -> Option<gpui_kit::AnyElement> {
        let feedback = self.junk_status_update.feedback_for(message_id)?;
        Some(self.render_message_write_feedback(
            feedback,
            "message-junk-status-feedback",
            "review-mail-permissions-from-junk-status",
            window,
            cx,
        ))
    }

    pub(super) fn update_selected_junk_status(&mut self, cx: &mut Context<Self>) {
        if self.sync_status.is_sync_active() || self.message_update_in_progress() {
            return;
        }
        let Some(request) = self.selected_junk_status_request() else {
            return;
        };
        self.junk_status_update = JunkStatusUpdateStatus::Pending {
            message_id: request.message_id.clone(),
            requested: request.requested,
        };
        self.spawn_junk_status_update(request, cx);
        cx.notify();
    }

    fn spawn_junk_status_update(
        &mut self,
        request: JunkStatusUpdateRequest,
        cx: &mut Context<Self>,
    ) {
        let workflow = Arc::clone(&self.workflow);
        self.message_update_task = Some(cx.spawn(async move |this, cx: &mut AsyncApp| {
            let result = workflow
                .set_junk_status(&request.folder, &request.message_id, request.requested)
                .await;
            let folders = workflow.list_cached_folders().await.ok();
            let _ = this.update(cx, |view, cx| {
                view.finish_junk_status_task(request, result, folders);
                cx.notify();
            });
        }));
    }

    fn finish_junk_status_task(
        &mut self,
        request: JunkStatusUpdateRequest,
        result: Result<WellKnownFolderMoveOutcome, MailWorkflowError>,
        folders: Option<Vec<MailFolder>>,
    ) {
        self.apply_refreshed_folders(folders);
        self.finish_junk_status_update(request, result);
    }

    fn selected_junk_status_request(&self) -> Option<JunkStatusUpdateRequest> {
        let folder = self.selected_folder.as_ref()?;
        let requested = self.selected_junk_status()?;
        if !self.can_update_message_in(folder, MailAction::SetJunkStatus) {
            return None;
        }
        Some(JunkStatusUpdateRequest {
            folder: folder.clone(),
            message_id: self.selected_message_id()?.clone(),
            requested,
        })
    }

    fn finish_junk_status_update(
        &mut self,
        request: JunkStatusUpdateRequest,
        result: Result<WellKnownFolderMoveOutcome, MailWorkflowError>,
    ) {
        self.message_update_task = None;
        if self.selected_folder.as_ref() != Some(&request.folder) {
            self.junk_status_update = JunkStatusUpdateStatus::Idle;
            return;
        }
        match result {
            Ok(outcome) => self.finish_confirmed_junk_status(request, outcome),
            Err(error) => self.finish_failed_junk_status(request, error),
        }
    }

    fn finish_confirmed_junk_status(
        &mut self,
        request: JunkStatusUpdateRequest,
        outcome: WellKnownFolderMoveOutcome,
    ) {
        match outcome.cache_outcome() {
            MessageMoveOutcome::ConfirmedAndCached => {
                self.remove_confirmed_message(&request.message_id);
                self.junk_status_update = JunkStatusUpdateStatus::Idle;
                self.show_message_move_completion(
                    outcome.destination_folder().clone(),
                    junk_status_destination_label(request.requested).to_owned(),
                    "Open folder",
                );
            }
            MessageMoveOutcome::ConfirmedNeedsSync => {
                self.require_move_sync(MailWriteRecoveryReason::MoveCacheNeedsSync);
                self.junk_status_update = JunkStatusUpdateStatus::Idle;
            }
        }
    }

    fn finish_failed_junk_status(
        &mut self,
        request: JunkStatusUpdateRequest,
        error: MailWorkflowError,
    ) {
        if super::message_move::message_move_outcome_is_unknown(&error) {
            self.message_detail_state = MessageDetailState::Empty;
            self.junk_status_update = JunkStatusUpdateStatus::Idle;
            self.mail_write_recovery_reason = Some(MailWriteRecoveryReason::MoveOutcomeUnknown);
        } else {
            self.junk_status_update = JunkStatusUpdateStatus::Failed {
                message_id: request.message_id,
                requested: request.requested,
                error,
            };
        }
    }
}

fn junk_status_for_folder(kind: MailFolderKind) -> Option<JunkStatus> {
    match kind {
        MailFolderKind::Inbox | MailFolderKind::Archive | MailFolderKind::DeletedItems => {
            Some(JunkStatus::Junk)
        }
        MailFolderKind::JunkEmail => Some(JunkStatus::NotJunk),
        MailFolderKind::SentItems | MailFolderKind::Drafts => None,
    }
}

fn junk_status_destination_label(status: JunkStatus) -> &'static str {
    match status {
        JunkStatus::Junk => "Junk Email",
        JunkStatus::NotJunk => "Inbox",
    }
}

pub(super) fn junk_status_explanation(
    provider_kind: AccountProviderKind,
    status: JunkStatus,
) -> &'static str {
    match (provider_kind, status) {
        (AccountProviderKind::MicrosoftGraph, JunkStatus::Junk) => {
            "Moves this message to Junk Email. Einfach Mail sends no sender report or explicit filter-training signal; passive server-side learning from folder placement is unverified."
        }
        (AccountProviderKind::MicrosoftGraph, JunkStatus::NotJunk) => {
            "Moves this message to Inbox. Einfach Mail sends no sender report or explicit filter-training signal; passive server-side learning from folder placement is unverified."
        }
        (AccountProviderKind::ExchangeEws, JunkStatus::Junk) => {
            "Moves this message to Junk Email and adds its sender to Exchange’s Blocked Senders List."
        }
        (AccountProviderKind::ExchangeEws, JunkStatus::NotJunk) => {
            "Moves this message to Inbox and removes its sender from Exchange’s Blocked Senders List."
        }
        _ => "Moves this message to the selected folder.",
    }
}
