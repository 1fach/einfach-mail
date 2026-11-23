use std::{collections::HashSet, future::Future, sync::Arc, time::SystemTime};

use einfach_mail_application::{
    ExchangeEwsAccountSettingsStore, FolderCreateRequest, FolderHierarchySnapshot,
    FolderMoveRequest, FolderRenameRequest, MailOperationError, MailProvider,
    MailSendProviderError, MarkFolderReadReport, MessageDeltaPageResponse, MessageDeltaRequest,
    MessageDeltaResponse,
};
use einfach_mail_domain::{
    AccountId, FolderId, FolderReference, FollowUpFlagStatus, JunkStatus, MailAction,
    MailCapabilities, MailFolder, MailFolderKind, MailFolderKindResolution, Mailbox, MessageBody,
    MessageBodyType, MessageDeltaChange, MessageDeltaLink, MessageDeltaPage, MessageDeltaProgress,
    MessageId, MessageMetadataPatch, MessagePreview, ReadState, UnreadCount,
};
use einfach_mail_provider_runtime as worker;
use ews::{
    BaseFolderId, BaseItemId, BaseShape, Folder, FolderShape, ItemShape, Message, PathToElement,
    ResponseClass,
    get_item::GetItem,
    response::ResponseCode,
    server_version::ServerVersionInfo,
    sync_folder_hierarchy::{Change as FolderChange, SyncFolderHierarchy},
    sync_folder_items::{Change as ItemChange, SyncFolderItems, SyncScope},
};
use serde::{Deserialize, Serialize};
use tokio_util::sync::CancellationToken;

use self::{
    copy_item::copy_message_in_session,
    create_folder::create_folder_in_session,
    flag::{FlagWrite, follow_up_flag_status, update_message_follow_up_flag},
    folder_kinds::{folder_kinds_request, map_folder_kinds, map_well_known_folder},
    junk_status::set_junk_status_in_session,
    mark_folder_read::mark_folder_read_in_session,
    move_folder::move_folder_in_session,
    move_item::move_message_in_session,
    rename_folder::rename_folder_in_session,
};
use super::{
    ExchangeEwsProvider, map_access_denied_response_code,
    session::{EwsSession, session_for_mail},
};
use crate::{
    error::EwsError,
    provider::read_state::{
        CurrentEwsItemVersion, GetItemError, UpdateConfirmationError, confirm_update,
        fresh_message, get_item_request, parse_get_item_response, parse_update_item_response,
        serialize_update_item_request,
    },
    transport::{EwsRequestSequence, EwsStateWriteError},
    wire::ExchangeProductVersion,
};

const MAX_SYNC_STATE_BYTES: usize = 128 * 1024;
const MAX_CURSOR_BYTES: usize = 256 * 1024;
const MAX_HIERARCHY_PAGES: usize = 100;
const MAX_FOLDERS: usize = 10_000;
const MAX_HIERARCHY_RESPONSE_BYTES: usize = 32 * 1024 * 1024;
const MAX_MESSAGE_BODY_BYTES: usize = 2 * 1024 * 1024;
const EWS_PAGE_SIZE: u16 = 512;

mod copy_item;
mod create_folder;
mod flag;
mod folder_hierarchy;
mod folder_kinds;
mod junk_status;
mod mark_folder_read;
mod move_folder;
mod move_item;
pub(crate) mod read_state;
mod rename_folder;
#[cfg(test)]
mod write_rig;

