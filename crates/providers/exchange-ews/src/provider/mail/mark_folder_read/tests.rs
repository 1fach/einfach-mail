use einfach_mail_application::{
    ExchangeEwsAccountSettings, MailOperationError, MailProvider, MarkFolderReadReport,
    MarkFolderReadStatus,
};
use einfach_mail_domain::{FolderId, FolderReference, MailAction};
use ews::server_version::ServerVersionInfo;
use httpmock::MockServer;

use super::{
    confirm_mark_folder_read, mark_folder_read_in_session, mark_folder_read_response_status,
    mark_folder_read_write_status, parse_mark_folder_read_response,
    serialize_mark_folder_read_request,
};
use crate::{
    provider::mail::write_rig::{ENDPOINT_PATH, LONG_TIMEOUT, Reply, authenticated_session},
    transport::{EwsStateWriteError, Throttle},
    wire::ExchangeProductVersion,
};

const SUCCESS_RESPONSE: &[u8] =
    br#"<soap:Envelope xmlns:soap="http://schemas.xmlsoap.org/soap/envelope/">
  <soap:Header />
  <soap:Body xmlns:m="http://schemas.microsoft.com/exchange/services/2006/messages"
             xmlns:t="http://schemas.microsoft.com/exchange/services/2006/types">
    <m:MarkAllItemsAsReadResponse>
      <m:ResponseMessages>
        <m:MarkAllItemsAsReadResponseMessage ResponseClass="Success">
          <m:ResponseCode>NoError</m:ResponseCode>
        </m:MarkAllItemsAsReadResponseMessage>
      </m:ResponseMessages>
    </m:MarkAllItemsAsReadResponse>
  </soap:Body>
</soap:Envelope>"#;

const WRONG_MESSAGES_NAMESPACE_RESPONSE: &[u8] =
    br#"<soap:Envelope xmlns:soap="http://schemas.xmlsoap.org/soap/envelope/">
  <soap:Header />
  <soap:Body xmlns:m="urn:wrong-ews-namespace"
             xmlns:t="http://schemas.microsoft.com/exchange/services/2006/types">
    <m:MarkAllItemsAsReadResponse>
      <m:ResponseMessages>
        <m:MarkAllItemsAsReadResponseMessage ResponseClass="Success">
          <m:ResponseCode>NoError</m:ResponseCode>
        </m:MarkAllItemsAsReadResponseMessage>
      </m:ResponseMessages>
    </m:MarkAllItemsAsReadResponse>
  </soap:Body>
</soap:Envelope>"#;

const ERROR_RESPONSE: &[u8] =
    br#"<soap:Envelope xmlns:soap="http://schemas.xmlsoap.org/soap/envelope/">
  <soap:Header />
  <soap:Body xmlns:m="http://schemas.microsoft.com/exchange/services/2006/messages"
             xmlns:t="http://schemas.microsoft.com/exchange/services/2006/types">
    <m:MarkAllItemsAsReadResponse>
      <m:ResponseMessages>
        <m:MarkAllItemsAsReadResponseMessage ResponseClass="Error">
          <m:MessageText>Synthetic server text</m:MessageText>
          <m:ResponseCode>ErrorItemNotFound</m:ResponseCode>
        </m:MarkAllItemsAsReadResponseMessage>
      </m:ResponseMessages>
    </m:MarkAllItemsAsReadResponse>
  </soap:Body>
</soap:Envelope>"#;

fn synthetic_folder_id() -> FolderId {
    FolderId::try_from("folder-a".to_owned()).expect("synthetic folder ID is valid")
}

fn expected_request() -> String {
    [
        r#"<?xml version="1.0" encoding="utf-8"?>"#,
        r#"<soap:Envelope xmlns:soap="http://schemas.xmlsoap.org/soap/envelope/" "#,
        r#"xmlns:t="http://schemas.microsoft.com/exchange/services/2006/types">"#,
        r#"<soap:Header><t:RequestServerVersion Version="Exchange2013_SP1"/></soap:Header>"#,
        r#"<soap:Body><MarkAllItemsAsRead xmlns="http://schemas.microsoft.com/exchange/services/2006/messages">"#,
        r#"<ReadFlag>true</ReadFlag><SuppressReadReceipts>true</SuppressReadReceipts>"#,
        r#"<FolderIds><t:FolderId Id="folder-a"/></FolderIds>"#,
        r#"</MarkAllItemsAsRead></soap:Body></soap:Envelope>"#,
    ]
    .concat()
}

