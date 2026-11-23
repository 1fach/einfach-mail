use super::*;

#[test]
fn read_state_write_reserves_folder_until_graph_confirmation_and_cache_commit() {
    smol::block_on(async {
        let directory = TempDir::new().expect("temporary directory is created");
        let account = account_id();
        let cached_folder = folder(&account);
        let folder_reference = cached_folder.reference().clone();
        let started_at = UNIX_EPOCH + Duration::from_secs(1_800_000_000);
        let page = MessageDeltaPage::new(
            vec![MessageDeltaChange::Upsert {
                id: message_id(),
                patch: complete_patch("Synthetic message".to_owned(), started_at),
            }],
            MessageDeltaProgress::Complete(MessageDeltaLink::from_opaque(
                "https://graph.microsoft.com/v1.0/messages?$deltatoken=synthetic-initial"
                    .to_owned(),
            )),
        );
        let provider = FixtureProvider::new(
            account.clone(),
            vec![cached_folder],
            [Ok(page_response(page))],
            Err(MailOperationError::ServiceUnavailable),
        );
        let (update_started, release_update) = provider.hold_next_read_state();
        let updates = Arc::clone(&provider.read_state_updates);
        let requests = Arc::clone(&provider.requests);
        let cache = open_cache(&directory, account.clone()).await;
        let workflow = Arc::new(MailWorkflow::new(account.clone(), provider, cache.clone()));
        workflow
            .synchronize_account(started_at, &ignore_sync_progress)
            .await
            .expect("synthetic message is cached before its read-state action");

        let executor = smol::Executor::new();
        let update_workflow = Arc::clone(&workflow);
        let update_folder = folder_reference.clone();
        let (update_result, sync_result) = smol::block_on(executor.run(async {
            let update_task = executor.spawn(async move {
                update_workflow
                    .set_message_read_state(&update_folder, &message_id(), ReadState::Read)
                    .await
            });
            update_started
                .recv()
                .await
                .expect("synthetic provider waits before confirming the write");
            let sync_result = workflow
                .synchronize_account(started_at + Duration::from_secs(1), &ignore_sync_progress)
                .await;
            release_update
                .send(())
                .await
                .expect("synthetic provider releases its confirmation");
            (update_task.await, sync_result)
        }));

        assert_eq!(
            update_result.expect("read-state write completes"),
            einfach_mail_application::ReadStateUpdateOutcome::ConfirmedAndCached(ReadState::Read)
        );
        assert_eq!(sync_result, Err(MailWorkflowError::OperationInProgress));
        assert_eq!(
            requests
                .lock()
                .expect("synthetic request log mutex is healthy")
                .len(),
            1
        );
        assert_eq!(
            updates
                .lock()
                .expect("synthetic read-state log mutex is healthy")
                .as_slice(),
            [(message_id(), ReadState::Read)]
        );
        assert_eq!(
            cache
                .message_read_state(&folder_reference, &message_id())
                .await
                .expect("confirmed state can be read from the encrypted cache"),
            Some(ReadState::Read)
        );

        drop(workflow);
        cache.close_for_tests().await;
    });
}

