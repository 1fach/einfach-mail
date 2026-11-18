use super::*;

const ALL_KINDS: [MailFolderKind; 6] = [
    MailFolderKind::Inbox,
    MailFolderKind::SentItems,
    MailFolderKind::Drafts,
    MailFolderKind::Archive,
    MailFolderKind::DeletedItems,
    MailFolderKind::JunkEmail,
];

fn folder_id(id: &str) -> FolderId {
    FolderId::try_from(id.to_owned()).expect("synthetic folder ID is valid")
}

fn plain_folder(id: &str) -> MailFolder {
    MailFolder::new(
        FolderReference::new(account_id(), folder_id(id)),
        None,
        "Synthetic folder".to_owned(),
    )
    .expect("synthetic folder is valid")
}

fn kinds(assignments: &[(MailFolderKind, &str)]) -> MailFolderKindResolution {
    let mut resolution = MailFolderKindResolution::new();
    for kind in ALL_KINDS {
        resolution.confirm_absent(kind);
    }
    for (kind, id) in assignments {
        assert!(
            resolution.assign(*kind, folder_id(id)),
            "synthetic assignments are one-to-one"
        );
    }
    resolution
}

/// Returns the kind of each cached folder, ordered by folder ID.
async fn cached_kinds(cache: &SqliteAccountCache) -> Vec<(String, Option<MailFolderKind>)> {
    let mut cached: Vec<_> = cache
        .list_folders(&account_id())
        .await
        .expect("cached folders are readable")
        .into_iter()
        .map(|folder| {
            (
                folder.reference().folder_id().as_str().to_owned(),
                folder.kind(),
            )
        })
        .collect();
    cached.sort_by(|left, right| left.0.cmp(&right.0));
    cached
}

async fn has_unresolved_kinds(cache: &SqliteAccountCache) -> bool {
    cache
        .has_unresolved_folder_kinds(&account_id())
        .await
        .expect("cached folder kinds are readable")
}

async fn stored_folder_kinds(cache: &SqliteAccountCache) -> Vec<(String, Option<String>)> {
    cache
        .client
        .conn_and_then(|connection| {
            let mut statement = connection.prepare(
                "SELECT folder_id, kind FROM mail_folders WHERE account_id = ?1 ORDER BY folder_id",
            )?;
            let rows = statement.query_map([account_id().as_str()], |row| {
                Ok((row.get(0)?, row.get(1)?))
            })?;
            Ok::<_, CacheFailure>(rows.collect::<Result<Vec<_>, _>>()?)
        })
        .await
        .expect("synthetic stored folder kinds are readable")
}

#[test]
fn a_resolution_names_its_folders_and_resolves_every_other_folder_as_ordinary() {
    smol::block_on(async {
        let directory = TempDir::new().expect("temporary directory is created");
        let cache = cache_with_folders(
            &directory,
            vec![plain_folder("a"), plain_folder("b"), plain_folder("c")],
        )
        .await;
        assert!(has_unresolved_kinds(&cache).await);

        cache
            .store_folder_kinds(
                &account_id(),
                kinds(&[
                    (MailFolderKind::Inbox, "a"),
                    (MailFolderKind::Archive, "b"),
                    (MailFolderKind::Drafts, "not-cached"),
                ]),
            )
            .await
            .expect("synthetic resolution is stored");

        assert_eq!(
            cached_kinds(&cache).await,
            [
                ("a".to_owned(), Some(MailFolderKind::Inbox)),
                ("b".to_owned(), Some(MailFolderKind::Archive)),
                ("c".to_owned(), None),
            ]
        );
        assert!(!has_unresolved_kinds(&cache).await);
        cache.close_for_tests().await;
    });
}

#[test]
fn every_kind_survives_storage() {
    smol::block_on(async {
        let directory = TempDir::new().expect("temporary directory is created");
        let ids = ["a", "b", "c", "d", "e", "f"];
        let cache =
            cache_with_folders(&directory, ids.into_iter().map(plain_folder).collect()).await;
        let assignments: Vec<_> = ALL_KINDS.into_iter().zip(ids).collect();

        cache
            .store_folder_kinds(&account_id(), kinds(&assignments))
            .await
            .expect("synthetic resolution is stored");

        let expected: Vec<_> = assignments
            .into_iter()
            .map(|(kind, id)| (id.to_owned(), Some(kind)))
            .collect();
        assert_eq!(cached_kinds(&cache).await, expected);
        cache.close_for_tests().await;
    });
}

