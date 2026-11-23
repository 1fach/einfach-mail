//! Mail provider operations and errors used by application workflows.

use std::{
    future::{Future, ready},
    time::Duration,
};

use einfach_mail_domain::{
    AccountId, FolderId, FolderReference, FollowUpFlagStatus, JunkStatus, MailCapabilities,
    MailDraft, MailFolder, MailFolderKind, MailFolderKindResolution, MailForwardSourceText,
    MailForwardSubmission, MailReplyAllDraft, MailReplyDraft, MailReplySource, MessageBody,
    MessageDeltaLink, MessageDeltaPage, MessageId, ReadState,
};
use thiserror::Error;

use super::{FolderCreateRequest, FolderHierarchySnapshot, FolderMoveRequest, FolderRenameRequest};
use crate::AccountOperationError;

/// A user-safe category for a mail operation failure.
#[non_exhaustive]
#[derive(Clone, Copy, Debug, Eq, Error, PartialEq)]
pub enum MailOperationError {
    /// The requested account has no active provider session.
    #[error("sign-in is required")]
    SignInRequired,
    /// The requested resource belongs to a different connected account.
    #[error("the resource belongs to another account")]
    AccountMismatch,
    /// The provider denied access to the requested mail data.
    #[error("mail access was denied")]
    AccessDenied,
    /// The connected account does not support the requested mail operation.
    #[error("this account does not support that mail operation")]
    UnsupportedOperation,
    /// The service asked the application to wait before retrying.
    #[error("the mail service is throttling requests")]
    RateLimited {
        /// The advised delay, or `None` when the provider could not represent it.
        retry_after: Option<Duration>,
    },
    /// The message change may have reached the provider without exact confirmation.
    #[error("the message update outcome is unknown")]
    MessageUpdateOutcomeUnknown,
    /// A folder change may have reached the provider without exact confirmation.
    #[error("the folder change outcome is unknown")]
    FolderWriteOutcomeUnknown,
    /// The Linux credential service could not read or rotate a token.
    #[error("the Linux credential service is unavailable")]
    CredentialStoreUnavailable,
    /// The provider could not complete the network request.
    #[error("the mail service is unavailable")]
    ServiceUnavailable,
    /// The provider returned data that cannot be mapped to mail domain values.
    #[error("the mail service returned invalid data")]
    InvalidResponse,
    /// The provider cannot change this kind of mail item.
    #[error("the mail provider cannot change this kind of item")]
    UnsupportedItemKind,
    /// The provider may have moved a message but did not return exact confirmation.
    #[error("the message move outcome is unknown")]
    MoveOutcomeUnknown,
    /// The provider may have copied a message but did not return exact confirmation.
    #[error("the message copy outcome is unknown")]
    CopyOutcomeUnknown,
    /// The provider cannot rule out a read receipt for this unread message and sent nothing.
    #[error("moving this unread message could send a read receipt")]
    ReadReceiptRisk,
    /// The provider rejected the request because the message was changed or moved elsewhere
    /// after the application last read it.
    #[error("the message changed or is no longer in this folder")]
    MessageChanged,
    /// The response or traversal exceeded the provider's bounded work limits.
    #[error("the mail request exceeded its resource limits")]
    ResourceLimitExceeded,
}

/// A send failure classified by whether Graph could have accepted the message.
#[derive(Clone, Copy, Debug, Eq, Error, PartialEq)]
pub enum MailSendProviderError {
    /// The requested account has no usable provider session.
    #[error("sign-in is required")]
    SignInRequired,
    /// The requested account does not match the provider session.
    #[error("the message belongs to another account")]
    AccountMismatch,
    /// Microsoft denied delegated permission to send mail.
    #[error("Microsoft denied permission to send mail")]
    PermissionRequired,
    /// The connected account does not support sending mail.
    #[error("this account does not support sending mail")]
    UnsupportedOperation,
    /// Microsoft explicitly rejected the message request.
    #[error("Microsoft rejected the message")]
    Rejected,
    /// Microsoft throttled the send request.
    #[error("Microsoft is throttling message sends")]
    RateLimited {
        /// The advised delay, or `None` when Microsoft omitted a usable value.
        retry_after: Option<Duration>,
    },
    /// A local credential or provider setup failed before the send request.
    #[error("the mail service is unavailable")]
    ServiceUnavailable,
    /// The request may have reached Graph, but the app did not receive confirmation.
    #[error("the send outcome is unknown")]
    OutcomeUnknown,
}

