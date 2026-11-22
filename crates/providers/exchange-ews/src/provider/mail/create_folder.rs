use einfach_mail_application::{FolderCreateRequest, MailOperationError};
use einfach_mail_domain::{FolderId, FolderReference};
use ews::{
    BaseFolderId, Folder, FolderResponseMessage, ResponseClass, create_folder::CreateFolder,
    response::ResponseCode,
};
use quick_xml::{NsReader, de::from_reader, events::Event, name::ResolveResult};
use serde::{Deserialize, de::IgnoredAny};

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
const CREATE_FOLDER_RESPONSE_PATH: &[&[u8]] = &[b"Envelope", b"Body", b"CreateFolderResponse"];
const RESPONSE_MESSAGES_PATH: &[&[u8]] = &[
    b"Envelope",
    b"Body",
    b"CreateFolderResponse",
    b"ResponseMessages",
];
const RESPONSE_MESSAGE_PATH: &[&[u8]] = &[
    b"Envelope",
    b"Body",
    b"CreateFolderResponse",
    b"ResponseMessages",
    b"CreateFolderResponseMessage",
];
const RESPONSE_FOLDERS_PATH: &[&[u8]] = &[
    b"Envelope",
    b"Body",
    b"CreateFolderResponse",
    b"ResponseMessages",
    b"CreateFolderResponseMessage",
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
enum CreateConfirmationError {
    Rejected(ResponseCode),
    Unknown,
}

struct ParsedCreateFolderResponse {
    response: EwsSoapResponse<FolderResponseMessage>,
    raw_messages: Vec<CreateFolderSoapResponseMessage>,
}

fn serialize_create_folder_request(request: &FolderCreateRequest) -> Result<Vec<u8>, EwsError> {
    let parent_folder_id = request.parent().map_or_else(
        || BaseFolderId::new_distinguished("msgfolderroot"),
        |parent| BaseFolderId::new_folder(parent.folder_id().as_str()),
    );
    let folder = Folder::Folder {
        folder_id: None,
        parent_folder_id: None,
        folder_class: Some("IPF.Note".to_owned()),
        display_name: Some(request.display_name().as_str().to_owned()),
        total_count: None,
        child_folder_count: None,
        extended_property: None,
        unread_count: None,
    };
    serialize_soap_request(CreateFolder {
        parent_folder_id,
        folders: vec![folder],
    })
}

fn parse_create_folder_response(document: &[u8]) -> Result<ParsedCreateFolderResponse, EwsError> {
    let response = parse_soap_response::<CreateFolder>(document)?;
    validate_create_folder_response_namespaces(document)?;
    let envelope: CreateFolderSoapEnvelope =
        from_reader(document).map_err(|_| EwsError::InvalidResponse)?;
    let raw_messages = envelope.body.create_folder_response.response_messages.inner;
    if response.messages.len() != raw_messages.len() {
        return Err(EwsError::InvalidResponse);
    }
    Ok(ParsedCreateFolderResponse {
        response,
        raw_messages,
    })
}

fn validate_create_folder_response_namespaces(document: &[u8]) -> Result<(), EwsError> {
    let mut reader = NsReader::from_reader(document);
    let mut path = Vec::new();
    loop {
        if read_create_folder_namespace_event(&mut reader, &mut path)? {
            return path
                .is_empty()
                .then_some(())
                .ok_or(EwsError::InvalidResponse);
        }
    }
}

fn read_create_folder_namespace_event(
    reader: &mut NsReader<&[u8]>,
    path: &mut Vec<Vec<u8>>,
) -> Result<bool, EwsError> {
    let (namespace, event) = reader
        .read_resolved_event()
        .map_err(|_| EwsError::InvalidResponse)?;
    process_create_folder_namespace_event(path, namespace, event)
}

fn process_create_folder_namespace_event(
    path: &mut Vec<Vec<u8>>,
    namespace: ResolveResult<'_>,
    event: Event<'_>,
) -> Result<bool, EwsError> {
    match event {
        Event::Start(element) => {
            push_create_folder_element(path, element.local_name().as_ref(), namespace)?
        }
        Event::Empty(element) => validate_create_folder_element_namespace(
            path,
            element.local_name().as_ref(),
            namespace,
        )?,
        Event::End(_) => path.pop().ok_or(EwsError::InvalidResponse).map(|_| ())?,
        Event::Eof => return Ok(true),
        _ => {}
    }
    Ok(false)
}

fn push_create_folder_element(
    path: &mut Vec<Vec<u8>>,
    local_name: &[u8],
    namespace: ResolveResult<'_>,
) -> Result<(), EwsError> {
    validate_create_folder_element_namespace(path, local_name, namespace)?;
    path.push(local_name.to_vec());
    Ok(())
}

fn validate_create_folder_element_namespace(
    path: &[Vec<u8>],
    local_name: &[u8],
    namespace: ResolveResult<'_>,
) -> Result<(), EwsError> {
    if let Some(expected) = expected_create_folder_namespace(path, local_name) {
        require_create_folder_namespace(namespace, expected)?;
    }
    Ok(())
}

fn expected_create_folder_namespace(path: &[Vec<u8>], local_name: &[u8]) -> Option<&'static [u8]> {
    expected_soap_namespace(path, local_name)
        .or_else(|| expected_ews_messages_namespace(path, local_name))
        .or_else(|| expected_ews_types_namespace(path, local_name))
}

