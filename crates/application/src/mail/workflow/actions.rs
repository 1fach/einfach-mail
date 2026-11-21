use std::future::Future;

use einfach_mail_domain::{
    FolderReference, FollowUpFlagStatus, JunkStatus, MailAction, MailCapabilities, MailFolder,
    MailFolderKind, MessageId, ReadState,
};

use crate::shared::recovery::AccountWorkflowRecovery;
use crate::shared::reservations::OperationReservation;
use crate::{MailCache, MailCacheError, MailOperationError, MailProvider};

use super::{
    FollowUpFlagUpdateOutcome, MailWorkflow, MailWorkflowError, MarkFolderReadOutcome,
    MarkFolderReadReconciliation, MarkFolderReadReport, MessageCopyOutcome, MessageMoveOutcome,
    ReadStateUpdateOutcome, WellKnownFolderMoveOutcome,
};

fn mail_folder_is_visible(folders: &[MailFolder], reference: &FolderReference) -> bool {
    folders.iter().any(|folder| folder.reference() == reference)
}

enum MissingMoveFolder {
    Source,
    Destination,
}

#[derive(Clone, Copy)]
enum WellKnownFolderMoveIntent {
    Move(MailFolderKind),
    Junk(JunkStatus),
}

impl WellKnownFolderMoveIntent {
    fn destination_kind(self) -> MailFolderKind {
        match self {
            Self::Move(destination) => destination,
            Self::Junk(JunkStatus::Junk) => MailFolderKind::JunkEmail,
            Self::Junk(JunkStatus::NotJunk) => MailFolderKind::Inbox,
        }
    }

    fn required_action(self) -> MailAction {
        match self {
            Self::Move(destination) => MailAction::for_move_to(Some(destination)),
            Self::Junk(_) => MailAction::SetJunkStatus,
        }
    }
}

fn validate_visible_move_folders(
    folders: &[MailFolder],
    source: &FolderReference,
    destination: &FolderReference,
) -> Result<(), MissingMoveFolder> {
    if !mail_folder_is_visible(folders, source) {
        return Err(MissingMoveFolder::Source);
    }
    if !mail_folder_is_visible(folders, destination) {
        return Err(MissingMoveFolder::Destination);
    }
    Ok(())
}

impl<P: MailProvider, C: MailCache> MailWorkflow<P, C> {
    /// Sets a cached message's read state after Graph confirms the requested value.
    ///
    /// The operation commits a recovery marker before dispatching the provider request. A complete
    /// folder delta round clears the marker after an unknown outcome or process exit.
    ///
    /// # Errors
    ///
    /// Returns [`MailWorkflowError::AccountMismatch`] when the folder belongs to another account,
    /// [`MailOperationError::UnsupportedOperation`] before any reservation or marker when the
    /// provider lacks this action, a provider error when the request is rejected, a cache
    /// error when the message is absent or the marker cannot be committed,
    /// [`MailWorkflowError::AccountSyncRequired`] before a successful account sync or after a
    /// move whose outcome is unknown, [`MailWorkflowError::FolderSyncRequired`] while an earlier
    /// update awaits reconciliation, or [`MailWorkflowError::OperationInProgress`] when another
    /// operation owns the account or folder.
    pub async fn set_message_read_state(
        &self,
        folder: &FolderReference,
        message_id: &MessageId,
        requested: ReadState,
    ) -> Result<ReadStateUpdateOutcome, MailWorkflowError> {
        self.ensure_folder_account(folder)?;
        self.ensure_mail_action(MailAction::SetReadState).await?;
        let _reservation = self.prepare_message_write(folder, message_id).await?;

        let confirmed = self
            .confirm_message_update(
                folder,
                requested,
                self.provider
                    .set_message_read_state(folder, message_id, requested),
            )
            .await?;

        self.store_confirmed_read_state(folder, message_id, confirmed)
            .await
    }

