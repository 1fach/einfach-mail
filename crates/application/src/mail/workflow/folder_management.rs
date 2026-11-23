use std::time::SystemTime;

use einfach_mail_domain::{FolderReference, MailAction, MailFolder, MailFolderKindResolution};

use super::actions::MailSyncReconciliationGuard;
use super::{MailSyncProgress, MailWorkflow, MailWorkflowError};
use crate::{
    FolderCreateRequest, FolderHierarchyEntry, FolderHierarchyEntryKind, FolderHierarchySnapshot,
    FolderMoveRequest, FolderMutationOutcome, FolderRenameRequest, MailCache, MailOperationError,
    MailProvider, shared::reservations::OperationReservation,
};

impl<P: MailProvider, C: MailCache> MailWorkflow<P, C> {
    /// Lists selectable destinations for moving a visible ordinary folder.
    ///
    /// The provider supplies one complete fresh hierarchy. Cached folders supply labels only; each
    /// selectable fresh entry must have the same account-scoped reference and parent in the cache.
    /// This query does not reserve the account, write to the provider or cache, or change sync
    /// readiness.
    ///
    /// # Errors
    ///
    /// Returns [`MailWorkflowError::AccountMismatch`] for a foreign source or snapshot,
    /// [`MailWorkflowError::AccountSyncRequired`] until a successful account sync,
    /// [`MailWorkflowError::FolderNotFound`] when the source is absent or hidden,
    /// [`MailWorkflowError::UnsupportedFolderType`] for a non-ordinary source,
    /// [`MailWorkflowError::WellKnownFolder`] for a protected source,
    /// [`MailWorkflowError::FolderKindsUnresolved`] when any protected identity is unresolved,
    /// or [`MailWorkflowError::FolderHierarchyChanged`] when a selectable fresh folder has no
    /// exact cached reference and parent. Provider and cache read failures are also returned.
    pub async fn list_folder_move_destinations(
        &self,
        source: &FolderReference,
    ) -> Result<Vec<MailFolder>, MailWorkflowError> {
        self.ensure_folder_account(source)?;
        self.ensure_folder_write_ready(MailAction::MoveFolder)
            .await?;
        let snapshot = self
            .provider
            .fresh_folder_hierarchy(&self.account_id)
            .await?;
        self.ensure_snapshot_account(&snapshot)?;
        require_visible_ordinary(&snapshot, source)?;
        self.ensure_not_well_known(source).await?;

        let cached_folders = self.cache.list_folders(&self.account_id).await?;
        move_destination_labels(&snapshot, source, &cached_folders)
    }

    /// Creates a folder after two complete fresh hierarchy preflights.
    ///
    /// The cache changes only through a full account sync after provider confirmation. A provider
    /// result that is uncertain is never replayed and blocks further writes until sync succeeds.
    ///
    /// # Errors
    ///
    /// Returns [`MailWorkflowError::AccountMismatch`] for a foreign parent or snapshot,
    /// [`MailWorkflowError::FolderNotFound`] or
    /// [`MailWorkflowError::UnsupportedFolderType`] when a non-root parent is not a visible
    /// ordinary folder, [`MailOperationError::UnsupportedOperation`] when this exact action is
    /// unavailable, [`MailWorkflowError::AccountSyncRequired`] until a full sync succeeds, or a
    /// provider, reservation, or cache error when the operation cannot complete.
    pub async fn create_folder(
        &self,
        request: FolderCreateRequest,
    ) -> Result<FolderMutationOutcome, MailWorkflowError> {
        let reservation = self.prepare_folder_create(&request).await?;
        self.finish_folder_write(
            reservation,
            self.provider.create_folder(&self.account_id, request),
        )
        .await
    }

