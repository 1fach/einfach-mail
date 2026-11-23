use std::{
    future::{Future, ready},
    sync::Arc,
};

use huskarl::token::AccessToken;
use tokio_util::sync::CancellationToken;

use crate::error::GraphError;
use einfach_mail_application::{
    FolderCreateRequest, FolderHierarchySnapshot, FolderMoveRequest, FolderRenameRequest,
    MailOperationError, MailProvider, MailSendProviderError, MarkFolderReadReport,
    MessageDeltaRequest, MessageDeltaResponse,
};
use einfach_mail_domain::{
    AccountId, FolderId, FolderReference, FollowUpFlagStatus, JunkStatus, MailAction,
    MailCapabilities, MailDraft, MailFolder, MailFolderKind, MailFolderKindResolution,
    MailForwardSourceText, MailForwardSubmission, MailReplyAllDraft, MailReplyDraft,
    MailReplySource, MessageBody, MessageId, ReadState,
};
use einfach_mail_provider_runtime as worker;

use super::{
    MicrosoftGraphProvider, ProviderConfig,
    session::{
        AccessTokenError, ensure_access_token, invalidate_access_token_if_current,
        invalidate_rejected_access_token,
    },
};
use crate::wire::GRAPH_MAIL_ACTIONS;

impl From<AccessTokenError> for MailOperationError {
    fn from(error: AccessTokenError) -> Self {
        match error {
            AccessTokenError::SignInRequired => Self::SignInRequired,
            AccessTokenError::AccountMismatch => Self::AccountMismatch,
            AccessTokenError::AccessDenied => Self::AccessDenied,
            AccessTokenError::CredentialStoreUnavailable => Self::CredentialStoreUnavailable,
            AccessTokenError::ServiceUnavailable => Self::ServiceUnavailable,
        }
    }
}

impl From<AccessTokenError> for MailSendProviderError {
    fn from(error: AccessTokenError) -> Self {
        match error {
            AccessTokenError::SignInRequired => Self::SignInRequired,
            AccessTokenError::AccountMismatch => Self::AccountMismatch,
            AccessTokenError::AccessDenied => Self::PermissionRequired,
            AccessTokenError::CredentialStoreUnavailable | AccessTokenError::ServiceUnavailable => {
                Self::ServiceUnavailable
            }
        }
    }
}