impl From<AccountOperationError> for MailSendProviderError {
    fn from(error: AccountOperationError) -> Self {
        match error {
            AccountOperationError::AccessDenied => Self::PermissionRequired,
            AccountOperationError::UnsupportedOperation => Self::UnsupportedOperation,
            AccountOperationError::AccountMismatch => Self::AccountMismatch,
            AccountOperationError::AccountNotConnected
            | AccountOperationError::SavedAccountIdentityUnavailable
            | AccountOperationError::SignInExpired => Self::SignInRequired,
            AccountOperationError::AccessTokenRejected => Self::SignInRequired,
            AccountOperationError::CredentialStoreUnavailable
            | AccountOperationError::InvalidConnectionDetails
            | AccountOperationError::AutodiscoverFailed
            | AccountOperationError::ProfileUnavailable
            | AccountOperationError::ServiceUnavailable
            | AccountOperationError::SignInFailed
            | AccountOperationError::SignInCancelled
            | AccountOperationError::AccountAlreadyConnected
            | AccountOperationError::AccountOperationInProgress
            | AccountOperationError::AccountStateUnavailable => Self::ServiceUnavailable,
        }
    }
}

impl From<MailOperationError> for MailSendProviderError {
    /// Maps a failure from a read that precedes a send, where no send request has been
    /// dispatched. An outcome that is already unknown stays unknown.
    fn from(error: MailOperationError) -> Self {
        match error {
            MailOperationError::SignInRequired => Self::SignInRequired,
            MailOperationError::AccountMismatch => Self::AccountMismatch,
            MailOperationError::AccessDenied => Self::PermissionRequired,
            MailOperationError::UnsupportedOperation => Self::UnsupportedOperation,
            MailOperationError::RateLimited { retry_after } => Self::RateLimited { retry_after },
            MailOperationError::MessageUpdateOutcomeUnknown
            | MailOperationError::FolderWriteOutcomeUnknown
            | MailOperationError::MoveOutcomeUnknown
            | MailOperationError::CopyOutcomeUnknown => Self::OutcomeUnknown,
            MailOperationError::CredentialStoreUnavailable
            | MailOperationError::ServiceUnavailable
            | MailOperationError::InvalidResponse
            | MailOperationError::UnsupportedItemKind
            | MailOperationError::ReadReceiptRisk
            | MailOperationError::MessageChanged
            | MailOperationError::ResourceLimitExceeded => Self::ServiceUnavailable,
        }
    }
}

/// Selects the initial request or the opaque provider link to resume.
#[derive(Clone, Debug, Eq, PartialEq)]
pub enum MessageDeltaRequest {
    /// Starts the folder's unfiltered initial delta round.
    Initial,
    /// Resumes from the exact next or completed delta link stored for the folder.
    Continue(MessageDeltaLink),
}

/// One provider delta page and the number of bytes in its HTTP response body.
#[derive(Clone, Debug, Eq, PartialEq)]
pub struct MessageDeltaPageResponse {
    page: MessageDeltaPage,
    response_bytes: usize,
}

impl MessageDeltaPageResponse {
    /// Creates a page response with its received body size.
    #[must_use]
    pub fn new(page: MessageDeltaPage, response_bytes: usize) -> Self {
        Self {
            page,
            response_bytes,
        }
    }

    /// Returns the parsed page and its response size.
    #[must_use]
    pub fn into_parts(self) -> (MessageDeltaPage, usize) {
        (self.page, self.response_bytes)
    }
}

