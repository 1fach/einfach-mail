use std::sync::Arc;

use huskarl::token::AccessToken;
use serde::{Deserialize, Serialize};

use crate::{error::GraphError, transport::GraphPostJsonOperation};
use einfach_mail_application::FolderMoveRequest;
use einfach_mail_domain::{AccountId, FolderId, FolderReference};

use super::GraphApi;

pub(crate) struct GraphFolderMoveResult {
    pub(crate) outcome: Result<FolderReference, GraphError>,
    pub(crate) invalidate_access_token: bool,
}

impl GraphApi {
    pub(crate) async fn move_folder(
        &self,
        account_id: &AccountId,
        request: &FolderMoveRequest,
        token: Arc<AccessToken>,
    ) -> Result<GraphFolderMoveResult, GraphError> {
        let url = self
            .authority
            .folder_move_path(request.folder().folder_id().as_str())?;
        let request_body = serde_json::to_vec(&WireFolderMoveRequest {
            destination_id: request.destination().folder_id().as_str(),
        })
        .map_err(|_| GraphError::InvalidResponse)?;
        let response = self
            .transport
            .post_json(GraphPostJsonOperation::FolderMove, url, token, request_body)
            .await;
        Ok(folder_move_result(
            account_id,
            request.destination().folder_id().as_str(),
            response,
        ))
    }
}

#[derive(Serialize)]
#[serde(rename_all = "camelCase")]
struct WireFolderMoveRequest<'folder_id> {
    destination_id: &'folder_id str,
}

#[derive(Deserialize)]
#[serde(rename_all = "camelCase")]
struct WireFolderMoveResponse {
    id: String,
    parent_folder_id: String,
}

fn folder_move_result(
    account_id: &AccountId,
    destination_folder_id: &str,
    response: Result<Vec<u8>, GraphError>,
) -> GraphFolderMoveResult {
    let invalidate_access_token = matches!(
        &response,
        Err(GraphError::AccessTokenRejected | GraphError::AccessDenied)
    );
    let outcome = match response {
        Err(GraphError::AccessTokenRejected | GraphError::AccessDenied) => {
            Err(GraphError::FolderWriteOutcomeUnknown)
        }
        Err(error) => Err(error),
        Ok(response_body) => {
            parse_folder_move_response(account_id, destination_folder_id, &response_body)
        }
    };
    GraphFolderMoveResult {
        outcome,
        invalidate_access_token,
    }
}

fn parse_folder_move_response(
    account_id: &AccountId,
    destination_folder_id: &str,
    response_body: &[u8],
) -> Result<FolderReference, GraphError> {
    let folder = serde_json::from_slice::<WireFolderMoveResponse>(response_body)
        .map_err(|_| GraphError::FolderWriteOutcomeUnknown)?;
    let parent_folder_id = FolderId::try_from(folder.parent_folder_id)
        .map_err(|_| GraphError::FolderWriteOutcomeUnknown)?;
    if parent_folder_id.as_str() != destination_folder_id {
        return Err(GraphError::FolderWriteOutcomeUnknown);
    }
    let folder_id =
        FolderId::try_from(folder.id).map_err(|_| GraphError::FolderWriteOutcomeUnknown)?;
    Ok(FolderReference::new(account_id.clone(), folder_id))
}
