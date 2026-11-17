use einfach_mail_domain::{FolderId, MessageId};
use ews::{ItemId, Message, response::ResponseCode};

use super::{
    MOVE_PROPERTIES, MoveConfirmationError, MoveItemSoapResponseMessage, MoveRefusal,
    ParsedMoveItemResponse, confirm_move, parse_move_item_response, receipt_safe_to_move,
    serialize_move_item_request,
};
use crate::{
    provider::read_state::{
        CurrentEwsItemVersion, fresh_message, get_item_request, parse_get_item_response,
    },
    transport::{EwsSoapResponse, serialize_soap_request},
};

mod sequence;

const RECEIPT_READ_REQUESTED: &[u8] =
    include_bytes!("../../../fixtures/get-item-receipt-read-requested.xml");
const RECEIPT_READ_NO_VALUE: &[u8] =
    include_bytes!("../../../fixtures/get-item-receipt-read-no-value.xml");
const RECEIPT_UNREAD_NOT_REQUESTED: &[u8] =
    include_bytes!("../../../fixtures/get-item-receipt-unread-not-requested.xml");
const RECEIPT_UNREAD_REQUESTED: &[u8] =
    include_bytes!("../../../fixtures/get-item-receipt-unread-requested.xml");
const RECEIPT_UNREAD_NO_VALUE: &[u8] =
    include_bytes!("../../../fixtures/get-item-receipt-unread-no-value.xml");
const RECEIPT_NO_READ_STATE: &[u8] =
    include_bytes!("../../../fixtures/get-item-receipt-no-read-state.xml");
const GET_ITEM_MEETING_REQUEST: &[u8] =
    include_bytes!("../../../fixtures/get-item-meeting-request.xml");
const GET_ITEM_MEETING_RESPONSE: &[u8] =
    include_bytes!("../../../fixtures/get-item-meeting-response.xml");
const GET_ITEM_MEETING_CANCELLATION: &[u8] =
    include_bytes!("../../../fixtures/get-item-meeting-cancellation.xml");
const MOVE_SUCCESS: &[u8] = include_bytes!("../../../fixtures/move-item-success.xml");
const MOVE_REJECTED: &[u8] = include_bytes!("../../../fixtures/move-item-rejected.xml");
const MOVE_STALE_CHANGE_KEY: &[u8] =
    include_bytes!("../../../fixtures/move-item-stale-change-key.xml");
const MOVE_WARNING: &[u8] = include_bytes!("../../../fixtures/move-item-warning.xml");
const MOVE_SUCCESS_WITHOUT_ID: &[u8] =
    include_bytes!("../../../fixtures/move-item-success-without-id.xml");
const MOVE_TWO_ITEMS: &[u8] = include_bytes!("../../../fixtures/move-item-two-items.xml");
const MOVE_TWO_MESSAGES: &[u8] = include_bytes!("../../../fixtures/move-item-two-messages.xml");
const MOVE_INCOMPLETE: &[u8] = include_bytes!("../../../fixtures/move-item-incomplete.xml");
const MOVE_MALFORMED: &[u8] = include_bytes!("../../../fixtures/move-item-malformed.xml");

const SYNTHETIC_ID: &str = "synthetic-message-id";
const SYNTHETIC_CHANGE_KEY: &str = "synthetic-change-key";
const SYNTHETIC_DESTINATION: &str = "synthetic-destination-folder";
const MOVED_ID: &str = "synthetic-moved-message-id";

fn synthetic_message_id() -> MessageId {
    MessageId::try_from(SYNTHETIC_ID.to_owned()).expect("synthetic message ID is valid")
}

fn synthetic_destination() -> FolderId {
    FolderId::try_from(SYNTHETIC_DESTINATION.to_owned()).expect("synthetic folder ID is valid")
}

fn synthetic_version() -> CurrentEwsItemVersion {
    CurrentEwsItemVersion::from_message(
        &Message {
            item_id: Some(ItemId {
                id: SYNTHETIC_ID.to_owned(),
                change_key: Some(SYNTHETIC_CHANGE_KEY.to_owned()),
            }),
            ..Message::default()
        },
        &synthetic_message_id(),
    )
    .expect("synthetic item version is valid")
}

pub(super) fn mutated(document: &[u8], from: &str, to: &str) -> Vec<u8> {
    let document = String::from_utf8(document.to_vec()).expect("synthetic fixture is UTF-8");
    assert!(document.contains(from), "{from}");
    document.replace(from, to).into_bytes()
}

