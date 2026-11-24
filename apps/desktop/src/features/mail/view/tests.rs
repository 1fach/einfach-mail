use std::{
    future::Future,
    pin::Pin,
    sync::{
        Arc, Mutex,
        atomic::{AtomicBool, AtomicUsize, Ordering},
    },
    time::{Duration, UNIX_EPOCH},
};

use einfach_mail_application::{
    AccountOperationError, MailCache, MailCacheError, MailOperationError, MailSendProviderError,
    MailSession, MailSyncState, MailWorkflow, MailWorkflowError, MessageBodyForDisplay,
};
use einfach_mail_domain::{
    AccountId, AccountProfile, FolderId, FolderReference, FollowUpFlagStatus, MailAction,
    MailCapabilities, MailFolder, MailFolderKind, MailMessage, Mailbox, MessageBody,
    MessageBodyType, MessageDeltaLink, MessageId, ReadState,
};
use gpui_kit::base::TextSelection;
use gpui_kit::component::WindowExt as _;
use gpui_kit::prelude::*;
use gpui_kit::test::TestEventExt as _;
use gpui_kit::test::TestQueryExt as _;
use gpui_kit::test::TestWindowExt as _;
use gpui_kit::{
    Entity, Modifiers, MouseButton, Role, ScrollStrategy, TestAppContext, VisualTestContext, point,
    px, size,
};

use super::super::composer::bind_mail_composer_keys;
use super::{
    CompactMailPane, FollowUpFlagUpdateStatus, MailFolderNavigation, MailPermissionRequester,
    MailSyncProgress, MailView, MailViewEvent, MailWriteRecoveryReason, MessageDetailState,
    MessageListState, MessageMoveMenuAction, ReadStateUpdateStatus, SyncStatus,
    WellKnownFolderActionStatus, bind_message_navigation_keys, empty_message_detail_copy,
    follow_up_flag_failure_message, mail_error_message, read_state_failure_message,
};
use crate::test_support::mail::{
    MessageCopyActionResponse, MessageMoveActionResponse, OfflineProvider, PermissionProvider,
    ReadStateActionResponse, ReadStateProvider, SYNTHETIC_MESSAGE_LABEL_PREFIX,
    append_synthetic_messages, fixture, mail_profile_with_capabilities, message_copy_provider,
    message_move_provider,
};
use crate::test_support::synthetic_account_id;
use crate::test_support::{test_element_is_visible, wait_for_ui_condition};

mod archive_command;
mod body_rendering;
mod composer;
mod day_groups;
mod folder_create;
mod folder_move;
mod folder_navigation;
mod folder_read;
mod folder_rename;
mod follow_up_flag;
mod helpers;
mod junk_status;
mod layout;
mod loading_sync;
mod message_actions;
mod message_copy;
mod message_list;
mod message_move;
mod message_preview;
#[cfg(feature = "ui-preview")]
mod preview_start;
mod read_state;
mod reader_command_bar;
mod reply_forward;
mod status_copy;

use helpers::*;
