use super::*;
use einfach_mail_domain::{
    JunkStatus, MailAction, MailCapabilities, MailFolderKindResolution, MailMessage,
};

const STARTED_AT_SECS: u64 = 1_800_000_000;
const UNSUPPORTED: Result<WellKnownFolderMoveOutcome, MailWorkflowError> = Err(
    MailWorkflowError::Provider(MailOperationError::UnsupportedOperation),
);

struct JunkStatusFixture {
    _directory: TempDir,
    cache: SqliteAccountCache,
    provider: FixtureProvider,
    workflow: MailWorkflow<FixtureProvider, SqliteAccountCache>,
    inbox: FolderReference,
    junk_email: FolderReference,
}

fn configure_new_junk_message_id(provider: &FixtureProvider) -> MessageId {
    let moved_id = MessageId::try_from("synthetic-moved-junk-message-id".to_owned())
        .expect("synthetic moved message ID is valid");
    *provider
        .moved_message_id
        .lock()
        .expect("synthetic moved-ID mutex is not poisoned") = Some(moved_id.clone());
    moved_id
}

impl JunkStatusFixture {
    async fn open(source_kind: MailFolderKind, capabilities: MailCapabilities) -> Self {
        let directory = TempDir::new().expect("temporary directory is created");
        let account = account_id();
        let inbox = folder(&account);
        let junk_email = MailFolder::new(
            FolderReference::new(
                account.clone(),
                FolderId::try_from("folder-junk".to_owned())
                    .expect("synthetic Junk Email folder ID is valid"),
            ),
            None,
            "Synthetic Junk Email".to_owned(),
        )
        .expect("synthetic Junk Email folder is valid");
        let inbox_reference = inbox.reference().clone();
        let junk_reference = junk_email.reference().clone();
        let cutoff = UNIX_EPOCH + Duration::from_secs(STARTED_AT_SECS)
            - Duration::from_secs(90 * 24 * 60 * 60);
        let message_changes = || {
            vec![MessageDeltaChange::Upsert {
                id: message_id(),
                patch: complete_patch("Synthetic subject".to_owned(), cutoff),
            }]
        };
        let inbox_changes = if source_kind == MailFolderKind::Inbox {
            message_changes()
        } else {
            Vec::new()
        };
        let junk_changes = if source_kind == MailFolderKind::JunkEmail {
            message_changes()
        } else {
            Vec::new()
        };
        let inbox_page = completed_message_delta_page("junk-status-inbox", inbox_changes);
        let junk_page = completed_message_delta_page("junk-status-junk", junk_changes);
        let provider = FixtureProvider::new(
            account.clone(),
            vec![inbox, junk_email],
            [Ok(page_response(inbox_page)), Ok(page_response(junk_page))],
            Err(MailOperationError::ServiceUnavailable),
        )
        .with_mail_capabilities(capabilities);
        let mut kinds = MailFolderKindResolution::new();
        for kind in [
            MailFolderKind::SentItems,
            MailFolderKind::Drafts,
            MailFolderKind::Archive,
            MailFolderKind::DeletedItems,
        ] {
            kinds.confirm_absent(kind);
        }
        assert!(kinds.assign(MailFolderKind::Inbox, inbox_reference.folder_id().clone()));
        assert!(kinds.assign(
            MailFolderKind::JunkEmail,
            junk_reference.folder_id().clone()
        ));
        *provider
            .folder_kinds_result
            .lock()
            .expect("synthetic folder-kind result mutex is not poisoned") = Ok(kinds);
        let cache = open_cache(&directory, account.clone()).await;
        let workflow = MailWorkflow::new(account, provider.clone(), cache.clone());
        workflow
            .synchronize_account(
                UNIX_EPOCH + Duration::from_secs(STARTED_AT_SECS),
                &ignore_sync_progress,
            )
            .await
            .expect("synthetic message and folder kinds are cached before the write");

        Self {
            _directory: directory,
            cache,
            provider,
            workflow,
            inbox: inbox_reference,
            junk_email: junk_reference,
        }
    }

    async fn cached_message(
        &self,
        folder: &FolderReference,
    ) -> Option<(MailMessage, Option<MessageBody>)> {
        self.cache
            .read_message(folder, &message_id())
            .await
            .expect("synthetic cached message is readable")
    }

    async fn close(self) {
        drop(self.workflow);
        self.cache.close_for_tests().await;
    }
}