/// The exact `GetItem` that precedes a move of the synthetic message.
pub(super) fn expected_fresh_read() -> String {
    [
        r#"<?xml version="1.0" encoding="utf-8"?>"#,
        r#"<soap:Envelope xmlns:soap="http://schemas.xmlsoap.org/soap/envelope/" "#,
        r#"xmlns:t="http://schemas.microsoft.com/exchange/services/2006/types">"#,
        r#"<soap:Header><t:RequestServerVersion Version="Exchange2013_SP1"/></soap:Header>"#,
        r#"<soap:Body><GetItem xmlns="http://schemas.microsoft.com/exchange/services/2006/messages">"#,
        r#"<ItemShape><t:BaseShape>IdOnly</t:BaseShape>"#,
        r#"<t:IncludeMimeContent>false</t:IncludeMimeContent>"#,
        r#"<t:AdditionalProperties><t:FieldURI FieldURI="message:IsRead"/>"#,
        r#"<t:FieldURI FieldURI="message:IsReadReceiptRequested"/></t:AdditionalProperties>"#,
        r#"</ItemShape><ItemIds><t:ItemId Id="synthetic-message-id"/></ItemIds>"#,
        r#"</GetItem></soap:Body></soap:Envelope>"#,
    ]
    .concat()
}

/// The exact `MoveItem` of the synthetic message at its fresh change key.
pub(super) fn expected_move() -> String {
    [
        r#"<?xml version="1.0" encoding="utf-8"?>"#,
        r#"<soap:Envelope xmlns:soap="http://schemas.xmlsoap.org/soap/envelope/" "#,
        r#"xmlns:t="http://schemas.microsoft.com/exchange/services/2006/types">"#,
        r#"<soap:Header><t:RequestServerVersion Version="Exchange2013_SP1"/></soap:Header>"#,
        r#"<soap:Body><MoveItem xmlns="http://schemas.microsoft.com/exchange/services/2006/messages">"#,
        r#"<ToFolderId><t:FolderId Id="synthetic-destination-folder"/></ToFolderId>"#,
        r#"<ItemIds><t:ItemId Id="synthetic-message-id" ChangeKey="synthetic-change-key"/></ItemIds>"#,
        r#"<ReturnNewItemIds>true</ReturnNewItemIds>"#,
        r#"</MoveItem></soap:Body></soap:Envelope>"#,
    ]
    .concat()
}

fn classify(document: &[u8]) -> Result<MessageId, MoveConfirmationError> {
    confirm_move(parse_move_item_response(document).expect("synthetic MoveItem response parses"))
}

fn moved_id() -> MessageId {
    MessageId::try_from(MOVED_ID.to_owned()).expect("synthetic moved ID is valid")
}

#[test]
fn serializes_one_move_with_the_fresh_change_key_and_new_ids_requested() {
    let document = String::from_utf8(
        serialize_move_item_request(&synthetic_version(), &synthetic_destination())
            .expect("synthetic MoveItem serializes"),
    )
    .expect("serialized EWS request is UTF-8");

    assert_eq!(document, expected_move());
    assert_eq!(document.matches("<t:ItemId ").count(), 1);
}

#[test]
fn fresh_read_requests_read_state_and_the_receipt_request() {
    let document = String::from_utf8(
        serialize_soap_request(get_item_request(&synthetic_message_id(), MOVE_PROPERTIES))
            .expect("synthetic GetItem serializes"),
    )
    .expect("serialized EWS request is UTF-8");

    assert_eq!(document, expected_fresh_read());
}

#[test]
fn receipt_rule_allows_and_refuses_each_combination() {
    let read_not_requested = mutated(
        RECEIPT_READ_REQUESTED,
        "<t:IsReadReceiptRequested>true<",
        "<t:IsReadReceiptRequested>false<",
    );
    let cases: [(&str, &[u8], Result<(), MoveRefusal>); 7] = [
        ("read, receipt requested", RECEIPT_READ_REQUESTED, Ok(())),
        ("read, no receipt requested", &read_not_requested, Ok(())),
        ("read, no receipt value", RECEIPT_READ_NO_VALUE, Ok(())),
        (
            "unread, no receipt requested",
            RECEIPT_UNREAD_NOT_REQUESTED,
            Ok(()),
        ),
        (
            "unread, receipt requested",
            RECEIPT_UNREAD_REQUESTED,
            Err(MoveRefusal::ReadReceiptRisk),
        ),
        (
            "unread, no receipt value",
            RECEIPT_UNREAD_NO_VALUE,
            Err(MoveRefusal::ReadReceiptRisk),
        ),
        (
            "no read state",
            RECEIPT_NO_READ_STATE,
            Err(MoveRefusal::ReadStateMissing),
        ),
    ];
    for (name, document, expected) in cases {
        let parsed = parse_get_item_response(document).expect("synthetic GetItem parses");
        let (_, _, message) = fresh_message(parsed, &synthetic_message_id())
            .expect("synthetic GetItem confirms the requested message");

        assert_eq!(receipt_safe_to_move(&message), expected, "{name}");
    }
}

