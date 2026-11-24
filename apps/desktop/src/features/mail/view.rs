use std::{rc::Rc, sync::Arc};

use super::composer::{
    ComposerTarget, MailComposer, MailComposerContext, MailComposerEvent, MailPermissionRequester,
};
#[cfg(test)]
use einfach_mail_application::MailSyncProgress;
use einfach_mail_application::{
    AccountProviderKind, MailCacheError, MailSession, MailSyncState, MailWorkflowError,
    OpenedMessage,
};
use einfach_mail_domain::{
    AccountProfile, FolderReference, MailAction, MailFolder, MailFolderKind, MailMessage,
    MailReplySource, Mailbox, MessageId, PendingMailSend,
};
use gpui_kit::base::VirtualListScrollHandle;
use gpui_kit::component::StyledExt;
use gpui_kit::component::WindowExt;
use gpui_kit::component::resizable::ResizableState;
use gpui_kit::{
    App, Context, Entity, EventEmitter, FocusHandle, Pixels, Rems, ScrollStrategy, Subscription,
    Task, Window, div, prelude::*, rems,
};

mod day_groups;
mod folder_change;
mod folder_create;
mod folder_kind;
mod folder_move;
mod folder_read;
mod folder_rename;
mod follow_up_flag;
mod junk_status;
mod message_actions;
mod message_copy;
mod message_list;
mod message_move;
mod message_navigation;
mod message_reader;
mod message_write;
mod read_state;
mod synchronization;

use crate::components::LocalClock;
use day_groups::{MessageDay, message_days, row_sizes};
use folder_create::FolderCreateStatus;
use folder_move::FolderMoveStatus;
use folder_read::FolderReadStatus;
use folder_rename::FolderRenameStatus;
use follow_up_flag::FollowUpFlagUpdateStatus;
#[cfg(test)]
use follow_up_flag::follow_up_flag_failure_message;
use junk_status::JunkStatusUpdateStatus;
use message_copy::MessageCopyStatus;
use message_move::{
    MailWriteRecoveryReason, MessageMoveMenuAction, MessageMoveStatus, WellKnownFolderActionStatus,
};
pub(crate) use message_navigation::bind_message_navigation_keys;
use message_navigation::{MESSAGE_LIST_CONTEXT, MESSAGE_READER_CONTEXT};
use read_state::ReadStateUpdateStatus;
#[cfg(test)]
use read_state::read_state_failure_message;
use synchronization::SyncStatus;

const MESSAGE_ROW_HEIGHT: Rems = rems(5.5);
const MESSAGE_LIST_DEFAULT_WIDTH: Rems = rems(22.);
const MESSAGE_LIST_MIN_WIDTH: Rems = rems(18.);
const MESSAGE_LIST_MAX_WIDTH: Rems = rems(30.);
const MESSAGE_READER_MIN_WIDTH: Rems = rems(30.);
const MAIL_SPLIT_HANDLE_RESERVE: Rems = rems(1.);
/// The narrowest width Mail supports beside the navigation pane: the message list and the
/// split handle's reserve.
pub(crate) const MAIL_MINIMUM_WIDTH: Rems =
    rems(MESSAGE_LIST_MIN_WIDTH.0 + MAIL_SPLIT_HANDLE_RESERVE.0);
const MAIL_COMPOSER_SHEET_WIDTH: Rems = rems(30.);
const ACCOUNT_SYNC_REQUIRED_MESSAGE: &str =
    "Complete a successful mail sync for this account before changing messages.";
const UNSUPPORTED_ITEM_KIND_MESSAGE: &str = "Einfach Mail can't change this meeting message on this server yet. Use Outlook or Outlook on the web.";

#[derive(Clone, Copy, Eq, PartialEq)]
enum CompactMailPane {
    MessageList,
    MessageReader,
}

pub(crate) enum MailViewEvent {
    ReviewMailWritePermission,
}

