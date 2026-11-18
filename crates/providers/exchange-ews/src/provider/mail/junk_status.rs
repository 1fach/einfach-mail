use einfach_mail_application::MailOperationError;
use einfach_mail_domain::{JunkStatus, MessageId};
use ews::{
    ResponseClass,
    mark_as_junk::{MarkAsJunk, MarkAsJunkResponseMessage},
    response::ResponseCode,
};
use quick_xml::de::from_reader;
use serde::{Deserialize, de::IgnoredAny};

use super::{
    fresh_message_for_write, map_item_response_code, move_item::receipt_safe_to_move,
    read_state::CurrentEwsItemVersion,
};
use crate::{
    error::EwsError,
    provider::session::EwsSession,
    transport::{
        EwsRequestSequence, EwsSoapResponse, EwsWriteError, parse_soap_response,
        serialize_soap_request,
    },
};

const JUNK_STATUS_PROPERTIES: &[&str] = &["message:IsRead", "message:IsReadReceiptRequested"];

/// The workflow needs the returned ID to relocate cached content after Exchange moves the item.
///
/// A confirmed response returns only the new message ID. An ambiguous response or post-dispatch
/// transport failure returns `MoveOutcomeUnknown` so the workflow can reconcile the move with sync.
pub(super) async fn set_junk_status_in_session(
    session: &EwsSession,
    message_id: &MessageId,
    status: JunkStatus,
) -> Result<MessageId, MailOperationError> {
    let sequence = session.transport.sequence().await;
    let (current, message) =
        fresh_message_for_write(&sequence, message_id, JUNK_STATUS_PROPERTIES).await?;
    receipt_safe_to_move(&message)?;
    let request =
        serialize_mark_as_junk_request(&current, status).map_err(MailOperationError::from)?;
    send_mark_as_junk(&sequence, &request).await
}

fn serialize_mark_as_junk_request(
    current: &CurrentEwsItemVersion,
    status: JunkStatus,
) -> Result<Vec<u8>, EwsError> {
    let is_junk = match status {
        JunkStatus::Junk => true,
        JunkStatus::NotJunk => false,
    };
    serialize_soap_request(MarkAsJunk {
        is_junk,
        move_item: true,
        item_ids: vec![current.versioned_item_id()],
    })
}

async fn send_mark_as_junk(
    sequence: &EwsRequestSequence<'_>,
    request: &[u8],
) -> Result<MessageId, MailOperationError> {
    let response = match sequence.execute_xml_write(request).await {
        Ok(response) => response,
        Err(EwsWriteError::NotDispatched(error)) => return Err(error.into()),
        Err(EwsWriteError::OutcomeUnknown) => return Err(MailOperationError::MoveOutcomeUnknown),
    };
    let parsed_response = parse_mark_as_junk_response(&response)
        .map_err(|_| MailOperationError::MoveOutcomeUnknown)?;
    match confirm_mark_as_junk(parsed_response) {
        Ok(moved_id) => Ok(moved_id),
        Err(MarkAsJunkConfirmationError::Rejected(code)) => Err(map_item_response_code(code)),
        Err(MarkAsJunkConfirmationError::Unknown) => Err(MailOperationError::MoveOutcomeUnknown),
    }
}

struct ParsedMarkAsJunkResponse {
    response: EwsSoapResponse<MarkAsJunkResponseMessage>,
    response_messages: Vec<MarkAsJunkSoapResponseMessage>,
}

#[derive(Clone, Copy, Debug, Eq, PartialEq)]
enum MarkAsJunkConfirmationError {
    Rejected(ResponseCode),
    Unknown,
}

fn parse_mark_as_junk_response(document: &[u8]) -> Result<ParsedMarkAsJunkResponse, EwsError> {
    let response = parse_soap_response::<MarkAsJunk>(document)?;
    let envelope: MarkAsJunkSoapEnvelope =
        from_reader(document).map_err(|_| EwsError::InvalidResponse)?;
    let response_messages = envelope.body.mark_as_junk_response.response_messages.inner;
    if response.messages.len() != response_messages.len() {
        return Err(EwsError::InvalidResponse);
    }
    Ok(ParsedMarkAsJunkResponse {
        response,
        response_messages,
    })
}

fn confirm_mark_as_junk(
    response: ParsedMarkAsJunkResponse,
) -> Result<MessageId, MarkAsJunkConfirmationError> {
    let ParsedMarkAsJunkResponse {
        response,
        response_messages,
    } = response;
    let (Ok([message]), [metadata]) = (
        <[_; 1]>::try_from(response.messages),
        response_messages.as_slice(),
    ) else {
        return Err(MarkAsJunkConfirmationError::Unknown);
    };
    confirm_mark_as_junk_message(message, metadata)
}

fn confirm_mark_as_junk_message(
    message: ResponseClass<MarkAsJunkResponseMessage>,
    metadata: &MarkAsJunkSoapResponseMessage,
) -> Result<MessageId, MarkAsJunkConfirmationError> {
    match (message, metadata.response_code) {
        (ResponseClass::Success(message), Some(ResponseCode::NoError)) => {
            confirm_moved_item_id(message, metadata)
        }
        (ResponseClass::Error(error), Some(code))
            if code != ResponseCode::NoError
                && error.response_code == code
                && metadata.moved_item_id_count() == 0 =>
        {
            Err(MarkAsJunkConfirmationError::Rejected(code))
        }
        _ => Err(MarkAsJunkConfirmationError::Unknown),
    }
}

fn confirm_moved_item_id(
    message: MarkAsJunkResponseMessage,
    metadata: &MarkAsJunkSoapResponseMessage,
) -> Result<MessageId, MarkAsJunkConfirmationError> {
    if metadata.moved_item_id_count() != 1 {
        return Err(MarkAsJunkConfirmationError::Unknown);
    }
    MessageId::try_from(message.moved_item_id.id).map_err(|_| MarkAsJunkConfirmationError::Unknown)
}

#[derive(Deserialize)]
struct MarkAsJunkSoapEnvelope {
    #[serde(rename = "Body")]
    body: MarkAsJunkSoapBody,
}

#[derive(Deserialize)]
#[serde(rename_all = "PascalCase")]
struct MarkAsJunkSoapBody {
    mark_as_junk_response: MarkAsJunkSoapResponse,
}

#[derive(Deserialize)]
#[serde(rename_all = "PascalCase")]
struct MarkAsJunkSoapResponse {
    response_messages: MarkAsJunkSoapResponseMessages,
}

#[derive(Deserialize)]
struct MarkAsJunkSoapResponseMessages {
    #[serde(rename = "$value", default)]
    inner: Vec<MarkAsJunkSoapResponseMessage>,
}

#[derive(Deserialize)]
#[serde(rename_all = "PascalCase")]
struct MarkAsJunkSoapResponseMessage {
    response_code: Option<ResponseCode>,
    #[serde(rename = "MovedItemId", default)]
    moved_item_ids: Vec<IgnoredAny>,
}

impl MarkAsJunkSoapResponseMessage {
    fn moved_item_id_count(&self) -> usize {
        self.moved_item_ids.len()
    }
}

#[cfg(test)]
mod tests;