fn expected_soap_namespace(path: &[Vec<u8>], local_name: &[u8]) -> Option<&'static [u8]> {
    ((path.is_empty() && local_name == b"Envelope")
        || (local_name == b"Body" && path_is(path, SOAP_ENVELOPE_PATH)))
    .then_some(SOAP_NAMESPACE)
}

fn expected_ews_messages_namespace(path: &[Vec<u8>], local_name: &[u8]) -> Option<&'static [u8]> {
    let expected = match local_name {
        b"CreateFolderResponse" => path_is(path, SOAP_BODY_PATH),
        b"ResponseMessages" => path_is(path, CREATE_FOLDER_RESPONSE_PATH),
        b"CreateFolderResponseMessage" => path_is(path, RESPONSE_MESSAGES_PATH),
        b"ResponseCode" | b"Folders" => path_is(path, RESPONSE_MESSAGE_PATH),
        _ => false,
    };
    expected.then_some(EWS_MESSAGES_NAMESPACE)
}

fn expected_ews_types_namespace(path: &[Vec<u8>], local_name: &[u8]) -> Option<&'static [u8]> {
    let is_folder_variant =
        path_is(path, RESPONSE_FOLDERS_PATH) && FOLDER_VARIANTS.contains(&local_name);
    let is_folder_field = is_create_folder_variant_path(path)
        && matches!(local_name, b"FolderId" | b"ParentFolderId" | b"FolderClass");
    let is_nested_parent_id = local_name == b"FolderId" && is_nested_parent_folder_id_path(path);
    (is_folder_variant || is_folder_field || is_nested_parent_id).then_some(EWS_TYPES_NAMESPACE)
}

fn is_create_folder_variant_path(path: &[Vec<u8>]) -> bool {
    let Some(variant) = path.last() else {
        return false;
    };
    path.len() == RESPONSE_FOLDERS_PATH.len() + 1
        && path_is(&path[..RESPONSE_FOLDERS_PATH.len()], RESPONSE_FOLDERS_PATH)
        && FOLDER_VARIANTS.contains(&variant.as_slice())
}

fn is_nested_parent_folder_id_path(path: &[Vec<u8>]) -> bool {
    path.len() == RESPONSE_FOLDERS_PATH.len() + 2
        && path_is(&path[..RESPONSE_FOLDERS_PATH.len()], RESPONSE_FOLDERS_PATH)
        && FOLDER_VARIANTS.contains(&path[RESPONSE_FOLDERS_PATH.len()].as_slice())
        && path.last().is_some_and(|name| name == b"ParentFolderId")
}

fn path_is(path: &[Vec<u8>], expected: &[&[u8]]) -> bool {
    path.len() == expected.len()
        && path
            .iter()
            .zip(expected)
            .all(|(actual, expected)| actual.as_slice() == *expected)
}

fn require_create_folder_namespace(
    namespace: ResolveResult<'_>,
    expected: &[u8],
) -> Result<(), EwsError> {
    matches!(namespace, ResolveResult::Bound(value) if value.as_ref() == expected)
        .then_some(())
        .ok_or(EwsError::InvalidResponse)
}

fn confirm_create_folder(
    parsed: ParsedCreateFolderResponse,
    requested_parent: Option<&FolderReference>,
) -> Result<FolderId, CreateConfirmationError> {
    let (Ok([response]), [raw_message]) = (
        <[_; 1]>::try_from(parsed.response.messages),
        parsed.raw_messages.as_slice(),
    ) else {
        return Err(CreateConfirmationError::Unknown);
    };
    classify_create_response(response, raw_message, requested_parent)
}

fn classify_create_response(
    response: ResponseClass<FolderResponseMessage>,
    raw_message: &CreateFolderSoapResponseMessage,
    requested_parent: Option<&FolderReference>,
) -> Result<FolderId, CreateConfirmationError> {
    match (
        response,
        raw_message.response_class.as_str(),
        raw_message.response_code,
    ) {
        (ResponseClass::Success(message), "Success", Some(ResponseCode::NoError)) => {
            confirm_created_folder(message, raw_message, requested_parent)
        }
        (ResponseClass::Error(error), "Error", Some(code))
            if is_definitive_create_rejection(
                code,
                error.response_code,
                raw_message.folder_count(),
            ) =>
        {
            Err(CreateConfirmationError::Rejected(code))
        }
        _ => Err(CreateConfirmationError::Unknown),
    }
}

