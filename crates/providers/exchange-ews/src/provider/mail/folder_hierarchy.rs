use std::collections::HashSet;

use einfach_mail_application::{
    FolderHierarchyEntry, FolderHierarchyEntryKind, FolderHierarchySnapshot,
};
use einfach_mail_domain::{AccountId, FolderId, FolderReference};
use ews::{
    BaseFolderId, BaseShape, ExtendedProperty, Folder, FolderShape, PropertyType, ResponseClass,
    response::ResponseCode,
    sync_folder_hierarchy::{Change, SyncFolderHierarchy},
};
use quick_xml::{
    NsReader, Writer, XmlVersion,
    de::from_reader,
    events::{BytesEnd, BytesStart, Event},
    name::ResolveResult,
};
use serde::Deserialize;

use crate::{
    error::EwsError,
    provider::{mail::map_response_code, session::EwsSession},
    transport::{EwsRequestSequence, ReadRequest, SOAP_NAMESPACE, parse_soap_response},
};

const EWS_MESSAGES_NAMESPACE: &[u8] =
    b"http://schemas.microsoft.com/exchange/services/2006/messages";
const EWS_TYPES_NAMESPACE: &[u8] = b"http://schemas.microsoft.com/exchange/services/2006/types";
const HIDDEN_PROPERTY_TAG: u16 = 0x10F4;
const HIDDEN_PROPERTY_TAG_HEX: &str = "0x10F4";

pub(super) async fn read(session: &EwsSession) -> Result<FolderHierarchySnapshot, EwsError> {
    let sequence = session.transport.sequence().await;
    read_complete_hierarchy(&sequence, session.profile.id()).await
}

async fn read_complete_hierarchy(
    sequence: &EwsRequestSequence<'_>,
    account_id: &AccountId,
) -> Result<FolderHierarchySnapshot, EwsError> {
    let mut state = None;
    let mut seen_states = HashSet::new();
    let mut folders = Vec::new();
    let mut total_response_bytes = 0usize;

    for _ in 0..super::MAX_HIERARCHY_PAGES {
        let request = hierarchy_request(state.clone())?;
        let response = sequence.execute_xml_read(&request).await?;
        total_response_bytes = total_response_bytes
            .checked_add(response.len())
            .ok_or(EwsError::ResourceLimitExceeded)?;
        if total_response_bytes > super::MAX_HIERARCHY_RESPONSE_BYTES {
            return Err(EwsError::ResourceLimitExceeded);
        }

        let page = parse_page(&response)?;
        if page.sync_state.is_empty()
            || page.sync_state.len() > super::MAX_SYNC_STATE_BYTES
            || !seen_states.insert(page.sync_state.clone())
        {
            return Err(EwsError::InvalidResponse);
        }
        folders.extend(page.folders);
        if folders.len() > super::MAX_FOLDERS {
            return Err(EwsError::ResourceLimitExceeded);
        }
        if page.is_last {
            return build_snapshot(account_id, folders);
        }
        state = Some(page.sync_state);
    }

    Err(EwsError::ResourceLimitExceeded)
}

fn hierarchy_request(sync_state: Option<String>) -> Result<ReadRequest, EwsError> {
    let request = SyncFolderHierarchy {
        folder_shape: FolderShape {
            base_shape: BaseShape::AllProperties,
        },
        sync_folder_id: Some(BaseFolderId::new_distinguished("msgfolderroot")),
        sync_state: sync_state.clone(),
    };
    ReadRequest::new(request)?
        .rewrite(|document| rewrite_folder_shape(document, sync_state.as_deref()))
}

fn rewrite_folder_shape(
    document: &[u8],
    expected_sync_state: Option<&str>,
) -> Result<Vec<u8>, EwsError> {
    let mut reader = NsReader::from_reader(document);
    let mut rewrite = FolderShapeRewrite::new(document.len());
    loop {
        let (namespace, event) = reader
            .read_resolved_event()
            .map_err(|_| EwsError::InvalidResponse)?;
        if matches!(event, Event::Eof) {
            break;
        }
        rewrite.write_event(&namespace, event)?;
    }
    rewrite.finish(expected_sync_state)
}

struct FolderShapeRewrite {
    writer: Writer<Vec<u8>>,
    path: Vec<XmlElement>,
    operation_count: usize,
    shape_count: usize,
    base_shape_count: usize,
    folder_id_count: usize,
    distinguished_id_count: usize,
    sync_state_count: usize,
    base_shape: String,
    distinguished_id: Option<String>,
    sync_state: String,
}

