//! Message drafts and body-free metadata for send attempts.

use std::{fmt, str::FromStr, time::SystemTime};

use addr_spec::AddrSpec;
use thiserror::Error;
use uuid::Uuid;

use super::FolderReference;
use crate::{AccountId, MessageId};

/// A syntactically valid, single recipient address.
#[derive(Clone, Eq, Hash, PartialEq)]
pub struct MailRecipient(Box<str>);

impl MailRecipient {
    /// Returns the validated recipient address.
    #[must_use]
    pub fn as_str(&self) -> &str {
        &self.0
    }
}

impl FromStr for MailRecipient {
    type Err = InvalidMailRecipient;

    /// Parses one bare address, allowing surrounding whitespace.
    ///
    /// # Errors
    ///
    /// Returns [`InvalidMailRecipient`] when the value is not one strict
    /// RFC 5322 address without display-name syntax.
    fn from_str(value: &str) -> Result<Self, Self::Err> {
        let value = value.trim();
        let address = value
            .parse::<AddrSpec>()
            .map_err(|_| InvalidMailRecipient)?;
        Ok(Self(address.to_string().into()))
    }
}

impl fmt::Debug for MailRecipient {
    fn fmt(&self, formatter: &mut fmt::Formatter<'_>) -> fmt::Result {
        formatter.write_str("MailRecipient(<redacted>)")
    }
}

/// The recipient is not one strict bare mail address.
#[derive(Clone, Copy, Debug, Error, Eq, PartialEq)]
#[error("recipient must be one valid bare mail address")]
#[must_use]
pub struct InvalidMailRecipient;

/// A non-empty, single-line mail subject.
#[derive(Clone, Eq, Hash, PartialEq)]
pub struct MailSubject(Box<str>);

impl MailSubject {
    /// Returns the validated subject text.
    #[must_use]
    pub fn as_str(&self) -> &str {
        &self.0
    }
}

impl FromStr for MailSubject {
    type Err = InvalidMailSubject;

    /// Parses a subject after trimming surrounding whitespace.
    ///
    /// # Errors
    ///
    /// Returns [`InvalidMailSubject::Empty`] for an empty value or
    /// [`InvalidMailSubject::Multiline`] when it contains a line break.
    fn from_str(value: &str) -> Result<Self, Self::Err> {
        let value = value.trim();
        if value.is_empty() {
            return Err(InvalidMailSubject::Empty);
        }
        if value.contains(['\r', '\n']) {
            return Err(InvalidMailSubject::Multiline);
        }
        Ok(Self(value.into()))
    }
}

impl fmt::Debug for MailSubject {
    fn fmt(&self, formatter: &mut fmt::Formatter<'_>) -> fmt::Result {
        formatter.write_str("MailSubject(<redacted>)")
    }
}

/// A subject value that cannot be sent as a single mail header line.
#[derive(Clone, Copy, Debug, Error, Eq, PartialEq)]
#[must_use]
pub enum InvalidMailSubject {
    /// The subject is empty after trimming surrounding whitespace.
    #[error("the message subject is empty")]
    Empty,
    /// The subject contains a line break.
    #[error("the message subject contains a line break")]
    Multiline,
}

/// A plain-text value used in a reply or forward draft.
#[derive(Clone, Eq, PartialEq)]
pub struct PlainTextBody(Box<str>);

impl PlainTextBody {
    /// Stores one plain-text body without interpreting it as markup.
    #[must_use]
    pub fn new(body: String) -> Self {
        Self(body.into_boxed_str())
    }

    /// Returns the plain-text content.
    #[must_use]
    pub fn as_str(&self) -> &str {
        &self.0
    }
}

impl fmt::Debug for PlainTextBody {
    fn fmt(&self, formatter: &mut fmt::Formatter<'_>) -> fmt::Result {
        formatter.write_str("PlainTextBody(<redacted>)")
    }
}

/// A non-empty list of individually validated mail recipients.
#[derive(Clone, Eq, PartialEq)]
pub struct MailRecipients(Box<[MailRecipient]>);

impl MailRecipients {
    /// Creates a recipient list from one or more validated addresses.
    ///
    /// # Errors
    ///
    /// Returns [`InvalidMailRecipients::Empty`] when `recipients` contains no addresses.
    pub fn try_new(recipients: Vec<MailRecipient>) -> Result<Self, InvalidMailRecipients> {
        if recipients.is_empty() {
            return Err(InvalidMailRecipients::Empty);
        }
        Ok(Self(recipients.into_boxed_slice()))
    }

