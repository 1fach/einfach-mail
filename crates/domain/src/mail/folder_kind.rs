use crate::FolderId;

/// The role a mailbox gives to one of its folders.
#[derive(Clone, Copy, Debug, Eq, Hash, PartialEq)]
pub enum MailFolderKind {
    /// The folder that receives new mail.
    Inbox,
    /// The folder that holds sent messages.
    SentItems,
    /// The folder that holds unsent drafts.
    Drafts,
    /// The default folder used by Outlook's One_Click Archive action.
    Archive,
    /// The folder that holds messages deleted from ordinary folders.
    DeletedItems,
    /// The folder that holds messages classified as junk.
    JunkEmail,
}

const ALL_MAIL_FOLDER_KINDS: [MailFolderKind; 6] = [
    MailFolderKind::Inbox,
    MailFolderKind::SentItems,
    MailFolderKind::Drafts,
    MailFolderKind::Archive,
    MailFolderKind::DeletedItems,
    MailFolderKind::JunkEmail,
];

/// The provider's outcome for one mailbox folder kind.
#[derive(Clone, Debug, Default, Eq, PartialEq)]
pub enum MailFolderKindStatus {
    /// The provider resolved the kind to this folder.
    Assigned(FolderId),
    /// The provider confirmed that the mailbox has no folder of this kind.
    Absent,
    /// The provider could not resolve this kind in the current attempt.
    #[default]
    Unresolved,
}

/// The provider's outcome for every supported mailbox folder kind.
#[derive(Clone, Debug, Default, Eq, PartialEq)]
pub struct MailFolderKindResolution {
    outcomes: [MailFolderKindStatus; 6],
}

impl MailFolderKindResolution {
    /// Creates a resolution in which every kind is unresolved.
    #[must_use]
    pub fn new() -> Self {
        Self::default()
    }

    /// Assigns `kind` to `folder` when the kind and folder are not already assigned.
    ///
    /// Returns `false` without changing an existing assignment for `kind`. If an earlier kind
    /// already names `folder`, this kind becomes absent to preserve the one-to-one resolution.
    pub fn assign(&mut self, kind: MailFolderKind, folder: FolderId) -> bool {
        let index = kind_index(kind);
        if matches!(self.outcomes[index], MailFolderKindStatus::Assigned(_)) {
            return false;
        }
        if self.folder_is_assigned(&folder) {
            self.outcomes[index] = MailFolderKindStatus::Absent;
            return false;
        }

        self.outcomes[index] = MailFolderKindStatus::Assigned(folder);
        true
    }

    fn folder_is_assigned(&self, folder: &FolderId) -> bool {
        self.outcomes.iter().any(
            |outcome| matches!(outcome, MailFolderKindStatus::Assigned(assigned) if assigned == folder),
        )
    }

    /// Records that the provider confirmed that `kind` is absent.
    pub fn confirm_absent(&mut self, kind: MailFolderKind) {
        self.outcomes[kind_index(kind)] = MailFolderKindStatus::Absent;
    }

    /// Returns the provider's outcome for `kind`.
    #[must_use]
    pub fn status(&self, kind: MailFolderKind) -> &MailFolderKindStatus {
        &self.outcomes[kind_index(kind)]
    }

    /// Returns each kind and its outcome in the domain's stable iteration order.
    pub fn outcomes(&self) -> impl Iterator<Item = (MailFolderKind, &MailFolderKindStatus)> {
        ALL_MAIL_FOLDER_KINDS.into_iter().zip(&self.outcomes)
    }

    /// Returns each kind that the provider assigned to a folder.
    pub fn assignments(&self) -> impl Iterator<Item = (MailFolderKind, &FolderId)> {
        self.outcomes().filter_map(|(kind, status)| match status {
            MailFolderKindStatus::Assigned(folder) => Some((kind, folder)),
            MailFolderKindStatus::Absent | MailFolderKindStatus::Unresolved => None,
        })
    }

    /// Returns whether at least one kind still needs another provider lookup.
    #[must_use]
    pub fn has_unresolved(&self) -> bool {
        self.outcomes
            .iter()
            .any(|status| matches!(status, MailFolderKindStatus::Unresolved))
    }
}

fn kind_index(kind: MailFolderKind) -> usize {
    match kind {
        MailFolderKind::Inbox => 0,
        MailFolderKind::SentItems => 1,
        MailFolderKind::Drafts => 2,
        MailFolderKind::Archive => 3,
        MailFolderKind::DeletedItems => 4,
        MailFolderKind::JunkEmail => 5,
    }
}

#[cfg(test)]
mod tests;