impl MailProvider for MicrosoftGraphProvider {
    fn mail_capabilities(
        &self,
        _account_id: &AccountId,
    ) -> impl Future<Output = Result<MailCapabilities, MailOperationError>> + Send + '_ {
        ready(Ok(MailCapabilities::from_actions(GRAPH_MAIL_ACTIONS)))
    }

    fn list_folders(
        &self,
        account_id: &AccountId,
    ) -> impl Future<Output = Result<Vec<MailFolder>, MailOperationError>> + Send + '_ {
        let config = Arc::clone(&self.config);
        let account_id = account_id.clone();
        worker::run(move |_cancellation: CancellationToken| async move {
            let token = ensure_access_token(&config, &account_id).await?;
            let graph_api = config.graph_api().map_err(map_graph_error)?;
            let folders = graph_api
                .list_folders(&account_id, Arc::clone(&token))
                .await;
            map_mail_result(&config, &account_id, &token, folders).await
        })
    }

    fn fresh_folder_hierarchy(
        &self,
        account_id: &AccountId,
    ) -> impl Future<Output = Result<FolderHierarchySnapshot, MailOperationError>> + Send + '_ {
        let config = Arc::clone(&self.config);
        let account_id = account_id.clone();
        worker::run(move |_cancellation: CancellationToken| async move {
            let token = ensure_access_token(&config, &account_id).await?;
            let graph_api = config.graph_api().map_err(map_graph_error)?;
            let hierarchy = graph_api
                .fresh_folder_hierarchy(&account_id, Arc::clone(&token))
                .await;
            map_mail_result(&config, &account_id, &token, hierarchy).await
        })
    }

    fn create_folder(
        &self,
        account_id: &AccountId,
        request: FolderCreateRequest,
    ) -> impl Future<Output = Result<FolderReference, MailOperationError>> + Send + '_ {
        let config = Arc::clone(&self.config);
        let account_id = account_id.clone();
        worker::run(move |_cancellation: CancellationToken| async move {
            if request
                .parent()
                .is_some_and(|parent| parent.account_id() != &account_id)
            {
                return Err(MailOperationError::AccountMismatch);
            }

            let token = ensure_access_token(&config, &account_id).await?;
            let graph_api = config.graph_api().map_err(map_graph_error)?;
            let folder_create = graph_api
                .create_folder(&account_id, &request, Arc::clone(&token))
                .await
                .map_err(map_graph_error)?;
            if folder_create.invalidate_access_token {
                invalidate_access_token_if_current(&config, &account_id, &token).await;
            }
            map_mail_result(&config, &account_id, &token, folder_create.outcome).await
        })
    }

    fn rename_folder(
        &self,
        account_id: &AccountId,
        request: FolderRenameRequest,
        expected_parent: FolderReference,
    ) -> impl Future<Output = Result<FolderReference, MailOperationError>> + Send + '_ {
        let config = Arc::clone(&self.config);
        let account_id = account_id.clone();
        worker::run(move |_cancellation: CancellationToken| async move {
            ensure_graph_folder_rename_available(&account_id, &request, &expected_parent)?;
            rename_graph_folder(&config, &account_id, &request, &expected_parent).await
        })
    }

    fn move_folder(
        &self,
        account_id: &AccountId,
        request: FolderMoveRequest,
    ) -> impl Future<Output = Result<FolderReference, MailOperationError>> + Send + '_ {
        let config = Arc::clone(&self.config);
        let account_id = account_id.clone();
        worker::run(move |_cancellation: CancellationToken| async move {
            ensure_graph_folder_move_available(&account_id, &request)?;
            move_graph_folder_with_config(&config, &account_id, &request).await
        })
    }

    fn well_known_folder(
        &self,
        account_id: &AccountId,
        folder: MailFolderKind,
    ) -> impl Future<Output = Result<Option<FolderReference>, MailOperationError>> + Send + '_ {
        let config = Arc::clone(&self.config);
        let account_id = account_id.clone();
        worker::run(move |_cancellation: CancellationToken| async move {
            let token = ensure_access_token(&config, &account_id).await?;
            let graph_api = config.graph_api().map_err(map_graph_error)?;
            let folder_result = graph_api
                .well_known_folder(&account_id, folder, Arc::clone(&token))
                .await;
            map_mail_result(&config, &account_id, &token, folder_result).await
        })
    }

    fn folder_kinds(
        &self,
        account_id: &AccountId,
    ) -> impl Future<Output = Result<MailFolderKindResolution, MailOperationError>> + Send + '_
    {
        let config = Arc::clone(&self.config);
        let account_id = account_id.clone();
        worker::run(move |_cancellation: CancellationToken| async move {
            let token = ensure_access_token(&config, &account_id).await?;
            let graph_api = config.graph_api().map_err(map_graph_error)?;
            let kinds = graph_api.folder_kinds(Arc::clone(&token)).await;
            map_mail_result(&config, &account_id, &token, kinds).await
        })
    }

    fn message_delta_page(
        &self,
        folder: &FolderReference,
        request: MessageDeltaRequest,
    ) -> impl Future<Output = Result<MessageDeltaResponse, MailOperationError>> + Send + '_ {
        let config = Arc::clone(&self.config);
        let folder = folder.clone();
        worker::run(move |_cancellation: CancellationToken| async move {
            let account_id = folder.account_id();
            let token = ensure_access_token(&config, account_id).await?;
            let graph_api = config.graph_api().map_err(map_graph_error)?;
            let page = graph_api
                .message_delta_page(&folder, request, Arc::clone(&token))
                .await;
            map_mail_result(&config, account_id, &token, page).await
        })
    }

    fn fetch_message_body<'a>(
        &'a self,
        folder: &'a FolderReference,
        message_id: &'a MessageId,
    ) -> impl Future<Output = Result<MessageBody, MailOperationError>> + Send + 'a {
        let config = Arc::clone(&self.config);
        let account_id = folder.account_id().clone();
        let message_id = message_id.clone();
        worker::run(move |_cancellation: CancellationToken| async move {
            let token = ensure_access_token(&config, &account_id).await?;
            let graph_api = config.graph_api().map_err(map_graph_error)?;
            let body = graph_api
                .fetch_message_body(&message_id, Arc::clone(&token))
                .await;
            map_mail_result(&config, &account_id, &token, body).await
        })
    }

    fn set_message_read_state(
        &self,
        folder: &FolderReference,
        message_id: &MessageId,
        requested: ReadState,
    ) -> impl Future<Output = Result<ReadState, MailOperationError>> + Send + '_ {
        let config = Arc::clone(&self.config);
        let folder = folder.clone();
        let message_id = message_id.clone();
        worker::run(move |_cancellation: CancellationToken| async move {
            let account_id = folder.account_id();
            let token = ensure_access_token(&config, account_id).await?;
            let graph_api = config.graph_api().map_err(map_graph_error)?;
            let result = graph_api
                .set_message_read_state(&message_id, requested, Arc::clone(&token))
                .await;
            map_mail_result(&config, account_id, &token, result).await
        })
    }

    fn mark_folder_read(
        &self,
        folder: &FolderReference,
    ) -> impl Future<Output = Result<MarkFolderReadReport, MailOperationError>> + Send + '_ {
        let config = Arc::clone(&self.config);
        let folder = folder.clone();
        worker::run(move |_cancellation: CancellationToken| async move {
            let account_id = folder.account_id();
            let token = ensure_access_token(&config, account_id).await?;
            let graph_api = config.graph_api().map_err(map_graph_error)?;
            let result = graph_api
                .mark_folder_read(&folder, Arc::clone(&token))
                .await;
            match result {
                Ok(folder_read) => {
                    if folder_read.invalidate_access_token {
                        invalidate_access_token_if_current(&config, account_id, &token).await;
                    }
                    Ok(folder_read.report)
                }
                Err(error) => map_mail_result(&config, account_id, &token, Err(error)).await,
            }
        })
    }

    fn set_message_follow_up_flag_status(
        &self,
        folder: &FolderReference,
        message_id: &MessageId,
        status: FollowUpFlagStatus,
    ) -> impl Future<Output = Result<FollowUpFlagStatus, MailOperationError>> + Send + '_ {
        let config = Arc::clone(&self.config);
        let folder = folder.clone();
        let message_id = message_id.clone();
        worker::run(move |_cancellation: CancellationToken| async move {
            let account_id = folder.account_id();
            let token = ensure_access_token(&config, account_id).await?;
            let graph_api = config.graph_api().map_err(map_graph_error)?;
            let result = graph_api
                .set_message_follow_up_flag_status(&message_id, status, Arc::clone(&token))
                .await;
            map_mail_result(&config, account_id, &token, result).await
        })
    }

    fn move_message(
        &self,
        source_folder: &FolderReference,
        message_id: &MessageId,
        destination_folder: &FolderReference,
    ) -> impl Future<Output = Result<MessageId, MailOperationError>> + Send + '_ {
        move_message_with_config(
            Arc::clone(&self.config),
            source_folder.clone(),
            message_id.clone(),
            destination_folder.clone(),
        )
    }

    fn copy_message(
        &self,
        source_folder: &FolderReference,
        message_id: &MessageId,
        destination_folder: &FolderReference,
    ) -> impl Future<Output = Result<MessageId, MailOperationError>> + Send + '_ {
        copy_message_with_config(
            Arc::clone(&self.config),
            source_folder.clone(),
            message_id.clone(),
            destination_folder.clone(),
        )
    }

    fn set_junk_status(
        &self,
        source_folder: &FolderReference,
        message_id: &MessageId,
        _status: JunkStatus,
        destination_folder_id: &FolderId,
    ) -> impl Future<Output = Result<MessageId, MailOperationError>> + Send + '_ {
        let destination_folder = FolderReference::new(
            source_folder.account_id().clone(),
            destination_folder_id.clone(),
        );
        move_message_with_config(
            Arc::clone(&self.config),
            source_folder.clone(),
            message_id.clone(),
            destination_folder,
        )
    }

    fn send_mail(
        &self,
        account_id: &AccountId,
        draft: MailDraft,
    ) -> impl Future<Output = Result<(), MailSendProviderError>> + Send + '_ {
        let config = Arc::clone(&self.config);
        let account_id = account_id.clone();
        worker::run(move |_cancellation: CancellationToken| async move {
            let token = ensure_access_token(&config, &account_id).await?;
            let graph_api = config.graph_api().map_err(map_send_graph_error)?;
            let result = graph_api.send_mail(&draft, Arc::clone(&token)).await;
            map_send_provider_result(&config, &account_id, &token, result).await
        })
    }

    fn reply_to_message(
        &self,
        account_id: &AccountId,
        draft: MailReplyDraft,
    ) -> impl Future<Output = Result<(), MailSendProviderError>> + Send + '_ {
        let config = Arc::clone(&self.config);
        let account_id = account_id.clone();
        worker::run(move |_cancellation: CancellationToken| async move {
            if draft.source().account_id() != &account_id {
                return Err(MailSendProviderError::AccountMismatch);
            }
            let token = ensure_access_token(&config, &account_id).await?;
            let graph_api = config.graph_api().map_err(map_send_graph_error)?;
            let result = graph_api.reply_to_message(&draft, Arc::clone(&token)).await;
            map_send_provider_result(&config, &account_id, &token, result).await
        })
    }

    fn read_forward_source_text(
        &self,
        account_id: &AccountId,
        source: &MailReplySource,
    ) -> impl Future<Output = Result<MailForwardSourceText, MailOperationError>> + Send + '_ {
        let config = Arc::clone(&self.config);
        let account_id = account_id.clone();
        let source = source.clone();
        worker::run(move |_cancellation: CancellationToken| async move {
            if source.account_id() != &account_id {
                return Err(MailOperationError::AccountMismatch);
            }
            let token = ensure_access_token(&config, &account_id).await?;
            let graph_api = config.graph_api().map_err(map_graph_error)?;
            let source_read = graph_api
                .read_forward_source_text(&source, Arc::clone(&token))
                .await;
            map_mail_result(&config, &account_id, &token, source_read).await
        })
    }

    fn create_reply_all_draft(
        &self,
        account_id: &AccountId,
        draft: MailReplyAllDraft,
    ) -> impl Future<Output = Result<MessageId, MailSendProviderError>> + Send + '_ {
        let config = Arc::clone(&self.config);
        let account_id = account_id.clone();
        worker::run(move |_cancellation: CancellationToken| async move {
            if draft.source().account_id() != &account_id {
                return Err(MailSendProviderError::AccountMismatch);
            }
            let token = ensure_access_token(&config, &account_id).await?;
            let graph_api = config.graph_api().map_err(map_send_graph_error)?;
            let draft_create = graph_api
                .create_reply_all_draft(&draft, Arc::clone(&token))
                .await;
            map_send_provider_result(&config, &account_id, &token, draft_create).await
        })
    }

    fn create_forward_draft(
        &self,
        account_id: &AccountId,
        submission: MailForwardSubmission,
    ) -> impl Future<Output = Result<MessageId, MailSendProviderError>> + Send + '_ {
        let config = Arc::clone(&self.config);
        let account_id = account_id.clone();
        worker::run(move |_cancellation: CancellationToken| async move {
            if submission.source().account_id() != &account_id {
                return Err(MailSendProviderError::AccountMismatch);
            }
            let token = ensure_access_token(&config, &account_id).await?;
            let graph_api = config.graph_api().map_err(map_send_graph_error)?;
            let draft_create = graph_api
                .create_forward_draft(&submission, Arc::clone(&token))
                .await;
            map_send_provider_result(&config, &account_id, &token, draft_create).await
        })
    }

    fn send_draft(
        &self,
        account_id: &AccountId,
        draft_id: &MessageId,
    ) -> impl Future<Output = Result<(), MailSendProviderError>> + Send + '_ {
        let config = Arc::clone(&self.config);
        let account_id = account_id.clone();
        let draft_id = draft_id.clone();
        worker::run(move |_cancellation: CancellationToken| async move {
            let token = ensure_access_token(&config, &account_id).await?;
            let graph_api = config.graph_api().map_err(map_send_graph_error)?;
            let send_outcome = graph_api.send_draft(&draft_id, Arc::clone(&token)).await;
            map_send_provider_result(&config, &account_id, &token, send_outcome).await
        })
    }
}

