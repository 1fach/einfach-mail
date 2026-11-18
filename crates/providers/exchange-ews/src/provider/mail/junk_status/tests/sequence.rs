use std::{
    sync::{Arc, Mutex},
    time::Duration,
};

use einfach_mail_application::{ExchangeEwsAccountSettings, MailOperationError, MailProvider};
use einfach_mail_domain::{
    AccountCapabilities, AccountId, AccountProfile, CalendarCapabilities, FolderId,
    FolderReference, JunkStatus, MailAction, MailCapabilities, MessageId,
};
use httpmock::{Mock, MockServer};

use crate::provider::{
    ExchangeEwsProvider,
    mail::write_rig::{ENDPOINT_PATH, Reply, authenticated_session},
    session::{EwsSession, profile_for},
    tests::EmptySettingsStore,
};

const READ_REPLY: &[u8] = include_bytes!("../../../../fixtures/get-item-receipt-read-no-value.xml");
const READ_RECEIPT_REQUESTED: &[u8] =
    include_bytes!("../../../../fixtures/get-item-receipt-read-requested.xml");
const UNREAD_RECEIPT_NOT_REQUESTED: &[u8] =
    include_bytes!("../../../../fixtures/get-item-receipt-unread-not-requested.xml");
const UNREAD_RECEIPT_REQUESTED: &[u8] =
    include_bytes!("../../../../fixtures/get-item-receipt-unread-requested.xml");
const UNREAD_RECEIPT_MISSING: &[u8] =
    include_bytes!("../../../../fixtures/get-item-receipt-unread-no-value.xml");
const READ_STATE_MISSING: &[u8] =
    include_bytes!("../../../../fixtures/get-item-receipt-no-read-state.xml");
const SUCCESS_REPLY: &[u8] =
    br#"<soap:Envelope xmlns:soap="http://schemas.xmlsoap.org/soap/envelope/">
  <soap:Header/>
  <soap:Body xmlns:m="http://schemas.microsoft.com/exchange/services/2006/messages"
             xmlns:t="http://schemas.microsoft.com/exchange/services/2006/types">
    <m:MarkAsJunkResponse>
      <m:ResponseMessages>
        <m:MarkAsJunkResponseMessage ResponseClass="Success">
          <m:ResponseCode>NoError</m:ResponseCode>
          <m:MovedItemId Id="synthetic-moved-message-id" ChangeKey="synthetic-moved-change-key"/>
        </m:MarkAsJunkResponseMessage>
      </m:ResponseMessages>
    </m:MarkAsJunkResponse>
  </soap:Body>
</soap:Envelope>"#;

const SYNTHETIC_ID: &str = "synthetic-message-id";
const SYNTHETIC_MOVED_ID: &str = "synthetic-moved-message-id";

struct JunkStatusRig {
    server: MockServer,
    requests: Arc<Mutex<Vec<(&'static str, String)>>>,
}

struct JunkStatusMocks<'a> {
    read: Mock<'a>,
    write: Mock<'a>,
}

impl JunkStatusMocks<'_> {
    async fn assert_calls(&self, read: usize, write: usize) {
        self.read.assert_calls_async(read).await;
        self.write.assert_calls_async(write).await;
    }
}

impl JunkStatusRig {
    async fn start() -> Self {
        Self {
            server: MockServer::start_async().await,
            requests: Arc::new(Mutex::new(Vec::new())),
        }
    }

