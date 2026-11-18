use einfach_mail_domain::{
    FolderId, MailFolderKind, MailFolderKindResolution, MailFolderKindStatus,
};
use ews::get_folder::GetFolder;

use crate::{
    error::EwsError,
    transport::{parse_soap_response, serialize_soap_request},
};

use super::{folder_kinds_request, map_folder_kinds, map_well_known_folder};

mod lookup;

const GET_FOLDER_KINDS_RESOLVED: &[u8] =
    include_bytes!("../../../fixtures/get-folder-kinds-resolved.xml");
const GET_FOLDER_KINDS_ARCHIVE_MISSING: &[u8] =
    include_bytes!("../../../fixtures/get-folder-kinds-archive-missing.xml");
const GET_FOLDER_KINDS_DELETED_ITEMS_SCHEMA_VALIDATION: &[u8] =
    include_bytes!("../../../fixtures/get-folder-kinds-deleted-items-schema-validation.xml");

fn kinds_from(document: &[u8]) -> Result<MailFolderKindResolution, EwsError> {
    let response =
        parse_soap_response::<GetFolder>(document).expect("synthetic GetFolder response parses");
    map_folder_kinds(response.messages)
}

fn kinds_from_text(document: &str) -> Result<MailFolderKindResolution, EwsError> {
    kinds_from(document.as_bytes())
}

fn assignments(resolution: &MailFolderKindResolution) -> Vec<(MailFolderKind, String)> {
    resolution
        .assignments()
        .map(|(kind, folder)| (kind, folder.as_str().to_owned()))
        .collect()
}

fn folder_id(id: &str) -> FolderId {
    FolderId::try_from(id.to_owned()).expect("synthetic folder ID is valid")
}

fn error_response_message(response_code: &str) -> String {
    format!(
        "<m:GetFolderResponseMessage ResponseClass=\"Error\">\n          \
        <m:MessageText>The synthetic folder was not found.</m:MessageText>\n          \
        <m:ResponseCode>{response_code}</m:ResponseCode>\n          \
        <m:DescriptiveLinkKey>0</m:DescriptiveLinkKey>\n        \
        </m:GetFolderResponseMessage>"
    )
}

fn inbox_absent_response(response_code: &str) -> String {
    let resolved = String::from_utf8_lossy(GET_FOLDER_KINDS_RESOLVED);
    let start = resolved
        .find("<m:GetFolderResponseMessage ResponseClass=\"Success\">")
        .expect("synthetic response has an Inbox message");
    let end = start
        + resolved[start..]
            .find("</m:GetFolderResponseMessage>")
            .expect("synthetic Inbox message closes")
        + "</m:GetFolderResponseMessage>".len();
    assert!(resolved[start..end].contains("synthetic-inbox-id"));
    format!(
        "{}{}{}",
        &resolved[..start],
        error_response_message(response_code),
        &resolved[end..]
    )
}

fn all_folder_kinds_error_response(response_code: &str) -> String {
    const SUCCESS_OPEN: &str = "<m:GetFolderResponseMessage ResponseClass=\"Success\">";
    const RESPONSE_CLOSE: &str = "</m:GetFolderResponseMessage>";

    let mut response = String::from_utf8_lossy(GET_FOLDER_KINDS_RESOLVED).into_owned();
    let mut replaced = 0;
    while let Some(start) = response.find(SUCCESS_OPEN) {
        let end = start
            + response[start..]
                .find(RESPONSE_CLOSE)
                .expect("synthetic folder response closes")
            + RESPONSE_CLOSE.len();
        response.replace_range(start..end, &error_response_message(response_code));
        replaced += 1;
    }
    assert_eq!(
        replaced, 6,
        "the synthetic response has six folder outcomes"
    );
    response
}

#[test]
fn request_names_six_distinguished_folders_once_with_ids_only() {
    let document = serialize_soap_request(folder_kinds_request())
        .expect("synthetic GetFolder request serializes");
    let xml = String::from_utf8(document).expect("SOAP request is UTF-8");

    assert!(xml.contains("<t:BaseShape>IdOnly</t:BaseShape>"), "{xml}");
    let requested: Vec<&str> = xml
        .split("<t:DistinguishedFolderId Id=\"")
        .skip(1)
        .filter_map(|element| element.split('"').next())
        .collect();
    assert_eq!(
        requested,
        [
            "inbox",
            "deleteditems",
            "drafts",
            "sentitems",
            "junkemail",
            "archive"
        ],
        "{xml}"
    );
}

