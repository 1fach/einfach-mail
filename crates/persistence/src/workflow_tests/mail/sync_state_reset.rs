//! Provider-neutral cases for a server that rejects a stored sync state.
//!
//! The cursors are opaque strings. An EWS provider reports `ErrorInvalidSyncStateData`
//! as `MessageDeltaResponse::Reset` with a cursor that restarts the enumeration, and
//! `rebuild.rs` holds the Graph-shaped cases for the same port signal.

use einfach_mail_application::MailSyncProgress;
use einfach_mail_domain::{MailFolder, UnreadCount};

use super::*;

type FixtureWorkflow = MailWorkflow<FixtureProvider, SqliteAccountCache>;

fn started_at() -> std::time::SystemTime {
    UNIX_EPOCH + Duration::from_secs(1_800_000_000)
}

fn cursor(name: &str) -> MessageDeltaLink {
    MessageDeltaLink::from_opaque(format!("opaque-cursor-{name}"))
}

fn message(id: &str) -> MessageId {
    MessageId::try_from(id.to_owned()).expect("synthetic message ID is valid")
}

fn unread_message(id: &str) -> MessageDeltaChange {
    MessageDeltaChange::Upsert {
        id: message(id),
        patch: complete_patch("Synthetic subject".to_owned(), started_at()),
    }
}

fn page(
    changes: &[&str],
    progress: MessageDeltaProgress,
) -> Result<MessageDeltaResponse, MailOperationError> {
    let changes = changes.iter().copied().map(unread_message).collect();
    Ok(page_response(MessageDeltaPage::new(changes, progress)))
}

fn inbox_reporting(provider_unread: u32) -> MailFolder {
    folder(&account_id()).with_unread_count(Some(UnreadCount::new(provider_unread)))
}

fn workflow_over(
    cache: &SqliteAccountCache,
    provider_unread: u32,
    pages: impl IntoIterator<Item = Result<MessageDeltaResponse, MailOperationError>>,
) -> (
    FixtureWorkflow,
    Arc<std::sync::Mutex<Vec<MessageDeltaRequest>>>,
) {
    let provider = FixtureProvider::new(
        account_id(),
        vec![inbox_reporting(provider_unread)],
        pages,
        Err(MailOperationError::ServiceUnavailable),
    );
    let requests = Arc::clone(&provider.requests);
    (
        MailWorkflow::new(account_id(), provider, cache.clone()),
        requests,
    )
}

/// Completes a first round that caches `stale-a`, `stale-b`, and `kept`, all unread.
async fn baseline_snapshot(cache: &SqliteAccountCache, provider_unread: u32) {
    let (workflow, _) = workflow_over(
        cache,
        provider_unread,
        [page(
            &["stale-a", "stale-b", "kept"],
            MessageDeltaProgress::Complete(cursor("delta-1")),
        )],
    );
    workflow
        .synchronize_account(started_at(), &ignore_sync_progress)
        .await
        .expect("baseline snapshot completes");
}

async fn cached_ids(workflow: &FixtureWorkflow) -> Vec<String> {
    let mut ids: Vec<String> = workflow
        .list_cached_messages(folder(&account_id()).reference())
        .await
        .expect("cached messages are readable")
        .iter()
        .map(|message| message.id().as_str().to_owned())
        .collect();
    ids.sort();
    ids
}

async fn inbox_unread_count(workflow: &FixtureWorkflow) -> Option<u32> {
    let inbox = folder(&account_id());
    workflow
        .list_cached_folders()
        .await
        .expect("cached folders are readable")
        .into_iter()
        .find(|cached| cached.reference() == inbox.reference())
        .expect("synthetic Inbox is cached")
        .unread_count()
        .map(UnreadCount::get)
}

#[test]
fn a_reset_in_the_middle_of_a_run_rescans_and_replaces_the_folder_in_one_attempt() {
    smol::block_on(async {
        let directory = TempDir::new().expect("temporary directory is created");
        let cache = open_cache(&directory, account_id()).await;
        baseline_snapshot(&cache, 5).await;

        let (workflow, requests) = workflow_over(
            &cache,
            4,
            [
                page(
                    &["partial-only"],
                    MessageDeltaProgress::Next(cursor("page-1")),
                ),
                Ok(MessageDeltaResponse::Reset(cursor("restart"))),
                page(
                    &["kept", "fresh-1"],
                    MessageDeltaProgress::Next(cursor("rescan-1")),
                ),
                page(
                    &["fresh-2"],
                    MessageDeltaProgress::Complete(cursor("delta-2")),
                ),
            ],
        );
        let rebuilding_reports = AtomicUsize::new(0);
        workflow
            .synchronize_account(started_at() + Duration::from_secs(1), &|progress| {
                if progress == MailSyncProgress::Rebuilding {
                    rebuilding_reports.fetch_add(1, Ordering::Relaxed);
                }
            })
            .await
            .expect("the rescan after the reset completes in the same attempt");

        assert_eq!(
            requests
                .lock()
                .expect("synthetic request log mutex is healthy")
                .as_slice(),
            [
                MessageDeltaRequest::Continue(cursor("delta-1")),
                MessageDeltaRequest::Continue(cursor("page-1")),
                MessageDeltaRequest::Continue(cursor("restart")),
                MessageDeltaRequest::Continue(cursor("rescan-1")),
            ]
        );
        assert_eq!(rebuilding_reports.load(Ordering::Relaxed), 1);
        assert_eq!(
            cached_ids(&workflow).await,
            ["fresh-1", "fresh-2", "kept"],
            "unseen and partial-pass messages are removed by the final commit"
        );
        let state = workflow
            .cached_sync_state(folder(&account_id()).reference())
            .await
            .expect("sync state is readable")
            .expect("folder state exists");
        assert_eq!(state.delta_link(), Some(&cursor("delta-2")));
        assert!(state.next_link().is_none());
        assert!(!state.is_rebuilding());
        assert_eq!(
            inbox_unread_count(&workflow).await,
            Some(4),
            "the count follows the provider after the replacement commits"
        );
        cache.close_for_tests().await;
    });
}