    /// Renames a visible ordinary folder after two fresh hierarchy preflights.
    ///
    /// All six well-known folder identities must be resolved on both reads. The provider receives
    /// the target's parent from the second snapshot, or that snapshot's mailbox root for a root
    /// child. The cache changes only through a full account sync after provider confirmation.
    ///
    /// # Errors
    ///
    /// Returns [`MailWorkflowError::AccountMismatch`] for a foreign folder or snapshot,
    /// [`MailWorkflowError::FolderNotFound`] when the target is absent or hidden,
    /// [`MailWorkflowError::UnsupportedFolderType`] for a non-ordinary folder,
    /// [`MailWorkflowError::WellKnownFolder`] for a protected identity,
    /// [`MailWorkflowError::FolderKindsUnresolved`] when any protected identity is unresolved,
    /// [`MailOperationError::UnsupportedOperation`] when this exact action is unavailable, or a
    /// provider, reservation, or cache error when the operation cannot complete.
    pub async fn rename_folder(
        &self,
        request: FolderRenameRequest,
    ) -> Result<FolderMutationOutcome, MailWorkflowError> {
        let (reservation, expected_parent) = self.prepare_folder_rename(&request).await?;
        self.finish_folder_write(
            reservation,
            self.provider
                .rename_folder(&self.account_id, request, expected_parent),
        )
        .await
    }

    /// Moves a visible ordinary folder below another visible ordinary folder in the same account.
    ///
    /// The move refuses a destination equal to or below the source. All six well-known identities
    /// must be resolved on both fresh reads. The provider's returned reference is authoritative,
    /// and the cache changes only through a full account sync.
    ///
    /// # Errors
    ///
    /// Returns [`MailWorkflowError::AccountMismatch`] for a foreign source, destination, or
    /// snapshot, [`MailWorkflowError::FolderNotFound`] when either folder is absent or hidden,
    /// [`MailWorkflowError::UnsupportedFolderType`] for a non-ordinary folder,
    /// [`MailWorkflowError::WellKnownFolder`] for a protected source,
    /// [`MailWorkflowError::FolderKindsUnresolved`] when any protected identity is unresolved,
    /// [`MailWorkflowError::InvalidFolderDestination`] for the source itself or a descendant, or a
    /// provider, reservation, or cache error when the operation cannot complete.
    pub async fn move_folder(
        &self,
        request: FolderMoveRequest,
    ) -> Result<FolderMutationOutcome, MailWorkflowError> {
        let reservation = self.prepare_folder_move(&request).await?;
        self.finish_folder_write(
            reservation,
            self.provider.move_folder(&self.account_id, request),
        )
        .await
    }

    async fn prepare_folder_create(
        &self,
        request: &FolderCreateRequest,
    ) -> Result<OperationReservation, MailWorkflowError> {
        self.ensure_create_account(request)?;
        self.ensure_folder_write_ready(MailAction::CreateFolder)
            .await?;
        let first = self
            .provider
            .fresh_folder_hierarchy(&self.account_id)
            .await?;
        self.preflight_create(&first, request)?;
        let reservation = self.reserve_account(&self.account_id)?;
        self.ensure_folder_write_ready(MailAction::CreateFolder)
            .await?;
        let second = self
            .provider
            .fresh_folder_hierarchy(&self.account_id)
            .await?;
        self.preflight_create(&second, request)?;
        Ok(reservation)
    }

    async fn prepare_folder_rename(
        &self,
        request: &FolderRenameRequest,
    ) -> Result<(OperationReservation, FolderReference), MailWorkflowError> {
        self.ensure_folder_account(request.folder())?;
        self.ensure_folder_write_ready(MailAction::RenameFolder)
            .await?;
        let first = self
            .provider
            .fresh_folder_hierarchy(&self.account_id)
            .await?;
        self.preflight_rename(&first, request).await?;
        let reservation = self.reserve_account(&self.account_id)?;
        let expected_parent = self.prepare_reserved_rename_parent(request).await?;
        Ok((reservation, expected_parent))
    }

    async fn prepare_reserved_rename_parent(
        &self,
        request: &FolderRenameRequest,
    ) -> Result<FolderReference, MailWorkflowError> {
        self.ensure_folder_write_ready(MailAction::RenameFolder)
            .await?;
        let second = self
            .provider
            .fresh_folder_hierarchy(&self.account_id)
            .await?;
        let target = self.preflight_rename(&second, request).await?;
        Ok(target
            .parent()
            .cloned()
            .unwrap_or_else(|| second.mailbox_root().clone()))
    }

