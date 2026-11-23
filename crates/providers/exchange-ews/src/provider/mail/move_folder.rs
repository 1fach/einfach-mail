use einfach_mail_application::{FolderMoveRequest, MailOperationError};
use einfach_mail_domain::{FolderId, FolderReference};
use ews::{
    BaseFolderId, CopyMoveFolderData, Folder, FolderResponseMessage, ResponseClass,
    move_folder::MoveFolder, response::ResponseCode,
};
use quick_xml::{NsReader, de::from_reader, events::Event, name::ResolveResult};
use serde::Deserialize;

use super::map_response_code;
use crate::{
    error::EwsError,
    provider::session::EwsSession,
    transport::{
        EwsSoapResponse, EwsWriteError, SOAP_NAMESPACE, parse_soap_response, serialize_soap_request,
    },
};

const EWS_MESSAGES_NAMESPACE: &[u8] =
    b"http://schemas.microsoft.com/exchange/services/2006/messages";
const EWS_TYPES_NAMESPACE: &[u8] = b"http://schemas.microsoft.com/exchange/services/2006/types";
const SOAP_ENVELOPE_PATH: &[&[u8]] = &[b"Envelope"];
const SOAP_BODY_PATH: &[&[u8]] = &[b"Envelope", b"Body"];
const MOVE_FOLDER_RESPONSE_PATH: &[&[u8]] = &[b"Envelope", b"Body", b"MoveFolderResponse"];
const RESPONSE_MESSAGES_PATH: &[&[u8]] = &[
    b"Envelope",
    b"Body",
    b"MoveFolderResponse",
    b"ResponseMessages",
];
const RESPONSE_MESSAGE_PATH: &[&[u8]] = &[
    b"Envelope",
    b"Body",
    b"MoveFolderResponse",
    b"ResponseMessages",
    b"MoveFolderResponseMessage",
];
const RESPONSE_FOLDERS_PATH: &[&[u8]] = &[
    b"Envelope",
    b"Body",
    b"MoveFolderResponse",
    b"ResponseMessages",
    b"MoveFolderResponseMessage",
    b"Folders",
];
const FOLDER_VARIANTS: [&[u8]; 5] = [
    b"Folder",
    b"CalendarFolder",
    b"ContactsFolder",
    b"SearchFolder",
    b"TasksFolder",
];

#[derive(Clone, Copy, Debug, Eq, PartialEq)]
enum MoveConfirmationError {
    Rejected(ResponseCode),
    Unknown,
}

struct ParsedMoveFolderResponse {
    response: EwsSoapResponse<FolderResponseMessage>,
    raw_messages: Vec<MoveFolderSoapResponseMessage>,
}

fn serialize_move_folder_request(request: &FolderMoveRequest) -> Result<Vec<u8>, EwsError> {
    serialize_soap_request(MoveFolder {
        inner: CopyMoveFolderData {
            to_folder_id: BaseFolderId::new_folder(request.destination().folder_id().as_str()),
            folder_ids: vec![BaseFolderId::new_folder(
                request.folder().folder_id().as_str(),
            )],
        },
    })
}

fn parse_move_folder_response(document: &[u8]) -> Result<ParsedMoveFolderResponse, EwsError> {
    let response = parse_soap_response::<MoveFolder>(document)?;
    validate_move_folder_response_namespaces(document)?;
    let envelope: MoveFolderSoapEnvelope =
        from_reader(document).map_err(|_| EwsError::InvalidResponse)?;
    let raw_messages = envelope.body.move_folder_response.response_messages.inner;
    if response.messages.len() != raw_messages.len() {
        return Err(EwsError::InvalidResponse);
    }
    Ok(ParsedMoveFolderResponse {
        response,
        raw_messages,
    })
}

fn validate_move_folder_response_namespaces(document: &[u8]) -> Result<(), EwsError> {
    let mut reader = NsReader::from_reader(document);
    let mut path = Vec::new();
    loop {
        if read_move_folder_namespace_event(&mut reader, &mut path)? {
            return path
                .is_empty()
                .then_some(())
                .ok_or(EwsError::InvalidResponse);
        }
    }
}

