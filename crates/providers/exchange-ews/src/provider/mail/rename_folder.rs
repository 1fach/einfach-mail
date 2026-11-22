use einfach_mail_application::{FolderRenameRequest, MailOperationError};
use einfach_mail_domain::{FolderId, FolderReference};
use ews::{
    BaseFolderId, Folder, PathToElement, ResponseClass,
    response::ResponseCode,
    update_folder::{
        FolderChange, FolderChanges, UpdateFolder, UpdateFolderResponseMessage, Updates,
    },
};
use quick_xml::{NsReader, de::from_reader, events::Event, name::ResolveResult};
use serde::Deserialize;

use super::map_response_code;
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
const EWS_TYPES_NAMESPACE: &[u8] = b"http://schemas.microsoft.com/exchange/services/2006/types";
const SOAP_ENVELOPE_PATH: &[&[u8]] = &[b"Envelope"];
const SOAP_BODY_PATH: &[&[u8]] = &[b"Envelope", b"Body"];
const UPDATE_FOLDER_RESPONSE_PATH: &[&[u8]] = &[b"Envelope", b"Body", b"UpdateFolderResponse"];
const RESPONSE_MESSAGES_PATH: &[&[u8]] = &[
    b"Envelope",
    b"Body",
    b"UpdateFolderResponse",
    b"ResponseMessages",
];
const RESPONSE_MESSAGE_PATH: &[&[u8]] = &[
    b"Envelope",
    b"Body",
    b"UpdateFolderResponse",
    b"ResponseMessages",
    b"UpdateFolderResponseMessage",
];
const RESPONSE_FOLDERS_PATH: &[&[u8]] = &[
    b"Envelope",
    b"Body",
    b"UpdateFolderResponse",
    b"ResponseMessages",
    b"UpdateFolderResponseMessage",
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
enum RenameConfirmationError {
    Rejected(ResponseCode),
    Unknown,
}

struct ParsedRenameFolderResponse {
    response: EwsSoapResponse<UpdateFolderResponseMessage>,
    raw_messages: Vec<RenameFolderSoapResponseMessage>,
}

fn serialize_rename_folder_request(request: &FolderRenameRequest) -> Result<Vec<u8>, EwsError> {
    let folder = Folder::Folder {
        folder_id: None,
        parent_folder_id: None,
        folder_class: None,
        display_name: Some(request.display_name().as_str().to_owned()),
        total_count: None,
        child_folder_count: None,
        extended_property: None,
        unread_count: None,
    };
    serialize_soap_request(UpdateFolder {
        folder_changes: FolderChanges {
            folder_change: FolderChange {
                folder_id: BaseFolderId::new_folder(request.folder().folder_id().as_str()),
                updates: Updates::SetFolderField {
                    field_URI: PathToElement::FieldURI {
                        field_URI: "folder:DisplayName".to_owned(),
                    },
                    folder,
                },
            },
        },
    })
}

fn parse_rename_folder_response(document: &[u8]) -> Result<ParsedRenameFolderResponse, EwsError> {
    let response = parse_soap_response::<UpdateFolder>(document)?;
    validate_rename_folder_response_namespaces(document)?;
    let envelope: RenameFolderSoapEnvelope =
        from_reader(document).map_err(|_| EwsError::InvalidResponse)?;
    let raw_messages = envelope.body.update_folder_response.response_messages.inner;
    if response.messages.len() != raw_messages.len() {
        return Err(EwsError::InvalidResponse);
    }
    Ok(ParsedRenameFolderResponse {
        response,
        raw_messages,
    })
}

fn validate_rename_folder_response_namespaces(document: &[u8]) -> Result<(), EwsError> {
    let mut reader = NsReader::from_reader(document);
    let mut path = Vec::new();
    loop {
        let (namespace, event) = reader
            .read_resolved_event()
            .map_err(|_| EwsError::InvalidResponse)?;
        match event {
            Event::Start(element) => {
                let name = element.local_name();
                require_rename_folder_namespace(&path, name.as_ref(), namespace)?;
                path.push(name.as_ref().to_vec());
            }
            Event::Empty(element) => {
                require_rename_folder_namespace(&path, element.local_name().as_ref(), namespace)?
            }
            Event::End(_) => {
                path.pop().ok_or(EwsError::InvalidResponse)?;
            }
            Event::Eof => {
                return path
                    .is_empty()
                    .then_some(())
                    .ok_or(EwsError::InvalidResponse);
            }
            _ => {}
        }
    }
}

fn require_rename_folder_namespace(
    path: &[Vec<u8>],
    local_name: &[u8],
    namespace: ResolveResult<'_>,
) -> Result<(), EwsError> {
    let expected = expected_rename_folder_namespace(path, local_name);
    if let Some(expected) = expected {
        if !matches!(namespace, ResolveResult::Bound(value) if value.as_ref() == expected) {
            return Err(EwsError::InvalidResponse);
        }
    }
    Ok(())
}

fn expected_rename_folder_namespace(path: &[Vec<u8>], local_name: &[u8]) -> Option<&'static [u8]> {
    let is_soap = (path.is_empty() && local_name == b"Envelope")
        || (local_name == b"Body" && path_is(path, SOAP_ENVELOPE_PATH));
    if is_soap {
        return Some(SOAP_NAMESPACE);
    }

    let is_messages = match local_name {
        b"UpdateFolderResponse" => path_is(path, SOAP_BODY_PATH),
        b"ResponseMessages" => path_is(path, UPDATE_FOLDER_RESPONSE_PATH),
        b"UpdateFolderResponseMessage" => path_is(path, RESPONSE_MESSAGES_PATH),
        b"ResponseCode" | b"Folders" => path_is(path, RESPONSE_MESSAGE_PATH),
        _ => false,
    };
    if is_messages {
        return Some(EWS_MESSAGES_NAMESPACE);
    }

    let in_folder_variant = path.len() >= RESPONSE_FOLDERS_PATH.len() + 1
        && path_is(&path[..RESPONSE_FOLDERS_PATH.len()], RESPONSE_FOLDERS_PATH)
        && FOLDER_VARIANTS.contains(&path[RESPONSE_FOLDERS_PATH.len()].as_slice());
    let folder_variant =
        path_is(path, RESPONSE_FOLDERS_PATH) && FOLDER_VARIANTS.contains(&local_name);
    let folder_identity = in_folder_variant && local_name == b"FolderId";
    let parent_identity = in_folder_variant
        && local_name == b"FolderId"
        && path.last().is_some_and(|part| part == b"ParentFolderId");
    let parent_field = in_folder_variant && local_name == b"ParentFolderId";
    (folder_variant || folder_identity || parent_identity || parent_field)
        .then_some(EWS_TYPES_NAMESPACE)
}