#[test]
fn unknown_read_state_outcome_keeps_the_folder_blocked_until_a_complete_delta_round() {
    smol::block_on(async {
        let directory = TempDir::new().expect("temporary directory is created");
        let account = account_id();
        let cached_folder = folder(&account);
        let folder_reference = cached_folder.reference().clone();
        let started_at = UNIX_EPOCH + Duration::from_secs(1_800_000_000);
        let initial_page = MessageDeltaPage::new(
            vec![MessageDeltaChange::Upsert {
                id: message_id(),
                patch: complete_patch("Synthetic message".to_owned(), started_at),
            }],
            MessageDeltaProgress::Complete(MessageDeltaLink::from_opaque(
                "https://graph.microsoft.com/v1.0/messages?$deltatoken=synthetic-initial"
                    .to_owned(),
            )),
        );
        let recovery_page = MessageDeltaPage::new(
            Vec::new(),
            MessageDeltaProgress::Complete(MessageDeltaLink::from_opaque(
                "https://graph.microsoft.com/v1.0/messages?$deltatoken=synthetic-reconciled"
                    .to_owned(),
            )),
        );
        let mut provider = FixtureProvider::new(
            account.clone(),
            vec![cached_folder],
            [
                Ok(page_response(initial_page)),
                Ok(page_response(recovery_page)),
            ],
            Err(MailOperationError::ServiceUnavailable),
        );
        provider.read_state_result = Err(MailOperationError::MessageUpdateOutcomeUnknown);
        let updates = Arc::clone(&provider.read_state_updates);
        let cache = open_cache(&directory, account.clone()).await;
        let workflow = MailWorkflow::new(account.clone(), provider, cache.clone());
        workflow
            .synchronize_account(started_at, &ignore_sync_progress)
            .await
            .expect("synthetic message is cached before its read-state action");

        assert_eq!(
            workflow
                .set_message_read_state(&folder_reference, &message_id(), ReadState::Read)
                .await,
            Err(MailWorkflowError::Provider(
                MailOperationError::MessageUpdateOutcomeUnknown
            ))
        );
        assert!(
            cache
                .folder_write_sync_required(&folder_reference)
                .await
                .expect("unknown outcome keeps the recovery marker")
        );
        assert_eq!(
            workflow
                .set_message_read_state(&folder_reference, &message_id(), ReadState::Read)
                .await,
            Err(MailWorkflowError::FolderSyncRequired)
        );
        assert_eq!(
            updates
                .lock()
                .expect("synthetic read-state update log mutex is healthy")
                .len(),
            1
        );
        workflow
            .synchronize_account(started_at + Duration::from_secs(1), &ignore_sync_progress)
            .await
            .expect("a complete delta round reconciles the unknown update");
        assert!(
            !cache
                .folder_write_sync_required(&folder_reference)
                .await
                .expect("completed delta round clears the recovery marker")
        );
        assert_eq!(
            cache
                .message_read_state(&folder_reference, &message_id())
                .await
                .expect("message remains readable after reconciliation"),
            Some(ReadState::Unread)
        );

        drop(workflow);
        cache.close_for_tests().await;
    });
}

#[test]
fn follow_up_flag_write_reserves_folder_until_confirmation_and_atomic_cache_commit() {
    smol::block_on(async {
        let directory = TempDir::new().expect("temporary directory is created");
        let account = account_id();
        let cached_folder = folder(&account);
        let folder_reference = cached_folder.reference().clone();
        let started_at = UNIX_EPOCH + Duration::from_secs(1_800_000_000);
        let mut patch = complete_patch("Synthetic message".to_owned(), started_at);
        patch.set_follow_up_flag_status(Some(FollowUpFlagStatus::NotFlagged));
        let page = MessageDeltaPage::new(
            vec![MessageDeltaChange::Upsert {
                id: message_id(),
                patch,
            }],
            MessageDeltaProgress::Complete(MessageDeltaLink::from_opaque(
                "https://graph.microsoft.com/v1.0/messages?$deltatoken=synthetic-initial"
                    .to_owned(),
            )),
        );
        let provider = FixtureProvider::new(
            account.clone(),
            vec![cached_folder],
            [Ok(page_response(page))],
            Err(MailOperationError::ServiceUnavailable),
        );
        let (update_started, release_update) = provider.hold_next_follow_up_flag();
        let updates = Arc::clone(&provider.follow_up_flag_updates);
        let cache = open_cache(&directory, account.clone()).await;
        let workflow = Arc::new(MailWorkflow::new(account.clone(), provider, cache.clone()));
        workflow
            .synchronize_account(started_at, &ignore_sync_progress)
            .await
            .expect("synthetic message is cached before its flag action");

        let executor = smol::Executor::new();
        let update_workflow = Arc::clone(&workflow);
        let update_folder = folder_reference.clone();
        let (update_result, sync_result, staged_marker) = smol::block_on(executor.run(async {
            let update_task = executor.spawn(async move {
                update_workflow
                    .set_message_follow_up_flag_status(
                        &update_folder,
                        &message_id(),
                        FollowUpFlagStatus::Flagged,
                    )
                    .await
            });
            update_started
                .recv()
                .await
                .expect("synthetic provider waits before confirming the flag write");
            let staged_marker = cache
                .folder_write_sync_required(&folder_reference)
                .await
                .expect("recovery marker is readable while the PATCH is pending");
            let sync_result = workflow
                .synchronize_account(started_at + Duration::from_secs(1), &ignore_sync_progress)
                .await;
            release_update
                .send(())
                .await
                .expect("synthetic provider releases its confirmation");
            (update_task.await, sync_result, staged_marker)
        }));

        assert!(staged_marker);
        assert_eq!(sync_result, Err(MailWorkflowError::OperationInProgress));
        assert_eq!(
            update_result.expect("flag update completes"),
            einfach_mail_application::FollowUpFlagUpdateOutcome::ConfirmedAndCached(
                FollowUpFlagStatus::Flagged
            )
        );
        assert!(
            !cache
                .folder_write_sync_required(&folder_reference)
                .await
                .expect("confirmed cache update clears its recovery marker")
        );
        assert_eq!(
            cache
                .read_message(&folder_reference, &message_id())
                .await
                .expect("updated message remains readable")
                .and_then(|(message, _)| message.metadata().follow_up_flag_status()),
            Some(FollowUpFlagStatus::Flagged)
        );
        assert_eq!(
            updates
                .lock()
                .expect("synthetic flag update log mutex is healthy")
                .as_slice(),
            [(message_id(), FollowUpFlagStatus::Flagged)]
        );

        drop(workflow);
        cache.close_for_tests().await;
    });
}

