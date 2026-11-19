use einfach_mail_application::{FollowUpFlagUpdateOutcome, ReadStateUpdateOutcome};
use einfach_mail_domain::{MailAction, MailCapabilities};

use super::*;

const STARTED_AT_SECS: u64 = 1_800_000_000;
const ALL_ACTIONS: [MailAction; 9] = [
    MailAction::SetReadState,
    MailAction::SetFollowUpFlagStatus,
    MailAction::Send,
    MailAction::Reply,
    MailAction::Move,
    MailAction::Delete,
    MailAction::SetJunkStatus,
    MailAction::Copy,
    MailAction::MarkFolderRead,
];

fn without(action: MailAction) -> MailCapabilities {
    MailCapabilities::from_actions(ALL_ACTIONS.into_iter().filter(|other| *other != action))
}

fn only(action: MailAction) -> MailCapabilities {
    MailCapabilities::from_actions([action])
}

fn started_at() -> std::time::SystemTime {
    UNIX_EPOCH + Duration::from_secs(STARTED_AT_SECS)
}

#[test]
fn generic_full_access_includes_mark_folder_read() {
    assert!(MailCapabilities::full_access().supports(MailAction::MarkFolderRead));
}

struct CachedMessage {
    _directory: TempDir,
    account: AccountId,
    folder: FolderReference,
    cache: SqliteAccountCache,
    provider: FixtureProvider,
    workflow: MailWorkflow<FixtureProvider, SqliteAccountCache>,
}

impl CachedMessage {
    async fn open(capabilities: MailCapabilities) -> Self {
        let directory = TempDir::new().expect("temporary directory is created");
        let account = account_id();
        let cached_folder = folder(&account);
        let folder = cached_folder.reference().clone();
        let provider = provider_with_cached_message(
            account.clone(),
            vec![cached_folder],
            started_at(),
            Err(MailOperationError::ServiceUnavailable),
        )
        .with_mail_capabilities(capabilities)
        .with_send_result(Ok(()));
        let cache = open_cache(&directory, account.clone()).await;
        let workflow = MailWorkflow::new(account.clone(), provider.clone(), cache.clone());
        workflow
            .synchronize_account(started_at(), &ignore_sync_progress)
            .await
            .expect("synthetic message is cached before the write is attempted");
        Self {
            _directory: directory,
            account,
            folder,
            cache,
            provider,
            workflow,
        }
    }

    fn reply_draft(&self) -> MailReplyDraft {
        MailReplyDraft::new(
            MailReplySource::new(self.folder.clone(), message_id()),
            "Synthetic reply body".to_owned(),
        )
    }

    async fn assert_nothing_was_staged(&self) {
        assert!(
            !self
                .cache
                .folder_write_sync_required(&self.folder)
                .await
                .expect("folder marker is readable"),
            "no folder marker is committed"
        );
        assert_eq!(
            self.cache.load_pending_send(&self.account).await,
            Ok(None),
            "no pending send marker is staged"
        );
        assert_eq!(
            self.cache
                .message_read_state(&self.folder, &message_id())
                .await
                .expect("cached read state is readable"),
            Some(ReadState::Unread)
        );
        assert_eq!(
            self.cache
                .read_message(&self.folder, &message_id())
                .await
                .expect("cached message is readable")
                .and_then(|(message, _)| message.metadata().follow_up_flag_status()),
            None
        );
    }

    fn provider_write_count(&self) -> usize {
        self.provider
            .read_state_updates
            .lock()
            .expect("synthetic read-state log mutex is healthy")
            .len()
            + self
                .provider
                .follow_up_flag_updates
                .lock()
                .expect("synthetic flag log mutex is healthy")
                .len()
            + self.provider.send_calls.load(Ordering::Relaxed)
    }

    async fn close(self) {
        drop(self.workflow);
        self.cache.close_for_tests().await;
    }
}

#[test]
fn unsupported_read_state_write_commits_no_marker_and_calls_no_provider_write() {
    smol::block_on(async {
        let fixture = CachedMessage::open(without(MailAction::SetReadState)).await;

        assert_eq!(
            fixture
                .workflow
                .set_message_read_state(&fixture.folder, &message_id(), ReadState::Read)
                .await,
            Err(MailWorkflowError::Provider(
                MailOperationError::UnsupportedOperation
            ))
        );

        assert_eq!(fixture.provider_write_count(), 0);
        fixture.assert_nothing_was_staged().await;
        fixture.close().await;
    });
}