    async fn prepare_folder_move(
        &self,
        request: &FolderMoveRequest,
    ) -> Result<OperationReservation, MailWorkflowError> {
        self.ensure_folder_account(request.folder())?;
        self.ensure_folder_account(request.destination())?;
        self.ensure_folder_write_ready(MailAction::MoveFolder)
            .await?;
        let first = self
            .provider
            .fresh_folder_hierarchy(&self.account_id)
            .await?;
        self.preflight_move(&first, request).await?;
        let reservation = self.reserve_account(&self.account_id)?;
        self.ensure_folder_write_ready(MailAction::MoveFolder)
            .await?;
        let second = self
            .provider
            .fresh_folder_hierarchy(&self.account_id)
            .await?;
        self.preflight_move(&second, request).await?;
        Ok(reservation)
    }

    async fn ensure_folder_write_ready(&self, action: MailAction) -> Result<(), MailWorkflowError> {
        self.ensure_mail_action(action).await?;
        self.ensure_account_sync_ready()
    }

    fn ensure_create_account(
        &self,
        request: &FolderCreateRequest,
    ) -> Result<(), MailWorkflowError> {
        if let Some(parent) = request.parent() {
            self.ensure_folder_account(parent)?;
        }
        Ok(())
    }

    fn preflight_create(
        &self,
        snapshot: &FolderHierarchySnapshot,
        request: &FolderCreateRequest,
    ) -> Result<(), MailWorkflowError> {
        self.ensure_create_account(request)?;
        self.ensure_snapshot_account(snapshot)?;
        if let Some(parent) = request.parent() {
            require_visible_ordinary(snapshot, parent)?;
        }
        Ok(())
    }

    async fn preflight_rename<'snapshot>(
        &self,
        snapshot: &'snapshot FolderHierarchySnapshot,
        request: &FolderRenameRequest,
    ) -> Result<&'snapshot FolderHierarchyEntry, MailWorkflowError> {
        self.ensure_folder_account(request.folder())?;
        self.ensure_snapshot_account(snapshot)?;
        let target = require_visible_ordinary(snapshot, request.folder())?;
        self.ensure_not_well_known(request.folder()).await?;
        Ok(target)
    }

    async fn preflight_move(
        &self,
        snapshot: &FolderHierarchySnapshot,
        request: &FolderMoveRequest,
    ) -> Result<(), MailWorkflowError> {
        self.ensure_folder_account(request.folder())?;
        self.ensure_folder_account(request.destination())?;
        self.ensure_snapshot_account(snapshot)?;
        require_visible_ordinary(snapshot, request.folder())?;
        require_visible_ordinary(snapshot, request.destination())?;
        self.ensure_not_well_known(request.folder()).await?;

        if request.folder().folder_id() == request.destination().folder_id()
            || is_descendant(snapshot, request.folder(), request.destination())
        {
            return Err(MailWorkflowError::InvalidFolderDestination);
        }
        Ok(())
    }

    fn ensure_snapshot_account(
        &self,
        snapshot: &FolderHierarchySnapshot,
    ) -> Result<(), MailWorkflowError> {
        if snapshot.account_id() == &self.account_id {
            Ok(())
        } else {
            Err(MailWorkflowError::AccountMismatch)
        }
    }

    async fn ensure_not_well_known(
        &self,
        folder: &FolderReference,
    ) -> Result<(), MailWorkflowError> {
        let resolution = self.read_folder_kind_resolution().await?;
        if resolution.has_unresolved() {
            return Err(MailWorkflowError::FolderKindsUnresolved);
        }
        if is_well_known(&resolution, folder) {
            return Err(MailWorkflowError::WellKnownFolder);
        }
        Ok(())
    }

    async fn read_folder_kind_resolution(
        &self,
    ) -> Result<MailFolderKindResolution, MailWorkflowError> {
        match self.provider.folder_kinds(&self.account_id).await {
            Ok(resolution) => Ok(resolution),
            Err(MailOperationError::UnsupportedOperation) => {
                Err(MailWorkflowError::FolderKindsUnresolved)
            }
            Err(error) => Err(error.into()),
        }
    }

    async fn finish_folder_write<F>(
        &self,
        reservation: OperationReservation,
        write: F,
    ) -> Result<FolderMutationOutcome, MailWorkflowError>
    where
        F: std::future::Future<Output = Result<FolderReference, MailOperationError>> + Send,
    {
        let mut reconciliation = MailSyncReconciliationGuard::new(&self.recovery);
        let Some(confirmed_reference) =
            self.confirm_folder_write(write.await, &mut reconciliation)?
        else {
            return Ok(FolderMutationOutcome::OutcomeUnknownNeedsSync);
        };
        self.sync_confirmed_folder_write(reservation, &mut reconciliation, confirmed_reference)
            .await
    }

    fn confirm_folder_write(
        &self,
        write_result: Result<FolderReference, MailOperationError>,
        reconciliation: &mut MailSyncReconciliationGuard<'_>,
    ) -> Result<Option<FolderReference>, MailWorkflowError> {
        match write_result {
            Ok(reference) if reference.account_id() == &self.account_id => Ok(Some(reference)),
            Ok(_) | Err(MailOperationError::FolderWriteOutcomeUnknown) => Ok(None),
            Err(error) => {
                reconciliation.complete();
                Err(error.into())
            }
        }
    }

    async fn sync_confirmed_folder_write(
        &self,
        reservation: OperationReservation,
        reconciliation: &mut MailSyncReconciliationGuard<'_>,
        confirmed_reference: FolderReference,
    ) -> Result<FolderMutationOutcome, MailWorkflowError> {
        self.recovery.mark_mail_sync_required();
        drop(reservation);
        match self
            .synchronize_account(SystemTime::now(), &ignore_sync_progress)
            .await
        {
            Ok(_) => {
                reconciliation.complete();
                Ok(FolderMutationOutcome::ConfirmedAndSynced(
                    confirmed_reference,
                ))
            }
            Err(_sync_error) => Ok(FolderMutationOutcome::ConfirmedNeedsSync(
                confirmed_reference,
            )),
        }
    }
}