#[test]
fn maps_response_order_to_the_matching_folder_kind_assignments() {
    let kinds = kinds_from(GET_FOLDER_KINDS_RESOLVED).expect("every folder kind resolves");

    for (kind, expected_id) in [
        (MailFolderKind::Inbox, "synthetic-inbox-id"),
        (MailFolderKind::DeletedItems, "synthetic-deleted-items-id"),
        (MailFolderKind::Drafts, "synthetic-drafts-id"),
        (MailFolderKind::SentItems, "synthetic-sent-items-id"),
        (MailFolderKind::JunkEmail, "synthetic-junk-email-id"),
        (MailFolderKind::Archive, "synthetic-archive-id"),
    ] {
        assert_eq!(
            kinds.status(kind),
            &MailFolderKindStatus::Assigned(folder_id(expected_id)),
            "the response at this request position maps to {kind:?}"
        );
    }
    assert_eq!(assignments(&kinds).len(), 6);
}

#[test]
fn a_folder_the_mailbox_lacks_is_absent_and_the_other_kinds_resolve() {
    let archive_missing = String::from_utf8_lossy(GET_FOLDER_KINDS_ARCHIVE_MISSING);
    for document in [
        archive_missing.to_string(),
        archive_missing.replace("ErrorFolderNotFound", "ErrorSchemaValidation"),
    ] {
        let kinds = kinds_from_text(&document).expect("a missing folder is not an error");

        assert_eq!(
            kinds.status(MailFolderKind::Archive),
            &MailFolderKindStatus::Absent
        );
        assert_eq!(
            kinds.status(MailFolderKind::JunkEmail),
            &MailFolderKindStatus::Assigned(folder_id("synthetic-junk-email-id"))
        );
        assert_eq!(assignments(&kinds).len(), 5);
    }
}

#[test]
fn another_per_id_error_leaves_only_that_kind_unresolved() {
    let archive_missing = String::from_utf8_lossy(GET_FOLDER_KINDS_ARCHIVE_MISSING);
    for response_code in ["ErrorInternalServerError", "ErrorAccessDenied"] {
        let document = archive_missing.replace("ErrorFolderNotFound", response_code);
        let resolution = kinds_from_text(&document).expect("one per-ID error is unresolved");

        assert_eq!(
            resolution.status(MailFolderKind::Archive),
            &MailFolderKindStatus::Unresolved,
            "{response_code}"
        );
        assert!(
            matches!(
                resolution.status(MailFolderKind::Inbox),
                MailFolderKindStatus::Assigned(_)
            ),
            "{response_code} preserves the Inbox result"
        );
        assert_eq!(assignments(&resolution).len(), 5, "{response_code}");
    }
}

#[test]
fn an_absent_inbox_invalidates_the_batch_even_when_sibling_folders_resolve() {
    for response_code in ["ErrorFolderNotFound", "ErrorSchemaValidation"] {
        let document = inbox_absent_response(response_code);

        assert_eq!(
            kinds_from_text(&document),
            Err(EwsError::InvalidResponse),
            "{response_code} rejects the batch before it yields partial assignments"
        );
    }
}

#[test]
fn six_schema_validation_errors_still_make_an_absent_inbox_invalid() {
    let document = all_folder_kinds_error_response("ErrorSchemaValidation");

    assert_eq!(
        kinds_from_text(&document),
        Err(EwsError::InvalidResponse),
        "a batch that says every distinguished folder is absent cannot omit Inbox"
    );
}

#[test]
fn a_response_count_other_than_the_request_count_fails_the_resolution() {
    let mut responses = parse_soap_response::<GetFolder>(GET_FOLDER_KINDS_RESOLVED)
        .expect("synthetic GetFolder response parses")
        .messages;
    let extra = responses
        .last()
        .cloned()
        .expect("synthetic response has messages");

    let mut seven = responses.clone();
    seven.push(extra);
    assert_eq!(map_folder_kinds(seven), Err(EwsError::InvalidResponse));
    responses.pop();
    assert_eq!(map_folder_kinds(responses), Err(EwsError::InvalidResponse));
}

#[test]
fn a_folder_named_by_two_ids_keeps_the_earlier_kind() {
    let document = String::from_utf8_lossy(GET_FOLDER_KINDS_RESOLVED)
        .replace("synthetic-archive-id", "synthetic-inbox-id");

    let kinds = kinds_from_text(&document).expect("a repeated folder is not an error");

    assert_eq!(
        kinds.status(MailFolderKind::Inbox),
        &MailFolderKindStatus::Assigned(folder_id("synthetic-inbox-id"))
    );
    assert_eq!(
        kinds.status(MailFolderKind::Archive),
        &MailFolderKindStatus::Absent
    );
    assert_eq!(assignments(&kinds).len(), 5);
}

