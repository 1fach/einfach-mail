use einfach_mail_domain::{FolderId, MailFolderKind, MailFolderKinds};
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

fn kinds_from(document: &[u8]) -> Result<MailFolderKinds, EwsError> {
    let response =
        parse_soap_response::<GetFolder>(document).expect("synthetic GetFolder response parses");
    map_folder_kinds(response.messages)
}

fn kinds_from_text(document: &str) -> Result<MailFolderKinds, EwsError> {
    kinds_from(document.as_bytes())
}

fn assignments(kinds: &MailFolderKinds) -> Vec<(MailFolderKind, String)> {
    kinds
        .assignments()
        .map(|(kind, folder)| (kind, folder.as_str().to_owned()))
        .collect()
}

fn folder_id(id: &str) -> FolderId {
    FolderId::try_from(id.to_owned()).expect("synthetic folder ID is valid")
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
fn maps_each_resolved_folder_to_its_kind_by_request_order() {
    let kinds = kinds_from(GET_FOLDER_KINDS_RESOLVED).expect("every folder kind resolves");

    assert_eq!(
        assignments(&kinds),
        [
            (MailFolderKind::Inbox, "synthetic-inbox-id".to_owned()),
            (
                MailFolderKind::DeletedItems,
                "synthetic-deleted-items-id".to_owned()
            ),
            (MailFolderKind::Drafts, "synthetic-drafts-id".to_owned()),
            (
                MailFolderKind::SentItems,
                "synthetic-sent-items-id".to_owned()
            ),
            (
                MailFolderKind::JunkEmail,
                "synthetic-junk-email-id".to_owned()
            ),
            (MailFolderKind::Archive, "synthetic-archive-id".to_owned()),
        ]
    );
}

#[test]
fn a_folder_the_mailbox_lacks_is_absent_and_the_other_kinds_resolve() {
    let archive_missing = String::from_utf8_lossy(GET_FOLDER_KINDS_ARCHIVE_MISSING);
    for document in [
        archive_missing.to_string(),
        archive_missing.replace("ErrorFolderNotFound", "ErrorSchemaValidation"),
    ] {
        let kinds = kinds_from_text(&document).expect("a missing folder is not an error");

        assert_eq!(kinds.folder_of(MailFolderKind::Archive), None);
        assert_eq!(kinds.kind_of(&folder_id("synthetic-archive-id")), None);
        assert_eq!(
            kinds.folder_of(MailFolderKind::JunkEmail),
            Some(&folder_id("synthetic-junk-email-id"))
        );
        assert_eq!(assignments(&kinds).len(), 5);
    }
}

#[test]
fn any_other_error_response_fails_the_whole_resolution() {
    let archive_missing = String::from_utf8_lossy(GET_FOLDER_KINDS_ARCHIVE_MISSING);
    for (response_code, expected_error) in [
        ("ErrorInternalServerError", EwsError::InvalidResponse),
        ("ErrorAccessDenied", EwsError::AccessDenied),
    ] {
        let document = archive_missing.replace("ErrorFolderNotFound", response_code);

        assert_eq!(kinds_from_text(&document), Err(expected_error));
    }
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
        kinds.kind_of(&folder_id("synthetic-inbox-id")),
        Some(MailFolderKind::Inbox)
    );
    assert_eq!(kinds.folder_of(MailFolderKind::Archive), None);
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