#[test]
fn unsupported_flag_write_commits_no_marker_and_calls_no_provider_write() {
    smol::block_on(async {
        let fixture = CachedMessage::open(without(MailAction::SetFollowUpFlagStatus)).await;

        assert_eq!(
            fixture
                .workflow
                .set_message_follow_up_flag_status(
                    &fixture.folder,
                    &message_id(),
                    FollowUpFlagStatus::Flagged,
                )
                .await,
            Err(MailWorkflowError::Provider(
                MailOperationError::UnsupportedOperation
            ))
        );

        assert_eq!(fixture.provider_write_count(), 0);
        fixture.assert_nothing_was_staged().await;
        fixture.close().await;
    });
}

#[test]
fn unsupported_send_and_reply_stage_no_pending_marker() {
    smol::block_on(async {
        let fixture = CachedMessage::open(MailCapabilities::read_only()).await;

        assert_eq!(
            fixture
                .workflow
                .send_message(draft("Synthetic subject", "Synthetic body"), started_at())
                .await,
            Err(MailSendWorkflowError::Provider(
                MailSendProviderError::UnsupportedOperation
            ))
        );
        assert_eq!(
            fixture
                .workflow
                .reply_to_message(fixture.reply_draft(), started_at())
                .await,
            Err(MailSendWorkflowError::Provider(
                MailSendProviderError::UnsupportedOperation
            ))
        );

        assert_eq!(fixture.provider_write_count(), 0);
        fixture.assert_nothing_was_staged().await;
        fixture.close().await;
    });
}

#[test]
fn send_and_reply_each_need_their_own_action() {
    smol::block_on(async {
        let no_send = CachedMessage::open(without(MailAction::Send)).await;
        assert_eq!(
            no_send
                .workflow
                .send_message(draft("Synthetic subject", "Synthetic body"), started_at())
                .await,
            Err(MailSendWorkflowError::Provider(
                MailSendProviderError::UnsupportedOperation
            ))
        );
        assert_eq!(
            no_send
                .workflow
                .reply_to_message(no_send.reply_draft(), started_at())
                .await,
            Ok(MailSendOutcome::Accepted)
        );
        assert_eq!(no_send.provider_write_count(), 1);
        no_send.close().await;

        let no_reply = CachedMessage::open(without(MailAction::Reply)).await;
        assert_eq!(
            no_reply
                .workflow
                .reply_to_message(no_reply.reply_draft(), started_at())
                .await,
            Err(MailSendWorkflowError::Provider(
                MailSendProviderError::UnsupportedOperation
            ))
        );
        assert_eq!(
            no_reply
                .workflow
                .send_message(draft("Synthetic subject", "Synthetic body"), started_at())
                .await,
            Ok(MailSendOutcome::Accepted)
        );
        assert_eq!(no_reply.provider_write_count(), 1);
        no_reply.close().await;
    });
}

#[test]
fn read_state_and_flag_writes_each_need_their_own_action() {
    smol::block_on(async {
        let read_state_only = CachedMessage::open(only(MailAction::SetReadState)).await;
        assert_eq!(
            read_state_only
                .workflow
                .set_message_follow_up_flag_status(
                    &read_state_only.folder,
                    &message_id(),
                    FollowUpFlagStatus::Flagged,
                )
                .await,
            Err(MailWorkflowError::Provider(
                MailOperationError::UnsupportedOperation
            ))
        );
        assert_eq!(
            read_state_only
                .workflow
                .set_message_read_state(&read_state_only.folder, &message_id(), ReadState::Read)
                .await,
            Ok(ReadStateUpdateOutcome::ConfirmedAndCached(ReadState::Read))
        );
        assert_eq!(read_state_only.provider_write_count(), 1);
        read_state_only.close().await;

        let flag_only = CachedMessage::open(only(MailAction::SetFollowUpFlagStatus)).await;
        assert_eq!(
            flag_only
                .workflow
                .set_message_read_state(&flag_only.folder, &message_id(), ReadState::Read)
                .await,
            Err(MailWorkflowError::Provider(
                MailOperationError::UnsupportedOperation
            ))
        );
        assert_eq!(
            flag_only
                .workflow
                .set_message_follow_up_flag_status(
                    &flag_only.folder,
                    &message_id(),
                    FollowUpFlagStatus::Flagged,
                )
                .await,
            Ok(FollowUpFlagUpdateOutcome::ConfirmedAndCached(
                FollowUpFlagStatus::Flagged
            ))
        );
        assert_eq!(flag_only.provider_write_count(), 1);
        flag_only.close().await;
    });
}