    /// Returns the validated recipient addresses in their original order.
    #[must_use]
    pub fn as_slice(&self) -> &[MailRecipient] {
        &self.0
    }
}

impl fmt::Debug for MailRecipients {
    fn fmt(&self, formatter: &mut fmt::Formatter<'_>) -> fmt::Result {
        formatter.write_str("MailRecipients(<redacted>)")
    }
}

/// The recipient list is invalid for a forward operation.
#[derive(Clone, Copy, Debug, Error, Eq, PartialEq)]
#[error("a forward needs at least one recipient")]
#[must_use]
pub enum InvalidMailRecipients {
    /// The list contains no recipients.
    Empty,
}

/// The account-scoped cached message that determines a reply's recipients.
#[derive(Clone, Eq, PartialEq)]
pub struct MailReplySource {
    folder: FolderReference,
    message_id: MessageId,
}

impl MailReplySource {
    /// Creates a source reference from its cached folder and message IDs.
    #[must_use]
    pub fn new(folder: FolderReference, message_id: MessageId) -> Self {
        Self { folder, message_id }
    }

    /// Returns the account that owns the source message.
    #[must_use]
    pub fn account_id(&self) -> &AccountId {
        self.folder.account_id()
    }

    /// Returns the cached folder containing the source message.
    #[must_use]
    pub fn folder(&self) -> &FolderReference {
        &self.folder
    }

    /// Returns the provider-issued ID of the source message.
    #[must_use]
    pub fn message_id(&self) -> &MessageId {
        &self.message_id
    }
}

impl fmt::Debug for MailReplySource {
    fn fmt(&self, formatter: &mut fmt::Formatter<'_>) -> fmt::Result {
        formatter.write_str("MailReplySource(<redacted>)")
    }
}

/// An in-memory plain-text reply draft for a cached message.
#[derive(Eq, PartialEq)]
pub struct MailReplyDraft {
    source: MailReplySource,
    body: Box<str>,
}

impl MailReplyDraft {
    /// Creates a reply draft with the source message and plain-text body.
    #[must_use]
    pub fn new(source: MailReplySource, body: String) -> Self {
        Self {
            source,
            body: body.into_boxed_str(),
        }
    }

    /// Returns the source whose reply recipients Graph will use.
    #[must_use]
    pub fn source(&self) -> &MailReplySource {
        &self.source
    }

    /// Returns the plain-text reply body.
    #[must_use]
    pub fn body(&self) -> &str {
        &self.body
    }

    /// Creates the body-free operation marker saved before submission.
    #[must_use]
    pub fn pending_send(
        &self,
        operation_id: MailSendOperationId,
        source_subject: Option<&str>,
        created_at: SystemTime,
    ) -> PendingMailSend {
        PendingMailSend::for_reply(
            self.source.clone(),
            operation_id,
            source_subject.map(Into::into),
            created_at,
        )
    }
}

impl fmt::Debug for MailReplyDraft {
    fn fmt(&self, formatter: &mut fmt::Formatter<'_>) -> fmt::Result {
        formatter
            .debug_struct("MailReplyDraft")
            .field("source", &"<redacted>")
            .field("body", &"<redacted>")
            .finish()
    }
}

/// An in-memory plain-text reply-all draft for a cached message.
#[derive(Eq, PartialEq)]
pub struct MailReplyAllDraft {
    source: MailReplySource,
    body: PlainTextBody,
}

impl MailReplyAllDraft {
    /// Creates a reply-all draft with the source message and plain-text body.
    #[must_use]
    pub fn new(source: MailReplySource, body: PlainTextBody) -> Self {
        Self { source, body }
    }

    /// Returns the source whose recipients the provider will select.
    #[must_use]
    pub fn source(&self) -> &MailReplySource {
        &self.source
    }

    /// Returns the plain-text reply body.
    #[must_use]
    pub fn body(&self) -> &PlainTextBody {
        &self.body
    }

    /// Creates body-free metadata for the reply-all operation.
    #[must_use]
    pub fn pending_send(
        &self,
        operation_id: MailSendOperationId,
        source_subject: Option<&str>,
        created_at: SystemTime,
    ) -> PendingMailSend {
        PendingMailSend::for_reply_all(
            self.source.clone(),
            operation_id,
            source_subject.map(Into::into),
            created_at,
        )
    }
}

