use std::{
    future::{Future, ready},
    sync::{Arc, Mutex},
    time::{SystemTime, UNIX_EPOCH},
};

use einfach_mail_domain::{
    AccountId, FolderId, FolderReference, FollowUpFlagStatus, MailAction, MailCapabilities,
    MailDraft, MailFolder, MailFolderKind, MailFolderKindResolution, MailForwardDraft,
    MailForwardHeaders, MailForwardSourceText, MailMessage, MailRecipient, MailRecipients,
    MailReplyAllDraft, MailReplyDraft, MailReplySource, MailSendOperationId, MailSendPhase,
    MailSubject, MessageBody, MessageDeltaLink, MessageDeltaPage, MessageId, MessageMetadata,
    MessageOrigin, PlainTextBody, ReadState,
};

use crate::{
    MailCache, MailCacheError, MailOperationError, MailProvider, MailSendProviderError,
    MailSyncState, MailWorkflow, MessageDeltaRequest, MessageDeltaResponse,
    shared::{recovery::AccountWorkflowRecovery, reservations::OperationReservations},
};

use super::super::*;

#[derive(Clone)]
struct SendCache {
    state: Arc<Mutex<CacheState>>,
}

struct CacheState {
    source: MailMessage,
    pending: Option<PendingMailSend>,
    advances: Vec<MailSendPhase>,
}

impl SendCache {
    fn new(source: MailMessage) -> Self {
        Self {
            state: Arc::new(Mutex::new(CacheState {
                source,
                pending: None,
                advances: Vec::new(),
            })),
        }
    }

    fn pending(&self) -> Option<PendingMailSend> {
        self.state
            .lock()
            .expect("synthetic send-cache mutex is healthy")
            .pending
            .clone()
    }

    fn set_pending(&self, pending: Option<PendingMailSend>) {
        self.state
            .lock()
            .expect("synthetic send-cache mutex is healthy")
            .pending = pending;
    }

    fn advances(&self) -> Vec<MailSendPhase> {
        self.state
            .lock()
            .expect("synthetic send-cache mutex is healthy")
            .advances
            .clone()
    }
}

macro_rules! unavailable_cache_read {
    ($name:ident($($argument:ident: $argument_type:ty),* $(,)?) -> $output:ty) => {
        fn $name(
            &self,
            $($argument: $argument_type),*
        ) -> impl Future<Output = Result<$output, MailCacheError>> + Send + '_ {
            $(let _ = $argument;)*
            ready(Err(MailCacheError::Unavailable))
        }
    };
}

macro_rules! unavailable_cache_write {
    ($name:ident($($argument:ident: $argument_type:ty),* $(,)?) -> $output:ty) => {
        fn $name(
            &self,
            $($argument: $argument_type),*
        ) -> impl Future<Output = Result<$output, MailCacheError>> + Send + '_ {
            $(let _ = $argument;)*
            ready(Err(MailCacheError::Unavailable))
        }
    };
}

impl MailCache for SendCache {
    unavailable_cache_write!(
        replace_folders(_account_id: &AccountId, _folders: Vec<MailFolder>) -> ()
    );
    unavailable_cache_read!(has_unresolved_folder_kinds(_account_id: &AccountId) -> bool);
    unavailable_cache_write!(
        store_folder_kinds(_account_id: &AccountId, _resolution: MailFolderKindResolution) -> ()
    );
    unavailable_cache_write!(
        ensure_account_sync_scope(_account_id: &AccountId, _initial_cutoff: SystemTime) -> ()
    );
    unavailable_cache_write!(
        ensure_sync_state(_folder: &FolderReference, _initial_cutoff: SystemTime) -> MailSyncState
    );
    unavailable_cache_read!(load_sync_state(_folder: &FolderReference) -> Option<MailSyncState>);
    unavailable_cache_write!(
        commit_delta_page(
            _folder: &FolderReference,
            _expected_state: &MailSyncState,
            _page: MessageDeltaPage,
            _completed_at: SystemTime,
        ) -> MailSyncState
    );
    unavailable_cache_write!(
        begin_full_resync(
            _folder: &FolderReference,
            _expected_state: &MailSyncState,
            _reset_link: MessageDeltaLink,
        ) -> MailSyncState
    );
    unavailable_cache_read!(list_folders(_account_id: &AccountId) -> Vec<MailFolder>);
    unavailable_cache_read!(list_messages(_folder: &FolderReference) -> Vec<MailMessage>);

