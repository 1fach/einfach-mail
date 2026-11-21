mod cache;
mod email_html;
mod folder_hierarchy;
mod folder_management;
mod provider;
mod workflow;

pub use cache::{MailCache, MailCacheError, MailSyncState};
pub use email_html::{
    ExternalMessageLink, MessageBodyForDisplay, SanitizedEmailHtml, allowed_external_message_url,
    prepare_message_body_for_display,
};
pub use folder_hierarchy::{
    FolderHierarchyEntry, FolderHierarchyEntryKind, FolderHierarchySnapshot,
    FolderHierarchySnapshotError,
};
pub use folder_management::{
    FolderCreateRequest, FolderMoveRequest, FolderMutationOutcome, FolderRenameRequest,
};
pub use provider::{
    MailOperationError, MailProvider, MailSendProviderError, MarkFolderReadBreakdown,
    MarkFolderReadCounts, MarkFolderReadReport, MarkFolderReadStatus, MessageDeltaPageResponse,
    MessageDeltaRequest, MessageDeltaResponse,
};
pub use workflow::{
    FollowUpFlagUpdateOutcome, MailSendOutcome, MailSendResolutionError, MailSendWorkflowError,
    MailSyncProgress, MailSyncReport, MailWorkflow, MailWorkflowError, MarkFolderReadOutcome,
    MarkFolderReadReconciliation, MessageCopyOutcome, MessageMoveOutcome, OpenedMessage,
    ReadStateUpdateOutcome, WellKnownFolderMoveOutcome,
};