pub(crate) struct MailView {
    profile: AccountProfile,
    provider_kind: AccountProviderKind,
    workflow: Arc<dyn MailSession>,
    permission_requester: Arc<dyn MailPermissionRequester>,
    pending_send: Result<Option<PendingMailSend>, MailCacheError>,
    composer: Option<Entity<MailComposer>>,
    composer_subscription: Option<Subscription>,
    folders: Vec<MailFolder>,
    selected_folder: Option<FolderReference>,
    messages: Vec<MailMessage>,
    message_days: Rc<[MessageDay]>,
    clock: LocalClock,
    message_list_state: MessageListState,
    compact_pane: CompactMailPane,
    pane_layout: MailPaneLayout,
    message_row_sizes: Rc<Vec<gpui_kit::Size<gpui_kit::Pixels>>>,
    message_row_rem_size: Option<Pixels>,
    message_list_focus: FocusHandle,
    message_list_scroll: VirtualListScrollHandle,
    sync_state: Option<MailSyncState>,
    sync_status: SyncStatus,
    sync_task: Option<Task<()>>,
    message_detail_state: MessageDetailState,
    message_task: Option<Task<()>>,
    read_state_update: ReadStateUpdateStatus,
    folder_read_status: FolderReadStatus,
    message_update_task: Option<Task<()>>,
    follow_up_flag_update: FollowUpFlagUpdateStatus,
    junk_status_update: JunkStatusUpdateStatus,
    message_copy_status: MessageCopyStatus,
    message_move_status: MessageMoveStatus,
    well_known_folder_action_status: WellKnownFolderActionStatus,
    folder_create_status: FolderCreateStatus,
    folder_move_status: FolderMoveStatus,
    folder_move_picker_needs_sync: bool,
    folder_move_dialog_open: bool,
    folder_move_query_task: Option<Task<()>>,
    folder_rename_status: FolderRenameStatus,
    folder_rename_dialog_open: bool,
    mail_write_recovery_reason: Option<MailWriteRecoveryReason>,
    selected_folder_write_sync_required: bool,
}

#[derive(Clone, Copy, PartialEq)]
struct MessageListWidth(Rems);

impl MessageListWidth {
    const DEFAULT: Self = Self(MESSAGE_LIST_DEFAULT_WIDTH);

    fn from_pixels(width: Pixels, rem_size: Pixels) -> Self {
        Self(rems(
            (width / rem_size).clamp(MESSAGE_LIST_MIN_WIDTH.0, MESSAGE_LIST_MAX_WIDTH.0),
        ))
    }

    fn to_pixels(self, rem_size: Pixels) -> Pixels {
        self.0.to_pixels(rem_size)
    }
}

struct MailPaneLayout {
    resizable_state: Entity<ResizableState>,
    message_list_width: MessageListWidth,
    rem_size: Option<Pixels>,
}

impl MailPaneLayout {
    fn new(cx: &mut Context<MailView>) -> Self {
        Self {
            resizable_state: cx.new(|_| ResizableState::default()),
            message_list_width: MessageListWidth::DEFAULT,
            rem_size: None,
        }
    }

    fn sync_rem_size(&mut self, rem_size: Pixels, cx: &mut Context<MailView>) {
        if self.rem_size.is_some_and(|previous| previous != rem_size) {
            self.resizable_state.update(cx, |state, _| state.clear());
        }
        self.rem_size = Some(rem_size);
    }

    fn record_dragged_width(&mut self, width: Pixels, rem_size: Pixels) {
        self.message_list_width = MessageListWidth::from_pixels(width, rem_size);
    }
}

struct MailComposerPresentation {
    title: &'static str,
    context: MailComposerContext,
}

enum MessageListState {
    Ready,
    Loading,
    Failed(MailWorkflowError),
}

fn empty_message_detail_copy(
    message_list_state: &MessageListState,
    selected_folder: Option<&FolderReference>,
    messages: &[MailMessage],
) -> &'static str {
    match (message_list_state, selected_folder, messages.is_empty()) {
        (MessageListState::Ready, Some(_), false) => "Select a message to read it",
        _ => "No message selected",
    }
}

enum MessageDetailState {
    Empty,
    Loading(MessageId),
    Opened(Box<OpenedMessage>),
    MoveCompleted {
        destination_folder: FolderReference,
        destination_label: String,
        open_action_label: &'static str,
    },
    DeleteCompleted,
    Failed {
        message_id: MessageId,
        error: MailWorkflowError,
    },
}

struct MailFolderSnapshot {
    messages: Vec<MailMessage>,
    sync_state: Option<MailSyncState>,
    folder_write_sync_required: bool,
}

