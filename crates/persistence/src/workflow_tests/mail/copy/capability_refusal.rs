use super::*;

#[test]
fn ews_copy_workflow_refuses_when_action_is_unavailable() {
    smol::block_on(async {
        let fixture = CopyFixture::open(
            no_copy_capabilities(),
            Ok(copy_message_id()),
            complete_patch(
                "Synthetic source".to_owned(),
                UNIX_EPOCH + Duration::from_secs(STARTED_AT_SECS),
            ),
            Vec::new(),
            [],
        )
        .await;
        let source_body =
            MessageBody::new(MessageBodyType::Text, "Synthetic cached body".to_owned());
        fixture
            .cache
            .store_message_body(&fixture.source, &message_id(), source_body.clone())
            .await
            .expect("synthetic source body is cached");
        let source_before = fixture
            .cache
            .read_message(&fixture.source, &message_id())
            .await
            .expect("source is readable")
            .expect("source is cached");
        let write_recovery_before = (
            fixture
                .cache
                .folder_write_sync_required(&fixture.source)
                .await
                .expect("source write-recovery state is readable"),
            fixture
                .cache
                .folder_write_sync_required(&fixture.destination)
                .await
                .expect("destination write-recovery state is readable"),
        );
        assert_eq!(source_before.1, Some(source_body));
        assert_eq!(write_recovery_before, (false, false));

        assert_eq!(
            fixture
                .workflow
                .copy_message(&fixture.source, &message_id(), &fixture.destination)
                .await,
            Err(MailWorkflowError::Provider(
                MailOperationError::UnsupportedOperation
            ))
        );
        assert!(
            fixture
                .provider
                .message_copies
                .lock()
                .expect("copy call log mutex is healthy")
                .is_empty()
        );
        assert!(
            fixture
                .provider
                .junk_status_provider_calls
                .lock()
                .expect("provider call log mutex is healthy")
                .iter()
                .all(|call| *call == "mail_capabilities")
        );
        assert_eq!(
            fixture
                .cache
                .read_message(&fixture.source, &message_id())
                .await
                .expect("source remains readable"),
            Some(source_before)
        );
        assert_eq!(
            (
                fixture
                    .cache
                    .folder_write_sync_required(&fixture.source)
                    .await
                    .expect("source write-recovery state remains readable"),
                fixture
                    .cache
                    .folder_write_sync_required(&fixture.destination)
                    .await
                    .expect("destination write-recovery state remains readable"),
            ),
            write_recovery_before
        );
        assert_eq!(
            fixture
                .cache
                .read_message(&fixture.destination, &copy_message_id())
                .await
                .expect("destination lookup succeeds"),
            None
        );
        fixture.close().await;
    });
}
#[test]
fn unsupported_copy_capability_lookup_does_not_reserve_folders() {
    smol::block_on(async {
        let fixture = CopyFixture::open(
            no_copy_capabilities(),
            Ok(copy_message_id()),
            complete_patch(
                "Synthetic source".to_owned(),
                UNIX_EPOCH + Duration::from_secs(STARTED_AT_SECS),
            ),
            Vec::new(),
            [],
        )
        .await;
        let (capability_lookup_started, release_capability_lookup) =
            fixture.provider.hold_next_mail_capabilities();
        let executor = smol::Executor::new();
        let workflow = Arc::clone(&fixture.workflow);
        let source = fixture.source.clone();
        let destination = fixture.destination.clone();
        let copy_task = executor.spawn(async move {
            workflow
                .copy_message(&source, &message_id(), &destination)
                .await
        });
        let (copy_result, read_result) = executor
            .run(async {
                capability_lookup_started
                    .recv()
                    .await
                    .expect("Copy capability lookup is held pending");
                let read_result = fixture
                    .workflow
                    .set_message_read_state(&fixture.source, &message_id(), ReadState::Read)
                    .await;
                release_capability_lookup
                    .send(())
                    .await
                    .expect("Copy capability lookup is released");
                (copy_task.await, read_result)
            })
            .await;

        assert_eq!(
            copy_result,
            Err(MailWorkflowError::Provider(
                MailOperationError::UnsupportedOperation
            ))
        );
        assert!(matches!(
            read_result,
            Ok(ReadStateUpdateOutcome::ConfirmedAndCached(ReadState::Read))
        ));
        assert!(
            fixture
                .provider
                .message_copies
                .lock()
                .expect("copy call log mutex is healthy")
                .is_empty()
        );
        fixture.close().await;
    });
}
