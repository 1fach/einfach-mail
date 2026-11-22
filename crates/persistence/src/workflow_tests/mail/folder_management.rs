use super::*;
use einfach_mail_application::{
    FolderCreateRequest, FolderHierarchyEntry, FolderHierarchyEntryKind, FolderHierarchySnapshot,
    FolderMoveRequest, FolderMutationOutcome, FolderRenameRequest, ReadStateUpdateOutcome,
};
use einfach_mail_domain::{
    FolderDisplayName, MailAction, MailCapabilities, MailFolderKindResolution,
};

const STARTED_AT_SECS: u64 = 1_800_000_000;

struct FolderWorkflow {
    _directory: TempDir,
    account: AccountId,
    provider: FixtureProvider,
    workflow: MailWorkflow<FixtureProvider, SqliteAccountCache>,
}

impl FolderWorkflow {
    async fn ready(capabilities: MailCapabilities, folders: Vec<MailFolder>) -> Self {
        let directory = TempDir::new().expect("temporary directory is created");
        let account = account_id();
        let pages = (0..folders.len()).map(|index| {
            Ok(page_response(completed_message_delta_page(
                &format!("initial-folder-{index}"),
                Vec::new(),
            )))
        });
        let provider = FixtureProvider::new(
            account.clone(),
            folders,
            pages,
            Err(MailOperationError::ServiceUnavailable),
        )
        .with_mail_capabilities(capabilities)
        .with_folder_kinds_result(Ok(resolved_absent_kinds()));
        let cache = open_cache(&directory, account.clone()).await;
        let workflow = MailWorkflow::new(account.clone(), provider.clone(), cache.clone());
        workflow
            .synchronize_account(started_at(), &ignore_sync_progress)
            .await
            .expect("synthetic account sync initializes folder-write readiness");

        Self {
            _directory: directory,
            account,
            provider,
            workflow,
        }
    }

    fn queue_hierarchies(
        &self,
        snapshots: impl IntoIterator<Item = Result<FolderHierarchySnapshot, MailOperationError>>,
    ) {
        self.provider
            .fresh_hierarchy_snapshots
            .lock()
            .expect("synthetic hierarchy queue mutex is healthy")
            .extend(snapshots);
    }

    fn queue_write_results(
        &self,
        results: impl IntoIterator<Item = Result<FolderReference, MailOperationError>>,
    ) {
        self.provider
            .folder_write_results
            .lock()
            .expect("synthetic folder-write result mutex is healthy")
            .extend(results);
    }

    fn queue_sync(&self, folders: Vec<MailFolder>, page_scopes: &[&str]) {
        self.provider
            .folder_snapshots
            .lock()
            .expect("synthetic folder snapshot mutex is healthy")
            .push_back(folders);
        self.provider
            .pages
            .lock()
            .expect("synthetic delta queue mutex is healthy")
            .extend(page_scopes.iter().map(|scope| {
                Ok(page_response(completed_message_delta_page(
                    scope,
                    Vec::new(),
                )))
            }));
    }

    async fn cached_folders(&self) -> Vec<MailFolder> {
        self.workflow
            .list_cached_folders()
            .await
            .expect("cached folder snapshot is readable")
    }

    fn fresh_read_count(&self) -> usize {
        self.provider.fresh_hierarchy_calls.load(Ordering::Relaxed)
    }

    fn writes(&self) -> Vec<FolderWriteCall> {
        self.provider
            .folder_write_calls
            .lock()
            .expect("synthetic folder-write log mutex is healthy")
            .clone()
    }
}

fn started_at() -> std::time::SystemTime {
    UNIX_EPOCH + Duration::from_secs(STARTED_AT_SECS)
}

fn capabilities(extra: impl IntoIterator<Item = MailAction>) -> MailCapabilities {
    MailCapabilities::from_actions(
        [
            MailAction::SetReadState,
            MailAction::SetFollowUpFlagStatus,
            MailAction::Send,
            MailAction::Reply,
            MailAction::Move,
            MailAction::Delete,
            MailAction::SetJunkStatus,
            MailAction::Copy,
            MailAction::MarkFolderRead,
        ]
        .into_iter()
        .chain(extra),
    )
}

fn resolved_absent_kinds() -> MailFolderKindResolution {
    let mut resolution = MailFolderKindResolution::new();
    for kind in [
        MailFolderKind::Inbox,
        MailFolderKind::SentItems,
        MailFolderKind::Drafts,
        MailFolderKind::Archive,
        MailFolderKind::DeletedItems,
        MailFolderKind::JunkEmail,
    ] {
        resolution.confirm_absent(kind);
    }
    resolution
}

fn account_folder(account: &AccountId, id: &str) -> FolderReference {
    FolderReference::new(
        account.clone(),
        FolderId::try_from(id.to_owned()).expect("synthetic folder ID is valid"),
    )
}

fn hierarchy_entry(
    reference: &FolderReference,
    parent: Option<FolderReference>,
    hidden: bool,
    kind: FolderHierarchyEntryKind,
) -> FolderHierarchyEntry {
    FolderHierarchyEntry::new(reference.clone(), parent, hidden, kind)
}

fn hierarchy(account: &AccountId, entries: Vec<FolderHierarchyEntry>) -> FolderHierarchySnapshot {
    hierarchy_with_root(account, "synthetic-mailbox-root", entries)
}