    async fn mock_junk_status(
        &self,
        read_reply: &Reply,
        write_reply: &Reply,
    ) -> JunkStatusMocks<'_> {
        let read_log = Arc::clone(&self.requests);
        let write_log = Arc::clone(&self.requests);
        let read = self
            .server
            .mock_async(|when, then| {
                when.method("POST")
                    .path(ENDPOINT_PATH)
                    .header_missing("Authorization")
                    .body_includes("<GetItem ")
                    .is_true(move |request| {
                        record(&read_log, "GetItem", request.body_string());
                        true
                    });
                read_reply.respond(then);
            })
            .await;
        let write = self
            .server
            .mock_async(|when, then| {
                when.method("POST")
                    .path(ENDPOINT_PATH)
                    .header_missing("Authorization")
                    .body_includes("<MarkAsJunk ")
                    .is_true(move |request| {
                        record(&write_log, "MarkAsJunk", request.body_string());
                        true
                    });
                write_reply.respond(then);
            })
            .await;
        JunkStatusMocks { read, write }
    }

    fn operations(&self) -> Vec<&'static str> {
        self.log()
            .into_iter()
            .map(|(operation, _)| operation)
            .collect()
    }

    fn bodies(&self, operation: &str) -> Vec<String> {
        self.log()
            .into_iter()
            .filter(|(logged, _)| *logged == operation)
            .map(|(_, body)| body)
            .collect()
    }

    fn log(&self) -> Vec<(&'static str, String)> {
        self.requests
            .lock()
            .expect("synthetic request log mutex is not poisoned")
            .clone()
    }
}