fn mutated(document: &[u8], needle: &str, replacement: &str) -> Vec<u8> {
    let document = String::from_utf8(document.to_vec()).expect("synthetic SOAP is UTF-8");
    assert!(
        document.contains(needle),
        "synthetic SOAP contains {needle}"
    );
    document.replace(needle, replacement).into_bytes()
}

fn assert_uncertain(document: &[u8], case: &str) {
    assert_eq!(
        mark_folder_read_response_status(document),
        MarkFolderReadStatus::Uncertain,
        "{case}"
    );
}

fn assert_uncertain_class_and_code_shapes() {
    let warning = mutated(
        SUCCESS_RESPONSE,
        "ResponseClass=\"Success\"",
        "ResponseClass=\"Warning\"",
    );
    let success_with_error_code = mutated(SUCCESS_RESPONSE, "NoError", "ErrorItemNotFound");
    let error_with_no_error = mutated(ERROR_RESPONSE, "ErrorItemNotFound", "NoError");
    for (case, document) in [
        ("warning", warning),
        ("success with an error code", success_with_error_code),
        ("error with NoError", error_with_no_error),
    ] {
        assert_uncertain(&document, case);
    }
}

fn assert_uncertain_response_shapes() {
    assert_wrong_namespace_responses_are_uncertain();
    assert_missing_code_is_uncertain();
    assert_missing_and_extra_responses_are_uncertain();
    assert_malformed_response_is_uncertain();
}

fn assert_wrong_namespace_responses_are_uncertain() {
    assert_uncertain(
        WRONG_MESSAGES_NAMESPACE_RESPONSE,
        "wrong EWS messages namespace",
    );
    let wrong_body_namespace = mutated(
        SUCCESS_RESPONSE,
        "<soap:Body xmlns:m=",
        "<soap:Body xmlns:soap=\"urn:wrong-soap-namespace\" xmlns:m=",
    );
    assert_uncertain(&wrong_body_namespace, "wrong SOAP Body namespace");

    for element_name in [
        "MarkAllItemsAsReadResponse",
        "ResponseMessages",
        "MarkAllItemsAsReadResponseMessage",
        "ResponseCode",
    ] {
        let wrong_namespace = with_wrong_ews_element_namespace(SUCCESS_RESPONSE, element_name);
        assert_uncertain(&wrong_namespace, element_name);
    }
}

fn with_wrong_ews_element_namespace(document: &[u8], element_name: &str) -> Vec<u8> {
    let opening = format!("<m:{element_name}");
    let wrong_opening = format!("<x:{element_name} xmlns:x=\"urn:wrong-ews-namespace\"");
    let document = mutated(document, &opening, &wrong_opening);
    let closing = format!("</m:{element_name}>");
    let wrong_closing = format!("</x:{element_name}>");
    mutated(&document, &closing, &wrong_closing)
}

fn assert_missing_code_is_uncertain() {
    let missing_code = mutated(
        SUCCESS_RESPONSE,
        "<m:ResponseCode>NoError</m:ResponseCode>",
        "",
    );
    assert_uncertain(&missing_code, "missing response code");
}

fn assert_missing_and_extra_responses_are_uncertain() {
    let missing_response = mutated(
        SUCCESS_RESPONSE,
        "\n      <m:ResponseMessages>\n        <m:MarkAllItemsAsReadResponseMessage ResponseClass=\"Success\">\n          <m:ResponseCode>NoError</m:ResponseCode>\n        </m:MarkAllItemsAsReadResponseMessage>\n      </m:ResponseMessages>",
        "\n      <m:ResponseMessages />",
    );
    let extra_response = mutated(
        SUCCESS_RESPONSE,
        "</m:ResponseMessages>",
        "<m:MarkAllItemsAsReadResponseMessage ResponseClass=\"Success\"><m:ResponseCode>NoError</m:ResponseCode></m:MarkAllItemsAsReadResponseMessage></m:ResponseMessages>",
    );
    assert_uncertain(&missing_response, "missing response");
    assert_uncertain(&extra_response, "extra response");
}

fn assert_malformed_response_is_uncertain() {
    assert_uncertain(b"<malformed", "malformed XML");
}

fn assert_raw_response_count_mismatch_is_uncertain() {
    let mut mismatched = parse_mark_folder_read_response(SUCCESS_RESPONSE)
        .expect("synthetic success response parses");
    mismatched.response_codes.clear();
    assert_eq!(
        confirm_mark_folder_read(mismatched),
        MarkFolderReadStatus::Uncertain,
        "typed and raw response counts must agree"
    );
}