impl fmt::Debug for MailReplyAllDraft {
    fn fmt(&self, formatter: &mut fmt::Formatter<'_>) -> fmt::Result {
        formatter
            .debug_struct("MailReplyAllDraft")
            .field("source", &"<redacted>")
            .field("body", &"<redacted>")
            .finish()
    }
}

/// An in-memory plain-text forward draft for a cached message.
#[derive(Eq, PartialEq)]
pub struct MailForwardDraft {
    source: MailReplySource,
    recipients: MailRecipients,
    note: PlainTextBody,
}

impl MailForwardDraft {
    /// Creates a forward draft with a cached source, validated recipients, and a plain-text note.
    #[must_use]
    pub fn new(source: MailReplySource, recipients: MailRecipients, note: PlainTextBody) -> Self {
        Self {
            source,
            recipients,
            note,
        }
    }

    /// Returns the source message to forward.
    #[must_use]
    pub fn source(&self) -> &MailReplySource {
        &self.source
    }

    /// Returns the non-empty validated recipient list.
    #[must_use]
    pub fn recipients(&self) -> &MailRecipients {
        &self.recipients
    }

    /// Returns the user's plain-text note.
    #[must_use]
    pub fn note(&self) -> &PlainTextBody {
        &self.note
    }

    /// Creates body-free metadata for the forward operation.
    #[must_use]
    pub fn pending_send(
        &self,
        operation_id: MailSendOperationId,
        source_subject: Option<&str>,
        created_at: SystemTime,
    ) -> PendingMailSend {
        PendingMailSend::for_forward(
            self.source.clone(),
            self.recipients.clone(),
            operation_id,
            source_subject.map(Into::into),
            created_at,
        )
    }
}

impl fmt::Debug for MailForwardDraft {
    fn fmt(&self, formatter: &mut fmt::Formatter<'_>) -> fmt::Result {
        formatter
            .debug_struct("MailForwardDraft")
            .field("source", &"<redacted>")
            .field("recipients", &"<redacted>")
            .field("note", &"<redacted>")
            .finish()
    }
}

/// Sanitized single-line headers available when composing a plain-text forward.
#[derive(Clone, Default, Eq, PartialEq)]
pub struct MailForwardHeaders {
    from: Option<Box<str>>,
    date: Option<Box<str>>,
    to: Option<Box<str>>,
    cc: Option<Box<str>>,
    subject: Option<Box<str>>,
}

impl MailForwardHeaders {
    /// Adds the source's From value after flattening controls and whitespace.
    #[must_use]
    pub fn with_from(mut self, value: Option<String>) -> Self {
        self.from = sanitize_forward_header(value);
        self
    }

    /// Adds the source's Date value after flattening controls and whitespace.
    #[must_use]
    pub fn with_date(mut self, value: Option<String>) -> Self {
        self.date = sanitize_forward_header(value);
        self
    }

    /// Adds the source's To value after flattening controls and whitespace.
    #[must_use]
    pub fn with_to(mut self, value: Option<String>) -> Self {
        self.to = sanitize_forward_header(value);
        self
    }

    /// Adds the source's Cc value after flattening controls and whitespace.
    #[must_use]
    pub fn with_cc(mut self, value: Option<String>) -> Self {
        self.cc = sanitize_forward_header(value);
        self
    }

    /// Adds the source's Subject value after flattening controls and whitespace.
    #[must_use]
    pub fn with_subject(mut self, value: Option<String>) -> Self {
        self.subject = sanitize_forward_header(value);
        self
    }

    fn append_to(&self, body: &mut String) {
        Self::append_line(body, "From", self.from.as_deref());
        Self::append_line(body, "Date", self.date.as_deref());
        Self::append_line(body, "To", self.to.as_deref());
        Self::append_line(body, "Cc", self.cc.as_deref());
        Self::append_line(body, "Subject", self.subject.as_deref());
    }

    fn append_line(body: &mut String, name: &str, value: Option<&str>) {
        if let Some(value) = value {
            body.push_str(name);
            body.push_str(": ");
            body.push_str(value);
            body.push('\n');
        }
    }
}

impl fmt::Debug for MailForwardHeaders {
    fn fmt(&self, formatter: &mut fmt::Formatter<'_>) -> fmt::Result {
        formatter.write_str("MailForwardHeaders(<redacted>)")
    }
}