fn read_move_folder_namespace_event(
    reader: &mut NsReader<&[u8]>,
    path: &mut Vec<Vec<u8>>,
) -> Result<bool, EwsError> {
    let (namespace, event) = reader
        .read_resolved_event()
        .map_err(|_| EwsError::InvalidResponse)?;
    process_move_folder_namespace_event(path, namespace, event)
}

fn process_move_folder_namespace_event(
    path: &mut Vec<Vec<u8>>,
    namespace: ResolveResult<'_>,
    event: Event<'_>,
) -> Result<bool, EwsError> {
    match event {
        Event::Start(element) => {
            push_move_folder_element(path, element.local_name().as_ref(), namespace)?
        }
        Event::Empty(element) => {
            validate_move_folder_element_namespace(path, element.local_name().as_ref(), namespace)?
        }
        Event::End(_) => path.pop().ok_or(EwsError::InvalidResponse).map(|_| ())?,
        Event::Eof => return Ok(true),
        _ => {}
    }
    Ok(false)
}

fn push_move_folder_element(
    path: &mut Vec<Vec<u8>>,
    local_name: &[u8],
    namespace: ResolveResult<'_>,
) -> Result<(), EwsError> {
    validate_move_folder_element_namespace(path, local_name, namespace)?;
    path.push(local_name.to_vec());
    Ok(())
}

fn validate_move_folder_element_namespace(
    path: &[Vec<u8>],
    local_name: &[u8],
    namespace: ResolveResult<'_>,
) -> Result<(), EwsError> {
    if let Some(expected) = expected_move_folder_namespace(path, local_name) {
        validate_move_folder_namespace(namespace, expected)?;
    }
    Ok(())
}

fn validate_move_folder_namespace(
    namespace: ResolveResult<'_>,
    expected: &[u8],
) -> Result<(), EwsError> {
    matches!(namespace, ResolveResult::Bound(value) if value.as_ref() == expected)
        .then_some(())
        .ok_or(EwsError::InvalidResponse)
}

fn expected_move_folder_namespace(path: &[Vec<u8>], local_name: &[u8]) -> Option<&'static [u8]> {
    expected_move_folder_soap_namespace(path, local_name)
        .or_else(|| expected_move_folder_messages_namespace(path, local_name))
        .or_else(|| expected_move_folder_types_namespace(path, local_name))
}

fn expected_move_folder_soap_namespace(
    path: &[Vec<u8>],
    local_name: &[u8],
) -> Option<&'static [u8]> {
    ((path.is_empty() && local_name == b"Envelope")
        || (local_name == b"Body" && path_is(path, SOAP_ENVELOPE_PATH)))
    .then_some(SOAP_NAMESPACE)
}

fn expected_move_folder_messages_namespace(
    path: &[Vec<u8>],
    local_name: &[u8],
) -> Option<&'static [u8]> {
    let is_response = match local_name {
        b"MoveFolderResponse" => path_is(path, SOAP_BODY_PATH),
        b"ResponseMessages" => path_is(path, MOVE_FOLDER_RESPONSE_PATH),
        b"MoveFolderResponseMessage" => path_is(path, RESPONSE_MESSAGES_PATH),
        b"MessageText" | b"ResponseCode" | b"DescriptiveLinkKey" | b"MessageXml" | b"Folders" => {
            path_is(path, RESPONSE_MESSAGE_PATH)
        }
        _ => false,
    };
    is_response.then_some(EWS_MESSAGES_NAMESPACE)
}

fn expected_move_folder_types_namespace(
    path: &[Vec<u8>],
    local_name: &[u8],
) -> Option<&'static [u8]> {
    let folder_variant =
        path_is(path, RESPONSE_FOLDERS_PATH) && FOLDER_VARIANTS.contains(&local_name);
    let in_folder_variant = path.len() > RESPONSE_FOLDERS_PATH.len()
        && path_is(&path[..RESPONSE_FOLDERS_PATH.len()], RESPONSE_FOLDERS_PATH)
        && FOLDER_VARIANTS.contains(&path[RESPONSE_FOLDERS_PATH.len()].as_slice());
    let folder_identity =
        in_folder_variant && matches!(local_name, b"FolderId" | b"ParentFolderId");
    let nested_parent_id = path.len() == RESPONSE_FOLDERS_PATH.len() + 2
        && in_folder_variant
        && path[RESPONSE_FOLDERS_PATH.len() + 1] == b"ParentFolderId"
        && local_name == b"FolderId";
    (folder_variant || folder_identity || nested_parent_id).then_some(EWS_TYPES_NAMESPACE)
}

