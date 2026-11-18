use einfach_mail_application::MessageMoveOutcome;
use einfach_mail_domain::{MailAction, MailCapabilities, MailFolder, MailFolderKindResolution};

use super::*;

const STARTED_AT_SECS: u64 = 1_800_000_000;

fn started_at() -> std::time::SystemTime {
    UNIX_EPOCH + Duration::from_secs(STARTED_AT_SECS)
}

fn only(actions: impl IntoIterator<Item = MailAction>) -> MailCapabilities {
    MailCapabilities::from_actions(actions)
}

fn plain_folder(account: &AccountId) -> MailFolder {
    let reference = FolderReference::new(
        account.clone(),
        FolderId::try_from("folder-plain".to_owned()).expect("synthetic folder ID is valid"),
    );
    MailFolder::new(reference, None, "Synthetic plain folder".to_owned())
        .expect("synthetic plain folder is valid")
}

/// Whether the cached Deleted Items folder has its kind.
#[derive(Clone, Copy)]
enum DeletedItemsKind {
    Resolved,
    Unresolved,
}

struct MoveFixture {
    _directory: TempDir,
    cache: SqliteAccountCache,
    provider: FixtureProvider,
    workflow: MailWorkflow<FixtureProvider, SqliteAccountCache>,
    source: FolderReference,
    archive: FolderReference,
    deleted_items: FolderReference,
    plain: FolderReference,
}

impl MoveFixture {
    async fn open(capabilities: MailCapabilities, deleted_items_kind: DeletedItemsKind) -> Self {
        Self::open_with_provider(capabilities, deleted_items_kind, |provider| provider).await
    }

    /// Opens the fixture with `configure` applied to the provider before the first sync.
    async fn open_with_provider(
        capabilities: MailCapabilities,
        deleted_items_kind: DeletedItemsKind,
        configure: impl FnOnce(FixtureProvider) -> FixtureProvider,
    ) -> Self {
        let directory = TempDir::new().expect("temporary directory is created");
        let account = account_id();
        let inbox = folder(&account);
        let archive = archive_folder(&account);
        let deleted_items = deleted_items_folder(&account);
        let plain = plain_folder(&account);
        let references = (
            inbox.reference().clone(),
            archive.reference().clone(),
            deleted_items.reference().clone(),
            plain.reference().clone(),
        );
        let mut kinds = MailFolderKindResolution::new();
        for kind in [
            MailFolderKind::Inbox,
            MailFolderKind::SentItems,
            MailFolderKind::Drafts,
            MailFolderKind::JunkEmail,
        ] {
            kinds.confirm_absent(kind);
        }
        assert!(kinds.assign(MailFolderKind::Archive, references.1.folder_id().clone()));
        if matches!(deleted_items_kind, DeletedItemsKind::Resolved) {
            assert!(kinds.assign(
                MailFolderKind::DeletedItems,
                references.2.folder_id().clone()
            ));
        }
        let source_page = completed_message_delta_page(
            "move-capability-source",
            vec![MessageDeltaChange::Upsert {
                id: message_id(),
                patch: complete_patch("Synthetic subject".to_owned(), started_at()),
            }],
        );
        let empty_pages = (0..3).map(|index| {
            Ok(page_response(completed_message_delta_page(
                &format!("move-capability-empty-{index}"),
                Vec::new(),
            )))
        });
        let provider = configure(
            FixtureProvider::new(
                account.clone(),
                vec![inbox, archive, deleted_items, plain],
                [Ok(page_response(source_page))]
                    .into_iter()
                    .chain(empty_pages),
                Err(MailOperationError::ServiceUnavailable),
            )
            .with_mail_capabilities(capabilities),
        );
        *provider
            .folder_kinds_result
            .lock()
            .expect("synthetic folder-kind result mutex is not poisoned") = Ok(kinds);
        let cache = open_cache(&directory, account.clone()).await;
        let workflow = MailWorkflow::new(account, provider.clone(), cache.clone());
        workflow
            .synchronize_account(started_at(), &ignore_sync_progress)
            .await
            .expect("synthetic message and folder kinds are cached before the move");
        let (source, archive, deleted_items, plain) = references;
        Self {
            _directory: directory,
            cache,
            provider,
            workflow,
            source,
            archive,
            deleted_items,
            plain,
        }
    }