impl<S> MailProvider for ExchangeEwsProvider<S>
where
    S: ExchangeEwsAccountSettingsStore + 'static,
{
    fn mail_capabilities(
        &self,
        account_id: &AccountId,
    ) -> impl Future<Output = Result<MailCapabilities, MailOperationError>> + Send + '_ {
        let account_id = account_id.clone();
        let session_store = Arc::clone(&self.session);
        async move {
            let session = session_for_mail(&session_store, &account_id).await?;
            Ok(session.profile.capabilities().mail())
        }
    }

    fn list_folders(
        &self,
        account_id: &AccountId,
    ) -> impl Future<Output = Result<Vec<MailFolder>, MailOperationError>> + Send + '_ {
        let account_id = account_id.clone();
        let session_store = Arc::clone(&self.session);
        async move {
            let session = session_for_mail(&session_store, &account_id).await?;
            worker::run(move |_cancellation: CancellationToken| async move {
                collect_folders(&session)
                    .await
                    .map(|collection| collection.folders)
                    .map_err(MailOperationError::from)
            })
            .await
        }
    }

    fn fresh_folder_hierarchy(
        &self,
        account_id: &AccountId,
    ) -> impl Future<Output = Result<FolderHierarchySnapshot, MailOperationError>> + Send + '_ {
        let account_id = account_id.clone();
        let session_store = Arc::clone(&self.session);
        async move {
            let session = session_for_mail(&session_store, &account_id).await?;
            worker::run(move |_cancellation: CancellationToken| async move {
                folder_hierarchy::read(&session)
                    .await
                    .map_err(MailOperationError::from)
            })
            .await
        }
    }

    fn create_folder(
        &self,
        account_id: &AccountId,
        request: FolderCreateRequest,
    ) -> impl Future<Output = Result<FolderReference, MailOperationError>> + Send + '_ {
        let account_id = account_id.clone();
        let session_store = Arc::clone(&self.session);
        async move {
            let session = session_for_mail(&session_store, &account_id).await?;
            if request
                .parent()
                .is_some_and(|parent| parent.account_id() != &account_id)
            {
                return Err(MailOperationError::AccountMismatch);
            }
            session.require_mail_action(MailAction::CreateFolder)?;

            worker::run(move |_cancellation: CancellationToken| async move {
                create_folder_in_session(&session, request).await
            })
            .await
        }
    }

    fn rename_folder(
        &self,
        account_id: &AccountId,
        request: FolderRenameRequest,
        expected_parent: FolderReference,
    ) -> impl Future<Output = Result<FolderReference, MailOperationError>> + Send + '_ {
        let account_id = account_id.clone();
        let session_store = Arc::clone(&self.session);
        async move {
            let session = session_for_mail(&session_store, &account_id).await?;
            if request.folder().account_id() != &account_id
                || expected_parent.account_id() != &account_id
            {
                return Err(MailOperationError::AccountMismatch);
            }
            session.require_mail_action(MailAction::RenameFolder)?;

            worker::run(move |_cancellation: CancellationToken| async move {
                rename_folder_in_session(&session, request).await
            })
            .await
        }
    }

    fn move_folder(
        &self,
        account_id: &AccountId,
        request: FolderMoveRequest,
    ) -> impl Future<Output = Result<FolderReference, MailOperationError>> + Send + '_ {
        let account_id = account_id.clone();
        let session_store = Arc::clone(&self.session);
        async move {
            let session = session_for_mail(&session_store, &account_id).await?;
            if request.folder().account_id() != &account_id
                || request.destination().account_id() != &account_id
            {
                return Err(MailOperationError::AccountMismatch);
            }
            session.require_mail_action(MailAction::MoveFolder)?;

            worker::run(move |_cancellation: CancellationToken| async move {
                move_folder_in_session(&session, request).await
            })
            .await
        }
    }

    fn message_delta_page(
        &self,
        folder: &FolderReference,
        request: MessageDeltaRequest,
    ) -> impl Future<Output = Result<MessageDeltaResponse, MailOperationError>> + Send + '_ {
        let folder = folder.clone();
        let session_store = Arc::clone(&self.session);
        async move {
            let session = session_for_mail(&session_store, folder.account_id()).await?;
            worker::run(move |_cancellation: CancellationToken| async move {
                let request_state = match request_sync_state(folder.folder_id(), request)? {
                    SyncRequestState::Send(state) => state,
                    SyncRequestState::Reset => {
                        let link = encode_cursor(folder.folder_id().as_str(), None)?;
                        return Ok(MessageDeltaResponse::Reset(link));
                    }
                };
                let (response, response_bytes) = session
                    .transport
                    .execute_with_size(message_sync_request(folder.folder_id(), request_state))
                    .await
                    .map_err(MailOperationError::from)?;
                map_sync_responses(
                    response.messages,
                    folder.folder_id().as_str(),
                    response_bytes,
                )
            })
            .await
        }
    }

    async fn fetch_message_body<'a>(
        &'a self,
        folder: &'a FolderReference,
        message_id: &'a MessageId,
    ) -> Result<MessageBody, MailOperationError> {
        let session = session_for_mail(&self.session, folder.account_id()).await?;
        let message_id = message_id.clone();
        worker::run(move |_cancellation: CancellationToken| async move {
            let request = GetItem {
                item_shape: ItemShape {
                    base_shape: BaseShape::Default,
                    include_mime_content: Some(false),
                    additional_properties: None,
                },
                item_ids: vec![BaseItemId::ItemId {
                    id: message_id.as_str().to_owned(),
                    change_key: None,
                }],
            };
            let response = session
                .transport
                .execute(request)
                .await
                .map_err(MailOperationError::from)?;
            let mut responses = response.messages;
            if responses.len() != 1 {
                return Err(MailOperationError::InvalidResponse);
            }
            let response = match responses.pop().ok_or(MailOperationError::InvalidResponse)? {
                ResponseClass::Success(response) | ResponseClass::Warning(response) => response,
                ResponseClass::Error(error) => {
                    return Err(map_response_code(error.response_code).into());
                }
            };
            let item = response
                .items
                .inner
                .into_iter()
                .next()
                .ok_or(MailOperationError::InvalidResponse)?
                .into_inner_message();
            let body = item.body.ok_or(MailOperationError::InvalidResponse)?;
            let content = body.content.ok_or(MailOperationError::InvalidResponse)?;
            if content.len() > MAX_MESSAGE_BODY_BYTES {
                return Err(MailOperationError::ResourceLimitExceeded);
            }
            let body_type = match body.body_type {
                ews::BodyType::HTML => MessageBodyType::Html,
                ews::BodyType::Text => MessageBodyType::Text,
            };
            Ok(MessageBody::new(body_type, content))
        })
        .await
    }

    fn set_message_read_state(
        &self,
        folder: &FolderReference,
        message_id: &MessageId,
        requested: ReadState,
    ) -> impl Future<Output = Result<ReadState, MailOperationError>> + Send + '_ {
        let folder = folder.clone();
        let message_id = message_id.clone();
        let session_store = Arc::clone(&self.session);
        async move {
            let session = session_for_mail(&session_store, folder.account_id()).await?;
            session.require_mail_action(MailAction::SetReadState)?;

            worker::run(move |_cancellation: CancellationToken| async move {
                update_message_read_state(&session, &message_id, requested).await
            })
            .await
        }
    }

    fn mark_folder_read(
        &self,
        folder: &FolderReference,
    ) -> impl Future<Output = Result<MarkFolderReadReport, MailOperationError>> + Send + '_ {
        let folder = folder.clone();
        let session_store = Arc::clone(&self.session);
        async move {
            let session = session_for_mail(&session_store, folder.account_id()).await?;
            session.require_mail_action(MailAction::MarkFolderRead)?;
            let folder_id = folder.folder_id().clone();

            worker::run(move |_cancellation: CancellationToken| async move {
                mark_folder_read_in_session(&session, &folder_id).await
            })
            .await
        }
    }

    fn set_message_follow_up_flag_status(
        &self,
        folder: &FolderReference,
        message_id: &MessageId,
        status: FollowUpFlagStatus,
    ) -> impl Future<Output = Result<FollowUpFlagStatus, MailOperationError>> + Send + '_ {
        let folder = folder.clone();
        let message_id = message_id.clone();
        let session_store = Arc::clone(&self.session);
        async move {
            let session = session_for_mail(&session_store, folder.account_id()).await?;
            session.require_mail_action(MailAction::SetFollowUpFlagStatus)?;
            let requested = FlagWrite::from_status(status)?;

            worker::run(move |_cancellation: CancellationToken| async move {
                update_message_follow_up_flag(&session, &message_id, requested).await
            })
            .await
        }
    }

    fn move_message(
        &self,
        source_folder: &FolderReference,
        message_id: &MessageId,
        destination_folder: &FolderReference,
    ) -> impl Future<Output = Result<MessageId, MailOperationError>> + Send + '_ {
        let source_folder = source_folder.clone();
        let message_id = message_id.clone();
        let destination_folder = destination_folder.clone();
        let session_store = Arc::clone(&self.session);
        async move {
            let session = session_for_mail(&session_store, source_folder.account_id()).await?;
            if destination_folder.account_id() != source_folder.account_id() {
                return Err(MailOperationError::AccountMismatch);
            }
            // The provider does not know whether the destination is Deleted Items, so either
            // action admits the move. The workflow checks the action of the destination.
            let capabilities = session.profile.capabilities().mail();
            if !(capabilities.supports(MailAction::Move)
                || capabilities.supports(MailAction::Delete))
            {
                return Err(MailOperationError::UnsupportedOperation);
            }

            worker::run(move |_cancellation: CancellationToken| async move {
                move_message_in_session(&session, &message_id, destination_folder.folder_id()).await
            })
            .await
        }
    }

    fn copy_message(
        &self,
        source_folder: &FolderReference,
        message_id: &MessageId,
        destination_folder: &FolderReference,
    ) -> impl Future<Output = Result<MessageId, MailOperationError>> + Send + '_ {
        let source_folder = source_folder.clone();
        let message_id = message_id.clone();
        let destination_folder = destination_folder.clone();
        let session_store = Arc::clone(&self.session);
        async move {
            let session = session_for_mail(&session_store, source_folder.account_id()).await?;
            if destination_folder.account_id() != source_folder.account_id() {
                return Err(MailOperationError::AccountMismatch);
            }
            session.require_mail_action(MailAction::Copy)?;

            worker::run(move |_cancellation: CancellationToken| async move {
                copy_message_in_session(&session, &message_id, destination_folder.folder_id()).await
            })
            .await
        }
    }

    fn set_junk_status(
        &self,
        source_folder: &FolderReference,
        message_id: &MessageId,
        status: JunkStatus,
        _destination_folder_id: &FolderId,
    ) -> impl Future<Output = Result<MessageId, MailOperationError>> + Send + '_ {
        let account_id = source_folder.account_id().clone();
        let message_id = message_id.clone();
        let session_store = Arc::clone(&self.session);
        async move {
            let session = session_for_mail(&session_store, &account_id).await?;
            session.require_mail_action(MailAction::SetJunkStatus)?;

            worker::run(move |_cancellation: CancellationToken| async move {
                set_junk_status_in_session(&session, &message_id, status).await
            })
            .await
        }
    }

    fn well_known_folder(
        &self,
        account_id: &AccountId,
        folder: MailFolderKind,
    ) -> impl Future<Output = Result<Option<FolderReference>, MailOperationError>> + Send + '_ {
        let account_id = account_id.clone();
        let session_store = Arc::clone(&self.session);
        async move {
            let session = session_for_mail(&session_store, &account_id).await?;
            worker::run(move |_cancellation: CancellationToken| async move {
                let response = session.transport.execute(folder_kinds_request()).await?;
                let folder_id = map_well_known_folder(response.messages, folder)
                    .map_err(MailOperationError::from)?;
                Ok(folder_id.map(|folder_id| FolderReference::new(account_id, folder_id)))
            })
            .await
        }
    }

    fn folder_kinds(
        &self,
        account_id: &AccountId,
    ) -> impl Future<Output = Result<MailFolderKindResolution, MailOperationError>> + Send + '_
    {
        let account_id = account_id.clone();
        let session_store = Arc::clone(&self.session);
        async move {
            let session = session_for_mail(&session_store, &account_id).await?;
            worker::run(move |_cancellation: CancellationToken| async move {
                let response = session.transport.execute(folder_kinds_request()).await?;
                map_folder_kinds(response.messages).map_err(MailOperationError::from)
            })
            .await
        }
    }

    fn send_mail(
        &self,
        _account_id: &AccountId,
        _draft: einfach_mail_domain::MailDraft,
    ) -> impl Future<Output = Result<(), MailSendProviderError>> + Send + '_ {
        std::future::ready(Err(MailSendProviderError::UnsupportedOperation))
    }

    fn reply_to_message(
        &self,
        _account_id: &AccountId,
        _draft: einfach_mail_domain::MailReplyDraft,
    ) -> impl Future<Output = Result<(), MailSendProviderError>> + Send + '_ {
        std::future::ready(Err(MailSendProviderError::UnsupportedOperation))
    }
}

