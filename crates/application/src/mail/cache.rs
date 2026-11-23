//! Local mail storage contracts used by synchronization and cached browsing.

use std::{future::Future, time::SystemTime};

use einfach_mail_domain::{
    AccountId, FolderReference, FollowUpFlagStatus, MailFolder, MailFolderKindResolution,
    MailMessage, MailSendOperationId, MessageBody, MessageDeltaLink, MessageId, PendingMailSend,
    ReadState,
};
use thiserror::Error;

use crate::MessageDeltaRequest;

/// A user-safe category for a local mail cache failure.
#[derive(Clone, Copy, Debug, Eq, Error, PartialEq)]
pub enum MailCacheError {
    /// The encrypted cache or its credential service is unavailable.
    #[error("the local mail cache is unavailable")]
    Unavailable,
    /// Another cache handle, initialization, or removal owns an account lock.
    #[error("the local mail cache is in use")]
    InUse,
    /// The cache exists but its encryption key is missing or malformed.
    #[error("the local mail cache encryption key is unavailable")]
    MissingEncryptionKey,
    /// Stored values do not satisfy the current mail domain contract.
    #[error("the local mail cache contains invalid data")]
    InvalidData,
    /// The requested account does not own the cache or folder reference.
    #[error("the local mail cache belongs to another account")]
    AccountMismatch,
    /// The requested message is not present in the cached folder.
    #[error("the message is not in the local mail cache")]
    MessageNotCached,
    /// Another synchronization advanced the folder checkpoint.
    #[error("the folder synchronization checkpoint changed")]
    SyncStateChanged,
    /// Another unresolved send already exists for this account.
    #[error("a previous mail send needs to be resolved")]
    SendAlreadyPending,
    /// The operation ID does not match the account's pending send marker.
    #[error("the pending mail send does not match the requested operation")]
    PendingSendMismatch,
    /// The account has no pending send marker with the requested ID.
    #[error("the pending mail send no longer exists")]
    PendingSendNotFound,
}

/// A folder's account-wide cutoff and message delta checkpoints.
#[derive(Clone, Debug, Eq, PartialEq)]
pub struct MailSyncState {
    cutoff: SystemTime,
    delta_link: Option<MessageDeltaLink>,
    next_link: Option<MessageDeltaLink>,
    last_synchronized_at: Option<SystemTime>,
    full_sync_generation: Option<u64>,
    checkpoint_revision: u64,
}

impl MailSyncState {
    /// Creates state for a folder whose initial delta query has not started.
    #[must_use]
    pub fn initial(cutoff: SystemTime) -> Self {
        Self {
            cutoff,
            delta_link: None,
            next_link: None,
            last_synchronized_at: None,
            full_sync_generation: None,
            checkpoint_revision: 0,
        }
    }

    /// Restores a checkpoint after the persistence boundary validates its stored timestamps.
    ///
    /// # Errors
    ///
    /// Returns [`MailCacheError::InvalidData`] when cursor, completion-time,
    /// and replacement-generation values are inconsistent.
    pub fn from_checkpoint(
        cutoff: SystemTime,
        delta_link: Option<MessageDeltaLink>,
        next_link: Option<MessageDeltaLink>,
        last_synchronized_at: Option<SystemTime>,
        full_sync_generation: Option<u64>,
        checkpoint_revision: u64,
    ) -> Result<Self, MailCacheError> {
        if (last_synchronized_at.is_some() && delta_link.is_none())
            || full_sync_generation.is_some_and(|generation| generation == 0)
            || (full_sync_generation.is_some() && next_link.is_none())
        {
            return Err(MailCacheError::InvalidData);
        }
        Ok(Self {
            cutoff,
            delta_link,
            next_link,
            last_synchronized_at,
            full_sync_generation,
            checkpoint_revision,
        })
    }

    /// Returns the fixed cutoff shared by this account's mail folders.
    #[must_use]
    pub fn cutoff(&self) -> SystemTime {
        self.cutoff
    }

    /// Returns the completed round's opaque delta link, if one exists.
    #[must_use]
    pub fn delta_link(&self) -> Option<&MessageDeltaLink> {
        self.delta_link.as_ref()
    }

    /// Returns the in-progress page link, if a round was interrupted.
    #[must_use]
    pub fn next_link(&self) -> Option<&MessageDeltaLink> {
        self.next_link.as_ref()
    }

    /// Returns the time when the last complete round committed.
    #[must_use]
    pub fn last_synchronized_at(&self) -> Option<SystemTime> {
        self.last_synchronized_at
    }

