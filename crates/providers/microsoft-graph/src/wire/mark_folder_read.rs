use std::collections::{HashMap, HashSet};

use huskarl::token::AccessToken;
use serde::{Deserialize, Serialize};

use crate::{
    error::GraphError,
    transport::{GraphAuthority, GraphPostJsonOperation, GraphReadOperation, GraphUrl},
};
use einfach_mail_application::{
    MarkFolderReadBreakdown, MarkFolderReadCounts, MarkFolderReadReport,
};
use einfach_mail_domain::{FolderReference, MessageId};

use super::{GraphApi, GraphMarkFolderReadResult, pagination::PageTraversal, shared::WireField};

const BATCH_MAX_SUBREQUESTS: usize = 20;

#[cfg(test)]
mod tests;

impl GraphApi {
    pub(crate) async fn mark_folder_read(
        &self,
        folder: &FolderReference,
        token: std::sync::Arc<AccessToken>,
    ) -> Result<GraphMarkFolderReadResult, GraphError> {
        let messages = self
            .collect_unread_messages(folder, std::sync::Arc::clone(&token))
            .await?;
        if messages.is_empty() {
            return Ok(GraphMarkFolderReadResult {
                report: MarkFolderReadReport::NoUnread,
                invalidate_access_token: false,
            });
        }
        self.mark_unread_messages(messages, token).await
    }

    async fn collect_unread_messages(
        &self,
        folder: &FolderReference,
        token: std::sync::Arc<AccessToken>,
    ) -> Result<Vec<UnreadMessage>, GraphError> {
        let mut traversal = PageTraversal::new(self, GraphReadOperation::UnreadMessages, token);
        let wire_messages = traversal
            .collect::<WireUnreadMessage, WireUnreadMessage>(
                self.authority
                    .folder_unread_messages_path(folder.folder_id().as_str())?,
                Ok,
            )
            .await?;
        validate_unread_messages(wire_messages)
    }

    async fn mark_unread_messages(
        &self,
        messages: Vec<UnreadMessage>,
        token: std::sync::Arc<AccessToken>,
    ) -> Result<GraphMarkFolderReadResult, GraphError> {
        let mut progress = FolderReadProgress::new(messages.len());
        let batch_url = self.authority.batch_path()?;
        for batch in messages.chunks(BATCH_MAX_SUBREQUESTS) {
            if !self
                .dispatch_folder_read_batch(batch, &token, &batch_url, &mut progress)
                .await?
            {
                break;
            }
        }
        progress.into_report()
    }

    async fn dispatch_folder_read_batch(
        &self,
        batch: &[UnreadMessage],
        token: &std::sync::Arc<AccessToken>,
        batch_url: &GraphUrl,
        progress: &mut FolderReadProgress,
    ) -> Result<bool, GraphError> {
        let (body, request_ids) = folder_read_batch_body(&self.authority, batch)?;
        let response = self
            .transport
            .post_json(
                GraphPostJsonOperation::FolderReadBatch,
                batch_url.clone(),
                std::sync::Arc::clone(token),
                body,
            )
            .await;
        match response {
            Ok(response) => Ok(progress.record_response(&response, &request_ids)),
            Err(GraphError::FolderReadBatchOutcomeUnknown) => {
                progress.record_uncertain(batch.len());
                Ok(false)
            }
            Err(GraphError::FolderReadBatchOutcomeUnknownInvalidateAccessToken) => {
                progress.invalidate_access_token = true;
                progress.record_uncertain(batch.len());
                Ok(false)
            }
            Err(error) if progress.attempted == 0 => Err(error),
            Err(_) => Ok(false),
        }
    }
}

#[derive(Deserialize)]
#[serde(rename_all = "camelCase")]
struct WireUnreadMessage {
    id: String,
    #[serde(default)]
    is_read_receipt_requested: WireField<serde_json::Value>,
}

struct UnreadMessage {
    id: MessageId,
}

fn validate_unread_messages(
    wire_messages: Vec<WireUnreadMessage>,
) -> Result<Vec<UnreadMessage>, GraphError> {
    let mut seen_ids = HashSet::with_capacity(wire_messages.len());
    wire_messages
        .into_iter()
        .map(|wire_message| {
            let id = MessageId::try_from(wire_message.id).map_err(|_| GraphError::InvalidRecord)?;
            if !seen_ids.insert(id.as_str().to_owned()) {
                return Err(GraphError::InvalidResponse);
            }
            if !matches!(
                wire_message.is_read_receipt_requested,
                WireField::Value(serde_json::Value::Bool(false))
            ) {
                return Err(GraphError::ReadReceiptRisk);
            }
            Ok(UnreadMessage { id })
        })
        .collect()
}

struct FolderReadProgress {
    total: usize,
    confirmed: usize,
    failed: usize,
    uncertain: usize,
    attempted: usize,
    invalidate_access_token: bool,
}

impl FolderReadProgress {
    fn new(total: usize) -> Self {
        Self {
            total,
            confirmed: 0,
            failed: 0,
            uncertain: 0,
            attempted: 0,
            invalidate_access_token: false,
        }
    }

    fn record_response(&mut self, body: &[u8], request_ids: &[String]) -> bool {
        let outcomes = match folder_read_batch_outcomes(body, request_ids) {
            Ok(outcomes) => outcomes,
            Err(_) => {
                self.record_uncertain(request_ids.len());
                return false;
            }
        };
        self.record_outcomes(&outcomes);
        self.failed == 0 && self.uncertain == 0
    }