pub(super) async fn update_message_read_state(
    session: &EwsSession,
    message_id: &MessageId,
    requested: ReadState,
) -> Result<ReadState, MailOperationError> {
    let sequence = session.transport.sequence().await;
    let (current, _) = fresh_message_for_write(&sequence, message_id, &[]).await?;
    let request =
        serialize_update_item_request(&current, requested).map_err(MailOperationError::from)?;
    send_state_update(&sequence, &request, message_id).await?;
    Ok(requested)
}

/// Sends one state write and confirms that the server applied it to `message_id`.
///
/// The write is sent once. A response that does not confirm the item is an unknown
/// outcome, and a valid rejection is a known failure.
async fn send_state_update(
    sequence: &EwsRequestSequence<'_>,
    request: &[u8],
    message_id: &MessageId,
) -> Result<(), MailOperationError> {
    let response = sequence
        .execute_xml_state_write(request)
        .await
        .map_err(state_write_failure)?;
    let parsed_response = parse_update_item_response(&response)
        .map_err(|_| MailOperationError::MessageUpdateOutcomeUnknown)?;
    match confirm_update(parsed_response, message_id) {
        Ok(()) => Ok(()),
        Err(UpdateConfirmationError::Rejected(code)) => Err(map_item_response_code(code)),
        Err(UpdateConfirmationError::Unknown) => {
            Err(MailOperationError::MessageUpdateOutcomeUnknown)
        }
    }
}