impl FolderShapeRewrite {
    fn new(document_len: usize) -> Self {
        Self {
            writer: Writer::new(Vec::with_capacity(document_len + 128)),
            path: Vec::new(),
            operation_count: 0,
            shape_count: 0,
            base_shape_count: 0,
            folder_id_count: 0,
            distinguished_id_count: 0,
            sync_state_count: 0,
            base_shape: String::new(),
            distinguished_id: None,
            sync_state: String::new(),
        }
    }

    fn write_event(
        &mut self,
        namespace: &ResolveResult<'_>,
        event: Event<'_>,
    ) -> Result<(), EwsError> {
        match event {
            Event::Start(element) => self.write_start(namespace, element),
            Event::Empty(element) => self.write_empty(namespace, element),
            Event::End(element) => self.write_end(namespace, element),
            Event::Text(text) => self.write_text(text),
            event => self.write_passthrough(event),
        }
    }

    fn write_start(
        &mut self,
        namespace: &ResolveResult<'_>,
        element: BytesStart<'_>,
    ) -> Result<(), EwsError> {
        let name = XmlElement::new(namespace, &element);
        self.validate_start(&element, &name)?;
        self.writer
            .write_event(Event::Start(element.into_owned()))
            .map_err(|_| EwsError::InvalidResponse)?;
        self.path.push(name);
        Ok(())
    }

    fn write_empty(
        &mut self,
        namespace: &ResolveResult<'_>,
        element: BytesStart<'_>,
    ) -> Result<(), EwsError> {
        let name = XmlElement::new(namespace, &element);
        self.validate_start(&element, &name)?;
        self.writer
            .write_event(Event::Empty(element.into_owned()))
            .map_err(|_| EwsError::InvalidResponse)
    }

    fn write_end(
        &mut self,
        namespace: &ResolveResult<'_>,
        element: BytesEnd<'_>,
    ) -> Result<(), EwsError> {
        let name = XmlElement::new_end(namespace, &element);
        if self.path.last() != Some(&name) {
            return Err(EwsError::InvalidResponse);
        }
        if name.is(EWS_MESSAGES_NAMESPACE, b"FolderShape") {
            self.write_hidden_property()?;
        }
        self.writer
            .write_event(Event::End(element.into_owned()))
            .map_err(|_| EwsError::InvalidResponse)?;
        self.path.pop();
        Ok(())
    }

    fn write_text(&mut self, text: quick_xml::events::BytesText<'_>) -> Result<(), EwsError> {
        if self
            .path
            .last()
            .is_some_and(|name| name.is(EWS_TYPES_NAMESPACE, b"BaseShape"))
        {
            self.base_shape
                .push_str(&text.decode().map_err(|_| EwsError::InvalidResponse)?);
        } else if self
            .path
            .last()
            .is_some_and(|name| name.is(EWS_MESSAGES_NAMESPACE, b"SyncState"))
        {
            self.sync_state
                .push_str(&text.decode().map_err(|_| EwsError::InvalidResponse)?);
        }
        self.writer
            .write_event(Event::Text(text.into_owned()))
            .map_err(|_| EwsError::InvalidResponse)
    }

    fn write_passthrough(&mut self, event: Event<'_>) -> Result<(), EwsError> {
        self.writer
            .write_event(event.into_owned())
            .map_err(|_| EwsError::InvalidResponse)
    }

    fn validate_start(
        &mut self,
        element: &BytesStart<'_>,
        name: &XmlElement,
    ) -> Result<(), EwsError> {
        let parent = self.path.last().cloned();
        let parent = parent.as_ref();
        if parent.is_some_and(|parent| parent.is(SOAP_NAMESPACE, b"Body")) {
            if name.is(EWS_MESSAGES_NAMESPACE, b"SyncFolderHierarchy") {
                self.operation_count += 1;
            } else {
                return Err(EwsError::InvalidResponse);
            }
        }
        if parent.is_some_and(|parent| parent.is(EWS_MESSAGES_NAMESPACE, b"SyncFolderHierarchy")) {
            if name.is(EWS_MESSAGES_NAMESPACE, b"FolderShape") {
                self.shape_count += 1;
            } else if name.is(EWS_MESSAGES_NAMESPACE, b"SyncFolderId") {
                self.folder_id_count += 1;
            } else if name.is(EWS_MESSAGES_NAMESPACE, b"SyncState") {
                self.sync_state_count += 1;
            } else {
                return Err(EwsError::InvalidResponse);
            }
        }
        self.validate_shape_child(parent, name)?;
        self.validate_folder_id_child(parent, element, name)?;
        Ok(())
    }