fn ensure_graph_folder_rename_available(
    account_id: &AccountId,
    request: &FolderRenameRequest,
    expected_parent: &FolderReference,
) -> Result<(), MailOperationError> {
    if request.folder().account_id() != account_id || expected_parent.account_id() != account_id {
        return Err(MailOperationError::AccountMismatch);
    }
    if !GRAPH_MAIL_ACTIONS.contains(&MailAction::RenameFolder) {
        return Err(MailOperationError::UnsupportedOperation);
    }
    Ok(())
}

async fn rename_graph_folder(
    config: &ProviderConfig,
    account_id: &AccountId,
    request: &FolderRenameRequest,
    expected_parent: &FolderReference,
) -> Result<FolderReference, MailOperationError> {
    let token = ensure_access_token(config, account_id).await?;
    let graph_api = config.graph_api().map_err(map_graph_error)?;
    let folder_rename = graph_api
        .rename_folder(account_id, request, expected_parent, Arc::clone(&token))
        .await
        .map_err(map_graph_error)?;
    if folder_rename.invalidate_access_token {
        invalidate_access_token_if_current(config, account_id, &token).await;
    }
    map_mail_result(config, account_id, &token, folder_rename.outcome).await
}

fn ensure_graph_folder_move_available(
    account_id: &AccountId,
    request: &FolderMoveRequest,
) -> Result<(), MailOperationError> {
    if request.folder().account_id() != account_id
        || request.destination().account_id() != account_id
    {
        return Err(MailOperationError::AccountMismatch);
    }
    if !GRAPH_MAIL_ACTIONS.contains(&MailAction::MoveFolder) {
        return Err(MailOperationError::UnsupportedOperation);
    }
    Ok(())
}

