use super::*;
use einfach_mail_application::{MailSyncState, MessageCopyOutcome, ReadStateUpdateOutcome};
use einfach_mail_domain::{MailAction, MailCapabilities, MessageMetadataPatch, MessagePreview};

const STARTED_AT_SECS: u64 = 1_800_000_000;
const COPY_MESSAGE_ID: &str = "synthetic-copy-message-id";

struct CopyFixture {
    _directory: TempDir,
    account: AccountId,
    source: FolderReference,
    destination: FolderReference,
    started_at: std::time::SystemTime,
    cache: SqliteAccountCache,
    provider: FixtureProvider,
    workflow: Arc<MailWorkflow<FixtureProvider, SqliteAccountCache>>,
}

struct CopyVisibilityCache {
    inner: SqliteAccountCache,
    visible_folders: Vec<MailFolder>,
}

impl MailCache for CopyVisibilityCache {
    fn replace_folders(
        &self,
        account_id: &AccountId,
        folders: Vec<MailFolder>,
    ) -> impl std::future::Future<Output = Result<(), MailCacheError>> + Send + '_ {
        self.inner.replace_folders(account_id, folders)
    }

    fn has_unresolved_folder_kinds(
        &self,
        account_id: &AccountId,
    ) -> impl std::future::Future<Output = Result<bool, MailCacheError>> + Send + '_ {
        self.inner.has_unresolved_folder_kinds(account_id)
    }

    fn store_folder_kinds(
        &self,
        account_id: &AccountId,
        resolution: einfach_mail_domain::MailFolderKindResolution,
    ) -> impl std::future::Future<Output = Result<(), MailCacheError>> + Send + '_ {
        self.inner.store_folder_kinds(account_id, resolution)
    }

    fn ensure_account_sync_scope(
        &self,
        account_id: &AccountId,
        initial_cutoff: std::time::SystemTime,
    ) -> impl std::future::Future<Output = Result<(), MailCacheError>> + Send + '_ {
        self.inner
            .ensure_account_sync_scope(account_id, initial_cutoff)
    }

    fn ensure_sync_state(
        &self,
        folder: &FolderReference,
        initial_cutoff: std::time::SystemTime,
    ) -> impl std::future::Future<Output = Result<MailSyncState, MailCacheError>> + Send + '_ {
        self.inner.ensure_sync_state(folder, initial_cutoff)
    }

    fn load_sync_state(
        &self,
        folder: &FolderReference,
    ) -> impl std::future::Future<Output = Result<Option<MailSyncState>, MailCacheError>> + Send + '_
    {
        self.inner.load_sync_state(folder)
    }

    fn commit_delta_page(
        &self,
        folder: &FolderReference,
        expected_state: &MailSyncState,
        page: einfach_mail_domain::MessageDeltaPage,
        completed_at: std::time::SystemTime,
    ) -> impl std::future::Future<Output = Result<MailSyncState, MailCacheError>> + Send + '_ {
        self.inner
            .commit_delta_page(folder, expected_state, page, completed_at)
    }

    fn begin_full_resync(
        &self,
        folder: &FolderReference,
        expected_state: &MailSyncState,
        reset_link: MessageDeltaLink,
    ) -> impl std::future::Future<Output = Result<MailSyncState, MailCacheError>> + Send + '_ {
        self.inner
            .begin_full_resync(folder, expected_state, reset_link)
    }

    fn list_folders(
        &self,
        _account_id: &AccountId,
    ) -> impl std::future::Future<Output = Result<Vec<MailFolder>, MailCacheError>> + Send + '_
    {
        std::future::ready(Ok(self.visible_folders.clone()))
    }

    fn list_messages(
        &self,
        folder: &FolderReference,
    ) -> impl std::future::Future<
        Output = Result<Vec<einfach_mail_domain::MailMessage>, MailCacheError>,
    > + Send
    + '_ {
        self.inner.list_messages(folder)
    }

    fn read_message(
        &self,
        folder: &FolderReference,
        message_id: &MessageId,
    ) -> impl std::future::Future<
        Output = Result<
            Option<(einfach_mail_domain::MailMessage, Option<MessageBody>)>,
            MailCacheError,
        >,
    > + Send
    + '_ {
        self.inner.read_message(folder, message_id)
    }

    fn message_read_state(
        &self,
        folder: &FolderReference,
        message_id: &MessageId,
    ) -> impl std::future::Future<Output = Result<Option<ReadState>, MailCacheError>> + Send + '_
    {
        self.inner.message_read_state(folder, message_id)
    }

    fn set_message_read_state(
        &self,
        folder: &FolderReference,
        message_id: &MessageId,
        read_state: ReadState,
    ) -> impl std::future::Future<Output = Result<(), MailCacheError>> + Send + '_ {
        self.inner
            .set_message_read_state(folder, message_id, read_state)
    }

    fn folder_write_sync_required(
        &self,
        folder: &FolderReference,
    ) -> impl std::future::Future<Output = Result<bool, MailCacheError>> + Send + '_ {
        self.inner.folder_write_sync_required(folder)
    }

    fn require_folder_write_sync(
        &self,
        folder: &FolderReference,
    ) -> impl std::future::Future<Output = Result<(), MailCacheError>> + Send + '_ {
        self.inner.require_folder_write_sync(folder)
    }

    fn clear_folder_write_sync_requirement(
        &self,
        folder: &FolderReference,
    ) -> impl std::future::Future<Output = Result<(), MailCacheError>> + Send + '_ {
        self.inner.clear_folder_write_sync_requirement(folder)
    }

    fn set_message_follow_up_flag_status(
        &self,
        folder: &FolderReference,
        message_id: &MessageId,
        status: FollowUpFlagStatus,
    ) -> impl std::future::Future<Output = Result<(), MailCacheError>> + Send + '_ {
        self.inner
            .set_message_follow_up_flag_status(folder, message_id, status)
    }

    fn move_message(
        &self,
        source_folder: &FolderReference,
        destination_folder: &FolderReference,
        source_message_id: &MessageId,
        destination_message_id: &MessageId,
    ) -> impl std::future::Future<Output = Result<(), MailCacheError>> + Send + '_ {
        self.inner.move_message(
            source_folder,
            destination_folder,
            source_message_id,
            destination_message_id,
        )
    }

    fn copy_message(
        &self,
        source_folder: &FolderReference,
        destination_folder: &FolderReference,
        source_message_id: &MessageId,
        destination_message_id: &MessageId,
    ) -> impl std::future::Future<Output = Result<(), MailCacheError>> + Send + '_ {
        self.inner.copy_message(
            source_folder,
            destination_folder,
            source_message_id,
            destination_message_id,
        )
    }

    fn store_message_body(
        &self,
        folder: &FolderReference,
        message_id: &MessageId,
        body: MessageBody,
    ) -> impl std::future::Future<Output = Result<(), MailCacheError>> + Send + '_ {
        self.inner.store_message_body(folder, message_id, body)
    }

    fn load_pending_send(
        &self,
        account_id: &AccountId,
    ) -> impl std::future::Future<
        Output = Result<Option<einfach_mail_domain::PendingMailSend>, MailCacheError>,
    > + Send
    + '_ {
        self.inner.load_pending_send(account_id)
    }

    fn stage_pending_send(
        &self,
        pending: &einfach_mail_domain::PendingMailSend,
    ) -> impl std::future::Future<Output = Result<(), MailCacheError>> + Send + '_ {
        self.inner.stage_pending_send(pending)
    }

    fn clear_pending_send(
        &self,
        account_id: &AccountId,
        operation_id: einfach_mail_domain::MailSendOperationId,
    ) -> impl std::future::Future<Output = Result<(), MailCacheError>> + Send + '_ {
        self.inner.clear_pending_send(account_id, operation_id)
    }
}