fn hierarchy_with_root(
    account: &AccountId,
    root_id: &str,
    entries: Vec<FolderHierarchyEntry>,
) -> FolderHierarchySnapshot {
    FolderHierarchySnapshot::try_new(account.clone(), account_folder(account, root_id), entries)
        .expect("synthetic hierarchy is complete and valid")
}

fn ordinary_entry(reference: &FolderReference) -> FolderHierarchyEntry {
    hierarchy_entry(
        reference,
        None,
        false,
        FolderHierarchyEntryKind::OrdinaryMailFolder,
    )
}

fn display_name(value: &str) -> FolderDisplayName {
    FolderDisplayName::new(value.to_owned()).expect("synthetic folder name is valid")
}

fn mail_folder(
    reference: FolderReference,
    parent: Option<FolderReference>,
    name: &str,
) -> MailFolder {
    MailFolder::new(reference, parent, name.to_owned()).expect("synthetic visible folder is valid")
}

fn empty_sync_page(scope: &str) -> Result<MessageDeltaResponse, MailOperationError> {
    Ok(page_response(completed_message_delta_page(
        scope,
        Vec::new(),
    )))
}

#[test]
fn create_folder_reads_fresh_hierarchy_twice_and_syncs_provider_result() {
    smol::block_on(async {
        let account = account_id();
        let existing = folder(&account);
        let existing_reference = existing.reference().clone();
        let harness = FolderWorkflow::ready(
            capabilities([MailAction::CreateFolder]),
            vec![existing.clone()],
        )
        .await;
        let snapshot = hierarchy(&account, vec![ordinary_entry(&existing_reference)]);
        harness.queue_hierarchies([Ok(snapshot.clone()), Ok(snapshot)]);

        let created_reference = account_folder(&account, "synthetic-created-folder");
        let request = FolderCreateRequest::new(None, display_name("Projects"));
        harness.queue_write_results([Ok(created_reference.clone())]);
        harness.queue_sync(
            vec![
                existing,
                mail_folder(created_reference.clone(), None, "Projects"),
            ],
            &["create-existing", "create-new"],
        );

        let outcome = harness
            .workflow
            .create_folder(request.clone())
            .await
            .expect("synthetic folder creation succeeds");

        assert_eq!(
            outcome,
            FolderMutationOutcome::ConfirmedAndSynced(created_reference.clone())
        );
        assert_eq!(harness.fresh_read_count(), 2);
        assert_eq!(
            harness.writes(),
            vec![FolderWriteCall::Create(harness.account.clone(), request)]
        );
        let cached = harness.cached_folders().await;
        assert_eq!(cached.len(), 2);
        assert!(cached.iter().any(|entry| {
            entry.reference() == &created_reference && entry.display_name() == "Projects"
        }));
    });
}

#[test]
fn child_create_uses_visible_parent_and_converges_through_sync() {
    smol::block_on(async {
        let account = account_id();
        let parent = account_folder(&account, "synthetic-create-parent");
        let existing_parent = mail_folder(parent.clone(), None, "Projects");
        let harness = FolderWorkflow::ready(
            capabilities([MailAction::CreateFolder]),
            vec![existing_parent.clone()],
        )
        .await;
        let snapshot = hierarchy(&account, vec![ordinary_entry(&parent)]);
        harness.queue_hierarchies([Ok(snapshot.clone()), Ok(snapshot)]);

        let created = account_folder(&account, "synthetic-created-child");
        let request = FolderCreateRequest::new(Some(parent.clone()), display_name("Research"));
        harness.queue_write_results([Ok(created.clone())]);
        harness.queue_sync(
            vec![
                existing_parent,
                mail_folder(created.clone(), Some(parent.clone()), "Research"),
            ],
            &["child-create-parent", "child-create-child"],
        );

        let outcome = harness
            .workflow
            .create_folder(request.clone())
            .await
            .expect("synthetic child folder creation succeeds");

        assert_eq!(
            outcome,
            FolderMutationOutcome::ConfirmedAndSynced(created.clone())
        );
        assert_eq!(harness.fresh_read_count(), 2);
        assert_eq!(
            harness.writes(),
            vec![FolderWriteCall::Create(harness.account.clone(), request)]
        );

        let cached = harness.cached_folders().await;
        assert_eq!(cached.len(), 2);
        let cached_child = cached
            .iter()
            .find(|entry| entry.reference() == &created)
            .expect("full account sync caches the created child");
        assert_eq!(cached_child.parent(), Some(&parent));
        assert_eq!(cached_child.display_name(), "Research");
    });
}