#[test]
fn definite_follow_up_flag_rejection_clears_marker_without_changing_cached_status() {
    smol::block_on(async {
        let directory = TempDir::new().expect("temporary directory is created");
        let account = account_id();
        let cached_folder = folder(&account);
        let folder_reference = cached_folder.reference().clone();
        let started_at = UNIX_EPOCH + Duration::from_secs(1_800_000_000);
        let mut patch = complete_patch("Synthetic message".to_owned(), started_at);
        patch.set_follow_up_flag_status(Some(FollowUpFlagStatus::NotFlagged));
        let page = MessageDeltaPage::new(
            vec![MessageDeltaChange::Upsert {
                id: message_id(),
                patch,
            }],
            MessageDeltaProgress::Complete(MessageDeltaLink::from_opaque(
                "https://graph.microsoft.com/v1.0/messages?$deltatoken=synthetic-initial"
                    .to_owned(),
            )),
        );
        let mut provider = FixtureProvider::new(
            account.clone(),
            vec![cached_folder],
            [Ok(page_response(page))],
            Err(MailOperationError::ServiceUnavailable),
        );
        provider.follow_up_flag_response = FollowUpFlagResponse::Deny;
        let cache = open_cache(&directory, account.clone()).await;
        let workflow = MailWorkflow::new(account.clone(), provider, cache.clone());
        workflow
            .synchronize_account(started_at, &ignore_sync_progress)
            .await
            .expect("synthetic message is cached before its flag action");

        assert_eq!(
            workflow
                .set_message_follow_up_flag_status(
                    &folder_reference,
                    &message_id(),
                    FollowUpFlagStatus::Flagged,
                )
                .await,
            Err(MailWorkflowError::Provider(
                MailOperationError::AccessDenied
            ))
        );
        assert!(
            !cache
                .folder_write_sync_required(&folder_reference)
                .await
                .expect("definite rejection clears its recovery marker")
        );
        assert_eq!(
            cache
                .read_message(&folder_reference, &message_id())
                .await
                .expect("cached state remains readable after rejection")
                .and_then(|(message, _)| message.metadata().follow_up_flag_status()),
            Some(FollowUpFlagStatus::NotFlagged)
        );

        drop(workflow);
        cache.close_for_tests().await;
    });
}