impl CopyFixture {
    async fn open(
        capabilities: MailCapabilities,
        copy_result: Result<MessageId, MailOperationError>,
        source_patch: MessageMetadataPatch,
        destination_changes: Vec<MessageDeltaChange>,
        follow_up_pages: impl IntoIterator<Item = MessageDeltaPage>,
    ) -> Self {
        let directory = TempDir::new().expect("temporary directory is created");
        let account = account_id();
        let source_folder = folder(&account);
        let destination_folder = archive_folder(&account);
        let source = source_folder.reference().clone();
        let destination = destination_folder.reference().clone();
        let started_at = UNIX_EPOCH + Duration::from_secs(STARTED_AT_SECS);
        let mut pages = vec![
            Ok(page_response(completed_page(
                "copy-source-initial",
                vec![MessageDeltaChange::Upsert {
                    id: message_id(),
                    patch: source_patch,
                }],
            ))),
            Ok(page_response(completed_page(
                "copy-destination-initial",
                destination_changes,
            ))),
        ];
        pages.extend(
            follow_up_pages
                .into_iter()
                .map(|page| Ok(page_response(page))),
        );
        let provider = FixtureProvider::new(
            account.clone(),
            vec![source_folder, destination_folder],
            pages,
            Err(MailOperationError::ServiceUnavailable),
        )
        .with_mail_capabilities(capabilities)
        .with_copy_result(copy_result);
        let cache = open_cache(&directory, account.clone()).await;
        let workflow = Arc::new(MailWorkflow::new(
            account.clone(),
            provider.clone(),
            cache.clone(),
        ));
        workflow
            .synchronize_account(started_at, &ignore_sync_progress)
            .await
            .expect("synthetic source and destination folders sync");
        Self {
            _directory: directory,
            account,
            source,
            destination,
            started_at,
            cache,
            provider,
            workflow,
        }
    }