#[test]
fn second_fresh_hierarchy_read_holds_the_account_reservation() {
    smol::block_on(async {
        let account = account_id();
        let existing = folder(&account);
        let existing_reference = existing.reference().clone();
        let harness = FolderWorkflow::ready(
            capabilities([MailAction::CreateFolder]),
            vec![existing.clone()],
        )
        .await;
        let snapshot = hierarchy(&account, vec![ordinary_entry(&existing_reference)]);
        harness.queue_hierarchies([Ok(snapshot.clone()), Ok(snapshot)]);
        let created = account_folder(&account, "synthetic-reserved-create");
        harness.queue_write_results([Ok(created.clone())]);
        harness.queue_sync(
            vec![existing, mail_folder(created.clone(), None, "Reserved")],
            &["reserved-existing", "reserved-created"],
        );
        let provider = harness.provider.clone();
        let (read_started, release_read) = provider.hold_fresh_hierarchy_call(1);
        let workflow = std::sync::Arc::new(harness.workflow);
        let (result_sender, result_receiver) = smol::channel::bounded(1);
        let operation_workflow = std::sync::Arc::clone(&workflow);
        smol::spawn(async move {
            let result = operation_workflow
                .create_folder(FolderCreateRequest::new(None, display_name("Reserved")))
                .await;
            let _ = result_sender.send(result).await;
        })
        .detach();

        read_started
            .recv()
            .await
            .expect("second hierarchy read reaches its test gate");
        assert_eq!(provider.fresh_hierarchy_calls.load(Ordering::Relaxed), 2);
        assert_eq!(
            workflow
                .synchronize_account(started_at(), &ignore_sync_progress)
                .await,
            Err(MailWorkflowError::OperationInProgress)
        );
        assert_eq!(provider.folder_list_calls.load(Ordering::Relaxed), 1);
        assert!(
            provider
                .folder_write_calls
                .lock()
                .expect("synthetic folder-write log mutex is healthy")
                .is_empty()
        );

        release_read
            .send(())
            .await
            .expect("second hierarchy read is released");
        assert_eq!(
            result_receiver
                .recv()
                .await
                .expect("folder operation returns its result"),
            Ok(FolderMutationOutcome::ConfirmedAndSynced(created))
        );
        assert_eq!(provider.folder_list_calls.load(Ordering::Relaxed), 2);
    });
}

#[test]
fn rename_folder_reads_twice_and_converges_through_full_sync() {
    smol::block_on(async {
        let account = account_id();
        let target = account_folder(&account, "synthetic-rename-target");
        let original = mail_folder(target.clone(), None, "Original");
        let harness =
            FolderWorkflow::ready(capabilities([MailAction::RenameFolder]), vec![original]).await;
        let snapshot = hierarchy(&account, vec![ordinary_entry(&target)]);
        harness.queue_hierarchies([Ok(snapshot.clone()), Ok(snapshot)]);
        harness.queue_write_results([Ok(target.clone())]);
        harness.queue_sync(
            vec![mail_folder(target.clone(), None, "Renamed")],
            &["rename-target"],
        );
        let request = FolderRenameRequest::new(target.clone(), display_name("Renamed"));

        let outcome = harness
            .workflow
            .rename_folder(request.clone())
            .await
            .expect("synthetic folder rename succeeds");

        assert_eq!(
            outcome,
            FolderMutationOutcome::ConfirmedAndSynced(target.clone())
        );
        assert_eq!(harness.fresh_read_count(), 2);
        assert_eq!(
            harness.writes(),
            vec![FolderWriteCall::Rename(
                harness.account.clone(),
                request,
                account_folder(&harness.account, "synthetic-mailbox-root"),
            )]
        );
        assert_eq!(
            harness.provider.folder_kinds_calls.load(Ordering::Relaxed),
            3
        );
        assert_eq!(harness.cached_folders().await[0].display_name(), "Renamed");
    });
}

#[test]
fn rename_passes_expected_parent_from_second_snapshot() {
    smol::block_on(async {
        let account = account_id();
        let target = account_folder(&account, "synthetic-rename-target");
        let first_parent = account_folder(&account, "synthetic-first-parent");
        let second_parent = account_folder(&account, "synthetic-second-parent");
        let original = mail_folder(target.clone(), None, "Original");
        let harness =
            FolderWorkflow::ready(capabilities([MailAction::RenameFolder]), vec![original]).await;
        let first = hierarchy(
            &account,
            vec![
                ordinary_entry(&first_parent),
                hierarchy_entry(
                    &target,
                    Some(first_parent),
                    false,
                    FolderHierarchyEntryKind::OrdinaryMailFolder,
                ),
            ],
        );
        let second = hierarchy(
            &account,
            vec![
                ordinary_entry(&second_parent),
                hierarchy_entry(
                    &target,
                    Some(second_parent.clone()),
                    false,
                    FolderHierarchyEntryKind::OrdinaryMailFolder,
                ),
            ],
        );
        harness.queue_hierarchies([Ok(first), Ok(second)]);
        let request = FolderRenameRequest::new(target, display_name("Renamed"));
        harness.queue_write_results([Err(MailOperationError::ServiceUnavailable)]);

        let outcome = harness.workflow.rename_folder(request.clone()).await;

        assert_eq!(outcome, Err(MailOperationError::ServiceUnavailable.into()));
        assert_eq!(harness.fresh_read_count(), 2);
        assert_eq!(
            harness.writes(),
            vec![FolderWriteCall::Rename(account, request, second_parent,)]
        );
    });
}