    /// Returns whether the folder is replacing its cached message snapshot.
    #[must_use]
    pub fn is_rebuilding(&self) -> bool {
        self.full_sync_generation.is_some()
    }

    /// Returns the active replacement snapshot generation, if one exists.
    #[must_use]
    pub fn full_sync_generation(&self) -> Option<u64> {
        self.full_sync_generation
    }

    /// Returns the revision of this folder's persisted synchronization checkpoint.
    #[must_use]
    pub fn checkpoint_revision(&self) -> u64 {
        self.checkpoint_revision
    }

    /// Selects the next request while preferring an interrupted round checkpoint.
    #[must_use]
    pub fn request(&self) -> MessageDeltaRequest {
        self.next_link
            .as_ref()
            .or(self.delta_link.as_ref())
            .map_or(MessageDeltaRequest::Initial, |link| {
                MessageDeltaRequest::Continue(link.clone())
            })
    }

    /// Returns whether a complete delta link has been committed without a pending page.
    #[must_use]
    pub fn is_synchronized(&self) -> bool {
        self.delta_link.is_some() && self.next_link.is_none()
    }
}

/// Reads and atomically updates the encrypted local mail cache.
pub trait MailCache: Send + Sync {
    /// Replaces one account's visible folder tree and preserves matching cached records.
    ///
    /// Each folder's [`MailFolder::unread_count`] is the count that the provider reported, and
    /// `None` clears it. Storing it does not change the count that
    /// [`list_folders`](Self::list_folders) returns. That count follows the provider's count
    /// only when [`commit_delta_page`](Self::commit_delta_page) completes a round.
    ///
    /// Each folder's [`MailFolder::kind`] is ignored. A folder that is already cached keeps
    /// its stored kind, and a new folder has no resolved kind until
    /// [`store_folder_kinds`](Self::store_folder_kinds) runs.
    ///
    /// # Errors
    ///
    /// Returns [`MailCacheError::AccountMismatch`] for a different cache account,
    /// [`MailCacheError::InvalidData`] for inconsistent folder identities, or
    /// [`MailCacheError::Unavailable`] when the transaction fails.
    fn replace_folders(
        &self,
        account_id: &AccountId,
        folders: Vec<MailFolder>,
    ) -> impl Future<Output = Result<(), MailCacheError>> + Send + '_;

    /// Returns whether folder-kind resolution for `account_id` needs another provider attempt.
    ///
    /// This includes unresolved folder rows and a pending account-level retry marker, which
    /// remains useful when every cached folder already has an assigned or ordinary kind.
    ///
    /// # Errors
    ///
    /// Returns [`MailCacheError::AccountMismatch`] for a different cache account or
    /// [`MailCacheError::Unavailable`] when the cache cannot be read.
    fn has_unresolved_folder_kinds(
        &self,
        account_id: &AccountId,
    ) -> impl Future<Output = Result<bool, MailCacheError>> + Send + '_;

    /// Stores the provider's assigned, absent, and unresolved kind outcomes for `account_id`.
    ///
    /// Assigned and absent outcomes update only their kinds. An unresolved outcome clears that
    /// kind's previous folder to unresolved. A partial resolution keeps unrelated ordinary
    /// folders unchanged and schedules a retry. A complete resolution marks all unmatched folders
    /// ordinary and clears the retry state. A folder named by the provider but not cached is
    /// ignored.
    ///
    /// # Errors
    ///
    /// Returns [`MailCacheError::AccountMismatch`] for a different cache account or
    /// [`MailCacheError::Unavailable`] when the transaction fails.
    fn store_folder_kinds(
        &self,
        account_id: &AccountId,
        resolution: MailFolderKindResolution,
    ) -> impl Future<Output = Result<(), MailCacheError>> + Send + '_;

    /// Stores the account's initial cutoff once, including when it has no visible folders.
    ///
    /// # Errors
    ///
    /// Returns [`MailCacheError::AccountMismatch`] for another account,
    /// [`MailCacheError::InvalidData`] when the stored query scope is unsupported,
    /// or [`MailCacheError::Unavailable`] when the transaction fails.
    fn ensure_account_sync_scope(
        &self,
        account_id: &AccountId,
        initial_cutoff: SystemTime,
    ) -> impl Future<Output = Result<(), MailCacheError>> + Send + '_;

