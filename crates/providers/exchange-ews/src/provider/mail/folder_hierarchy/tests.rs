use std::sync::{Arc, Mutex};

use einfach_mail_application::{FolderHierarchyEntryKind, MailOperationError, MailProvider};
use einfach_mail_domain::{AccountId, FolderId, FolderReference, MailCapabilities};
use httpmock::{Mock, MockServer};

use crate::provider::{
    ExchangeEwsProvider,
    mail::write_rig::{ENDPOINT_PATH, LONG_TIMEOUT, authenticated_session},
    tests::EmptySettingsStore,
};

use super::{build_snapshot, parse_page};

const SOAP_START: &str = r#"<s:Envelope xmlns:s="http://schemas.xmlsoap.org/soap/envelope/"
    xmlns:m="http://schemas.microsoft.com/exchange/services/2006/messages"
    xmlns:t="http://schemas.microsoft.com/exchange/services/2006/types">
  <s:Header/><s:Body><m:SyncFolderHierarchyResponse><m:ResponseMessages>"#;
const SOAP_END: &str =
    r#"</m:ResponseMessages></m:SyncFolderHierarchyResponse></s:Body></s:Envelope>"#;

struct HierarchyRig {
    server: MockServer,
    requests: Arc<Mutex<Vec<String>>>,
}

impl HierarchyRig {
    async fn start() -> Self {
        Self {
            server: MockServer::start_async().await,
            requests: Arc::new(Mutex::new(Vec::new())),
        }
    }

    async fn provider(&self) -> (ExchangeEwsProvider<EmptySettingsStore>, AccountId) {
        let session = authenticated_session(&self.server, LONG_TIMEOUT).await;
        let account_id = session.profile.id().clone();
        let provider = ExchangeEwsProvider::new(EmptySettingsStore);
        *provider.session.write().await = Some(Arc::new(session));
        (provider, account_id)
    }

    async fn mock_page(&self, prior_state: Option<&str>, response: &str) -> Mock<'_> {
        let log = Arc::clone(&self.requests);
        let response = response.to_owned();
        let prior_state = prior_state.map(str::to_owned);
        self.server
            .mock_async(move |when, then| {
                let when = when
                    .method("POST")
                    .path(ENDPOINT_PATH)
                    .header_missing("Authorization")
                    .body_includes("SyncFolderHierarchy");
                let when = match prior_state.as_deref() {
                    Some(state) => when.body_includes(format!("<SyncState>{state}</SyncState>")),
                    None => when.body_excludes("SyncState"),
                };
                when.is_true(move |request| {
                    log.lock()
                        .expect("synthetic request log is available")
                        .push(request.body_string());
                    true
                });
                then.status(200)
                    .header("Content-Type", "text/xml; charset=utf-8")
                    .body(response.clone());
            })
            .await
    }

    fn requests(&self) -> Vec<String> {
        self.requests
            .lock()
            .expect("synthetic request log is available")
            .clone()
    }
}

fn response(state: &str, is_last: bool, changes: &str) -> String {
    response_with_class("Success", Some("NoError"), state, is_last, changes)
}

fn response_with_class(
    response_class: &str,
    response_code: Option<&str>,
    state: &str,
    is_last: bool,
    changes: &str,
) -> String {
    let response_code = response_code
        .map(|code| format!("<m:ResponseCode>{code}</m:ResponseCode>"))
        .unwrap_or_default();
    format!(
        "{SOAP_START}<m:SyncFolderHierarchyResponseMessage ResponseClass=\"{response_class}\">{response_code}<m:SyncState>{state}</m:SyncState><m:IncludesLastFolderInRange>{is_last}</m:IncludesLastFolderInRange><m:Changes>{changes}</m:Changes></m:SyncFolderHierarchyResponseMessage>{SOAP_END}"
    )
}

fn response_with_two_messages(changes: &str) -> String {
    let one = format!(
        "<m:SyncFolderHierarchyResponseMessage ResponseClass=\"Success\"><m:ResponseCode>NoError</m:ResponseCode><m:SyncState>state</m:SyncState><m:IncludesLastFolderInRange>true</m:IncludesLastFolderInRange><m:Changes>{changes}</m:Changes></m:SyncFolderHierarchyResponseMessage>"
    );
    format!("{SOAP_START}{one}{one}{SOAP_END}")
}

