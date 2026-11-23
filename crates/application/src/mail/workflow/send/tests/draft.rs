use super::*;

#[derive(Clone, Default)]
struct OutcomeCalls {
    forward_source_reads: usize,
    reply_all_creates: usize,
    forward_creates: usize,
    draft_sends: usize,
}

#[derive(Clone)]
struct OutcomeProvider {
    capabilities: MailCapabilities,
    calls: Arc<Mutex<OutcomeCalls>>,
    forward_source_result: Arc<Mutex<Result<MailForwardSourceText, MailOperationError>>>,
    reply_all_result: Arc<Mutex<Result<MessageId, MailSendProviderError>>>,
    forward_result: Arc<Mutex<Result<MessageId, MailSendProviderError>>>,
    send_result: Arc<Mutex<Result<(), MailSendProviderError>>>,
}

impl OutcomeProvider {
    fn new(capabilities: MailCapabilities) -> Self {
        Self {
            capabilities,
            calls: Arc::new(Mutex::new(OutcomeCalls::default())),
            forward_source_result: Arc::new(Mutex::new(Ok(MailForwardSourceText::new(
                MailForwardHeaders::default(),
                PlainTextBody::new("Synthetic source body".to_owned()),
            )))),
            reply_all_result: Arc::new(Mutex::new(Ok(message_id("synthetic-reply-all-draft")))),
            forward_result: Arc::new(Mutex::new(Ok(message_id("synthetic-forward-draft")))),
            send_result: Arc::new(Mutex::new(Ok(()))),
        }
    }

    fn calls(&self) -> OutcomeCalls {
        self.calls
            .lock()
            .expect("synthetic draft-provider mutex is healthy")
            .clone()
    }

    fn set_reply_all_result(&self, result: Result<MessageId, MailSendProviderError>) {
        *self
            .reply_all_result
            .lock()
            .expect("synthetic reply-all result mutex is healthy") = result;
    }

    fn set_forward_result(&self, result: Result<MessageId, MailSendProviderError>) {
        *self
            .forward_result
            .lock()
            .expect("synthetic forward result mutex is healthy") = result;
    }

    fn set_send_result(&self, result: Result<(), MailSendProviderError>) {
        *self
            .send_result
            .lock()
            .expect("synthetic draft-send result mutex is healthy") = result;
    }
}

impl MailProvider for OutcomeProvider {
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
            .expect("synthetic draft-provider mutex is healthy")
            .forward_source_reads += 1;
        ready(
            self.forward_source_result
                .lock()
                .expect("synthetic source-result mutex is healthy")
                .clone(),
        )
    }

    fn create_reply_all_draft(
        &self,
        _account_id: &AccountId,
        _draft: MailReplyAllDraft,
    ) -> impl Future<Output = Result<MessageId, MailSendProviderError>> + Send + '_ {
        self.calls
            .lock()
            .expect("synthetic draft-provider mutex is healthy")
            .reply_all_creates += 1;
        ready(
            self.reply_all_result
                .lock()
                .expect("synthetic reply-all result mutex is healthy")
                .clone(),
        )
    }

    fn create_forward_draft(
        &self,
        _account_id: &AccountId,
        _submission: einfach_mail_domain::MailForwardSubmission,
    ) -> impl Future<Output = Result<MessageId, MailSendProviderError>> + Send + '_ {
        self.calls
            .lock()
            .expect("synthetic draft-provider mutex is healthy")
            .forward_creates += 1;
        ready(
            self.forward_result
                .lock()
                .expect("synthetic forward result mutex is healthy")
                .clone(),
        )
    }

    fn send_draft(
        &self,
        _account_id: &AccountId,
        _draft_id: &MessageId,
    ) -> impl Future<Output = Result<(), MailSendProviderError>> + Send + '_ {
        self.calls
            .lock()
            .expect("synthetic draft-provider mutex is healthy")
            .draft_sends += 1;
        ready(
            self.send_result
                .lock()
                .expect("synthetic draft-send result mutex is healthy")
                .clone(),
        )
    }
}