    fn read_message(
        &self,
        folder: &FolderReference,
        message_id: &MessageId,
    ) -> impl Future<Output = Result<Option<(MailMessage, Option<MessageBody>)>, MailCacheError>>
    + Send
    + '_ {
        let state = Arc::clone(&self.state);
        let folder = folder.clone();
        let message_id = message_id.clone();
        async move {
            let source = state
                .lock()
                .expect("synthetic send-cache mutex is healthy")
                .source
                .clone();
            Ok(
                (source.folder() == &folder && source.id() == &message_id)
                    .then_some((source, None)),
            )
        }
    }

    unavailable_cache_read!(
        message_read_state(_folder: &FolderReference, _message_id: &MessageId) -> Option<ReadState>
    );
    unavailable_cache_write!(
        set_message_read_state(
            _folder: &FolderReference,
            _message_id: &MessageId,
            _read_state: ReadState,
        ) -> ()
    );
    unavailable_cache_read!(folder_write_sync_required(_folder: &FolderReference) -> bool);
    unavailable_cache_write!(require_folder_write_sync(_folder: &FolderReference) -> ());
    unavailable_cache_write!(clear_folder_write_sync_requirement(_folder: &FolderReference) -> ());
    unavailable_cache_write!(
        set_message_follow_up_flag_status(
            _folder: &FolderReference,
            _message_id: &MessageId,
            _status: FollowUpFlagStatus,
        ) -> ()
    );
    unavailable_cache_write!(
        move_message(
            _source_folder: &FolderReference,
            _destination_folder: &FolderReference,
            _source_message_id: &MessageId,
            _destination_message_id: &MessageId,
        ) -> ()
    );
    unavailable_cache_write!(
        copy_message(
            _source_folder: &FolderReference,
            _destination_folder: &FolderReference,
            _source_message_id: &MessageId,
            _destination_message_id: &MessageId,
        ) -> ()
    );
    unavailable_cache_write!(
        store_message_body(
            _folder: &FolderReference,
            _message_id: &MessageId,
            _body: MessageBody,
        ) -> ()
    );

    fn load_pending_send(
        &self,
        account_id: &AccountId,
    ) -> impl Future<Output = Result<Option<PendingMailSend>, MailCacheError>> + Send + '_ {
        let pending = self.pending();
        let result = pending.filter(|pending| pending.account_id() == account_id);
        ready(Ok(result))
    }

    fn stage_pending_send(
        &self,
        pending: &PendingMailSend,
    ) -> impl Future<Output = Result<(), MailCacheError>> + Send + '_ {
        let result = match self.pending() {
            Some(_) => Err(MailCacheError::SendAlreadyPending),
            None => {
                self.set_pending(Some(pending.clone()));
                Ok(())
            }
        };
        ready(result)
    }

    fn advance_pending_send(
        &self,
        expected: &PendingMailSend,
        next: &PendingMailSend,
    ) -> impl Future<Output = Result<(), MailCacheError>> + Send + '_ {
        let mut state = self
            .state
            .lock()
            .expect("synthetic send-cache mutex is healthy");
        let result = match state.pending.as_ref() {
            None => Err(MailCacheError::PendingSendNotFound),
            Some(pending) if pending != expected => Err(MailCacheError::PendingSendMismatch),
            Some(_) => {
                state.pending = Some(next.clone());
                state.advances.push(next.phase().clone());
                Ok(())
            }
        };
        ready(result)
    }

    fn clear_pending_send(
        &self,
        account_id: &AccountId,
        operation_id: MailSendOperationId,
    ) -> impl Future<Output = Result<(), MailCacheError>> + Send + '_ {
        let mut state = self
            .state
            .lock()
            .expect("synthetic send-cache mutex is healthy");
        let result = match state.pending.as_ref() {
            None => Err(MailCacheError::PendingSendNotFound),
            Some(pending)
                if pending.account_id() != account_id || pending.operation_id() != operation_id =>
            {
                Err(MailCacheError::PendingSendMismatch)
            }
            Some(_) => {
                state.pending = None;
                Ok(())
            }
        };
        ready(result)
    }
}