/// Maps a write that never reached a confirmed result to the workflow's outcome.
///
/// A throttled state write, such as read state or a follow-up flag, is a known failure.
/// Repeating it converges to the same state, so the user may start a new attempt
/// (ADR 0068, point 4).
pub(super) fn state_write_failure(error: EwsStateWriteError) -> MailOperationError {
    match error {
        EwsStateWriteError::NotDispatched(error) => MailOperationError::from(error),
        EwsStateWriteError::Throttled(throttle) => {
            MailOperationError::from(EwsError::Throttled(throttle))
        }
        EwsStateWriteError::OutcomeUnknown => MailOperationError::MessageUpdateOutcomeUnknown,
    }
}

/// Reads one message in `sequence`. `properties` are field URIs to request besides the ID.
async fn read_fresh_message(
    sequence: &EwsRequestSequence<'_>,
    message_id: &MessageId,
    properties: &[&'static str],
) -> Result<(Option<ServerVersionInfo>, CurrentEwsItemVersion, Message), MailOperationError> {
    let (document, _) = sequence
        .execute_xml_with_size(get_item_request(message_id, properties))
        .await
        .map_err(MailOperationError::from)?;
    let parsed_response = parse_get_item_response(&document).map_err(MailOperationError::from)?;
    match fresh_message(parsed_response, message_id) {
        Ok(fresh) => Ok(fresh),
        Err(GetItemError::Rejected(code)) => Err(map_item_response_code(code)),
        Err(GetItemError::InvalidResponse) => Err(MailOperationError::InvalidResponse),
        Err(GetItemError::UnsupportedItemKind) => Err(MailOperationError::UnsupportedItemKind),
    }
}

/// Reads the message that a write targets and checks the version gate on that read.
///
/// The gate applies to the connection that will carry the write (ADR 0068, point 2).
async fn fresh_message_for_write(
    sequence: &EwsRequestSequence<'_>,
    message_id: &MessageId,
    properties: &[&'static str],
) -> Result<(CurrentEwsItemVersion, Message), MailOperationError> {
    let (server_version_info, current, message) =
        read_fresh_message(sequence, message_id, properties).await?;
    let server_version = server_version_info
        .as_ref()
        .and_then(ExchangeProductVersion::from_server_version_info);
    if !server_version.is_some_and(ExchangeProductVersion::meets_mail_write_minimum) {
        return Err(MailOperationError::UnsupportedOperation);
    }
    Ok((current, message))
}

pub(super) struct EwsFolderCollection {
    pub(super) folders: Vec<MailFolder>,
    pub(super) server_version: Option<ExchangeProductVersion>,
}

pub(super) async fn collect_folders(session: &EwsSession) -> Result<EwsFolderCollection, EwsError> {
    let mut sync_state = None;
    let mut seen_states = HashSet::new();
    let mut folders = Vec::new();
    let mut total_bytes = 0usize;
    let mut server_version = None;
    for _ in 0..MAX_HIERARCHY_PAGES {
        let request = SyncFolderHierarchy {
            folder_shape: FolderShape {
                base_shape: BaseShape::Default,
            },
            sync_folder_id: Some(BaseFolderId::new_distinguished("msgfolderroot")),
            sync_state: sync_state.clone(),
        };
        let (soap_response, response_bytes) = session.transport.execute_with_size(request).await?;
        if sync_state.is_none() {
            server_version = soap_response
                .server_version
                .as_ref()
                .and_then(ExchangeProductVersion::from_server_version_info);
        }
        let mut messages = soap_response.messages;
        total_bytes = total_bytes
            .checked_add(response_bytes)
            .ok_or(EwsError::ResourceLimitExceeded)?;
        if total_bytes > MAX_HIERARCHY_RESPONSE_BYTES || messages.len() != 1 {
            return Err(EwsError::ResourceLimitExceeded);
        }
        let response = match messages.pop().ok_or(EwsError::InvalidResponse)? {
            ResponseClass::Success(response) | ResponseClass::Warning(response) => response,
            ResponseClass::Error(error) => return Err(map_response_code(error.response_code)),
        };
        if response.sync_state.len() > MAX_SYNC_STATE_BYTES
            || !seen_states.insert(response.sync_state.clone())
        {
            return Err(EwsError::InvalidResponse);
        }
        for change in response.changes.inner {
            if let Some(folder) = map_folder_change(session.profile.id(), change)? {
                folders.push(folder);
                if folders.len() > MAX_FOLDERS {
                    return Err(EwsError::ResourceLimitExceeded);
                }
            }
        }
        if response.includes_last_folder_in_range {
            return Ok(EwsFolderCollection {
                folders,
                server_version,
            });
        }
        sync_state = Some(response.sync_state);
    }
    Err(EwsError::ResourceLimitExceeded)
}

pub(super) fn map_folder_change(
    account_id: &AccountId,
    change: FolderChange,
) -> Result<Option<MailFolder>, EwsError> {
    match change {
        FolderChange::Create { folder } | FolderChange::Update { folder } => {
            map_folder(account_id, folder)
        }
        FolderChange::Delete { .. } => Ok(None),
    }
}

fn map_folder(account_id: &AccountId, folder: Folder) -> Result<Option<MailFolder>, EwsError> {
    let (folder_id, parent_id, folder_class, display_name, unread_count) = match folder {
        Folder::Folder {
            folder_id,
            parent_folder_id,
            folder_class,
            display_name,
            unread_count,
            ..
        } => (
            folder_id,
            parent_folder_id,
            folder_class,
            display_name,
            unread_count.map(UnreadCount::new),
        ),
        Folder::CalendarFolder {
            folder_id,
            parent_folder_id,
            folder_class,
            display_name,
            ..
        }
        | Folder::ContactsFolder {
            folder_id,
            parent_folder_id,
            folder_class,
            display_name,
            ..
        }
        | Folder::SearchFolder {
            folder_id,
            parent_folder_id,
            folder_class,
            display_name,
            ..
        }
        | Folder::TasksFolder {
            folder_id,
            parent_folder_id,
            folder_class,
            display_name,
            ..
        } => (
            folder_id,
            parent_folder_id,
            folder_class,
            display_name,
            None,
        ),
    };
    if !folder_class
        .as_deref()
        .is_some_and(|class| class == "IPF.Note" || class.starts_with("IPF.Note."))
    {
        return Ok(None);
    }
    let folder_id = folder_id.ok_or(EwsError::InvalidResponse)?.id;
    let reference = FolderReference::new(
        account_id.clone(),
        FolderId::try_from(folder_id).map_err(|_| EwsError::InvalidResponse)?,
    );
    let parent = parent_id
        .map(|parent| {
            FolderId::try_from(parent.id)
                .map(|parent_id| FolderReference::new(account_id.clone(), parent_id))
                .map_err(|_| EwsError::InvalidResponse)
        })
        .transpose()?;
    let folder = MailFolder::new(reference, parent, display_name.unwrap_or_default())
        .map_err(|_| EwsError::InvalidResponse)?
        .with_unread_count(unread_count);
    Ok(Some(folder))
}

/// What to do with the sync state that a message delta request carries.
#[derive(Debug, Eq, PartialEq)]
pub(super) enum SyncRequestState {
    /// Send this sync state, or none for a full enumeration.
    Send(Option<String>),
    /// Send nothing and report a reset, so the folder is enumerated again.
    Reset,
}

/// Decides how to start the sync request for `request`.
///
/// A cursor that names another folder is rejected, so a state is never sent to a
/// folder that did not issue it. A version 1 cursor holding a sync state was issued
/// before sync requested `item:Flag`, and that state never reports a flag that was set
/// earlier, so it resets the folder.
pub(super) fn request_sync_state(
    folder_id: &FolderId,
    request: MessageDeltaRequest,
) -> Result<SyncRequestState, MailOperationError> {
    match request {
        MessageDeltaRequest::Initial => Ok(SyncRequestState::Send(None)),
        MessageDeltaRequest::Continue(link) => {
            let cursor = decode_cursor(link.as_str())?;
            if cursor.folder_id != folder_id.as_str() {
                return Err(MailOperationError::InvalidResponse);
            }
            if cursor.version == FLAGLESS_CURSOR_VERSION && cursor.sync_state.is_some() {
                return Ok(SyncRequestState::Reset);
            }
            Ok(SyncRequestState::Send(cursor.sync_state))
        }
    }
}

pub(super) fn message_sync_request(
    folder_id: &FolderId,
    sync_state: Option<String>,
) -> SyncFolderItems {
    SyncFolderItems {
        item_shape: message_metadata_shape(),
        sync_folder_id: BaseFolderId::new_folder(folder_id.as_str()),
        sync_state,
        ignore: None,
        max_changes_returned: EWS_PAGE_SIZE,
        sync_scope: Some(SyncScope::NormalItems),
    }
}

fn message_metadata_shape() -> ItemShape {
    ItemShape {
        base_shape: BaseShape::IdOnly,
        include_mime_content: Some(false),
        additional_properties: Some(
            [
                "item:ItemClass",
                "item:Subject",
                "item:DateTimeReceived",
                "item:Preview",
                "message:From",
                "message:Sender",
                "message:IsRead",
                "item:Flag",
            ]
            .into_iter()
            .map(|field_uri| PathToElement::FieldURI {
                field_URI: field_uri.to_owned(),
            })
            .collect(),
        ),
    }
}

pub(super) fn map_item_change(
    change: ItemChange,
) -> Result<Option<MessageDeltaChange>, MailOperationError> {
    match change {
        ItemChange::Delete { item_id } => Ok(Some(MessageDeltaChange::Removed {
            id: MessageId::try_from(item_id.id).map_err(|_| MailOperationError::InvalidResponse)?,
        })),
        ItemChange::ReadFlagChange { item_id, is_read } => {
            let id =
                MessageId::try_from(item_id.id).map_err(|_| MailOperationError::InvalidResponse)?;
            let mut patch = MessageMetadataPatch::new();
            patch.set_read_state(if is_read {
                ReadState::Read
            } else {
                ReadState::Unread
            });
            Ok(Some(MessageDeltaChange::Upsert { id, patch }))
        }
        ItemChange::Create { item } | ItemChange::Update { item } => {
            map_message(item).map_err(MailOperationError::from)
        }
    }
}

pub(super) fn map_sync_responses(
    mut responses: Vec<ews::ResponseClass<ews::sync_folder_items::SyncFolderItemsResponseMessage>>,
    folder_id: &str,
    response_bytes: usize,
) -> Result<MessageDeltaResponse, MailOperationError> {
    if responses.len() != 1 {
        return Err(MailOperationError::InvalidResponse);
    }
    match responses.pop().ok_or(MailOperationError::InvalidResponse)? {
        ResponseClass::Success(response) | ResponseClass::Warning(response) => {
            map_sync_page(response, folder_id, response_bytes)
        }
        ResponseClass::Error(error)
            if error.response_code == ResponseCode::ErrorInvalidSyncStateData =>
        {
            let link = encode_cursor(folder_id, None)?;
            Ok(MessageDeltaResponse::Reset(link))
        }
        ResponseClass::Error(error) => Err(map_response_code(error.response_code).into()),
    }
}

pub(super) fn map_sync_page(
    response: ews::sync_folder_items::SyncFolderItemsResponseMessage,
    folder_id: &str,
    response_bytes: usize,
) -> Result<MessageDeltaResponse, MailOperationError> {
    if response.sync_state.len() > MAX_SYNC_STATE_BYTES {
        return Err(MailOperationError::ResourceLimitExceeded);
    }
    let mut changes = Vec::with_capacity(response.changes.inner.len());
    for change in response.changes.inner {
        if let Some(change) = map_item_change(change)? {
            changes.push(change);
        }
    }
    let link = encode_cursor(folder_id, Some(response.sync_state))?;
    let progress = if response.includes_last_item_in_range {
        MessageDeltaProgress::Complete(link)
    } else {
        MessageDeltaProgress::Next(link)
    };
    let page = MessageDeltaPage::new(changes, progress);
    Ok(MessageDeltaResponse::Page(MessageDeltaPageResponse::new(
        page,
        response_bytes,
    )))
}

fn map_message(item: ews::RealItem) -> Result<Option<MessageDeltaChange>, EwsError> {
    let message = item.into_inner_message();
    if !message.item_class.as_deref().is_some_and(|class| {
        class.starts_with("IPM.Note") || class.starts_with("IPM.Schedule.Meeting")
    }) {
        return Ok(None);
    }
    let flag_status = follow_up_flag_status(&message);
    let item_id = message.item_id.ok_or(EwsError::InvalidResponse)?;
    let received_at = message
        .date_time_received
        .ok_or(EwsError::InvalidResponse)?
        .0;
    let is_read = message.is_read.ok_or(EwsError::InvalidResponse)?;
    let id = MessageId::try_from(item_id.id).map_err(|_| EwsError::InvalidResponse)?;
    let mut patch = MessageMetadataPatch::new();
    patch.set_subject(message.subject);
    patch.set_from(map_recipient(message.from));
    patch.set_sender(map_recipient(message.sender));
    patch.set_received_at(SystemTime::from(received_at));
    patch.set_preview(
        message
            .preview
            .as_deref()
            .and_then(MessagePreview::from_untrusted),
    );
    patch.set_read_state(if is_read {
        ReadState::Read
    } else {
        ReadState::Unread
    });
    patch.set_follow_up_flag_status(Some(flag_status));
    Ok(Some(MessageDeltaChange::Upsert { id, patch }))
}

fn map_recipient(recipient: Option<ews::Recipient>) -> Option<Mailbox> {
    recipient.and_then(|recipient| {
        let address = recipient.mailbox.email_address?;
        Mailbox::try_new(address, recipient.mailbox.name).ok()
    })
}

pub(super) fn encode_cursor(
    folder_id: &str,
    sync_state: Option<String>,
) -> Result<MessageDeltaLink, MailOperationError> {
    if sync_state
        .as_ref()
        .is_some_and(|state| state.len() > MAX_SYNC_STATE_BYTES)
    {
        return Err(MailOperationError::ResourceLimitExceeded);
    }
    let encoded = serde_json::to_string(&EwsSyncCursor {
        version: CURSOR_VERSION,
        folder_id: folder_id.to_owned(),
        sync_state,
    })
    .map_err(|_| MailOperationError::InvalidResponse)?;
    if encoded.len() > MAX_CURSOR_BYTES {
        return Err(MailOperationError::ResourceLimitExceeded);
    }
    Ok(MessageDeltaLink::from_opaque(encoded))
}

pub(super) fn decode_cursor(link: &str) -> Result<EwsSyncCursor, MailOperationError> {
    if link.len() > MAX_CURSOR_BYTES {
        return Err(MailOperationError::ResourceLimitExceeded);
    }
    let cursor: EwsSyncCursor =
        serde_json::from_str(link).map_err(|_| MailOperationError::InvalidResponse)?;
    if !(FLAGLESS_CURSOR_VERSION..=CURSOR_VERSION).contains(&cursor.version)
        || cursor.folder_id.is_empty()
        || cursor.folder_id.len() > 1024
        || cursor
            .sync_state
            .as_ref()
            .is_some_and(|state| state.len() > MAX_SYNC_STATE_BYTES)
    {
        return Err(MailOperationError::InvalidResponse);
    }
    Ok(cursor)
}

/// The cursor version that sync requests with `item:Flag` issue.
const CURSOR_VERSION: u8 = 2;

/// The cursor version that sync issued before it requested `item:Flag`.
const FLAGLESS_CURSOR_VERSION: u8 = 1;

#[derive(Debug, Deserialize, Eq, PartialEq, Serialize)]
#[serde(deny_unknown_fields)]
pub(super) struct EwsSyncCursor {
    pub(super) version: u8,
    pub(super) folder_id: String,
    pub(super) sync_state: Option<String>,
}

/// Maps the rejection code of a read or write that names one item.
///
/// An item that is gone, or that changed since the fresh read, is
/// [`MailOperationError::MessageChanged`].
fn map_item_response_code(code: ResponseCode) -> MailOperationError {
    match code {
        ResponseCode::ErrorItemNotFound
        | ResponseCode::ErrorStaleObject
        | ResponseCode::ErrorInvalidChangeKey
        | ResponseCode::ErrorIrresolvableConflict => MailOperationError::MessageChanged,
        _ => map_response_code(code).into(),
    }
}

fn map_response_code(code: ResponseCode) -> EwsError {
    if let Some(error) = map_access_denied_response_code(code) {
        return error;
    }

    match code {
        ResponseCode::ErrorInvalidSyncStateData => EwsError::SyncStateExpired,
        _ => EwsError::InvalidResponse,
    }
}