#[test]
fn ews_junk_status_with_capability_off_sends_no_write() {
    smol::block_on(async {
        let fixture = JunkStatusFixture::open(
            MailFolderKind::Inbox,
            MailCapabilities::from_actions([
                MailAction::SetReadState,
                MailAction::SetFollowUpFlagStatus,
                MailAction::Send,
                MailAction::Reply,
                MailAction::Move,
                MailAction::Delete,
            ]),
        )
        .await;
        assert!(
            !fixture
                .provider
                .mail_capabilities
                .supports(MailAction::SetJunkStatus),
            "the fixture provider omits the junk-status capability"
        );
        let cached_before = fixture.cached_message(&fixture.inbox).await;
        let provider_call_start = fixture
            .provider
            .junk_status_provider_calls
            .lock()
            .expect("synthetic junk-status provider call log mutex is not poisoned")
            .len();

        assert_eq!(
            fixture
                .workflow
                .set_junk_status(&fixture.inbox, &message_id(), JunkStatus::Junk)
                .await,
            UNSUPPORTED
        );

        {
            let provider_calls = fixture
                .provider
                .junk_status_provider_calls
                .lock()
                .expect("synthetic junk-status provider call log mutex is not poisoned");
            assert_eq!(
                &provider_calls[provider_call_start..],
                &["mail_capabilities"],
                "the workflow reads capabilities before refusing the write"
            );
        }
        assert!(
            fixture
                .provider
                .junk_status_calls
                .lock()
                .expect("synthetic junk-status log mutex is not poisoned")
                .is_empty(),
            "the provider receives no junk-status write"
        );
        assert_eq!(
            fixture.cached_message(&fixture.inbox).await,
            cached_before,
            "the source cache row stays unchanged"
        );
        assert_eq!(
            fixture.cached_message(&fixture.junk_email).await,
            None,
            "the destination cache has no message"
        );
        for folder in [&fixture.inbox, &fixture.junk_email] {
            assert!(
                !fixture
                    .cache
                    .folder_write_sync_required(folder)
                    .await
                    .expect("folder write marker is readable"),
                "the refused operation leaves no recovery marker"
            );
        }
        fixture.close().await;
    });
}

#[test]
fn graph_junk_status_moves_to_resolved_junk_email() {
    smol::block_on(async {
        let fixture = JunkStatusFixture::open(
            MailFolderKind::Inbox,
            MailCapabilities::from_actions([MailAction::SetJunkStatus]),
        )
        .await;
        let outcome = fixture
            .workflow
            .set_junk_status(&fixture.inbox, &message_id(), JunkStatus::Junk)
            .await
            .expect("synthetic junk status is confirmed");

        assert_eq!(outcome.destination_folder(), &fixture.junk_email);
        assert_eq!(
            outcome.cache_outcome(),
            einfach_mail_application::MessageMoveOutcome::ConfirmedAndCached
        );
        assert_eq!(
            fixture
                .provider
                .junk_status_calls
                .lock()
                .expect("synthetic junk-status log mutex is not poisoned")
                .as_slice(),
            &[(
                fixture.inbox.clone(),
                message_id(),
                JunkStatus::Junk,
                fixture.junk_email.folder_id().clone(),
            )]
        );
        assert_eq!(fixture.cached_message(&fixture.inbox).await, None);
        assert!(fixture.cached_message(&fixture.junk_email).await.is_some());
        fixture.close().await;
    });
}

#[test]
fn graph_not_junk_status_moves_to_resolved_inbox() {
    smol::block_on(async {
        let fixture = JunkStatusFixture::open(
            MailFolderKind::JunkEmail,
            MailCapabilities::from_actions([MailAction::SetJunkStatus]),
        )
        .await;
        let outcome = fixture
            .workflow
            .set_junk_status(&fixture.junk_email, &message_id(), JunkStatus::NotJunk)
            .await
            .expect("synthetic not-junk status is confirmed");

        assert_eq!(outcome.destination_folder(), &fixture.inbox);
        assert_eq!(
            outcome.cache_outcome(),
            einfach_mail_application::MessageMoveOutcome::ConfirmedAndCached
        );
        assert_eq!(
            fixture
                .provider
                .junk_status_calls
                .lock()
                .expect("synthetic junk-status log mutex is not poisoned")
                .as_slice(),
            &[(
                fixture.junk_email.clone(),
                message_id(),
                JunkStatus::NotJunk,
                fixture.inbox.folder_id().clone(),
            )]
        );
        assert_eq!(fixture.cached_message(&fixture.junk_email).await, None);
        assert!(fixture.cached_message(&fixture.inbox).await.is_some());
        fixture.close().await;
    });
}

#[test]
fn junk_status_with_new_provider_id_updates_cache() {
    smol::block_on(async {
        let fixture = JunkStatusFixture::open(
            MailFolderKind::Inbox,
            MailCapabilities::from_actions([MailAction::SetJunkStatus]),
        )
        .await;
        let returned_id = configure_new_junk_message_id(&fixture.provider);
        let body = MessageBody::new(MessageBodyType::Text, "Synthetic cached body".to_owned());
        fixture
            .cache
            .store_message_body(&fixture.inbox, &message_id(), body.clone())
            .await
            .expect("synthetic message body is cached before the write");

        let outcome = fixture
            .workflow
            .set_junk_status(&fixture.inbox, &message_id(), JunkStatus::Junk)
            .await
            .expect("synthetic junk status is confirmed");

        assert_eq!(
            outcome.cache_outcome(),
            einfach_mail_application::MessageMoveOutcome::ConfirmedAndCached
        );
        assert_eq!(
            fixture
                .cache
                .read_message(&fixture.inbox, &message_id())
                .await
                .expect("source lookup succeeds"),
            None
        );
        assert_eq!(
            fixture
                .cache
                .read_message(&fixture.junk_email, &message_id())
                .await
                .expect("destination source-ID lookup succeeds"),
            None
        );
        let (_, cached_body) = fixture
            .cache
            .read_message(&fixture.junk_email, &returned_id)
            .await
            .expect("destination lookup succeeds")
            .expect("returned ID is cached in the destination");
        assert_eq!(cached_body, Some(body));
        fixture.close().await;
    });
}