    async fn close(self) {
        drop(self.workflow);
        self.cache.close_for_tests().await;
    }
}

fn no_copy_capabilities() -> MailCapabilities {
    MailCapabilities::from_actions([
        MailAction::SetReadState,
        MailAction::SetFollowUpFlagStatus,
        MailAction::Send,
        MailAction::Reply,
        MailAction::Move,
        MailAction::Delete,
        MailAction::SetJunkStatus,
    ])
}

fn copy_message_id() -> MessageId {
    MessageId::try_from(COPY_MESSAGE_ID.to_owned()).expect("synthetic copy ID is valid")
}

fn completed_page(scope: &str, changes: Vec<MessageDeltaChange>) -> MessageDeltaPage {
    MessageDeltaPage::new(
        changes,
        MessageDeltaProgress::Complete(MessageDeltaLink::from_opaque(format!(
            "https://graph.microsoft.com/v1.0/messages?$deltatoken=synthetic-{scope}"
        ))),
    )
}

fn upsert(id: MessageId, patch: MessageMetadataPatch) -> MessageDeltaChange {
    MessageDeltaChange::Upsert { id, patch }
}

fn empty_account_sync_pages(scope: &str) -> [MessageDeltaPage; 2] {
    [
        completed_page(&format!("{scope}-source"), Vec::new()),
        completed_page(&format!("{scope}-destination"), Vec::new()),
    ]
}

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

#[test]
fn copy_cache_inserts_new_id_and_retains_source_and_body() {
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
        let source_body =
            MessageBody::new(MessageBodyType::Text, "Synthetic cached body".to_owned());
        fixture
            .cache
            .store_message_body(&fixture.source, &message_id(), source_body.clone())
            .await
            .expect("source body is cached before copy");

        assert_eq!(
            fixture
                .workflow
                .copy_message(&fixture.source, &message_id(), &fixture.destination)
                .await,
            Ok(MessageCopyOutcome::ConfirmedAndCached)
        );
        let source = fixture
            .cache
            .read_message(&fixture.source, &message_id())
            .await
            .expect("source lookup succeeds")
            .expect("source remains cached");
        let destination = fixture
            .cache
            .read_message(&fixture.destination, &copy_message_id())
            .await
            .expect("destination lookup succeeds")
            .expect("provider ID is cached in the destination");
        assert_eq!(source.1, Some(source_body.clone()));
        assert_eq!(destination.1, Some(source_body));
        assert_eq!(source.0.id(), &message_id());
        assert_eq!(destination.0.id(), &copy_message_id());
        fixture.close().await;
    });
}