/// A message delta page or a provider-requested full resynchronization.
#[derive(Clone, Debug, Eq, PartialEq)]
pub enum MessageDeltaResponse {
    /// Contains a page and its received response-body size.
    Page(MessageDeltaPageResponse),
    /// Starts a replacement snapshot from this provider-issued opaque link.
    Reset(MessageDeltaLink),
}

/// Reports a provider's result for marking one folder read.
#[non_exhaustive]
#[derive(Clone, Copy, Debug, Eq, PartialEq)]
pub enum MarkFolderReadReport {
    /// The provider found no unread messages in the selected folder.
    NoUnread,
    /// The provider returned one status for the folder-wide operation.
    FolderLevel(MarkFolderReadStatus),
    /// The provider returned per-message counts for the unread set.
    Items(MarkFolderReadCounts),
}

/// Reports the status returned for one folder-wide mark-read operation.
#[non_exhaustive]
#[derive(Clone, Copy, Debug, Eq, PartialEq)]
pub enum MarkFolderReadStatus {
    /// The provider confirmed the folder-wide request.
    Confirmed,
    /// The provider explicitly reported that the request failed.
    Failed,
    /// The provider could not establish whether the request took effect.
    Uncertain,
}

/// Counts each outcome category for the provider's unread set.
#[derive(Clone, Copy, Debug, Eq, PartialEq)]
pub struct MarkFolderReadBreakdown {
    confirmed: usize,
    failed: usize,
    uncertain: usize,
    not_attempted: usize,
}

impl MarkFolderReadBreakdown {
    /// Creates a breakdown of confirmed, failed, uncertain, and unattempted messages.
    #[must_use]
    pub const fn new(
        confirmed: usize,
        failed: usize,
        uncertain: usize,
        not_attempted: usize,
    ) -> Self {
        Self {
            confirmed,
            failed,
            uncertain,
            not_attempted,
        }
    }
}

/// Counts the results for the provider's complete server-side unread set.
#[derive(Clone, Copy, Debug, Eq, PartialEq)]
pub struct MarkFolderReadCounts {
    total: usize,
    breakdown: MarkFolderReadBreakdown,
}

impl MarkFolderReadCounts {
    /// Creates counts whose outcome categories partition the complete unread set.
    ///
    /// # Errors
    ///
    /// Returns [`MailOperationError::InvalidResponse`] when `total` is zero, the outcome counts do
    /// not add to `total`, or their sum exceeds the supported integer range. An empty unread set
    /// must use [`MarkFolderReadReport::NoUnread`].
    pub fn try_new(
        total: usize,
        breakdown: MarkFolderReadBreakdown,
    ) -> Result<Self, MailOperationError> {
        let outcome_total = breakdown
            .confirmed
            .checked_add(breakdown.failed)
            .and_then(|count| count.checked_add(breakdown.uncertain))
            .and_then(|count| count.checked_add(breakdown.not_attempted));
        if total == 0 || outcome_total != Some(total) {
            return Err(MailOperationError::InvalidResponse);
        }
        Ok(Self { total, breakdown })
    }

    /// Returns the number of unread messages in the provider's result set.
    #[must_use]
    pub const fn total(self) -> usize {
        self.total
    }

    /// Returns the number of messages confirmed read by the provider.
    #[must_use]
    pub const fn confirmed(self) -> usize {
        self.breakdown.confirmed
    }

    /// Returns the number of messages explicitly rejected by the provider.
    #[must_use]
    pub const fn failed(self) -> usize {
        self.breakdown.failed
    }

    /// Returns the number of messages whose outcome could not be established.
    #[must_use]
    pub const fn uncertain(self) -> usize {
        self.breakdown.uncertain
    }

    /// Returns the number of unread messages for which the provider sent no write.
    #[must_use]
    pub const fn not_attempted(self) -> usize {
        self.breakdown.not_attempted
    }

    pub(crate) const fn is_complete_all_failed(self) -> bool {
        self.failed() == self.total
            && self.confirmed() == 0
            && self.uncertain() == 0
            && self.not_attempted() == 0
    }
}

