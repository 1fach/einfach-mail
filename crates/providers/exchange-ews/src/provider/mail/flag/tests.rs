use einfach_mail_application::MailOperationError;
use einfach_mail_domain::{FollowUpFlagStatus, MessageId};
use ews::{FlagStatus, ItemId, Message};

use super::{
    EWS_TYPES_NAMESPACE, FLAG_PROPERTIES, FlagWrite, follow_up_flag_status, qualify_flag_status,
    serialize_flag_update_request,
};
use crate::{
    error::EwsError,
    provider::read_state::{
        CurrentEwsItemVersion, fresh_message, get_item_request, parse_get_item_response,
        state_update_request,
    },
    transport::serialize_soap_request,
};

mod sequence;

const GET_ITEM_FLAGGED: &[u8] = include_bytes!("../../../fixtures/get-item-flag-flagged.xml");
const GET_ITEM_NOT_FLAGGED: &[u8] =
    include_bytes!("../../../fixtures/get-item-flag-not-flagged.xml");
const GET_ITEM_ABSENT: &[u8] = include_bytes!("../../../fixtures/get-item-flag-absent.xml");
const GET_ITEM_MEETING_REQUEST: &[u8] =
    include_bytes!("../../../fixtures/get-item-meeting-request.xml");
const GET_ITEM_MEETING_RESPONSE: &[u8] =
    include_bytes!("../../../fixtures/get-item-meeting-response.xml");
const GET_ITEM_MEETING_CANCELLATION: &[u8] =
    include_bytes!("../../../fixtures/get-item-meeting-cancellation.xml");

const SYNTHETIC_ID: &str = "synthetic-message-id";
const SYNTHETIC_CHANGE_KEY: &str = "synthetic-change-key";

fn version_of(id: &str, change_key: &str) -> CurrentEwsItemVersion {
    CurrentEwsItemVersion::from_message(
        &Message {
            item_id: Some(ItemId {
                id: id.to_owned(),
                change_key: Some(change_key.to_owned()),
            }),
            ..Message::default()
        },
        &MessageId::try_from(id.to_owned()).expect("synthetic message ID is valid"),
    )
    .expect("synthetic item version is valid")
}

fn synthetic_message_id() -> MessageId {
    MessageId::try_from(SYNTHETIC_ID.to_owned()).expect("synthetic message ID is valid")
}

fn expected_update(status: &str) -> String {
    [
        r#"<?xml version="1.0" encoding="utf-8"?>"#,
        r#"<soap:Envelope xmlns:soap="http://schemas.xmlsoap.org/soap/envelope/" "#,
        r#"xmlns:t="http://schemas.microsoft.com/exchange/services/2006/types">"#,
        r#"<soap:Header><t:RequestServerVersion Version="Exchange2013_SP1"/></soap:Header>"#,
        r#"<soap:Body><UpdateItem xmlns="http://schemas.microsoft.com/exchange/services/2006/messages" "#,
        r#"MessageDisposition="SaveOnly" ConflictResolution="NeverOverwrite">"#,
        r#"<ItemChanges><t:ItemChange>"#,
        r#"<t:ItemId Id="synthetic-message-id" ChangeKey="synthetic-change-key"/>"#,
        r#"<t:Updates><t:SetItemField><t:FieldURI FieldURI="item:Flag"/>"#,
        r#"<t:Message><t:Flag><t:FlagStatus>"#,
        status,
        r#"</t:FlagStatus></t:Flag></t:Message></t:SetItemField></t:Updates>"#,
        r#"</t:ItemChange></ItemChanges></UpdateItem></soap:Body></soap:Envelope>"#,
    ]
    .concat()
}

pub(super) fn flag_update_request(status: FlagWrite) -> String {
    String::from_utf8(
        serialize_flag_update_request(&version_of(SYNTHETIC_ID, SYNTHETIC_CHANGE_KEY), status)
            .expect("synthetic flag update serializes"),
    )
    .expect("serialized EWS request is UTF-8")
}

fn flag_document(inner: &str) -> String {
    format!(
        r#"<r xmlns="http://schemas.microsoft.com/exchange/services/2006/messages" xmlns:t="{}">{inner}</r>"#,
        String::from_utf8_lossy(EWS_TYPES_NAMESPACE)
    )
}

#[test]
fn serializes_one_flag_update_with_a_qualified_flag_status_and_no_overwrite() {
    for (requested, status) in [
        (FlagWrite::Flagged, "Flagged"),
        (FlagWrite::NotFlagged, "NotFlagged"),
    ] {
        let document = flag_update_request(requested);

        assert_eq!(document, expected_update(status));
        for absent in [
            "StartDate",
            "DueDate",
            "CompleteDate",
            "ExtendedFieldURI",
            "SuppressReadReceipts",
        ] {
            assert!(!document.contains(absent), "{absent} in {document}");
        }
        assert_eq!(document.matches("SetItemField>").count(), 2);
    }
}