#[test]
fn replacing_the_folders_keeps_stored_kinds_and_leaves_a_new_folder_unresolved() {
    smol::block_on(async {
        let directory = TempDir::new().expect("temporary directory is created");
        let cache =
            cache_with_folders(&directory, vec![plain_folder("a"), plain_folder("b")]).await;
        cache
            .store_folder_kinds(&account_id(), kinds(&[(MailFolderKind::Inbox, "a")]))
            .await
            .expect("synthetic resolution is stored");

        cache
            .replace_folders(
                &account_id(),
                vec![
                    plain_folder("a"),
                    plain_folder("b").with_kind(Some(MailFolderKind::Drafts)),
                    plain_folder("c").with_kind(Some(MailFolderKind::Archive)),
                ],
            )
            .await
            .expect("a later folder listing is cached");

        assert_eq!(
            cached_kinds(&cache).await,
            [
                ("a".to_owned(), Some(MailFolderKind::Inbox)),
                ("b".to_owned(), None),
                ("c".to_owned(), None),
            ]
        );
        assert!(has_unresolved_kinds(&cache).await);
        cache.close_for_tests().await;
    });
}

#[test]
fn a_later_resolution_moves_a_kind_to_another_folder() {
    smol::block_on(async {
        let directory = TempDir::new().expect("temporary directory is created");
        let cache =
            cache_with_folders(&directory, vec![plain_folder("a"), plain_folder("b")]).await;
        cache
            .store_folder_kinds(&account_id(), kinds(&[(MailFolderKind::Archive, "a")]))
            .await
            .expect("first synthetic resolution is stored");

        cache
            .store_folder_kinds(&account_id(), kinds(&[(MailFolderKind::Archive, "b")]))
            .await
            .expect("second synthetic resolution is stored");

        assert_eq!(
            cached_kinds(&cache).await,
            [
                ("a".to_owned(), None),
                ("b".to_owned(), Some(MailFolderKind::Archive)),
            ]
        );
        cache.close_for_tests().await;
    });
}

#[test]
fn confirmed_absence_clears_a_previous_kind_to_an_ordinary_folder() {
    smol::block_on(async {
        let directory = TempDir::new().expect("temporary directory is created");
        let cache = cache_with_folders(&directory, vec![plain_folder("archive")]).await;
        cache
            .store_folder_kinds(
                &account_id(),
                kinds(&[(MailFolderKind::Archive, "archive")]),
            )
            .await
            .expect("first synthetic resolution is stored");

        cache
            .store_folder_kinds(&account_id(), kinds(&[]))
            .await
            .expect("confirmed absent kind is stored");

        assert_eq!(
            stored_folder_kinds(&cache).await,
            [("archive".to_owned(), Some("other".to_owned()))]
        );
        assert!(!has_unresolved_kinds(&cache).await);
        cache.close_for_tests().await;
    });
}

#[test]
fn a_partial_resolution_clears_only_the_unresolved_kind_and_preserves_other_rows() {
    smol::block_on(async {
        let directory = TempDir::new().expect("temporary directory is created");
        let cache = cache_with_folders(
            &directory,
            vec![
                plain_folder("inbox"),
                plain_folder("archive"),
                plain_folder("ordinary"),
            ],
        )
        .await;
        cache
            .store_folder_kinds(
                &account_id(),
                kinds(&[
                    (MailFolderKind::Inbox, "inbox"),
                    (MailFolderKind::Archive, "archive"),
                ]),
            )
            .await
            .expect("complete synthetic resolution is stored");

        let mut partial = MailFolderKindResolution::new();
        for kind in ALL_KINDS {
            if kind != MailFolderKind::Archive && kind != MailFolderKind::Inbox {
                partial.confirm_absent(kind);
            }
        }
        partial.assign(MailFolderKind::Inbox, folder_id("inbox"));
        cache
            .store_folder_kinds(&account_id(), partial.clone())
            .await
            .expect("partial synthetic resolution is stored");
        cache
            .store_folder_kinds(&account_id(), partial)
            .await
            .expect("repeating a partial resolution converges to the same cache state");

        assert_eq!(
            cached_kinds(&cache).await,
            [
                ("archive".to_owned(), None),
                ("inbox".to_owned(), Some(MailFolderKind::Inbox)),
                ("ordinary".to_owned(), None),
            ]
        );
        assert!(has_unresolved_kinds(&cache).await);
        cache.close_for_tests().await;
    });
}