fn record(log: &Mutex<Vec<(&'static str, String)>>, operation: &'static str, body: String) {
    log.lock()
        .expect("synthetic request log mutex is not poisoned")
        .push((operation, body));
}

fn synthetic_message_id() -> MessageId {
    MessageId::try_from(SYNTHETIC_ID.to_owned()).expect("synthetic message ID is valid")
}

fn synthetic_destination_id() -> FolderId {
    FolderId::try_from("synthetic-destination-folder".to_owned())
        .expect("synthetic destination folder ID is valid")
}

fn synthetic_moved_id() -> MessageId {
    MessageId::try_from(SYNTHETIC_MOVED_ID.to_owned()).expect("synthetic moved message ID is valid")
}

#[test]
fn parses_one_confirmed_moved_item_id() {
    let parsed = super::super::parse_mark_as_junk_response(SUCCESS_REPLY)
        .expect("synthetic MarkAsJunk response parses");

    assert_eq!(
        super::super::confirm_mark_as_junk(parsed),
        Ok(synthetic_moved_id())
    );
}

fn expected_fresh_read() -> String {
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

fn expected_mark_as_junk(is_junk: bool) -> String {
    [
        r#"<?xml version="1.0" encoding="utf-8"?>"#,
        r#"<soap:Envelope xmlns:soap="http://schemas.xmlsoap.org/soap/envelope/" "#,
        r#"xmlns:t="http://schemas.microsoft.com/exchange/services/2006/types">"#,
        r#"<soap:Header><t:RequestServerVersion Version="Exchange2013_SP1"/></soap:Header>"#,
        r#"<soap:Body><MarkAsJunk xmlns="http://schemas.microsoft.com/exchange/services/2006/messages" "#,
        &format!("IsJunk=\"{is_junk}\" MoveItem=\"true\">").to_owned(),
        r#"<ItemIds><t:ItemId Id="synthetic-message-id" ChangeKey="synthetic-change-key"/></ItemIds>"#,
        r#"</MarkAsJunk></soap:Body></soap:Envelope>"#,
    ]
    .concat()
}

fn response_message(class: &str, code: &str, moved_ids: &[&str]) -> String {
    let message_text = if class == "Error" {
        "<m:MessageText/>"
    } else {
        ""
    };
    let moved_item_ids = moved_ids
        .iter()
        .map(|id| format!("<m:MovedItemId Id=\"{id}\" ChangeKey=\"synthetic-moved-change-key\"/>"))
        .collect::<String>();
    format!(
        "<m:MarkAsJunkResponseMessage ResponseClass=\"{class}\">{message_text}<m:ResponseCode>{code}</m:ResponseCode>{moved_item_ids}</m:MarkAsJunkResponseMessage>"
    )
}

fn response_with_messages(messages: &str) -> Vec<u8> {
    format!(
        "<soap:Envelope xmlns:soap=\"http://schemas.xmlsoap.org/soap/envelope/\"><soap:Header/><soap:Body xmlns:m=\"http://schemas.microsoft.com/exchange/services/2006/messages\" xmlns:t=\"http://schemas.microsoft.com/exchange/services/2006/types\"><m:MarkAsJunkResponse><m:ResponseMessages>{messages}</m:ResponseMessages></m:MarkAsJunkResponse></soap:Body></soap:Envelope>"
    )
    .into_bytes()
}

async fn provider_with_junk_capability(
    rig: &JunkStatusRig,
    actions: &[MailAction],
) -> (ExchangeEwsProvider<EmptySettingsStore>, AccountId) {
    let session = authenticated_session(&rig.server, Duration::from_secs(2)).await;
    let account_id = session.profile.id().clone();
    let profile = AccountProfile::try_new(
        account_id.clone(),
        Some("Synthetic EWS account".to_owned()),
        None,
        None,
        AccountCapabilities::new(
            MailCapabilities::from_actions(actions.iter().copied()),
            CalendarCapabilities::view_only(),
        ),
    )
    .expect("synthetic EWS profile is valid");
    let provider = ExchangeEwsProvider::new(EmptySettingsStore);
    *provider.session.write().await = Some(Arc::new(EwsSession {
        profile,
        transport: session.transport,
    }));
    (provider, account_id)
}

async fn set_junk_status(
    provider: &ExchangeEwsProvider<EmptySettingsStore>,
    account_id: &AccountId,
    status: JunkStatus,
) -> Result<MessageId, MailOperationError> {
    let source_folder = FolderReference::new(
        account_id.clone(),
        FolderId::try_from("synthetic-source-folder".to_owned())
            .expect("synthetic source folder ID is valid"),
    );
    provider
        .set_junk_status(
            &source_folder,
            &synthetic_message_id(),
            status,
            &synthetic_destination_id(),
        )
        .await
}

async fn run_junk_status(
    read_reply: &Reply,
    write_reply: &Reply,
    status: JunkStatus,
    actions: &[MailAction],
) -> (
    Result<MessageId, MailOperationError>,
    Vec<&'static str>,
    Vec<String>,
    Vec<String>,
) {
    let rig = JunkStatusRig::start().await;
    let (provider, account_id) = provider_with_junk_capability(&rig, actions).await;
    let mocks = rig.mock_junk_status(read_reply, write_reply).await;
    let result = set_junk_status(&provider, &account_id, status).await;
    let calls = (
        rig.operations(),
        rig.bodies("GetItem"),
        rig.bodies("MarkAsJunk"),
    );
    mocks.assert_calls(calls.1.len(), calls.2.len()).await;
    (result, calls.0, calls.1, calls.2)
}

#[tokio::test]
async fn ews_mark_as_junk_request_moves_item_and_returns_moved_id() {
    let rig = JunkStatusRig::start().await;
    let (provider, account_id) =
        provider_with_junk_capability(&rig, &[MailAction::SetJunkStatus]).await;
    let mocks = rig
        .mock_junk_status(&Reply::ok(READ_REPLY), &Reply::ok(SUCCESS_REPLY))
        .await;

    let result = set_junk_status(&provider, &account_id, JunkStatus::Junk).await;

    assert_eq!(result, Ok(synthetic_moved_id()));
    mocks.assert_calls(1, 1).await;
    assert_eq!(rig.operations(), ["GetItem", "MarkAsJunk"]);
    assert_eq!(rig.bodies("GetItem"), [expected_fresh_read()]);
    assert_eq!(rig.bodies("MarkAsJunk"), [expected_mark_as_junk(true)]);
}

#[tokio::test]
async fn ews_mark_as_not_junk_request_moves_item_and_returns_moved_id() {
    let rig = JunkStatusRig::start().await;
    let (provider, account_id) =
        provider_with_junk_capability(&rig, &[MailAction::SetJunkStatus]).await;
    let mocks = rig
        .mock_junk_status(&Reply::ok(READ_REPLY), &Reply::ok(SUCCESS_REPLY))
        .await;

    let result = set_junk_status(&provider, &account_id, JunkStatus::NotJunk).await;

    assert_eq!(result, Ok(synthetic_moved_id()));
    mocks.assert_calls(1, 1).await;
    assert_eq!(rig.operations(), ["GetItem", "MarkAsJunk"]);
    assert_eq!(rig.bodies("GetItem"), [expected_fresh_read()]);
    assert_eq!(rig.bodies("MarkAsJunk"), [expected_mark_as_junk(false)]);
}

#[tokio::test]
async fn ews_mark_as_junk_refuses_unread_receipt_risk_before_write() {
    for (name, read_reply) in [
        ("receipt requested", UNREAD_RECEIPT_REQUESTED),
        ("receipt value missing", UNREAD_RECEIPT_MISSING),
    ] {
        let (result, operations, read_requests, write_requests) = run_junk_status(
            &Reply::ok(read_reply),
            &Reply::ok(SUCCESS_REPLY),
            JunkStatus::Junk,
            &[MailAction::SetJunkStatus],
        )
        .await;

        assert_eq!(result, Err(MailOperationError::ReadReceiptRisk), "{name}");
        assert_eq!(operations, ["GetItem"], "{name}");
        assert_eq!(read_requests, [expected_fresh_read()], "{name}");
        assert!(write_requests.is_empty(), "{name}");
    }
}

#[tokio::test]
async fn ews_mark_as_junk_rejects_missing_read_state_before_write() {
    let malformed_read_state = String::from_utf8(READ_REPLY.to_vec())
        .expect("synthetic GetItem fixture is UTF-8")
        .replace(
            "<t:IsRead>true</t:IsRead>",
            "<t:IsRead>malformed</t:IsRead>",
        )
        .into_bytes();
    for (name, read_reply) in [
        ("missing", READ_STATE_MISSING),
        ("malformed", malformed_read_state.as_slice()),
    ] {
        let (result, operations, read_requests, write_requests) = run_junk_status(
            &Reply::ok(read_reply),
            &Reply::ok(SUCCESS_REPLY),
            JunkStatus::Junk,
            &[MailAction::SetJunkStatus],
        )
        .await;

        assert_eq!(result, Err(MailOperationError::InvalidResponse), "{name}");
        assert_eq!(operations, ["GetItem"], "{name}");
        assert_eq!(read_requests, [expected_fresh_read()], "{name}");
        assert!(write_requests.is_empty(), "{name}");
    }
}

#[tokio::test]
async fn ews_mark_as_junk_allows_safe_receipt_states() {
    let read_receipt_not_requested = String::from_utf8(READ_RECEIPT_REQUESTED.to_vec())
        .expect("synthetic GetItem fixture is UTF-8")
        .replace(
            "<t:IsReadReceiptRequested>true</t:IsReadReceiptRequested>",
            "<t:IsReadReceiptRequested>false</t:IsReadReceiptRequested>",
        )
        .into_bytes();
    for (name, read_reply) in [
        ("read, receipt absent", READ_REPLY),
        ("read, receipt true", READ_RECEIPT_REQUESTED),
        ("read, receipt false", read_receipt_not_requested.as_slice()),
        ("unread, receipt false", UNREAD_RECEIPT_NOT_REQUESTED),
    ] {
        let (result, operations, read_requests, write_requests) = run_junk_status(
            &Reply::ok(read_reply),
            &Reply::ok(SUCCESS_REPLY),
            JunkStatus::Junk,
            &[MailAction::SetJunkStatus],
        )
        .await;

        assert_eq!(result, Ok(synthetic_moved_id()), "{name}");
        assert_eq!(operations, ["GetItem", "MarkAsJunk"], "{name}");
        assert_eq!(read_requests, [expected_fresh_read()], "{name}");
        assert_eq!(write_requests, [expected_mark_as_junk(true)], "{name}");
    }
}

#[tokio::test]
async fn ews_mark_as_junk_requires_one_confirmed_moved_item_id() {
    let success = response_message("Success", "NoError", &[SYNTHETIC_MOVED_ID]);
    let missing_id = response_with_messages(&response_message("Success", "NoError", &[]));
    let empty_id = response_with_messages(&response_message("Success", "NoError", &[""]));
    let multiple_ids = response_with_messages(&response_message(
        "Success",
        "NoError",
        &[SYNTHETIC_MOVED_ID, "synthetic-second-moved-id"],
    ));
    let warning = response_with_messages(&response_message(
        "Warning",
        "NoError",
        &[SYNTHETIC_MOVED_ID],
    ));
    let success_with_error_code = response_with_messages(&response_message(
        "Success",
        "ErrorItemNotFound",
        &[SYNTHETIC_MOVED_ID],
    ));
    let error_with_id = response_with_messages(&response_message(
        "Error",
        "ErrorItemNotFound",
        &[SYNTHETIC_MOVED_ID],
    ));
    let matching_not_found =
        response_with_messages(&response_message("Error", "ErrorItemNotFound", &[]));
    let matching_access_denied =
        response_with_messages(&response_message("Error", "ErrorAccessDenied", &[]));
    let matching_stale_key =
        response_with_messages(&response_message("Error", "ErrorInvalidChangeKey", &[]));
    let two_messages = response_with_messages(&format!("{success}{success}"));
    let no_messages = response_with_messages("");
    let incomplete = response_with_messages(&success)
        .strip_suffix(b"</soap:Envelope>")
        .expect("synthetic response has an envelope close")
        .to_vec();
    let malformed = b"<not-soap".to_vec();
    let cases = [
        ("exact success", SUCCESS_REPLY, Ok(synthetic_moved_id())),
        (
            "missing moved ID",
            missing_id.as_slice(),
            Err(MailOperationError::MoveOutcomeUnknown),
        ),
        (
            "empty moved ID",
            empty_id.as_slice(),
            Err(MailOperationError::MoveOutcomeUnknown),
        ),
        (
            "multiple moved IDs",
            multiple_ids.as_slice(),
            Err(MailOperationError::MoveOutcomeUnknown),
        ),
        (
            "warning",
            warning.as_slice(),
            Err(MailOperationError::MoveOutcomeUnknown),
        ),
        (
            "success with error code",
            success_with_error_code.as_slice(),
            Err(MailOperationError::MoveOutcomeUnknown),
        ),
        (
            "error with moved ID",
            error_with_id.as_slice(),
            Err(MailOperationError::MoveOutcomeUnknown),
        ),
        (
            "matching item not found error",
            matching_not_found.as_slice(),
            Err(MailOperationError::MessageChanged),
        ),
        (
            "matching access denied error",
            matching_access_denied.as_slice(),
            Err(MailOperationError::AccessDenied),
        ),
        (
            "matching stale change key error",
            matching_stale_key.as_slice(),
            Err(MailOperationError::MessageChanged),
        ),
        (
            "two response messages",
            two_messages.as_slice(),
            Err(MailOperationError::MoveOutcomeUnknown),
        ),
        (
            "no response messages",
            no_messages.as_slice(),
            Err(MailOperationError::MoveOutcomeUnknown),
        ),
        (
            "incomplete SOAP body",
            incomplete.as_slice(),
            Err(MailOperationError::MoveOutcomeUnknown),
        ),
        (
            "malformed SOAP body",
            malformed.as_slice(),
            Err(MailOperationError::MoveOutcomeUnknown),
        ),
    ];
    for (name, write_reply, expected) in cases {
        let (result, operations, read_requests, write_requests) = run_junk_status(
            &Reply::ok(READ_REPLY),
            &Reply::ok(write_reply),
            JunkStatus::Junk,
            &[MailAction::SetJunkStatus],
        )
        .await;

        assert_eq!(result, expected, "{name}");
        assert_eq!(operations, ["GetItem", "MarkAsJunk"], "{name}");
        assert_eq!(read_requests, [expected_fresh_read()], "{name}");
        assert_eq!(write_requests, [expected_mark_as_junk(true)], "{name}");
    }
}

#[tokio::test]
async fn ews_mark_as_junk_requires_the_fresh_item_identity_before_write() {
    let wrong_id = String::from_utf8(READ_REPLY.to_vec())
        .expect("synthetic GetItem fixture is UTF-8")
        .replace("Id=\"synthetic-message-id\"", "Id=\"synthetic-other-id\"")
        .into_bytes();
    let missing_change_key = String::from_utf8(READ_REPLY.to_vec())
        .expect("synthetic GetItem fixture is UTF-8")
        .replace(" ChangeKey=\"synthetic-change-key\"", "")
        .into_bytes();
    for (name, read_reply) in [
        ("wrong ID", wrong_id.as_slice()),
        ("missing ChangeKey", missing_change_key.as_slice()),
    ] {
        let (result, operations, read_requests, write_requests) = run_junk_status(
            &Reply::ok(read_reply),
            &Reply::ok(SUCCESS_REPLY),
            JunkStatus::Junk,
            &[MailAction::SetJunkStatus],
        )
        .await;

        assert_eq!(result, Err(MailOperationError::InvalidResponse), "{name}");
        assert_eq!(operations, ["GetItem"], "{name}");
        assert_eq!(read_requests, [expected_fresh_read()], "{name}");
        assert!(write_requests.is_empty(), "{name}");
    }
}

#[tokio::test]
async fn ews_mark_as_junk_provider_gate_refuses_when_capability_off() {
    let rig = JunkStatusRig::start().await;
    let settings = ExchangeEwsAccountSettings::new(
        rig.server.url(ENDPOINT_PATH),
        "ada@example.test".to_owned(),
        "EXAMPLE\\ada".to_owned(),
    );
    let profile = profile_for(&settings, None).expect("synthetic EWS profile is valid");
    assert!(
        !profile
            .capabilities()
            .mail()
            .supports(MailAction::SetJunkStatus),
        "an unknown server build does not advertise junk status"
    );
    let session = authenticated_session(&rig.server, Duration::from_secs(2)).await;
    let account_id = profile.id().clone();
    let provider = ExchangeEwsProvider::new(EmptySettingsStore);
    *provider.session.write().await = Some(Arc::new(EwsSession {
        profile,
        transport: session.transport,
    }));
    let mocks = rig
        .mock_junk_status(&Reply::ok(READ_REPLY), &Reply::ok(SUCCESS_REPLY))
        .await;

    let result = set_junk_status(&provider, &account_id, JunkStatus::Junk).await;

    assert_eq!(
        rig.operations(),
        Vec::<&'static str>::new(),
        "the provider refuses before GetItem or MarkAsJunk"
    );
    assert!(
        rig.bodies("MarkAsJunk").is_empty(),
        "the provider sends no MarkAsJunk request"
    );
    mocks.assert_calls(0, 0).await;
    assert_eq!(result, Err(MailOperationError::UnsupportedOperation));
}

#[tokio::test]
async fn ews_mark_as_junk_does_not_retry_uncertain_write() {
    let mut delayed_reply = Reply::ok(SUCCESS_REPLY);
    delayed_reply.delay = Some(Duration::from_secs(5));
    let (result, operations, read_requests, write_requests) = run_junk_status(
        &Reply::ok(READ_REPLY),
        &delayed_reply,
        JunkStatus::Junk,
        &[MailAction::SetJunkStatus],
    )
    .await;

    assert_eq!(result, Err(MailOperationError::MoveOutcomeUnknown));
    assert_eq!(operations, ["GetItem", "MarkAsJunk"]);
    assert_eq!(read_requests, [expected_fresh_read()]);
    assert_eq!(write_requests, [expected_mark_as_junk(true)]);
}