#[test]
fn rename_of_root_child_passes_mailbox_root_from_second_snapshot() {
    smol::block_on(async {
        let account = account_id();
        let target = account_folder(&account, "synthetic-root-child");
        let first_root = account_folder(&account, "synthetic-first-root");
        let second_root = account_folder(&account, "synthetic-second-root");
        let original = mail_folder(target.clone(), None, "Original");
        let harness =
            FolderWorkflow::ready(capabilities([MailAction::RenameFolder]), vec![original]).await;
        let first = hierarchy_with_root(
            &account,
            "synthetic-first-root",
            vec![ordinary_entry(&target)],
        );
        let second = hierarchy_with_root(
            &account,
            "synthetic-second-root",
            vec![ordinary_entry(&target)],
        );
        harness.queue_hierarchies([Ok(first), Ok(second)]);
        let request = FolderRenameRequest::new(target, display_name("Renamed"));
        harness.queue_write_results([Err(MailOperationError::ServiceUnavailable)]);

        let outcome = harness.workflow.rename_folder(request.clone()).await;

        assert_eq!(outcome, Err(MailOperationError::ServiceUnavailable.into()));
        assert_eq!(harness.fresh_read_count(), 2);
        assert_ne!(first_root, second_root);
        assert_eq!(
            harness.writes(),
            vec![FolderWriteCall::Rename(account, request, second_root)]
        );
    });
}

#[test]
fn move_folder_uses_provider_returned_id_and_syncs_the_new_tree() {
    smol::block_on(async {
        let account = account_id();
        let source = account_folder(&account, "synthetic-move-source");
        let destination = account_folder(&account, "synthetic-move-destination");
        let old_source = mail_folder(source.clone(), None, "Source");
        let old_destination = mail_folder(destination.clone(), None, "Destination");
        let harness = FolderWorkflow::ready(
            capabilities([MailAction::MoveFolder]),
            vec![old_source.clone(), old_destination.clone()],
        )
        .await;
        let snapshot = hierarchy(
            &account,
            vec![ordinary_entry(&source), ordinary_entry(&destination)],
        );
        harness.queue_hierarchies([Ok(snapshot.clone()), Ok(snapshot)]);
        let moved_reference = account_folder(&account, "synthetic-moved-folder-id");
        harness.queue_write_results([Ok(moved_reference.clone())]);
        harness.queue_sync(
            vec![
                old_destination,
                mail_folder(moved_reference.clone(), Some(destination.clone()), "Source"),
            ],
            &["move-destination", "move-returned-id"],
        );
        let request = FolderMoveRequest::new(source.clone(), destination.clone());

        let outcome = harness
            .workflow
            .move_folder(request.clone())
            .await
            .expect("synthetic folder move succeeds");

        assert_eq!(
            outcome,
            FolderMutationOutcome::ConfirmedAndSynced(moved_reference.clone())
        );
        assert_eq!(harness.fresh_read_count(), 2);
        assert_eq!(
            harness.writes(),
            vec![FolderWriteCall::Move(harness.account.clone(), request)]
        );
        let cached = harness.cached_folders().await;
        assert_eq!(cached.len(), 2);
        assert!(cached.iter().any(|entry| {
            entry.reference() == &moved_reference && entry.parent() == Some(&destination)
        }));
        assert!(!cached.iter().any(|entry| entry.reference() == &source));
    });
}

#[test]
fn account_mismatch_and_missing_exact_capability_precede_hierarchy_reads() {
    smol::block_on(async {
        let account = account_id();
        let existing = folder(&account);
        let harness = FolderWorkflow::ready(MailCapabilities::full_access(), vec![existing]).await;
        let foreign = AccountId::try_from("synthetic-foreign-account".to_owned())
            .expect("synthetic foreign account is valid");
        let request = FolderRenameRequest::new(
            account_folder(&foreign, "synthetic-foreign-folder"),
            display_name("Renamed"),
        );
        let before = harness.cached_folders().await;

        assert_eq!(
            harness.workflow.rename_folder(request).await,
            Err(MailWorkflowError::AccountMismatch)
        );
        assert_eq!(harness.fresh_read_count(), 0);
        assert!(harness.writes().is_empty());
        assert!(
            harness
                .provider
                .junk_status_provider_calls
                .lock()
                .expect("synthetic provider call log mutex is healthy")
                .is_empty()
        );
        assert_eq!(harness.cached_folders().await, before);

        let request = FolderCreateRequest::new(None, display_name("Projects"));
        assert_eq!(
            harness.workflow.create_folder(request).await,
            Err(MailWorkflowError::Provider(
                MailOperationError::UnsupportedOperation
            ))
        );
        assert_eq!(harness.fresh_read_count(), 0);
        assert!(harness.writes().is_empty());
        assert_eq!(
            harness
                .provider
                .junk_status_provider_calls
                .lock()
                .expect("synthetic provider call log mutex is healthy")
                .as_slice(),
            &["mail_capabilities"]
        );
        assert_eq!(harness.cached_folders().await, before);
    });
}