/// Mail operations the application needs from a connected-account provider.
pub trait MailProvider: Send + Sync {
    /// Returns the mail actions that the provider supports for `account_id`.
    ///
    /// Workflows read this before they reserve a folder, commit a recovery marker, or call a
    /// write method, and they reject an action that the set lacks. The method has no default
    /// implementation, so each provider states its own set.
    ///
    /// # Errors
    ///
    /// Returns [`MailOperationError::SignInRequired`] when no valid session exists,
    /// [`MailOperationError::AccountMismatch`] when `account_id` is outside that session, or
    /// another provider error when the session cannot be read.
    fn mail_capabilities(
        &self,
        account_id: &AccountId,
    ) -> impl Future<Output = Result<MailCapabilities, MailOperationError>> + Send + '_;

    /// Lists the provider's folders for `account_id`.
    ///
    /// The returned list contains provider-independent folder values. The
    /// provider must reject an account ID that does not match its active
    /// session.
    ///
    /// # Errors
    ///
    /// Returns [`MailOperationError::SignInRequired`] when no valid session
    /// exists, [`MailOperationError::AccountMismatch`] when `account_id` is
    /// outside that session, or another error for access denial, throttling,
    /// invalid provider data, unavailable services, or exceeded work limits.
    fn list_folders(
        &self,
        account_id: &AccountId,
    ) -> impl Future<Output = Result<Vec<MailFolder>, MailOperationError>> + Send + '_;

