use einfach_mail_application::{
    MarkFolderReadBreakdown, MarkFolderReadCounts, MarkFolderReadReconciliation,
    MarkFolderReadReport, MarkFolderReadStatus,
};
use einfach_mail_domain::{MailCapabilities, MailMessage, UnreadCount};

use super::*;

const STARTED_AT_SECS: u64 = 1_800_000_000;
const CACHED_UNREAD_COUNT: u32 = 41;

type FolderReadWorkflow = MailWorkflow<FixtureProvider, SqliteAccountCache>;

struct FolderReadFixture {
    _directory: TempDir,
    account: AccountId,
    folder: FolderReference,
    cache: SqliteAccountCache,
    provider: FixtureProvider,
    workflow: Arc<FolderReadWorkflow>,
}

impl FolderReadFixture {
    async fn open(
        capabilities: MailCapabilities,
        provider_report: Result<MarkFolderReadReport, MailOperationError>,
    ) -> Self {
        let directory = TempDir::new().expect("temporary directory is created");
        let account = account_id();
        let cached_folder =
            folder(&account).with_unread_count(Some(UnreadCount::new(CACHED_UNREAD_COUNT)));
        let folder_reference = cached_folder.reference().clone();
        let provider = provider_with_cached_message(
            account.clone(),
            vec![cached_folder],
            started_at(),
            Err(MailOperationError::ServiceUnavailable),
        )
        .with_mail_capabilities(capabilities)
        .with_mark_folder_read_result(provider_report);
        let cache = open_cache(&directory, account.clone()).await;
        let workflow = Arc::new(MailWorkflow::new(
            account.clone(),
            provider.clone(),
            cache.clone(),
        ));
        workflow
            .synchronize_account(started_at(), &ignore_sync_progress)
            .await
            .expect("synthetic folder sync completes before the write");
        Self {
            _directory: directory,
            account,
            folder: folder_reference,
            cache,
            provider,
            workflow,
        }
    }

    async fn cache_snapshot(&self) -> CachedFolderSnapshot {
        let cached_messages = self
            .workflow
            .list_cached_messages(&self.folder)
            .await
            .expect("synthetic message rows are readable");
        let read_state = self
            .cache
            .message_read_state(&self.folder, &message_id())
            .await
            .expect("synthetic read state is readable");
        let unread_count = self
            .workflow
            .list_cached_folders()
            .await
            .expect("synthetic folders are readable")
            .into_iter()
            .find(|cached| cached.reference() == &self.folder)
            .and_then(|cached| cached.unread_count())
            .map(UnreadCount::get);
        CachedFolderSnapshot {
            cached_messages,
            read_state,
            unread_count,
        }
    }

    async fn close(self) {
        drop(self.workflow);
        self.cache.close_for_tests().await;
    }
}

#[derive(Debug, Eq, PartialEq)]
struct CachedFolderSnapshot {
    cached_messages: Vec<MailMessage>,
    read_state: Option<ReadState>,
    unread_count: Option<u32>,
}

fn started_at() -> std::time::SystemTime {
    UNIX_EPOCH + Duration::from_secs(STARTED_AT_SECS)
}

fn item_report(total: usize, breakdown: MarkFolderReadBreakdown) -> MarkFolderReadReport {
    MarkFolderReadReport::Items(
        MarkFolderReadCounts::try_new(total, breakdown)
            .expect("synthetic outcome counts partition the unread set"),
    )
}

fn mark_folder_read_call_count(provider: &FixtureProvider) -> usize {
    provider
        .mark_folder_read_calls
        .lock()
        .expect("synthetic folder read call log is healthy")
        .len()
}

#[test]
fn mark_folder_read_counts_require_a_nonempty_complete_partition() {
    assert_eq!(
        MarkFolderReadCounts::try_new(0, MarkFolderReadBreakdown::new(0, 0, 0, 0)),
        Err(MailOperationError::InvalidResponse)
    );
    assert_eq!(
        MarkFolderReadCounts::try_new(2, MarkFolderReadBreakdown::new(1, 0, 0, 0)),
        Err(MailOperationError::InvalidResponse)
    );
}