#[test]
fn create_rename_and_move_refuse_hidden_search_and_unsupported_folders() {
    smol::block_on(async {
        for (hidden, kind, expected) in [
            (
                true,
                FolderHierarchyEntryKind::OrdinaryMailFolder,
                MailWorkflowError::FolderNotFound,
            ),
            (
                false,
                FolderHierarchyEntryKind::SearchFolder,
                MailWorkflowError::UnsupportedFolderType,
            ),
            (
                false,
                FolderHierarchyEntryKind::Unsupported,
                MailWorkflowError::UnsupportedFolderType,
            ),
        ] {
            let account = account_id();
            let parent = account_folder(&account, "synthetic-create-parent");
            let harness = FolderWorkflow::ready(
                capabilities([MailAction::CreateFolder]),
                vec![mail_folder(parent.clone(), None, "Parent")],
            )
            .await;
            let snapshot = hierarchy(&account, vec![hierarchy_entry(&parent, None, hidden, kind)]);
            harness.queue_hierarchies([Ok(snapshot)]);

            assert_eq!(
                harness
                    .workflow
                    .create_folder(FolderCreateRequest::new(
                        Some(parent),
                        display_name("Child"),
                    ))
                    .await,
                Err(expected)
            );
            assert_eq!(harness.fresh_read_count(), 1);
            assert!(harness.writes().is_empty());
        }

        for (hidden, kind, expected) in [
            (
                true,
                FolderHierarchyEntryKind::OrdinaryMailFolder,
                MailWorkflowError::FolderNotFound,
            ),
            (
                false,
                FolderHierarchyEntryKind::SearchFolder,
                MailWorkflowError::UnsupportedFolderType,
            ),
            (
                false,
                FolderHierarchyEntryKind::Unsupported,
                MailWorkflowError::UnsupportedFolderType,
            ),
        ] {
            let account = account_id();
            let target = account_folder(&account, "synthetic-rename-target");
            let harness = FolderWorkflow::ready(
                capabilities([MailAction::RenameFolder]),
                vec![mail_folder(target.clone(), None, "Target")],
            )
            .await;
            let snapshot = hierarchy(&account, vec![hierarchy_entry(&target, None, hidden, kind)]);
            harness.queue_hierarchies([Ok(snapshot)]);

            assert_eq!(
                harness
                    .workflow
                    .rename_folder(FolderRenameRequest::new(target, display_name("Renamed"),))
                    .await,
                Err(expected)
            );
            assert_eq!(harness.fresh_read_count(), 1);
            assert!(harness.writes().is_empty());
        }

        for (hidden, kind, expected) in [
            (
                true,
                FolderHierarchyEntryKind::OrdinaryMailFolder,
                MailWorkflowError::FolderNotFound,
            ),
            (
                false,
                FolderHierarchyEntryKind::SearchFolder,
                MailWorkflowError::UnsupportedFolderType,
            ),
            (
                false,
                FolderHierarchyEntryKind::Unsupported,
                MailWorkflowError::UnsupportedFolderType,
            ),
        ] {
            let account = account_id();
            let source = account_folder(&account, "synthetic-move-source");
            let destination = account_folder(&account, "synthetic-move-destination");
            let harness = FolderWorkflow::ready(
                capabilities([MailAction::MoveFolder]),
                vec![
                    mail_folder(source.clone(), None, "Source"),
                    mail_folder(destination.clone(), None, "Destination"),
                ],
            )
            .await;
            let snapshot = hierarchy(
                &account,
                vec![
                    ordinary_entry(&source),
                    hierarchy_entry(&destination, None, hidden, kind),
                ],
            );
            harness.queue_hierarchies([Ok(snapshot)]);

            assert_eq!(
                harness
                    .workflow
                    .move_folder(FolderMoveRequest::new(source, destination))
                    .await,
                Err(expected)
            );
            assert_eq!(harness.fresh_read_count(), 1);
            assert!(harness.writes().is_empty());
        }

        for (hidden, kind, expected) in [
            (
                true,
                FolderHierarchyEntryKind::OrdinaryMailFolder,
                MailWorkflowError::FolderNotFound,
            ),
            (
                false,
                FolderHierarchyEntryKind::SearchFolder,
                MailWorkflowError::UnsupportedFolderType,
            ),
            (
                false,
                FolderHierarchyEntryKind::Unsupported,
                MailWorkflowError::UnsupportedFolderType,
            ),
        ] {
            let account = account_id();
            let source = account_folder(&account, "synthetic-invalid-move-source");
            let destination = account_folder(&account, "synthetic-valid-move-destination");
            let harness = FolderWorkflow::ready(
                capabilities([MailAction::MoveFolder]),
                vec![
                    mail_folder(source.clone(), None, "Source"),
                    mail_folder(destination.clone(), None, "Destination"),
                ],
            )
            .await;
            let snapshot = hierarchy(
                &account,
                vec![
                    hierarchy_entry(&source, None, hidden, kind),
                    ordinary_entry(&destination),
                ],
            );
            harness.queue_hierarchies([Ok(snapshot)]);

            assert_eq!(
                harness
                    .workflow
                    .move_folder(FolderMoveRequest::new(source, destination))
                    .await,
                Err(expected)
            );
            assert_eq!(harness.fresh_read_count(), 1);
            assert!(harness.writes().is_empty());
        }
    });
}

