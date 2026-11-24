use einfach_mail_application::{MailOperationError, MailWorkflowError};
use einfach_mail_domain::{
    FolderReference, FollowUpFlagStatus, MailAction, MailFolder, MailFolderKind, MessageId,
    ReadState,
};
use gpui_kit::component::{
    Disableable,
    button::{Button, ButtonVariants},
    menu::{PopupMenu, PopupMenuItem},
};
use gpui_kit::{AnyElement, Context, IntoElement, Role, WeakEntity, Window, prelude::*};

use super::message_write::{MessageWriteFeedback, MessageWriteFeedbackAction};
use crate::components::{AppIcon, Command, InfoBar, StatusTone, keyboard_focus};

use super::message_copy::{MessageCopyMenuAction, MessageCopyStatus};
use super::message_move::MailWriteRecoveryReason;
use super::{
    MailView, MailViewEvent, MessageMoveMenuAction, MessageMoveStatus, SyncStatus,
    WellKnownFolderActionStatus, mail_error_message,
};

const COPY_NO_DESTINATION_REASON: &str =
    "Copy is unavailable because no other visible folder is available.";

impl MailView {
    pub(super) fn reply_command(&self, message_id: &MessageId, cx: &mut Context<Self>) -> Command {
        Command::invoke(
            "message-reply",
            "Reply",
            AppIcon::Reply,
            cx.listener(|view, _, window, cx| {
                view.open_reply_composer(window, cx);
            }),
        )
        .disabled(
            self.sync_status.is_sync_active()
                || self.message_update_in_progress()
                || !matches!(&self.pending_send, Ok(None))
                || self.selected_message_id() != Some(message_id),
        )
    }

    pub(super) fn reply_all_command(
        &self,
        message_id: &MessageId,
        cx: &mut Context<Self>,
    ) -> Command {
        Command::invoke(
            "message-reply-all",
            "Reply all",
            AppIcon::ReplyAll,
            cx.listener(|view, _, window, cx| {
                view.open_reply_all_composer(window, cx);
            }),
        )
        .disabled(
            self.sync_status.is_sync_active()
                || self.message_update_in_progress()
                || !matches!(&self.pending_send, Ok(None))
                || self.selected_message_id() != Some(message_id)
                || !self.selected_message_is_cached(message_id),
        )
    }

    pub(super) fn forward_command(
        &self,
        message_id: &MessageId,
        cx: &mut Context<Self>,
    ) -> Command {
        Command::invoke(
            "message-forward",
            "Forward",
            AppIcon::Forward,
            cx.listener(|view, _, window, cx| {
                view.open_forward_composer(window, cx);
            }),
        )
        .disabled(
            self.sync_status.is_sync_active()
                || self.message_update_in_progress()
                || !matches!(&self.pending_send, Ok(None))
                || self.selected_message_id() != Some(message_id)
                || !self.selected_message_is_cached(message_id),
        )
    }

    pub(super) fn move_command(&self, message_id: &MessageId, cx: &mut Context<Self>) -> Command {
        let Some(source_folder) = self.selected_folder.as_ref() else {
            return Command::menu("message-move", "Move to…", AppIcon::Move, |menu, _, _| {
                menu
            })
            .disabled(true);
        };
        let destinations = self.move_destinations(source_folder);
        let selected_message_id = message_id.clone();
        let entity = cx.entity().downgrade();
        let pending = self.message_move_pending_for(message_id);
        let disabled = !self.mail_write_allowed(MailAction::Move) || destinations.is_empty();
        Command::menu(
            "message-move",
            if pending { "Moving…" } else { "Move to…" },
            AppIcon::Move,
            move |menu, _, _| {
                build_message_move_menu(menu, destinations.clone(), &entity, &selected_message_id)
            },
        )
        .loading(pending)
        .disabled(disabled)
    }