macro_rules! unavailable_draft_cache_read {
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

macro_rules! unavailable_draft_cache_write {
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

#[derive(Clone)]
struct DraftReadyFailureCache {
    cache: SendCache,
}

impl DraftReadyFailureCache {
    fn new(cache: SendCache) -> Self {
        Self { cache }
    }
}

impl MailCache for DraftReadyFailureCache {
    unavailable_draft_cache_write!(
        replace_folders(_account_id: &AccountId, _folders: Vec<MailFolder>) -> ()
    );
    unavailable_draft_cache_read!(has_unresolved_folder_kinds(_account_id: &AccountId) -> bool);
    unavailable_draft_cache_write!(
        store_folder_kinds(_account_id: &AccountId, _resolution: MailFolderKindResolution) -> ()
    );
    unavailable_draft_cache_write!(
        ensure_account_sync_scope(_account_id: &AccountId, _initial_cutoff: SystemTime) -> ()
    );
    unavailable_draft_cache_write!(
        ensure_sync_state(_folder: &FolderReference, _initial_cutoff: SystemTime) -> MailSyncState
    );
    unavailable_draft_cache_read!(
        load_sync_state(_folder: &FolderReference) -> Option<MailSyncState>
    );
    unavailable_draft_cache_write!(
        commit_delta_page(
            _folder: &FolderReference,
            _expected: &MailSyncState,
            _page: MessageDeltaPage,
            _completed_at: SystemTime,
        ) -> MailSyncState
    );
    unavailable_draft_cache_write!(
        begin_full_resync(
            _folder: &FolderReference,
            _expected: &MailSyncState,
            _reset_link: MessageDeltaLink,
        ) -> MailSyncState
    );
    unavailable_draft_cache_read!(list_folders(_account_id: &AccountId) -> Vec<MailFolder>);
    unavailable_draft_cache_read!(list_messages(_folder: &FolderReference) -> Vec<MailMessage>);

    fn read_message(
        &self,
        folder: &FolderReference,
        message_id: &MessageId,
    ) -> impl Future<Output = Result<Option<(MailMessage, Option<MessageBody>)>, MailCacheError>>
    + Send
    + '_ {
        self.cache.read_message(folder, message_id)
    }

    unavailable_draft_cache_read!(
        message_read_state(_folder: &FolderReference, _message_id: &MessageId) -> Option<ReadState>
    );
    unavailable_draft_cache_write!(
        set_message_read_state(
            _folder: &FolderReference,
            _message_id: &MessageId,
            _read_state: ReadState,
        ) -> ()
    );
    unavailable_draft_cache_read!(folder_write_sync_required(_folder: &FolderReference) -> bool);
    unavailable_draft_cache_write!(require_folder_write_sync(_folder: &FolderReference) -> ());
    unavailable_draft_cache_write!(
        clear_folder_write_sync_requirement(_folder: &FolderReference) -> ()
    );
    unavailable_draft_cache_write!(
        set_message_follow_up_flag_status(
            _folder: &FolderReference,
            _message_id: &MessageId,
            _status: FollowUpFlagStatus,
        ) -> ()
    );
    unavailable_draft_cache_write!(
        move_message(
            _source_folder: &FolderReference,
            _destination_folder: &FolderReference,
            _source_id: &MessageId,
            _destination_id: &MessageId,
        ) -> ()
    );
    unavailable_draft_cache_write!(
        copy_message(
            _source_folder: &FolderReference,
            _destination_folder: &FolderReference,
            _source_id: &MessageId,
            _destination_id: &MessageId,
        ) -> ()
    );
    unavailable_draft_cache_write!(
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
        self.cache.load_pending_send(account_id)
    }

    fn stage_pending_send(
        &self,
        pending: &PendingMailSend,
    ) -> impl Future<Output = Result<(), MailCacheError>> + Send + '_ {
        self.cache.stage_pending_send(pending)
    }

    fn advance_pending_send(
        &self,
        expected: &PendingMailSend,
        next: &PendingMailSend,
    ) -> impl Future<Output = Result<(), MailCacheError>> + Send + '_ {
        let fail_draft_ready = matches!(next.phase(), MailSendPhase::DraftReady { .. });
        let expected = expected.clone();
        let next = next.clone();
        async move {
            if fail_draft_ready {
                Err(MailCacheError::Unavailable)
            } else {
                self.cache.advance_pending_send(&expected, &next).await
            }
        }
    }

    fn clear_pending_send(
        &self,
        account_id: &AccountId,
        operation_id: MailSendOperationId,
    ) -> impl Future<Output = Result<(), MailCacheError>> + Send + '_ {
        self.cache.clear_pending_send(account_id, operation_id)
    }
}

fn workflow_with_outcome_provider(
    actions: &[MailAction],
) -> (
    MailWorkflow<OutcomeProvider, SendCache>,
    OutcomeProvider,
    SendCache,
    MailReplySource,
) {
    let source = source();
    let cache = cache(&source);
    let provider = OutcomeProvider::new(capabilities(actions));
    let workflow = MailWorkflow::new(account(), provider.clone(), cache.clone());
    (workflow, provider, cache, source)
}