fn assert_dispatched_write_outcomes() {
    assert_eq!(
        mark_folder_read_write_status(Err(EwsStateWriteError::OutcomeUnknown)),
        Ok(MarkFolderReadStatus::Uncertain),
        "post-dispatch transport loss is uncertain"
    );
    assert_eq!(
        mark_folder_read_write_status(Err(EwsStateWriteError::Throttled(Throttle::unadvised()))),
        Ok(MarkFolderReadStatus::Failed),
        "a throttled absolute state write is a known failure"
    );
}

#[test]
fn ews_folder_read_serializes_one_receipt_suppressed_folder_request() {
    let request = serialize_mark_folder_read_request(&synthetic_folder_id())
        .expect("synthetic MarkAllItemsAsRead request serializes");
    assert_eq!(
        String::from_utf8(request).expect("serialized SOAP is UTF-8"),
        expected_request()
    );
}

#[tokio::test]
async fn ews_folder_read_gate_off_sends_no_soap() {
    let server = MockServer::start_async().await;
    let mut session = authenticated_session(&server, LONG_TIMEOUT).await;
    let settings = ExchangeEwsAccountSettings::new(
        server.url(ENDPOINT_PATH),
        "ada@example.test".to_owned(),
        "EXAMPLE\\ada".to_owned(),
    );
    let version = ExchangeProductVersion::from_server_version_info(&ServerVersionInfo {
        major_version: Some("15".to_owned()),
        minor_version: Some("0".to_owned()),
        major_build_number: Some("847".to_owned()),
        minor_build_number: Some("32".to_owned()),
        version: Some("Exchange2013_SP1".to_owned()),
    })
    .expect("synthetic Exchange product version parses");
    session.profile = crate::provider::session::profile_for(&settings, Some(version))
        .expect("synthetic EWS profile at the minimum build is valid");
    assert!(
        session
            .profile
            .capabilities()
            .mail()
            .supports(MailAction::Move),
        "the minimum build advertises Move"
    );
    assert!(
        !session
            .profile
            .capabilities()
            .mail()
            .supports(MailAction::MarkFolderRead),
        "the minimum build keeps MarkFolderRead off"
    );
    let folder = FolderReference::new(session.profile.id().clone(), synthetic_folder_id());
    let provider =
        crate::provider::ExchangeEwsProvider::new(crate::provider::tests::EmptySettingsStore);
    *provider.session.write().await = Some(std::sync::Arc::new(session));
    let write_request = server
        .mock_async(|when, then| {
            when.method("POST")
                .path(ENDPOINT_PATH)
                .body_includes("MarkAllItemsAsRead");
            Reply::ok(SUCCESS_RESPONSE).respond(then);
        })
        .await;

    let result = provider.mark_folder_read(&folder).await;

    write_request.assert_calls_async(0).await;
    assert_eq!(result, Err(MailOperationError::UnsupportedOperation));
}

#[tokio::test]
async fn ews_folder_read_sends_one_exact_write_request() {
    let server = MockServer::start_async().await;
    let session = authenticated_session(&server, LONG_TIMEOUT).await;
    let write_request = server
        .mock_async(|when, then| {
            when.method("POST")
                .path(ENDPOINT_PATH)
                .body(expected_request());
            Reply::ok(SUCCESS_RESPONSE).respond(then);
        })
        .await;

    let result = mark_folder_read_in_session(&session, &synthetic_folder_id()).await;

    assert!(matches!(
        result,
        Ok(MarkFolderReadReport::FolderLevel(
            MarkFolderReadStatus::Confirmed
        ))
    ));
    write_request.assert_calls_async(1).await;
}

#[test]
fn ews_folder_read_requires_one_matching_typed_and_raw_response() {
    assert_eq!(
        mark_folder_read_response_status(SUCCESS_RESPONSE),
        MarkFolderReadStatus::Confirmed
    );
    assert_eq!(
        mark_folder_read_response_status(ERROR_RESPONSE),
        MarkFolderReadStatus::Failed
    );
    let changed_server_text = mutated(ERROR_RESPONSE, "Synthetic server text", "Other server text");
    assert_eq!(
        mark_folder_read_response_status(&changed_server_text),
        MarkFolderReadStatus::Failed,
        "server text does not change the classified result"
    );
    assert_uncertain_class_and_code_shapes();
    assert_uncertain_response_shapes();
    assert_raw_response_count_mismatch_is_uncertain();
    assert_dispatched_write_outcomes();
}