    pub(super) fn copy_command(&self, message_id: &MessageId, cx: &mut Context<Self>) -> Command {
        let Some(source_folder) = self.selected_folder.as_ref() else {
            return Command::menu("message-copy", "Copy to…", AppIcon::Copy, |menu, _, _| {
                menu
            })
            .disabled(true)
            .tooltip(COPY_NO_DESTINATION_REASON);
        };
        let destinations = self.copy_destinations(source_folder);
        let no_destination = destinations.is_empty();
        let selected_message_id = message_id.clone();
        let entity = cx.entity().downgrade();
        let pending = self.message_copy_pending_for(message_id);
        let disabled = !self.mail_write_allowed(MailAction::Copy)
            || self.selected_message_id() != Some(message_id)
            || destinations.is_empty();
        let command = Command::menu(
            "message-copy",
            if pending { "Copying…" } else { "Copy to…" },
            AppIcon::Copy,
            move |menu, window, cx| {
                let menu = if let Some(focus) = window.focused(cx) {
                    menu.action_context(focus)
                } else {
                    menu
                };
                build_message_copy_menu(menu, destinations.clone(), &entity, &selected_message_id)
            },
        )
        .loading(pending)
        .disabled(disabled);
        if no_destination {
            command.tooltip(COPY_NO_DESTINATION_REASON)
        } else {
            command
        }
    }

    pub(super) fn well_known_folder_command(
        &self,
        destination: MailFolderKind,
        message_id: &MessageId,
        cx: &mut Context<Self>,
    ) -> Command {
        let pending = self.well_known_folder_action_in_progress_for(message_id, destination);
        let (command_id, label, pending_label, icon) = match destination {
            MailFolderKind::Archive => {
                ("message-archive", "Archive", "Archiving…", AppIcon::Archive)
            }
            MailFolderKind::DeletedItems => {
                ("message-delete", "Delete", "Deleting…", AppIcon::Delete)
            }
            _ => ("message-move", "Move", "Moving…", AppIcon::Move),
        };
        let action = MailAction::for_move_to(Some(destination));
        Command::invoke(
            command_id,
            if pending { pending_label } else { label },
            icon,
            cx.listener(move |view, _, _, cx| {
                view.start_well_known_folder_action(destination, cx);
            }),
        )
        .loading(pending)
        .disabled(
            !self.mail_write_allowed(action) || self.selected_message_id() != Some(message_id),
        )
    }

    /// Lists the folders the open message can move to, with the labels the Move menu shows.
    /// A folder is omitted when the account lacks the action that a move into it needs.
    pub(super) fn move_destinations(
        &self,
        source_folder: &FolderReference,
    ) -> Vec<(FolderReference, String)> {
        let mail = self.profile.capabilities().mail();
        self.folders
            .iter()
            .filter(|folder| {
                folder.reference() != source_folder
                    && folder.reference().account_id() == source_folder.account_id()
                    && mail.supports(MailAction::for_move_to(folder.kind()))
            })
            .map(|folder| (folder.reference().clone(), self.folder_menu_label(folder)))
            .collect()
    }

    /// Lists other visible folders in the same account without Move or Delete capability checks.
    pub(super) fn copy_destinations(
        &self,
        source_folder: &FolderReference,
    ) -> Vec<(FolderReference, String)> {
        self.folders
            .iter()
            .filter(|folder| {
                folder.reference() != source_folder
                    && folder.reference().account_id() == source_folder.account_id()
            })
            .map(|folder| (folder.reference().clone(), self.folder_menu_label(folder)))
            .collect()
    }

    fn folder_menu_label(&self, folder: &MailFolder) -> String {
        let mut labels = vec![folder.display_name()];
        let mut parent = folder.parent();
        let mut remaining = self.folders.len();
        while let Some(parent_reference) = parent {
            if remaining == 0 {
                break;
            }
            remaining -= 1;
            let Some(parent_folder) = self
                .folders
                .iter()
                .find(|candidate| candidate.reference() == parent_reference)
            else {
                break;
            };
            labels.push(parent_folder.display_name());
            parent = parent_folder.parent();
        }
        labels.reverse();
        labels.join(" / ")
    }

