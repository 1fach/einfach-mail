use einfach_mail_domain::{
    FolderId, MailFolderKind, MailFolderKindResolution, MailFolderKindStatus,
};
use ews::{
    BaseFolderId, BaseShape, Folder, FolderShape, ResponseClass,
    get_folder::{GetFolder, GetFolderResponseMessage},
    response::ResponseCode,
};

use super::map_response_code;
use crate::error::EwsError;

/// Pairs each requested distinguished folder ID with its kind, in request order.
///
/// `archive` is missing from Microsoft's `DistinguishedFolderId` list. Thunderbird's EWS client
/// requests it because it returns the mailbox's archive folder.
const DISTINGUISHED_FOLDER_KINDS: [(&str, MailFolderKind); 6] = [
    ("inbox", MailFolderKind::Inbox),
    ("deleteditems", MailFolderKind::DeletedItems),
    ("drafts", MailFolderKind::Drafts),
    ("sentitems", MailFolderKind::SentItems),
    ("junkemail", MailFolderKind::JunkEmail),
    ("archive", MailFolderKind::Archive),
];

pub(super) fn folder_kinds_request() -> GetFolder {
    GetFolder {
        folder_shape: FolderShape {
            base_shape: BaseShape::IdOnly,
        },
        folder_ids: DISTINGUISHED_FOLDER_KINDS
            .iter()
            .map(|(distinguished_id, _)| BaseFolderId::new_distinguished(*distinguished_id))
            .collect(),
    }
}

/// Maps the response messages of [`folder_kinds_request`] to folder kinds by request order.
///
/// A non-Inbox kind whose response is `ErrorFolderNotFound` or `ErrorSchemaValidation` is absent.
/// Another per-ID error leaves only that kind unresolved. Inbox must be present in every mailbox.
pub(super) fn map_folder_kinds(
    responses: Vec<ResponseClass<GetFolderResponseMessage>>,
) -> Result<MailFolderKindResolution, EwsError> {
    if responses.len() != DISTINGUISHED_FOLDER_KINDS.len() {
        return Err(EwsError::InvalidResponse);
    }

    let mut resolution = MailFolderKindResolution::new();
    for ((_, kind), response) in DISTINGUISHED_FOLDER_KINDS.into_iter().zip(responses) {
        match resolve_folder_kind(kind, response)? {
            MailFolderKindStatus::Assigned(folder_id) => {
                resolution.assign(kind, folder_id);
            }
            MailFolderKindStatus::Absent => resolution.confirm_absent(kind),
            MailFolderKindStatus::Unresolved => {}
        }
    }
    Ok(resolution)
}

fn resolve_folder_kind(
    kind: MailFolderKind,
    response: ResponseClass<GetFolderResponseMessage>,
) -> Result<MailFolderKindStatus, EwsError> {
    match response {
        ResponseClass::Success(message) | ResponseClass::Warning(message) => {
            resolved_folder_id(message).map(MailFolderKindStatus::Assigned)
        }
        ResponseClass::Error(error)
            if matches!(
                error.response_code,
                ResponseCode::ErrorFolderNotFound | ResponseCode::ErrorSchemaValidation
            ) =>
        {
            if kind == MailFolderKind::Inbox {
                Err(EwsError::InvalidResponse)
            } else {
                Ok(MailFolderKindStatus::Absent)
            }
        }
        ResponseClass::Error(_) => Ok(MailFolderKindStatus::Unresolved),
    }
}

/// Returns the folder that the response of [`folder_kinds_request`] names for `kind`.
///
/// `None` means that the server answered `ErrorFolderNotFound` or `ErrorSchemaValidation` for
/// that kind. It is never the result of a folder that another kind already claimed. Every
/// response must be valid, so a failure on any kind fails the lookup.
pub(super) fn map_well_known_folder(
    responses: Vec<ResponseClass<GetFolderResponseMessage>>,
    kind: MailFolderKind,
) -> Result<Option<FolderId>, EwsError> {
    resolve_each_kind(responses)?
        .into_iter()
        .find_map(|(resolved_kind, folder_id)| (resolved_kind == kind).then_some(folder_id))
        .ok_or(EwsError::InvalidResponse)
}

/// Pairs each requested kind with the folder its response names, or `None` when it is absent.
fn resolve_each_kind(
    responses: Vec<ResponseClass<GetFolderResponseMessage>>,
) -> Result<Vec<(MailFolderKind, Option<FolderId>)>, EwsError> {
    if responses.len() != DISTINGUISHED_FOLDER_KINDS.len() {
        return Err(EwsError::InvalidResponse);
    }
    DISTINGUISHED_FOLDER_KINDS
        .into_iter()
        .zip(responses)
        .map(|((_, kind), response)| Ok((kind, resolved_response(response)?)))
        .collect()
}

fn resolved_response(
    response: ResponseClass<GetFolderResponseMessage>,
) -> Result<Option<FolderId>, EwsError> {
    match response {
        ResponseClass::Success(message) | ResponseClass::Warning(message) => {
            resolved_folder_id(message).map(Some)
        }
        ResponseClass::Error(error)
            if matches!(
                error.response_code,
                ResponseCode::ErrorFolderNotFound | ResponseCode::ErrorSchemaValidation
            ) =>
        {
            Ok(None)
        }
        ResponseClass::Error(error) => Err(map_response_code(error.response_code)),
    }
}

fn resolved_folder_id(message: GetFolderResponseMessage) -> Result<FolderId, EwsError> {
    let mut folders = message.folders.inner.into_iter();
    let (Some(Folder::Folder { folder_id, .. }), None) = (folders.next(), folders.next()) else {
        return Err(EwsError::InvalidResponse);
    };
    let folder_id = folder_id.ok_or(EwsError::InvalidResponse)?;
    FolderId::try_from(folder_id.id).map_err(|_| EwsError::InvalidResponse)
}

#[cfg(test)]
mod tests;