    fn record_outcomes(&mut self, outcomes: &[(String, FolderReadItemOutcome)]) {
        self.attempted += outcomes.len();
        for (_, outcome) in outcomes {
            match outcome {
                FolderReadItemOutcome::Confirmed => self.confirmed += 1,
                FolderReadItemOutcome::Failed => self.failed += 1,
                FolderReadItemOutcome::Uncertain => self.uncertain += 1,
            }
        }
    }

    fn record_uncertain(&mut self, count: usize) {
        self.attempted += count;
        self.uncertain += count;
    }

    fn into_report(self) -> Result<GraphMarkFolderReadResult, GraphError> {
        let not_attempted = self
            .total
            .checked_sub(self.attempted)
            .ok_or(GraphError::InvalidRecord)?;
        let counts = MarkFolderReadCounts::try_new(
            self.total,
            MarkFolderReadBreakdown::new(
                self.confirmed,
                self.failed,
                self.uncertain,
                not_attempted,
            ),
        )
        .map_err(|_| GraphError::InvalidRecord)?;
        Ok(GraphMarkFolderReadResult {
            report: MarkFolderReadReport::Items(counts),
            invalidate_access_token: self.invalidate_access_token,
        })
    }
}

#[derive(Serialize)]
struct FolderReadBatchRequest {
    requests: Vec<FolderReadBatchSubrequest>,
}

#[derive(Serialize)]
struct FolderReadBatchSubrequest {
    id: String,
    method: &'static str,
    url: String,
    headers: FolderReadBatchHeaders,
    body: FolderReadPatch,
}

#[derive(Serialize)]
struct FolderReadBatchHeaders {
    #[serde(rename = "Content-Type")]
    content_type: &'static str,
}

#[derive(Serialize)]
#[serde(rename_all = "camelCase")]
struct FolderReadPatch {
    is_read: bool,
}

fn folder_read_batch_body(
    authority: &GraphAuthority,
    messages: &[UnreadMessage],
) -> Result<(Vec<u8>, Vec<String>), GraphError> {
    let requests = messages
        .iter()
        .enumerate()
        .map(|(index, message)| make_folder_read_subrequest(authority, index, message))
        .collect::<Result<Vec<_>, GraphError>>()?;
    let request_ids = requests.iter().map(|request| request.id.clone()).collect();
    let body = serde_json::to_vec(&FolderReadBatchRequest { requests })
        .map_err(|_| GraphError::InvalidRecord)?;
    Ok((body, request_ids))
}

fn make_folder_read_subrequest(
    authority: &GraphAuthority,
    index: usize,
    message: &UnreadMessage,
) -> Result<FolderReadBatchSubrequest, GraphError> {
    Ok(FolderReadBatchSubrequest {
        id: (index + 1).to_string(),
        method: "PATCH",
        url: authority.message_batch_update_path(message.id.as_str())?,
        headers: FolderReadBatchHeaders {
            content_type: "application/json",
        },
        body: FolderReadPatch { is_read: true },
    })
}

#[derive(Deserialize)]
struct WireFolderReadBatchResponse {
    responses: Vec<WireFolderReadSubresponse>,
}

#[derive(Deserialize)]
struct WireFolderReadSubresponse {
    id: String,
    status: u16,
    body: Option<serde_json::Value>,
}

#[derive(Clone, Copy, Debug, Eq, PartialEq)]
pub(super) enum FolderReadItemOutcome {
    Confirmed,
    Failed,
    Uncertain,
}

pub(super) fn folder_read_batch_outcomes(
    response_body: &[u8],
    request_ids: &[String],
) -> Result<Vec<(String, FolderReadItemOutcome)>, GraphError> {
    let response = serde_json::from_slice::<WireFolderReadBatchResponse>(response_body)
        .map_err(|_| GraphError::InvalidResponse)?;
    let mut subresponses = validate_folder_read_response_set(response, request_ids)?;
    request_ids
        .iter()
        .map(|request_id| {
            let subresponse = subresponses
                .remove(request_id)
                .ok_or(GraphError::InvalidResponse)?;
            Ok((
                request_id.clone(),
                classify_folder_read_subresponse(subresponse),
            ))
        })
        .collect()
}

fn validate_folder_read_response_set(
    response: WireFolderReadBatchResponse,
    request_ids: &[String],
) -> Result<HashMap<String, WireFolderReadSubresponse>, GraphError> {
    if response.responses.len() != request_ids.len() {
        return Err(GraphError::InvalidResponse);
    }
    let mut subresponses = HashMap::with_capacity(response.responses.len());
    for subresponse in response.responses {
        if !request_ids.contains(&subresponse.id)
            || subresponses
                .insert(subresponse.id.clone(), subresponse)
                .is_some()
        {
            return Err(GraphError::InvalidResponse);
        }
    }
    Ok(subresponses)
}

fn classify_folder_read_subresponse(
    subresponse: WireFolderReadSubresponse,
) -> FolderReadItemOutcome {
    match subresponse.status {
        200 if subresponse
            .body
            .as_ref()
            .and_then(|body| body.get("isRead"))
            .and_then(serde_json::Value::as_bool)
            == Some(true) =>
        {
            FolderReadItemOutcome::Confirmed
        }
        400..=499 => FolderReadItemOutcome::Failed,
        _ => FolderReadItemOutcome::Uncertain,
    }
}