    pub(super) fn render_message_move_feedback(
        &self,
        message_id: &MessageId,
        window: &Window,
        cx: &mut Context<Self>,
    ) -> Option<AnyElement> {
        match self.message_move_status_for(message_id)? {
            MessageMoveStatus::Pending {
                destination_label, ..
            } => Some(render_message_pending_feedback(
                "message-move-pending",
                format!("Moving to {destination_label}…"),
            )),
            MessageMoveStatus::Failed { error, .. } => Some(self.render_message_action_error(
                "message-move-error",
                "review-permissions-from-move",
                *error,
                window,
                cx,
            )),
            MessageMoveStatus::Idle => None,
        }
    }

    pub(super) fn render_message_copy_feedback(
        &self,
        message_id: &MessageId,
        window: &Window,
        cx: &mut Context<Self>,
    ) -> Option<AnyElement> {
        match self.message_copy_status_for(message_id)? {
            MessageCopyStatus::Pending {
                destination_label, ..
            } => Some(render_message_pending_feedback(
                "message-copy-pending",
                format!("Copying to {destination_label}…"),
            )),
            MessageCopyStatus::Confirmed {
                destination_label, ..
            } => Some(render_message_pending_feedback(
                "message-copy-confirmed",
                format!("Copied to {destination_label}."),
            )),
            MessageCopyStatus::Failed { error, .. } => Some(self.render_message_action_error(
                "message-copy-error",
                "review-permissions-from-copy",
                *error,
                window,
                cx,
            )),
            MessageCopyStatus::Idle => None,
        }
    }

    pub(super) fn render_well_known_folder_action_feedback(
        &self,
        message_id: &MessageId,
        window: &Window,
        cx: &mut Context<Self>,
    ) -> Option<AnyElement> {
        match self.well_known_folder_action_status_for(message_id)? {
            WellKnownFolderActionStatus::Pending { destination, .. } => {
                Some(Self::render_well_known_folder_action_pending(*destination))
            }
            WellKnownFolderActionStatus::Failed {
                destination, error, ..
            } => Some(self.render_well_known_folder_action_error(*destination, *error, window, cx)),
            WellKnownFolderActionStatus::Idle => None,
        }
    }

    fn render_well_known_folder_action_pending(destination: MailFolderKind) -> AnyElement {
        let pending_id = match destination {
            MailFolderKind::Archive => "message-archive-pending",
            MailFolderKind::DeletedItems => "message-delete-pending",
            _ => "message-move-pending",
        };
        render_message_pending_feedback(
            pending_id,
            well_known_folder_progress_message(destination).to_owned(),
        )
    }

    fn render_well_known_folder_action_error(
        &self,
        destination: MailFolderKind,
        error: MailWorkflowError,
        window: &Window,
        cx: &mut Context<Self>,
    ) -> AnyElement {
        let (error_id, permission_button_id) = match destination {
            MailFolderKind::Archive => ("message-archive-error", "review-permissions-from-archive"),
            MailFolderKind::DeletedItems => {
                ("message-delete-error", "review-permissions-from-delete")
            }
            _ => ("message-move-error", "review-permissions-from-move"),
        };
        self.render_message_action_error(error_id, permission_button_id, error, window, cx)
    }

    fn render_message_action_error(
        &self,
        error_id: &'static str,
        permission_button_id: &'static str,
        error: MailWorkflowError,
        window: &Window,
        cx: &mut Context<Self>,
    ) -> AnyElement {
        let can_review_permission = error
            == MailWorkflowError::Provider(
                einfach_mail_application::MailOperationError::AccessDenied,
            )
            && self
                .profile
                .capabilities()
                .can_review_mail_write_permission();
        let message = mail_error_message(error);
        InfoBar::alert(error_id, message)
            .accessible_label(message)
            .when(can_review_permission, |bar| {
                bar.action(
                    keyboard_focus::button(permission_button_id, window)
                        .ghost()
                        .debug_selector(|| permission_button_id.to_owned())
                        .label("Review permissions…")
                        .on_click(cx.listener(|_, _, _, cx| {
                            cx.emit(MailViewEvent::ReviewMailWritePermission);
                        })),
                )
            })
            .into_any_element()
    }