/// A verified plain-text source snapshot and the safe fields used for forwarding.
#[derive(Clone, Eq, PartialEq)]
pub struct MailForwardSourceText {
    headers: MailForwardHeaders,
    body: PlainTextBody,
}

impl MailForwardSourceText {
    /// Creates a typed source snapshot with sanitized header values.
    #[must_use]
    pub fn new(headers: MailForwardHeaders, body: PlainTextBody) -> Self {
        Self { headers, body }
    }

    /// Returns the sanitized source headers.
    #[must_use]
    pub fn headers(&self) -> &MailForwardHeaders {
        &self.headers
    }

    /// Returns the plain-text source body.
    #[must_use]
    pub fn body(&self) -> &PlainTextBody {
        &self.body
    }
}

impl fmt::Debug for MailForwardSourceText {
    fn fmt(&self, formatter: &mut fmt::Formatter<'_>) -> fmt::Result {
        formatter.write_str("MailForwardSourceText(<redacted>)")
    }
}

/// The transient plain-text forward request passed from the application to a provider.
#[derive(Eq, PartialEq)]
pub struct MailForwardSubmission {
    source: MailReplySource,
    recipients: MailRecipients,
    body: PlainTextBody,
}

impl MailForwardSubmission {
    /// Returns the cached source identity that the provider must use.
    #[must_use]
    pub fn source(&self) -> &MailReplySource {
        &self.source
    }

    /// Returns the validated forward recipients.
    #[must_use]
    pub fn recipients(&self) -> &MailRecipients {
        &self.recipients
    }

    /// Returns the fully composed plain-text body.
    #[must_use]
    pub fn body(&self) -> &PlainTextBody {
        &self.body
    }
}

impl fmt::Debug for MailForwardSubmission {
    fn fmt(&self, formatter: &mut fmt::Formatter<'_>) -> fmt::Result {
        formatter.write_str("MailForwardSubmission(<redacted>)")
    }
}

impl MailForwardDraft {
    /// Composes the user note and a verified source snapshot into a transient forward value.
    #[must_use]
    pub fn compose(&self, source_text: &MailForwardSourceText) -> MailForwardSubmission {
        let mut body = self.note.as_str().to_owned();
        body.push_str("\n\n---------- Forwarded message ----------\n");
        source_text.headers.append_to(&mut body);
        body.push('\n');
        body.push_str(source_text.body.as_str());
        MailForwardSubmission {
            source: self.source.clone(),
            recipients: self.recipients.clone(),
            body: PlainTextBody::new(body),
        }
    }
}

fn sanitize_forward_header(value: Option<String>) -> Option<Box<str>> {
    value.and_then(|value| {
        let flattened = value
            .chars()
            .map(|character| {
                if character.is_control() {
                    ' '
                } else {
                    character
                }
            })
            .collect::<String>();
        let flattened = flattened.split_whitespace().collect::<Vec<_>>().join(" ");
        (!flattened.is_empty()).then(|| flattened.into_boxed_str())
    })
}

/// An in-memory plain-text message ready for explicit submission.
#[derive(Eq, PartialEq)]
pub struct MailDraft {
    recipient: MailRecipient,
    subject: MailSubject,
    body: Box<str>,
}

impl MailDraft {
    /// Creates a message draft with a validated recipient and subject.
    #[must_use]
    pub fn new(recipient: MailRecipient, subject: MailSubject, body: String) -> Self {
        Self {
            recipient,
            subject,
            body: body.into_boxed_str(),
        }
    }

    /// Returns the recipient address.
    #[must_use]
    pub fn recipient(&self) -> &MailRecipient {
        &self.recipient
    }

    /// Returns the subject.
    #[must_use]
    pub fn subject(&self) -> &str {
        self.subject.as_str()
    }

    /// Returns the plain-text message body.
    #[must_use]
    pub fn body(&self) -> &str {
        &self.body
    }

    /// Creates the body-free operation marker saved before submission.
    #[must_use]
    pub fn pending_send(
        &self,
        account_id: AccountId,
        operation_id: MailSendOperationId,
        created_at: SystemTime,
    ) -> PendingMailSend {
        PendingMailSend::for_new_message(
            account_id,
            operation_id,
            self.recipient.clone(),
            self.subject.clone(),
            created_at,
        )
    }
}