fn folder_change(
    variant: &str,
    id: &str,
    parent_id: &str,
    folder_class: Option<&str>,
    hidden_property: &str,
) -> String {
    let folder_class = folder_class
        .map(|class| format!("<t:FolderClass>{class}</t:FolderClass>"))
        .unwrap_or_default();
    format!(
        "<t:Create><t:{variant}><t:FolderId Id=\"{id}\"/><t:ParentFolderId Id=\"{parent_id}\"/>{folder_class}{hidden_property}</t:{variant}></t:Create>"
    )
}

fn hidden_property(value: &str) -> String {
    format!(
        "<t:ExtendedProperty><t:ExtendedFieldURI PropertyTag=\"0x10F4\" PropertyType=\"Boolean\"/><t:Value>{value}</t:Value></t:ExtendedProperty>"
    )
}

fn entry_xml(id: &str, parent: &str, class: Option<&str>, hidden: &str) -> String {
    folder_change("Folder", id, parent, class, &hidden_property(hidden))
}

fn entry_with_display_name(id: &str, display_name: &str) -> String {
    format!(
        "<t:Create><t:Folder><t:FolderId Id=\"{id}\"/><t:ParentFolderId Id=\"root\"/><t:FolderClass>IPF.Note</t:FolderClass><t:DisplayName>{display_name}</t:DisplayName>{}</t:Folder></t:Create>",
        hidden_property("false")
    )
}

fn hierarchy_snapshot(
    account_id: &AccountId,
    changes: &str,
) -> Result<super::FolderHierarchySnapshot, crate::error::EwsError> {
    let page = parse_page(response("synthetic-state", true, changes).as_bytes())?;
    build_snapshot(account_id, page.folders)
}

fn account() -> AccountId {
    AccountId::try_from("synthetic-account".to_owned()).expect("synthetic account ID is valid")
}

fn folder_reference(account_id: &AccountId, id: &str) -> FolderReference {
    FolderReference::new(
        account_id.clone(),
        FolderId::try_from(id.to_owned()).expect("synthetic folder ID is valid"),
    )
}

#[tokio::test]
async fn ews_fresh_hierarchy_preserves_msgfolderroot() {
    let rig = HierarchyRig::start().await;
    let (provider, account_id) = rig.provider().await;
    let reply = response(
        "synthetic-state-1",
        true,
        &entry_xml(
            "synthetic-root-child",
            "synthetic-root-id",
            Some("IPF.Note"),
            "false",
        ),
    );
    let request = rig.mock_page(None, &reply).await;

    let snapshot = provider
        .fresh_folder_hierarchy(&account_id)
        .await
        .expect("a complete synthetic hierarchy is returned");

    assert_eq!(snapshot.entries().len(), 1);
    assert_eq!(
        snapshot.mailbox_root(),
        &folder_reference(&account_id, "synthetic-root-id")
    );
    assert_eq!(snapshot.entries()[0].parent(), None);
    assert_eq!(
        provider.mail_capabilities(&account_id).await,
        Ok(MailCapabilities::read_only())
    );
    request.assert_calls_async(1).await;
    let requests = rig.requests();
    assert_eq!(requests.len(), 1);
    let request = &requests[0];
    assert_eq!(request.matches("<SyncFolderHierarchy").count(), 1);
    assert!(request.contains("AllProperties"));
    assert!(request.contains("DistinguishedFolderId Id=\"msgfolderroot\""));
    assert!(!request.contains("SyncState"));
    assert_eq!(request.matches("ExtendedFieldURI").count(), 1);
    assert_eq!(request.matches("PropertyTag=\"0x10F4\"").count(), 1);
    assert!(request.contains("PropertyTag=\"0x10F4\" PropertyType=\"Boolean\""));
}

#[tokio::test]
async fn fresh_folder_hierarchy_follows_each_sync_state_until_last() {
    let rig = HierarchyRig::start().await;
    let (provider, account_id) = rig.provider().await;
    let root = entry_xml(
        "synthetic-root-child",
        "synthetic-root-id",
        Some("IPF.Note"),
        "false",
    );
    let child = entry_xml(
        "synthetic-child",
        "synthetic-root-child",
        Some("IPF.Note"),
        "true",
    );
    let first_response = response("synthetic-state-1", false, &root);
    let second_response = response("synthetic-state-2", true, &child);
    let first_page = parse_page(first_response.as_bytes()).expect("first page parses");
    let second_page = parse_page(second_response.as_bytes()).expect("second page parses");
    assert!(
        build_snapshot(
            &account_id,
            [first_page.folders, second_page.folders].concat()
        )
        .is_ok()
    );
    let first = rig.mock_page(None, &first_response).await;
    let second = rig
        .mock_page(Some("synthetic-state-1"), &second_response)
        .await;

    let result = provider.fresh_folder_hierarchy(&account_id).await;
    assert!(
        result.is_ok(),
        "result: {result:?}; requests: {:?}; first={}, second={}",
        rig.requests(),
        first.calls_async().await,
        second.calls_async().await
    );
    let snapshot = result.expect("both complete pages are returned");

    first.assert_calls_async(1).await;
    second.assert_calls_async(1).await;
    let requests = rig.requests();
    assert_eq!(requests.len(), 2);
    assert!(!requests[0].contains("SyncState"));
    assert!(requests[1].contains("<SyncState>synthetic-state-1</SyncState>"));
    assert_eq!(snapshot.entries().len(), 2);
    assert_eq!(
        snapshot.entries()[1].parent(),
        Some(&folder_reference(&account_id, "synthetic-root-child"))
    );
}