impl MailView {
    pub(crate) fn new(
        profile: AccountProfile,
        provider_kind: AccountProviderKind,
        workflow: Arc<dyn MailSession>,
        permission_requester: Arc<dyn MailPermissionRequester>,
        cx: &mut Context<Self>,
    ) -> Self {
        let mut view = Self {
            profile,
            provider_kind,
            workflow,
            permission_requester,
            pending_send: Err(MailCacheError::Unavailable),
            composer: None,
            composer_subscription: None,
            folders: Vec::new(),
            selected_folder: None,
            messages: Vec::new(),
            message_days: Rc::from([]),
            clock: LocalClock::system(),
            message_list_state: MessageListState::Loading,
            compact_pane: CompactMailPane::MessageList,
            pane_layout: MailPaneLayout::new(cx),
            message_row_sizes: Rc::new(Vec::new()),
            message_row_rem_size: None,
            message_list_focus: cx.focus_handle().tab_stop(true),
            message_list_scroll: VirtualListScrollHandle::new(),
            sync_state: None,
            sync_status: SyncStatus::LoadingCache,
            sync_task: None,
            message_detail_state: MessageDetailState::Empty,
            message_task: None,
            read_state_update: ReadStateUpdateStatus::Idle,
            folder_read_status: FolderReadStatus::Idle,
            message_update_task: None,
            follow_up_flag_update: FollowUpFlagUpdateStatus::Idle,
            junk_status_update: JunkStatusUpdateStatus::Idle,
            message_copy_status: MessageCopyStatus::Idle,
            message_move_status: MessageMoveStatus::Idle,
            well_known_folder_action_status: WellKnownFolderActionStatus::Idle,
            folder_create_status: FolderCreateStatus::Ready,
            folder_move_status: FolderMoveStatus::Idle,
            folder_move_picker_needs_sync: false,
            folder_move_dialog_open: false,
            folder_move_query_task: None,
            folder_rename_status: FolderRenameStatus::Ready,
            folder_rename_dialog_open: false,
            mail_write_recovery_reason: Some(MailWriteRecoveryReason::InitialSyncRequired),
            selected_folder_write_sync_required: true,
        };
        view.load_cache_and_sync(cx);
        view
    }

    fn selected_message_id(&self) -> Option<&MessageId> {
        match &self.message_detail_state {
            MessageDetailState::Loading(message_id)
            | MessageDetailState::Failed { message_id, .. } => Some(message_id),
            MessageDetailState::Opened(opened) => Some(opened.message().id()),
            MessageDetailState::Empty
            | MessageDetailState::MoveCompleted { .. }
            | MessageDetailState::DeleteCompleted => None,
        }
    }

    fn set_messages(&mut self, messages: Vec<MailMessage>) {
        self.message_list_scroll
            .scroll_to_item(0, ScrollStrategy::Top);
        self.message_days = message_days(&messages, &self.clock);
        self.messages = messages;
        // The row sizes depend on where the day groups start, so they must be rebuilt.
        self.message_row_rem_size = None;
    }

    fn update_message_row_sizes(&mut self, rem_size: Pixels) {
        if self.message_row_rem_size == Some(rem_size) {
            return;
        }

        self.message_row_sizes = row_sizes(&self.message_days, rem_size);
        self.message_row_rem_size = Some(rem_size);
    }

    fn selected_folder_name(&self) -> &str {
        self.selected_folder
            .as_ref()
            .and_then(|selected| {
                self.folders
                    .iter()
                    .find(|folder| folder.reference() == selected)
            })
            .map_or("Mail", MailFolder::display_name)
    }

    pub(crate) fn stop_pending_work(&mut self) {
        drop(self.sync_task.take());
        drop(self.message_task.take());
        drop(self.message_update_task.take());
        drop(self.folder_move_query_task.take());
        self.sync_status = SyncStatus::Idle;
        self.selected_folder = None;
        self.sync_state = None;
        self.folders.clear();
        self.set_messages(Vec::new());
        self.message_list_state = MessageListState::Ready;
        self.message_detail_state = MessageDetailState::Empty;
        self.read_state_update = ReadStateUpdateStatus::Idle;
        self.follow_up_flag_update = FollowUpFlagUpdateStatus::Idle;
        self.junk_status_update = JunkStatusUpdateStatus::Idle;
        self.message_copy_status = MessageCopyStatus::Idle;
        self.message_move_status = MessageMoveStatus::Idle;
        self.well_known_folder_action_status = WellKnownFolderActionStatus::Idle;
        self.folder_move_status = FolderMoveStatus::Idle;
        self.folder_move_picker_needs_sync = false;
        self.folder_move_dialog_open = false;
        self.mail_write_recovery_reason = None;
        self.selected_folder_write_sync_required = true;
    }

