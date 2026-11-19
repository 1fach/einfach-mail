use einfach_mail_application::MailOperationError;
use einfach_mail_domain::{FolderId, MessageId};
use ews::{
    BaseFolderId, BaseItemId, CopyMoveItemData, ItemResponseMessage, ResponseClass,
    copy_item::CopyItem, response::ResponseCode,
};
use quick_xml::de::from_reader;
use serde::{Deserialize, de::IgnoredAny};

use super::map_item_response_code;
use crate::{
    error::EwsError,
    provider::session::EwsSession,
    transport::{
        EwsRequestSequence, EwsSoapResponse, EwsWriteError, parse_soap_response,
        serialize_soap_request,
    },
};

/// Requests a new ID so the caller can reconcile the copied message.
fn serialize_copy_item_request(
    source_message_id: &MessageId,
    destination_folder_id: &FolderId,
) -> Result<Vec<u8>, EwsError> {
    serialize_soap_request(CopyItem {
        inner: CopyMoveItemData {
            to_folder_id: BaseFolderId::new_folder(destination_folder_id.as_str()),
            item_ids: vec![BaseItemId::ItemId {
                id: source_message_id.as_str().to_owned(),
                change_key: None,
            }],
            return_new_item_ids: Some(true),
        },
    })
}

/// Stores both response views so confirmation cannot rely on either parse alone.
pub(super) struct ParsedCopyItemResponse {
    response: EwsSoapResponse<ItemResponseMessage>,
    response_messages: Vec<CopyItemSoapResponseMessage>,
}

#[derive(Clone, Copy, Debug, Eq, PartialEq)]
pub(super) enum CopyConfirmationError {
    Rejected(ResponseCode),
    Unknown,
}

/// Parses a `CopyItem` response with both decoders and requires equal response counts.
pub(super) fn parse_copy_item_response(
    document: &[u8],
) -> Result<ParsedCopyItemResponse, EwsError> {
    let response = parse_soap_response::<CopyItem>(document)?;
    let envelope: CopyItemSoapEnvelope =
        from_reader(document).map_err(|_| EwsError::InvalidResponse)?;
    let response_messages = envelope.body.copy_item_response.response_messages.inner;
    if response.messages.len() != response_messages.len() {
        return Err(EwsError::InvalidResponse);
    }
    Ok(ParsedCopyItemResponse {
        response,
        response_messages,
    })
}

/// Returns the newly copied ID only when one response confirms one distinct message.
pub(super) fn confirm_copy(
    response: ParsedCopyItemResponse,
    source_message_id: &MessageId,
) -> Result<MessageId, CopyConfirmationError> {
    let ParsedCopyItemResponse {
        response,
        response_messages,
    } = response;
    let (Ok([message]), [codes]) = (
        <[_; 1]>::try_from(response.messages),
        response_messages.as_slice(),
    ) else {
        return Err(CopyConfirmationError::Unknown);
    };
    classify_single_copy_response(message, codes, source_message_id)
}

fn classify_single_copy_response(
    message: ResponseClass<ItemResponseMessage>,
    codes: &CopyItemSoapResponseMessage,
    source_message_id: &MessageId,
) -> Result<MessageId, CopyConfirmationError> {
    match (message, codes.response_code) {
        (ResponseClass::Success(message), Some(ResponseCode::NoError)) => {
            copied_message_id(message, source_message_id).ok_or(CopyConfirmationError::Unknown)
        }
        (ResponseClass::Error(error), Some(code))
            if code != ResponseCode::NoError
                && error.response_code == code
                && !is_throttled_response_code(code)
                && codes.item_count() == 0 =>
        {
            Err(CopyConfirmationError::Rejected(code))
        }
        _ => Err(CopyConfirmationError::Unknown),
    }
}

fn copied_message_id(
    message: ItemResponseMessage,
    source_message_id: &MessageId,
) -> Option<MessageId> {
    let Ok([ews::RealItem::Message(item)]) = <[_; 1]>::try_from(message.items.inner) else {
        return None;
    };
    let copied_id = MessageId::try_from(item.item_id?.id).ok()?;
    (copied_id != *source_message_id).then_some(copied_id)
}

fn is_throttled_response_code(code: ResponseCode) -> bool {
    matches!(
        code,
        ResponseCode::ErrorServerBusy | ResponseCode::ErrorInternalServerError
    )
}

/// Returns an ID only after EWS confirms one new message.
pub(super) async fn copy_message_in_session(
    session: &EwsSession,
    source_message_id: &MessageId,
    destination_folder_id: &FolderId,
) -> Result<MessageId, MailOperationError> {
    let sequence = session.transport.sequence().await;
    let request = serialize_copy_item_request(source_message_id, destination_folder_id)
        .map_err(MailOperationError::from)?;
    send_copy(&sequence, &request, source_message_id).await
}

fn map_unconfirmed_ews_copy(error: EwsWriteError) -> MailOperationError {
    match error {
        EwsWriteError::NotDispatched(error) => error.into(),
        EwsWriteError::OutcomeUnknown => {
            // A dispatched copy may exist, so callers must sync before retrying.
            MailOperationError::CopyOutcomeUnknown
        }
    }
}

async fn send_copy(
    sequence: &EwsRequestSequence<'_>,
    request: &[u8],
    source_message_id: &MessageId,
) -> Result<MessageId, MailOperationError> {
    let response = sequence
        .execute_xml_write(request)
        .await
        .map_err(map_unconfirmed_ews_copy)?;
    let parsed_response =
        parse_copy_item_response(&response).map_err(|_| MailOperationError::CopyOutcomeUnknown)?;
    match confirm_copy(parsed_response, source_message_id) {
        Ok(copied_id) => Ok(copied_id),
        Err(CopyConfirmationError::Rejected(code)) => Err(map_item_response_code(code)),
        Err(CopyConfirmationError::Unknown) => Err(MailOperationError::CopyOutcomeUnknown),
    }
}

#[derive(Deserialize)]
struct CopyItemSoapEnvelope {
    #[serde(rename = "Body")]
    body: CopyItemSoapBody,
}

#[derive(Deserialize)]
#[serde(rename_all = "PascalCase")]
struct CopyItemSoapBody {
    copy_item_response: CopyItemSoapResponse,
}

#[derive(Deserialize)]
#[serde(rename_all = "PascalCase")]
struct CopyItemSoapResponse {
    response_messages: CopyItemSoapResponseMessages,
}

#[derive(Deserialize)]
struct CopyItemSoapResponseMessages {
    #[serde(rename = "$value", default)]
    inner: Vec<CopyItemSoapResponseMessage>,
}

#[derive(Deserialize)]
#[serde(rename_all = "PascalCase")]
struct CopyItemSoapResponseMessage {
    response_code: Option<ResponseCode>,
    items: Option<CopyItemSoapItems>,
}

impl CopyItemSoapResponseMessage {
    fn item_count(&self) -> usize {
        self.items.as_ref().map_or(0, |items| items.inner.len())
    }
}

#[derive(Deserialize)]
struct CopyItemSoapItems {
    #[serde(rename = "$value", default)]
    inner: Vec<IgnoredAny>,
}

#[cfg(test)]
mod tests;