#[test]
fn fresh_folder_hierarchy_classifies_raw_folder_variants_and_hidden_state() {
    let account_id = account();
    let changes = [
        folder_change(
            "Folder",
            "ordinary",
            "root",
            Some("IPF.Note"),
            &hidden_property("true"),
        ),
        folder_change(
            "Folder",
            "other-class",
            "root",
            Some("IPF.Note.Other"),
            &hidden_property("false"),
        ),
        folder_change(
            "Folder",
            "missing-class",
            "root",
            None,
            &hidden_property("true"),
        ),
        folder_change(
            "SearchFolder",
            "search",
            "root",
            Some("IPF.Note"),
            &hidden_property("false"),
        ),
        folder_change(
            "CalendarFolder",
            "calendar",
            "root",
            Some("IPF.Note"),
            &hidden_property("false"),
        ),
        folder_change(
            "ContactsFolder",
            "contacts",
            "root",
            None,
            &hidden_property("true"),
        ),
        folder_change(
            "TasksFolder",
            "tasks",
            "root",
            Some("IPF.Task"),
            &hidden_property("false"),
        ),
    ]
    .concat();

    let snapshot = hierarchy_snapshot(&account_id, &changes)
        .expect("all supported response folder variants are retained");
    let entry = |id: &str| {
        snapshot
            .entries()
            .iter()
            .find(|entry| entry.reference().folder_id().as_str() == id)
            .expect("synthetic folder exists")
    };

    assert_eq!(
        entry("ordinary").kind(),
        FolderHierarchyEntryKind::OrdinaryMailFolder
    );
    assert!(entry("ordinary").is_hidden());
    assert_eq!(
        entry("search").kind(),
        FolderHierarchyEntryKind::SearchFolder
    );
    assert!(!entry("search").is_hidden());
    for id in [
        "other-class",
        "missing-class",
        "calendar",
        "contacts",
        "tasks",
    ] {
        assert_eq!(
            entry(id).kind(),
            FolderHierarchyEntryKind::Unsupported,
            "{id}"
        );
    }
}

#[test]
fn fresh_folder_hierarchy_accepts_decimal_hidden_property_tag() {
    let account_id = account();
    let decimal_property = entry_xml("folder", "root", Some("IPF.Note"), "true")
        .replace("PropertyTag=\"0x10F4\"", "PropertyTag=\"4340\"");
    let snapshot = hierarchy_snapshot(&account_id, &decimal_property)
        .expect("the documented decimal tag identifies the same hidden property");

    assert!(snapshot.entries()[0].is_hidden());
}

#[test]
fn fresh_folder_hierarchy_reconciles_root_and_child_parents() {
    let account_id = account();
    let changes = format!(
        "{}{}",
        entry_xml("root-child", "synthetic-root-id", Some("IPF.Note"), "false"),
        entry_xml("child", "root-child", Some("IPF.Note"), "true")
    );
    let snapshot = hierarchy_snapshot(&account_id, &changes)
        .expect("one root sentinel and an in-snapshot child parent form a complete tree");

    assert_eq!(snapshot.entries()[0].parent(), None);
    assert_eq!(
        snapshot.entries()[1].parent(),
        Some(&folder_reference(&account_id, "root-child"))
    );
}

#[test]
fn fresh_folder_hierarchy_rejects_empty_completed_hierarchy() {
    let account_id = account();

    assert!(hierarchy_snapshot(&account_id, "").is_err());
}