#[test]
fn move_refuses_foreign_missing_self_and_descendant_destinations() {
    smol::block_on(async {
        let account = account_id();
        let source = account_folder(&account, "synthetic-source");
        let harness = FolderWorkflow::ready(
            capabilities([MailAction::MoveFolder]),
            vec![mail_folder(source.clone(), None, "Source")],
        )
        .await;
        let foreign = AccountId::try_from("synthetic-foreign-account".to_owned())
            .expect("synthetic foreign account is valid");
        assert_eq!(
            harness
                .workflow
                .move_folder(FolderMoveRequest::new(
                    source.clone(),
                    account_folder(&foreign, "synthetic-foreign-destination"),
                ))
                .await,
            Err(MailWorkflowError::AccountMismatch)
        );
        assert_eq!(harness.fresh_read_count(), 0);

        let snapshot = hierarchy(&account, vec![ordinary_entry(&source)]);
        harness.queue_hierarchies([Ok(snapshot.clone()), Ok(snapshot.clone())]);
        assert_eq!(
            harness
                .workflow
                .move_folder(FolderMoveRequest::new(source.clone(), source.clone()))
                .await,
            Err(MailWorkflowError::InvalidFolderDestination)
        );

        let missing_destination = account_folder(&account, "synthetic-missing-destination");
        assert_eq!(
            harness
                .workflow
                .move_folder(FolderMoveRequest::new(source.clone(), missing_destination,))
                .await,
            Err(MailWorkflowError::FolderNotFound)
        );

        let child = account_folder(&account, "synthetic-child-destination");
        let descendant_snapshot = hierarchy(
            &account,
            vec![
                ordinary_entry(&source),
                hierarchy_entry(
                    &child,
                    Some(source.clone()),
                    false,
                    FolderHierarchyEntryKind::OrdinaryMailFolder,
                ),
            ],
        );
        harness.queue_hierarchies([Ok(descendant_snapshot)]);
        assert_eq!(
            harness
                .workflow
                .move_folder(FolderMoveRequest::new(source, child))
                .await,
            Err(MailWorkflowError::InvalidFolderDestination)
        );
        assert_eq!(harness.fresh_read_count(), 3);
        assert!(harness.writes().is_empty());
    });
}

#[test]
fn unresolved_and_protected_folder_ids_refuse_rename_but_names_do_not_protect() {
    smol::block_on(async {
        let account = account_id();
        let user_folder = account_folder(&account, "synthetic-user-folder");
        let protected_folder = account_folder(&account, "synthetic-protected-inbox");
        let harness = FolderWorkflow::ready(
            capabilities([MailAction::RenameFolder]),
            vec![
                mail_folder(user_folder.clone(), None, "Inbox"),
                mail_folder(protected_folder.clone(), None, "Renamed Inbox"),
            ],
        )
        .await;
        let snapshot = hierarchy(
            &account,
            vec![
                ordinary_entry(&user_folder),
                ordinary_entry(&protected_folder),
            ],
        );
        harness.queue_hierarchies([Ok(snapshot.clone()), Ok(snapshot)]);
        let mut kinds = resolved_absent_kinds();
        assert!(kinds.assign(MailFolderKind::Inbox, protected_folder.folder_id().clone(),));
        *harness
            .provider
            .folder_kinds_result
            .lock()
            .expect("synthetic folder-kind result mutex is healthy") = Ok(kinds);
        let renamed = FolderRenameRequest::new(user_folder.clone(), display_name("Work"));
        harness.queue_write_results([Ok(user_folder.clone())]);
        harness.queue_sync(
            vec![
                mail_folder(user_folder.clone(), None, "Work"),
                mail_folder(protected_folder.clone(), None, "Renamed Inbox"),
            ],
            &["rename-user-folder", "rename-protected-folder"],
        );

        assert_eq!(
            harness.workflow.rename_folder(renamed).await,
            Ok(FolderMutationOutcome::ConfirmedAndSynced(
                user_folder.clone()
            ))
        );
        assert_eq!(harness.writes().len(), 1);
        assert_eq!(harness.fresh_read_count(), 2);

        let protected_snapshot = hierarchy(&account, vec![ordinary_entry(&protected_folder)]);
        harness.queue_hierarchies([Ok(protected_snapshot)]);
        assert_eq!(
            harness
                .workflow
                .rename_folder(FolderRenameRequest::new(
                    protected_folder,
                    display_name("Inbox again"),
                ))
                .await,
            Err(MailWorkflowError::WellKnownFolder)
        );
        assert_eq!(harness.fresh_read_count(), 3);
        assert_eq!(harness.writes().len(), 1);

        let unresolved = account_folder(&account, "synthetic-unresolved-target");
        let unresolved_snapshot = hierarchy(&account, vec![ordinary_entry(&unresolved)]);
        harness.queue_hierarchies([Ok(unresolved_snapshot)]);
        *harness
            .provider
            .folder_kinds_result
            .lock()
            .expect("synthetic folder-kind result mutex is healthy") =
            Ok(MailFolderKindResolution::new());
        assert_eq!(
            harness
                .workflow
                .rename_folder(FolderRenameRequest::new(unresolved, display_name("Unsafe"),))
                .await,
            Err(MailWorkflowError::FolderKindsUnresolved)
        );
        assert_eq!(harness.writes().len(), 1);

        let unsupported_lookup_target = account_folder(&account, "synthetic-lookup-unsupported");
        harness.queue_hierarchies([Ok(hierarchy(
            &account,
            vec![ordinary_entry(&unsupported_lookup_target)],
        ))]);
        *harness
            .provider
            .folder_kinds_result
            .lock()
            .expect("synthetic folder-kind result mutex is healthy") =
            Err(MailOperationError::UnsupportedOperation);
        assert_eq!(
            harness
                .workflow
                .rename_folder(FolderRenameRequest::new(
                    unsupported_lookup_target,
                    display_name("Lookup failure"),
                ))
                .await,
            Err(MailWorkflowError::FolderKindsUnresolved)
        );
        assert_eq!(harness.writes().len(), 1);
    });
}