pub(super) async fn move_graph_folder_with_config(
    config: &ProviderConfig,
    account_id: &AccountId,
    request: &FolderMoveRequest,
) -> Result<FolderReference, MailOperationError> {
    let token = ensure_access_token(config, account_id).await?;
    let graph_api = config.graph_api().map_err(map_graph_error)?;
    let folder_move = graph_api
        .move_folder(account_id, request, Arc::clone(&token))
        .await
        .map_err(map_graph_error)?;
    if folder_move.invalidate_access_token {
        invalidate_access_token_if_current(config, account_id, &token).await;
    }
    map_mail_result(config, account_id, &token, folder_move.outcome).await
}

fn move_message_with_config(
    config: Arc<ProviderConfig>,
    source_folder: FolderReference,
    message_id: MessageId,
    destination_folder: FolderReference,
) -> impl Future<Output = Result<MessageId, MailOperationError>> + Send {
    worker::run(move |_cancellation: CancellationToken| async move {
        if source_folder.account_id() != destination_folder.account_id() {
            return Err(MailOperationError::AccountMismatch);
        }
        let account_id = source_folder.account_id();
        let token = ensure_access_token(&config, account_id).await?;
        let graph_api = config.graph_api().map_err(map_graph_error)?;
        let result = graph_api
            .move_message(&message_id, &destination_folder, Arc::clone(&token))
            .await;
        map_mail_result(&config, account_id, &token, result).await
    })
}