#[test]
fn fresh_folder_hierarchy_rejects_invalid_or_incomplete_soap_responses() {
    let account_id = account();
    let valid = entry_xml("folder", "root", Some("IPF.Note"), "false");
    let malformed_responses = [
        response_with_class("Warning", Some("NoError"), "state", true, &valid),
        response_with_class("Success", None, "state", true, &valid),
        response_with_class("Success", Some("ErrorAccessDenied"), "state", true, &valid),
        response_with_class("Error", Some("ErrorAccessDenied"), "state", true, "").replace(
            "</m:ResponseCode>",
            "</m:ResponseCode><m:MessageText>synthetic rejection</m:MessageText>",
        ),
        response("state", true, "<t:Update><t:Folder/></t:Update>"),
        response(
            "state",
            true,
            "<t:Delete><t:FolderId Id=\"deleted\"/></t:Delete>",
        ),
    ];
    for invalid in malformed_responses {
        assert!(parse_page(invalid.as_bytes()).is_err(), "{invalid}");
    }

    let missing_id = folder_change(
        "Folder",
        "",
        "root",
        Some("IPF.Note"),
        &hidden_property("false"),
    );
    let missing_parent = folder_change(
        "Folder",
        "folder",
        "root",
        Some("IPF.Note"),
        &hidden_property("false"),
    )
    .replace("<t:ParentFolderId Id=\"root\"/>", "");
    let missing_property = folder_change("Folder", "folder", "root", Some("IPF.Note"), "");
    let duplicate_property = folder_change(
        "Folder",
        "folder",
        "root",
        Some("IPF.Note"),
        &format!("{}{}", hidden_property("false"), hidden_property("true")),
    );
    let bad_tag = folder_change(
        "Folder",
        "folder",
        "root",
        Some("IPF.Note"),
        &hidden_property("0"),
    )
    .replace("PropertyTag=\"0x10F4\"", "PropertyTag=\"0x10F5\"");
    let bad_type = folder_change(
        "Folder",
        "folder",
        "root",
        Some("IPF.Note"),
        &hidden_property("false").replace("PropertyType=\"Boolean\"", "PropertyType=\"String\""),
    );
    let missing_type = folder_change(
        "Folder",
        "folder",
        "root",
        Some("IPF.Note"),
        &hidden_property("false").replace(" PropertyType=\"Boolean\"", ""),
    );
    let malformed_value = folder_change(
        "Folder",
        "folder",
        "root",
        Some("IPF.Note"),
        &hidden_property("0"),
    );
    for invalid in [
        missing_id,
        missing_parent,
        missing_property,
        duplicate_property,
        bad_tag,
        bad_type,
        missing_type,
        malformed_value,
    ] {
        assert!(hierarchy_snapshot(&account_id, &invalid).is_err());
    }

    let duplicate_id = format!(
        "{valid}{}",
        entry_xml("folder", "root", Some("IPF.Note"), "false")
    );
    let multiple_root_parents = format!(
        "{}{}",
        entry_xml("first", "root-one", Some("IPF.Note"), "false"),
        entry_xml("second", "root-two", Some("IPF.Note"), "false")
    );
    let self_parent = entry_xml("folder", "folder", Some("IPF.Note"), "false");
    let cycle = format!(
        "{}{}",
        entry_xml("first", "second", Some("IPF.Note"), "false"),
        entry_xml("second", "first", Some("IPF.Note"), "false")
    );
    for invalid in [duplicate_id, multiple_root_parents, self_parent, cycle] {
        assert!(
            hierarchy_snapshot(&account_id, &invalid).is_err(),
            "{invalid}"
        );
    }
    let dangling_parent_with_root_sentinel = format!(
        "{}{}",
        entry_xml("root-child", "root-sentinel", Some("IPF.Note"), "false"),
        entry_xml("child", "missing-parent", Some("IPF.Note"), "false")
    );
    assert!(hierarchy_snapshot(&account_id, &dangling_parent_with_root_sentinel).is_err());
}