impl fmt::Debug for MailDraft {
    fn fmt(&self, formatter: &mut fmt::Formatter<'_>) -> fmt::Result {
        formatter
            .debug_struct("MailDraft")
            .field("recipient", &"<redacted>")
            .field("subject", &"<redacted>")
            .field("body", &"<redacted>")
            .finish()
    }
}

/// A local identifier for one send attempt, not a Graph idempotency key.
#[derive(Clone, Copy, Debug, Eq, Hash, PartialEq)]
pub struct MailSendOperationId(Uuid);

impl MailSendOperationId {
    /// Creates a random identifier for one local send attempt.
    #[must_use]
    pub fn new() -> Self {
        Self(Uuid::new_v4())
    }

    /// Restores the identifier from a UUID validated by the persistence boundary.
    #[must_use]
    pub const fn from_uuid(value: Uuid) -> Self {
        Self(value)
    }

    /// Returns the UUID used by the local cache.
    #[must_use]
    pub const fn as_uuid(self) -> Uuid {
        self.0
    }
}

impl Default for MailSendOperationId {
    fn default() -> Self {
        Self::new()
    }
}

/// An unresolved send marker encrypted in the account's local cache.
#[derive(Clone, Eq, PartialEq)]
pub struct PendingMailSend {
    account_id: AccountId,
    operation_id: MailSendOperationId,
    target: Box<MailSendTarget>,
    phase: MailSendPhase,
    created_at: SystemTime,
}

/// The body-free target details retained for one unresolved send.
#[non_exhaustive]
#[derive(Clone, Eq, PartialEq)]
pub enum MailSendTarget {
    /// A new message addressed to one recipient.
    NewMessage {
        /// The recipient retained for reconciliation.
        recipient: MailRecipient,
        /// The subject retained for reconciliation.
        subject: MailSubject,
    },
    /// A reply tied to its original cached message.
    Reply {
        /// The original message whose reply recipients Graph will select.
        source: MailReplySource,
        /// The original subject, when available.
        subject: Option<Box<str>>,
    },
    /// A reply-all operation tied to its original cached message.
    ReplyAll {
        /// The original message whose reply-all recipients the provider selects.
        source: MailReplySource,
        /// The original subject, when available.
        subject: Option<Box<str>>,
    },
    /// A forward operation tied to its original cached message.
    Forward {
        /// The original message whose contents the provider reads.
        source: MailReplySource,
        /// The validated recipients retained for reconciliation.
        recipients: MailRecipients,
        /// The original subject, when available.
        subject: Option<Box<str>>,
    },
}

/// The persisted point reached by one send-like operation.
#[non_exhaustive]
#[derive(Clone, Eq, PartialEq)]
pub enum MailSendPhase {
    /// The single request may have reached the provider.
    SingleRequestMayHaveDispatched,
    /// A draft creation request may have reached the provider.
    CreateMayHaveDispatched,
    /// The provider returned a draft ID and the cache committed it.
    DraftReady {
        /// The provider-issued draft message ID.
        draft_id: MessageId,
    },
    /// The draft send request may have reached the provider.
    SendMayHaveDispatched {
        /// The provider-issued draft message ID.
        draft_id: MessageId,
    },
}

impl fmt::Debug for MailSendPhase {
    fn fmt(&self, formatter: &mut fmt::Formatter<'_>) -> fmt::Result {
        match self {
            Self::SingleRequestMayHaveDispatched => {
                formatter.write_str("MailSendPhase::SingleRequestMayHaveDispatched")
            }
            Self::CreateMayHaveDispatched => {
                formatter.write_str("MailSendPhase::CreateMayHaveDispatched")
            }
            Self::DraftReady { .. } => formatter.write_str("MailSendPhase::DraftReady(<redacted>)"),
            Self::SendMayHaveDispatched { .. } => {
                formatter.write_str("MailSendPhase::SendMayHaveDispatched(<redacted>)")
            }
        }
    }
}

/// A draft phase transition is invalid for the current operation or marker phase.
#[derive(Clone, Copy, Debug, Error, Eq, PartialEq)]
#[error("the send operation is not in the required phase")]
#[must_use]
pub struct MailSendPhaseTransitionError;