    /// Marks all currently unread messages in one folder as read.
    ///
    /// The provider report is preserved separately from cache reconciliation. This workflow does
    /// not update cached message states or unread counts; a complete folder delta sync does that.
    ///
    /// # Errors
    ///
    /// Returns [`MailWorkflowError::AccountMismatch`] when the folder belongs to another account,
    /// [`MailOperationError::UnsupportedOperation`] before reservation or marker creation when the
    /// provider lacks this action, a provider error for a pre-dispatch refusal, a cache error when
    /// the marker cannot be committed or cleared, [`MailWorkflowError::AccountSyncRequired`] before
    /// a successful account sync, [`MailWorkflowError::FolderSyncRequired`] while an earlier write
    /// awaits reconciliation, or [`MailWorkflowError::OperationInProgress`] when another operation
    /// owns the account or folder.
    pub async fn mark_folder_read(
        &self,
        folder: &FolderReference,
    ) -> Result<MarkFolderReadOutcome, MailWorkflowError> {
        self.ensure_folder_account(folder)?;
        self.ensure_mail_action(MailAction::MarkFolderRead).await?;
        let _reservation = self.prepare_folder_write(folder).await?;
        let report = self.request_mark_folder_read(folder).await?;
        self.apply_mark_folder_read_report(folder, report).await
    }

    async fn request_mark_folder_read(
        &self,
        folder: &FolderReference,
    ) -> Result<MarkFolderReadReport, MailWorkflowError> {
        match self.provider.mark_folder_read(folder).await {
            Ok(report) => Ok(report),
            Err(error) => {
                self.cache
                    .clear_folder_write_sync_requirement(folder)
                    .await?;
                Err(error.into())
            }
        }
    }

    async fn apply_mark_folder_read_report(
        &self,
        folder: &FolderReference,
        report: MarkFolderReadReport,
    ) -> Result<MarkFolderReadOutcome, MailWorkflowError> {
        let reconciliation = mark_folder_read_reconciliation(report);
        if reconciliation == MarkFolderReadReconciliation::NotRequired {
            self.cache
                .clear_folder_write_sync_requirement(folder)
                .await?;
        }
        Ok(MarkFolderReadOutcome {
            report,
            reconciliation,
        })
    }

    async fn store_confirmed_read_state(
        &self,
        folder: &FolderReference,
        message_id: &MessageId,
        confirmed: ReadState,
    ) -> Result<ReadStateUpdateOutcome, MailWorkflowError> {
        match self
            .cache
            .set_message_read_state(folder, message_id, confirmed)
            .await
        {
            Ok(()) => Ok(ReadStateUpdateOutcome::ConfirmedAndCached(confirmed)),
            Err(cache_error) => Ok(ReadStateUpdateOutcome::ConfirmedNeedsSync {
                state: confirmed,
                cache_error,
            }),
        }
    }

    /// Sets a cached message's follow-up flag status after the provider confirms it.
    ///
    /// A SQLCipher recovery marker is committed before the provider request. A complete folder
    /// delta round removes the marker after an unknown outcome or process exit.
    ///
    /// # Errors
    ///
    /// Returns [`MailWorkflowError::AccountMismatch`] when the folder belongs to another account,
    /// [`MailOperationError::UnsupportedOperation`] before any reservation or marker when the
    /// provider lacks this action, a provider error when the request is rejected, a cache
    /// error when the message is absent or the marker cannot be committed,
    /// [`MailWorkflowError::AccountSyncRequired`] before a successful account sync or after a
    /// move whose outcome is unknown, [`MailWorkflowError::FolderSyncRequired`] while an earlier
    /// update awaits reconciliation, or [`MailWorkflowError::OperationInProgress`] when another
    /// operation owns the account or folder.
    pub async fn set_message_follow_up_flag_status(
        &self,
        folder: &FolderReference,
        message_id: &MessageId,
        requested: FollowUpFlagStatus,
    ) -> Result<FollowUpFlagUpdateOutcome, MailWorkflowError> {
        self.ensure_folder_account(folder)?;
        self.ensure_mail_action(MailAction::SetFollowUpFlagStatus)
            .await?;
        let _reservation = self.prepare_message_write(folder, message_id).await?;
        let confirmed = self
            .confirm_message_update(
                folder,
                requested,
                self.provider
                    .set_message_follow_up_flag_status(folder, message_id, requested),
            )
            .await?;

        match self
            .cache
            .set_message_follow_up_flag_status(folder, message_id, confirmed)
            .await
        {
            Ok(()) => Ok(FollowUpFlagUpdateOutcome::ConfirmedAndCached(confirmed)),
            Err(cache_error) => Ok(FollowUpFlagUpdateOutcome::ConfirmedNeedsSync {
                status: confirmed,
                cache_error,
            }),
        }
    }