#[test]
fn confirms_only_one_message_with_one_item_and_a_usable_id() {
    assert_eq!(classify(MOVE_SUCCESS), Ok(moved_id()));

    let same_id = mutated(MOVE_SUCCESS, MOVED_ID, SYNTHETIC_ID);
    assert_eq!(classify(&same_id), Ok(synthetic_message_id()));

    let without_change_key = mutated(
        MOVE_SUCCESS,
        r#" ChangeKey="synthetic-moved-change-key""#,
        "",
    );
    assert_eq!(classify(&without_change_key), Ok(moved_id()));
}

#[test]
fn a_success_without_a_usable_id_is_unknown() {
    let empty_id = mutated(MOVE_SUCCESS, MOVED_ID, "");
    let no_item = mutated(
        MOVE_SUCCESS_WITHOUT_ID,
        "<m:Items>\n            <t:Message />\n          </m:Items>",
        "<m:Items />",
    );
    for (name, document) in [
        ("missing ItemId", MOVE_SUCCESS_WITHOUT_ID.to_vec()),
        ("empty ID", empty_id),
        ("no item", no_item),
    ] {
        assert_eq!(
            classify(&document),
            Err(MoveConfirmationError::Unknown),
            "{name}"
        );
    }
}

#[test]
fn a_warning_an_extra_message_an_extra_item_or_a_count_mismatch_is_unknown() {
    let meeting_request = mutated(
        &mutated(MOVE_SUCCESS, "<t:Message>", "<t:MeetingRequest>"),
        "</t:Message>",
        "</t:MeetingRequest>",
    );
    let error_with_item = mutated(
        MOVE_REJECTED,
        "<m:Items />",
        r#"<m:Items><t:Message><t:ItemId Id="synthetic-moved-message-id" /></t:Message></m:Items>"#,
    );
    let error_with_no_error_code = mutated(MOVE_REJECTED, ">ErrorItemNotFound<", ">NoError<");
    let success_with_error_code = mutated(MOVE_SUCCESS, ">NoError<", ">ErrorItemNotFound<");
    for (name, document) in [
        ("warning", MOVE_WARNING.to_vec()),
        ("two messages", MOVE_TWO_MESSAGES.to_vec()),
        ("two items", MOVE_TWO_ITEMS.to_vec()),
        ("an item that is not a Message", meeting_request),
        ("an error that carries an item", error_with_item),
        ("an error with NoError", error_with_no_error_code),
        ("a success with an error code", success_with_error_code),
    ] {
        assert_eq!(
            classify(&document),
            Err(MoveConfirmationError::Unknown),
            "{name}"
        );
    }

    let one_typed_message_and_no_code = ParsedMoveItemResponse {
        response: parse_move_item_response(MOVE_SUCCESS)
            .expect("synthetic MoveItem response parses")
            .response,
        response_messages: Vec::new(),
    };
    assert_eq!(
        confirm_move(one_typed_message_and_no_code),
        Err(MoveConfirmationError::Unknown)
    );
    let one_code_and_no_typed_message = ParsedMoveItemResponse {
        response: EwsSoapResponse {
            messages: Vec::new(),
            server_version: None,
        },
        response_messages: vec![MoveItemSoapResponseMessage {
            response_code: Some(ResponseCode::ErrorItemNotFound),
            items: None,
        }],
    };
    assert_eq!(
        confirm_move(one_code_and_no_typed_message),
        Err(MoveConfirmationError::Unknown)
    );
}

#[test]
fn one_error_message_with_a_matching_code_is_rejected() {
    assert_eq!(
        classify(MOVE_REJECTED),
        Err(MoveConfirmationError::Rejected(
            ResponseCode::ErrorItemNotFound
        ))
    );
    assert_eq!(
        classify(MOVE_STALE_CHANGE_KEY),
        Err(MoveConfirmationError::Rejected(
            ResponseCode::ErrorStaleObject
        ))
    );
    let without_items = mutated(MOVE_REJECTED, "\n          <m:Items />", "");
    assert_eq!(
        classify(&without_items),
        Err(MoveConfirmationError::Rejected(
            ResponseCode::ErrorItemNotFound
        ))
    );
}

#[test]
fn malformed_and_incomplete_move_responses_are_unknown() {
    for (name, document) in [
        ("malformed", MOVE_MALFORMED),
        ("incomplete", MOVE_INCOMPLETE),
        ("not SOAP", b"<not-soap".as_slice()),
    ] {
        assert!(parse_move_item_response(document).is_err(), "{name}");
    }
}