    /// Returns the fixed cutoff and cursor state, creating them only for a new folder scope.
    ///
    /// # Errors
    ///
    /// Returns [`MailCacheError::AccountMismatch`] for a different cache account,
    /// [`MailCacheError::InvalidData`] when the folder is not cached, or
    /// [`MailCacheError::Unavailable`] when the transaction fails.
    fn ensure_sync_state(
        &self,
        folder: &FolderReference,
        initial_cutoff: SystemTime,
    ) -> impl Future<Output = Result<MailSyncState, MailCacheError>> + Send + '_;

    /// Returns a folder's existing sync state without creating a new cutoff.
    ///
    /// # Errors
    ///
    /// Returns [`MailCacheError::AccountMismatch`] for another account,
    /// [`MailCacheError::InvalidData`] when persisted state is malformed, or
    /// [`MailCacheError::Unavailable`] when the cache cannot be read.
    fn load_sync_state(
        &self,
        folder: &FolderReference,
    ) -> impl Future<Output = Result<Option<MailSyncState>, MailCacheError>> + Send + '_;

    /// Applies one page when `expected_state` still matches the stored checkpoint.
    ///
    /// The store reads the fixed cutoff from the scope. A `Next` link updates
    /// only the in-progress checkpoint; a `Complete` link replaces the durable
    /// delta link and records the completion time. Each accepted page advances
    /// the checkpoint revision atomically with its changes.
    ///
    /// An accepted `Complete` page also sets the folder's unread count to the count that the
    /// provider last reported, in the same transaction. A rejected page changes no count.
    ///
    /// # Errors
    ///
    /// Returns [`MailCacheError::AccountMismatch`] for a different cache account,
    /// [`MailCacheError::SyncStateChanged`] when another synchronization advanced
    /// the checkpoint, [`MailCacheError::InvalidData`] for malformed cached values,
    /// or [`MailCacheError::Unavailable`] when the transaction fails.
    fn commit_delta_page(
        &self,
        folder: &FolderReference,
        expected_state: &MailSyncState,
        page: einfach_mail_domain::MessageDeltaPage,
        completed_at: SystemTime,
    ) -> impl Future<Output = Result<MailSyncState, MailCacheError>> + Send + '_;

    /// Saves a reset link when `expected_state` still matches the stored checkpoint.
    ///
    /// Existing messages and bodies remain available until the final replacement
    /// page commits. Starting a replacement atomically advances the checkpoint
    /// revision.
    ///
    /// # Errors
    ///
    /// Returns [`MailCacheError::AccountMismatch`] for another account,
    /// [`MailCacheError::SyncStateChanged`] when another synchronization advanced
    /// the checkpoint, [`MailCacheError::InvalidData`] for a missing folder or
    /// exhausted generation, or [`MailCacheError::Unavailable`] when the transaction fails.
    fn begin_full_resync(
        &self,
        folder: &FolderReference,
        expected_state: &MailSyncState,
        reset_link: MessageDeltaLink,
    ) -> impl Future<Output = Result<MailSyncState, MailCacheError>> + Send + '_;

    /// Returns all visible folders saved for `account_id`.
    ///
    /// Each folder's [`MailFolder::unread_count`] is the count to show. It starts from the
    /// provider's count at the folder's last completed round and then follows the read state
    /// of the cached messages, so a cached message that is marked read, moved, or removed
    /// changes it at once. It is `None` until a round completes for the folder, and when the
    /// provider reported no count.
    ///
    /// Each folder's [`MailFolder::kind`] is its stored kind. It is `None` for an ordinary
    /// folder and for a folder whose kind is not resolved yet.
    ///
    /// # Errors
    ///
    /// Returns [`MailCacheError::AccountMismatch`] for a different cache account,
    /// [`MailCacheError::InvalidData`] for malformed stored folders, or
    /// [`MailCacheError::Unavailable`] when the cache cannot be read.
    fn list_folders(
        &self,
        account_id: &AccountId,
    ) -> impl Future<Output = Result<Vec<MailFolder>, MailCacheError>> + Send + '_;

    /// Returns cached message metadata in newest-first order.
    ///
    /// # Errors
    ///
    /// Returns [`MailCacheError::AccountMismatch`] for another account,
    /// [`MailCacheError::InvalidData`] for malformed stored messages, or
    /// [`MailCacheError::Unavailable`] when the cache cannot be read.
    fn list_messages(
        &self,
        folder: &FolderReference,
    ) -> impl Future<Output = Result<Vec<MailMessage>, MailCacheError>> + Send + '_;