    async fn move_to(
        &self,
        destination: &FolderReference,
    ) -> Result<MessageMoveOutcome, MailWorkflowError> {
        self.workflow
            .move_message(&self.source, &message_id(), destination)
            .await
    }

    fn provider_move_count(&self) -> usize {
        self.provider
            .message_moves
            .lock()
            .expect("synthetic message-move log mutex is not poisoned")
            .len()
    }

    fn lookup_count(&self) -> usize {
        self.provider
            .well_known_folder_calls
            .load(Ordering::Relaxed)
    }

    /// Asserts that the refused move left no marker, no provider move, and no cache change.
    async fn assert_nothing_moved(&self) {
        assert_eq!(self.provider_move_count(), 0, "the provider moved nothing");
        for folder in [
            &self.source,
            &self.archive,
            &self.deleted_items,
            &self.plain,
        ] {
            assert!(
                !self
                    .cache
                    .folder_write_sync_required(folder)
                    .await
                    .expect("folder marker is readable"),
                "no folder marker is committed"
            );
        }
        assert!(
            self.cache
                .read_message(&self.source, &message_id())
                .await
                .expect("cached message is readable")
                .is_some(),
            "the message stays in its source folder"
        );
    }

    /// Moves the message to `destination` and expects success, which shows that the refused
    /// call left the account sync guard ready and held no folder reservation.
    async fn assert_the_refusal_left_nothing_reserved(&self, destination: &FolderReference) {
        assert_eq!(
            self.move_to(destination).await,
            Ok(MessageMoveOutcome::ConfirmedAndCached)
        );
    }

    async fn close(self) {
        drop(self.workflow);
        self.cache.close_for_tests().await;
    }
}

const UNSUPPORTED: Result<MessageMoveOutcome, MailWorkflowError> = Err(
    MailWorkflowError::Provider(MailOperationError::UnsupportedOperation),
);

#[test]
fn unsupported_move_resolves_no_folder_and_calls_no_provider_move() {
    smol::block_on(async {
        let fixture =
            MoveFixture::open(MailCapabilities::read_only(), DeletedItemsKind::Resolved).await;

        assert_eq!(fixture.move_to(&fixture.archive).await, UNSUPPORTED);
        for destination in [MailFolderKind::Archive, MailFolderKind::DeletedItems] {
            assert_eq!(
                fixture
                    .workflow
                    .move_message_to_well_known_folder(&fixture.source, &message_id(), destination)
                    .await,
                Err(MailWorkflowError::Provider(
                    MailOperationError::UnsupportedOperation
                )),
                "{destination:?}"
            );
        }

        assert_eq!(fixture.lookup_count(), 0);
        assert_eq!(
            fixture.provider.folder_kinds_calls.load(Ordering::Relaxed),
            1,
            "only the sync before the move resolved folder kinds"
        );
        fixture.assert_nothing_moved().await;
        fixture.close().await;
    });
}

