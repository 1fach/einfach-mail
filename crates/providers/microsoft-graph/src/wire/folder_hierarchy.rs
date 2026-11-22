use std::{
    collections::{HashMap, HashSet, VecDeque},
    sync::Arc,
};

use huskarl::token::AccessToken;
use serde::Deserialize;

use crate::{error::GraphError, transport::GraphReadOperation};
use einfach_mail_application::{
    FolderHierarchyEntry, FolderHierarchyEntryKind, FolderHierarchySnapshot,
};
use einfach_mail_domain::{AccountId, FolderId, FolderReference};

use super::{GraphApi, pagination::PageTraversal};

impl GraphApi {
    pub(crate) async fn fresh_folder_hierarchy(
        &self,
        account_id: &AccountId,
        token: Arc<AccessToken>,
    ) -> Result<FolderHierarchySnapshot, GraphError> {
        let mut traversal = PageTraversal::new(self, GraphReadOperation::FolderHierarchy, token);
        let root_folders = traversal
            .collect::<WireHierarchyFolder, RawHierarchyFolder>(
                self.authority.folder_hierarchy_root_path()?,
                WireHierarchyFolder::into_record,
            )
            .await?;
        let mut hierarchy = FolderHierarchyRecords::from_roots(root_folders)?;
        while let Some(parent_id) = hierarchy.take_pending_folder() {
            let children = traversal
                .collect::<WireHierarchyFolder, RawHierarchyFolder>(
                    self.authority
                        .folder_hierarchy_children_path(parent_id.as_str())?,
                    WireHierarchyFolder::into_record,
                )
                .await?;
            hierarchy.add_children(&parent_id, children)?;
        }
        hierarchy.into_snapshot(account_id)
    }
}

#[derive(Deserialize)]
#[serde(rename_all = "camelCase")]
struct WireHierarchyFolder {
    id: String,
    parent_folder_id: String,
    is_hidden: bool,
    #[serde(
        rename = "@odata.type",
        default,
        deserialize_with = "deserialize_type_annotation"
    )]
    type_annotation: Option<String>,
}

impl WireHierarchyFolder {
    fn into_record(self) -> Result<RawHierarchyFolder, GraphError> {
        let folder_id = FolderId::try_from(self.id).map_err(|_| GraphError::InvalidResponse)?;
        let parent_id =
            FolderId::try_from(self.parent_folder_id).map_err(|_| GraphError::InvalidResponse)?;
        Ok(RawHierarchyFolder {
            folder_id,
            parent_id,
            is_hidden: self.is_hidden,
            type_annotation: self.type_annotation,
        })
    }
}

fn deserialize_type_annotation<'de, D>(deserializer: D) -> Result<Option<String>, D::Error>
where
    D: serde::Deserializer<'de>,
{
    String::deserialize(deserializer).map(Some)
}

#[derive(Eq, PartialEq)]
struct RawHierarchyFolder {
    folder_id: FolderId,
    parent_id: FolderId,
    is_hidden: bool,
    type_annotation: Option<String>,
}

impl RawHierarchyFolder {
    fn kind(&self) -> FolderHierarchyEntryKind {
        match self.type_annotation.as_deref() {
            None | Some("#microsoft.graph.mailFolder") => {
                FolderHierarchyEntryKind::OrdinaryMailFolder
            }
            Some("#microsoft.graph.mailSearchFolder") => FolderHierarchyEntryKind::SearchFolder,
            Some(_) => FolderHierarchyEntryKind::Unsupported,
        }
    }
}

#[derive(Default)]
struct FolderHierarchyRecords {
    root_parent_ids: HashSet<FolderId>,
    record_indices: HashMap<FolderId, usize>,
    records: Vec<RawHierarchyFolder>,
    pending_folders: VecDeque<FolderId>,
}

impl FolderHierarchyRecords {
    fn from_roots(root_folders: Vec<RawHierarchyFolder>) -> Result<Self, GraphError> {
        let mut hierarchy = Self::default();
        for folder in root_folders {
            hierarchy.root_parent_ids.insert(folder.parent_id.clone());
            hierarchy.add_record(folder)?;
        }
        Ok(hierarchy)
    }

    fn take_pending_folder(&mut self) -> Option<FolderId> {
        self.pending_folders.pop_front()
    }

    fn add_children(
        &mut self,
        parent_id: &FolderId,
        children: Vec<RawHierarchyFolder>,
    ) -> Result<(), GraphError> {
        for child in children {
            if child.parent_id != *parent_id {
                return Err(GraphError::InvalidResponse);
            }
            self.add_record(child)?;
        }
        Ok(())
    }

    fn add_record(&mut self, folder: RawHierarchyFolder) -> Result<(), GraphError> {
        if let Some(index) = self.record_indices.get(&folder.folder_id) {
            return if self.records[*index] == folder {
                Ok(())
            } else {
                Err(GraphError::InvalidResponse)
            };
        }
        self.pending_folders.push_back(folder.folder_id.clone());
        self.record_indices
            .insert(folder.folder_id.clone(), self.records.len());
        self.records.push(folder);
        Ok(())
    }

    fn root_sentinel(&self) -> Result<FolderId, GraphError> {
        let root_sentinels = self
            .root_parent_ids
            .iter()
            .filter(|parent_id| !self.record_indices.contains_key(*parent_id))
            .cloned()
            .collect::<Vec<_>>();
        let [root_sentinel] = root_sentinels.as_slice() else {
            return Err(GraphError::InvalidResponse);
        };
        Ok(root_sentinel.clone())
    }

    fn validate_parent_ids(&self, root_sentinel: &FolderId) -> Result<(), GraphError> {
        if self.records.iter().any(|folder| {
            folder.parent_id != *root_sentinel
                && !self.record_indices.contains_key(&folder.parent_id)
        }) {
            return Err(GraphError::InvalidResponse);
        }
        Ok(())
    }

    fn into_snapshot(self, account_id: &AccountId) -> Result<FolderHierarchySnapshot, GraphError> {
        let root_sentinel = self.root_sentinel()?;
        self.validate_parent_ids(&root_sentinel)?;
        let mailbox_root = FolderReference::new(account_id.clone(), root_sentinel.clone());
        let entries = self
            .records
            .into_iter()
            .map(|folder| folder.into_entry(account_id, &root_sentinel))
            .collect();
        FolderHierarchySnapshot::try_new(account_id.clone(), mailbox_root, entries)
            .map_err(|_| GraphError::InvalidResponse)
    }
}

impl RawHierarchyFolder {
    fn into_entry(self, account_id: &AccountId, root_sentinel: &FolderId) -> FolderHierarchyEntry {
        let kind = self.kind();
        let reference = FolderReference::new(account_id.clone(), self.folder_id);
        let parent = (self.parent_id != *root_sentinel)
            .then(|| FolderReference::new(account_id.clone(), self.parent_id));
        FolderHierarchyEntry::new(reference, parent, self.is_hidden, kind)
    }
}