#[test]
fn mark_folder_read_refuses_missing_capability_before_marker_or_write() {
    smol::block_on(async {
        let fixture = FolderReadFixture::open(
            MailCapabilities::read_only(),
            Err(MailOperationError::UnsupportedOperation),
        )
        .await;
        let cache_before = fixture.cache_snapshot().await;

        assert_eq!(
            fixture.workflow.mark_folder_read(&fixture.folder).await,
            Err(MailWorkflowError::Provider(
                MailOperationError::UnsupportedOperation
            ))
        );
        assert_eq!(
            fixture
                .provider
                .junk_status_provider_calls
                .lock()
                .expect("synthetic provider call log is healthy")
                .as_slice(),
            &["mail_capabilities"],
            "capability lookup is the only provider interaction"
        );
        assert_eq!(mark_folder_read_call_count(&fixture.provider), 0);
        assert!(
            !fixture
                .workflow
                .folder_write_sync_required(&fixture.folder)
                .await
                .expect("folder marker is readable")
        );
        assert_eq!(fixture.cache_snapshot().await, cache_before);
        fixture.close().await;
    });
}

#[test]
fn mark_folder_read_no_unread_clears_marker_without_cache_changes() {
    smol::block_on(async {
        let report = MarkFolderReadReport::NoUnread;
        let fixture = FolderReadFixture::open(MailCapabilities::full_access(), Ok(report)).await;
        let cache_before = fixture.cache_snapshot().await;

        let outcome = fixture
            .workflow
            .mark_folder_read(&fixture.folder)
            .await
            .expect("provider confirms that the folder has no unread messages");
        assert_eq!(outcome.report(), report);
        assert_eq!(
            outcome.reconciliation(),
            MarkFolderReadReconciliation::NotRequired
        );
        assert_eq!(mark_folder_read_call_count(&fixture.provider), 1);
        assert!(
            !fixture
                .workflow
                .folder_write_sync_required(&fixture.folder)
                .await
                .expect("folder marker is readable")
        );
        assert_eq!(fixture.cache_snapshot().await, cache_before);
        fixture.close().await;
    });
}

#[test]
fn mark_folder_read_receipt_risk_sends_no_patch_and_clears_marker() {
    smol::block_on(async {
        let fixture = FolderReadFixture::open(
            MailCapabilities::full_access(),
            Err(MailOperationError::ReadReceiptRisk),
        )
        .await;
        let cache_before = fixture.cache_snapshot().await;

        assert_eq!(
            fixture.workflow.mark_folder_read(&fixture.folder).await,
            Err(MailWorkflowError::Provider(
                MailOperationError::ReadReceiptRisk
            ))
        );
        assert_eq!(mark_folder_read_call_count(&fixture.provider), 1);
        assert!(
            !fixture
                .workflow
                .folder_write_sync_required(&fixture.folder)
                .await
                .expect("folder marker is readable")
        );
        assert_eq!(fixture.cache_snapshot().await, cache_before);
        fixture.close().await;
    });
}