impl MailSendTarget {
    /// Returns the new-message recipient, when this operation is not a reply.
    #[must_use]
    pub fn recipient(&self) -> Option<&MailRecipient> {
        match self {
            Self::NewMessage { recipient, .. } => Some(recipient),
            Self::Reply { .. } | Self::ReplyAll { .. } | Self::Forward { .. } => None,
        }
    }

    /// Returns all validated recipients retained by this target.
    #[must_use]
    pub fn recipients(&self) -> &[MailRecipient] {
        match self {
            Self::NewMessage { recipient, .. } => std::slice::from_ref(recipient),
            Self::Forward { recipients, .. } => recipients.as_slice(),
            Self::Reply { .. } | Self::ReplyAll { .. } => &[],
        }
    }

    /// Returns the retained subject, when one is available.
    #[must_use]
    pub fn subject(&self) -> Option<&str> {
        match self {
            Self::NewMessage { subject, .. } => Some(subject.as_str()),
            Self::Reply { subject, .. }
            | Self::ReplyAll { subject, .. }
            | Self::Forward { subject, .. } => subject.as_deref(),
        }
    }

    /// Returns the source message, when this operation is a reply.
    #[must_use]
    pub fn reply_source(&self) -> Option<&MailReplySource> {
        match self {
            Self::NewMessage { .. } => None,
            Self::Reply { source, .. }
            | Self::ReplyAll { source, .. }
            | Self::Forward { source, .. } => Some(source),
        }
    }

    fn is_draft_operation(&self) -> bool {
        matches!(self, Self::ReplyAll { .. } | Self::Forward { .. })
    }

    fn accepts_recovered_phase(&self, phase: &MailSendPhase) -> bool {
        matches!(
            (self, phase),
            (
                Self::NewMessage { .. } | Self::Reply { .. },
                MailSendPhase::SingleRequestMayHaveDispatched
            ) | (
                Self::ReplyAll { .. } | Self::Forward { .. },
                MailSendPhase::CreateMayHaveDispatched
                    | MailSendPhase::DraftReady { .. }
                    | MailSendPhase::SendMayHaveDispatched { .. }
            )
        )
    }
}

impl fmt::Debug for MailSendTarget {
    fn fmt(&self, formatter: &mut fmt::Formatter<'_>) -> fmt::Result {
        formatter.write_str(match self {
            Self::NewMessage { .. } => "MailSendTarget::NewMessage(<redacted>)",
            Self::Reply { .. } => "MailSendTarget::Reply(<redacted>)",
            Self::ReplyAll { .. } => "MailSendTarget::ReplyAll(<redacted>)",
            Self::Forward { .. } => "MailSendTarget::Forward(<redacted>)",
        })
    }
}

impl PendingMailSend {
    /// Creates body-free metadata for a new-message send.
    #[must_use]
    pub fn for_new_message(
        account_id: AccountId,
        operation_id: MailSendOperationId,
        recipient: MailRecipient,
        subject: MailSubject,
        created_at: SystemTime,
    ) -> Self {
        Self {
            account_id,
            operation_id,
            target: Box::new(MailSendTarget::NewMessage { recipient, subject }),
            phase: MailSendPhase::SingleRequestMayHaveDispatched,
            created_at,
        }
    }

    /// Creates body-free metadata for a reply send.
    #[must_use]
    pub fn for_reply(
        source: MailReplySource,
        operation_id: MailSendOperationId,
        subject: Option<Box<str>>,
        created_at: SystemTime,
    ) -> Self {
        Self {
            account_id: source.account_id().clone(),
            operation_id,
            target: Box::new(MailSendTarget::Reply { source, subject }),
            phase: MailSendPhase::SingleRequestMayHaveDispatched,
            created_at,
        }
    }

    /// Creates body-free metadata for a reply-all draft workflow.
    #[must_use]
    pub fn for_reply_all(
        source: MailReplySource,
        operation_id: MailSendOperationId,
        subject: Option<Box<str>>,
        created_at: SystemTime,
    ) -> Self {
        Self {
            account_id: source.account_id().clone(),
            operation_id,
            target: Box::new(MailSendTarget::ReplyAll { source, subject }),
            phase: MailSendPhase::CreateMayHaveDispatched,
            created_at,
        }
    }

