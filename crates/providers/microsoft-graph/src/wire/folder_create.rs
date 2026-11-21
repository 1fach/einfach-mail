use std::sync::Arc;

use huskarl::token::AccessToken;
use serde::{Deserialize, Serialize};

use crate::{error::GraphError, transport::GraphPostJsonOperation};
use einfach_mail_application::FolderCreateRequest;
use einfach_mail_domain::{AccountId, FolderId, FolderReference};

use super::GraphApi;

pub(crate) struct GraphFolderCreateResult {
    pub(crate) outcome: Result<FolderReference, GraphError>,
    pub(crate) invalidate_access_token: bool,
}

impl GraphApi {
    pub(crate) async fn create_folder(
        &self,
        account_id: &AccountId,
        request: &FolderCreateRequest,
        token: Arc<AccessToken>,
    ) -> Result<GraphFolderCreateResult, GraphError> {
        let display_name = request.display_name().as_str();
        let (operation, url, parent_folder_id) = match request.parent() {
            None => (
                GraphPostJsonOperation::FolderCreateRoot,
                self.authority.folder_create_root_path()?,
                None,
            ),
            Some(parent) => (
                GraphPostJsonOperation::FolderCreateChild,
                self.authority
                    .folder_create_child_path(parent.folder_id().as_str())?,
                Some(parent.folder_id().as_str()),
            ),
        };
        let request_body = serde_json::to_vec(&WireFolderCreateRequest { display_name })
            .map_err(|_| GraphError::InvalidResponse)?;
        let response = self
            .transport
            .post_json(operation, url, token, request_body)
            .await;
        Ok(folder_create_result(
            account_id,
            display_name,
            parent_folder_id,
            response,
        ))
    }
}

#[derive(Serialize)]
#[serde(rename_all = "camelCase")]
struct WireFolderCreateRequest<'name> {
    display_name: &'name str,
}

#[derive(Deserialize)]
#[serde(rename_all = "camelCase")]
struct WireFolderCreateResponse {
    id: String,
    display_name: String,
    parent_folder_id: Option<String>,
}

fn folder_create_result(
    account_id: &AccountId,
    expected_display_name: &str,
    expected_parent_folder_id: Option<&str>,
    response: Result<Vec<u8>, GraphError>,
) -> GraphFolderCreateResult {
    match response {
        Err(GraphError::FolderCreateOutcomeUnknownInvalidateAccessToken) => {
            GraphFolderCreateResult {
                outcome: Err(GraphError::FolderWriteOutcomeUnknown),
                invalidate_access_token: true,
            }
        }
        Err(error) => GraphFolderCreateResult {
            outcome: Err(error),
            invalidate_access_token: false,
        },
        Ok(response_body) => GraphFolderCreateResult {
            outcome: parse_folder_create_response(
                account_id,
                expected_display_name,
                expected_parent_folder_id,
                &response_body,
            ),
            invalidate_access_token: false,
        },
    }
}

fn parse_folder_create_response(
    account_id: &AccountId,
    expected_display_name: &str,
    expected_parent_folder_id: Option<&str>,
    response_body: &[u8],
) -> Result<FolderReference, GraphError> {
    let folder = serde_json::from_slice::<WireFolderCreateResponse>(response_body)
        .map_err(|_| GraphError::FolderWriteOutcomeUnknown)?;
    if folder.display_name != expected_display_name {
        return Err(GraphError::FolderWriteOutcomeUnknown);
    }
    if let Some(expected_parent_folder_id) = expected_parent_folder_id
        && folder.parent_folder_id.as_deref() != Some(expected_parent_folder_id)
    {
        return Err(GraphError::FolderWriteOutcomeUnknown);
    }
    let folder_id =
        FolderId::try_from(folder.id).map_err(|_| GraphError::FolderWriteOutcomeUnknown)?;
    Ok(FolderReference::new(account_id.clone(), folder_id))
}