#[test]
fn unknown_follow_up_flag_outcome_survives_reopen_until_a_complete_delta_round() {
    smol::block_on(async {
        let directory = TempDir::new().expect("temporary directory is created");
        let account = account_id();
        let cached_folder = folder(&account);
        let folder_reference = cached_folder.reference().clone();
        let started_at = UNIX_EPOCH + Duration::from_secs(1_800_000_000);
        let mut patch = complete_patch("Synthetic message".to_owned(), started_at);
        patch.set_follow_up_flag_status(Some(FollowUpFlagStatus::NotFlagged));
        let initial_page = MessageDeltaPage::new(
            vec![MessageDeltaChange::Upsert {
                id: message_id(),
                patch,
            }],
            MessageDeltaProgress::Complete(MessageDeltaLink::from_opaque(
                "https://graph.microsoft.com/v1.0/messages?$deltatoken=synthetic-initial"
                    .to_owned(),
            )),
        );
        let mut provider = FixtureProvider::new(
            account.clone(),
            vec![cached_folder.clone()],
            [Ok(page_response(initial_page))],
            Err(MailOperationError::ServiceUnavailable),
        );
        provider.follow_up_flag_response = FollowUpFlagResponse::Unknown;
        let updates = Arc::clone(&provider.follow_up_flag_updates);
        let cache = open_cache(&directory, account.clone()).await;
        let workflow = MailWorkflow::new(account.clone(), provider, cache.clone());
        workflow
            .synchronize_account(started_at, &ignore_sync_progress)
            .await
            .expect("synthetic message is cached before its flag action");

        assert_eq!(
            workflow
                .set_message_follow_up_flag_status(
                    &folder_reference,
                    &message_id(),
                    FollowUpFlagStatus::Flagged,
                )
                .await,
            Err(MailWorkflowError::Provider(
                MailOperationError::MessageUpdateOutcomeUnknown
            ))
        );
        assert!(
            cache
                .folder_write_sync_required(&folder_reference)
                .await
                .expect("unknown outcome keeps the recovery marker")
        );
        assert_eq!(
            workflow
                .set_message_follow_up_flag_status(
                    &folder_reference,
                    &message_id(),
                    FollowUpFlagStatus::Flagged,
                )
                .await,
            Err(MailWorkflowError::FolderSyncRequired)
        );
        assert_eq!(
            updates
                .lock()
                .expect("synthetic flag update log mutex is healthy")
                .len(),
            1
        );
        drop(workflow);
        cache.close_for_tests().await;

        let reopened = open_cache(&directory, account.clone()).await;
        assert!(
            reopened
                .folder_write_sync_required(&folder_reference)
                .await
                .expect("recovery marker survives cache reopen")
        );
        let final_page = MessageDeltaPage::new(
            Vec::new(),
            MessageDeltaProgress::Complete(MessageDeltaLink::from_opaque(
                "https://graph.microsoft.com/v1.0/messages?$deltatoken=synthetic-reconciled"
                    .to_owned(),
            )),
        );
        let recovery_workflow = MailWorkflow::new(
            account.clone(),
            FixtureProvider::new(
                account.clone(),
                vec![cached_folder],
                [Ok(page_response(final_page))],
                Err(MailOperationError::ServiceUnavailable),
            ),
            reopened.clone(),
        );
        recovery_workflow
            .synchronize_account(started_at + Duration::from_secs(1), &ignore_sync_progress)
            .await
            .expect("a complete delta round reconciles the unknown update");
        assert!(
            !reopened
                .folder_write_sync_required(&folder_reference)
                .await
                .expect("completed delta round clears the recovery marker")
        );
        assert_eq!(
            reopened
                .read_message(&folder_reference, &message_id())
                .await
                .expect("message remains readable after reconciliation")
                .and_then(|(message, _)| message.metadata().follow_up_flag_status()),
            Some(FollowUpFlagStatus::NotFlagged)
        );

        drop(recovery_workflow);
        reopened.close_for_tests().await;
    });
}

