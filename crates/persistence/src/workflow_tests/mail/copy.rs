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

mod capability_refusal;
mod destination_validation;
mod cache;
mod recovery;