    pub(crate) fn can_navigate_away(&self) -> bool {
        !self.message_update_in_progress()
    }

    fn message_update_in_progress(&self) -> bool {
        self.message_update_task.is_some()
    }

    fn can_update_message_in(&self, folder: &FolderReference, action: MailAction) -> bool {
        self.profile.capabilities().mail().supports(action)
            && self.mail_write_recovery_reason.is_none()
            && !self.sync_status.is_sync_active()
            && !self.message_update_in_progress()
            && !matches!(self.sync_status, SyncStatus::Failed(_))
            && self.selected_folder.as_ref() == Some(folder)
            && !self.selected_folder_write_sync_required
    }

    fn open_composer(&mut self, window: &mut Window, cx: &mut Context<Self>) {
        if !self
            .profile
            .capabilities()
            .mail()
            .supports(MailAction::Send)
            || self.sync_status.is_sync_active()
        {
            return;
        }
        let title = if matches!(&self.pending_send, Ok(Some(_))) {
            "Resolve pending send"
        } else {
            "New message"
        };
        let presentation = MailComposerPresentation {
            title,
            context: self.composer_context(ComposerTarget::NewMessage),
        };
        self.present_composer(presentation, window, cx);
    }

    fn open_reply_composer(&mut self, window: &mut Window, cx: &mut Context<Self>) {
        if !self.can_open_reply(window, cx) {
            return;
        }
        let Some(target) = self.selected_reply_target() else {
            return;
        };
        let presentation = MailComposerPresentation {
            title: "Reply",
            context: self.composer_context(target),
        };
        self.present_composer(presentation, window, cx);
    }

    fn open_reply_all_composer(&mut self, window: &mut Window, cx: &mut Context<Self>) {
        if !self.can_open_draft_composer(MailAction::ReplyAll, window, cx) {
            return;
        }
        let Some(target) = self.selected_draft_target(MailAction::ReplyAll) else {
            return;
        };
        self.present_composer(
            MailComposerPresentation {
                title: "Reply all",
                context: self.composer_context(target),
            },
            window,
            cx,
        );
    }

    fn open_forward_composer(&mut self, window: &mut Window, cx: &mut Context<Self>) {
        if !self.can_open_draft_composer(MailAction::Forward, window, cx) {
            return;
        }
        let Some(target) = self.selected_draft_target(MailAction::Forward) else {
            return;
        };
        self.present_composer(
            MailComposerPresentation {
                title: "Forward",
                context: self.composer_context(target),
            },
            window,
            cx,
        );
    }

    fn can_open_reply(&self, window: &mut Window, cx: &mut App) -> bool {
        self.profile
            .capabilities()
            .mail()
            .supports(MailAction::Reply)
            && !self.sync_status.is_sync_active()
            && !self.message_update_in_progress()
            && matches!(&self.pending_send, Ok(None))
            && !window.has_active_sheet(cx)
    }

    fn can_open_draft_composer(
        &self,
        action: MailAction,
        window: &mut Window,
        cx: &mut App,
    ) -> bool {
        self.profile.capabilities().mail().supports(action)
            && !self.sync_status.is_sync_active()
            && !self.message_update_in_progress()
            && matches!(&self.pending_send, Ok(None))
            && !window.has_active_sheet(cx)
            && self.selected_draft_target(action).is_some()
    }

    fn selected_reply_target(&self) -> Option<ComposerTarget> {
        let MessageDetailState::Opened(opened) = &self.message_detail_state else {
            return None;
        };
        let message = opened.message();
        if self.selected_folder.as_ref() != Some(message.folder()) {
            return None;
        }
        Some(ComposerTarget::Reply {
            source: MailReplySource::new(message.folder().clone(), message.id().clone()),
            subject: message.metadata().subject().map(str::to_owned),
        })
    }