    /// Returns cached metadata and body for one message.
    ///
    /// # Errors
    ///
    /// Returns [`MailCacheError::AccountMismatch`] for another account,
    /// [`MailCacheError::InvalidData`] for malformed stored messages, or
    /// [`MailCacheError::Unavailable`] when the cache cannot be read.
    fn read_message(
        &self,
        folder: &FolderReference,
        message_id: &einfach_mail_domain::MessageId,
    ) -> impl Future<Output = Result<Option<(MailMessage, Option<MessageBody>)>, MailCacheError>>
    + Send
    + '_;

    /// Returns the cached read state for a message in `folder`.
    ///
    /// `Ok(None)` means the message is not cached under this folder identity.
    ///
    /// # Errors
    ///
    /// Returns [`MailCacheError::AccountMismatch`] for another account or
    /// [`MailCacheError::Unavailable`] when the cache cannot be read.
    fn message_read_state(
        &self,
        folder: &FolderReference,
        message_id: &MessageId,
    ) -> impl Future<Output = Result<Option<ReadState>, MailCacheError>> + Send + '_;

    /// Stores a confirmed read state for a message that remains in `folder`.
    ///
    /// # Errors
    ///
    /// Returns [`MailCacheError::AccountMismatch`] for another account,
    /// [`MailCacheError::MessageNotCached`] when the message is absent,
    /// [`MailCacheError::Unavailable`] when the write fails.
    fn set_message_read_state(
        &self,
        folder: &FolderReference,
        message_id: &MessageId,
        read_state: ReadState,
    ) -> impl Future<Output = Result<(), MailCacheError>> + Send + '_;

    /// Returns whether `folder` is blocked until a complete delta round commits.
    ///
    /// # Errors
    ///
    /// Returns [`MailCacheError::AccountMismatch`] for another account or
    /// [`MailCacheError::Unavailable`] when the cache cannot be read.
    fn folder_write_sync_required(
        &self,
        folder: &FolderReference,
    ) -> impl Future<Output = Result<bool, MailCacheError>> + Send + '_;

    /// Commits a folder recovery marker before a message PATCH is dispatched.
    ///
    /// # Errors
    ///
    /// Returns [`MailCacheError::AccountMismatch`] for another account,
    /// [`MailCacheError::InvalidData`] when the folder is absent, or
    /// [`MailCacheError::Unavailable`] when the marker cannot be committed.
    fn require_folder_write_sync(
        &self,
        folder: &FolderReference,
    ) -> impl Future<Output = Result<(), MailCacheError>> + Send + '_;

    /// Removes a folder recovery marker after a definite provider rejection.
    ///
    /// # Errors
    ///
    /// Returns [`MailCacheError::AccountMismatch`] for another account or
    /// [`MailCacheError::Unavailable`] when the marker cannot be removed.
    fn clear_folder_write_sync_requirement(
        &self,
        folder: &FolderReference,
    ) -> impl Future<Output = Result<(), MailCacheError>> + Send + '_;

    /// Stores a confirmed follow-up flag status for a message in `folder`.
    ///
    /// The cache update and removal of the folder recovery marker commit together.
    ///
    /// # Errors
    ///
    /// Returns [`MailCacheError::AccountMismatch`] for another account,
    /// [`MailCacheError::MessageNotCached`] when the message is absent, or
    /// [`MailCacheError::Unavailable`] when the update cannot be committed.
    fn set_message_follow_up_flag_status(
        &self,
        folder: &FolderReference,
        message_id: &MessageId,
        status: FollowUpFlagStatus,
    ) -> impl Future<Output = Result<(), MailCacheError>> + Send + '_;

    /// Moves a cached message between folders without dropping its body.
    ///
    /// The row leaves `source_folder` under `source_message_id` and arrives in
    /// `destination_folder` under `destination_message_id`, which the provider
    /// confirmed and which may equal the source ID. Metadata, read and flag
    /// state, and the body move with the row.
    ///
    /// When the destination folder already holds `destination_message_id`,
    /// the implementation keeps destination metadata and body values, fills
    /// missing nullable metadata from the source, and copies the source body
    /// only when the destination has no body. It then removes the source row in
    /// the same transaction.
    ///
    /// # Errors
    ///
    /// Returns [`MailCacheError::AccountMismatch`] when either folder belongs
    /// to another account, [`MailCacheError::MessageNotCached`] when the source
    /// message is absent, [`MailCacheError::InvalidData`] when the destination
    /// folder is not in the cache or both folder references are equal, or
    /// [`MailCacheError::Unavailable`] when the transaction fails. After an
    /// error the source row is unchanged.
    fn move_message(
        &self,
        source_folder: &FolderReference,
        destination_folder: &FolderReference,
        source_message_id: &MessageId,
        destination_message_id: &MessageId,
    ) -> impl Future<Output = Result<(), MailCacheError>> + Send + '_;

