use crate::FolderId;

use super::{
    ALL_MAIL_FOLDER_KINDS, MailFolderKind, MailFolderKindResolution, MailFolderKindStatus,
};

fn folder(id: &str) -> FolderId {
    FolderId::try_from(id.to_owned()).expect("synthetic folder ID is non-empty")
}

#[test]
fn a_new_resolution_keeps_every_kind_unresolved() {
    let resolution = MailFolderKindResolution::new();

    assert!(resolution.has_unresolved());
    assert!(
        ALL_MAIL_FOLDER_KINDS
            .into_iter()
            .all(|kind| resolution.status(kind) == &MailFolderKindStatus::Unresolved)
    );
}

#[test]
fn confirmed_absence_is_distinct_from_an_unresolved_kind() {
    let mut resolution = MailFolderKindResolution::new();
    resolution.confirm_absent(MailFolderKind::Archive);

    assert_eq!(
        resolution.status(MailFolderKind::Archive),
        &MailFolderKindStatus::Absent
    );
    assert_eq!(
        resolution.status(MailFolderKind::Inbox),
        &MailFolderKindStatus::Unresolved
    );
    assert!(resolution.has_unresolved());
}

#[test]
fn a_folder_keeps_only_the_first_kind_in_a_resolution() {
    let mut resolution = MailFolderKindResolution::new();
    let shared_folder = folder("shared-folder");

    assert!(resolution.assign(MailFolderKind::Inbox, shared_folder.clone()));
    assert!(!resolution.assign(MailFolderKind::Archive, shared_folder.clone()));

    assert_eq!(
        resolution.status(MailFolderKind::Inbox),
        &MailFolderKindStatus::Assigned(shared_folder)
    );
    assert_eq!(
        resolution.status(MailFolderKind::Archive),
        &MailFolderKindStatus::Absent
    );
    assert_eq!(resolution.assignments().count(), 1);
}

#[test]
fn a_kind_keeps_its_first_folder_assignment() {
    let mut resolution = MailFolderKindResolution::new();
    let first = folder("first-folder");

    assert!(resolution.assign(MailFolderKind::Inbox, first.clone()));
    assert!(!resolution.assign(MailFolderKind::Inbox, folder("second-folder")));

    assert_eq!(
        resolution.status(MailFolderKind::Inbox),
        &MailFolderKindStatus::Assigned(first)
    );
}

#[test]
fn every_kind_can_name_its_own_folder() {
    let mut resolution = MailFolderKindResolution::new();

    for (index, kind) in ALL_MAIL_FOLDER_KINDS.into_iter().enumerate() {
        assert!(resolution.assign(kind, folder(&format!("folder-{index}"))));
    }

    assert_eq!(resolution.assignments().count(), 6);
    assert!(!resolution.has_unresolved());
}