fn copy_message_with_config(
    config: Arc<ProviderConfig>,
    source_folder: FolderReference,
    message_id: MessageId,
    destination_folder: FolderReference,
) -> impl Future<Output = Result<MessageId, MailOperationError>> + Send {
    worker::run(move |_cancellation: CancellationToken| async move {
        if source_folder.account_id() != destination_folder.account_id() {
            return Err(MailOperationError::AccountMismatch);
        }
        let account_id = source_folder.account_id();
        let token = ensure_access_token(&config, account_id).await?;
        let graph_api = config.graph_api().map_err(map_graph_error)?;
        let copy_result = graph_api
            .copy_message(&message_id, &destination_folder, Arc::clone(&token))
            .await;
        map_mail_result(&config, account_id, &token, copy_result).await
    })
}

async fn map_mail_result<T>(
    config: &ProviderConfig,
    account_id: &AccountId,
    access_token: &Arc<AccessToken>,
    mail_result: Result<T, GraphError>,
) -> Result<T, MailOperationError> {
    let mail_result =
        invalidate_rejected_access_token(config, account_id, access_token, mail_result).await;
    mail_result.map_err(map_graph_error)
}

async fn map_send_provider_result<T>(
    config: &ProviderConfig,
    account_id: &AccountId,
    access_token: &Arc<AccessToken>,
    provider_outcome: Result<T, GraphError>,
) -> Result<T, MailSendProviderError> {
    let validated_outcome =
        invalidate_rejected_access_token(config, account_id, access_token, provider_outcome).await;
    validated_outcome.map_err(map_send_graph_error)
}