#[test]
fn unsupported_well_known_moves_are_refused_before_any_reservation() {
    smol::block_on(async {
        let directory = TempDir::new().expect("temporary directory is created");
        let account = account_id();
        let cached_folder = folder(&account);
        let source = cached_folder.reference().clone();
        let cutoff = started_at() - Duration::from_secs(90 * 24 * 60 * 60);
        let next_link = MessageDeltaLink::from_opaque(
            "https://graph.microsoft.com/v1.0/messages?$skiptoken=synthetic-held".to_owned(),
        );
        let mut provider = FixtureProvider::new(
            account.clone(),
            vec![cached_folder],
            [Ok(page_response(first_page(cutoff, next_link)))],
            Err(MailOperationError::ServiceUnavailable),
        )
        .with_mail_capabilities(MailCapabilities::read_only());
        let (started_sender, started_receiver) = smol::channel::bounded(1);
        let (_release_sender, release_receiver) = smol::channel::bounded(1);
        provider.delta_gate = Some(DeltaPageGate {
            request_count: Arc::new(AtomicUsize::new(0)),
            request_index_to_block: 0,
            started: started_sender,
            release: release_receiver,
        });
        let cache = open_cache(&directory, account.clone()).await;
        let workflow = Arc::new(MailWorkflow::new(account, provider, cache.clone()));
        let executor = smol::Executor::new();

        smol::block_on(executor.run(async {
            let syncing_workflow = Arc::clone(&workflow);
            let sync_task = executor.spawn(async move {
                syncing_workflow
                    .synchronize_account(started_at(), &ignore_sync_progress)
                    .await
            });
            started_receiver
                .recv()
                .await
                .expect("the sync holds the account reservation at its gate");

            for destination in [MailFolderKind::Archive, MailFolderKind::DeletedItems] {
                assert_eq!(
                    workflow
                        .move_message_to_well_known_folder(&source, &message_id(), destination)
                        .await,
                    Err(MailWorkflowError::Provider(
                        MailOperationError::UnsupportedOperation
                    )),
                    "{destination:?}"
                );
            }

            assert!(sync_task.cancel().await.is_none());
        }));

        drop(workflow);
        cache.close_for_tests().await;
    });
}

#[test]
fn delete_needs_the_delete_action_and_archive_needs_the_move_action() {
    smol::block_on(async {
        let move_only =
            MoveFixture::open(only([MailAction::Move]), DeletedItemsKind::Resolved).await;
        assert_eq!(
            move_only
                .workflow
                .move_message_to_well_known_folder(
                    &move_only.source,
                    &message_id(),
                    MailFolderKind::DeletedItems
                )
                .await,
            Err(MailWorkflowError::Provider(
                MailOperationError::UnsupportedOperation
            ))
        );
        assert_eq!(move_only.lookup_count(), 0);
        move_only.assert_nothing_moved().await;
        assert!(
            move_only
                .workflow
                .move_message_to_well_known_folder(
                    &move_only.source,
                    &message_id(),
                    MailFolderKind::Archive
                )
                .await
                .is_ok()
        );
        assert_eq!(move_only.provider_move_count(), 1);
        move_only.close().await;

        let delete_only =
            MoveFixture::open(only([MailAction::Delete]), DeletedItemsKind::Resolved).await;
        assert_eq!(
            delete_only
                .workflow
                .move_message_to_well_known_folder(
                    &delete_only.source,
                    &message_id(),
                    MailFolderKind::Archive
                )
                .await,
            Err(MailWorkflowError::Provider(
                MailOperationError::UnsupportedOperation
            ))
        );
        assert_eq!(delete_only.lookup_count(), 0);
        delete_only.assert_nothing_moved().await;
        assert!(
            delete_only
                .workflow
                .move_message_to_well_known_folder(
                    &delete_only.source,
                    &message_id(),
                    MailFolderKind::DeletedItems
                )
                .await
                .is_ok()
        );
        assert_eq!(delete_only.provider_move_count(), 1);
        delete_only.close().await;
    });
}

#[test]
fn generic_move_to_deleted_items_is_refused_before_any_marker_when_only_move_is_available() {
    smol::block_on(async {
        let fixture = MoveFixture::open(only([MailAction::Move]), DeletedItemsKind::Resolved).await;

        assert_eq!(fixture.move_to(&fixture.deleted_items).await, UNSUPPORTED);

        assert_eq!(fixture.lookup_count(), 0, "the cached kind decides");
        fixture.assert_nothing_moved().await;
        fixture
            .assert_the_refusal_left_nothing_reserved(&fixture.archive)
            .await;
        fixture.close().await;
    });
}