    fn validate_shape_child(
        &mut self,
        parent: Option<&XmlElement>,
        name: &XmlElement,
    ) -> Result<(), EwsError> {
        if parent.is_some_and(|parent| parent.is(EWS_MESSAGES_NAMESPACE, b"FolderShape")) {
            if !name.is(EWS_TYPES_NAMESPACE, b"BaseShape") {
                return Err(EwsError::InvalidResponse);
            }
            self.base_shape_count += 1;
        }
        Ok(())
    }

    fn validate_folder_id_child(
        &mut self,
        parent: Option<&XmlElement>,
        element: &BytesStart<'_>,
        name: &XmlElement,
    ) -> Result<(), EwsError> {
        if parent.is_some_and(|parent| parent.is(EWS_MESSAGES_NAMESPACE, b"SyncFolderId")) {
            if !name.is(EWS_TYPES_NAMESPACE, b"DistinguishedFolderId") {
                return Err(EwsError::InvalidResponse);
            }
            self.distinguished_id_count += 1;
            self.distinguished_id = attribute_value(element, b"Id")?;
        }
        Ok(())
    }

    fn write_hidden_property(&mut self) -> Result<(), EwsError> {
        self.writer
            .write_event(Event::Start(BytesStart::new("t:AdditionalProperties")))
            .map_err(|_| EwsError::InvalidResponse)?;
        let property = BytesStart::new("t:ExtendedFieldURI").with_attributes([
            ("PropertyTag", HIDDEN_PROPERTY_TAG_HEX),
            ("PropertyType", "Boolean"),
        ]);
        self.writer
            .write_event(Event::Empty(property))
            .map_err(|_| EwsError::InvalidResponse)?;
        self.writer
            .write_event(Event::End(BytesEnd::new("t:AdditionalProperties")))
            .map_err(|_| EwsError::InvalidResponse)
    }

    fn finish(self, expected_sync_state: Option<&str>) -> Result<Vec<u8>, EwsError> {
        let state_matches = match expected_sync_state {
            Some(expected) => self.sync_state_count == 1 && self.sync_state == expected,
            None => self.sync_state_count == 0 && self.sync_state.is_empty(),
        };
        if self.operation_count != 1
            || self.shape_count != 1
            || self.base_shape_count != 1
            || self.folder_id_count != 1
            || self.distinguished_id_count != 1
            || self.base_shape != "AllProperties"
            || self.distinguished_id.as_deref() != Some("msgfolderroot")
            || !state_matches
            || !self.path.is_empty()
        {
            return Err(EwsError::InvalidResponse);
        }
        Ok(self.writer.into_inner())
    }
}

#[derive(Clone, Debug, Eq, PartialEq)]
struct XmlElement {
    namespace: Vec<u8>,
    local: Vec<u8>,
}

impl XmlElement {
    fn new(namespace: &ResolveResult<'_>, element: &BytesStart<'_>) -> Self {
        Self {
            namespace: namespace_bytes(namespace),
            local: element.local_name().as_ref().to_vec(),
        }
    }

    fn new_end(namespace: &ResolveResult<'_>, element: &BytesEnd<'_>) -> Self {
        Self {
            namespace: namespace_bytes(namespace),
            local: element.local_name().as_ref().to_vec(),
        }
    }

    fn is(&self, namespace: &[u8], local: &[u8]) -> bool {
        self.namespace == namespace && self.local == local
    }
}

fn namespace_bytes(namespace: &ResolveResult<'_>) -> Vec<u8> {
    match namespace {
        ResolveResult::Bound(namespace) => namespace.as_ref().to_vec(),
        ResolveResult::Unbound | ResolveResult::Unknown(_) => Vec::new(),
    }
}

fn attribute_value(element: &BytesStart<'_>, name: &[u8]) -> Result<Option<String>, EwsError> {
    element
        .attributes()
        .map(|attribute| attribute.map_err(|_| EwsError::InvalidResponse))
        .find_map(|attribute| match attribute {
            Ok(attribute) if attribute.key.as_ref() == name => Some(
                attribute
                    .normalized_value(XmlVersion::Implicit1_0)
                    .map(|value| value.into_owned())
                    .map_err(|_| EwsError::InvalidResponse),
            ),
            Ok(_) => None,
            Err(error) => Some(Err(error)),
        })
        .transpose()
}

struct HierarchyPage {
    sync_state: String,
    is_last: bool,
    folders: Vec<Folder>,
}