#[test]
fn mark_folder_read_reports_confirmed_partial_failed_and_uncertain_results() {
    smol::block_on(async {
        let cases = [
            (
                MarkFolderReadReport::FolderLevel(MarkFolderReadStatus::Confirmed),
                MarkFolderReadReconciliation::FolderDeltaRequired,
            ),
            (
                MarkFolderReadReport::FolderLevel(MarkFolderReadStatus::Failed),
                MarkFolderReadReconciliation::FolderDeltaRequired,
            ),
            (
                MarkFolderReadReport::FolderLevel(MarkFolderReadStatus::Uncertain),
                MarkFolderReadReconciliation::FolderDeltaRequired,
            ),
            (
                item_report(2, MarkFolderReadBreakdown::new(0, 2, 0, 0)),
                MarkFolderReadReconciliation::NotRequired,
            ),
            (
                item_report(4, MarkFolderReadBreakdown::new(1, 1, 1, 1)),
                MarkFolderReadReconciliation::FolderDeltaRequired,
            ),
            (
                item_report(2, MarkFolderReadBreakdown::new(2, 0, 0, 0)),
                MarkFolderReadReconciliation::FolderDeltaRequired,
            ),
            (
                item_report(3, MarkFolderReadBreakdown::new(1, 2, 0, 0)),
                MarkFolderReadReconciliation::FolderDeltaRequired,
            ),
            (
                item_report(1, MarkFolderReadBreakdown::new(0, 0, 1, 0)),
                MarkFolderReadReconciliation::FolderDeltaRequired,
            ),
            (
                item_report(2, MarkFolderReadBreakdown::new(0, 0, 0, 2)),
                MarkFolderReadReconciliation::FolderDeltaRequired,
            ),
        ];

        for (provider_report, expected_reconciliation) in cases {
            let fixture =
                FolderReadFixture::open(MailCapabilities::full_access(), Ok(provider_report)).await;
            let cache_before = fixture.cache_snapshot().await;

            let outcome = fixture
                .workflow
                .mark_folder_read(&fixture.folder)
                .await
                .expect("synthetic provider report is returned");
            assert_eq!(outcome.report(), provider_report);
            assert_eq!(outcome.reconciliation(), expected_reconciliation);
            assert_eq!(
                fixture
                    .workflow
                    .folder_write_sync_required(&fixture.folder)
                    .await
                    .expect("folder marker is readable"),
                expected_reconciliation == MarkFolderReadReconciliation::FolderDeltaRequired,
                "marker state follows report {provider_report:?}"
            );
            assert_eq!(fixture.cache_snapshot().await, cache_before);
            fixture.close().await;
        }
    });
}

#[test]
fn mark_folder_read_cancellation_after_dispatch_keeps_marker() {
    smol::block_on(async {
        let fixture = FolderReadFixture::open(
            MailCapabilities::full_access(),
            Ok(MarkFolderReadReport::FolderLevel(
                MarkFolderReadStatus::Confirmed,
            )),
        )
        .await;
        let cache_before = fixture.cache_snapshot().await;
        let (provider_started, release_provider) = fixture.provider.hold_next_mark_folder_read();
        let executor = smol::Executor::new();
        let workflow = Arc::clone(&fixture.workflow);
        let folder = fixture.folder.clone();
        let cancelled_result = smol::block_on(executor.run(async {
            let pending = executor.spawn(async move { workflow.mark_folder_read(&folder).await });
            provider_started
                .recv()
                .await
                .expect("synthetic provider pauses after dispatch");
            pending.cancel().await
        }));

        assert!(cancelled_result.is_none());
        assert_eq!(mark_folder_read_call_count(&fixture.provider), 1);
        assert!(
            fixture
                .workflow
                .folder_write_sync_required(&fixture.folder)
                .await
                .expect("folder marker is readable")
        );
        assert_eq!(
            fixture.workflow.mark_folder_read(&fixture.folder).await,
            Err(MailWorkflowError::FolderSyncRequired),
            "another folder write stays blocked after cancellation"
        );
        assert_eq!(mark_folder_read_call_count(&fixture.provider), 1);
        assert_eq!(fixture.cache_snapshot().await, cache_before);
        drop(release_provider);

        let FolderReadFixture {
            _directory: directory,
            account,
            folder,
            cache,
            provider,
            workflow,
        } = fixture;
        drop(workflow);
        cache.close_for_tests().await;

        let reopened_cache = open_cache(&directory, account.clone()).await;
        assert!(
            reopened_cache
                .folder_write_sync_required(&folder)
                .await
                .expect("persisted folder marker is readable after reopening")
        );
        provider
            .pages
            .lock()
            .expect("synthetic delta page queue is healthy")
            .push_back(Ok(page_response(completed_message_delta_page(
                "mark-folder-read-cancellation-recovery",
                Vec::new(),
            ))));
        let reopened_workflow = MailWorkflow::new(account, provider, reopened_cache.clone());
        reopened_workflow
            .synchronize_account(started_at() + Duration::from_secs(1), &ignore_sync_progress)
            .await
            .expect("a complete folder delta sync reconciles the marker");
        assert!(
            !reopened_cache
                .folder_write_sync_required(&folder)
                .await
                .expect("completed delta sync clears the folder marker")
        );
        drop(reopened_workflow);
        reopened_cache.close_for_tests().await;
    });
}