#[test]
fn workflow_rejects_a_fresh_snapshot_for_another_account() {
    smol::block_on(async {
        let account = account_id();
        let existing = folder(&account);
        let harness =
            FolderWorkflow::ready(capabilities([MailAction::CreateFolder]), vec![existing]).await;
        let before = harness.cached_folders().await;
        let foreign_account = AccountId::try_from("synthetic-foreign-account".to_owned())
            .expect("synthetic foreign account is valid");
        let foreign_folder = account_folder(&foreign_account, "synthetic-foreign-folder");
        harness.queue_hierarchies([Ok(hierarchy(
            &foreign_account,
            vec![ordinary_entry(&foreign_folder)],
        ))]);

        assert_eq!(
            harness
                .workflow
                .create_folder(FolderCreateRequest::new(None, display_name("Projects")))
                .await,
            Err(MailWorkflowError::AccountMismatch)
        );
        assert_eq!(harness.fresh_read_count(), 1);
        assert!(harness.writes().is_empty());
        assert_eq!(harness.cached_folders().await, before);
    });
}

#[test]
fn first_hierarchy_error_and_second_hierarchy_refusal_send_no_write() {
    smol::block_on(async {
        let account = account_id();
        let existing = folder(&account);
        let harness = FolderWorkflow::ready(
            capabilities([MailAction::CreateFolder, MailAction::MoveFolder]),
            vec![existing.clone()],
        )
        .await;
        let before = harness.cached_folders().await;
        harness.queue_hierarchies([Err(MailOperationError::InvalidResponse)]);
        assert_eq!(
            harness
                .workflow
                .create_folder(FolderCreateRequest::new(None, display_name("Projects")))
                .await,
            Err(MailWorkflowError::Provider(
                MailOperationError::InvalidResponse
            ))
        );
        assert_eq!(harness.fresh_read_count(), 1);
        assert!(harness.writes().is_empty());
        assert_eq!(harness.cached_folders().await, before);

        let source = existing.reference().clone();
        let destination = account_folder(&account, "synthetic-destination");
        let initial_snapshot = hierarchy(
            &account,
            vec![ordinary_entry(&source), ordinary_entry(&destination)],
        );
        harness.queue_hierarchies([
            Ok(initial_snapshot),
            Err(MailOperationError::ServiceUnavailable),
        ]);
        assert_eq!(
            harness
                .workflow
                .move_folder(FolderMoveRequest::new(source.clone(), destination.clone(),))
                .await,
            Err(MailWorkflowError::Provider(
                MailOperationError::ServiceUnavailable
            ))
        );
        assert_eq!(harness.fresh_read_count(), 3);
        assert!(harness.writes().is_empty());
        assert_eq!(harness.cached_folders().await, before);

        let valid_snapshot = hierarchy(&account, vec![ordinary_entry(&source)]);
        harness.queue_hierarchies([Ok(valid_snapshot.clone()), Ok(valid_snapshot)]);
        harness.queue_write_results([Err(MailOperationError::AccessDenied)]);
        assert_eq!(
            harness
                .workflow
                .create_folder(FolderCreateRequest::new(None, display_name("Probe")))
                .await,
            Err(MailWorkflowError::Provider(
                MailOperationError::AccessDenied
            ))
        );
        assert_eq!(harness.fresh_read_count(), 5);
        assert_eq!(harness.writes().len(), 1);
    });
}

#[test]
fn second_fresh_tree_rejects_new_descendant_and_leaves_recovery_ready() {
    smol::block_on(async {
        let account = account_id();
        let source = account_folder(&account, "synthetic-source");
        let destination = account_folder(&account, "synthetic-destination");
        let harness = FolderWorkflow::ready(
            capabilities([MailAction::MoveFolder, MailAction::CreateFolder]),
            vec![
                mail_folder(source.clone(), None, "Source"),
                mail_folder(destination.clone(), None, "Destination"),
            ],
        )
        .await;
        let first = hierarchy(
            &account,
            vec![ordinary_entry(&source), ordinary_entry(&destination)],
        );
        let changed = hierarchy(
            &account,
            vec![
                ordinary_entry(&source),
                hierarchy_entry(
                    &destination,
                    Some(source.clone()),
                    false,
                    FolderHierarchyEntryKind::OrdinaryMailFolder,
                ),
            ],
        );
        harness.queue_hierarchies([Ok(first), Ok(changed)]);

        assert_eq!(
            harness
                .workflow
                .move_folder(FolderMoveRequest::new(source.clone(), destination,))
                .await,
            Err(MailWorkflowError::InvalidFolderDestination)
        );
        assert_eq!(harness.fresh_read_count(), 2);
        assert!(harness.writes().is_empty());

        let snapshot = hierarchy(&account, vec![ordinary_entry(&source)]);
        harness.queue_hierarchies([Ok(snapshot.clone()), Ok(snapshot)]);
        harness.queue_write_results([Err(MailOperationError::AccessDenied)]);
        assert_eq!(
            harness
                .workflow
                .create_folder(FolderCreateRequest::new(None, display_name("Probe")))
                .await,
            Err(MailWorkflowError::Provider(
                MailOperationError::AccessDenied
            ))
        );
        assert_eq!(harness.fresh_read_count(), 4);
        assert_eq!(harness.writes().len(), 1);
    });
}