    pub(super) fn render_mail_write_recovery_notice(
        &self,
        window: &Window,
        cx: &mut Context<Self>,
    ) -> Option<AnyElement> {
        let reason = self.mail_write_recovery_reason?;
        if self.sync_status.is_sync_active()
            && matches!(reason, MailWriteRecoveryReason::InitialSyncRequired)
        {
            return None;
        }
        Some(self.render_mail_write_recovery_notice_element(reason, window, cx))
    }

    fn render_mail_write_recovery_notice_element(
        &self,
        reason: MailWriteRecoveryReason,
        window: &Window,
        cx: &mut Context<Self>,
    ) -> AnyElement {
        let message = mail_write_recovery_message(reason);
        InfoBar::alert("mail-write-recovery", message)
            .accessible_label(message)
            .tone(StatusTone::Warning)
            .action(
                keyboard_focus::button("sync-after-mail-write", window)
                    .debug_selector(|| "sync-after-mail-write".to_owned())
                    .ghost()
                    .label("Sync mail")
                    .disabled(self.sync_status.is_sync_active())
                    .on_click(cx.listener(|view, _, _, cx| view.refresh(cx))),
            )
            .into_any_element()
    }

    pub(super) fn read_state_command(
        &self,
        message_id: &MessageId,
        cx: &mut Context<Self>,
    ) -> Command {
        let read_state = self.cached_read_state(message_id);
        let pending = self.read_state_update.is_pending_for(message_id);
        let (label, icon) = match (pending, read_state) {
            (true, _) => ("Updating…", AppIcon::MarkRead),
            (false, Some(ReadState::Read)) => ("Mark unread", AppIcon::MarkUnread),
            (false, Some(ReadState::Unread) | None) => ("Mark read", AppIcon::MarkRead),
        };
        Command::invoke(
            "message-read-state",
            label,
            icon,
            cx.listener(|view, _, _, cx| view.update_selected_read_state(cx)),
        )
        .secondary()
        .loading(pending)
        .disabled(self.read_state_action_disabled(read_state))
    }

    pub(super) fn follow_up_flag_command(
        &self,
        message_id: &MessageId,
        cx: &mut Context<Self>,
    ) -> Command {
        let flag_status = self
            .messages
            .iter()
            .find(|message| message.id() == message_id)
            .and_then(|message| message.metadata().follow_up_flag_status());
        let icon = match flag_status {
            Some(FollowUpFlagStatus::Flagged) => AppIcon::Unflag,
            Some(FollowUpFlagStatus::Complete | FollowUpFlagStatus::NotFlagged) | None => {
                AppIcon::Flag
            }
        };
        Command::invoke(
            "message-follow-up-flag",
            self.follow_up_flag_update
                .action_label(message_id, flag_status),
            icon,
            cx.listener(|view, _, _, cx| view.update_selected_follow_up_flag(cx)),
        )
        .secondary()
        .loading(self.follow_up_flag_update.is_pending_for(message_id))
        .disabled(self.follow_up_flag_action_disabled(message_id))
    }

    fn follow_up_flag_action_disabled(&self, message_id: &MessageId) -> bool {
        self.selected_message_id() != Some(message_id)
            || self.selected_folder.as_ref().is_none_or(|folder| {
                !self.can_update_message_in(folder, MailAction::SetFollowUpFlagStatus)
            })
    }

    fn cached_read_state(&self, message_id: &MessageId) -> Option<ReadState> {
        self.messages
            .iter()
            .find(|message| message.id() == message_id)
            .map(|message| message.metadata().read_state())
    }

