use std::sync::Arc;

use huskarl::token::AccessToken;
use serde::{Deserialize, Serialize};

use crate::{
    error::GraphError,
    transport::{GraphPatchOperation, GraphUrl},
};
use einfach_mail_application::FolderRenameRequest;
use einfach_mail_domain::{AccountId, FolderId, FolderReference};

use super::GraphApi;

pub(crate) struct GraphFolderRenameResult {
    pub(crate) outcome: Result<FolderReference, GraphError>,
    pub(crate) invalidate_access_token: bool,
}

struct FolderRenameExpectation<'a> {
    account_id: &'a AccountId,
    display_name: &'a str,
    parent_folder_id: &'a str,
}

impl<'a> FolderRenameExpectation<'a> {
    fn new(
        account_id: &'a AccountId,
        request: &'a FolderRenameRequest,
        expected_parent: &'a FolderReference,
    ) -> Self {
        Self {
            account_id,
            display_name: request.display_name().as_str(),
            parent_folder_id: expected_parent.folder_id().as_str(),
        }
    }
}

impl GraphApi {
    pub(crate) async fn rename_folder(
        &self,
        account_id: &AccountId,
        request: &FolderRenameRequest,
        expected_parent: &FolderReference,
        token: Arc<AccessToken>,
    ) -> Result<GraphFolderRenameResult, GraphError> {
        let expectation = FolderRenameExpectation::new(account_id, request, expected_parent);
        let (url, request_body) = self.prepare_folder_rename_request(request)?;
        let response = self
            .transport
            .patch_json(GraphPatchOperation::FolderRename, url, token, request_body)
            .await;
        Ok(folder_rename_result(&expectation, response))
    }

    fn prepare_folder_rename_request(
        &self,
        request: &FolderRenameRequest,
    ) -> Result<(GraphUrl, Arc<[u8]>), GraphError> {
        let url = self
            .authority
            .folder_rename_path(request.folder().folder_id().as_str())?;
        let request_body = serde_json::to_vec(&WireFolderRenameRequest {
            display_name: request.display_name().as_str(),
        })
        .map(Arc::from)
        .map_err(|_| GraphError::InvalidResponse)?;
        Ok((url, request_body))
    }
}

#[derive(Serialize)]
#[serde(rename_all = "camelCase")]
struct WireFolderRenameRequest<'name> {
    display_name: &'name str,
}

#[derive(Deserialize)]
#[serde(rename_all = "camelCase")]
struct WireFolderRenameResponse {
    id: String,
    display_name: String,
    parent_folder_id: String,
}

fn folder_rename_result(
    expectation: &FolderRenameExpectation<'_>,
    response: Result<Vec<u8>, GraphError>,
) -> GraphFolderRenameResult {
    let invalidate_access_token = matches!(
        &response,
        Err(GraphError::AccessTokenRejected | GraphError::AccessDenied)
    );
    let outcome = match response {
        Err(GraphError::AccessTokenRejected | GraphError::AccessDenied) => {
            Err(GraphError::FolderWriteOutcomeUnknown)
        }
        Err(error) => Err(error),
        Ok(response_body) => parse_folder_rename_response(expectation, &response_body),
    };
    GraphFolderRenameResult {
        outcome,
        invalidate_access_token,
    }
}

fn parse_folder_rename_response(
    expectation: &FolderRenameExpectation<'_>,
    response_body: &[u8],
) -> Result<FolderReference, GraphError> {
    let folder = serde_json::from_slice::<WireFolderRenameResponse>(response_body)
        .map_err(|_| GraphError::FolderWriteOutcomeUnknown)?;
    let parent_folder_id = FolderId::try_from(folder.parent_folder_id)
        .map_err(|_| GraphError::FolderWriteOutcomeUnknown)?;
    if folder.display_name != expectation.display_name
        || parent_folder_id.as_str() != expectation.parent_folder_id
    {
        return Err(GraphError::FolderWriteOutcomeUnknown);
    }
    let folder_id =
        FolderId::try_from(folder.id).map_err(|_| GraphError::FolderWriteOutcomeUnknown)?;
    Ok(FolderReference::new(
        expectation.account_id.clone(),
        folder_id,
    ))
}