#[test]
fn generic_move_to_deleted_items_needs_only_the_delete_action() {
    smol::block_on(async {
        let fixture =
            MoveFixture::open(only([MailAction::Delete]), DeletedItemsKind::Resolved).await;

        assert_eq!(
            fixture.move_to(&fixture.deleted_items).await,
            Ok(MessageMoveOutcome::ConfirmedAndCached)
        );

        assert_eq!(fixture.provider_move_count(), 1);
        fixture.close().await;
    });
}

#[test]
fn generic_move_to_a_kindless_folder_needs_the_move_action() {
    smol::block_on(async {
        let delete_only =
            MoveFixture::open(only([MailAction::Delete]), DeletedItemsKind::Resolved).await;
        assert_eq!(delete_only.move_to(&delete_only.plain).await, UNSUPPORTED);
        assert_eq!(delete_only.lookup_count(), 0);
        delete_only.assert_nothing_moved().await;
        delete_only
            .assert_the_refusal_left_nothing_reserved(&delete_only.deleted_items)
            .await;
        delete_only.close().await;

        let move_only =
            MoveFixture::open(only([MailAction::Move]), DeletedItemsKind::Resolved).await;
        assert_eq!(
            move_only.move_to(&move_only.plain).await,
            Ok(MessageMoveOutcome::ConfirmedAndCached)
        );
        assert_eq!(move_only.provider_move_count(), 1);
        move_only.close().await;
    });
}

#[test]
fn generic_move_to_the_archive_folder_needs_only_the_move_action() {
    smol::block_on(async {
        let move_only =
            MoveFixture::open(only([MailAction::Move]), DeletedItemsKind::Resolved).await;
        assert_eq!(
            move_only.move_to(&move_only.archive).await,
            Ok(MessageMoveOutcome::ConfirmedAndCached)
        );
        assert_eq!(move_only.provider_move_count(), 1);
        move_only.close().await;

        let delete_only =
            MoveFixture::open(only([MailAction::Delete]), DeletedItemsKind::Resolved).await;
        assert_eq!(delete_only.move_to(&delete_only.archive).await, UNSUPPORTED);
        delete_only.assert_nothing_moved().await;
        delete_only.close().await;
    });
}

#[test]
fn generic_move_to_an_unresolved_deleted_items_folder_is_refused_when_delete_is_unsupported() {
    smol::block_on(async {
        let fixture =
            MoveFixture::open(only([MailAction::Move]), DeletedItemsKind::Unresolved).await;

        assert_eq!(fixture.move_to(&fixture.deleted_items).await, UNSUPPORTED);

        assert_eq!(fixture.lookup_count(), 1);
        fixture.assert_nothing_moved().await;
        fixture
            .assert_the_refusal_left_nothing_reserved(&fixture.archive)
            .await;
        fixture.close().await;
    });
}

#[test]
fn generic_move_to_a_folder_other_than_the_unresolved_deleted_items_folder_proceeds() {
    smol::block_on(async {
        let fixture =
            MoveFixture::open(only([MailAction::Move]), DeletedItemsKind::Unresolved).await;

        assert_eq!(
            fixture.move_to(&fixture.plain).await,
            Ok(MessageMoveOutcome::ConfirmedAndCached)
        );

        assert_eq!(
            fixture.lookup_count(),
            1,
            "the lookup ran and cleared the folder"
        );
        assert_eq!(fixture.provider_move_count(), 1);
        fixture.close().await;
    });
}