fn path_is(path: &[Vec<u8>], expected: &[&[u8]]) -> bool {
    path.len() == expected.len()
        && path
            .iter()
            .zip(expected)
            .all(|(actual, expected)| actual.as_slice() == *expected)
}

fn confirm_move_folder(
    parsed: ParsedMoveFolderResponse,
) -> Result<FolderId, MoveConfirmationError> {
    let (Ok([response]), [raw_message]) = (
        <[_; 1]>::try_from(parsed.response.messages),
        parsed.raw_messages.as_slice(),
    ) else {
        return Err(MoveConfirmationError::Unknown);
    };
    classify_move_folder_response(response, raw_message)
}

fn classify_move_folder_response(
    response: ResponseClass<FolderResponseMessage>,
    raw_message: &MoveFolderSoapResponseMessage,
) -> Result<FolderId, MoveConfirmationError> {
    match (
        response,
        raw_message.response_class.as_str(),
        raw_message.response_code,
    ) {
        (ResponseClass::Success(message), "Success", Some(ResponseCode::NoError)) => {
            confirm_moved_folder(message, raw_message)
        }
        (ResponseClass::Error(error), "Error", Some(code))
            if is_definite_move_folder_rejection(
                error.response_code,
                code,
                raw_message.folder_count(),
            ) =>
        {
            Err(MoveConfirmationError::Rejected(code))
        }
        _ => Err(MoveConfirmationError::Unknown),
    }
}

fn is_definite_move_folder_rejection(
    error_code: ResponseCode,
    response_code: ResponseCode,
    returned_folder_count: usize,
) -> bool {
    response_code != ResponseCode::NoError
        && response_code != ResponseCode::ErrorServerBusy
        && response_code != ResponseCode::ErrorInternalServerError
        && error_code == response_code
        && returned_folder_count == 0
}

fn confirm_moved_folder(
    message: FolderResponseMessage,
    raw_message: &MoveFolderSoapResponseMessage,
) -> Result<FolderId, MoveConfirmationError> {
    let folder_id = one_moved_folder_id(message, raw_message)?;
    FolderId::try_from(folder_id).map_err(|_| MoveConfirmationError::Unknown)
}

fn one_moved_folder_id(
    message: FolderResponseMessage,
    raw_message: &MoveFolderSoapResponseMessage,
) -> Result<String, MoveConfirmationError> {
    let Ok([folder]) = <[_; 1]>::try_from(message.folders.inner) else {
        return Err(MoveConfirmationError::Unknown);
    };
    if raw_message.folder_count() != 1 {
        return Err(MoveConfirmationError::Unknown);
    }
    let folder_id = typed_folder_id(folder).ok_or(MoveConfirmationError::Unknown)?;
    let raw_id = one_raw_folder_id(raw_message).ok_or(MoveConfirmationError::Unknown)?;
    if raw_id.is_empty() || folder_id.id != raw_id {
        return Err(MoveConfirmationError::Unknown);
    }
    Ok(folder_id.id)
}

fn one_raw_folder_id(message: &MoveFolderSoapResponseMessage) -> Option<&str> {
    let [raw_folder] = message
        .folders
        .as_ref()
        .map(|folders| folders.inner.as_slice())
        .unwrap_or_default()
    else {
        return None;
    };
    let [raw_folder_id] = raw_folder.folder_ids() else {
        return None;
    };
    raw_folder_id.id.as_deref()
}

fn typed_folder_id(folder: Folder) -> Option<ews::FolderId> {
    match folder {
        Folder::CalendarFolder { folder_id, .. }
        | Folder::ContactsFolder { folder_id, .. }
        | Folder::Folder { folder_id, .. }
        | Folder::SearchFolder { folder_id, .. }
        | Folder::TasksFolder { folder_id, .. } => folder_id,
    }
}