    /// Moves a cached message between two visible folders in one account.
    ///
    /// The operation holds both folder reservations through provider dispatch
    /// and the cache transaction. A confirmed provider move remains successful
    /// when the cache transaction fails; the caller then synchronizes.
    ///
    /// The destination decides the required action ([`MailAction::for_move_to`]). A destination
    /// with no cached kind needs [`MailAction::Move`], and a provider without
    /// [`MailAction::Delete`] must also report that the destination is not its Deleted Items
    /// folder. The check runs before any marker, cache write, or provider move.
    ///
    /// # Errors
    ///
    /// Returns [`MailWorkflowError::AccountMismatch`] when either folder belongs
    /// to another account, [`MailWorkflowError::InvalidMoveDestination`] for identical,
    /// cross-account, or non-visible folders,
    /// [`MailOperationError::UnsupportedOperation`] when the provider lacks the destination's
    /// action or the destination is its Deleted Items folder, the provider error when the
    /// Deleted Items lookup fails for any other reason, a cache error when the folder
    /// tree or source message is unavailable, or a provider error when Graph
    /// does not confirm the move,
    /// or [`MailWorkflowError::OperationInProgress`] when an affected scope is busy.
    pub async fn move_message(
        &self,
        source_folder: &FolderReference,
        message_id: &MessageId,
        destination_folder: &FolderReference,
    ) -> Result<MessageMoveOutcome, MailWorkflowError> {
        self.ensure_folder_account(source_folder)?;
        self.ensure_folder_account(destination_folder)?;
        validate_move_folder_pair(source_folder, destination_folder)?;
        let _reservation =
            self.reserve_folders(&[source_folder.clone(), destination_folder.clone()])?;
        self.ensure_account_sync_ready()?;
        let visible_folders = self.cache.list_folders(source_folder.account_id()).await?;
        validate_visible_move_folders(&visible_folders, source_folder, destination_folder)
            .map_err(|_| MailWorkflowError::InvalidMoveDestination)?;
        self.ensure_move_destination_action(&visible_folders, destination_folder)
            .await?;
        self.ensure_move_folders_writable(source_folder, destination_folder)
            .await?;
        self.ensure_cached_message(source_folder, message_id)
            .await?;
        self.confirm_and_cache_move(source_folder, message_id, destination_folder, || {
            self.provider
                .move_message(source_folder, message_id, destination_folder)
        })
        .await
    }

    /// Copies a cached message to another visible folder in the same account.
    ///
    /// The source remains cached with its body. The provider capability is checked before folder
    /// reservations; after reservation, the workflow revalidates the visible folders and source.
    /// A successful provider response is cached under its returned destination ID. The workflow
    /// never retries an uncertain copy. Cancellation after dispatch or a cache failure requires a
    /// successful account sync before another write.
    ///
    /// # Errors
    ///
    /// Returns [`MailWorkflowError::AccountMismatch`] when either folder belongs to another
    /// account, [`MailWorkflowError::InvalidCopyDestination`] when the folders are identical or
    /// either is not visible, [`MailOperationError::UnsupportedOperation`] before reserving when
    /// the provider lacks Copy, [`MailWorkflowError::AccountSyncRequired`] until account sync has
    /// completed, [`MailWorkflowError::FolderSyncRequired`] while either folder needs
    /// reconciliation, a cache or provider error when the source or copy cannot be confirmed, or
    /// [`MailWorkflowError::OperationInProgress`] when another operation owns either folder.
    pub async fn copy_message(
        &self,
        source_folder: &FolderReference,
        message_id: &MessageId,
        destination_folder: &FolderReference,
    ) -> Result<MessageCopyOutcome, MailWorkflowError> {
        self.validate_copy_preflight(source_folder, message_id, destination_folder)
            .await?;
        self.ensure_mail_action(MailAction::Copy).await?;
        let _reservation = self
            .reserve_copy_folders(source_folder, message_id, destination_folder)
            .await?;
        self.confirm_and_cache_copy(source_folder, message_id, destination_folder)
            .await
    }