fn map_graph_error(error: GraphError) -> MailOperationError {
    match error {
        GraphError::AccessTokenRejected => MailOperationError::SignInRequired,
        GraphError::AccessDenied => MailOperationError::AccessDenied,
        GraphError::RateLimited { retry_after } => MailOperationError::RateLimited { retry_after },
        GraphError::MessageUpdateOutcomeUnknown => MailOperationError::MessageUpdateOutcomeUnknown,
        GraphError::FolderWriteOutcomeUnknown
        | GraphError::FolderCreateOutcomeUnknownInvalidateAccessToken => {
            MailOperationError::FolderWriteOutcomeUnknown
        }
        GraphError::ReadReceiptRisk => MailOperationError::ReadReceiptRisk,
        GraphError::ResponseTooLarge | GraphError::PaginationLimitExceeded => {
            MailOperationError::ResourceLimitExceeded
        }
        GraphError::InvalidResponse | GraphError::UnsafeLink | GraphError::InvalidRecord => {
            MailOperationError::InvalidResponse
        }
        GraphError::MessageMoveOutcomeUnknown => MailOperationError::MoveOutcomeUnknown,
        GraphError::MessageCopyOutcomeUnknown => MailOperationError::CopyOutcomeUnknown,
        GraphError::WorkerStart
        | GraphError::WorkerClosed
        | GraphError::Transport
        | GraphError::FolderReadBatchOutcomeUnknown
        | GraphError::FolderReadBatchOutcomeUnknownInvalidateAccessToken
        | GraphError::SendRejected
        | GraphError::SendOutcomeUnknown
        | GraphError::CalendarEventCreationRejected
        | GraphError::CalendarEventCreationOutcomeUnknown
        | GraphError::CalendarEventUpdateOutcomeUnknown
        | GraphError::CalendarEventDeletionRejected
        | GraphError::CalendarEventDeletionOutcomeUnknown
        | GraphError::CalendarEventNotEditable
        | GraphError::CalendarEventChanged
        | GraphError::InvalidToken => MailOperationError::ServiceUnavailable,
    }
}

fn map_send_graph_error(error: GraphError) -> MailSendProviderError {
    match error {
        GraphError::AccessTokenRejected => MailSendProviderError::SignInRequired,
        GraphError::AccessDenied => MailSendProviderError::PermissionRequired,
        GraphError::RateLimited { retry_after } => {
            MailSendProviderError::RateLimited { retry_after }
        }
        GraphError::SendRejected => MailSendProviderError::Rejected,
        GraphError::SendOutcomeUnknown => MailSendProviderError::OutcomeUnknown,
        GraphError::WorkerStart
        | GraphError::WorkerClosed
        | GraphError::Transport
        | GraphError::InvalidToken
        | GraphError::InvalidResponse
        | GraphError::UnsafeLink
        | GraphError::InvalidRecord
        | GraphError::ResponseTooLarge
        | GraphError::PaginationLimitExceeded
        | GraphError::FolderReadBatchOutcomeUnknown
        | GraphError::FolderReadBatchOutcomeUnknownInvalidateAccessToken
        | GraphError::FolderWriteOutcomeUnknown
        | GraphError::FolderCreateOutcomeUnknownInvalidateAccessToken
        | GraphError::ReadReceiptRisk
        | GraphError::MessageUpdateOutcomeUnknown
        | GraphError::MessageMoveOutcomeUnknown
        | GraphError::MessageCopyOutcomeUnknown
        | GraphError::CalendarEventCreationRejected
        | GraphError::CalendarEventCreationOutcomeUnknown
        | GraphError::CalendarEventUpdateOutcomeUnknown
        | GraphError::CalendarEventDeletionRejected
        | GraphError::CalendarEventDeletionOutcomeUnknown
        | GraphError::CalendarEventNotEditable
        | GraphError::CalendarEventChanged => MailSendProviderError::ServiceUnavailable,
    }
}