#[derive(Clone)]
struct SendProvider {
    capabilities: MailCapabilities,
    cache: SendCache,
    calls: Arc<Mutex<ProviderCalls>>,
    forward_source_result: Arc<Mutex<Result<MailForwardSourceText, MailOperationError>>>,
}

#[derive(Clone, Default)]
struct ProviderCalls {
    reply_all_creates: usize,
    forward_creates: usize,
    forward_source_reads: usize,
    draft_sends: usize,
    reply_all_create_phase: Option<MailSendPhase>,
    forward_create_phase: Option<MailSendPhase>,
    send_phase: Option<MailSendPhase>,
}

impl SendProvider {
    fn new(capabilities: MailCapabilities, cache: SendCache) -> Self {
        Self {
            capabilities,
            cache,
            calls: Arc::new(Mutex::new(ProviderCalls::default())),
            forward_source_result: Arc::new(Mutex::new(Ok(MailForwardSourceText::new(
                MailForwardHeaders::default(),
                PlainTextBody::new("Synthetic source body".to_owned()),
            )))),
        }
    }

    fn set_forward_source_result(&self, result: Result<MailForwardSourceText, MailOperationError>) {
        *self
            .forward_source_result
            .lock()
            .expect("synthetic forward-source mutex is healthy") = result;
    }

    fn calls(&self) -> ProviderCalls {
        self.calls
            .lock()
            .expect("synthetic provider-call mutex is healthy")
            .clone()
    }

    fn pending_phase(&self) -> Option<MailSendPhase> {
        self.cache.pending().map(|pending| pending.phase().clone())
    }
}

impl MailProvider for SendProvider {
    fn mail_capabilities(
        &self,
        _account_id: &AccountId,
    ) -> impl Future<Output = Result<MailCapabilities, MailOperationError>> + Send + '_ {
        ready(Ok(self.capabilities))
    }

    fn list_folders(
        &self,
        _account_id: &AccountId,
    ) -> impl Future<Output = Result<Vec<MailFolder>, MailOperationError>> + Send + '_ {
        ready(Err(MailOperationError::UnsupportedOperation))
    }

    fn message_delta_page(
        &self,
        _folder: &FolderReference,
        _request: MessageDeltaRequest,
    ) -> impl Future<Output = Result<MessageDeltaResponse, MailOperationError>> + Send + '_ {
        ready(Err(MailOperationError::UnsupportedOperation))
    }

    fn fetch_message_body<'a>(
        &'a self,
        _folder: &'a FolderReference,
        _message_id: &'a MessageId,
    ) -> impl Future<Output = Result<MessageBody, MailOperationError>> + Send + 'a {
        ready(Err(MailOperationError::UnsupportedOperation))
    }

    fn set_message_read_state(
        &self,
        _folder: &FolderReference,
        _message_id: &MessageId,
        _requested: ReadState,
    ) -> impl Future<Output = Result<ReadState, MailOperationError>> + Send + '_ {
        ready(Err(MailOperationError::UnsupportedOperation))
    }

    fn set_message_follow_up_flag_status(
        &self,
        _folder: &FolderReference,
        _message_id: &MessageId,
        _status: FollowUpFlagStatus,
    ) -> impl Future<Output = Result<FollowUpFlagStatus, MailOperationError>> + Send + '_ {
        ready(Err(MailOperationError::UnsupportedOperation))
    }

    fn move_message(
        &self,
        _source_folder: &FolderReference,
        _message_id: &MessageId,
        _destination_folder: &FolderReference,
    ) -> impl Future<Output = Result<MessageId, MailOperationError>> + Send + '_ {
        ready(Err(MailOperationError::UnsupportedOperation))
    }

    fn copy_message(
        &self,
        _source_folder: &FolderReference,
        _message_id: &MessageId,
        _destination_folder: &FolderReference,
    ) -> impl Future<Output = Result<MessageId, MailOperationError>> + Send + '_ {
        ready(Err(MailOperationError::UnsupportedOperation))
    }

    fn well_known_folder(
        &self,
        _account_id: &AccountId,
        _folder: MailFolderKind,
    ) -> impl Future<Output = Result<Option<FolderReference>, MailOperationError>> + Send + '_ {
        ready(Err(MailOperationError::UnsupportedOperation))
    }

    fn send_mail(
        &self,
        _account_id: &AccountId,
        _draft: MailDraft,
    ) -> impl Future<Output = Result<(), MailSendProviderError>> + Send + '_ {
        ready(Err(MailSendProviderError::UnsupportedOperation))
    }

    fn reply_to_message(
        &self,
        _account_id: &AccountId,
        _draft: MailReplyDraft,
    ) -> impl Future<Output = Result<(), MailSendProviderError>> + Send + '_ {
        ready(Err(MailSendProviderError::UnsupportedOperation))
    }

    fn read_forward_source_text(
        &self,
        _account_id: &AccountId,
        _source: &MailReplySource,
    ) -> impl Future<Output = Result<MailForwardSourceText, MailOperationError>> + Send + '_ {
        self.calls
            .lock()
            .expect("synthetic provider-call mutex is healthy")
            .forward_source_reads += 1;
        let result = self
            .forward_source_result
            .lock()
            .expect("synthetic forward-source mutex is healthy")
            .clone();
        ready(result)
    }

    fn create_reply_all_draft(
        &self,
        _account_id: &AccountId,
        _draft: MailReplyAllDraft,
    ) -> impl Future<Output = Result<MessageId, MailSendProviderError>> + Send + '_ {
        let phase = self.pending_phase();
        self.calls
            .lock()
            .expect("synthetic provider-call mutex is healthy")
            .reply_all_create_phase = phase;
        self.calls
            .lock()
            .expect("synthetic provider-call mutex is healthy")
            .reply_all_creates += 1;
        ready(Ok(message_id("synthetic-reply-all-draft")))
    }

    fn create_forward_draft(
        &self,
        _account_id: &AccountId,
        _submission: einfach_mail_domain::MailForwardSubmission,
    ) -> impl Future<Output = Result<MessageId, MailSendProviderError>> + Send + '_ {
        let phase = self.pending_phase();
        {
            let mut calls = self
                .calls
                .lock()
                .expect("synthetic provider-call mutex is healthy");
            calls.forward_create_phase = phase;
            calls.forward_creates += 1;
        }
        ready(Ok(message_id("synthetic-forward-draft")))
    }

    fn send_draft(
        &self,
        _account_id: &AccountId,
        _draft_id: &MessageId,
    ) -> impl Future<Output = Result<(), MailSendProviderError>> + Send + '_ {
        let phase = self.pending_phase();
        {
            let mut calls = self
                .calls
                .lock()
                .expect("synthetic provider-call mutex is healthy");
            calls.send_phase = phase;
            calls.draft_sends += 1;
        }
        ready(Ok(()))
    }
}