fn path_is(path: &[Vec<u8>], expected: &[&[u8]]) -> bool {
    path.len() == expected.len()
        && path
            .iter()
            .zip(expected)
            .all(|(actual, expected)| actual.as_slice() == *expected)
}

fn confirm_rename_folder(
    parsed: ParsedRenameFolderResponse,
) -> Result<FolderId, RenameConfirmationError> {
    let (Ok([response]), [raw_message]) = (
        <[_; 1]>::try_from(parsed.response.messages),
        parsed.raw_messages.as_slice(),
    ) else {
        return Err(RenameConfirmationError::Unknown);
    };

    match (
        response,
        raw_message.response_class.as_str(),
        raw_message.response_code,
    ) {
        (ResponseClass::Success(message), "Success", Some(ResponseCode::NoError)) => {
            confirm_renamed_folder(message, raw_message)
        }
        (ResponseClass::Error(error), "Error", Some(code))
            if code != ResponseCode::NoError
                && error.response_code == code
                && raw_message.folder_count() == 0 =>
        {
            Err(RenameConfirmationError::Rejected(code))
        }
        _ => Err(RenameConfirmationError::Unknown),
    }
}

fn confirm_renamed_folder(
    message: UpdateFolderResponseMessage,
    raw_message: &RenameFolderSoapResponseMessage,
) -> Result<FolderId, RenameConfirmationError> {
    let Ok([folder]) = <[_; 1]>::try_from(message.folders.inner) else {
        return Err(RenameConfirmationError::Unknown);
    };
    if raw_message.folder_count() != 1 {
        return Err(RenameConfirmationError::Unknown);
    }
    let Some(folder_id) = typed_folder_id(folder) else {
        return Err(RenameConfirmationError::Unknown);
    };
    let [raw_folder] = raw_message
        .folders
        .as_ref()
        .map(|folders| folders.inner.as_slice())
        .unwrap_or_default()
    else {
        return Err(RenameConfirmationError::Unknown);
    };
    let [raw_folder_id] = raw_folder.folder_ids() else {
        return Err(RenameConfirmationError::Unknown);
    };
    let Some(raw_id) = raw_folder_id.id.as_deref() else {
        return Err(RenameConfirmationError::Unknown);
    };
    if raw_id.is_empty() || folder_id.id != raw_id {
        return Err(RenameConfirmationError::Unknown);
    }
    FolderId::try_from(folder_id.id).map_err(|_| RenameConfirmationError::Unknown)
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

fn map_rename_write_error(error: EwsStateWriteError) -> MailOperationError {
    match error {
        EwsStateWriteError::NotDispatched(error) => error.into(),
        EwsStateWriteError::OutcomeUnknown => MailOperationError::FolderWriteOutcomeUnknown,
        EwsStateWriteError::Throttled(throttle) => MailOperationError::RateLimited {
            retry_after: throttle.retry_after(),
        },
    }
}

pub(super) async fn rename_folder_in_session(
    session: &EwsSession,
    request: FolderRenameRequest,
) -> Result<FolderReference, MailOperationError> {
    let request_document = serialize_rename_folder_request(&request)?;
    let sequence = session.transport.sequence().await;
    let response = sequence
        .execute_xml_state_write(&request_document)
        .await
        .map_err(map_rename_write_error)?;
    let parsed = parse_rename_folder_response(&response)
        .map_err(|_| MailOperationError::FolderWriteOutcomeUnknown)?;
    match confirm_rename_folder(parsed) {
        Ok(folder_id) => Ok(FolderReference::new(
            session.profile.id().clone(),
            folder_id,
        )),
        Err(RenameConfirmationError::Rejected(code)) => Err(map_response_code(code).into()),
        Err(RenameConfirmationError::Unknown) => Err(MailOperationError::FolderWriteOutcomeUnknown),
    }
}

#[derive(Deserialize)]
struct RenameFolderSoapEnvelope {
    #[serde(rename = "Body")]
    body: RenameFolderSoapBody,
}

#[derive(Deserialize)]
#[serde(rename_all = "PascalCase")]
struct RenameFolderSoapBody {
    update_folder_response: RenameFolderSoapResponse,
}

#[derive(Deserialize)]
#[serde(rename_all = "PascalCase")]
struct RenameFolderSoapResponse {
    response_messages: RenameFolderSoapResponseMessages,
}

#[derive(Clone, Deserialize)]
struct RenameFolderSoapResponseMessages {
    #[serde(rename = "$value", default)]
    inner: Vec<RenameFolderSoapResponseMessage>,
}

#[derive(Clone, Deserialize)]
struct RenameFolderSoapResponseMessage {
    #[serde(rename = "@ResponseClass")]
    response_class: String,
    response_code: Option<ResponseCode>,
    folders: Option<RenameFolderSoapFolders>,
}

impl RenameFolderSoapResponseMessage {
    fn folder_count(&self) -> usize {
        self.folders
            .as_ref()
            .map_or(0, |folders| folders.inner.len())
    }
}

#[derive(Clone, Deserialize)]
struct RenameFolderSoapFolders {
    #[serde(rename = "$value", default)]
    inner: Vec<RenameFolderSoapFolder>,
}

#[derive(Clone, Deserialize)]
enum RenameFolderSoapFolder {
    Folder(RenameFolderSoapRawFolder),
    CalendarFolder(RenameFolderSoapRawFolder),
    ContactsFolder(RenameFolderSoapRawFolder),
    SearchFolder(RenameFolderSoapRawFolder),
    TasksFolder(RenameFolderSoapRawFolder),
}

impl RenameFolderSoapFolder {
    fn folder_ids(&self) -> &[RenameFolderSoapFolderId] {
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
struct RenameFolderSoapRawFolder {
    #[serde(rename = "FolderId", default)]
    folder_ids: Vec<RenameFolderSoapFolderId>,
}

#[derive(Clone, Deserialize)]
struct RenameFolderSoapFolderId {
    #[serde(rename = "@Id")]
    id: Option<String>,
}

#[cfg(test)]
mod tests;