#[test]
fn failure_to_commit_flag_recovery_marker_prevents_provider_dispatch() {
    smol::block_on(async {
        let directory = TempDir::new().expect("temporary directory is created");
        let account = account_id();
        let cached_folder = folder(&account);
        let folder_reference = cached_folder.reference().clone();
        let started_at = UNIX_EPOCH + Duration::from_secs(1_800_000_000);
        let page = MessageDeltaPage::new(
            vec![MessageDeltaChange::Upsert {
                id: message_id(),
                patch: complete_patch("Synthetic message".to_owned(), started_at),
            }],
            MessageDeltaProgress::Complete(MessageDeltaLink::from_opaque(
                "https://graph.microsoft.com/v1.0/messages?$deltatoken=synthetic-initial"
                    .to_owned(),
            )),
        );
        let provider = FixtureProvider::new(
            account.clone(),
            vec![cached_folder],
            [Ok(page_response(page))],
            Err(MailOperationError::ServiceUnavailable),
        );
        let updates = Arc::clone(&provider.follow_up_flag_updates);
        let cache = open_cache(&directory, account.clone()).await;
        let workflow = MailWorkflow::new(account.clone(), provider, cache.clone());
        workflow
            .synchronize_account(started_at, &ignore_sync_progress)
            .await
            .expect("synthetic message is cached before the flag action");
        cache
            .execute_batch_for_tests(
                "CREATE TRIGGER fail_flag_marker_insert
                 BEFORE INSERT ON mail_folder_write_sync_requirement
                 BEGIN SELECT RAISE(ABORT, 'synthetic marker failure'); END;",
            )
            .await
            .expect("synthetic failure trigger is installed");

        assert_eq!(
            workflow
                .set_message_follow_up_flag_status(
                    &folder_reference,
                    &message_id(),
                    FollowUpFlagStatus::Flagged,
                )
                .await,
            Err(MailWorkflowError::Cache(MailCacheError::Unavailable))
        );
        assert!(
            updates
                .lock()
                .expect("synthetic flag update log mutex is healthy")
                .is_empty()
        );
        assert!(
            !cache
                .folder_write_sync_required(&folder_reference)
                .await
                .expect("failed marker transaction leaves no recovery marker")
        );

        drop(workflow);
        cache.close_for_tests().await;
    });
}

#[test]
fn confirmed_flag_with_a_cache_failure_keeps_the_marker() {
    smol::block_on(async {
        let directory = TempDir::new().expect("temporary directory is created");
        let account = account_id();
        let cached_folder = folder(&account);
        let folder_reference = cached_folder.reference().clone();
        let started_at = UNIX_EPOCH + Duration::from_secs(1_800_000_000);
        let page = MessageDeltaPage::new(
            vec![MessageDeltaChange::Upsert {
                id: message_id(),
                patch: complete_patch("Synthetic message".to_owned(), started_at),
            }],
            MessageDeltaProgress::Complete(MessageDeltaLink::from_opaque(
                "https://graph.microsoft.com/v1.0/messages?$deltatoken=synthetic-initial"
                    .to_owned(),
            )),
        );
        let provider = FixtureProvider::new(
            account.clone(),
            vec![cached_folder],
            [Ok(page_response(page))],
            Err(MailOperationError::ServiceUnavailable),
        );
        let updates = Arc::clone(&provider.follow_up_flag_updates);
        let cache = open_cache(&directory, account.clone()).await;
        let workflow = MailWorkflow::new(account.clone(), provider, cache.clone());
        workflow
            .synchronize_account(started_at, &ignore_sync_progress)
            .await
            .expect("synthetic message is cached before the flag action");
        cache
            .execute_batch_for_tests(
                "CREATE TRIGGER fail_flag_cache_update
                 BEFORE UPDATE OF flag_status ON mail_messages
                 BEGIN SELECT RAISE(ABORT, 'synthetic flag cache failure'); END;",
            )
            .await
            .expect("synthetic failure trigger is installed");

        assert_eq!(
            workflow
                .set_message_follow_up_flag_status(
                    &folder_reference,
                    &message_id(),
                    FollowUpFlagStatus::Flagged,
                )
                .await,
            Ok(
                einfach_mail_application::FollowUpFlagUpdateOutcome::ConfirmedNeedsSync {
                    status: FollowUpFlagStatus::Flagged,
                    cache_error: MailCacheError::Unavailable,
                }
            )
        );
        assert!(
            cache
                .folder_write_sync_required(&folder_reference)
                .await
                .expect("the marker stays readable after the failed cache update")
        );
        assert_eq!(
            updates
                .lock()
                .expect("synthetic flag update log mutex is healthy")
                .as_slice(),
            [(message_id(), FollowUpFlagStatus::Flagged)]
        );

        drop(workflow);
        cache.close_for_tests().await;
    });
}