    fn selected_draft_target(&self, action: MailAction) -> Option<ComposerTarget> {
        let MessageDetailState::Opened(opened) = &self.message_detail_state else {
            return None;
        };
        let message = opened.message();
        if self.selected_folder.as_ref() != Some(message.folder())
            || !self.selected_message_is_cached(message.id())
        {
            return None;
        }
        let source = MailReplySource::new(message.folder().clone(), message.id().clone());
        let subject = message.metadata().subject().map(str::to_owned);
        match action {
            MailAction::ReplyAll => Some(ComposerTarget::ReplyAll { source, subject }),
            MailAction::Forward => Some(ComposerTarget::Forward { source, subject }),
            _ => None,
        }
    }

    fn composer_context(&self, target: ComposerTarget) -> MailComposerContext {
        MailComposerContext {
            workflow: Arc::clone(&self.workflow),
            permission_requester: Arc::clone(&self.permission_requester),
            account_id: self.profile.id().clone(),
            pending: self.pending_send.clone(),
            target,
        }
    }

    fn present_composer(
        &mut self,
        presentation: MailComposerPresentation,
        window: &mut Window,
        cx: &mut Context<Self>,
    ) {
        let MailComposerPresentation { title, context } = presentation;
        let composer = cx.new(|cx| MailComposer::new(context, window, cx));
        let subscription = self.subscribe_to_composer(&composer, cx);
        self.composer = Some(composer.clone());
        self.composer_subscription = Some(subscription);
        open_composer_sheet(window, cx, title, composer.clone());
        composer.update(cx, |composer, cx| composer.focus_entry_field(window, cx));
    }

    fn subscribe_to_composer(
        &mut self,
        composer: &Entity<MailComposer>,
        cx: &mut Context<Self>,
    ) -> Subscription {
        cx.subscribe(
            composer,
            |view, _, event: &MailComposerEvent, cx| match event {
                MailComposerEvent::PendingSendChanged(pending) => {
                    view.pending_send = Ok(pending.clone());
                    cx.notify();
                }
            },
        )
    }
}

fn open_composer_sheet(
    window: &mut Window,
    cx: &mut App,
    title: &'static str,
    composer: Entity<MailComposer>,
) {
    window.open_sheet(cx, move |sheet, _, cx| {
        let composer_for_close = composer.clone();
        sheet
            .overlay_closable(!composer.read(cx).operation_in_progress())
            .title(div().text_base().font_bold().child(title))
            .size(MAIL_COMPOSER_SHEET_WIDTH)
            .on_close(move |_, window, cx| {
                if composer_for_close.read(cx).operation_in_progress() {
                    open_composer_sheet(window, cx, title, composer_for_close.clone());
                }
            })
            .child(composer.clone())
    });
}

impl EventEmitter<MailViewEvent> for MailView {}

async fn load_folder_snapshot(
    workflow: &dyn MailSession,
    folder: &FolderReference,
) -> Result<MailFolderSnapshot, MailWorkflowError> {
    Ok(MailFolderSnapshot {
        messages: workflow.list_cached_messages(folder).await?,
        sync_state: workflow.cached_sync_state(folder).await?,
        folder_write_sync_required: workflow.folder_write_sync_required(folder).await?,
    })
}

fn sender_mailbox(message: &MailMessage) -> Option<&Mailbox> {
    message
        .metadata()
        .origin()
        .from_mailbox()
        .or_else(|| message.metadata().origin().sender())
}

fn message_sender(message: &MailMessage) -> String {
    sender_mailbox(message).map_or_else(
        || "Unknown sender".to_owned(),
        |mailbox| match mailbox_display_name(mailbox) {
            Some(name) => format!("{name} <{}>", mailbox.address()),
            None => mailbox.address().to_owned(),
        },
    )
}

/// The sender's display name, or their address when they have no name.
fn message_sender_name(message: &MailMessage) -> String {
    sender_mailbox(message).map_or_else(
        || "Unknown sender".to_owned(),
        |mailbox| {
            mailbox_display_name(mailbox)
                .unwrap_or_else(|| mailbox.address())
                .to_owned()
        },
    )
}

fn mailbox_display_name(mailbox: &Mailbox) -> Option<&str> {
    mailbox
        .display_name()
        .map(str::trim)
        .filter(|name| !name.is_empty())
}