fn require_visible_ordinary<'a>(
    snapshot: &'a FolderHierarchySnapshot,
    reference: &FolderReference,
) -> Result<&'a FolderHierarchyEntry, MailWorkflowError> {
    let entry = snapshot
        .entries()
        .iter()
        .find(|entry| entry.reference() == reference)
        .filter(|entry| !entry.is_hidden())
        .ok_or(MailWorkflowError::FolderNotFound)?;

    if entry.kind() == FolderHierarchyEntryKind::OrdinaryMailFolder {
        Ok(entry)
    } else {
        Err(MailWorkflowError::UnsupportedFolderType)
    }
}

fn move_destination_labels(
    snapshot: &FolderHierarchySnapshot,
    source: &FolderReference,
    cached_folders: &[MailFolder],
) -> Result<Vec<MailFolder>, MailWorkflowError> {
    let eligible_entries = snapshot.entries().iter().filter(|entry| {
        !entry.is_hidden()
            && entry.kind() == FolderHierarchyEntryKind::OrdinaryMailFolder
            && entry.reference() != source
            && !is_descendant(snapshot, source, entry.reference())
    });

    eligible_entries
        .map(|entry| {
            let cached = cached_folders
                .iter()
                .find(|folder| folder.reference() == entry.reference())
                .filter(|folder| folder.parent() == entry.parent())
                .ok_or(MailWorkflowError::FolderHierarchyChanged)?;
            Ok(cached.clone())
        })
        .collect()
}

fn is_well_known(resolution: &MailFolderKindResolution, reference: &FolderReference) -> bool {
    resolution
        .assignments()
        .any(|(_, folder_id)| folder_id == reference.folder_id())
}

fn is_descendant(
    snapshot: &FolderHierarchySnapshot,
    ancestor: &FolderReference,
    candidate: &FolderReference,
) -> bool {
    let mut parent = snapshot
        .entries()
        .iter()
        .find(|entry| entry.reference() == candidate)
        .and_then(FolderHierarchyEntry::parent);

    while let Some(reference) = parent {
        if reference.folder_id() == ancestor.folder_id() {
            return true;
        }
        parent = snapshot
            .entries()
            .iter()
            .find(|entry| entry.reference() == reference)
            .and_then(FolderHierarchyEntry::parent);
    }
    false
}

fn ignore_sync_progress(_: MailSyncProgress) {}

#[cfg(test)]
mod tests;