fn parse_page(document: &[u8]) -> Result<HierarchyPage, EwsError> {
    let parsed = parse_soap_response::<SyncFolderHierarchy>(document)?;
    let raw: RawHierarchySoapEnvelope =
        from_reader(document).map_err(|_| EwsError::InvalidResponse)?;
    let [typed_message] = parsed
        .messages
        .try_into()
        .map_err(|_| EwsError::InvalidResponse)?;
    let [raw_message] = raw
        .body
        .sync_folder_hierarchy_response
        .response_messages
        .inner
        .try_into()
        .map_err(|_| EwsError::InvalidResponse)?;
    match (
        typed_message,
        raw_message.response_class.as_deref(),
        raw_message.response_code,
    ) {
        (ResponseClass::Success(response), Some("Success"), Some(ResponseCode::NoError)) => {
            parse_success_page(response)
        }
        (ResponseClass::Error(error), Some("Error"), Some(code))
            if code != ResponseCode::NoError && error.response_code == code =>
        {
            Err(map_response_code(code))
        }
        _ => Err(EwsError::InvalidResponse),
    }
}

fn parse_success_page(
    response: ews::sync_folder_hierarchy::SyncFolderHierarchyResponseMessage,
) -> Result<HierarchyPage, EwsError> {
    Ok(HierarchyPage {
        sync_state: response.sync_state,
        is_last: response.includes_last_folder_in_range,
        folders: response
            .changes
            .inner
            .into_iter()
            .map(|change| match change {
                Change::Create { folder } => Ok(folder),
                Change::Update { .. } | Change::Delete { .. } => Err(EwsError::InvalidResponse),
            })
            .collect::<Result<Vec<_>, _>>()?,
    })
}

fn build_snapshot(
    account_id: &AccountId,
    folders: Vec<Folder>,
) -> Result<FolderHierarchySnapshot, EwsError> {
    let pending = folders
        .into_iter()
        .map(pending_folder)
        .collect::<Result<Vec<_>, _>>()?;
    let root_parent = unique_root_parent(&pending)?;
    let entries = pending
        .into_iter()
        .map(|folder| folder.into_entry(account_id, &root_parent))
        .collect::<Result<Vec<_>, _>>()?;
    let mailbox_root = FolderReference::new(account_id.clone(), root_parent);
    FolderHierarchySnapshot::try_new(account_id.clone(), mailbox_root, entries)
        .map_err(|_| EwsError::InvalidResponse)
}

struct PendingFolder {
    id: FolderId,
    parent_id: FolderId,
    hidden: bool,
    kind: FolderHierarchyEntryKind,
}

impl PendingFolder {
    fn into_entry(
        self,
        account_id: &AccountId,
        root_parent: &FolderId,
    ) -> Result<FolderHierarchyEntry, EwsError> {
        let reference = FolderReference::new(account_id.clone(), self.id);
        let parent = if root_parent == &self.parent_id {
            None
        } else {
            Some(FolderReference::new(account_id.clone(), self.parent_id))
        };
        Ok(FolderHierarchyEntry::new(
            reference,
            parent,
            self.hidden,
            self.kind,
        ))
    }
}

fn pending_folder(folder: Folder) -> Result<PendingFolder, EwsError> {
    let raw = folder_parts(folder);
    let folder_id = checked_folder_id(raw.folder_id)?;
    let parent_id = checked_folder_id(raw.parent_id)?;
    Ok(PendingFolder {
        id: folder_id,
        parent_id,
        hidden: hidden_value(raw.extended_properties)?,
        kind: classify_folder(raw.kind, raw.folder_class),
    })
}

enum RawFolderKind {
    Ordinary,
    Search,
    Unsupported,
}

struct RawFolderParts {
    folder_id: Option<ews::FolderId>,
    parent_id: Option<ews::FolderId>,
    folder_class: Option<String>,
    extended_properties: Option<Vec<ExtendedProperty>>,
    kind: RawFolderKind,
}

