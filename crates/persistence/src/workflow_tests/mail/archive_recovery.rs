use einfach_mail_application::MessageMoveOutcome;

use super::*;

const STARTED_AT_SECS: u64 = 1_800_000_000;

struct ArchiveFixture {
    directory: TempDir,
    account: AccountId,
    cache: SqliteAccountCache,
    provider: FixtureProvider,
    workflow: MailWorkflow<FixtureProvider, SqliteAccountCache>,
    source: FolderReference,
    archive: FolderReference,
}

impl ArchiveFixture {
    async fn open() -> Self {
        let directory = TempDir::new().expect("temporary directory is created");
        let account = account_id();
        let inbox = folder(&account);
        let archive = archive_folder(&account);
        let source = inbox.reference().clone();
        let archive_reference = archive.reference().clone();
        let started_at = started_at();
        let source_page = || {
            completed_message_delta_page(
                "archive-recovery-source",
                vec![MessageDeltaChange::Upsert {
                    id: message_id(),
                    patch: complete_patch("Synthetic subject".to_owned(), started_at),
                }],
            )
        };
        let empty_destination = |token: &str| {
            Ok(page_response(completed_message_delta_page(
                token,
                Vec::new(),
            )))
        };
        let provider = FixtureProvider::new(
            account.clone(),
            vec![inbox, archive],
            [
                Ok(page_response(source_page())),
                empty_destination("archive-recovery-destination"),
                Ok(page_response(source_page())),
                empty_destination("archive-recovery-resync-destination"),
            ],
            Err(MailOperationError::ServiceUnavailable),
        );
        let cache = open_cache(&directory, account.clone()).await;
        let workflow = MailWorkflow::new(account.clone(), provider.clone(), cache.clone());
        workflow
            .synchronize_account(started_at, &ignore_sync_progress)
            .await
            .expect("synthetic inbox and Archive sync");
        Self {
            directory,
            account,
            cache,
            provider,
            workflow,
            source,
            archive: archive_reference,
        }
    }

    async fn archive_message(&self) -> Result<MessageMoveOutcome, MailWorkflowError> {
        self.workflow
            .move_message_to_well_known_folder(&self.source, &message_id(), MailFolderKind::Archive)
            .await
            .map(|outcome| outcome.cache_outcome())
    }
}

fn started_at() -> std::time::SystemTime {
    UNIX_EPOCH + Duration::from_secs(STARTED_AT_SECS)
}

#[test]
fn archive_with_a_provider_that_returns_a_new_id_follows_the_message() {
    smol::block_on(async {
        let fixture = ArchiveFixture::open().await;
        let moved_id = MessageId::try_from("synthetic-archived-message".to_owned())
            .expect("synthetic message ID is valid");
        *fixture
            .provider
            .moved_message_id
            .lock()
            .expect("synthetic moved-ID mutex is not poisoned") = Some(moved_id.clone());
        fixture
            .cache
            .store_message_body(
                &fixture.source,
                &message_id(),
                MessageBody::new(MessageBodyType::Text, "Synthetic archived body".to_owned()),
            )
            .await
            .expect("source body is stored before archiving");

        assert_eq!(
            fixture.archive_message().await,
            Ok(MessageMoveOutcome::ConfirmedAndCached)
        );

        for (folder, id) in [
            (&fixture.source, message_id()),
            (&fixture.archive, message_id()),
        ] {
            assert_eq!(
                fixture
                    .cache
                    .read_message(folder, &id)
                    .await
                    .expect("cache lookup succeeds"),
                None,
                "the old ID is gone from {folder:?}"
            );
        }
        let (archived, body) = fixture
            .cache
            .read_message(&fixture.archive, &moved_id)
            .await
            .expect("Archive lookup by the new ID succeeds")
            .expect("message follows the confirmed ID into Archive");
        assert_eq!(archived.id(), &moved_id);
        assert_eq!(
            body.expect("the body moves with the message").content(),
            "Synthetic archived body"
        );
        fixture.cache.close_for_tests().await;
    });
}

#[test]
fn unknown_archive_outcome_requires_sync_and_keeps_the_source_row() {
    smol::block_on(async {
        let fixture = ArchiveFixture::open().await;
        *fixture
            .provider
            .move_result
            .lock()
            .expect("synthetic move result mutex is not poisoned") =
            Err(MailOperationError::MoveOutcomeUnknown);

        assert_eq!(
            fixture.archive_message().await,
            Err(MailWorkflowError::Provider(
                MailOperationError::MoveOutcomeUnknown
            ))
        );
        assert!(
            fixture
                .cache
                .read_message(&fixture.source, &message_id())
                .await
                .expect("source lookup succeeds after the unknown outcome")
                .is_some(),
            "the source row stays until a sync reconciles it"
        );
        assert_eq!(
            fixture.archive_message().await,
            Err(MailWorkflowError::AccountSyncRequired)
        );
        assert_eq!(
            fixture
                .provider
                .message_moves
                .lock()
                .expect("synthetic move log mutex is not poisoned")
                .len(),
            1,
            "no second request is sent"
        );

        let ArchiveFixture {
            directory,
            account,
            cache,
            provider,
            workflow,
            source,
            ..
        } = fixture;
        drop(workflow);
        cache.close_for_tests().await;
        let reopened = open_cache(&directory, account.clone()).await;
        assert!(
            reopened
                .read_message(&source, &message_id())
                .await
                .expect("source lookup succeeds after a reopen")
                .is_some()
        );
        let workflow = MailWorkflow::new(account, provider.clone(), reopened.clone());
        assert_eq!(
            workflow
                .move_message_to_well_known_folder(&source, &message_id(), MailFolderKind::Archive)
                .await,
            Err(MailWorkflowError::AccountSyncRequired),
            "a new session needs one account sync before any move"
        );
        workflow
            .synchronize_account(started_at() + Duration::from_secs(1), &ignore_sync_progress)
            .await
            .expect("a complete account sync restores moves");
        *provider
            .move_result
            .lock()
            .expect("synthetic move result mutex is not poisoned") = Ok(());
        assert_eq!(
            workflow
                .move_message_to_well_known_folder(&source, &message_id(), MailFolderKind::Archive)
                .await
                .map(|outcome| outcome.cache_outcome()),
            Ok(MessageMoveOutcome::ConfirmedAndCached)
        );
        drop(workflow);
        reopened.close_for_tests().await;
    });
}
