use einfach_mail_application::MailOperationError;
use einfach_mail_domain::{FolderId, MessageId};
use ews::{
    BaseFolderId, CopyMoveItemData, ItemResponseMessage, Message, ResponseClass,
    move_item::MoveItem, response::ResponseCode,
};
use quick_xml::de::from_reader;
use serde::{Deserialize, de::IgnoredAny};

use super::{fresh_message_for_write, map_item_response_code, read_state::CurrentEwsItemVersion};
use crate::{
    error::EwsError,
    provider::session::EwsSession,
    transport::{
        EwsRequestSequence, EwsSoapResponse, EwsWriteError, parse_soap_response,
        serialize_soap_request,
    },
};

const MOVE_PROPERTIES: &[&str] = &["message:IsRead", "message:IsReadReceiptRequested"];

/// Why the provider sent no `MoveItem` after the fresh read.
#[derive(Clone, Copy, Debug, Eq, PartialEq)]
pub(super) enum MoveRefusal {
    /// The message is unread, and it requests a read receipt or has no receipt value.
    ReadReceiptRisk,
    /// The server returned no `IsRead`.
    ReadStateMissing,
}

impl From<MoveRefusal> for MailOperationError {
    fn from(refusal: MoveRefusal) -> Self {
        match refusal {
            MoveRefusal::ReadReceiptRisk => Self::ReadReceiptRisk,
            MoveRefusal::ReadStateMissing => Self::InvalidResponse,
        }
    }
}

/// Allows a move only when it cannot send a read receipt (ADR 0068, point 10).
///
/// Microsoft ties a read receipt to setting `IsRead`, so a read message moves whatever its
/// receipt value. An unread message moves only when the server says that it requests no
/// receipt. A missing receipt value is not taken as `false`.
pub(super) fn receipt_safe_to_move(message: &Message) -> Result<(), MoveRefusal> {
    match (message.is_read, message.is_read_receipt_requested) {
        (None, _) => Err(MoveRefusal::ReadStateMissing),
        (Some(true), _) | (Some(false), Some(false)) => Ok(()),
        (Some(false), Some(true) | None) => Err(MoveRefusal::ReadReceiptRisk),
    }
}

/// Serializes the `MoveItem` of the item at `current` that asks for its new ID.
fn serialize_move_item_request(
    current: &CurrentEwsItemVersion,
    destination: &FolderId,
) -> Result<Vec<u8>, EwsError> {
    serialize_soap_request(MoveItem {
        inner: CopyMoveItemData {
            to_folder_id: BaseFolderId::new_folder(destination.as_str()),
            item_ids: vec![current.versioned_item_id()],
            return_new_item_ids: Some(true),
        },
    })
}

/// A `MoveItem` response read by the typed parser and by the response-code parser.
pub(super) struct ParsedMoveItemResponse {
    response: EwsSoapResponse<ItemResponseMessage>,
    response_messages: Vec<MoveItemSoapResponseMessage>,
}

#[derive(Clone, Copy, Debug, Eq, PartialEq)]
pub(super) enum MoveConfirmationError {
    Rejected(ResponseCode),
    Unknown,
}

/// Parses a `MoveItem` response twice. Both parses must find the same message count.
pub(super) fn parse_move_item_response(
    document: &[u8],
) -> Result<ParsedMoveItemResponse, EwsError> {
    let response = parse_soap_response::<MoveItem>(document)?;
    let envelope: MoveItemSoapEnvelope =
        from_reader(document).map_err(|_| EwsError::InvalidResponse)?;
    let response_messages = envelope.body.move_item_response.response_messages.inner;
    if response.messages.len() != response_messages.len() {
        return Err(EwsError::InvalidResponse);
    }
    Ok(ParsedMoveItemResponse {
        response,
        response_messages,
    })
}