#[test]
fn confirmed_write_with_failed_sync_does_not_optimistically_change_cache() {
    smol::block_on(async {
        let account = account_id();
        let existing = folder(&account);
        let existing_reference = existing.reference().clone();
        let harness = FolderWorkflow::ready(
            capabilities([MailAction::CreateFolder]),
            vec![existing.clone()],
        )
        .await;
        let snapshot = hierarchy(&account, vec![ordinary_entry(&existing_reference)]);
        harness.queue_hierarchies([Ok(snapshot.clone()), Ok(snapshot)]);
        let created = account_folder(&account, "synthetic-created");
        harness.queue_write_results([Ok(created.clone())]);
        *harness
            .provider
            .folder_list_failure
            .lock()
            .expect("synthetic folder-list failure mutex is healthy") =
            Some(MailOperationError::ServiceUnavailable);
        let before = harness.cached_folders().await;

        assert_eq!(
            harness
                .workflow
                .create_folder(FolderCreateRequest::new(None, display_name("Projects")))
                .await,
            Ok(FolderMutationOutcome::ConfirmedNeedsSync(created.clone()))
        );
        assert_eq!(harness.fresh_read_count(), 2);
        assert_eq!(harness.writes().len(), 1);
        assert_eq!(harness.cached_folders().await, before);
        assert!(
            !harness
                .cached_folders()
                .await
                .iter()
                .any(|entry| entry.reference() == &created)
        );

        let later_snapshot = hierarchy(&account, vec![ordinary_entry(&existing_reference)]);
        harness.queue_hierarchies([Ok(later_snapshot.clone()), Ok(later_snapshot)]);
        assert_eq!(
            harness
                .workflow
                .create_folder(FolderCreateRequest::new(None, display_name("Blocked")))
                .await,
            Err(MailWorkflowError::AccountSyncRequired)
        );
        assert_eq!(harness.fresh_read_count(), 2);
        assert_eq!(harness.writes().len(), 1);
    });
}

#[test]
fn uncertain_folder_write_blocks_later_mail_and_folder_writes_until_account_sync() {
    smol::block_on(async {
        let account = account_id();
        let inbox = folder(&account);
        let inbox_reference = inbox.reference().clone();
        let capabilities = capabilities([MailAction::CreateFolder, MailAction::SetReadState]);
        let provider = provider_with_cached_message(
            account.clone(),
            vec![inbox],
            started_at(),
            Err(MailOperationError::ServiceUnavailable),
        )
        .with_mail_capabilities(capabilities);
        let directory = TempDir::new().expect("temporary directory is created");
        let cache = open_cache(&directory, account.clone()).await;
        let workflow = MailWorkflow::new(account.clone(), provider.clone(), cache.clone());
        workflow
            .synchronize_account(started_at(), &ignore_sync_progress)
            .await
            .expect("synthetic inbox with a cached message is ready");

        let snapshot = hierarchy(&account, vec![ordinary_entry(&inbox_reference)]);
        provider
            .fresh_hierarchy_snapshots
            .lock()
            .expect("synthetic hierarchy queue mutex is healthy")
            .extend([Ok(snapshot.clone()), Ok(snapshot)]);
        provider
            .folder_write_results
            .lock()
            .expect("synthetic folder-write result mutex is healthy")
            .push_back(Err(MailOperationError::FolderWriteOutcomeUnknown));

        assert_eq!(
            workflow
                .create_folder(FolderCreateRequest::new(None, display_name("Uncertain")))
                .await,
            Ok(FolderMutationOutcome::OutcomeUnknownNeedsSync)
        );
        assert_eq!(provider.fresh_hierarchy_calls.load(Ordering::Relaxed), 2);
        assert_eq!(
            provider
                .folder_write_calls
                .lock()
                .expect("synthetic folder-write log mutex is healthy")
                .len(),
            1
        );

        provider
            .fresh_hierarchy_snapshots
            .lock()
            .expect("synthetic hierarchy queue mutex is healthy")
            .extend([Ok(hierarchy(
                &account,
                vec![ordinary_entry(&inbox_reference)],
            ))]);
        assert_eq!(
            workflow
                .create_folder(FolderCreateRequest::new(None, display_name("Blocked")))
                .await,
            Err(MailWorkflowError::AccountSyncRequired)
        );
        assert_eq!(provider.fresh_hierarchy_calls.load(Ordering::Relaxed), 2);

        assert_eq!(
            workflow
                .set_message_read_state(&inbox_reference, &message_id(), ReadState::Read)
                .await,
            Err(MailWorkflowError::AccountSyncRequired)
        );
        assert!(
            provider
                .read_state_updates
                .lock()
                .expect("synthetic read-state log mutex is healthy")
                .is_empty()
        );

        provider
            .pages
            .lock()
            .expect("synthetic delta queue mutex is healthy")
            .push_back(empty_sync_page("uncertain-recovery"));
        workflow
            .synchronize_account(started_at(), &ignore_sync_progress)
            .await
            .expect("a full account sync clears the uncertain-write guard");
        assert_eq!(
            workflow
                .set_message_read_state(&inbox_reference, &message_id(), ReadState::Read)
                .await,
            Ok(ReadStateUpdateOutcome::ConfirmedAndCached(ReadState::Read))
        );
        assert_eq!(
            provider
                .read_state_updates
                .lock()
                .expect("synthetic read-state log mutex is healthy")
                .len(),
            1
        );
        cache.close_for_tests().await;
    });
}
