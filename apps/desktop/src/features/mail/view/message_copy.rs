use std::sync::Arc;

use einfach_mail_application::{MailOperationError, MailWorkflowError, MessageCopyOutcome};
use einfach_mail_domain::{FolderReference, MailAction, MessageId};
use gpui_kit::{AsyncApp, Context};

use super::MailView;
use super::message_move::MailWriteRecoveryReason;

/// Tracks visible feedback for a copy of the selected cached message.
pub(super) enum MessageCopyStatus {
    Idle,
    Pending {
        message_id: MessageId,
        destination_label: String,
    },
    Confirmed {
        message_id: MessageId,
        destination_label: String,
    },
    Failed {
        message_id: MessageId,
        error: MailWorkflowError,
    },
}

/// Identifies the selected message and destination when the Copy menu is opened.
#[derive(Clone)]
pub(super) struct MessageCopyMenuAction {
    pub(super) selected_message_id: MessageId,
    pub(super) destination_folder: FolderReference,
    pub(super) destination_label: String,
}

struct MessageCopyRequest {
    source_folder: FolderReference,
    message_id: MessageId,
    destination_folder: FolderReference,
    destination_label: String,
}

impl MailView {
    pub(super) fn selected_message_is_cached(&self, message_id: &MessageId) -> bool {
        let Some(source_folder) = self.selected_folder.as_ref() else {
            return false;
        };
        self.messages
            .iter()
            .any(|message| message.id() == message_id && message.folder() == source_folder)
    }

    pub(super) fn apply_message_copy_menu_action(
        &mut self,
        action: MessageCopyMenuAction,
        cx: &mut Context<Self>,
    ) {
        if self.selected_message_id() != Some(&action.selected_message_id) {
            return;
        }
        self.start_message_copy(action.destination_folder, action.destination_label, cx);
    }

    fn start_message_copy(
        &mut self,
        destination_folder: FolderReference,
        destination_label: String,
        cx: &mut Context<Self>,
    ) {
        let Some(request) = self.prepare_message_copy(destination_folder, destination_label) else {
            return;
        };
        let workflow = Arc::clone(&self.workflow);
        self.message_copy_status = MessageCopyStatus::Pending {
            message_id: request.message_id.clone(),
            destination_label: request.destination_label.clone(),
        };
        self.message_update_task = Some(cx.spawn(async move |this, cx: &mut AsyncApp| {
            let result = workflow
                .copy_message(
                    &request.source_folder,
                    &request.message_id,
                    &request.destination_folder,
                )
                .await;
            let _ = this.update(cx, |view, cx| {
                view.finish_message_copy(request, result);
                cx.notify();
            });
        }));
        cx.notify();
    }

    fn prepare_message_copy(
        &self,
        destination_folder: FolderReference,
        destination_label: String,
    ) -> Option<MessageCopyRequest> {
        if !self.mail_write_allowed(MailAction::Copy) {
            return None;
        }
        let source_folder = self.selected_folder.clone()?;
        let message_id = self.selected_message_id()?.clone();
        let source_is_cached = self.selected_message_is_cached(&message_id);
        let destination_is_visible = self
            .folders
            .iter()
            .any(|folder| folder.reference() == &destination_folder);
        if !source_is_cached
            || !destination_is_visible
            || source_folder == destination_folder
            || source_folder.account_id() != destination_folder.account_id()
        {
            return None;
        }
        Some(MessageCopyRequest {
            source_folder,
            message_id,
            destination_folder,
            destination_label,
        })
    }

    fn finish_message_copy(
        &mut self,
        request: MessageCopyRequest,
        result: Result<MessageCopyOutcome, MailWorkflowError>,
    ) {
        self.message_update_task = None;
        self.message_copy_status = match result {
            Ok(MessageCopyOutcome::ConfirmedAndCached) => MessageCopyStatus::Confirmed {
                message_id: request.message_id,
                destination_label: request.destination_label,
            },
            Ok(MessageCopyOutcome::ConfirmedNeedsSync) => {
                self.mail_write_recovery_reason = Some(MailWriteRecoveryReason::CopyCacheNeedsSync);
                MessageCopyStatus::Idle
            }
            Err(error) if message_copy_outcome_is_unknown(&error) => {
                self.mail_write_recovery_reason = Some(MailWriteRecoveryReason::CopyOutcomeUnknown);
                MessageCopyStatus::Idle
            }
            Err(error) => MessageCopyStatus::Failed {
                message_id: request.message_id,
                error,
            },
        };
    }

    pub(super) fn message_copy_pending_for(&self, message_id: &MessageId) -> bool {
        matches!(
            &self.message_copy_status,
            MessageCopyStatus::Pending {
                message_id: pending_id,
                ..
            } if pending_id == message_id
        )
    }

    pub(super) fn message_copy_status_for(
        &self,
        message_id: &MessageId,
    ) -> Option<&MessageCopyStatus> {
        match &self.message_copy_status {
            MessageCopyStatus::Pending {
                message_id: pending_id,
                ..
            }
            | MessageCopyStatus::Confirmed {
                message_id: pending_id,
                ..
            }
            | MessageCopyStatus::Failed {
                message_id: pending_id,
                ..
            } if pending_id == message_id => Some(&self.message_copy_status),
            _ => None,
        }
    }
}

pub(super) fn message_copy_outcome_is_unknown(error: &MailWorkflowError) -> bool {
    error == &MailWorkflowError::Provider(MailOperationError::CopyOutcomeUnknown)
}