    async fn validate_copy_preflight(
        &self,
        source_folder: &FolderReference,
        message_id: &MessageId,
        destination_folder: &FolderReference,
    ) -> Result<(), MailWorkflowError> {
        self.ensure_folder_account(source_folder)?;
        self.ensure_folder_account(destination_folder)?;
        validate_copy_folder_pair(source_folder, destination_folder)?;
        self.ensure_copy_folders_visible(source_folder, destination_folder)
            .await?;
        self.ensure_cached_message(source_folder, message_id).await
    }

    async fn reserve_copy_folders(
        &self,
        source_folder: &FolderReference,
        message_id: &MessageId,
        destination_folder: &FolderReference,
    ) -> Result<OperationReservation, MailWorkflowError> {
        let reservation =
            self.reserve_folders(&[source_folder.clone(), destination_folder.clone()])?;
        self.ensure_account_sync_ready()?;
        self.ensure_copy_folders_visible(source_folder, destination_folder)
            .await?;
        self.ensure_cached_message(source_folder, message_id)
            .await?;
        self.ensure_move_folders_writable(source_folder, destination_folder)
            .await?;
        Ok(reservation)
    }

    /// Moves a cached message into a well-known folder in the active account.
    ///
    /// The workflow rejects a provider that lacks the action for `destination` before it reserves
    /// anything. It then reserves the source before resolving the destination, and holds both
    /// folder reservations through provider confirmation and cache reconciliation.
    ///
    /// # Errors
    ///
    /// Returns [`MailWorkflowError::AccountMismatch`] when the source belongs to
    /// another account, [`MailOperationError::UnsupportedOperation`] when the provider lacks
    /// the action for `destination`, [`MailWorkflowError::AccountSyncRequired`] before a successful
    /// account sync, [`MailWorkflowError::AlreadyInWellKnownFolder`] when the
    /// source is already the requested folder,
    /// [`MailWorkflowError::WellKnownFolderUnavailable`] when the provider reports that the
    /// mailbox has no such folder or the resolved destination is not visible in this account,
    /// [`MailWorkflowError::FolderSyncRequired`] when either folder needs
    /// reconciliation, a cache or provider error when the message cannot be
    /// moved, or [`MailWorkflowError::OperationInProgress`] when an affected
    /// scope is busy.
    pub async fn move_message_to_well_known_folder(
        &self,
        source_folder: &FolderReference,
        message_id: &MessageId,
        destination: MailFolderKind,
    ) -> Result<WellKnownFolderMoveOutcome, MailWorkflowError> {
        self.move_cached_message_to_well_known_folder(
            source_folder,
            message_id,
            WellKnownFolderMoveIntent::Move(destination),
        )
        .await
    }