    fn read_state_action_disabled(&self, read_state: Option<ReadState>) -> bool {
        let Some(folder) = self.selected_folder.as_ref() else {
            return true;
        };
        read_state.is_none() || !self.can_update_message_in(folder, MailAction::SetReadState)
    }

    pub(super) fn render_read_state_feedback_element(
        &self,
        feedback: MessageWriteFeedback,
        window: &Window,
        cx: &mut Context<Self>,
    ) -> AnyElement {
        self.render_message_write_feedback(
            feedback,
            "message-read-state-feedback",
            "review-mail-permissions-from-message",
            window,
            cx,
        )
    }

    pub(super) fn render_message_write_feedback(
        &self,
        feedback: MessageWriteFeedback,
        feedback_id: &'static str,
        permission_review_id: &'static str,
        window: &Window,
        cx: &mut Context<Self>,
    ) -> AnyElement {
        let MessageWriteFeedback {
            message,
            role,
            action,
        } = feedback;
        let bar = if role == Role::Alert {
            InfoBar::alert(feedback_id, message)
        } else {
            InfoBar::status(feedback_id, message)
        };
        let offers_permission_review =
            action.is_some_and(|MessageWriteFeedbackAction::ReviewPermission| {
                self.profile
                    .capabilities()
                    .can_review_mail_write_permission()
            });
        bar.when(offers_permission_review, |bar| {
            bar.action(Self::permission_review_button(
                permission_review_id,
                window,
                cx,
            ))
        })
        .into_any_element()
    }

    fn permission_review_button(
        id: &'static str,
        window: &Window,
        cx: &mut Context<Self>,
    ) -> Button {
        keyboard_focus::button(id, window)
            .ghost()
            .debug_selector(move || id.to_owned())
            .label("Review mail permissions…")
            .on_click(cx.listener(|_, _, _, cx| {
                cx.emit(MailViewEvent::ReviewMailWritePermission);
            }))
    }

    pub(super) fn render_follow_up_flag_feedback(
        &self,
        message_id: &MessageId,
        window: &Window,
        cx: &mut Context<Self>,
    ) -> Option<AnyElement> {
        let feedback = self.follow_up_flag_update.feedback_for(message_id)?;
        Some(self.render_message_write_feedback(
            feedback,
            "message-follow-up-flag-feedback",
            "review-mail-permissions-from-flag",
            window,
            cx,
        ))
    }

    pub(super) fn render_read_state_reconciliation_notice(&self) -> Option<AnyElement> {
        let message = self.read_state_reconciliation_message()?;
        Some(
            InfoBar::alert("read-state-reconciliation", message)
                .accessible_label(message)
                .tone(StatusTone::Warning)
                .into_any_element(),
        )
    }

    fn read_state_reconciliation_message(&self) -> Option<&'static str> {
        self.selected_folder.as_ref()?;
        if self.selected_folder_write_sync_required {
            Some(
                "A message change in this folder needs syncing. Sync mail before changing read state, follow-up flags, copying, moving, archiving, or deleting messages again.",
            )
        } else if matches!(self.sync_status, SyncStatus::Failed(_)) {
            Some(
                "Mail sync failed. Retry sync before changing read state, follow-up flags, copying, moving, archiving, or deleting messages.",
            )
        } else {
            None
        }
    }
}

fn build_message_move_menu(
    menu: PopupMenu,
    destinations: Vec<(FolderReference, String)>,
    entity: &WeakEntity<MailView>,
    selected_message_id: &MessageId,
) -> PopupMenu {
    destinations
        .into_iter()
        .fold(menu.scrollable(true), |menu, destination| {
            menu.item(message_move_menu_item(
                destination,
                entity,
                selected_message_id,
            ))
        })
}

fn build_message_copy_menu(
    menu: PopupMenu,
    destinations: Vec<(FolderReference, String)>,
    entity: &WeakEntity<MailView>,
    selected_message_id: &MessageId,
) -> PopupMenu {
    destinations
        .into_iter()
        .fold(menu.scrollable(true), |menu, destination| {
            menu.item(message_copy_menu_item(
                destination,
                entity,
                selected_message_id,
            ))
        })
}

