use einfach_mail_application::{MailOperationError, MarkFolderReadReport, MarkFolderReadStatus};
use einfach_mail_domain::FolderId;
use ews::{
    BaseFolderId, ResponseClass, mark_all_read::MarkAllItemsAsRead,
    mark_all_read::MarkAllItemsAsReadResponseMessage, response::ResponseCode,
};
use quick_xml::{NsReader, de::from_reader, events::Event, name::ResolveResult};
use serde::Deserialize;

use crate::{
    error::EwsError,
    provider::session::EwsSession,
    transport::{
        EwsSoapResponse, EwsStateWriteError, SOAP_NAMESPACE, parse_soap_response,
        serialize_soap_request,
    },
};

const EWS_MESSAGES_NAMESPACE: &[u8] =
    b"http://schemas.microsoft.com/exchange/services/2006/messages";
const SOAP_ENVELOPE_PATH: &[&[u8]] = &[b"Envelope"];
const SOAP_BODY_PATH: &[&[u8]] = &[b"Envelope", b"Body"];
const MARK_ALL_ITEMS_AS_READ_RESPONSE_PATH: &[&[u8]] =
    &[b"Envelope", b"Body", b"MarkAllItemsAsReadResponse"];
const RESPONSE_MESSAGES_PATH: &[&[u8]] = &[
    b"Envelope",
    b"Body",
    b"MarkAllItemsAsReadResponse",
    b"ResponseMessages",
];
const RESPONSE_MESSAGE_PATH: &[&[u8]] = &[
    b"Envelope",
    b"Body",
    b"MarkAllItemsAsReadResponse",
    b"ResponseMessages",
    b"MarkAllItemsAsReadResponseMessage",
];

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
    validate_mark_folder_read_response_namespaces(document)?;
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

fn validate_mark_folder_read_response_namespaces(document: &[u8]) -> Result<(), EwsError> {
    let mut reader = NsReader::from_reader(document);
    let mut path = Vec::new();
    let mut counts = MarkFolderReadNamespaceCounts::default();
    loop {
        if read_next_mark_folder_read_namespace_event(&mut reader, &mut path, &mut counts)? {
            return counts.validate(&path);
        }
    }
}

fn read_next_mark_folder_read_namespace_event(
    reader: &mut NsReader<&[u8]>,
    path: &mut Vec<Vec<u8>>,
    counts: &mut MarkFolderReadNamespaceCounts,
) -> Result<bool, EwsError> {
    let (namespace, event) = reader
        .read_resolved_event()
        .map_err(|_| EwsError::InvalidResponse)?;
    match event {
        Event::Start(element) => start_mark_folder_read_namespace_element(
            path,
            element.local_name().as_ref(),
            namespace,
            counts,
        )?,
        Event::Empty(element) => {
            record_mark_folder_read_namespace(
                path,
                element.local_name().as_ref(),
                namespace,
                counts,
            )?;
        }
        Event::End(_) => {
            path.pop().ok_or(EwsError::InvalidResponse)?;
        }
        Event::Eof => return Ok(true),
        _ => {}
    }
    Ok(false)
}

fn start_mark_folder_read_namespace_element(
    path: &mut Vec<Vec<u8>>,
    local_name: &[u8],
    namespace: ResolveResult<'_>,
    counts: &mut MarkFolderReadNamespaceCounts,
) -> Result<(), EwsError> {
    record_mark_folder_read_namespace(path, local_name, namespace, counts)?;
    path.push(local_name.to_vec());
    Ok(())
}

fn record_mark_folder_read_namespace(
    path: &[Vec<u8>],
    local_name: &[u8],
    namespace: ResolveResult<'_>,
    counts: &mut MarkFolderReadNamespaceCounts,
) -> Result<(), EwsError> {
    if path.is_empty() {
        if local_name != b"Envelope" || counts.envelope != 0 {
            return Err(EwsError::InvalidResponse);
        }
        require_namespace(namespace, SOAP_NAMESPACE)?;
        counts.envelope = 1;
        return Ok(());
    }
    validate_mark_folder_read_response_path_namespace(path, local_name, namespace, counts)
}

fn validate_mark_folder_read_response_path_namespace(
    path: &[Vec<u8>],
    local_name: &[u8],
    namespace: ResolveResult<'_>,
    counts: &mut MarkFolderReadNamespaceCounts,
) -> Result<(), EwsError> {
    let expected_namespace = match local_name {
        b"Body" if path_is(path, SOAP_ENVELOPE_PATH) => {
            counts.body += 1;
            Some(SOAP_NAMESPACE)
        }
        b"MarkAllItemsAsReadResponse" if path_is(path, SOAP_BODY_PATH) => {
            counts.response += 1;
            Some(EWS_MESSAGES_NAMESPACE)
        }
        b"ResponseMessages" if path_is(path, MARK_ALL_ITEMS_AS_READ_RESPONSE_PATH) => {
            counts.response_messages += 1;
            Some(EWS_MESSAGES_NAMESPACE)
        }
        b"MarkAllItemsAsReadResponseMessage" if path_is(path, RESPONSE_MESSAGES_PATH) => {
            Some(EWS_MESSAGES_NAMESPACE)
        }
        b"ResponseCode" if path_is(path, RESPONSE_MESSAGE_PATH) => Some(EWS_MESSAGES_NAMESPACE),
        _ => None,
    };
    if let Some(expected_namespace) = expected_namespace {
        require_namespace(namespace, expected_namespace)?;
    }
    Ok(())
}

fn path_is(path: &[Vec<u8>], expected: &[&[u8]]) -> bool {
    path.len() == expected.len()
        && path
            .iter()
            .zip(expected)
            .all(|(actual, expected)| actual.as_slice() == *expected)
}

fn require_namespace(namespace: ResolveResult<'_>, expected: &[u8]) -> Result<(), EwsError> {
    matches!(namespace, ResolveResult::Bound(uri) if uri.as_ref() == expected)
        .then_some(())
        .ok_or(EwsError::InvalidResponse)
}

#[derive(Default)]
struct MarkFolderReadNamespaceCounts {
    envelope: usize,
    body: usize,
    response: usize,
    response_messages: usize,
}

impl MarkFolderReadNamespaceCounts {
    fn validate(self, path: &[Vec<u8>]) -> Result<(), EwsError> {
        (path.is_empty()
            && self.envelope == 1
            && self.body == 1
            && self.response == 1
            && self.response_messages == 1)
            .then_some(())
            .ok_or(EwsError::InvalidResponse)
    }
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