fn account() -> AccountId {
    AccountId::try_from("synthetic-account".to_owned()).expect("synthetic account ID is valid")
}

fn message_id(value: &str) -> MessageId {
    MessageId::try_from(value.to_owned()).expect("synthetic message ID is valid")
}

fn source() -> MailReplySource {
    let account = account();
    let folder = FolderReference::new(
        account,
        FolderId::try_from("synthetic-folder".to_owned()).expect("synthetic folder ID is valid"),
    );
    MailReplySource::new(folder, message_id("synthetic-source-message"))
}

fn cache(source: &MailReplySource) -> SendCache {
    let message = MailMessage::new(
        source.folder().clone(),
        source.message_id().clone(),
        MessageMetadata::new(
            Some("Synthetic source subject".to_owned()),
            MessageOrigin::new(None, None),
            UNIX_EPOCH,
            ReadState::Read,
            None,
        ),
    );
    SendCache::new(message)
}

fn reply_all(source: MailReplySource) -> MailReplyAllDraft {
    MailReplyAllDraft::new(source, PlainTextBody::new("Synthetic reply-all".to_owned()))
}

fn forward(source: MailReplySource) -> MailForwardDraft {
    MailForwardDraft::new(
        source,
        MailRecipients::try_new(vec![
            "forward-recipient@example.test"
                .parse::<MailRecipient>()
                .expect("synthetic recipient is valid"),
        ])
        .expect("forward recipients are non-empty"),
        PlainTextBody::new("Synthetic note".to_owned()),
    )
}

fn capabilities(actions: &[MailAction]) -> MailCapabilities {
    MailCapabilities::from_actions(actions.iter().copied())
}