fn is_definitive_create_rejection(
    response_code: ResponseCode,
    error_code: ResponseCode,
    returned_folder_count: usize,
) -> bool {
    response_code != ResponseCode::NoError
        && error_code == response_code
        && returned_folder_count == 0
        && !is_throttled_response_code(response_code)
}

fn confirm_created_folder(
    message: FolderResponseMessage,
    raw_message: &CreateFolderSoapResponseMessage,
    requested_parent: Option<&FolderReference>,
) -> Result<FolderId, CreateConfirmationError> {
    let Ok(
        [
            Folder::Folder {
                folder_id: Some(folder_id),
                parent_folder_id,
                folder_class,
                ..
            },
        ],
    ) = <[_; 1]>::try_from(message.folders.inner)
    else {
        return Err(CreateConfirmationError::Unknown);
    };
    if raw_message.folder_count() != 1
        || !folder_class_matches(folder_class.as_deref())
        || !returned_parent_matches(parent_folder_id.as_ref(), requested_parent)
    {
        return Err(CreateConfirmationError::Unknown);
    }
    FolderId::try_from(folder_id.id).map_err(|_| CreateConfirmationError::Unknown)
}

fn folder_class_matches(folder_class: Option<&str>) -> bool {
    folder_class.is_none_or(|class| class == "IPF.Note")
}

fn returned_parent_matches(
    returned_parent: Option<&ews::FolderId>,
    requested_parent: Option<&FolderReference>,
) -> bool {
    match (returned_parent, requested_parent) {
        (None, _) => true,
        (Some(returned), Some(requested)) => returned.id == requested.folder_id().as_str(),
        (Some(_), None) => false,
    }
}

fn is_throttled_response_code(code: ResponseCode) -> bool {
    matches!(
        code,
        ResponseCode::ErrorServerBusy | ResponseCode::ErrorInternalServerError
    )
}

fn map_unconfirmed_create(error: EwsWriteError) -> MailOperationError {
    match error {
        EwsWriteError::NotDispatched(error) => error.into(),
        EwsWriteError::OutcomeUnknown => MailOperationError::FolderWriteOutcomeUnknown,
    }
}

pub(super) async fn create_folder_in_session(
    session: &EwsSession,
    request: FolderCreateRequest,
) -> Result<FolderReference, MailOperationError> {
    let request_document = serialize_create_folder_request(&request)?;
    let sequence = session.transport.sequence().await;
    let response = sequence
        .execute_xml_write(&request_document)
        .await
        .map_err(map_unconfirmed_create)?;
    let parsed = parse_create_folder_response(&response)
        .map_err(|_| MailOperationError::FolderWriteOutcomeUnknown)?;
    match confirm_create_folder(parsed, request.parent()) {
        Ok(folder_id) => Ok(FolderReference::new(
            session.profile.id().clone(),
            folder_id,
        )),
        Err(CreateConfirmationError::Rejected(code)) => Err(map_response_code(code).into()),
        Err(CreateConfirmationError::Unknown) => Err(MailOperationError::FolderWriteOutcomeUnknown),
    }
}

#[derive(Deserialize)]
struct CreateFolderSoapEnvelope {
    #[serde(rename = "Body")]
    body: CreateFolderSoapBody,
}

#[derive(Deserialize)]
#[serde(rename_all = "PascalCase")]
struct CreateFolderSoapBody {
    create_folder_response: CreateFolderSoapResponse,
}

#[derive(Deserialize)]
#[serde(rename_all = "PascalCase")]
struct CreateFolderSoapResponse {
    response_messages: CreateFolderSoapResponseMessages,
}

#[derive(Deserialize)]
struct CreateFolderSoapResponseMessages {
    #[serde(rename = "$value", default)]
    inner: Vec<CreateFolderSoapResponseMessage>,
}

#[derive(Deserialize)]
#[serde(rename_all = "PascalCase")]
struct CreateFolderSoapResponseMessage {
    #[serde(rename = "@ResponseClass")]
    response_class: String,
    response_code: Option<ResponseCode>,
    folders: Option<CreateFolderSoapFolders>,
}

impl CreateFolderSoapResponseMessage {
    fn folder_count(&self) -> usize {
        self.folders
            .as_ref()
            .map_or(0, |folders| folders.inner.len())
    }
}

#[derive(Deserialize)]
struct CreateFolderSoapFolders {
    #[serde(rename = "$value", default)]
    inner: Vec<IgnoredAny>,
}

#[cfg(test)]
mod tests;
