//! Provider-neutral complete folder hierarchy values.

use std::collections::{HashMap, HashSet};

use einfach_mail_domain::{AccountId, FolderId, FolderReference};
use thiserror::Error;

type FolderParents = HashMap<FolderId, Option<FolderId>>;

/// The provider-neutral type of one folder in a complete hierarchy snapshot.
#[derive(Clone, Copy, Debug, Eq, PartialEq)]
pub enum FolderHierarchyEntryKind {
    /// A normal mail folder that supports mail operations.
    OrdinaryMailFolder,
    /// A virtual folder that represents a search.
    SearchFolder,
    /// A provider folder type the application does not support.
    Unsupported,
}

/// One folder and its parent relationship in a complete hierarchy snapshot.
#[derive(Clone, Debug, Eq, PartialEq)]
pub struct FolderHierarchyEntry {
    reference: FolderReference,
    parent: Option<FolderReference>,
    hidden: bool,
    kind: FolderHierarchyEntryKind,
}

impl FolderHierarchyEntry {
    /// Creates a provider-neutral hierarchy entry.
    #[must_use]
    pub fn new(
        reference: FolderReference,
        parent: Option<FolderReference>,
        hidden: bool,
        kind: FolderHierarchyEntryKind,
    ) -> Self {
        Self {
            reference,
            parent,
            hidden,
            kind,
        }
    }

    /// Returns the account-scoped reference for this folder.
    #[must_use]
    pub fn reference(&self) -> &FolderReference {
        &self.reference
    }

    /// Returns this folder's parent, or `None` when it is directly under mailbox root.
    #[must_use]
    pub fn parent(&self) -> Option<&FolderReference> {
        self.parent.as_ref()
    }

    /// Returns whether the provider marks this folder as hidden.
    #[must_use]
    pub const fn is_hidden(&self) -> bool {
        self.hidden
    }

    /// Returns the provider-neutral folder type.
    #[must_use]
    pub const fn kind(&self) -> FolderHierarchyEntryKind {
        self.kind
    }
}

/// A complete, validated hierarchy for one connected account.
#[derive(Clone, Debug, Eq, PartialEq)]
pub struct FolderHierarchySnapshot {
    account_id: AccountId,
    mailbox_root: FolderReference,
    entries: Vec<FolderHierarchyEntry>,
}

impl FolderHierarchySnapshot {
    /// Creates a complete hierarchy snapshot after validating every folder relationship.
    ///
    /// `mailbox_root` and every entry must belong to `account_id`. `None` parents identify direct
    /// children of `mailbox_root`; every other parent must be present in this snapshot.
    ///
    /// # Errors
    ///
    /// Returns an error for duplicate folder IDs, a root ID also present as an entry,
    /// cross-account references, missing or dangling parents, self-parenting, or a cycle.
    pub fn try_new(
        account_id: AccountId,
        mailbox_root: FolderReference,
        entries: Vec<FolderHierarchyEntry>,
    ) -> Result<Self, FolderHierarchySnapshotError> {
        if mailbox_root.account_id() != &account_id {
            return Err(FolderHierarchySnapshotError::AccountMismatch);
        }
        let parents = collect_folder_parents(&account_id, &entries)?;
        if parents.contains_key(mailbox_root.folder_id()) {
            return Err(FolderHierarchySnapshotError::DuplicateFolderId);
        }
        validate_folder_parents(&parents)?;
        validate_folder_parent_cycles(&parents)?;

        Ok(Self {
            account_id,
            mailbox_root,
            entries,
        })
    }

    /// Returns the account covered by this complete hierarchy.
    #[must_use]
    pub fn account_id(&self) -> &AccountId {
        &self.account_id
    }

    /// Returns the account-scoped reference for the mailbox root.
    #[must_use]
    pub fn mailbox_root(&self) -> &FolderReference {
        &self.mailbox_root
    }

    /// Returns all entries in provider order.
    #[must_use]
    pub fn entries(&self) -> &[FolderHierarchyEntry] {
        &self.entries
    }
}

fn collect_folder_parents(
    account_id: &AccountId,
    entries: &[FolderHierarchyEntry],
) -> Result<FolderParents, FolderHierarchySnapshotError> {
    let mut parents = HashMap::with_capacity(entries.len());
    for entry in entries {
        validate_entry_account(account_id, entry)?;
        let folder_id = entry.reference.folder_id().clone();
        let parent_id = entry
            .parent
            .as_ref()
            .map(|parent| parent.folder_id().clone());
        if parent_id.as_ref() == Some(&folder_id) {
            return Err(FolderHierarchySnapshotError::SelfParent);
        }
        if parents.insert(folder_id, parent_id).is_some() {
            return Err(FolderHierarchySnapshotError::DuplicateFolderId);
        }
    }
    Ok(parents)
}

fn validate_entry_account(
    account_id: &AccountId,
    entry: &FolderHierarchyEntry,
) -> Result<(), FolderHierarchySnapshotError> {
    if entry.reference.account_id() != account_id
        || entry
            .parent
            .as_ref()
            .is_some_and(|parent| parent.account_id() != account_id)
    {
        Err(FolderHierarchySnapshotError::AccountMismatch)
    } else {
        Ok(())
    }
}

fn validate_folder_parents(parents: &FolderParents) -> Result<(), FolderHierarchySnapshotError> {
    for parent_id in parents.values().flatten() {
        if !parents.contains_key(parent_id) {
            return Err(FolderHierarchySnapshotError::MissingParent);
        }
    }
    Ok(())
}

fn validate_folder_parent_cycles(
    parents: &FolderParents,
) -> Result<(), FolderHierarchySnapshotError> {
    let mut completed = HashSet::with_capacity(parents.len());
    for folder_id in parents.keys() {
        if !completed.contains(folder_id) {
            validate_folder_parent_chain(folder_id, parents, &mut completed)?;
        }
    }
    Ok(())
}

fn validate_folder_parent_chain(
    start: &FolderId,
    parents: &FolderParents,
    completed: &mut HashSet<FolderId>,
) -> Result<(), FolderHierarchySnapshotError> {
    let mut path = HashSet::new();
    let mut chain = Vec::new();
    let mut current_id = start.clone();
    while !completed.contains(&current_id) {
        if !path.insert(current_id.clone()) {
            return Err(FolderHierarchySnapshotError::Cycle);
        }
        chain.push(current_id.clone());
        match parents.get(&current_id).and_then(Option::as_ref) {
            Some(parent_id) => current_id = parent_id.clone(),
            None => break,
        }
    }
    completed.extend(chain);
    Ok(())
}

/// Why a provider-neutral folder hierarchy snapshot is invalid.
#[derive(Clone, Copy, Debug, Error, Eq, PartialEq)]
pub enum FolderHierarchySnapshotError {
    /// The mailbox root and an entry share an ID, or multiple entries share one.
    #[error("folder hierarchy contains duplicate folder IDs")]
    DuplicateFolderId,
    /// A folder or parent reference belongs to another account.
    #[error("folder hierarchy contains a reference from another account")]
    AccountMismatch,
    /// A parent reference does not resolve to an entry in this snapshot.
    #[error("folder hierarchy contains a missing parent")]
    MissingParent,
    /// A folder refers to itself as its parent.
    #[error("folder hierarchy contains a self-parent")]
    SelfParent,
    /// Parent relationships contain a cycle.
    #[error("folder hierarchy contains a cycle")]
    Cycle,
}

#[cfg(test)]
mod tests;