type FixtureWorkflow = MailWorkflow<FixtureProvider, SqliteAccountCache>;

struct FieldWriteSyncFixture {
    directory: TempDir,
    account: AccountId,
    inbox: FolderReference,
    archive: FolderReference,
    provider: FixtureProvider,
}

impl FieldWriteSyncFixture {
    fn new(move_result: Result<(), MailOperationError>) -> Self {
        let directory = TempDir::new().expect("temporary directory is created");
        let account = account_id();
        let inbox = folder(&account);
        let archive = archive_folder(&account);
        let started_at = UNIX_EPOCH + Duration::from_secs(1_800_000_000);
        let cached_page = MessageDeltaPage::new(
            vec![MessageDeltaChange::Upsert {
                id: message_id(),
                patch: complete_patch("Synthetic message".to_owned(), started_at),
            }],
            MessageDeltaProgress::Complete(MessageDeltaLink::from_opaque(
                "https://graph.microsoft.com/v1.0/messages?$deltatoken=synthetic-inbox".to_owned(),
            )),
        );
        let unchanged_page = |token: &str| {
            MessageDeltaPage::new(
                Vec::new(),
                MessageDeltaProgress::Complete(MessageDeltaLink::from_opaque(format!(
                    "https://graph.microsoft.com/v1.0/messages?$deltatoken={token}"
                ))),
            )
        };
        let provider = FixtureProvider::new(
            account.clone(),
            vec![inbox.clone(), archive.clone()],
            [
                Ok(page_response(cached_page)),
                Ok(page_response(unchanged_page("synthetic-archive"))),
                Ok(page_response(unchanged_page("synthetic-inbox-next"))),
                Ok(page_response(unchanged_page("synthetic-archive-next"))),
            ],
            Err(MailOperationError::ServiceUnavailable),
        );
        *provider
            .move_result
            .lock()
            .expect("synthetic move result mutex is not poisoned") = move_result;
        Self {
            directory,
            account,
            inbox: inbox.reference().clone(),
            archive: archive.reference().clone(),
            provider,
        }
    }

    async fn open_session(&self) -> (FixtureWorkflow, SqliteAccountCache) {
        let cache = open_cache(&self.directory, self.account.clone()).await;
        let workflow =
            MailWorkflow::new(self.account.clone(), self.provider.clone(), cache.clone());
        (workflow, cache)
    }

    async fn sync(workflow: &FixtureWorkflow) {
        workflow
            .synchronize_account(
                UNIX_EPOCH + Duration::from_secs(1_800_000_000),
                &ignore_sync_progress,
            )
            .await
            .expect("synthetic account sync completes");
    }

    async fn unknown_move(&self, workflow: &FixtureWorkflow) {
        assert_eq!(
            workflow
                .move_message(&self.inbox, &message_id(), &self.archive)
                .await,
            Err(MailWorkflowError::Provider(
                MailOperationError::MoveOutcomeUnknown
            ))
        );
    }

    fn field_write_count(&self) -> usize {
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
    }