#[tokio::test]
async fn fresh_folder_hierarchy_rejects_repeated_states_and_work_limits() {
    let repeated_rig = HierarchyRig::start().await;
    let (provider, account_id) = repeated_rig.provider().await;
    let first_response = response(
        "synthetic-repeated-state",
        false,
        &entry_xml("first", "root", Some("IPF.Note"), "false"),
    );
    let second_response = response("synthetic-repeated-state", false, "");
    let first = repeated_rig.mock_page(None, &first_response).await;
    let second = repeated_rig
        .mock_page(Some("synthetic-repeated-state"), &second_response)
        .await;
    assert_eq!(
        provider.fresh_folder_hierarchy(&account_id).await,
        Err(MailOperationError::InvalidResponse)
    );
    first.assert_calls_async(1).await;
    second.assert_calls_async(1).await;
    assert_eq!(repeated_rig.requests().len(), 2);

    let oversized_rig = HierarchyRig::start().await;
    let (provider, account_id) = oversized_rig.provider().await;
    let oversized_state = "s".repeat(super::super::MAX_SYNC_STATE_BYTES + 1);
    let oversized_response = response(&oversized_state, true, "");
    let oversized = oversized_rig.mock_page(None, &oversized_response).await;
    assert_eq!(
        provider.fresh_folder_hierarchy(&account_id).await,
        Err(MailOperationError::InvalidResponse)
    );
    oversized.assert_calls_async(1).await;
    assert_eq!(oversized_rig.requests().len(), 1);

    let pages_rig = HierarchyRig::start().await;
    let (provider, account_id) = pages_rig.provider().await;
    let mut prior_state = None;
    for page in 0..super::super::MAX_HIERARCHY_PAGES {
        let current_state = format!("synthetic-page-state-{page}");
        let reply = response(&current_state, false, "");
        pages_rig.mock_page(prior_state.as_deref(), &reply).await;
        prior_state = Some(current_state);
    }
    assert_eq!(
        provider.fresh_folder_hierarchy(&account_id).await,
        Err(MailOperationError::ResourceLimitExceeded)
    );
    assert_eq!(
        pages_rig.requests().len(),
        super::super::MAX_HIERARCHY_PAGES
    );

    let folders_rig = HierarchyRig::start().await;
    let (provider, account_id) = folders_rig.provider().await;
    let changes = (0..=super::super::MAX_FOLDERS)
        .map(|index| {
            entry_xml(
                &format!("synthetic-folder-{index}"),
                "root",
                Some("IPF.Note"),
                "false",
            )
        })
        .collect::<String>();
    let reply = response("synthetic-folder-limit-state", true, &changes);
    assert!(reply.len() < 8 * 1024 * 1024);
    let folders = folders_rig.mock_page(None, &reply).await;
    assert_eq!(
        provider.fresh_folder_hierarchy(&account_id).await,
        Err(MailOperationError::ResourceLimitExceeded)
    );
    folders.assert_calls_async(1).await;
    assert_eq!(folders_rig.requests().len(), 1);

    let bytes_rig = HierarchyRig::start().await;
    let (provider, account_id) = bytes_rig.provider().await;
    let display_name = "x".repeat(7 * 1024 * 1024);
    let mut prior_state = None;
    for page in 0..5 {
        let current_state = format!("synthetic-byte-state-{page}");
        let changes =
            entry_with_display_name(&format!("synthetic-byte-folder-{page}"), &display_name);
        let reply = response(&current_state, page == 4, &changes);
        assert!(reply.len() < 8 * 1024 * 1024);
        bytes_rig.mock_page(prior_state.as_deref(), &reply).await;
        prior_state = Some(current_state);
    }
    assert_eq!(
        provider.fresh_folder_hierarchy(&account_id).await,
        Err(MailOperationError::ResourceLimitExceeded)
    );
    assert_eq!(bytes_rig.requests().len(), 5);
}

#[test]
fn fresh_folder_hierarchy_response_codes_match_the_typed_response() {
    let valid = entry_xml("folder", "root", Some("IPF.Note"), "false");
    let success_without_code = response_with_class("Success", None, "state", true, &valid);
    let success_with_error_code =
        response_with_class("Success", Some("ErrorAccessDenied"), "state", true, &valid);
    let warning_with_no_error =
        response_with_class("Warning", Some("NoError"), "state", true, &valid);

    assert!(parse_page(success_without_code.as_bytes()).is_err());
    assert!(parse_page(success_with_error_code.as_bytes()).is_err());
    assert!(parse_page(warning_with_no_error.as_bytes()).is_err());
}

#[test]
fn fresh_folder_hierarchy_requires_exactly_one_response_message() {
    let valid = entry_xml("folder", "root", Some("IPF.Note"), "false");
    let extra_message = response_with_two_messages(&valid);

    assert!(parse_page(extra_message.as_bytes()).is_err());
}

#[test]
fn fresh_folder_hierarchy_rejects_empty_folder_id() {
    let account_id = account();
    let empty_id = folder_change(
        "Folder",
        "",
        "root",
        Some("IPF.Note"),
        &hidden_property("false"),
    );
    assert!(hierarchy_snapshot(&account_id, &empty_id).is_err());
}
