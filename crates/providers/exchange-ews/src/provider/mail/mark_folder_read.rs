use einfach_mail_application::{MailOperationError, MarkFolderReadReport, MarkFolderReadStatus};
use einfach_mail_domain::FolderId;
use ews::{
    BaseFolderId, ResponseClass, mark_all_read::MarkAllItemsAsRead,
    mark_all_read::MarkAllItemsAsReadResponseMessage, response::ResponseCode,
};
use quick_xml::de::from_reader;
use serde::Deserialize;

use crate::{
    error::EwsError,
    provider::session::EwsSession,
    transport::{EwsSoapResponse, EwsStateWriteError, parse_soap_response, serialize_soap_request},
};

pub(super) async fn mark_folder_read_in_session(
    session: &EwsSession,
    folder_id: &FolderId,
) -> Result<MarkFolderReadReport, MailOperationError> {
    let request =
        serialize_mark_folder_read_request(folder_id).map_err(MailOperationError::from)?;
    let sequence = session.transport.sequence().await;
    let response = sequence.execute_xml_state_write(&request).await;
    let status = mark_folder_read_write_status(response)?;
    Ok(MarkFolderReadReport::FolderLevel(status))
}

fn serialize_mark_folder_read_request(folder_id: &FolderId) -> Result<Vec<u8>, EwsError> {
    serialize_soap_request(MarkAllItemsAsRead {
        read_flag: true,
        suppress_read_receipts: true,
        folder_ids: vec![BaseFolderId::new_folder(folder_id.as_str())],
    })
}

fn mark_folder_read_write_status(
    response: Result<Vec<u8>, EwsStateWriteError>,
) -> Result<MarkFolderReadStatus, MailOperationError> {
    match response {
        Ok(document) => Ok(mark_folder_read_response_status(&document)),
        Err(EwsStateWriteError::NotDispatched(error)) => Err(error.into()),
        Err(EwsStateWriteError::OutcomeUnknown) => Ok(MarkFolderReadStatus::Uncertain),
        Err(EwsStateWriteError::Throttled(_)) => Ok(MarkFolderReadStatus::Failed),
    }
}

fn mark_folder_read_response_status(document: &[u8]) -> MarkFolderReadStatus {
    let parsed = match parse_mark_folder_read_response(document) {
        Ok(parsed) => parsed,
        Err(_) => return MarkFolderReadStatus::Uncertain,
    };
    confirm_mark_folder_read(parsed)
}

struct ParsedMarkFolderReadResponse {
    response: EwsSoapResponse<MarkAllItemsAsReadResponseMessage>,
    response_codes: Vec<Option<ResponseCode>>,
}

fn parse_mark_folder_read_response(
    document: &[u8],
) -> Result<ParsedMarkFolderReadResponse, EwsError> {
    let response = parse_soap_response::<MarkAllItemsAsRead>(document)?;
    let response_codes = parse_mark_folder_read_response_codes(document)?;
    if response.messages.len() != response_codes.len() {
        return Err(EwsError::InvalidResponse);
    }
    Ok(ParsedMarkFolderReadResponse {
        response,
        response_codes: response_codes
            .into_iter()
            .map(|message| message.response_code)
            .collect(),
    })
}

fn parse_mark_folder_read_response_codes(
    document: &[u8],
) -> Result<Vec<MarkFolderReadSoapResponseMessage>, EwsError> {
    let envelope: MarkFolderReadSoapEnvelope =
        from_reader(document).map_err(|_| EwsError::InvalidResponse)?;
    Ok(envelope
        .body
        .mark_all_items_as_read_response
        .response_messages
        .inner)
}

fn confirm_mark_folder_read(response: ParsedMarkFolderReadResponse) -> MarkFolderReadStatus {
    let (Ok([response_message]), [Some(response_code)]) = (
        <[_; 1]>::try_from(response.response.messages),
        response.response_codes.as_slice(),
    ) else {
        return MarkFolderReadStatus::Uncertain;
    };
    match (response_message, response_code) {
        (ResponseClass::Success(_), ResponseCode::NoError) => MarkFolderReadStatus::Confirmed,
        (ResponseClass::Error(error), code)
            if *code != ResponseCode::NoError && error.response_code == *code =>
        {
            MarkFolderReadStatus::Failed
        }
        _ => MarkFolderReadStatus::Uncertain,
    }
}

#[derive(Deserialize)]
struct MarkFolderReadSoapEnvelope {
    #[serde(rename = "Body")]
    body: MarkFolderReadSoapBody,
}

#[derive(Deserialize)]
#[serde(rename_all = "PascalCase")]
struct MarkFolderReadSoapBody {
    mark_all_items_as_read_response: MarkFolderReadSoapResponse,
}

#[derive(Deserialize)]
#[serde(rename_all = "PascalCase")]
struct MarkFolderReadSoapResponse {
    response_messages: MarkFolderReadSoapResponseMessages,
}

#[derive(Deserialize)]
struct MarkFolderReadSoapResponseMessages {
    #[serde(rename = "$value", default)]
    inner: Vec<MarkFolderReadSoapResponseMessage>,
}

#[derive(Deserialize)]
#[serde(rename_all = "PascalCase")]
struct MarkFolderReadSoapResponseMessage {
    response_code: Option<ResponseCode>,
}

#[cfg(test)]
mod tests;