#[test]
fn generic_move_proceeds_when_the_provider_has_no_deleted_items_folder() {
    smol::block_on(async {
        let fixture = MoveFixture::open_with_provider(
            only([MailAction::Move]),
            DeletedItemsKind::Unresolved,
            |provider| provider.with_absent_well_known_folder(MailFolderKind::DeletedItems),
        )
        .await;

        assert_eq!(
            fixture.move_to(&fixture.deleted_items).await,
            Ok(MessageMoveOutcome::ConfirmedAndCached)
        );

        assert_eq!(fixture.lookup_count(), 1);
        assert_eq!(fixture.provider_move_count(), 1);
        fixture.close().await;
    });
}

#[test]
fn generic_move_is_refused_when_the_deleted_items_lookup_is_unsupported() {
    smol::block_on(async {
        let fixture = MoveFixture::open_with_provider(
            only([MailAction::Move]),
            DeletedItemsKind::Unresolved,
            |provider| {
                provider.with_well_known_folder_error(MailOperationError::UnsupportedOperation)
            },
        )
        .await;

        for destination in [&fixture.deleted_items, &fixture.plain] {
            assert_eq!(fixture.move_to(destination).await, UNSUPPORTED);
        }

        assert_eq!(fixture.lookup_count(), 2);
        fixture.assert_nothing_moved().await;
        fixture.close().await;
    });
}

#[test]
fn generic_move_ends_with_the_error_of_a_failed_deleted_items_lookup() {
    smol::block_on(async {
        for error in [
            MailOperationError::ServiceUnavailable,
            MailOperationError::RateLimited { retry_after: None },
            MailOperationError::InvalidResponse,
            MailOperationError::AccessDenied,
            MailOperationError::ResourceLimitExceeded,
        ] {
            let fixture = MoveFixture::open_with_provider(
                only([MailAction::Move]),
                DeletedItemsKind::Unresolved,
                |provider| provider.with_well_known_folder_error(error),
            )
            .await;

            assert_eq!(
                fixture.move_to(&fixture.deleted_items).await,
                Err(MailWorkflowError::Provider(error)),
                "{error:?}"
            );

            assert_eq!(fixture.lookup_count(), 1);
            fixture.assert_nothing_moved().await;
            fixture
                .assert_the_refusal_left_nothing_reserved(&fixture.archive)
                .await;
            fixture.close().await;
        }
    });
}

#[test]
fn generic_move_with_every_action_never_looks_up_deleted_items() {
    smol::block_on(async {
        let destinations: [fn(&MoveFixture) -> &FolderReference; 2] =
            [|fixture| &fixture.plain, |fixture| &fixture.deleted_items];
        for destination in destinations {
            let fixture = MoveFixture::open(
                MailCapabilities::full_access(),
                DeletedItemsKind::Unresolved,
            )
            .await;

            assert_eq!(
                fixture.move_to(destination(&fixture)).await,
                Ok(MessageMoveOutcome::ConfirmedAndCached)
            );

            assert_eq!(fixture.lookup_count(), 0);
            assert_eq!(fixture.provider_move_count(), 1);
            fixture.close().await;
        }
    });
}

#[test]
fn a_well_known_move_to_a_folder_the_mailbox_lacks_is_unavailable_and_changes_nothing() {
    smol::block_on(async {
        for destination in [MailFolderKind::Archive, MailFolderKind::DeletedItems] {
            let fixture = MoveFixture::open_with_provider(
                MailCapabilities::full_access(),
                DeletedItemsKind::Resolved,
                |provider| provider.with_absent_well_known_folder(destination),
            )
            .await;

            assert_eq!(
                fixture
                    .workflow
                    .move_message_to_well_known_folder(&fixture.source, &message_id(), destination)
                    .await,
                Err(MailWorkflowError::WellKnownFolderUnavailable(destination)),
                "{destination:?}"
            );

            assert_eq!(fixture.lookup_count(), 1);
            fixture.assert_nothing_moved().await;
            fixture
                .assert_the_refusal_left_nothing_reserved(&fixture.plain)
                .await;
            fixture.close().await;
        }
    });
}