#[test]
fn flag_request_fails_before_dispatch_when_the_serialized_shape_is_unexpected() {
    let flag = |inner: &str| format!("<t:Flag>{inner}</t:Flag>");
    for (name, document) in [
        (
            "two Flag elements",
            flag_document(&format!(
                "{0}{0}",
                flag("<FlagStatus>Flagged</FlagStatus>")
            )),
        ),
        ("no FlagStatus", flag_document(&flag(""))),
        (
            "a child other than FlagStatus",
            flag_document(&flag("<t:StartDate>2030-01-07T00:00:00Z</t:StartDate>")),
        ),
        (
            "two FlagStatus children",
            flag_document(&flag(
                "<FlagStatus>Flagged</FlagStatus><FlagStatus>Flagged</FlagStatus>",
            )),
        ),
        (
            "an empty FlagStatus",
            flag_document(&flag("<FlagStatus/>")),
        ),
        (
            "a nested element in FlagStatus",
            flag_document(&flag("<FlagStatus><x/></FlagStatus>")),
        ),
        ("no Flag element", flag_document("<Other/>")),
        (
            "a Flag outside the types namespace",
            flag_document("<Flag><FlagStatus>Flagged</FlagStatus></Flag>"),
        ),
        (
            "a Flag without a prefix",
            r#"<r xmlns="http://schemas.microsoft.com/exchange/services/2006/types"><Flag><FlagStatus>Flagged</FlagStatus></Flag></r>"#
                .to_owned(),
        ),
    ] {
        assert_eq!(
            qualify_flag_status(document.as_bytes()),
            Err(EwsError::InvalidResponse),
            "{name}"
        );
    }
}

#[test]
fn an_already_qualified_flag_status_passes_unchanged() {
    let document =
        flag_document("<t:Flag><t:FlagStatus>Flagged</t:FlagStatus></t:Flag>").into_bytes();

    assert_eq!(qualify_flag_status(&document), Ok(document));
}

#[test]
fn the_rewrite_renames_the_flag_status_end_tag_with_the_start_tag() {
    for (prefix, flag_prefix) in [("t", "t"), ("x", "x")] {
        let document = format!(
            r#"<r xmlns="http://schemas.microsoft.com/exchange/services/2006/messages" xmlns:{flag_prefix}="http://schemas.microsoft.com/exchange/services/2006/types"><{flag_prefix}:Flag><FlagStatus>NotFlagged</FlagStatus></{flag_prefix}:Flag></r>"#
        );

        let rewritten = String::from_utf8(
            qualify_flag_status(document.as_bytes()).expect("synthetic document is rewritten"),
        )
        .expect("rewritten document is UTF-8");

        assert!(
            rewritten.contains(&format!(
                "<{prefix}:FlagStatus>NotFlagged</{prefix}:FlagStatus>"
            )),
            "{rewritten}"
        );
        assert!(!rewritten.contains("<FlagStatus"), "{rewritten}");
        assert!(!rewritten.contains("</FlagStatus"), "{rewritten}");
    }
}

#[test]
fn the_rewrite_changes_nothing_outside_the_flag_status_tags() {
    let id = "AAMk+Z/1=Q&amp;7";
    let change_key = "CQAA+b/c=d&amp;e";
    let raw = serialize_soap_request(state_update_request(
        &version_of("AAMk+Z/1=Q&7", "CQAA+b/c=d&e"),
        "item:Flag",
        Message {
            flag: Some(ews::Flag {
                flag_status: Some(FlagStatus::Flagged),
                start_date: None,
                due_date: None,
                complete_date: None,
            }),
            ..Message::default()
        },
    ))
    .expect("synthetic flag update serializes");
    let raw = String::from_utf8(raw).expect("serialized EWS request is UTF-8");
    assert!(raw.contains(&format!(r#"Id="{id}" ChangeKey="{change_key}""#)));
    let expected = raw
        .replace("<FlagStatus>", "<t:FlagStatus>")
        .replace("</FlagStatus>", "</t:FlagStatus>");

    let rewritten = serialize_flag_update_request(
        &version_of("AAMk+Z/1=Q&7", "CQAA+b/c=d&e"),
        FlagWrite::Flagged,
    )
    .expect("synthetic flag update serializes");

    assert_eq!(rewritten, expected.as_bytes());
    assert_ne!(rewritten, raw.as_bytes());
}

#[test]
fn fresh_read_requests_the_flag_and_reads_a_missing_status_as_not_flagged() {
    let request = String::from_utf8(
        serialize_soap_request(get_item_request(&synthetic_message_id(), FLAG_PROPERTIES))
            .expect("synthetic GetItem serializes"),
    )
    .expect("serialized EWS request is UTF-8");
    assert!(request.contains(r#"FieldURI="item:Flag""#), "{request}");
    assert!(request.contains(r#"BaseShape>IdOnly<"#), "{request}");

    let complete = String::from_utf8(GET_ITEM_FLAGGED.to_vec())
        .expect("synthetic fixture is UTF-8")
        .replace(">Flagged<", ">Complete<");
    for (name, document, expected) in [
        ("flagged", GET_ITEM_FLAGGED, FollowUpFlagStatus::Flagged),
        (
            "not flagged",
            GET_ITEM_NOT_FLAGGED,
            FollowUpFlagStatus::NotFlagged,
        ),
        (
            "no Flag element",
            GET_ITEM_ABSENT,
            FollowUpFlagStatus::NotFlagged,
        ),
        (
            "complete",
            complete.as_bytes(),
            FollowUpFlagStatus::Complete,
        ),
    ] {
        let parsed = parse_get_item_response(document).expect("synthetic GetItem parses");
        let (_, _, message) = fresh_message(parsed, &synthetic_message_id())
            .expect("synthetic GetItem confirms the requested message");
        assert_eq!(follow_up_flag_status(&message), expected, "{name}");
    }
}

#[test]
fn the_write_accepts_flagged_and_not_flagged_only() {
    assert_eq!(
        FlagWrite::from_status(FollowUpFlagStatus::Flagged),
        Ok(FlagWrite::Flagged)
    );
    assert_eq!(
        FlagWrite::from_status(FollowUpFlagStatus::NotFlagged),
        Ok(FlagWrite::NotFlagged)
    );
    assert_eq!(
        FlagWrite::from_status(FollowUpFlagStatus::Complete),
        Err(MailOperationError::UnsupportedOperation)
    );
}