fn ready_workflow(
    actions: &[MailAction],
) -> (
    MailWorkflow<SendProvider, SendCache>,
    SendProvider,
    SendCache,
    MailReplySource,
) {
    let source = source();
    let cache = cache(&source);
    let provider = SendProvider::new(capabilities(actions), cache.clone());
    let workflow = MailWorkflow::new(account(), provider.clone(), cache.clone());
    (workflow, provider, cache, source)
}

mod draft;

#[test]
fn reply_all_requires_capability_before_provider_calls() {
    let (workflow, provider, _, source) = ready_workflow(&[]);
    let result = smol::block_on(workflow.reply_all_to_message(reply_all(source), UNIX_EPOCH));

    assert_eq!(
        result,
        Err(MailSendWorkflowError::Provider(
            MailSendProviderError::UnsupportedOperation
        ))
    );
    let calls = provider.calls();
    assert_eq!(calls.reply_all_creates, 0);
    assert_eq!(calls.draft_sends, 0);
}

#[test]
fn forward_requires_capability_before_provider_calls() {
    let (workflow, provider, _, source) = ready_workflow(&[]);
    let result = smol::block_on(workflow.forward_message(forward(source), UNIX_EPOCH));

    assert_eq!(
        result,
        Err(MailSendWorkflowError::Provider(
            MailSendProviderError::UnsupportedOperation
        ))
    );
    let calls = provider.calls();
    assert_eq!(calls.forward_source_reads, 0);
    assert_eq!(calls.forward_creates, 0);
    assert_eq!(calls.draft_sends, 0);
}

#[test]
fn reply_all_and_forward_share_one_account_reservation() {
    let (workflow, provider, cache, source) =
        ready_workflow(&[MailAction::ReplyAll, MailAction::Forward]);
    let timestamp = UNIX_EPOCH + std::time::Duration::from_secs(5);
    let operation_id = MailSendOperationId::new();
    let recipient: MailRecipient = "sender@example.test"
        .parse()
        .expect("synthetic recipient is valid");
    let subject: MailSubject = "Synthetic subject"
        .parse()
        .expect("synthetic subject is valid");
    let forward_recipients = MailRecipients::try_new(vec![
        "forward-recipient@example.test"
            .parse()
            .expect("synthetic recipient is valid"),
    ])
    .expect("forward recipient list is non-empty");
    let pending_markers = [
        MailDraft::new(recipient, subject, "Synthetic body".to_owned()).pending_send(
            account(),
            operation_id,
            timestamp,
        ),
        MailReplyDraft::new(source.clone(), "Synthetic reply".to_owned()).pending_send(
            operation_id,
            Some("Synthetic source subject"),
            timestamp,
        ),
        reply_all(source.clone()).pending_send(
            operation_id,
            Some("Synthetic source subject"),
            timestamp,
        ),
        MailForwardDraft::new(
            source.clone(),
            forward_recipients,
            PlainTextBody::new("Synthetic note".to_owned()),
        )
        .pending_send(operation_id, Some("Synthetic source subject"), timestamp),
    ];
    for (index, pending) in pending_markers.into_iter().enumerate() {
        cache.set_pending(Some(pending.clone()));
        let result = if index % 2 == 0 {
            smol::block_on(workflow.forward_message(forward(source.clone()), timestamp))
        } else {
            smol::block_on(workflow.reply_all_to_message(reply_all(source.clone()), timestamp))
        };
        assert_eq!(
            result,
            Err(MailSendWorkflowError::PendingResolutionRequired(pending))
        );
    }
    cache.set_pending(None);

    let reservations = OperationReservations::default();
    let _held = match reservations.reserve_account(&account()) {
        Ok(held) => held,
        Err(_) => panic!("synthetic account reservation is acquired"),
    };
    let held_workflow = MailWorkflow::with_reservations(
        account(),
        provider.clone(),
        cache.clone(),
        reservations,
        Arc::new(AccountWorkflowRecovery::default()),
    );
    assert_eq!(
        smol::block_on(held_workflow.reply_all_to_message(reply_all(source.clone()), timestamp)),
        Err(MailSendWorkflowError::OperationInProgress)
    );
    assert_eq!(
        smol::block_on(held_workflow.forward_message(forward(source), timestamp)),
        Err(MailSendWorkflowError::OperationInProgress)
    );
    let calls = provider.calls();
    assert_eq!(calls.reply_all_creates, 0);
    assert_eq!(calls.forward_creates, 0);
    assert_eq!(calls.draft_sends, 0);
}