#[test]
fn graph_forward_unverified_source_text_never_reaches_create_or_send() {
    let (workflow, provider, cache, source) = ready_workflow(&[MailAction::Forward]);
    *provider
        .forward_source_result
        .lock()
        .expect("synthetic source-result mutex is healthy") =
        Err(MailOperationError::InvalidResponse);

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
fn graph_forward_text_source_creates_text_draft_then_sends_once() {
    let (workflow, provider, cache, source) = ready_workflow(&[MailAction::Forward]);

    assert_eq!(
        smol::block_on(workflow.forward_message(forward(source), UNIX_EPOCH)),
        Ok(MailSendOutcome::Accepted)
    );
    let calls = provider.calls();
    assert_eq!(calls.forward_source_reads, 1);
    assert_eq!(calls.forward_creates, 1);
    assert_eq!(calls.draft_sends, 1);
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
fn graph_create_definitive_rejection_clears_marker_for_both_operations() {
    for action in [MailAction::ReplyAll, MailAction::Forward] {
        let (workflow, provider, cache, source) = workflow_with_outcome_provider(&[action]);
        match action {
            MailAction::ReplyAll => {
                provider.set_reply_all_result(Err(MailSendProviderError::Rejected))
            }
            MailAction::Forward => {
                provider.set_forward_result(Err(MailSendProviderError::Rejected))
            }
            _ => unreachable!("the test selects draft operations only"),
        }

        let result = match action {
            MailAction::ReplyAll => {
                smol::block_on(workflow.reply_all_to_message(reply_all(source), UNIX_EPOCH))
            }
            MailAction::Forward => {
                smol::block_on(workflow.forward_message(forward(source), UNIX_EPOCH))
            }
            _ => unreachable!("the test selects draft operations only"),
        };
        assert_eq!(
            result,
            Err(MailSendWorkflowError::Provider(
                MailSendProviderError::Rejected
            ))
        );
        assert_eq!(cache.pending(), None);
        assert_eq!(provider.calls().draft_sends, 0);
    }
}

#[test]
fn graph_draft_send_uncertain_outcomes_do_not_retry_for_both_operations() {
    for action in [MailAction::ReplyAll, MailAction::Forward] {
        let (workflow, provider, cache, source) = workflow_with_outcome_provider(&[action]);
        provider.set_send_result(Err(MailSendProviderError::OutcomeUnknown));
        let result = match action {
            MailAction::ReplyAll => {
                smol::block_on(workflow.reply_all_to_message(reply_all(source), UNIX_EPOCH))
            }
            MailAction::Forward => {
                smol::block_on(workflow.forward_message(forward(source), UNIX_EPOCH))
            }
            _ => unreachable!("the test selects draft operations only"),
        };

        let MailSendOutcome::OutcomeUnknown(pending) = result.expect("outcome stays unresolved")
        else {
            panic!("the send outcome remains unknown");
        };
        assert_eq!(
            pending.phase(),
            &MailSendPhase::SendMayHaveDispatched {
                draft_id: if action == MailAction::ReplyAll {
                    message_id("synthetic-reply-all-draft")
                } else {
                    message_id("synthetic-forward-draft")
                },
            }
        );
        let calls = provider.calls();
        assert_eq!(calls.draft_sends, 1);
        assert_eq!(cache.pending(), Some(pending));
    }
}

#[test]
fn graph_send_definitive_rejection_keeps_draft_ready() {
    for action in [MailAction::ReplyAll, MailAction::Forward] {
        let (workflow, provider, cache, source) = workflow_with_outcome_provider(&[action]);
        provider.set_send_result(Err(MailSendProviderError::Rejected));
        let result = match action {
            MailAction::ReplyAll => {
                smol::block_on(workflow.reply_all_to_message(reply_all(source), UNIX_EPOCH))
            }
            MailAction::Forward => {
                smol::block_on(workflow.forward_message(forward(source), UNIX_EPOCH))
            }
            _ => unreachable!("the test selects draft operations only"),
        };
        assert_eq!(
            result,
            Err(MailSendWorkflowError::Provider(
                MailSendProviderError::Rejected
            ))
        );
        assert_eq!(
            cache.pending().map(|pending| pending.phase().clone()),
            Some(MailSendPhase::DraftReady {
                draft_id: if action == MailAction::ReplyAll {
                    message_id("synthetic-reply-all-draft")
                } else {
                    message_id("synthetic-forward-draft")
                },
            })
        );
        assert_eq!(provider.calls().draft_sends, 1);
    }
}

#[test]
fn draft_send_phase_is_durable_before_send_post_for_each_operation() {
    for action in [MailAction::ReplyAll, MailAction::Forward] {
        let (workflow, provider, cache, source) = ready_workflow(&[action]);
        let result = match action {
            MailAction::ReplyAll => {
                smol::block_on(workflow.reply_all_to_message(reply_all(source), UNIX_EPOCH))
            }
            MailAction::Forward => {
                smol::block_on(workflow.forward_message(forward(source), UNIX_EPOCH))
            }
            _ => unreachable!("the test selects draft operations only"),
        };
        assert_eq!(result, Ok(MailSendOutcome::Accepted));
        let draft_id = if action == MailAction::ReplyAll {
            message_id("synthetic-reply-all-draft")
        } else {
            message_id("synthetic-forward-draft")
        };
        assert_eq!(
            provider.calls().send_phase,
            Some(MailSendPhase::SendMayHaveDispatched {
                draft_id: draft_id.clone(),
            })
        );
        assert_eq!(
            cache.advances().last(),
            Some(&MailSendPhase::SendMayHaveDispatched { draft_id })
        );
    }
}

#[test]
fn created_draft_id_is_durable_before_send_phase() {
    for action in [MailAction::ReplyAll, MailAction::Forward] {
        let (workflow, provider, cache, source) = ready_workflow(&[action]);
        let result = match action {
            MailAction::ReplyAll => {
                smol::block_on(workflow.reply_all_to_message(reply_all(source), UNIX_EPOCH))
            }
            MailAction::Forward => {
                smol::block_on(workflow.forward_message(forward(source), UNIX_EPOCH))
            }
            _ => unreachable!("the test selects draft operations only"),
        };
        assert_eq!(result, Ok(MailSendOutcome::Accepted));
        let draft_id = if action == MailAction::ReplyAll {
            message_id("synthetic-reply-all-draft")
        } else {
            message_id("synthetic-forward-draft")
        };
        assert_eq!(
            cache.advances(),
            vec![
                MailSendPhase::DraftReady {
                    draft_id: draft_id.clone(),
                },
                MailSendPhase::SendMayHaveDispatched { draft_id },
            ]
        );
        assert_eq!(provider.calls().draft_sends, 1);
    }
}

#[test]
fn create_response_id_persistence_failure_sends_nothing() {
    for action in [MailAction::ReplyAll, MailAction::Forward] {
        let source = source();
        let cache = cache(&source);
        let failing_cache = DraftReadyFailureCache::new(cache.clone());
        let provider = OutcomeProvider::new(capabilities(&[action]));
        let workflow = MailWorkflow::new(account(), provider.clone(), failing_cache);
        let result = match action {
            MailAction::ReplyAll => {
                smol::block_on(workflow.reply_all_to_message(reply_all(source), UNIX_EPOCH))
            }
            MailAction::Forward => {
                smol::block_on(workflow.forward_message(forward(source), UNIX_EPOCH))
            }
            _ => unreachable!("the test selects draft operations only"),
        };

        assert_eq!(
            result,
            Err(MailSendWorkflowError::Cache(MailCacheError::Unavailable))
        );
        assert_eq!(
            cache.pending().map(|pending| pending.phase().clone()),
            Some(MailSendPhase::CreateMayHaveDispatched)
        );
        assert_eq!(provider.calls().draft_sends, 0);
    }
}

#[test]
fn pending_send_resolution_clears_only_matching_marker_without_provider_calls() {
    let source = source();
    for marker in [
        reply_all(source.clone()).pending_send(MailSendOperationId::new(), None, UNIX_EPOCH),
        forward(source.clone()).pending_send(MailSendOperationId::new(), None, UNIX_EPOCH),
    ] {
        let cache = cache(&source);
        cache.set_pending(Some(marker.clone()));
        let provider = SendProvider::new(
            capabilities(&[MailAction::ReplyAll, MailAction::Forward]),
            cache.clone(),
        );
        let workflow = MailWorkflow::new(account(), provider.clone(), cache.clone());
        assert_eq!(
            smol::block_on(workflow.resolve_pending_send(MailSendOperationId::new())),
            Err(MailSendResolutionError::PendingResolutionRequired(
                marker.clone()
            ))
        );
        assert_eq!(cache.pending(), Some(marker.clone()));
        assert_eq!(
            smol::block_on(workflow.resolve_pending_send(marker.operation_id())),
            Ok(())
        );
        assert_eq!(cache.pending(), None);
        let calls = provider.calls();
        assert_eq!(calls.forward_source_reads, 0);
        assert_eq!(calls.reply_all_creates, 0);
        assert_eq!(calls.forward_creates, 0);
        assert_eq!(calls.draft_sends, 0);
    }
}