#[test]
fn a_second_invalid_state_in_one_attempt_fails_without_another_request() {
    smol::block_on(async {
        let directory = TempDir::new().expect("temporary directory is created");
        let cache = open_cache(&directory, account_id()).await;
        baseline_snapshot(&cache, 3).await;

        let provider_pages = [
            Ok(MessageDeltaResponse::Reset(cursor("restart"))),
            Ok(MessageDeltaResponse::Reset(cursor("restart"))),
            page(
                &["never-requested"],
                MessageDeltaProgress::Complete(cursor("delta-2")),
            ),
        ];
        let (workflow, requests) = workflow_over(&cache, 3, provider_pages);

        assert_eq!(
            workflow
                .synchronize_account(started_at() + Duration::from_secs(1), &ignore_sync_progress)
                .await,
            Err(MailWorkflowError::RepeatedDeltaReset)
        );
        assert_eq!(
            requests
                .lock()
                .expect("synthetic request log mutex is healthy")
                .as_slice(),
            [
                MessageDeltaRequest::Continue(cursor("delta-1")),
                MessageDeltaRequest::Continue(cursor("restart")),
            ],
            "the attempt stops at the second invalid state"
        );
        assert_eq!(
            cached_ids(&workflow).await,
            ["kept", "stale-a", "stale-b"],
            "the previous snapshot stays readable"
        );
        let state = workflow
            .cached_sync_state(folder(&account_id()).reference())
            .await
            .expect("sync state is readable")
            .expect("folder state exists");
        assert_eq!(state.next_link(), Some(&cursor("restart")));
        assert!(state.is_rebuilding());
        cache.close_for_tests().await;
    });
}

#[test]
fn a_reset_keeps_the_pending_read_state_marker_until_the_rescan_commits() {
    smol::block_on(async {
        let directory = TempDir::new().expect("temporary directory is created");
        let cache = open_cache(&directory, account_id()).await;
        baseline_snapshot(&cache, 3).await;
        let inbox = folder(&account_id());
        cache
            .require_folder_write_sync(inbox.reference())
            .await
            .expect("a confirmed write leaves its folder marker");

        let (interrupted, _) = workflow_over(
            &cache,
            3,
            [
                Ok(MessageDeltaResponse::Reset(cursor("restart"))),
                page(&["kept"], MessageDeltaProgress::Next(cursor("rescan-1"))),
                Err(MailOperationError::ServiceUnavailable),
            ],
        );
        assert_eq!(
            interrupted
                .synchronize_account(started_at() + Duration::from_secs(1), &ignore_sync_progress)
                .await,
            Err(MailWorkflowError::Provider(
                MailOperationError::ServiceUnavailable
            ))
        );
        assert!(
            interrupted
                .folder_write_sync_required(inbox.reference())
                .await
                .expect("marker is readable after the interrupted rescan"),
            "the reset and the partial rescan leave the marker in place"
        );
        assert_eq!(
            cached_ids(&interrupted).await,
            ["kept", "stale-a", "stale-b"],
            "the old snapshot stays readable while the rescan is incomplete"
        );
        assert_eq!(inbox_unread_count(&interrupted).await, Some(3));
        drop(interrupted);

        let (resumed, requests) = workflow_over(
            &cache,
            3,
            [page(
                &["kept"],
                MessageDeltaProgress::Complete(cursor("delta-2")),
            )],
        );
        resumed
            .synchronize_account(started_at() + Duration::from_secs(2), &ignore_sync_progress)
            .await
            .expect("the saved rescan resumes and commits");
        assert_eq!(
            requests
                .lock()
                .expect("synthetic request log mutex is healthy")
                .as_slice(),
            [MessageDeltaRequest::Continue(cursor("rescan-1"))]
        );
        assert!(
            !resumed
                .folder_write_sync_required(inbox.reference())
                .await
                .expect("marker is readable after the commit"),
            "the committed rescan clears the marker like any complete round"
        );
        assert_eq!(cached_ids(&resumed).await, ["kept"]);
        cache.close_for_tests().await;
    });
}