#[test]
fn copy_cache_merge_keeps_existing_destination_values() {
    smol::block_on(async {
        let received_at = UNIX_EPOCH + Duration::from_secs(STARTED_AT_SECS);
        let mut source_patch = complete_patch("Synthetic source subject".to_owned(), received_at);
        source_patch.set_preview(Some(
            MessagePreview::from_untrusted("Synthetic source preview")
                .expect("synthetic preview is nonempty"),
        ));
        source_patch.set_follow_up_flag_status(Some(FollowUpFlagStatus::Flagged));
        let mut destination_patch = complete_patch(
            "Synthetic destination subject".to_owned(),
            received_at + Duration::from_secs(10),
        );
        destination_patch.set_preview(None);
        destination_patch.set_follow_up_flag_status(None);
        let fixture = CopyFixture::open(
            MailCapabilities::full_access(),
            Ok(copy_message_id()),
            source_patch,
            vec![upsert(copy_message_id(), destination_patch)],
            [],
        )
        .await;
        let source_body =
            MessageBody::new(MessageBodyType::Text, "Synthetic source body".to_owned());
        let destination_body = MessageBody::new(
            MessageBodyType::Text,
            "Synthetic existing destination body".to_owned(),
        );
        fixture
            .cache
            .store_message_body(&fixture.source, &message_id(), source_body)
            .await
            .expect("source body is cached");
        fixture
            .cache
            .store_message_body(
                &fixture.destination,
                &copy_message_id(),
                destination_body.clone(),
            )
            .await
            .expect("existing destination body is cached");

        assert_eq!(
            fixture
                .workflow
                .copy_message(&fixture.source, &message_id(), &fixture.destination)
                .await,
            Ok(MessageCopyOutcome::ConfirmedAndCached)
        );
        let destination = fixture
            .cache
            .read_message(&fixture.destination, &copy_message_id())
            .await
            .expect("destination lookup succeeds")
            .expect("destination stays cached");
        assert_eq!(
            destination.0.metadata().subject(),
            Some("Synthetic destination subject")
        );
        assert_eq!(
            destination.0.metadata().received_at(),
            &(received_at + Duration::from_secs(10))
        );
        assert_eq!(
            destination
                .0
                .metadata()
                .preview()
                .map(MessagePreview::as_str),
            Some("Synthetic source preview")
        );
        assert_eq!(
            destination.0.metadata().follow_up_flag_status(),
            Some(FollowUpFlagStatus::Flagged)
        );
        assert_eq!(destination.1, Some(destination_body));
        fixture.close().await;
    });
}

#[test]
fn copy_delta_upsert_reconciles_one_destination_row() {
    smol::block_on(async {
        let received_at = UNIX_EPOCH + Duration::from_secs(STARTED_AT_SECS);
        let mut delta_patch = complete_patch("Synthetic delta subject".to_owned(), received_at);
        delta_patch.set_from(None);
        let follow_up = [
            completed_page("copy-after-source", Vec::new()),
            completed_page(
                "copy-after-destination",
                vec![upsert(copy_message_id(), delta_patch)],
            ),
        ];
        let fixture = CopyFixture::open(
            MailCapabilities::full_access(),
            Ok(copy_message_id()),
            complete_patch("Synthetic source".to_owned(), received_at),
            Vec::new(),
            follow_up,
        )
        .await;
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
                fixture.started_at + Duration::from_secs(1),
                &ignore_sync_progress,
            )
            .await
            .expect("destination delta applies the provider's copy ID");

        let destination_messages = fixture
            .workflow
            .list_cached_messages(&fixture.destination)
            .await
            .expect("destination messages remain readable");
        assert_eq!(destination_messages.len(), 1);
        assert_eq!(destination_messages[0].id(), &copy_message_id());
        assert_eq!(
            destination_messages[0].metadata().subject(),
            Some("Synthetic delta subject")
        );
        assert!(
            fixture
                .cache
                .read_message(&fixture.source, &message_id())
                .await
                .expect("source lookup succeeds")
                .is_some()
        );
        fixture.close().await;
    });
}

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
