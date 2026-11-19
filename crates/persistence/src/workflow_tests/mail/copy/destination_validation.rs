use super::*;

#[test]
fn copy_rejects_same_folder_destination_before_provider() {
    smol::block_on(async {
        let fixture = CopyFixture::open(
            MailCapabilities::full_access(),
            Ok(copy_message_id()),
            complete_patch(
                "Synthetic source".to_owned(),
                UNIX_EPOCH + Duration::from_secs(STARTED_AT_SECS),
            ),
            Vec::new(),
            [],
        )
        .await;
        let source_before = fixture
            .cache
            .read_message(&fixture.source, &message_id())
            .await
            .expect("source is readable");

        assert_eq!(
            fixture
                .workflow
                .copy_message(&fixture.source, &message_id(), &fixture.source)
                .await,
            Err(MailWorkflowError::InvalidCopyDestination)
        );
        assert!(
            fixture
                .provider
                .junk_status_provider_calls
                .lock()
                .expect("provider call log mutex is healthy")
                .is_empty()
        );
        assert!(
            fixture
                .provider
                .message_copies
                .lock()
                .expect("copy call log mutex is healthy")
                .is_empty()
        );
        assert_eq!(
            fixture
                .cache
                .read_message(&fixture.source, &message_id())
                .await
                .expect("source remains readable"),
            source_before
        );
        fixture.close().await;
    });
}
#[test]
fn copy_rejects_cross_account_destination_before_provider() {
    smol::block_on(async {
        let fixture = CopyFixture::open(
            MailCapabilities::full_access(),
            Ok(copy_message_id()),
            complete_patch(
                "Synthetic source".to_owned(),
                UNIX_EPOCH + Duration::from_secs(STARTED_AT_SECS),
            ),
            Vec::new(),
            [],
        )
        .await;
        let other_account = AccountId::try_from("synthetic-other-account".to_owned())
            .expect("synthetic account ID is valid");
        let destination = FolderReference::new(
            other_account,
            FolderId::try_from("folder-archive".to_owned()).expect("synthetic folder ID is valid"),
        );
        let source_before = fixture
            .cache
            .read_message(&fixture.source, &message_id())
            .await
            .expect("source is readable");

        assert_eq!(
            fixture
                .workflow
                .copy_message(&fixture.source, &message_id(), &destination)
                .await,
            Err(MailWorkflowError::AccountMismatch)
        );
        assert!(
            fixture
                .provider
                .junk_status_provider_calls
                .lock()
                .expect("provider call log mutex is healthy")
                .is_empty()
        );
        assert!(
            fixture
                .provider
                .message_copies
                .lock()
                .expect("copy call log mutex is healthy")
                .is_empty()
        );
        assert_eq!(
            fixture
                .cache
                .read_message(&fixture.source, &message_id())
                .await
                .expect("source remains readable"),
            source_before
        );
        fixture.close().await;
    });
}
#[test]
fn copy_rejects_invisible_destination_before_provider() {
    smol::block_on(async {
        let fixture = CopyFixture::open(
            MailCapabilities::full_access(),
            Ok(copy_message_id()),
            complete_patch(
                "Synthetic source".to_owned(),
                UNIX_EPOCH + Duration::from_secs(STARTED_AT_SECS),
            ),
            Vec::new(),
            [],
        )
        .await;
        let hidden = FolderReference::new(
            fixture.account.clone(),
            FolderId::try_from("synthetic-hidden-folder".to_owned())
                .expect("synthetic folder ID is valid"),
        );
        let source_before = fixture
            .cache
            .read_message(&fixture.source, &message_id())
            .await
            .expect("source is readable");

        assert_eq!(
            fixture
                .workflow
                .copy_message(&fixture.source, &message_id(), &hidden)
                .await,
            Err(MailWorkflowError::InvalidCopyDestination)
        );
        assert!(
            fixture
                .provider
                .junk_status_provider_calls
                .lock()
                .expect("provider call log mutex is healthy")
                .is_empty()
        );
        assert!(
            fixture
                .provider
                .message_copies
                .lock()
                .expect("copy call log mutex is healthy")
                .is_empty()
        );
        assert_eq!(
            fixture
                .cache
                .read_message(&fixture.source, &message_id())
                .await
                .expect("source remains readable"),
            source_before
        );
        fixture.close().await;
    });
}
#[test]
fn copy_rejects_invisible_source_before_provider() {
    smol::block_on(async {
        let fixture = CopyFixture::open(
            MailCapabilities::full_access(),
            Ok(copy_message_id()),
            complete_patch(
                "Synthetic source".to_owned(),
                UNIX_EPOCH + Duration::from_secs(STARTED_AT_SECS),
            ),
            Vec::new(),
            [],
        )
        .await;
        let workflow = MailWorkflow::new(
            fixture.account.clone(),
            fixture.provider.clone(),
            CopyVisibilityCache {
                inner: fixture.cache.clone(),
                visible_folders: vec![archive_folder(&fixture.account)],
            },
        );
        {
            let mut pages = fixture
                .provider
                .pages
                .lock()
                .expect("synthetic delta-page queue mutex is healthy");
            pages.clear();
            pages.extend([
                Ok(page_response(completed_page(
                    "copy-source-visibility-check",
                    Vec::new(),
                ))),
                Ok(page_response(completed_page(
                    "copy-destination-visibility-check",
                    Vec::new(),
                ))),
            ]);
        }
        workflow
            .synchronize_account(
                fixture.started_at + Duration::from_secs(1),
                &ignore_sync_progress,
            )
            .await
            .expect("synthetic sync readies the copy workflow");
        let source_before = fixture
            .cache
            .read_message(&fixture.source, &message_id())
            .await
            .expect("cached source is readable")
            .expect("source remains cached when hidden from the visible folder list");
        let provider_calls_before = fixture
            .provider
            .junk_status_provider_calls
            .lock()
            .expect("synthetic provider call log mutex is healthy")
            .clone();

        assert_eq!(
            workflow
                .copy_message(&fixture.source, &message_id(), &fixture.destination)
                .await,
            Err(MailWorkflowError::InvalidCopyDestination)
        );
        assert_eq!(
            *fixture
                .provider
                .junk_status_provider_calls
                .lock()
                .expect("synthetic provider call log mutex is healthy"),
            provider_calls_before
        );
        assert!(
            fixture
                .provider
                .message_copies
                .lock()
                .expect("synthetic copy-call log mutex is healthy")
                .is_empty(),
            "an invisible source must not dispatch a copy"
        );
        assert_eq!(
            fixture
                .cache
                .read_message(&fixture.source, &message_id())
                .await
                .expect("cached source remains readable"),
            Some(source_before)
        );
        assert_eq!(
            fixture
                .cache
                .read_message(&fixture.destination, &copy_message_id())
                .await
                .expect("destination remains readable"),
            None
        );
        drop(workflow);
        fixture.close().await;
    });
}
