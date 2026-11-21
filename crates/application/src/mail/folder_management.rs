//! Application requests and results for non-destructive folder changes.

use einfach_mail_domain::{FolderDisplayName, FolderReference};

/// Requests creation of a folder under a parent or directly under mailbox root.
#[derive(Clone, Debug, Eq, PartialEq)]
pub struct FolderCreateRequest {
    parent: Option<FolderReference>,
    display_name: FolderDisplayName,
}

impl FolderCreateRequest {
    /// Creates a request with an optional parent. `None` means mailbox root.
    #[must_use]
    pub fn new(parent: Option<FolderReference>, display_name: FolderDisplayName) -> Self {
        Self {
            parent,
            display_name,
        }
    }

    /// Returns the requested parent, or `None` for mailbox root.
    #[must_use]
    pub fn parent(&self) -> Option<&FolderReference> {
        self.parent.as_ref()
    }

    /// Returns the validated display name.
    #[must_use]
    pub fn display_name(&self) -> &FolderDisplayName {
        &self.display_name
    }
}

/// Requests renaming an existing folder.
#[derive(Clone, Debug, Eq, PartialEq)]
pub struct FolderRenameRequest {
    folder: FolderReference,
    display_name: FolderDisplayName,
}

impl FolderRenameRequest {
    /// Creates a rename request for `folder`.
    #[must_use]
    pub fn new(folder: FolderReference, display_name: FolderDisplayName) -> Self {
        Self {
            folder,
            display_name,
        }
    }

    /// Returns the folder to rename.
    #[must_use]
    pub fn folder(&self) -> &FolderReference {
        &self.folder
    }

    /// Returns the validated display name.
    #[must_use]
    pub fn display_name(&self) -> &FolderDisplayName {
        &self.display_name
    }
}

/// Requests moving a folder below another folder in the same account.
#[derive(Clone, Debug, Eq, PartialEq)]
pub struct FolderMoveRequest {
    folder: FolderReference,
    destination: FolderReference,
}

impl FolderMoveRequest {
    /// Creates a request to move `folder` below `destination`.
    #[must_use]
    pub fn new(folder: FolderReference, destination: FolderReference) -> Self {
        Self {
            folder,
            destination,
        }
    }

    /// Returns the folder to move.
    #[must_use]
    pub fn folder(&self) -> &FolderReference {
        &self.folder
    }

    /// Returns the destination parent.
    #[must_use]
    pub fn destination(&self) -> &FolderReference {
        &self.destination
    }
}

/// Reports provider confirmation and whether the account's cached view has converged.
#[must_use = "folder write outcomes may require a full account sync"]
#[derive(Clone, Debug, Eq, PartialEq)]
pub enum FolderMutationOutcome {
    /// The provider confirmed the folder reference and a complete account sync succeeded.
    ConfirmedAndSynced(FolderReference),
    /// The provider confirmed the folder reference, but a complete account sync is still needed.
    /// Do not repeat the folder operation; the account stays write-blocked until sync succeeds.
    ConfirmedNeedsSync(FolderReference),
    /// The provider may have applied the change; never replay it before a successful account sync.
    OutcomeUnknownNeedsSync,
}