    /// Copies a cached message to another folder under its provider-confirmed ID.
    ///
    /// The transaction retains the source row and body. If synchronization already inserted the
    /// destination ID, destination values win and missing nullable metadata or body values are
    /// filled from the source.
    ///
    /// # Errors
    ///
    /// Returns [`MailCacheError::AccountMismatch`] when either folder belongs to another account,
    /// [`MailCacheError::MessageNotCached`] when the source message is absent,
    /// [`MailCacheError::InvalidData`] when the destination folder is absent or both folders are
    /// equal, or the destination ID equals the source ID, or [`MailCacheError::Unavailable`] when
    /// the transaction fails. An error leaves the source row unchanged.
    fn copy_message(
        &self,
        source_folder: &FolderReference,
        destination_folder: &FolderReference,
        source_message_id: &MessageId,
        destination_message_id: &MessageId,
    ) -> impl Future<Output = Result<(), MailCacheError>> + Send + '_;

    /// Stores an opened raw body only when its message remains in the folder cache.
    ///
    /// # Errors
    ///
    /// Returns [`MailCacheError::AccountMismatch`] for another account,
    /// [`MailCacheError::MessageNotCached`] when the message is absent,
    /// [`MailCacheError::InvalidData`] for an unsupported body type, or
    /// [`MailCacheError::Unavailable`] when the write fails.
    fn store_message_body(
        &self,
        folder: &FolderReference,
        message_id: &einfach_mail_domain::MessageId,
        body: MessageBody,
    ) -> impl Future<Output = Result<(), MailCacheError>> + Send + '_;

    /// Loads the account's unresolved send marker without message content.
    ///
    /// # Errors
    ///
    /// Returns [`MailCacheError::AccountMismatch`] for another account,
    /// [`MailCacheError::InvalidData`] for malformed metadata, or
    /// [`MailCacheError::Unavailable`] when the cache cannot be read.
    fn load_pending_send(
        &self,
        account_id: &AccountId,
    ) -> impl Future<Output = Result<Option<PendingMailSend>, MailCacheError>> + Send + '_;

    /// Stages one body-free send marker before the provider request.
    ///
    /// # Errors
    ///
    /// Returns [`MailCacheError::AccountMismatch`] for another account,
    /// [`MailCacheError::SendAlreadyPending`] when a marker already exists,
    /// or [`MailCacheError::Unavailable`] when the write fails.
    fn stage_pending_send(
        &self,
        pending: &PendingMailSend,
    ) -> impl Future<Output = Result<(), MailCacheError>> + Send + '_;

    /// Atomically advances one matching pending-send marker to its next durable phase.
    ///
    /// Implementations preserve its account, operation, target, and creation time. The default
    /// fails closed for caches that do not support phase updates.
    ///
    /// # Errors
    ///
    /// Returns [`MailCacheError::AccountMismatch`] for another account,
    /// [`MailCacheError::PendingSendMismatch`] when the stored marker differs from `expected` or
    /// the transition is invalid, [`MailCacheError::PendingSendNotFound`] when the marker is gone,
    /// or [`MailCacheError::Unavailable`] when the transaction fails.
    fn advance_pending_send(
        &self,
        _expected: &PendingMailSend,
        _next: &PendingMailSend,
    ) -> impl Future<Output = Result<(), MailCacheError>> + Send + '_ {
        std::future::ready(Err(MailCacheError::Unavailable))
    }

    /// Clears only the marker with the matching operation identifier.
    ///
    /// # Errors
    ///
    /// Returns [`MailCacheError::AccountMismatch`] for another account,
    /// [`MailCacheError::PendingSendMismatch`] for a different operation,
    /// [`MailCacheError::PendingSendNotFound`] when no marker exists, or
    /// [`MailCacheError::Unavailable`] when the transaction fails.
    fn clear_pending_send(
        &self,
        account_id: &AccountId,
        operation_id: MailSendOperationId,
    ) -> impl Future<Output = Result<(), MailCacheError>> + Send + '_;
}
