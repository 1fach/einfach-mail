use super::*;

#[test]
fn copy_outcome_unknown_preserves_error_and_requires_account_sync() {
    smol::block_on(async {
        let fixture = CopyFixture::open(
            MailCapabilities::full_access(),
            Err(MailOperationError::CopyOutcomeUnknown),
            complete_patch(
                "Synthetic source".to_owned(),
                UNIX_EPOCH + Duration::from_secs(STARTED_AT_SECS),
            ),
            Vec::new(),
            empty_account_sync_pages("copy-unknown-recovery"),
        )
        .await;

        assert_eq!(
            fixture
                .workflow
                .copy_message(&fixture.source, &message_id(), &fixture.destination)
                .await,
            Err(MailWorkflowError::Provider(
                MailOperationError::CopyOutcomeUnknown
            ))
        );
        assert_eq!(
            fixture
                .workflow
                .set_message_read_state(&fixture.source, &message_id(), ReadState::Read)
                .await,
            Err(MailWorkflowError::AccountSyncRequired)
        );
        fixture
            .workflow
            .synchronize_account(
                fixture.started_at + Duration::from_secs(1),
                &ignore_sync_progress,
            )
            .await
            .expect("successful account sync resolves the uncertain copy");
        assert!(matches!(
            fixture
                .workflow
                .set_message_read_state(&fixture.source, &message_id(), ReadState::Read)
                .await,
            Ok(ReadStateUpdateOutcome::ConfirmedAndCached(ReadState::Read))
        ));
        fixture.close().await;
    });
}
#[test]
fn copy_future_dropped_after_provider_dispatch_requires_account_sync() {
    smol::block_on(async {
        let fixture = CopyFixture::open(
            MailCapabilities::full_access(),
            Ok(copy_message_id()),
            complete_patch(
                "Synthetic source".to_owned(),
                UNIX_EPOCH + Duration::from_secs(STARTED_AT_SECS),
            ),
            Vec::new(),
            empty_account_sync_pages("copy-cancel-recovery"),
        )
        .await;
        let (copy_started, _release_copy) = fixture.provider.hold_next_message_copy();
        let copy_calls = Arc::clone(&fixture.provider.message_copies);
        let workflow = Arc::clone(&fixture.workflow);
        let source = fixture.source.clone();
        let destination = fixture.destination.clone();
        let executor = smol::Executor::new();
        let (copy_count, blocked, source_still_cached, destination_missing) = executor
            .run(async {
                let copy_task = executor.spawn(async move {
                    workflow
                        .copy_message(&source, &message_id(), &destination)
                        .await
                });
                copy_started
                    .recv()
                    .await
                    .expect("provider dispatch begins and remains pending");
                assert!(copy_task.cancel().await.is_none());
                let blocked = fixture
                    .workflow
                    .set_message_read_state(&fixture.source, &message_id(), ReadState::Read)
                    .await;
                let source_still_cached = fixture
                    .cache
                    .read_message(&fixture.source, &message_id())
                    .await
                    .expect("source read succeeds")
                    .is_some();
                let destination_missing = fixture
                    .cache
                    .read_message(&fixture.destination, &copy_message_id())
                    .await
                    .expect("destination read succeeds")
                    .is_none();
                (
                    copy_calls
                        .lock()
                        .expect("copy call log mutex is healthy")
                        .len(),
                    blocked,
                    source_still_cached,
                    destination_missing,
                )
            })
            .await;

        assert_eq!(copy_count, 1);
        assert_eq!(blocked, Err(MailWorkflowError::AccountSyncRequired));
        assert!(source_still_cached);
        assert!(destination_missing);
        fixture
            .workflow
            .synchronize_account(
                fixture.started_at + Duration::from_secs(1),
                &ignore_sync_progress,
            )
            .await
            .expect("successful account sync clears cancellation recovery");
        assert!(matches!(
            fixture
                .workflow
                .set_message_read_state(&fixture.source, &message_id(), ReadState::Read)
                .await,
            Ok(ReadStateUpdateOutcome::ConfirmedAndCached(ReadState::Read))
        ));
        fixture.close().await;
    });
}
#[test]
fn copy_confirmed_cache_failure_returns_confirmed_needs_sync() {
    smol::block_on(async {
        let fixture = CopyFixture::open(
            MailCapabilities::full_access(),
            Ok(copy_message_id()),
            complete_patch(
                "Synthetic source".to_owned(),
                UNIX_EPOCH + Duration::from_secs(STARTED_AT_SECS),
            ),
            Vec::new(),
            empty_account_sync_pages("copy-cache-recovery"),
        )
        .await;
        fixture
            .cache
            .execute_batch_for_tests(&format!(
                "CREATE TRIGGER fail_synthetic_copy_insert BEFORE INSERT ON mail_messages \
                 WHEN NEW.message_id = '{COPY_MESSAGE_ID}' BEGIN SELECT RAISE(ABORT, 'synthetic cache failure'); END;"
            ))
            .await
            .expect("synthetic cache failure trigger is installed");

        assert_eq!(
            fixture
                .workflow
                .copy_message(&fixture.source, &message_id(), &fixture.destination)
                .await,
            Ok(MessageCopyOutcome::ConfirmedNeedsSync)
        );
        assert!(
            fixture
                .cache
                .read_message(&fixture.source, &message_id())
                .await
                .expect("source remains readable after the cache error")
                .is_some()
        );
        assert_eq!(
            fixture
                .workflow
                .set_message_read_state(&fixture.source, &message_id(), ReadState::Read)
                .await,
            Err(MailWorkflowError::AccountSyncRequired)
        );
        fixture
            .cache
            .execute_batch_for_tests("DROP TRIGGER fail_synthetic_copy_insert;")
            .await
            .expect("synthetic failure trigger is removed");
        fixture
            .workflow
            .synchronize_account(
                fixture.started_at + Duration::from_secs(1),
                &ignore_sync_progress,
            )
            .await
            .expect("account sync completes after the cache failure trigger is removed");
        fixture.close().await;
    });
}
#[test]
fn copy_near_persisted_90_day_cutoff_survives_destination_delta_without_duplicate() {
    smol::block_on(async {
        let started_at = UNIX_EPOCH + Duration::from_secs(STARTED_AT_SECS);
        let initial_cutoff = started_at - Duration::from_secs(90 * 24 * 60 * 60);
        let just_inside_cutoff = initial_cutoff + Duration::from_secs(1);
        let follow_up = [
            completed_page("copy-cutoff-source", Vec::new()),
            completed_page(
                "copy-cutoff-destination",
                vec![upsert(
                    copy_message_id(),
                    complete_patch("Synthetic delta copy".to_owned(), just_inside_cutoff),
                )],
            ),
        ];
        let fixture = CopyFixture::open(
            MailCapabilities::full_access(),
            Ok(copy_message_id()),
            complete_patch(
                "Synthetic near-cutoff source".to_owned(),
                just_inside_cutoff,
            ),
            Vec::new(),
            follow_up,
        )
        .await;
        let persisted = fixture
            .workflow
            .cached_sync_state(&fixture.destination)
            .await
            .expect("destination sync state is readable")
            .expect("destination sync scope is persisted");
        assert_eq!(persisted.cutoff(), initial_cutoff);
        assert_eq!(
            fixture
                .workflow
                .copy_message(&fixture.source, &message_id(), &fixture.destination)
                .await,
            Ok(MessageCopyOutcome::ConfirmedAndCached)
        );

        fixture
            .workflow
            .synchronize_account(
                started_at + Duration::from_secs(10 * 24 * 60 * 60),
                &ignore_sync_progress,
            )
            .await
            .expect("destination delta sync completes using the persisted cutoff");
        let destination_messages = fixture
            .workflow
            .list_cached_messages(&fixture.destination)
            .await
            .expect("destination messages remain readable");
        assert_eq!(destination_messages.len(), 1);
        assert_eq!(destination_messages[0].id(), &copy_message_id());
        assert_eq!(
            destination_messages[0].metadata().received_at(),
            &just_inside_cutoff
        );
        assert!(
            fixture
                .cache
                .read_message(&fixture.source, &message_id())
                .await
                .expect("source remains readable")
                .is_some()
        );
        fixture.close().await;
    });
}