    /// Sets junk status for a cached message using the provider's dedicated operation.
    ///
    /// The capability check happens before any reservation. The workflow resolves and reserves
    /// the destination, then uses the existing move confirmation, recovery, and cache transaction
    /// path. Graph moves to Junk Email or Inbox; a provider-specific junk operation may apply
    /// additional sender rules.
    ///
    /// # Errors
    ///
    /// Returns [`MailWorkflowError::AccountMismatch`] when the source belongs to another account,
    /// [`MailOperationError::UnsupportedOperation`] before any reservation or write when the
    /// provider lacks junk status, [`MailWorkflowError::AccountSyncRequired`] before a successful
    /// account sync, [`MailWorkflowError::AlreadyInWellKnownFolder`] when the message is already
    /// in the requested destination, [`MailWorkflowError::WellKnownFolderUnavailable`] when the
    /// provider reports that target unavailable or it is not visible in the account,
    /// [`MailWorkflowError::FolderSyncRequired`] while either folder needs reconciliation, a
    /// cache or provider error when the message cannot be moved, or
    /// [`MailWorkflowError::OperationInProgress`] when an affected scope is busy.
    pub async fn set_junk_status(
        &self,
        source_folder: &FolderReference,
        message_id: &MessageId,
        status: JunkStatus,
    ) -> Result<WellKnownFolderMoveOutcome, MailWorkflowError> {
        self.move_cached_message_to_well_known_folder(
            source_folder,
            message_id,
            WellKnownFolderMoveIntent::Junk(status),
        )
        .await
    }

    async fn move_cached_message_to_well_known_folder(
        &self,
        source_folder: &FolderReference,
        message_id: &MessageId,
        intent: WellKnownFolderMoveIntent,
    ) -> Result<WellKnownFolderMoveOutcome, MailWorkflowError> {
        let (destination_folder, _source_reservation, _destination_reservation) = self
            .prepare_well_known_folder_move(source_folder, message_id, intent)
            .await?;
        let cache_outcome = self
            .confirm_well_known_folder_move(source_folder, message_id, &destination_folder, intent)
            .await?;
        Ok(WellKnownFolderMoveOutcome {
            destination_folder,
            cache_outcome,
        })
    }

    async fn confirm_well_known_folder_move(
        &self,
        source_folder: &FolderReference,
        message_id: &MessageId,
        destination_folder: &FolderReference,
        intent: WellKnownFolderMoveIntent,
    ) -> Result<MessageMoveOutcome, MailWorkflowError> {
        self.confirm_and_cache_move(source_folder, message_id, destination_folder, || {
            self.dispatch_well_known_folder_move(
                source_folder,
                message_id,
                destination_folder,
                intent,
            )
        })
        .await
    }

    async fn dispatch_well_known_folder_move(
        &self,
        source_folder: &FolderReference,
        message_id: &MessageId,
        destination_folder: &FolderReference,
        intent: WellKnownFolderMoveIntent,
    ) -> Result<MessageId, MailOperationError> {
        match intent {
            WellKnownFolderMoveIntent::Move(_) => {
                self.provider
                    .move_message(source_folder, message_id, destination_folder)
                    .await
            }
            WellKnownFolderMoveIntent::Junk(status) => {
                self.provider
                    .set_junk_status(
                        source_folder,
                        message_id,
                        status,
                        destination_folder.folder_id(),
                    )
                    .await
            }
        }
    }

    async fn prepare_well_known_folder_move(
        &self,
        source_folder: &FolderReference,
        message_id: &MessageId,
        intent: WellKnownFolderMoveIntent,
    ) -> Result<(FolderReference, OperationReservation, OperationReservation), MailWorkflowError>
    {
        self.ensure_folder_account(source_folder)?;
        self.ensure_mail_action(intent.required_action()).await?;
        let _source_reservation = self.reserve_move_source(source_folder, message_id).await?;
        let destination_kind = intent.destination_kind();
        let destination_folder = self
            .resolve_well_known_folder(source_folder, destination_kind)
            .await?;
        let _destination_reservation = self
            .reserve_and_validate_move_destination(
                source_folder,
                &destination_folder,
                destination_kind,
            )
            .await?;
        Ok((
            destination_folder,
            _source_reservation,
            _destination_reservation,
        ))
    }

    async fn reserve_move_source(
        &self,
        source_folder: &FolderReference,
        message_id: &MessageId,
    ) -> Result<OperationReservation, MailWorkflowError> {
        let reservation = self.reserve_folders(std::slice::from_ref(source_folder))?;
        self.ensure_account_sync_ready()?;
        self.ensure_cached_message(source_folder, message_id)
            .await?;
        Ok(reservation)
    }