fn mail_error_message(error: MailWorkflowError) -> &'static str {
    use einfach_mail_application::{MailCacheError, MailOperationError};

    match error {
        MailWorkflowError::Provider(MailOperationError::AccessDenied) => {
            "The mail server denied mail access. Review account permissions and try again."
        }
        MailWorkflowError::Provider(MailOperationError::SignInRequired) => {
            "Your account sign-in needs attention. Return to Accounts and connect again."
        }
        MailWorkflowError::Provider(MailOperationError::UnsupportedItemKind) => {
            UNSUPPORTED_ITEM_KIND_MESSAGE
        }
        MailWorkflowError::Provider(MailOperationError::RateLimited { .. }) => {
            "The mail server asked Einfach Mail to wait. Try again in a few minutes."
        }
        MailWorkflowError::Provider(MailOperationError::MoveOutcomeUnknown) => {
            "The message may have moved. Sync mail before trying again."
        }
        MailWorkflowError::Provider(MailOperationError::CopyOutcomeUnknown) => {
            "The copy may have completed. Sync mail before trying again."
        }
        MailWorkflowError::Provider(MailOperationError::ReadReceiptRisk) => {
            "Exchange might send a read receipt when this unread message moves. Mark the message as read, then try again."
        }
        MailWorkflowError::Provider(MailOperationError::MessageChanged) => {
            "This message changed or was moved elsewhere. Sync mail and try again."
        }
        MailWorkflowError::Cache(MailCacheError::MissingEncryptionKey) => {
            "The encrypted mail cache key is missing. Remove the local cache and sync again."
        }
        MailWorkflowError::Cache(MailCacheError::SyncStateChanged) => {
            "Another sync updated this folder. Choose Sync to continue."
        }
        MailWorkflowError::Cache(MailCacheError::Unavailable) => {
            "The encrypted mail cache is unavailable. Unlock your Linux keyring and try again."
        }
        MailWorkflowError::Cache(MailCacheError::MessageNotCached) => {
            "This message is no longer in the local cache. Sync the folder and try again."
        }
        MailWorkflowError::AccountMismatch => {
            "This folder belongs to another account. Open the matching account and try again."
        }
        MailWorkflowError::InvalidCopyDestination => {
            "The source or destination folder is unavailable, or both folders are the same. Sync mail and try again."
        }
        MailWorkflowError::OperationInProgress => {
            "Another mail operation is active. Try again shortly."
        }
        MailWorkflowError::InvalidMoveDestination | MailWorkflowError::FolderHierarchyChanged => {
            "The destination folder is unavailable. Sync mail and try again."
        }
        MailWorkflowError::AccountSyncRequired => ACCOUNT_SYNC_REQUIRED_MESSAGE,
        MailWorkflowError::AlreadyInWellKnownFolder(MailFolderKind::Archive) => {
            "This message is already in Archive."
        }
        MailWorkflowError::AlreadyInWellKnownFolder(MailFolderKind::DeletedItems) => {
            "This message is already in Deleted Items. Move it to another folder instead."
        }
        MailWorkflowError::AlreadyInWellKnownFolder(_) => "This message is already in that folder.",
        MailWorkflowError::WellKnownFolderUnavailable(MailFolderKind::Archive) => {
            "Archive is not available in the visible folder list. Sync mail and try again."
        }
        MailWorkflowError::WellKnownFolderUnavailable(MailFolderKind::DeletedItems) => {
            "Deleted Items is not available in the visible folder list. Sync mail and try again."
        }
        MailWorkflowError::WellKnownFolderUnavailable(_) => {
            "That folder is not available in the visible folder list. Sync mail and try again."
        }
        MailWorkflowError::FolderSyncRequired => "Sync this folder before changing messages.",
        MailWorkflowError::RepeatedCursor => {
            "Sync stopped because the service repeated a page. Try syncing again."
        }
        MailWorkflowError::RepeatedDeltaReset => {
            "The mail service reset the rebuild again. Choose Sync to resume from its saved checkpoint."
        }
        MailWorkflowError::PageLimitExceeded => {
            "Sync paused after many pages. Choose Sync to continue from its saved checkpoint."
        }
        MailWorkflowError::ResponseLimitExceeded => {
            "Sync paused after receiving a large amount of mail data. Choose Sync to continue from its saved checkpoint."
        }
        _ => "Couldn't complete this mail request. Check your connection and try again.",
    }
}

mod folder_navigation;
mod render;

pub(crate) use folder_navigation::MailFolderNavigation;

#[cfg(test)]
mod tests;