#[test]
fn a_success_without_exactly_one_plain_folder_fails_the_resolution() {
    const ARCHIVE_FOLDER: &str = "<t:Folder>\n              \
        <t:FolderId Id=\"synthetic-archive-id\" ChangeKey=\"synthetic-change-key\"/>\n            \
        </t:Folder>";
    let resolved = String::from_utf8_lossy(GET_FOLDER_KINDS_RESOLVED);
    assert!(resolved.contains(ARCHIVE_FOLDER));
    for archive_folders in [
        "",
        "<t:Folder></t:Folder>",
        "<t:SearchFolder><t:FolderId Id=\"synthetic-archive-id\"/></t:SearchFolder>",
        "<t:Folder><t:FolderId Id=\"synthetic-archive-id\"/></t:Folder>\
         <t:Folder><t:FolderId Id=\"synthetic-second-id\"/></t:Folder>",
    ] {
        let document = resolved.replace(ARCHIVE_FOLDER, archive_folders);

        assert_eq!(kinds_from_text(&document), Err(EwsError::InvalidResponse));
    }
}

fn lookup_from(document: &[u8], kind: MailFolderKind) -> Result<Option<FolderId>, EwsError> {
    let response =
        parse_soap_response::<GetFolder>(document).expect("synthetic GetFolder response parses");
    map_well_known_folder(response.messages, kind)
}

#[test]
fn a_lookup_returns_the_folder_that_the_response_names_for_the_kind() {
    for (kind, expected) in [
        (MailFolderKind::DeletedItems, "synthetic-deleted-items-id"),
        (MailFolderKind::Archive, "synthetic-archive-id"),
        (MailFolderKind::Inbox, "synthetic-inbox-id"),
    ] {
        assert_eq!(
            lookup_from(GET_FOLDER_KINDS_RESOLVED, kind),
            Ok(Some(folder_id(expected))),
            "{kind:?}"
        );
    }
}

#[test]
fn a_lookup_reads_a_per_folder_not_found_or_schema_validation_error_as_absent() {
    let archive_missing = String::from_utf8_lossy(GET_FOLDER_KINDS_ARCHIVE_MISSING);
    let archive_invalid = archive_missing.replace("ErrorFolderNotFound", "ErrorSchemaValidation");
    let deleted_items_invalid =
        String::from_utf8_lossy(GET_FOLDER_KINDS_DELETED_ITEMS_SCHEMA_VALIDATION);
    for (name, document, absent, resolved) in [
        (
            "archive not found",
            archive_missing.to_string(),
            MailFolderKind::Archive,
            MailFolderKind::DeletedItems,
        ),
        (
            "archive schema validation",
            archive_invalid,
            MailFolderKind::Archive,
            MailFolderKind::DeletedItems,
        ),
        (
            "deleted items schema validation",
            deleted_items_invalid.to_string(),
            MailFolderKind::DeletedItems,
            MailFolderKind::Archive,
        ),
    ] {
        assert_eq!(lookup_from(document.as_bytes(), absent), Ok(None), "{name}");
        assert!(
            matches!(lookup_from(document.as_bytes(), resolved), Ok(Some(_))),
            "{name}: the other kinds still resolve"
        );
    }
}

#[test]
fn a_lookup_fails_on_any_other_response_so_that_it_is_never_read_as_absent() {
    let resolved = String::from_utf8_lossy(GET_FOLDER_KINDS_RESOLVED);
    let archive_missing = String::from_utf8_lossy(GET_FOLDER_KINDS_ARCHIVE_MISSING);
    for (response_code, expected_error) in [
        ("ErrorInternalServerError", EwsError::InvalidResponse),
        ("ErrorAccessDenied", EwsError::AccessDenied),
        ("ErrorServerBusy", EwsError::InvalidResponse),
    ] {
        let document = archive_missing.replace("ErrorFolderNotFound", response_code);
        for kind in [MailFolderKind::DeletedItems, MailFolderKind::Archive] {
            assert_eq!(
                lookup_from(document.as_bytes(), kind),
                Err(expected_error),
                "{response_code} for {kind:?}"
            );
        }
    }

    let mut responses = parse_soap_response::<GetFolder>(GET_FOLDER_KINDS_RESOLVED)
        .expect("synthetic GetFolder response parses")
        .messages;
    responses.pop();
    assert_eq!(
        map_well_known_folder(responses, MailFolderKind::DeletedItems),
        Err(EwsError::InvalidResponse)
    );
    let no_folder = resolved.replace(
        "<t:Folder>\n              <t:FolderId Id=\"synthetic-deleted-items-id\" ChangeKey=\"synthetic-change-key\"/>\n            </t:Folder>",
        "",
    );
    assert_ne!(no_folder, resolved, "the replacement matched");
    assert_eq!(
        lookup_from(no_folder.as_bytes(), MailFolderKind::DeletedItems),
        Err(EwsError::InvalidResponse)
    );
}

#[test]
fn a_lookup_does_not_read_a_folder_claimed_by_an_earlier_kind_as_absent() {
    let document = String::from_utf8_lossy(GET_FOLDER_KINDS_RESOLVED)
        .replace("synthetic-archive-id", "synthetic-inbox-id");

    assert_eq!(
        lookup_from(document.as_bytes(), MailFolderKind::Archive),
        Ok(Some(folder_id("synthetic-inbox-id")))
    );
}
