use std::future::ready;

use einfach_mail_domain::{
    AccountId, FolderReference, FollowUpFlagStatus, MailCapabilities, MailDraft, MailFolder,
    MailFolderKind, MailReplyDraft, MessageBody, MessageId, ReadState,
};

use super::{
    MailOperationError, MailProvider, MailSendProviderError, MessageDeltaRequest,
    MessageDeltaResponse,
};

struct ProviderWithoutHierarchy;

impl MailProvider for ProviderWithoutHierarchy {
    fn mail_capabilities(
        &self,
        _account_id: &AccountId,
    ) -> impl std::future::Future<Output = Result<MailCapabilities, MailOperationError>> + Send + '_
    {
        ready(Err(MailOperationError::UnsupportedOperation))
    }

    fn list_folders(
        &self,
        _account_id: &AccountId,
    ) -> impl std::future::Future<Output = Result<Vec<MailFolder>, MailOperationError>> + Send + '_
    {
        ready(Err(MailOperationError::UnsupportedOperation))
    }

    fn message_delta_page(
        &self,
        _folder: &FolderReference,
        _request: MessageDeltaRequest,
    ) -> impl std::future::Future<Output = Result<MessageDeltaResponse, MailOperationError>> + Send + '_
    {
        ready(Err(MailOperationError::UnsupportedOperation))
    }

    fn fetch_message_body<'a>(
        &'a self,
        _folder: &'a FolderReference,
        _message_id: &'a MessageId,
    ) -> impl std::future::Future<Output = Result<MessageBody, MailOperationError>> + Send + 'a
    {
        ready(Err(MailOperationError::UnsupportedOperation))
    }

    fn set_message_read_state(
        &self,
        _folder: &FolderReference,
        _message_id: &MessageId,
        _requested: ReadState,
    ) -> impl std::future::Future<Output = Result<ReadState, MailOperationError>> + Send + '_ {
        ready(Err(MailOperationError::UnsupportedOperation))
    }

    fn set_message_follow_up_flag_status(
        &self,
        _folder: &FolderReference,
        _message_id: &MessageId,
        _status: FollowUpFlagStatus,
    ) -> impl std::future::Future<Output = Result<FollowUpFlagStatus, MailOperationError>> + Send + '_
    {
        ready(Err(MailOperationError::UnsupportedOperation))
    }

    fn move_message(
        &self,
        _source_folder: &FolderReference,
        _message_id: &MessageId,
        _destination_folder: &FolderReference,
    ) -> impl std::future::Future<Output = Result<MessageId, MailOperationError>> + Send + '_ {
        ready(Err(MailOperationError::UnsupportedOperation))
    }

    fn copy_message(
        &self,
        _source_folder: &FolderReference,
        _message_id: &MessageId,
        _destination_folder: &FolderReference,
    ) -> impl std::future::Future<Output = Result<MessageId, MailOperationError>> + Send + '_ {
        ready(Err(MailOperationError::UnsupportedOperation))
    }

    fn well_known_folder(
        &self,
        _account_id: &AccountId,
        _folder: MailFolderKind,
    ) -> impl std::future::Future<Output = Result<Option<FolderReference>, MailOperationError>> + Send + '_
    {
        ready(Err(MailOperationError::UnsupportedOperation))
    }

    fn send_mail(
        &self,
        _account_id: &AccountId,
        _draft: MailDraft,
    ) -> impl std::future::Future<Output = Result<(), MailSendProviderError>> + Send + '_ {
        ready(Err(MailSendProviderError::UnsupportedOperation))
    }

    fn reply_to_message(
        &self,
        _account_id: &AccountId,
        _draft: MailReplyDraft,
    ) -> impl std::future::Future<Output = Result<(), MailSendProviderError>> + Send + '_ {
        ready(Err(MailSendProviderError::UnsupportedOperation))
    }
}

#[test]
fn fresh_hierarchy_default_fails_closed() {
    let account_id =
        AccountId::try_from("synthetic-account".to_owned()).expect("synthetic account is valid");
    let result = smol::block_on(ProviderWithoutHierarchy.fresh_folder_hierarchy(&account_id));

    assert_eq!(result, Err(MailOperationError::UnsupportedOperation));
}

#[test]
fn unknown_move_and_update_outcomes_stay_unknown_for_a_send() {
    for error in [
        MailOperationError::MessageUpdateOutcomeUnknown,
        MailOperationError::MoveOutcomeUnknown,
    ] {
        assert_eq!(
            MailSendProviderError::from(error),
            MailSendProviderError::OutcomeUnknown
        );
    }
}

#[test]
fn a_read_receipt_refusal_is_not_an_unknown_send_outcome() {
    assert_eq!(
        MailSendProviderError::from(MailOperationError::ReadReceiptRisk),
        MailSendProviderError::ServiceUnavailable
    );
}