    async fn reserve_and_validate_move_destination(
        &self,
        source_folder: &FolderReference,
        destination_folder: &FolderReference,
        destination_kind: MailFolderKind,
    ) -> Result<OperationReservation, MailWorkflowError> {
        let reservation = self.reserve_folders(std::slice::from_ref(destination_folder))?;
        let visible_folders = self.cache.list_folders(source_folder.account_id()).await?;
        validate_visible_move_folders(&visible_folders, source_folder, destination_folder)
            .map_err(|missing| match missing {
                MissingMoveFolder::Source => MailWorkflowError::InvalidMoveDestination,
                MissingMoveFolder::Destination => {
                    MailWorkflowError::WellKnownFolderUnavailable(destination_kind)
                }
            })?;
        self.ensure_move_folders_writable(source_folder, destination_folder)
            .await?;
        Ok(reservation)
    }

    async fn resolve_well_known_folder(
        &self,
        source_folder: &FolderReference,
        destination: MailFolderKind,
    ) -> Result<FolderReference, MailWorkflowError> {
        let destination_folder = self
            .provider
            .well_known_folder(source_folder.account_id(), destination)
            .await?
            .ok_or(MailWorkflowError::WellKnownFolderUnavailable(destination))?;
        if destination_folder.account_id() != source_folder.account_id() {
            return Err(MailWorkflowError::WellKnownFolderUnavailable(destination));
        }
        if source_folder == &destination_folder {
            return Err(MailWorkflowError::AlreadyInWellKnownFolder(destination));
        }
        Ok(destination_folder)
    }

    async fn ensure_cached_message(
        &self,
        source_folder: &FolderReference,
        message_id: &MessageId,
    ) -> Result<(), MailWorkflowError> {
        if self
            .cache
            .read_message(source_folder, message_id)
            .await?
            .is_some()
        {
            Ok(())
        } else {
            Err(MailCacheError::MessageNotCached.into())
        }
    }

    async fn ensure_move_folders_writable(
        &self,
        source_folder: &FolderReference,
        destination_folder: &FolderReference,
    ) -> Result<(), MailWorkflowError> {
        for folder in [source_folder, destination_folder] {
            if self.cache.folder_write_sync_required(folder).await? {
                return Err(MailWorkflowError::FolderSyncRequired);
            }
        }
        Ok(())
    }

    /// Rejects `action` before any reservation, marker, cache write, or provider write when the
    /// provider's capabilities lack it.
    pub(super) async fn ensure_mail_action(
        &self,
        action: MailAction,
    ) -> Result<(), MailWorkflowError> {
        let capabilities = self.provider.mail_capabilities(&self.account_id).await?;
        require_mail_action(capabilities, action)
    }

    /// Rejects a move whose destination needs an action that the provider lacks.
    ///
    /// A destination without a cached kind may still be Deleted Items, because kinds stay
    /// unresolved after a failed resolution. A provider without [`MailAction::Delete`] is asked
    /// for its Deleted Items folder. The move goes on only when the provider confirms that the
    /// destination is not that folder or that the mailbox has none. Any lookup error ends the
    /// move, so an uncertain lookup never allows a delete.
    async fn ensure_move_destination_action(
        &self,
        visible_folders: &[MailFolder],
        destination: &FolderReference,
    ) -> Result<(), MailWorkflowError> {
        let kind = visible_folders
            .iter()
            .find(|folder| folder.reference() == destination)
            .and_then(MailFolder::kind);
        let capabilities = self.provider.mail_capabilities(&self.account_id).await?;
        require_mail_action(capabilities, MailAction::for_move_to(kind))?;
        if kind.is_none() && !capabilities.supports(MailAction::Delete) {
            self.ensure_not_deleted_items(destination).await?;
        }
        Ok(())
    }