    async fn assert_field_writes_are_refused(
        &self,
        workflow: &FixtureWorkflow,
        cache: &SqliteAccountCache,
    ) {
        assert_eq!(
            workflow
                .set_message_read_state(&self.inbox, &message_id(), ReadState::Read)
                .await,
            Err(MailWorkflowError::AccountSyncRequired)
        );
        assert_eq!(
            workflow
                .set_message_follow_up_flag_status(
                    &self.inbox,
                    &message_id(),
                    FollowUpFlagStatus::Flagged,
                )
                .await,
            Err(MailWorkflowError::AccountSyncRequired)
        );
        assert!(
            !cache
                .folder_write_sync_required(&self.inbox)
                .await
                .expect("folder marker is readable"),
            "a refused field write commits no marker"
        );
        assert_eq!(
            self.field_write_count(),
            0,
            "the provider received no write"
        );
    }

    async fn assert_field_writes_succeed(&self, workflow: &FixtureWorkflow) {
        assert_eq!(
            workflow
                .set_message_read_state(&self.inbox, &message_id(), ReadState::Read)
                .await,
            Ok(
                einfach_mail_application::ReadStateUpdateOutcome::ConfirmedAndCached(
                    ReadState::Read
                )
            )
        );
        assert_eq!(
            workflow
                .set_message_follow_up_flag_status(
                    &self.inbox,
                    &message_id(),
                    FollowUpFlagStatus::Flagged,
                )
                .await,
            Ok(
                einfach_mail_application::FollowUpFlagUpdateOutcome::ConfirmedAndCached(
                    FollowUpFlagStatus::Flagged
                )
            )
        );
        assert_eq!(self.field_write_count(), 2);
    }
}

#[test]
fn field_writes_wait_for_an_account_sync_after_an_unknown_move() {
    smol::block_on(async {
        let fixture = FieldWriteSyncFixture::new(Err(MailOperationError::MoveOutcomeUnknown));
        let (workflow, cache) = fixture.open_session().await;
        FieldWriteSyncFixture::sync(&workflow).await;
        fixture.unknown_move(&workflow).await;

        fixture
            .assert_field_writes_are_refused(&workflow, &cache)
            .await;

        FieldWriteSyncFixture::sync(&workflow).await;
        fixture.assert_field_writes_succeed(&workflow).await;

        drop(workflow);
        cache.close_for_tests().await;
    });
}

#[test]
fn field_writes_are_not_blocked_after_a_sync_and_before_any_uncertain_move() {
    smol::block_on(async {
        let fixture = FieldWriteSyncFixture::new(Ok(()));
        let (workflow, cache) = fixture.open_session().await;
        FieldWriteSyncFixture::sync(&workflow).await;

        fixture.assert_field_writes_succeed(&workflow).await;

        drop(workflow);
        cache.close_for_tests().await;
    });
}

#[test]
fn field_writes_need_one_account_sync_in_a_new_session() {
    smol::block_on(async {
        let fixture = FieldWriteSyncFixture::new(Err(MailOperationError::MoveOutcomeUnknown));
        let (workflow, cache) = fixture.open_session().await;
        FieldWriteSyncFixture::sync(&workflow).await;
        fixture.unknown_move(&workflow).await;
        drop(workflow);
        cache.close_for_tests().await;

        let (restarted, reopened) = fixture.open_session().await;
        fixture
            .assert_field_writes_are_refused(&restarted, &reopened)
            .await;

        FieldWriteSyncFixture::sync(&restarted).await;
        fixture.assert_field_writes_succeed(&restarted).await;

        drop(restarted);
        reopened.close_for_tests().await;
    });
}

#[test]
fn field_writes_are_refused_in_a_new_session_that_has_not_synced() {
    smol::block_on(async {
        let fixture = FieldWriteSyncFixture::new(Ok(()));
        let (workflow, cache) = fixture.open_session().await;
        FieldWriteSyncFixture::sync(&workflow).await;
        drop(workflow);
        cache.close_for_tests().await;

        let (restarted, reopened) = fixture.open_session().await;
        fixture
            .assert_field_writes_are_refused(&restarted, &reopened)
            .await;

        drop(restarted);
        reopened.close_for_tests().await;
    });
}