/// Returns the ID of the moved message, or why the response does not confirm the move.
///
/// A move is confirmed only by one `Success` with `NoError` that holds exactly one `Message`
/// with a non-empty ID. It is rejected only by one `Error` with a matching code other than
/// `NoError` and no item. Every other response leaves the outcome unknown.
pub(super) fn confirm_move(
    response: ParsedMoveItemResponse,
) -> Result<MessageId, MoveConfirmationError> {
    let ParsedMoveItemResponse {
        response,
        response_messages,
    } = response;
    let (Ok([message]), [codes]) = (
        <[_; 1]>::try_from(response.messages),
        response_messages.as_slice(),
    ) else {
        return Err(MoveConfirmationError::Unknown);
    };
    match (message, codes.response_code) {
        (ResponseClass::Success(message), Some(ResponseCode::NoError)) => {
            moved_message_id(message).ok_or(MoveConfirmationError::Unknown)
        }
        (ResponseClass::Error(error), Some(code))
            if code != ResponseCode::NoError
                && error.response_code == code
                && codes.item_count() == 0 =>
        {
            Err(MoveConfirmationError::Rejected(code))
        }
        _ => Err(MoveConfirmationError::Unknown),
    }
}

fn moved_message_id(message: ItemResponseMessage) -> Option<MessageId> {
    let Ok([ews::RealItem::Message(item)]) = <[_; 1]>::try_from(message.items.inner) else {
        return None;
    };
    MessageId::try_from(item.item_id?.id).ok()
}

/// Reads the message and moves it in one request sequence, and returns its new ID.
///
/// The `MoveItem` carries the change key of the fresh read and is sent once. A refusal
/// after the read sends nothing. Any response that does not confirm the move is
/// `MoveOutcomeUnknown`, a throttled one included, because a second request could not tell
/// whether the first one moved the item (ADR 0068, point 4).
pub(super) async fn move_message_in_session(
    session: &EwsSession,
    message_id: &MessageId,
    destination: &FolderId,
) -> Result<MessageId, MailOperationError> {
    let sequence = session.transport.sequence().await;
    let (current, message) =
        fresh_message_for_write(&sequence, message_id, MOVE_PROPERTIES).await?;
    receipt_safe_to_move(&message)?;
    let request =
        serialize_move_item_request(&current, destination).map_err(MailOperationError::from)?;
    send_move(&sequence, &request).await
}

async fn send_move(
    sequence: &EwsRequestSequence<'_>,
    request: &[u8],
) -> Result<MessageId, MailOperationError> {
    let response = match sequence.execute_xml_write(request).await {
        Ok(response) => response,
        Err(EwsWriteError::NotDispatched(error)) => return Err(error.into()),
        Err(EwsWriteError::OutcomeUnknown) => return Err(MailOperationError::MoveOutcomeUnknown),
    };
    let parsed_response =
        parse_move_item_response(&response).map_err(|_| MailOperationError::MoveOutcomeUnknown)?;
    match confirm_move(parsed_response) {
        Ok(moved_id) => Ok(moved_id),
        Err(MoveConfirmationError::Rejected(code)) => Err(map_item_response_code(code)),
        Err(MoveConfirmationError::Unknown) => Err(MailOperationError::MoveOutcomeUnknown),
    }
}

#[derive(Deserialize)]
struct MoveItemSoapEnvelope {
    #[serde(rename = "Body")]
    body: MoveItemSoapBody,
}

#[derive(Deserialize)]
#[serde(rename_all = "PascalCase")]
struct MoveItemSoapBody {
    move_item_response: MoveItemSoapResponse,
}

#[derive(Deserialize)]
#[serde(rename_all = "PascalCase")]
struct MoveItemSoapResponse {
    response_messages: MoveItemSoapResponseMessages,
}

#[derive(Deserialize)]
struct MoveItemSoapResponseMessages {
    #[serde(rename = "$value", default)]
    inner: Vec<MoveItemSoapResponseMessage>,
}

/// The response code and the items of one response message, whatever its class.
#[derive(Deserialize)]
#[serde(rename_all = "PascalCase")]
struct MoveItemSoapResponseMessage {
    response_code: Option<ResponseCode>,
    items: Option<MoveItemSoapItems>,
}

impl MoveItemSoapResponseMessage {
    fn item_count(&self) -> usize {
        self.items.as_ref().map_or(0, |items| items.inner.len())
    }
}

#[derive(Deserialize)]
struct MoveItemSoapItems {
    #[serde(rename = "$value", default)]
    inner: Vec<IgnoredAny>,
}

#[cfg(test)]
mod tests;
