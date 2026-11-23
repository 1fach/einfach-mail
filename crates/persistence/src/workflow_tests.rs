use std::{
    sync::{
        Arc,
        atomic::{AtomicUsize, Ordering},
    },
    time::{Duration, UNIX_EPOCH},
};

use einfach_mail_application::{
    AccountCache, AccountCacheRemovalError, AccountSessionFactory, AccountSessionWorkflowFactory,
    CalendarOperationError, CalendarWorkflowError, MailCache, MailCacheError, MailOperationError,
    MailSendOutcome, MailSendProviderError, MailSendResolutionError, MailSendWorkflowError,
    MailWorkflow, MailWorkflowError, MessageBodyForDisplay, MessageDeltaPageResponse,
    MessageDeltaRequest, MessageDeltaResponse, WellKnownFolderMoveOutcome,
};
use einfach_mail_domain::{
    AccountId, FolderId, FolderReference, FollowUpFlagStatus, MailFolder, MailFolderKind,
    MailForwardDraft, MailRecipient, MailRecipients, MailReplyAllDraft, MailReplyDraft,
    MailReplySource, MailSendOperationId, MailSendPhase, MessageBody, MessageBodyType,
    MessageDeltaChange, MessageDeltaLink, MessageDeltaPage, MessageDeltaProgress, MessageId,
    PlainTextBody, ReadState,
};
use tempfile::TempDir;

use crate::SqliteAccountCache;
use crate::test_support::*;

mod account;
mod mail;