fn folder_parts(folder: Folder) -> RawFolderParts {
    match folder {
        Folder::Folder {
            folder_id,
            parent_folder_id,
            folder_class,
            extended_property,
            ..
        } => RawFolderParts {
            folder_id,
            parent_id: parent_folder_id,
            folder_class,
            extended_properties: extended_property,
            kind: RawFolderKind::Ordinary,
        },
        Folder::SearchFolder {
            folder_id,
            parent_folder_id,
            folder_class,
            extended_property,
            ..
        } => RawFolderParts {
            folder_id,
            parent_id: parent_folder_id,
            folder_class,
            extended_properties: extended_property,
            kind: RawFolderKind::Search,
        },
        Folder::CalendarFolder {
            folder_id,
            parent_folder_id,
            folder_class,
            extended_property,
            ..
        }
        | Folder::ContactsFolder {
            folder_id,
            parent_folder_id,
            folder_class,
            extended_property,
            ..
        }
        | Folder::TasksFolder {
            folder_id,
            parent_folder_id,
            folder_class,
            extended_property,
            ..
        } => RawFolderParts {
            folder_id,
            parent_id: parent_folder_id,
            folder_class,
            extended_properties: extended_property,
            kind: RawFolderKind::Unsupported,
        },
    }
}

fn checked_folder_id(folder_id: Option<ews::FolderId>) -> Result<FolderId, EwsError> {
    let id = folder_id.ok_or(EwsError::InvalidResponse)?.id;
    FolderId::try_from(id).map_err(|_| EwsError::InvalidResponse)
}

fn hidden_value(properties: Option<Vec<ExtendedProperty>>) -> Result<bool, EwsError> {
    let properties = properties.ok_or(EwsError::InvalidResponse)?;
    let [property] = properties.as_slice() else {
        return Err(EwsError::InvalidResponse);
    };
    let field = &property.extended_field_URI;
    if !field
        .property_tag
        .as_deref()
        .is_some_and(is_hidden_property_tag)
        || field.property_type != Some(PropertyType::Boolean)
        || field.distinguished_property_set_id.is_some()
        || field.property_set_id.is_some()
        || field.property_name.is_some()
        || field.property_id.is_some()
    {
        return Err(EwsError::InvalidResponse);
    }
    match property.value.as_str() {
        "true" => Ok(true),
        "false" => Ok(false),
        _ => Err(EwsError::InvalidResponse),
    }
}

fn is_hidden_property_tag(tag: &str) -> bool {
    let numeric_tag = tag
        .strip_prefix("0x")
        .or_else(|| tag.strip_prefix("0X"))
        .map(|hex| u16::from_str_radix(hex, 16).ok())
        .unwrap_or_else(|| tag.parse().ok());
    numeric_tag == Some(HIDDEN_PROPERTY_TAG)
}

fn classify_folder(
    folder_kind: RawFolderKind,
    folder_class: Option<String>,
) -> FolderHierarchyEntryKind {
    match folder_kind {
        RawFolderKind::Ordinary if folder_class.as_deref() == Some("IPF.Note") => {
            FolderHierarchyEntryKind::OrdinaryMailFolder
        }
        RawFolderKind::Search => FolderHierarchyEntryKind::SearchFolder,
        RawFolderKind::Ordinary | RawFolderKind::Unsupported => {
            FolderHierarchyEntryKind::Unsupported
        }
    }
}

fn unique_root_parent(folders: &[PendingFolder]) -> Result<FolderId, EwsError> {
    let ids = folders
        .iter()
        .map(|folder| folder.id.clone())
        .collect::<HashSet<_>>();
    let mut root_parent = None;
    for folder in folders {
        if ids.contains(&folder.parent_id) {
            continue;
        }
        if root_parent
            .as_ref()
            .is_some_and(|parent| parent != &folder.parent_id)
        {
            return Err(EwsError::InvalidResponse);
        }
        root_parent = Some(folder.parent_id.clone());
    }
    root_parent.ok_or(EwsError::InvalidResponse)
}

#[derive(Deserialize)]
struct RawHierarchySoapEnvelope {
    #[serde(rename = "Body")]
    body: RawHierarchySoapBody,
}

#[derive(Deserialize)]
#[serde(rename_all = "PascalCase")]
struct RawHierarchySoapBody {
    sync_folder_hierarchy_response: RawHierarchySoapResponse,
}

#[derive(Deserialize)]
#[serde(rename_all = "PascalCase")]
struct RawHierarchySoapResponse {
    response_messages: RawHierarchyResponseMessages,
}

#[derive(Deserialize)]
struct RawHierarchyResponseMessages {
    #[serde(rename = "$value", default)]
    inner: Vec<RawHierarchyResponseMessage>,
}

#[derive(Deserialize)]
struct RawHierarchyResponseMessage {
    #[serde(rename = "@ResponseClass")]
    response_class: Option<String>,
    #[serde(rename = "ResponseCode")]
    response_code: Option<ResponseCode>,
}

#[cfg(test)]
mod tests;
