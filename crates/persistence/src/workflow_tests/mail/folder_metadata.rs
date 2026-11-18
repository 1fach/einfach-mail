use std::sync::Mutex;

use crate::shared::store::CacheFailure;
use einfach_mail_application::ReadStateUpdateOutcome;
use einfach_mail_domain::{MailFolder, MailFolderKind, MailFolderKindResolution, UnreadCount};

use super::*;

type FixtureWorkflow = MailWorkflow<FixtureProvider, SqliteAccountCache>;

fn started_at() -> std::time::SystemTime {
    UNIX_EPOCH + Duration::from_secs(1_800_000_000)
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

/// Synchronizes an Inbox that holds three unread messages and reports `provider_unread`.
async fn workflow_with_three_unread_messages(
    cache: &SqliteAccountCache,
    provider_unread: u32,
) -> FixtureWorkflow {
    let account = account_id();
    let inbox = folder(&account).with_unread_count(Some(UnreadCount::new(provider_unread)));
    let page = completed_message_delta_page(
        "folder-metadata",
        vec![
            unread_message("message-1"),
            unread_message("message-2"),
            unread_message("message-3"),
        ],
    );
    let provider = FixtureProvider::new(
        account.clone(),
        vec![inbox],
        [Ok(page_response(page))],
        Err(MailOperationError::ServiceUnavailable),
    );
    let workflow = MailWorkflow::new(account, provider, cache.clone());
    workflow
        .synchronize_account(started_at(), &ignore_sync_progress)
        .await
        .expect("synthetic Inbox synchronizes");
    workflow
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
fn a_confirmed_read_state_changes_the_folder_unread_count_once() {
    smol::block_on(async {
        let directory = TempDir::new().expect("temporary directory is created");
        let account = account_id();
        let inbox = folder(&account).reference().clone();
        let cache = open_cache(&directory, account).await;
        let workflow = workflow_with_three_unread_messages(&cache, 40).await;
        assert_eq!(inbox_unread_count(&workflow).await, Some(40));

        for (requested, expected_count) in [
            (ReadState::Read, 39),
            (ReadState::Read, 39),
            (ReadState::Unread, 40),
        ] {
            assert_eq!(
                workflow
                    .set_message_read_state(&inbox, &message("message-1"), requested)
                    .await,
                Ok(ReadStateUpdateOutcome::ConfirmedAndCached(requested))
            );
            assert_eq!(inbox_unread_count(&workflow).await, Some(expected_count));
        }

        drop(workflow);
        cache.close_for_tests().await;
    });
}

#[test]
fn a_confirmed_read_state_that_misses_the_cache_keeps_the_folder_unread_count() {
    smol::block_on(async {
        let directory = TempDir::new().expect("temporary directory is created");
        let account = account_id();
        let inbox = folder(&account).reference().clone();
        let cache = open_cache(&directory, account).await;
        let workflow = workflow_with_three_unread_messages(&cache, 40).await;
        cache
            .execute_batch_for_tests(
                "CREATE TRIGGER fail_read_state_write
                 BEFORE UPDATE OF is_read ON mail_messages
                 BEGIN SELECT RAISE(ABORT, 'synthetic read-state failure'); END;",
            )
            .await
            .expect("synthetic failure trigger is installed");

        assert_eq!(
            workflow
                .set_message_read_state(&inbox, &message("message-1"), ReadState::Read)
                .await,
            Ok(ReadStateUpdateOutcome::ConfirmedNeedsSync {
                state: ReadState::Read,
                cache_error: MailCacheError::Unavailable,
            })
        );
        assert_eq!(inbox_unread_count(&workflow).await, Some(40));

        drop(workflow);
        cache.close_for_tests().await;
    });
}

/// Returns one empty final page for each folder that the synchronizations visit.
fn empty_final_pages(
    count: usize,
) -> impl Iterator<Item = Result<MessageDeltaResponse, MailOperationError>> {
    (0..count).map(|index| {
        Ok(page_response(completed_message_delta_page(
            &format!("empty-{index}"),
            Vec::new(),
        )))
    })
}

const ALL_FOLDER_KINDS: [MailFolderKind; 6] = [
    MailFolderKind::Inbox,
    MailFolderKind::SentItems,
    MailFolderKind::Drafts,
    MailFolderKind::Archive,
    MailFolderKind::DeletedItems,
    MailFolderKind::JunkEmail,
];

fn kinds(assignments: &[(MailFolderKind, &MailFolder)]) -> MailFolderKindResolution {
    let mut resolution = MailFolderKindResolution::new();
    for kind in ALL_FOLDER_KINDS {
        resolution.confirm_absent(kind);
    }
    for (kind, folder) in assignments {
        assert!(
            resolution.assign(*kind, folder.reference().folder_id().clone()),
            "synthetic assignments are one-to-one"
        );
    }
    resolution
}

fn set_folder_kinds_result(
    result: &Mutex<Result<MailFolderKindResolution, MailOperationError>>,
    next: Result<MailFolderKindResolution, MailOperationError>,
) {
    *result
        .lock()
        .expect("synthetic folder-kind result mutex is not poisoned") = next;
}

async fn cached_kind(workflow: &FixtureWorkflow, folder: &MailFolder) -> Option<MailFolderKind> {
    workflow
        .list_cached_folders()
        .await
        .expect("cached folders are readable")
        .into_iter()
        .find(|cached| cached.reference() == folder.reference())
        .expect("synthetic folder is cached")
        .kind()
}

async fn stored_kinds(
    cache: &SqliteAccountCache,
    account_id: &AccountId,
) -> Vec<(String, Option<String>)> {
    let account_id = account_id.as_str().to_owned();
    cache
        .client
        .conn_and_then(move |connection| {
            let mut statement = connection.prepare(
                "SELECT folder_id, kind FROM mail_folders WHERE account_id = ?1 ORDER BY folder_id",
            )?;
            let rows = statement.query_map([account_id], |row| Ok((row.get(0)?, row.get(1)?)))?;
            Ok::<_, CacheFailure>(rows.collect::<Result<Vec<_>, _>>()?)
        })
        .await
        .expect("synthetic folder kinds are readable from storage")
}

#[test]
fn folder_kinds_resolve_once_and_again_only_when_a_new_folder_appears() {
    smol::block_on(async {
        let directory = TempDir::new().expect("temporary directory is created");
        let account = account_id();
        let inbox = folder(&account);
        let archive = archive_folder(&account);
        let deleted_items = deleted_items_folder(&account);
        let added = MailFolder::new(
            FolderReference::new(
                account.clone(),
                FolderId::try_from("folder-added".to_owned())
                    .expect("synthetic folder ID is valid"),
            ),
            None,
            "Synthetic added folder".to_owned(),
        )
        .expect("synthetic added folder is valid");
        let first_listing = vec![inbox.clone(), archive.clone(), deleted_items.clone()];
        let later_listing = [first_listing.clone(), vec![added.clone()]].concat();
        let provider = FixtureProvider::new(
            account.clone(),
            later_listing,
            empty_final_pages(10),
            Err(MailOperationError::ServiceUnavailable),
        );
        provider
            .folder_snapshots
            .lock()
            .expect("synthetic folder snapshot mutex is not poisoned")
            .extend([first_listing.clone(), first_listing]);
        set_folder_kinds_result(
            &provider.folder_kinds_result,
            Ok(kinds(&[
                (MailFolderKind::Inbox, &inbox),
                (MailFolderKind::Archive, &archive),
            ])),
        );
        let resolutions = Arc::clone(&provider.folder_kinds_calls);
        let cache = open_cache(&directory, account.clone()).await;
        let workflow = MailWorkflow::new(account, provider, cache.clone());

        workflow
            .synchronize_account(started_at(), &ignore_sync_progress)
            .await
            .expect("first synchronization completes");
        assert_eq!(resolutions.load(Ordering::Relaxed), 1);
        assert_eq!(
            cached_kind(&workflow, &inbox).await,
            Some(MailFolderKind::Inbox)
        );
        assert_eq!(
            cached_kind(&workflow, &archive).await,
            Some(MailFolderKind::Archive)
        );
        assert_eq!(cached_kind(&workflow, &deleted_items).await, None);

        workflow
            .synchronize_account(started_at(), &ignore_sync_progress)
            .await
            .expect("second synchronization completes");
        assert_eq!(resolutions.load(Ordering::Relaxed), 1);

        workflow
            .synchronize_account(started_at(), &ignore_sync_progress)
            .await
            .expect("third synchronization completes");
        assert_eq!(resolutions.load(Ordering::Relaxed), 2);
        assert_eq!(
            cached_kind(&workflow, &inbox).await,
            Some(MailFolderKind::Inbox)
        );
        assert_eq!(cached_kind(&workflow, &added).await, None);

        drop(workflow);
        cache.close_for_tests().await;
    });
}

#[test]
fn partial_kind_resolution_keeps_delta_sync_and_retries_until_complete() {
    smol::block_on(async {
        let directory = TempDir::new().expect("temporary directory is created");
        let account = account_id();
        let inbox = folder(&account);
        let archive = archive_folder(&account);
        let added = MailFolder::new(
            FolderReference::new(
                account.clone(),
                FolderId::try_from("synthetic-added-folder".to_owned())
                    .expect("synthetic folder ID is valid"),
            ),
            None,
            "Synthetic added folder".to_owned(),
        )
        .expect("synthetic folder is valid");
        let first_listing = vec![inbox.clone(), archive.clone()];
        let later_listing = [first_listing.clone(), vec![added.clone()]].concat();
        let provider = FixtureProvider::new(
            account.clone(),
            later_listing.clone(),
            empty_final_pages(8),
            Err(MailOperationError::ServiceUnavailable),
        );
        provider
            .folder_snapshots
            .lock()
            .expect("synthetic folder snapshot mutex is not poisoned")
            .extend([first_listing, later_listing.clone(), later_listing]);
        let resolutions = Arc::clone(&provider.folder_kinds_calls);
        let folder_results = Arc::clone(&provider.folder_kinds_result);
        let delta_requests = Arc::clone(&provider.requests);
        set_folder_kinds_result(
            &folder_results,
            Ok(kinds(&[(MailFolderKind::Inbox, &inbox)])),
        );
        let cache = open_cache(&directory, account.clone()).await;
        let workflow = MailWorkflow::new(account.clone(), provider, cache.clone());

        let initial = workflow
            .synchronize_account(started_at(), &ignore_sync_progress)
            .await
            .expect("initial complete kind resolution and delta sync succeed");
        assert_eq!((initial.folder_count(), initial.page_count()), (2, 2));
        assert_eq!(resolutions.load(Ordering::Relaxed), 1);
        assert_eq!(
            delta_requests
                .lock()
                .expect("synthetic delta request log mutex is not poisoned")
                .len(),
            2
        );
        assert!(
            !cache
                .has_unresolved_folder_kinds(&account)
                .await
                .expect("initial kind retry state is readable")
        );

        let mut partial = MailFolderKindResolution::new();
        for kind in ALL_FOLDER_KINDS {
            if kind != MailFolderKind::Archive && kind != MailFolderKind::Inbox {
                partial.confirm_absent(kind);
            }
        }
        partial.assign(MailFolderKind::Inbox, added.reference().folder_id().clone());
        set_folder_kinds_result(&folder_results, Ok(partial));

        let second = workflow
            .synchronize_account(started_at(), &ignore_sync_progress)
            .await
            .expect("partial kind resolution does not fail delta sync");
        assert_eq!((second.folder_count(), second.page_count()), (3, 3));
        assert_eq!(resolutions.load(Ordering::Relaxed), 2);
        assert_eq!(
            delta_requests
                .lock()
                .expect("synthetic delta request log mutex is not poisoned")
                .len(),
            5,
            "the second sync reaches every folder's delta work"
        );
        assert_eq!(cached_kind(&workflow, &inbox).await, None);
        assert_eq!(
            cached_kind(&workflow, &added).await,
            Some(MailFolderKind::Inbox)
        );
        assert!(
            stored_kinds(&cache, &account)
                .await
                .iter()
                .all(|(_, kind)| kind.is_some())
        );
        assert!(
            cache
                .has_unresolved_folder_kinds(&account)
                .await
                .expect("partial kind retry state is readable")
        );

        set_folder_kinds_result(
            &folder_results,
            Ok(kinds(&[
                (MailFolderKind::Inbox, &added),
                (MailFolderKind::Archive, &archive),
            ])),
        );
        let third = workflow
            .synchronize_account(started_at(), &ignore_sync_progress)
            .await
            .expect("the pending kind lookup retries and delta sync succeeds");
        assert_eq!((third.folder_count(), third.page_count()), (3, 3));
        assert_eq!(resolutions.load(Ordering::Relaxed), 3);
        assert_eq!(
            delta_requests
                .lock()
                .expect("synthetic delta request log mutex is not poisoned")
                .len(),
            8,
            "the retry sync reaches every folder's delta work"
        );
        assert_eq!(
            cached_kind(&workflow, &archive).await,
            Some(MailFolderKind::Archive)
        );
        assert!(
            !cache
                .has_unresolved_folder_kinds(&account)
                .await
                .expect("complete kind retry state is readable")
        );
        assert!(
            stored_kinds(&cache, &account)
                .await
                .iter()
                .all(|(_, kind)| kind.is_some())
        );

        drop(workflow);
        cache.close_for_tests().await;
    });
}

#[test]
fn a_failed_folder_kind_resolution_does_not_fail_the_sync_and_runs_again() {
    smol::block_on(async {
        let directory = TempDir::new().expect("temporary directory is created");
        let account = account_id();
        let inbox = folder(&account);
        let provider = FixtureProvider::new(
            account.clone(),
            vec![inbox.clone()],
            empty_final_pages(2),
            Err(MailOperationError::ServiceUnavailable),
        );
        let kinds_result = Arc::clone(&provider.folder_kinds_result);
        set_folder_kinds_result(&kinds_result, Err(MailOperationError::ServiceUnavailable));
        let resolutions = Arc::clone(&provider.folder_kinds_calls);
        let cache = open_cache(&directory, account.clone()).await;
        let workflow = MailWorkflow::new(account, provider, cache.clone());

        let report = workflow
            .synchronize_account(started_at(), &ignore_sync_progress)
            .await
            .expect("synchronization completes without folder kinds");
        assert_eq!((report.folder_count(), report.page_count()), (1, 1));
        assert_eq!(resolutions.load(Ordering::Relaxed), 1);
        assert_eq!(cached_kind(&workflow, &inbox).await, None);

        set_folder_kinds_result(&kinds_result, Ok(kinds(&[(MailFolderKind::Inbox, &inbox)])));
        workflow
            .synchronize_account(started_at(), &ignore_sync_progress)
            .await
            .expect("next synchronization completes");
        assert_eq!(resolutions.load(Ordering::Relaxed), 2);
        assert_eq!(
            cached_kind(&workflow, &inbox).await,
            Some(MailFolderKind::Inbox)
        );

        drop(workflow);
        cache.close_for_tests().await;
    });
}