fn map_move_folder_write_error(error: EwsWriteError) -> MailOperationError {
    match error {
        EwsWriteError::NotDispatched(error) => error.into(),
        EwsWriteError::OutcomeUnknown => MailOperationError::FolderWriteOutcomeUnknown,
    }
}

pub(super) async fn move_folder_in_session(
    session: &EwsSession,
    request: FolderMoveRequest,
) -> Result<FolderReference, MailOperationError> {
    let request_document = serialize_move_folder_request(&request)?;
    let sequence = session.transport.sequence().await;
    let response = sequence
        .execute_xml_write(&request_document)
        .await
        .map_err(map_move_folder_write_error)?;
    confirm_move_folder_response(session, &response)
}

fn confirm_move_folder_response(
    session: &EwsSession,
    response: &[u8],
) -> Result<FolderReference, MailOperationError> {
    let parsed = parse_move_folder_response(response)
        .map_err(|_| MailOperationError::FolderWriteOutcomeUnknown)?;
    match confirm_move_folder(parsed) {
        Ok(folder_id) => Ok(FolderReference::new(
            session.profile.id().clone(),
            folder_id,
        )),
        Err(MoveConfirmationError::Rejected(code)) => Err(map_response_code(code).into()),
        Err(MoveConfirmationError::Unknown) => Err(MailOperationError::FolderWriteOutcomeUnknown),
    }
}

#[derive(Deserialize)]
struct MoveFolderSoapEnvelope {
    #[serde(rename = "Body")]
    body: MoveFolderSoapBody,
}

#[derive(Deserialize)]
#[serde(rename_all = "PascalCase")]
struct MoveFolderSoapBody {
    move_folder_response: MoveFolderSoapResponse,
}

#[derive(Deserialize)]
#[serde(rename_all = "PascalCase")]
struct MoveFolderSoapResponse {
    response_messages: MoveFolderSoapResponseMessages,
}

#[derive(Clone, Deserialize)]
struct MoveFolderSoapResponseMessages {
    #[serde(rename = "$value", default)]
    inner: Vec<MoveFolderSoapResponseMessage>,
}

#[derive(Clone, Deserialize)]
#[serde(rename_all = "PascalCase")]
struct MoveFolderSoapResponseMessage {
    #[serde(rename = "@ResponseClass")]
    response_class: String,
    response_code: Option<ResponseCode>,
    folders: Option<MoveFolderSoapFolders>,
}

impl MoveFolderSoapResponseMessage {
    fn folder_count(&self) -> usize {
        self.folders
            .as_ref()
            .map_or(0, |folders| folders.inner.len())
    }
}

#[derive(Clone, Deserialize)]
struct MoveFolderSoapFolders {
    #[serde(rename = "$value", default)]
    inner: Vec<MoveFolderSoapFolder>,
}

#[derive(Clone, Deserialize)]
enum MoveFolderSoapFolder {
    Folder(MoveFolderSoapRawFolder),
    CalendarFolder(MoveFolderSoapRawFolder),
    ContactsFolder(MoveFolderSoapRawFolder),
    SearchFolder(MoveFolderSoapRawFolder),
    TasksFolder(MoveFolderSoapRawFolder),
}

impl MoveFolderSoapFolder {
    fn folder_ids(&self) -> &[MoveFolderSoapFolderId] {
        match self {
            Self::Folder(folder)
            | Self::CalendarFolder(folder)
            | Self::ContactsFolder(folder)
            | Self::SearchFolder(folder)
            | Self::TasksFolder(folder) => &folder.folder_ids,
        }
    }
}

#[derive(Clone, Deserialize)]
#[serde(rename_all = "PascalCase")]
struct MoveFolderSoapRawFolder {
    #[serde(rename = "FolderId", default)]
    folder_ids: Vec<MoveFolderSoapFolderId>,
}

#[derive(Clone, Deserialize)]
struct MoveFolderSoapFolderId {
    #[serde(rename = "@Id")]
    id: Option<String>,
}

#[cfg(test)]
mod tests;
