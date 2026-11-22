use einfach_mail_application::{FolderCreateRequest, MailOperationError};
use einfach_mail_domain::{FolderId, FolderReference};
use ews::{
    BaseFolderId, Folder, FolderResponseMessage, ResponseClass, create_folder::CreateFolder,
    response::ResponseCode,
};
use quick_xml::de::from_reader;
use serde::{Deserialize, de::IgnoredAny};

use super::map_response_code;
use crate::{
    error::EwsError,
    provider::session::EwsSession,
    transport::{EwsSoapResponse, EwsWriteError, parse_soap_response, serialize_soap_request},
};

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