    async fn ensure_not_deleted_items(
        &self,
        destination: &FolderReference,
    ) -> Result<(), MailWorkflowError> {
        match self
            .provider
            .well_known_folder(&self.account_id, MailFolderKind::DeletedItems)
            .await
        {
            Ok(Some(deleted_items)) if &deleted_items == destination => {
                Err(MailOperationError::UnsupportedOperation.into())
            }
            Ok(Some(_) | None) => Ok(()),
            Err(error) => Err(error.into()),
        }
    }

    pub(super) fn ensure_account_sync_ready(&self) -> Result<(), MailWorkflowError> {
        if self.recovery.mail_sync_ready() {
            Ok(())
        } else {
            Err(MailWorkflowError::AccountSyncRequired)
        }
    }

    async fn confirm_and_cache_move<F, Fut>(
        &self,
        source_folder: &FolderReference,
        message_id: &MessageId,
        destination_folder: &FolderReference,
        provider_move: F,
    ) -> Result<MessageMoveOutcome, MailWorkflowError>
    where
        F: FnOnce() -> Fut,
        Fut: Future<Output = Result<MessageId, MailOperationError>> + Send,
    {
        let mut reconciliation = MailSyncReconciliationGuard::new(&self.recovery);
        let confirmed_id = match provider_move().await {
            Ok(confirmed_id) => confirmed_id,
            Err(error) => {
                if error != MailOperationError::MoveOutcomeUnknown {
                    reconciliation.complete();
                }
                return Err(error.into());
            }
        };
        match self
            .cache
            .move_message(source_folder, destination_folder, message_id, &confirmed_id)
            .await
        {
            Ok(()) => {
                reconciliation.complete();
                Ok(MessageMoveOutcome::ConfirmedAndCached)
            }
            Err(_) => Ok(MessageMoveOutcome::ConfirmedNeedsSync),
        }
    }

    async fn confirm_and_cache_copy(
        &self,
        source_folder: &FolderReference,
        message_id: &MessageId,
        destination_folder: &FolderReference,
    ) -> Result<MessageCopyOutcome, MailWorkflowError> {
        let mut reconciliation = MailSyncReconciliationGuard::new(&self.recovery);
        let confirmed_id = self
            .confirm_copy(
                source_folder,
                message_id,
                destination_folder,
                &mut reconciliation,
            )
            .await?;
        match self
            .cache
            .copy_message(source_folder, destination_folder, message_id, &confirmed_id)
            .await
        {
            Ok(()) => {
                reconciliation.complete();
                Ok(MessageCopyOutcome::ConfirmedAndCached)
            }
            Err(_) => Ok(MessageCopyOutcome::ConfirmedNeedsSync),
        }
    }

    async fn confirm_copy(
        &self,
        source_folder: &FolderReference,
        message_id: &MessageId,
        destination_folder: &FolderReference,
        reconciliation: &mut MailSyncReconciliationGuard<'_>,
    ) -> Result<MessageId, MailWorkflowError> {
        match self
            .provider
            .copy_message(source_folder, message_id, destination_folder)
            .await
        {
            Ok(confirmed_id) if &confirmed_id != message_id => Ok(confirmed_id),
            Ok(_) => Err(MailOperationError::CopyOutcomeUnknown.into()),
            Err(error) => {
                if error != MailOperationError::CopyOutcomeUnknown {
                    reconciliation.complete();
                }
                Err(error.into())
            }
        }
    }

    async fn ensure_copy_folders_visible(
        &self,
        source_folder: &FolderReference,
        destination_folder: &FolderReference,
    ) -> Result<(), MailWorkflowError> {
        let folders = self.cache.list_folders(source_folder.account_id()).await?;
        if mail_folder_is_visible(&folders, source_folder)
            && mail_folder_is_visible(&folders, destination_folder)
        {
            Ok(())
        } else {
            Err(MailWorkflowError::InvalidCopyDestination)
        }
    }

    async fn prepare_message_write(
        &self,
        folder: &FolderReference,
        message_id: &MessageId,
    ) -> Result<OperationReservation, MailWorkflowError> {
        let reservation = self.reserve_folder_for_write(folder).await?;
        if self
            .cache
            .message_read_state(folder, message_id)
            .await?
            .is_none()
        {
            return Err(MailCacheError::MessageNotCached.into());
        }
        self.cache.require_folder_write_sync(folder).await?;
        Ok(reservation)
    }