#[test]
fn reply_all_create_phase_is_durable_before_provider_dispatch() {
    let (workflow, provider, cache, source) = ready_workflow(&[MailAction::ReplyAll]);
    assert_eq!(
        smol::block_on(workflow.reply_all_to_message(reply_all(source), UNIX_EPOCH)),
        Ok(MailSendOutcome::Accepted)
    );

    let calls = provider.calls();
    assert_eq!(calls.reply_all_creates, 1);
    assert_eq!(
        calls.reply_all_create_phase,
        Some(MailSendPhase::CreateMayHaveDispatched)
    );
    assert_eq!(
        calls.send_phase,
        Some(MailSendPhase::SendMayHaveDispatched {
            draft_id: message_id("synthetic-reply-all-draft"),
        })
    );
    assert_eq!(
        cache.advances(),
        vec![
            MailSendPhase::DraftReady {
                draft_id: message_id("synthetic-reply-all-draft"),
            },
            MailSendPhase::SendMayHaveDispatched {
                draft_id: message_id("synthetic-reply-all-draft"),
            },
        ]
    );
    assert_eq!(cache.pending(), None);
}

#[test]
fn forward_source_text_preflight_failure_stages_no_marker_or_write() {
    let (workflow, provider, cache, source) = ready_workflow(&[MailAction::Forward]);
    provider.set_forward_source_result(Err(MailOperationError::InvalidResponse));

    assert_eq!(
        smol::block_on(workflow.forward_message(forward(source), UNIX_EPOCH)),
        Err(MailSendWorkflowError::Provider(
            MailSendProviderError::ServiceUnavailable
        ))
    );
    assert_eq!(cache.pending(), None);
    let calls = provider.calls();
    assert_eq!(calls.forward_source_reads, 1);
    assert_eq!(calls.forward_creates, 0);
    assert_eq!(calls.draft_sends, 0);
}

#[test]
fn forward_create_phase_is_durable_before_provider_dispatch() {
    let (workflow, provider, cache, source) = ready_workflow(&[MailAction::Forward]);
    assert_eq!(
        smol::block_on(workflow.forward_message(forward(source), UNIX_EPOCH)),
        Ok(MailSendOutcome::Accepted)
    );

    let calls = provider.calls();
    assert_eq!(calls.forward_source_reads, 1);
    assert_eq!(calls.forward_creates, 1);
    assert_eq!(
        calls.forward_create_phase,
        Some(MailSendPhase::CreateMayHaveDispatched)
    );
    assert_eq!(
        calls.send_phase,
        Some(MailSendPhase::SendMayHaveDispatched {
            draft_id: message_id("synthetic-forward-draft"),
        })
    );
    assert_eq!(cache.pending(), None);
}

#[test]
fn reply_all_and_forward_do_not_replay_after_restart() {
    let source = source();
    let created_at = UNIX_EPOCH + std::time::Duration::from_secs(10);
    let operation_id = MailSendOperationId::new();
    let markers = [
        reply_all(source.clone()).pending_send(operation_id, None, created_at),
        forward(source.clone()).pending_send(operation_id, None, created_at),
    ]
    .into_iter()
    .flat_map(|marker| {
        let ready = marker
            .with_created_draft(message_id("synthetic-draft"))
            .expect("draft creation phase accepts an ID");
        let sending = ready
            .before_draft_send()
            .expect("draft-ready phase advances to send");
        [marker, ready, sending]
    })
    .collect::<Vec<_>>();

    for marker in markers {
        let cache = cache(&source);
        cache.set_pending(Some(marker.clone()));
        let provider = SendProvider::new(
            capabilities(&[MailAction::ReplyAll, MailAction::Forward]),
            cache.clone(),
        );
        let restarted = MailWorkflow::new(account(), provider.clone(), cache);

        assert_eq!(
            smol::block_on(restarted.load_pending_send()),
            Ok(Some(marker))
        );
        assert_eq!(provider.calls().reply_all_creates, 0);
        assert_eq!(provider.calls().forward_creates, 0);
        assert_eq!(provider.calls().draft_sends, 0);
    }
}