    /// Creates body-free metadata for a forward draft workflow.
    #[must_use]
    pub fn for_forward(
        source: MailReplySource,
        recipients: MailRecipients,
        operation_id: MailSendOperationId,
        subject: Option<Box<str>>,
        created_at: SystemTime,
    ) -> Self {
        Self {
            account_id: source.account_id().clone(),
            operation_id,
            target: Box::new(MailSendTarget::Forward {
                source,
                recipients,
                subject,
            }),
            phase: MailSendPhase::CreateMayHaveDispatched,
            created_at,
        }
    }

    /// Returns the persisted phase for this send-like operation.
    #[must_use]
    pub fn phase(&self) -> &MailSendPhase {
        &self.phase
    }

    /// Returns a marker with a known draft ID after a create response.
    ///
    /// # Errors
    ///
    /// Returns [`MailSendPhaseTransitionError`] unless a ReplyAll or Forward marker is in
    /// `CreateMayHaveDispatched`.
    pub fn with_created_draft(
        &self,
        draft_id: MessageId,
    ) -> Result<Self, MailSendPhaseTransitionError> {
        if !self.target.is_draft_operation() || self.phase != MailSendPhase::CreateMayHaveDispatched
        {
            return Err(MailSendPhaseTransitionError);
        }
        let mut pending = self.clone();
        pending.phase = MailSendPhase::DraftReady { draft_id };
        Ok(pending)
    }

    /// Returns a marker immediately before a known draft's send request.
    ///
    /// # Errors
    ///
    /// Returns [`MailSendPhaseTransitionError`] unless a ReplyAll or Forward marker is in
    /// `DraftReady`.
    pub fn before_draft_send(&self) -> Result<Self, MailSendPhaseTransitionError> {
        let MailSendPhase::DraftReady { draft_id } = &self.phase else {
            return Err(MailSendPhaseTransitionError);
        };
        if !self.target.is_draft_operation() {
            return Err(MailSendPhaseTransitionError);
        }
        let mut pending = self.clone();
        pending.phase = MailSendPhase::SendMayHaveDispatched {
            draft_id: draft_id.clone(),
        };
        Ok(pending)
    }

    /// Returns a draft-ready marker after an explicit provider rejection of draft sending.
    ///
    /// # Errors
    ///
    /// Returns [`MailSendPhaseTransitionError`] unless this draft operation has a
    /// `SendMayHaveDispatched` phase.
    pub fn after_rejected_draft_send(&self) -> Result<Self, MailSendPhaseTransitionError> {
        let MailSendPhase::SendMayHaveDispatched { draft_id } = &self.phase else {
            return Err(MailSendPhaseTransitionError);
        };
        if !self.target.is_draft_operation() {
            return Err(MailSendPhaseTransitionError);
        }
        let mut pending = self.clone();
        pending.phase = MailSendPhase::DraftReady {
            draft_id: draft_id.clone(),
        };
        Ok(pending)
    }

    /// Restores a phase decoded from the encrypted cache.
    ///
    /// # Errors
    ///
    /// Returns [`MailSendPhaseTransitionError`] when the phase does not belong to this target.
    pub fn with_recovered_phase(
        &self,
        phase: MailSendPhase,
    ) -> Result<Self, MailSendPhaseTransitionError> {
        if !self.target.accepts_recovered_phase(&phase) {
            return Err(MailSendPhaseTransitionError);
        }
        let mut pending = self.clone();
        pending.phase = phase;
        Ok(pending)
    }

    /// Returns the account that owns this operation.
    #[must_use]
    pub fn account_id(&self) -> &AccountId {
        &self.account_id
    }

    /// Returns the local identifier for this operation.
    #[must_use]
    pub const fn operation_id(&self) -> MailSendOperationId {
        self.operation_id
    }

    /// Returns the target details kept for reconciliation.
    #[must_use]
    pub fn target(&self) -> &MailSendTarget {
        self.target.as_ref()
    }

    /// Returns when the app staged this operation.
    #[must_use]
    pub fn created_at(&self) -> SystemTime {
        self.created_at
    }
}

impl fmt::Debug for PendingMailSend {
    fn fmt(&self, formatter: &mut fmt::Formatter<'_>) -> fmt::Result {
        formatter
            .debug_struct("PendingMailSend")
            .field("account_id", &self.account_id)
            .field("operation_id", &self.operation_id)
            .field("recipient", &"<redacted>")
            .field("subject", &"<redacted>")
            .field("phase", &self.phase)
            .field("created_at", &self.created_at)
            .finish()
    }
}

#[cfg(test)]
mod recipient_tests;