#[test]
fn unsupported_writes_are_refused_before_any_reservation() {
    smol::block_on(async {
        let directory = TempDir::new().expect("temporary directory is created");
        let account = account_id();
        let cached_folder = folder(&account);
        let folder_reference = cached_folder.reference().clone();
        let cutoff = started_at() - Duration::from_secs(90 * 24 * 60 * 60);
        let next_link = MessageDeltaLink::from_opaque(
            "https://graph.microsoft.com/v1.0/messages?$skiptoken=synthetic-held".to_owned(),
        );
        let mut provider = FixtureProvider::new(
            account.clone(),
            vec![cached_folder],
            [Ok(page_response(first_page(cutoff, next_link)))],
            Err(MailOperationError::ServiceUnavailable),
        )
        .with_mail_capabilities(MailCapabilities::read_only());
        let (started_sender, started_receiver) = smol::channel::bounded(1);
        let (_release_sender, release_receiver) = smol::channel::bounded(1);
        provider.delta_gate = Some(DeltaPageGate {
            request_count: Arc::new(AtomicUsize::new(0)),
            request_index_to_block: 0,
            started: started_sender,
            release: release_receiver,
        });
        let cache = open_cache(&directory, account.clone()).await;
        let workflow = Arc::new(MailWorkflow::new(account, provider, cache.clone()));
        let executor = smol::Executor::new();

        smol::block_on(executor.run(async {
            let syncing_workflow = Arc::clone(&workflow);
            let sync_task = executor.spawn(async move {
                syncing_workflow
                    .synchronize_account(started_at(), &ignore_sync_progress)
                    .await
            });
            started_receiver
                .recv()
                .await
                .expect("the sync holds the account reservation at its gate");

            assert_eq!(
                workflow
                    .set_message_read_state(&folder_reference, &message_id(), ReadState::Read)
                    .await,
                Err(MailWorkflowError::Provider(
                    MailOperationError::UnsupportedOperation
                ))
            );
            assert_eq!(
                workflow
                    .set_message_follow_up_flag_status(
                        &folder_reference,
                        &message_id(),
                        FollowUpFlagStatus::Flagged,
                    )
                    .await,
                Err(MailWorkflowError::Provider(
                    MailOperationError::UnsupportedOperation
                ))
            );
            assert_eq!(
                workflow
                    .send_message(draft("Synthetic subject", "Synthetic body"), started_at())
                    .await,
                Err(MailSendWorkflowError::Provider(
                    MailSendProviderError::UnsupportedOperation
                ))
            );
            let reply = MailReplyDraft::new(
                MailReplySource::new(folder_reference.clone(), message_id()),
                "Synthetic reply body".to_owned(),
            );
            assert_eq!(
                workflow.reply_to_message(reply, started_at()).await,
                Err(MailSendWorkflowError::Provider(
                    MailSendProviderError::UnsupportedOperation
                ))
            );

            assert!(sync_task.cancel().await.is_none());
        }));

        drop(workflow);
        cache.close_for_tests().await;
    });
}

#[test]
fn pending_send_resolution_stays_available_without_the_send_action() {
    smol::block_on(async {
        let directory = TempDir::new().expect("temporary directory is created");
        let account = account_id();
        let cache = open_cache(&directory, account.clone()).await;
        let sending = MailWorkflow::new(
            account.clone(),
            FixtureProvider::new(
                account.clone(),
                Vec::new(),
                [],
                Err(MailOperationError::ServiceUnavailable),
            )
            .with_send_result(Err(MailSendProviderError::OutcomeUnknown)),
            cache.clone(),
        );
        let pending = match sending
            .send_message(draft("Synthetic subject", "Synthetic body"), started_at())
            .await
            .expect("an unknown send leaves a marker for explicit resolution")
        {
            MailSendOutcome::OutcomeUnknown(pending) => pending,
            other => panic!("expected an unresolved send marker, got {other:?}"),
        };

        let read_only = MailWorkflow::new(
            account.clone(),
            FixtureProvider::new(
                account.clone(),
                Vec::new(),
                [],
                Err(MailOperationError::ServiceUnavailable),
            )
            .with_mail_capabilities(MailCapabilities::read_only()),
            cache.clone(),
        );
        assert_eq!(
            read_only.resolve_pending_send(pending.operation_id()).await,
            Ok(())
        );
        assert_eq!(read_only.load_pending_send().await, Ok(None));

        drop(sending);
        drop(read_only);
        cache.close_for_tests().await;
    });
}