    async fn prepare_folder_write(
        &self,
        folder: &FolderReference,
    ) -> Result<OperationReservation, MailWorkflowError> {
        let reservation = self.reserve_folder_for_write(folder).await?;
        self.cache.require_folder_write_sync(folder).await?;
        Ok(reservation)
    }

    async fn reserve_folder_for_write(
        &self,
        folder: &FolderReference,
    ) -> Result<OperationReservation, MailWorkflowError> {
        let reservation = self.reserve_folders(std::slice::from_ref(folder))?;
        self.ensure_account_sync_ready()?;
        if self.cache.folder_write_sync_required(folder).await? {
            return Err(MailWorkflowError::FolderSyncRequired);
        }
        Ok(reservation)
    }

    async fn confirm_message_update<T, F>(
        &self,
        folder: &FolderReference,
        requested: T,
        provider_update: F,
    ) -> Result<T, MailWorkflowError>
    where
        T: Copy + Eq + Send,
        F: Future<Output = Result<T, MailOperationError>> + Send,
    {
        let confirmed = match provider_update.await {
            Ok(confirmed) => confirmed,
            Err(MailOperationError::MessageUpdateOutcomeUnknown) => {
                return Err(MailOperationError::MessageUpdateOutcomeUnknown.into());
            }
            Err(error) => {
                self.cache
                    .clear_folder_write_sync_requirement(folder)
                    .await?;
                return Err(error.into());
            }
        };
        (confirmed == requested)
            .then_some(confirmed)
            .ok_or_else(|| MailOperationError::MessageUpdateOutcomeUnknown.into())
    }
}

fn mark_folder_read_reconciliation(report: MarkFolderReadReport) -> MarkFolderReadReconciliation {
    match report {
        MarkFolderReadReport::NoUnread => MarkFolderReadReconciliation::NotRequired,
        MarkFolderReadReport::Items(counts) if counts.is_complete_all_failed() => {
            MarkFolderReadReconciliation::NotRequired
        }
        MarkFolderReadReport::FolderLevel(_) | MarkFolderReadReport::Items(_) => {
            MarkFolderReadReconciliation::FolderDeltaRequired
        }
    }
}

fn require_mail_action(
    capabilities: MailCapabilities,
    action: MailAction,
) -> Result<(), MailWorkflowError> {
    if capabilities.supports(action) {
        Ok(())
    } else {
        Err(MailOperationError::UnsupportedOperation.into())
    }
}

fn validate_move_folder_pair(
    source_folder: &FolderReference,
    destination_folder: &FolderReference,
) -> Result<(), MailWorkflowError> {
    if source_folder.account_id() == destination_folder.account_id()
        && source_folder != destination_folder
    {
        Ok(())
    } else {
        Err(MailWorkflowError::InvalidMoveDestination)
    }
}

fn validate_copy_folder_pair(
    source_folder: &FolderReference,
    destination_folder: &FolderReference,
) -> Result<(), MailWorkflowError> {
    if source_folder == destination_folder {
        Err(MailWorkflowError::InvalidCopyDestination)
    } else {
        Ok(())
    }
}

/// Requires another successful account sync when a move or copy needs reconciliation.
#[must_use = "dropping an unresolved mail sync guard blocks writes until sync"]
pub(super) struct MailSyncReconciliationGuard<'a> {
    recovery: &'a AccountWorkflowRecovery,
    complete: bool,
}

impl<'a> MailSyncReconciliationGuard<'a> {
    pub(super) fn new(recovery: &'a AccountWorkflowRecovery) -> Self {
        Self {
            recovery,
            complete: false,
        }
    }

    pub(super) fn complete(&mut self) {
        self.complete = true;
    }
}

impl Drop for MailSyncReconciliationGuard<'_> {
    fn drop(&mut self) {
        if !self.complete {
            self.recovery.mark_mail_sync_required();
        }
    }
}