fn message_move_menu_item(
    (destination_folder, destination_label): (FolderReference, String),
    entity: &WeakEntity<MailView>,
    selected_message_id: &MessageId,
) -> PopupMenuItem {
    let action = MessageMoveMenuAction {
        selected_message_id: (*selected_message_id).clone(),
        destination_folder,
        destination_label: destination_label.clone(),
    };
    let entity = (*entity).clone();
    PopupMenuItem::new(destination_label).on_click(move |_, _, cx| {
        if let Some(view) = entity.upgrade() {
            view.update(cx, |view, cx| {
                view.apply_message_move_menu_action(action.clone(), cx);
            });
        }
    })
}

fn message_copy_menu_item(
    (destination_folder, destination_label): (FolderReference, String),
    entity: &WeakEntity<MailView>,
    selected_message_id: &MessageId,
) -> PopupMenuItem {
    let action = MessageCopyMenuAction {
        selected_message_id: selected_message_id.clone(),
        destination_folder,
        destination_label,
    };
    let entity = entity.clone();
    PopupMenuItem::new(action.destination_label.clone()).on_click(move |_, _, cx| {
        if let Some(view) = entity.upgrade() {
            view.update(cx, |view, cx| {
                view.apply_message_copy_menu_action(action.clone(), cx);
            });
        }
    })
}

fn mail_write_recovery_message(reason: MailWriteRecoveryReason) -> &'static str {
    match reason {
        MailWriteRecoveryReason::InitialSyncRequired => super::ACCOUNT_SYNC_REQUIRED_MESSAGE,
        MailWriteRecoveryReason::MoveOutcomeUnknown => super::mail_error_message(
            MailWorkflowError::Provider(MailOperationError::MoveOutcomeUnknown),
        ),
        MailWriteRecoveryReason::CopyOutcomeUnknown => super::mail_error_message(
            MailWorkflowError::Provider(MailOperationError::CopyOutcomeUnknown),
        ),
        MailWriteRecoveryReason::MoveCacheNeedsSync => {
            "The message move was confirmed, but the local cache needs synchronization."
        }
        MailWriteRecoveryReason::CopyCacheNeedsSync => {
            "The copy was confirmed, but the local cache needs synchronization."
        }
        MailWriteRecoveryReason::FolderCreateNeedsSync => {
            super::folder_change::FOLDER_CHANGE_REFRESH_FAILED_MESSAGE
        }
        MailWriteRecoveryReason::FolderCreateOutcomeUnknown => {
            super::folder_create::FOLDER_CREATE_OUTCOME_UNKNOWN_MESSAGE
        }
        MailWriteRecoveryReason::FolderRenameNeedsSync => {
            super::folder_change::FOLDER_CHANGE_REFRESH_FAILED_MESSAGE
        }
        MailWriteRecoveryReason::FolderRenameOutcomeUnknown => {
            super::folder_rename::FOLDER_RENAME_OUTCOME_UNKNOWN_MESSAGE
        }
        MailWriteRecoveryReason::FolderMoveNeedsSync => {
            super::folder_change::FOLDER_CHANGE_REFRESH_FAILED_MESSAGE
        }
        MailWriteRecoveryReason::FolderMoveOutcomeUnknown => {
            super::folder_move::FOLDER_MOVE_OUTCOME_UNKNOWN_MESSAGE
        }
    }
}

fn render_message_pending_feedback(id: &'static str, message: String) -> AnyElement {
    let accessible_label = message.clone();
    InfoBar::status(id, message)
        .accessible_label(accessible_label)
        .into_any_element()
}

fn well_known_folder_progress_message(folder: MailFolderKind) -> &'static str {
    match folder {
        MailFolderKind::Archive => "Moving message to Archive…",
        MailFolderKind::DeletedItems => "Moving message to Deleted Items…",
        _ => "Moving message…",
    }
}