#[test]
fn a_partial_reassignment_preserves_the_one_to_one_kind_index() {
    smol::block_on(async {
        let directory = TempDir::new().expect("temporary directory is created");
        let cache = cache_with_folders(
            &directory,
            vec![plain_folder("archive-old"), plain_folder("inbox")],
        )
        .await;
        cache
            .store_folder_kinds(
                &account_id(),
                kinds(&[
                    (MailFolderKind::Archive, "archive-old"),
                    (MailFolderKind::Inbox, "inbox"),
                ]),
            )
            .await
            .expect("initial synthetic assignments are stored");

        let mut partial = MailFolderKindResolution::new();
        for kind in ALL_KINDS {
            if kind != MailFolderKind::Archive && kind != MailFolderKind::Inbox {
                partial.confirm_absent(kind);
            }
        }
        partial.assign(MailFolderKind::Archive, folder_id("inbox"));
        cache
            .store_folder_kinds(&account_id(), partial)
            .await
            .expect("partial reassignment is stored without a duplicate kind");

        assert_eq!(
            stored_folder_kinds(&cache).await,
            [
                ("archive-old".to_owned(), Some("other".to_owned())),
                ("inbox".to_owned(), Some("archive".to_owned())),
            ]
        );
        assert!(has_unresolved_kinds(&cache).await);
        cache.close_for_tests().await;
    });
}

#[test]
fn a_retry_marker_survives_reopen_without_a_null_folder_row() {
    smol::block_on(async {
        let directory = TempDir::new().expect("temporary directory is created");
        let account = account_id();
        let cache = cache_with_folders(
            &directory,
            vec![plain_folder("inbox"), plain_folder("ordinary")],
        )
        .await;
        cache
            .store_folder_kinds(&account, kinds(&[(MailFolderKind::Inbox, "inbox")]))
            .await
            .expect("complete result confirms Archive is absent");
        assert!(!has_unresolved_kinds(&cache).await);

        let mut partial = MailFolderKindResolution::new();
        for kind in ALL_KINDS {
            if kind != MailFolderKind::Archive {
                if kind == MailFolderKind::Inbox {
                    partial.assign(kind, folder_id("inbox"));
                } else {
                    partial.confirm_absent(kind);
                }
            }
        }
        cache
            .store_folder_kinds(&account, partial)
            .await
            .expect("unresolved Archive outcome is stored");
        assert!(
            stored_folder_kinds(&cache)
                .await
                .iter()
                .all(|(_, kind)| kind.is_some())
        );
        assert!(has_unresolved_kinds(&cache).await);
        cache.close_for_tests().await;

        let reopened = open_cache(&directory, account.clone()).await;
        assert!(has_unresolved_kinds(&reopened).await);

        let mut completed = MailFolderKindResolution::new();
        for kind in ALL_KINDS {
            if kind == MailFolderKind::Inbox {
                completed.assign(kind, folder_id("inbox"));
            } else {
                completed.confirm_absent(kind);
            }
        }
        reopened
            .store_folder_kinds(&account, completed)
            .await
            .expect("later complete resolution is stored");
        assert!(!has_unresolved_kinds(&reopened).await);
        reopened.close_for_tests().await;
    });
}

#[test]
fn an_account_without_folders_has_no_unresolved_kind() {
    smol::block_on(async {
        let directory = TempDir::new().expect("temporary directory is created");
        let cache = cache_with_folders(&directory, Vec::new()).await;

        assert!(!has_unresolved_kinds(&cache).await);
        cache.close_for_tests().await;
    });
}

#[test]
fn folder_kind_operations_reject_another_account() {
    smol::block_on(async {
        let directory = TempDir::new().expect("temporary directory is created");
        let cache = cache_with_folders(&directory, vec![plain_folder("a")]).await;
        let other_account =
            AccountId::try_from("other-account".to_owned()).expect("synthetic account ID is valid");

        assert_eq!(
            cache.has_unresolved_folder_kinds(&other_account).await,
            Err(MailCacheError::AccountMismatch)
        );
        assert_eq!(
            cache
                .store_folder_kinds(&other_account, kinds(&[(MailFolderKind::Inbox, "a")]))
                .await,
            Err(MailCacheError::AccountMismatch)
        );
        assert!(has_unresolved_kinds(&cache).await);
        cache.close_for_tests().await;
    });
}