    /// Reads the complete folder hierarchy for `account_id` as a provider-neutral snapshot.
    ///
    /// This read includes hidden folders and folders whose provider-specific type the application
    /// does not support. Implementations return only after the complete hierarchy has been read
    /// and validated.
    ///
    /// The default implementation fails closed. Providers must explicitly implement this read
    /// before folder management can be enabled for their accounts.
    ///
    /// # Errors
    ///
    /// Returns [`MailOperationError::UnsupportedOperation`] when the provider has not implemented
    /// a complete hierarchy read, [`MailOperationError::AccountMismatch`] when `account_id` is not
    /// the signed-in account, [`MailOperationError::InvalidResponse`] for malformed or incomplete
    /// hierarchy data, or another provider error when the read fails.
    fn fresh_folder_hierarchy(
        &self,
        _account_id: &AccountId,
    ) -> impl Future<Output = Result<FolderHierarchySnapshot, MailOperationError>> + Send + '_ {
        ready(Err(MailOperationError::UnsupportedOperation))
    }

    /// Creates one folder for `account_id` and returns the provider-confirmed folder reference.
    ///
    /// Implementations submit one request and return
    /// [`MailOperationError::FolderWriteOutcomeUnknown`] when the provider may have applied it
    /// without exact confirmation. They must not retry an uncertain request.
    ///
    /// The default implementation fails closed until a provider explicitly implements folder
    /// creation.
    ///
    /// # Errors
    ///
    /// Returns [`MailOperationError::UnsupportedOperation`] when folder creation is not
    /// implemented, [`MailOperationError::AccountMismatch`] when `account_id` does not match the
    /// provider session, [`MailOperationError::FolderWriteOutcomeUnknown`] without exact
    /// confirmation, or another provider error for a definitive refusal.
    fn create_folder(
        &self,
        _account_id: &AccountId,
        _request: FolderCreateRequest,
    ) -> impl Future<Output = Result<FolderReference, MailOperationError>> + Send + '_ {
        ready(Err(MailOperationError::UnsupportedOperation))
    }

    /// Renames one folder and returns the provider-confirmed folder reference.
    ///
    /// Implementations submit one request and return
    /// [`MailOperationError::FolderWriteOutcomeUnknown`] when the provider may have applied it
    /// without exact confirmation. They must not retry an uncertain request.
    ///
    /// The default implementation fails closed until a provider explicitly implements folder
    /// renaming. `expected_parent` comes from the target in the reservation-held second hierarchy
    /// snapshot; a root child uses that snapshot's `mailbox_root` reference.
    ///
    /// # Errors
    ///
    /// Returns [`MailOperationError::UnsupportedOperation`] when folder renaming is not
    /// implemented, [`MailOperationError::AccountMismatch`] when `account_id` or
    /// `expected_parent` does not match the provider session,
    /// [`MailOperationError::FolderWriteOutcomeUnknown`] without exact confirmation, or another
    /// provider error for a definitive refusal.
    fn rename_folder(
        &self,
        _account_id: &AccountId,
        _request: FolderRenameRequest,
        _expected_parent: FolderReference,
    ) -> impl Future<Output = Result<FolderReference, MailOperationError>> + Send + '_ {
        ready(Err(MailOperationError::UnsupportedOperation))
    }

    /// Moves one folder below another and returns the provider-confirmed destination reference.
    ///
    /// Implementations submit one request and return
    /// [`MailOperationError::FolderWriteOutcomeUnknown`] when the provider may have applied it
    /// without exact confirmation. They must not retry an uncertain request.
    ///
    /// The default implementation fails closed until a provider explicitly implements folder
    /// moves.
    ///
    /// # Errors
    ///
    /// Returns [`MailOperationError::UnsupportedOperation`] when folder moves are not implemented,
    /// [`MailOperationError::AccountMismatch`] when `account_id` does not match the provider
    /// session, [`MailOperationError::FolderWriteOutcomeUnknown`] without exact confirmation, or
    /// another provider error for a definitive refusal.
    fn move_folder(
        &self,
        _account_id: &AccountId,
        _request: FolderMoveRequest,
    ) -> impl Future<Output = Result<FolderReference, MailOperationError>> + Send + '_ {
        ready(Err(MailOperationError::UnsupportedOperation))
    }

    /// Loads one page of changes for `folder` or reports that its cursor expired.
    ///
    /// `request` is either the initial query or an opaque link returned by a
    /// previous page. The provider validates resumed links before it attaches
    /// the signed-in user's token.
    /// The provider returns a reset link only after validating the provider's
    /// reset response for this folder. A page includes its raw body size so the
    /// application can bound a multi-page sync attempt.
    ///
    /// # Errors
    ///
    /// Returns a user-safe provider error when the session, network, response,
    /// or resource limits prevent loading this page.
    fn message_delta_page(
        &self,
        folder: &FolderReference,
        request: MessageDeltaRequest,
    ) -> impl Future<Output = Result<MessageDeltaResponse, MailOperationError>> + Send + '_;

    /// Fetches a message body after the application confirms it is cached in `folder`.
    ///
    /// The returned content is untrusted and must be stored encrypted and
    /// sanitized before HTML is rendered.
    ///
    /// # Errors
    ///
    /// Returns a user-safe provider error when the session, network, response,
    /// or resource limits prevent loading the body.
    fn fetch_message_body<'a>(
        &'a self,
        folder: &'a FolderReference,
        message_id: &'a MessageId,
    ) -> impl Future<Output = Result<MessageBody, MailOperationError>> + Send + 'a;

    /// Sets one message's read state and returns the state confirmed by the provider.
    ///
    /// Implementations must return [`MailOperationError::MessageUpdateOutcomeUnknown`] when the
    /// provider may have applied the update without confirming the requested state.
    ///
    /// # Errors
    ///
    /// Returns [`MailOperationError::SignInRequired`] without a valid session,
    /// [`MailOperationError::AccountMismatch`] when `folder` belongs to another account,
    /// [`MailOperationError::MessageUpdateOutcomeUnknown`] without exact confirmation, or a
    /// provider error for access denial, throttling, or service failures.
    fn set_message_read_state(
        &self,
        folder: &FolderReference,
        message_id: &MessageId,
        requested: ReadState,
    ) -> impl Future<Output = Result<ReadState, MailOperationError>> + Send + '_;

    /// Marks all currently unread messages in the selected folder as read.
    ///
    /// The report describes the provider's response; the application keeps cached state unchanged
    /// until a complete folder delta sync reconciles it. Implementations must not retry a write
    /// whose outcome is uncertain.
    ///
    /// The default implementation reports that the provider does not support this operation.
    ///
    /// # Errors
    ///
    /// Returns [`MailOperationError::UnsupportedOperation`] when the provider has not implemented
    /// folder-wide mark-read, [`MailOperationError::ReadReceiptRisk`] when it refuses before any
    /// write because receipt behavior is unsafe, or another provider error for a pre-dispatch
    /// failure.
    fn mark_folder_read(
        &self,
        _folder: &FolderReference,
    ) -> impl Future<Output = Result<MarkFolderReadReport, MailOperationError>> + Send + '_ {
        ready(Err(MailOperationError::UnsupportedOperation))
    }

    /// Sets a message's follow-up flag and returns the status confirmed by the provider.
    ///
    /// Implementations must use the signed-in account and return
    /// [`MailOperationError::MessageUpdateOutcomeUnknown`] when the response
    /// does not confirm the requested status.
    ///
    /// # Errors
    ///
    /// Returns [`MailOperationError::SignInRequired`] without a valid session,
    /// [`MailOperationError::AccountMismatch`] when `folder` belongs to another account,
    /// [`MailOperationError::MessageUpdateOutcomeUnknown`] without exact confirmation, or a
    /// provider error for access, throttling, or service failures.
    fn set_message_follow_up_flag_status(
        &self,
        folder: &FolderReference,
        message_id: &MessageId,
        status: FollowUpFlagStatus,
    ) -> impl Future<Output = Result<FollowUpFlagStatus, MailOperationError>> + Send + '_;

    /// Moves one message from `source_folder` into `destination_folder` and returns its ID there.
    ///
    /// Implementations confirm the returned message ID and destination and do
    /// not retry a request whose outcome is uncertain. The returned ID equals
    /// `message_id` when the provider keeps IDs across a move and differs when
    /// the provider assigns a new one. A success always carries an ID.
    ///
    /// # Errors
    ///
    /// Returns [`MailOperationError::AccountMismatch`] when either folder is
    /// outside the signed-in account, [`MailOperationError::MoveOutcomeUnknown`]
    /// when the provider may have moved the message without exact confirmation,
    /// [`MailOperationError::ReadReceiptRisk`] when the provider sent nothing because the
    /// move could send a read receipt for an unread message,
    /// [`MailOperationError::MessageChanged`] when the message changed or left the source folder
    /// after the last sync, or another provider error when it rejects the request.
    fn move_message(
        &self,
        source_folder: &FolderReference,
        message_id: &MessageId,
        destination_folder: &FolderReference,
    ) -> impl Future<Output = Result<MessageId, MailOperationError>> + Send + '_;

    /// Copies one message to `destination_folder` and returns the confirmed destination ID.
    ///
    /// A successful result contains a non-empty ID different from `message_id`. Implementations
    /// validate the provider response against the requested destination and never replay a
    /// request whose outcome is uncertain.
    ///
    /// # Errors
    ///
    /// Returns [`MailOperationError::AccountMismatch`] when either folder is outside the signed-in
    /// account, [`MailOperationError::CopyOutcomeUnknown`] when the provider may have created a
    /// copy without exact confirmation, [`MailOperationError::UnsupportedOperation`] when the
    /// provider has not implemented Copy, or another provider error when it rejects the request.
    fn copy_message(
        &self,
        source_folder: &FolderReference,
        message_id: &MessageId,
        destination_folder: &FolderReference,
    ) -> impl Future<Output = Result<MessageId, MailOperationError>> + Send + '_;

    /// Sets junk status by moving the message to the already-resolved destination folder.
    ///
    /// Implementations return the ID confirmed at the destination and do not retry a request
    /// whose outcome is uncertain. `status` is provider-specific intent; Graph uses the resolved
    /// folder ID, while providers with a junk operation may use both values.
    ///
    /// # Errors
    ///
    /// Returns [`MailOperationError::UnsupportedOperation`] when the provider does not implement
    /// junk status, [`MailOperationError::AccountMismatch`] when the source belongs to another
    /// account, [`MailOperationError::ReadReceiptRisk`] or
    /// [`MailOperationError::MessageChanged`] when the provider refuses an unsafe or stale
    /// request, [`MailOperationError::MoveOutcomeUnknown`] when the provider may have moved the
    /// message without exact confirmation, or another provider error when it rejects the request.
    fn set_junk_status(
        &self,
        _source_folder: &FolderReference,
        _message_id: &MessageId,
        _status: JunkStatus,
        _destination_folder_id: &FolderId,
    ) -> impl Future<Output = Result<MessageId, MailOperationError>> + Send + '_ {
        ready(Err(MailOperationError::UnsupportedOperation))
    }

    /// Resolves a well-known folder for the signed-in account.
    ///
    /// Implementations use the provider's locale-independent folder identity and reject an
    /// account that does not match the active session. A returned reference has the same
    /// account ID as `account_id`.
    ///
    /// `Ok(None)` means that the provider confirmed the mailbox has no folder of this kind. An
    /// implementation returns it only on that confirmation: a lookup that is not implemented,
    /// that fails, or whose answer cannot be read is an error. Callers treat every error,
    /// [`MailOperationError::UnsupportedOperation`] included, as "the folder may exist" and
    /// refuse any action that depends on the answer.
    ///
    /// # Errors
    ///
    /// Returns [`MailOperationError::AccountMismatch`] when `account_id` is not the signed-in
    /// account, [`MailOperationError::UnsupportedOperation`] when the provider cannot look up
    /// this kind, or another provider error when the lookup fails or its answer is invalid.
    fn well_known_folder(
        &self,
        account_id: &AccountId,
        folder: MailFolderKind,
    ) -> impl Future<Output = Result<Option<FolderReference>, MailOperationError>> + Send + '_;

    /// Resolves which folder the mailbox of `account_id` uses for each [`MailFolderKind`].
    ///
    /// The result distinguishes assigned, confirmed-absent, and unresolved kinds. Implementations
    /// use the provider's locale-independent folder identity and reject an account that does not
    /// match the active session.
    ///
    /// The default implementation resolves nothing and returns
    /// [`MailOperationError::UnsupportedOperation`].
    ///
    /// # Errors
    ///
    /// Returns [`MailOperationError::UnsupportedOperation`] when the provider cannot resolve
    /// folder kinds, [`MailOperationError::AccountMismatch`] when `account_id` is not the
    /// signed-in account, or another provider error when the resolution fails as a whole.
    fn folder_kinds(
        &self,
        account_id: &AccountId,
    ) -> impl Future<Output = Result<MailFolderKindResolution, MailOperationError>> + Send + '_
    {
        let _ = account_id;
        ready(Err(MailOperationError::UnsupportedOperation))
    }

    /// Sends one plain-text message as the signed-in account.
    ///
    /// Implementations must submit exactly one request and return
    /// [`MailSendProviderError::OutcomeUnknown`] when Graph may have accepted
    /// the message without returning confirmation.
    ///
    /// # Errors
    ///
    /// Returns a definitive provider failure when the request was rejected,
    /// or an unknown outcome when acceptance cannot be established.
    fn send_mail(
        &self,
        account_id: &AccountId,
        draft: MailDraft,
    ) -> impl Future<Output = Result<(), MailSendProviderError>> + Send + '_;

    /// Replies to a message in the signed-in account using the source's reply recipients.
    ///
    /// Implementations must reject a source scoped to another account and must
    /// not retry a request with an unknown outcome.
    ///
    /// # Errors
    ///
    /// Returns [`MailSendProviderError::SignInRequired`] when no valid session
    /// exists, [`MailSendProviderError::AccountMismatch`] when either account
    /// does not own the source, [`MailSendProviderError::PermissionRequired`]
    /// when Microsoft denies `Mail.Send`, or [`MailSendProviderError::RateLimited`]
    /// when Microsoft throttles the request. Returns
    /// [`MailSendProviderError::Rejected`] when Graph confirms it did not accept
    /// the reply, [`MailSendProviderError::OutcomeUnknown`] when Graph may have
    /// accepted it without confirmation, or
    /// [`MailSendProviderError::ServiceUnavailable`] when local provider setup
    /// prevents the request.
    fn reply_to_message(
        &self,
        account_id: &AccountId,
        draft: MailReplyDraft,
    ) -> impl Future<Output = Result<(), MailSendProviderError>> + Send + '_;

    /// Reads a verified plain-text snapshot for a forward before any write marker is staged.
    ///
    /// The default fails closed. Implementations must reject unverified source identity or content
    /// and must not perform a write as part of this preflight.
    ///
    /// # Errors
    ///
    /// Returns [`MailOperationError::UnsupportedOperation`] until a provider implements the
    /// preflight, [`MailOperationError::AccountMismatch`] for another account, or another
    /// operation error when the source cannot be verified as plain text.
    fn read_forward_source_text(
        &self,
        _account_id: &AccountId,
        _source: &MailReplySource,
    ) -> impl Future<Output = Result<MailForwardSourceText, MailOperationError>> + Send + '_ {
        ready(Err(MailOperationError::UnsupportedOperation))
    }

    /// Creates one reply-all draft and returns its provider-issued ID.
    ///
    /// The default fails closed until the provider implements this operation.
    ///
    /// # Errors
    ///
    /// Returns [`MailSendProviderError::UnsupportedOperation`] until implemented,
    /// [`MailSendProviderError::AccountMismatch`] for another account, or a definitive or unknown
    /// send-provider error according to whether the draft may have been created.
    fn create_reply_all_draft(
        &self,
        _account_id: &AccountId,
        _draft: MailReplyAllDraft,
    ) -> impl Future<Output = Result<MessageId, MailSendProviderError>> + Send + '_ {
        ready(Err(MailSendProviderError::UnsupportedOperation))
    }

    /// Creates one forward draft and returns its provider-issued ID.
    ///
    /// The default fails closed until the provider implements this operation.
    ///
    /// # Errors
    ///
    /// Returns [`MailSendProviderError::UnsupportedOperation`] until implemented,
    /// [`MailSendProviderError::AccountMismatch`] for another account, or a definitive or unknown
    /// send-provider error according to whether the draft may have been created.
    fn create_forward_draft(
        &self,
        _account_id: &AccountId,
        _submission: MailForwardSubmission,
    ) -> impl Future<Output = Result<MessageId, MailSendProviderError>> + Send + '_ {
        ready(Err(MailSendProviderError::UnsupportedOperation))
    }

    /// Sends one previously created draft using its provider-issued ID.
    ///
    /// Implementations submit exactly one request and do not retry an uncertain outcome. The
    /// default fails closed until the provider implements draft sending.
    ///
    /// # Errors
    ///
    /// Returns [`MailSendProviderError::UnsupportedOperation`] until implemented,
    /// [`MailSendProviderError::AccountMismatch`] for another account, or a definitive or unknown
    /// send-provider error.
    fn send_draft(
        &self,
        _account_id: &AccountId,
        _draft_id: &MessageId,
    ) -> impl Future<Output = Result<(), MailSendProviderError>> + Send + '_ {
        ready(Err(MailSendProviderError::UnsupportedOperation))
    }
}

impl From<AccountOperationError> for MailOperationError {
    fn from(error: AccountOperationError) -> Self {
        match error {
            AccountOperationError::SignInExpired | AccountOperationError::AccessTokenRejected => {
                Self::SignInRequired
            }
            AccountOperationError::AccessDenied => Self::AccessDenied,
            AccountOperationError::UnsupportedOperation => Self::UnsupportedOperation,
            AccountOperationError::CredentialStoreUnavailable => Self::CredentialStoreUnavailable,
            _ => Self::ServiceUnavailable,
        }
    }
}

#[cfg(test)]
mod tests;