/// The mail actions that an EWS profile advertises after unit U8: everything but delete.
fn ews_actions_while_delete_is_off() -> MailCapabilities {
    only([
        MailAction::SetReadState,
        MailAction::SetFollowUpFlagStatus,
        MailAction::Move,
    ])
}

fn ews_actions_with_delete_enabled() -> MailCapabilities {
    only([
        MailAction::SetReadState,
        MailAction::SetFollowUpFlagStatus,
        MailAction::Move,
        MailAction::Delete,
    ])
}

#[test]
fn ews_generic_move_to_deleted_items_is_refused_while_delete_is_off() {
    smol::block_on(async {
        for (name, kind, expected_lookups) in [
            ("cached kind", DeletedItemsKind::Resolved, 0),
            ("no cached kind", DeletedItemsKind::Unresolved, 1),
        ] {
            let fixture = MoveFixture::open(ews_actions_while_delete_is_off(), kind).await;

            assert_eq!(
                fixture.move_to(&fixture.deleted_items).await,
                UNSUPPORTED,
                "{name}"
            );

            assert_eq!(fixture.lookup_count(), expected_lookups, "{name}");
            fixture.assert_nothing_moved().await;
            fixture
                .assert_the_refusal_left_nothing_reserved(&fixture.archive)
                .await;
            fixture.close().await;
        }
    });
}

#[test]
fn ews_generic_move_to_deleted_items_follows_the_delete_capability() {
    smol::block_on(async {
        for (name, kind) in [
            ("cached kind", DeletedItemsKind::Resolved),
            ("no cached kind", DeletedItemsKind::Unresolved),
        ] {
            let fixture = MoveFixture::open(ews_actions_with_delete_enabled(), kind).await;

            assert_eq!(
                fixture.move_to(&fixture.deleted_items).await,
                Ok(MessageMoveOutcome::ConfirmedAndCached),
                "{name}"
            );
            assert_eq!(fixture.lookup_count(), 0, "{name}");
            assert_eq!(fixture.provider_move_count(), 1, "{name}");
            assert!(
                fixture
                    .cache
                    .read_message(&fixture.source, &message_id())
                    .await
                    .expect("source cache lookup succeeds")
                    .is_none(),
                "{name}"
            );
            assert!(
                fixture
                    .cache
                    .read_message(&fixture.deleted_items, &message_id())
                    .await
                    .expect("Deleted Items cache lookup succeeds")
                    .is_some(),
                "{name}"
            );
            fixture.close().await;
        }
    });
}

#[test]
fn ews_moves_to_other_folders_and_archive_proceed_while_delete_is_off() {
    smol::block_on(async {
        for destination in [
            (|fixture: &MoveFixture| fixture.archive.clone())
                as fn(&MoveFixture) -> FolderReference,
            |fixture| fixture.plain.clone(),
        ] {
            let fixture = MoveFixture::open(
                ews_actions_while_delete_is_off(),
                DeletedItemsKind::Unresolved,
            )
            .await;

            assert_eq!(
                fixture.move_to(&destination(&fixture)).await,
                Ok(MessageMoveOutcome::ConfirmedAndCached)
            );

            assert_eq!(fixture.provider_move_count(), 1);
            fixture.close().await;
        }
    });
}

#[test]
fn ews_well_known_delete_is_refused_while_delete_is_off() {
    smol::block_on(async {
        let fixture = MoveFixture::open(
            ews_actions_while_delete_is_off(),
            DeletedItemsKind::Resolved,
        )
        .await;

        assert_eq!(
            fixture
                .workflow
                .move_message_to_well_known_folder(
                    &fixture.source,
                    &message_id(),
                    MailFolderKind::DeletedItems
                )
                .await,
            Err(MailWorkflowError::Provider(
                MailOperationError::UnsupportedOperation
            ))
        );

        assert_eq!(fixture.lookup_count(), 0);
        fixture.assert_nothing_moved().await;
        fixture.close().await;
    });
}
