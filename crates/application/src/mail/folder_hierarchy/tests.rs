use einfach_mail_domain::{AccountId, FolderId, FolderReference};

use super::{
    FolderHierarchyEntry, FolderHierarchyEntryKind, FolderHierarchySnapshot,
    FolderHierarchySnapshotError,
};

fn account_id(value: &str) -> AccountId {
    AccountId::try_from(value.to_owned()).expect("synthetic account ID is non-empty")
}

fn folder_id(value: &str) -> FolderId {
    FolderId::try_from(value.to_owned()).expect("synthetic folder ID is non-empty")
}

fn folder(account: &AccountId, id: &str) -> FolderReference {
    FolderReference::new(account.clone(), folder_id(id))
}

fn entry(account: &AccountId, id: &str, parent: Option<FolderReference>) -> FolderHierarchyEntry {
    FolderHierarchyEntry::new(
        folder(account, id),
        parent,
        false,
        FolderHierarchyEntryKind::OrdinaryMailFolder,
    )
}

#[test]
fn snapshot_accepts_complete_rooted_tree_and_preserves_provider_order() {
    let account = account_id("synthetic-account");
    let root_child = folder(&account, "synthetic-root-child");
    let mailbox_root = folder(&account, "synthetic-mailbox-root");
    let snapshot = FolderHierarchySnapshot::try_new(
        account.clone(),
        mailbox_root.clone(),
        vec![
            entry(&account, "synthetic-root-child", None),
            entry(&account, "synthetic-child", Some(root_child.clone())),
        ],
    )
    .expect("valid hierarchy is accepted");

    assert_eq!(snapshot.account_id(), &account);
    assert_eq!(snapshot.mailbox_root(), &mailbox_root);
    assert_eq!(snapshot.entries().len(), 2);
    assert_eq!(snapshot.entries()[0].reference(), &root_child);
    assert_eq!(snapshot.entries()[0].parent(), None);
    assert_eq!(snapshot.entries()[1].parent(), Some(&root_child));
}

#[test]
fn snapshot_rejects_duplicate_folder_ids() {
    let account = account_id("synthetic-account");
    let result = FolderHierarchySnapshot::try_new(
        account.clone(),
        folder(&account, "synthetic-mailbox-root"),
        vec![
            entry(&account, "synthetic-folder", None),
            entry(&account, "synthetic-folder", None),
        ],
    );

    assert_eq!(result, Err(FolderHierarchySnapshotError::DuplicateFolderId));
}

#[test]
fn snapshot_rejects_folder_and_parent_references_from_another_account() {
    let account = account_id("synthetic-account");
    let foreign_account = account_id("synthetic-foreign-account");

    let foreign_folder = FolderHierarchySnapshot::try_new(
        account.clone(),
        folder(&account, "synthetic-mailbox-root"),
        vec![FolderHierarchyEntry::new(
            folder(&foreign_account, "synthetic-folder"),
            None,
            false,
            FolderHierarchyEntryKind::OrdinaryMailFolder,
        )],
    );
    assert_eq!(
        foreign_folder,
        Err(FolderHierarchySnapshotError::AccountMismatch)
    );

    let foreign_parent = FolderHierarchySnapshot::try_new(
        account.clone(),
        folder(&account, "synthetic-mailbox-root"),
        vec![FolderHierarchyEntry::new(
            folder(&account, "synthetic-child"),
            Some(folder(&foreign_account, "synthetic-parent")),
            false,
            FolderHierarchyEntryKind::OrdinaryMailFolder,
        )],
    );
    assert_eq!(
        foreign_parent,
        Err(FolderHierarchySnapshotError::AccountMismatch)
    );
}

#[test]
fn snapshot_rejects_missing_and_dangling_parents() {
    let account = account_id("synthetic-account");
    let result = FolderHierarchySnapshot::try_new(
        account.clone(),
        folder(&account, "synthetic-mailbox-root"),
        vec![entry(
            &account,
            "synthetic-child",
            Some(folder(&account, "synthetic-missing-parent")),
        )],
    );

    assert_eq!(result, Err(FolderHierarchySnapshotError::MissingParent));
}

#[test]
fn snapshot_rejects_self_parenting() {
    let account = account_id("synthetic-account");
    let self_reference = folder(&account, "synthetic-folder");
    let result = FolderHierarchySnapshot::try_new(
        account.clone(),
        folder(&account, "synthetic-mailbox-root"),
        vec![FolderHierarchyEntry::new(
            self_reference.clone(),
            Some(self_reference),
            false,
            FolderHierarchyEntryKind::OrdinaryMailFolder,
        )],
    );

    assert_eq!(result, Err(FolderHierarchySnapshotError::SelfParent));
}

#[test]
fn snapshot_rejects_multi_folder_cycles() {
    let account = account_id("synthetic-account");
    let first = folder(&account, "synthetic-first");
    let second = folder(&account, "synthetic-second");
    let result = FolderHierarchySnapshot::try_new(
        account.clone(),
        folder(&account, "synthetic-mailbox-root"),
        vec![
            entry(&account, "synthetic-first", Some(second.clone())),
            entry(&account, "synthetic-second", Some(first)),
        ],
    );

    assert_eq!(result, Err(FolderHierarchySnapshotError::Cycle));
}

#[test]
fn folder_hierarchy_snapshot_validates_account_scoped_mailbox_root() {
    let account = account_id("synthetic-account");
    let foreign_account = account_id("synthetic-foreign-account");

    let foreign_root = FolderHierarchySnapshot::try_new(
        account.clone(),
        folder(&foreign_account, "synthetic-mailbox-root"),
        Vec::new(),
    );
    assert_eq!(
        foreign_root,
        Err(FolderHierarchySnapshotError::AccountMismatch)
    );

    let root = folder(&account, "synthetic-mailbox-root");
    let duplicate_root_entry = FolderHierarchySnapshot::try_new(
        account.clone(),
        root,
        vec![entry(&account, "synthetic-mailbox-root", None)],
    );
    assert_eq!(
        duplicate_root_entry,
        Err(FolderHierarchySnapshotError::DuplicateFolderId)
    );
}
