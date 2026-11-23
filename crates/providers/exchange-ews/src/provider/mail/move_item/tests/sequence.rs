use std::{
    sync::{Arc, Mutex},
    time::Duration,
};

use einfach_mail_application::{ExchangeEwsAccountSettings, MailOperationError, MailProvider};
use einfach_mail_domain::{
    AccountCapabilities, AccountId, AccountProfile, CalendarCapabilities, FolderId,
    FolderReference, MailAction, MailCapabilities, MessageId,
};
use ews::server_version::ServerVersionInfo;
use httpmock::{Mock, MockServer};

use super::{
    GET_ITEM_MEETING_CANCELLATION, GET_ITEM_MEETING_REQUEST, GET_ITEM_MEETING_RESPONSE,
    MOVE_INCOMPLETE, MOVE_MALFORMED, MOVE_REJECTED, MOVE_STALE_CHANGE_KEY, MOVE_SUCCESS,
    MOVE_SUCCESS_WITHOUT_ID, MOVE_TWO_ITEMS, MOVE_TWO_MESSAGES, MOVE_WARNING, MOVED_ID,
    RECEIPT_NO_READ_STATE, RECEIPT_READ_NO_VALUE, RECEIPT_READ_REQUESTED, RECEIPT_UNREAD_NO_VALUE,
    RECEIPT_UNREAD_NOT_REQUESTED, RECEIPT_UNREAD_REQUESTED, expected_fresh_read, expected_move,
    mutated, synthetic_destination, synthetic_message_id,
};
use crate::provider::{
    ExchangeEwsProvider,
    mail::{
        move_item::move_message_in_session,
        write_rig::{ENDPOINT_PATH, LONG_TIMEOUT, Reply, authenticated_session},
    },
    session::{EwsSession, profile_for},
    tests::EmptySettingsStore,
};
use crate::wire::ExchangeProductVersion;

const SERVER_BUSY: &[u8] = include_bytes!("../../../../fixtures/throttle-http-500-server-busy.xml");
const UPDATE_INTERNAL_SERVER_ERROR: &[u8] =
    include_bytes!("../../../../fixtures/throttle-update-item-http-200-internal-server-error.xml");
const HTTP_200_WARNING_SERVER_BUSY: &[u8] =
    include_bytes!("../../../../fixtures/throttle-http-200-warning-server-busy.xml");

/// A mock Exchange server that answers the fresh read and the move.
///
/// Every request that reaches the two mocks is logged by operation in arrival order.
struct MoveRig {
    server: MockServer,
    requests: Arc<Mutex<Vec<(&'static str, String)>>>,
}

struct MoveMocks<'a> {
    read: Mock<'a>,
    write: Mock<'a>,
}

impl MoveMocks<'_> {
    async fn assert_calls(&self, read: usize, write: usize) {
        self.read.assert_calls_async(read).await;
        self.write.assert_calls_async(write).await;
    }
}

impl MoveRig {
    async fn start() -> Self {
        Self {
            server: MockServer::start_async().await,
            requests: Arc::new(Mutex::new(Vec::new())),
        }
    }

    /// Answers `GetItem` and `MoveItem` on the authenticated connection only.
    async fn mock_move(&self, read_reply: &Reply, write_reply: &Reply) -> MoveMocks<'_> {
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
                    .body_includes("<MoveItem ")
                    .is_true(move |request| {
                        record(&write_log, "MoveItem", request.body_string());
                        true
                    });
                write_reply.respond(then);
            })
            .await;
        MoveMocks { read, write }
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
        self.requests.lock().expect("request log lock").clone()
    }
}

fn record(log: &Mutex<Vec<(&'static str, String)>>, operation: &'static str, body: String) {
    log.lock()
        .expect("request log lock")
        .push((operation, body));
}

async fn move_message(session: &EwsSession) -> Result<MessageId, MailOperationError> {
    move_message_in_session(session, &synthetic_message_id(), &synthetic_destination()).await
}

fn moved_id() -> MessageId {
    MessageId::try_from(MOVED_ID.to_owned()).expect("synthetic moved ID is valid")
}

/// Runs one move against `read` and `move_reply` and returns its result and the mocks.
async fn run_move<'rig>(
    rig: &'rig MoveRig,
    read: &Reply,
    move_reply: &Reply,
) -> (Result<MessageId, MailOperationError>, MoveMocks<'rig>) {
    let session = authenticated_session(&rig.server, LONG_TIMEOUT).await;
    let mocks = rig.mock_move(read, move_reply).await;
    (move_message(&session).await, mocks)
}

#[tokio::test]
async fn moves_a_message_after_a_fresh_read_and_returns_the_new_id() {
    let rig = MoveRig::start().await;

    let (result, mocks) = run_move(
        &rig,
        &Reply::ok(RECEIPT_UNREAD_NOT_REQUESTED),
        &Reply::ok(MOVE_SUCCESS),
    )
    .await;

    assert_eq!(result, Ok(moved_id()));
    mocks.assert_calls(1, 1).await;
    assert_eq!(rig.operations(), ["GetItem", "MoveItem"]);
    assert_eq!(rig.bodies("GetItem"), [expected_fresh_read()]);
    assert_eq!(rig.bodies("MoveItem"), [expected_move()]);
}

#[tokio::test]
async fn an_unread_message_that_requests_a_receipt_receives_no_move_item() {
    let rig = MoveRig::start().await;

    let (result, mocks) = run_move(
        &rig,
        &Reply::ok(RECEIPT_UNREAD_REQUESTED),
        &Reply::ok(MOVE_SUCCESS),
    )
    .await;

    assert_eq!(result, Err(MailOperationError::ReadReceiptRisk));
    mocks.assert_calls(1, 0).await;
    assert_eq!(rig.operations(), ["GetItem"]);
}

#[tokio::test]
async fn an_unread_message_with_no_receipt_value_receives_no_move_item() {
    let rig = MoveRig::start().await;

    let (result, mocks) = run_move(
        &rig,
        &Reply::ok(RECEIPT_UNREAD_NO_VALUE),
        &Reply::ok(MOVE_SUCCESS),
    )
    .await;

    assert_eq!(result, Err(MailOperationError::ReadReceiptRisk));
    mocks.assert_calls(1, 0).await;
    assert_eq!(rig.operations(), ["GetItem"]);
}

#[tokio::test]
async fn a_message_with_no_read_state_receives_no_move_item() {
    let rig = MoveRig::start().await;

    let (result, mocks) = run_move(
        &rig,
        &Reply::ok(RECEIPT_NO_READ_STATE),
        &Reply::ok(MOVE_SUCCESS),
    )
    .await;

    assert_eq!(result, Err(MailOperationError::InvalidResponse));
    mocks.assert_calls(1, 0).await;
    assert_eq!(rig.operations(), ["GetItem"]);
}

#[tokio::test]
async fn a_read_message_with_no_receipt_value_is_moved() {
    let rig = MoveRig::start().await;

    let (result, mocks) = run_move(
        &rig,
        &Reply::ok(RECEIPT_READ_NO_VALUE),
        &Reply::ok(MOVE_SUCCESS),
    )
    .await;

    assert_eq!(result, Ok(moved_id()));
    mocks.assert_calls(1, 1).await;
    assert_eq!(rig.bodies("MoveItem"), [expected_move()]);
}

#[tokio::test]
async fn a_read_message_is_moved_whether_or_not_it_requests_a_receipt() {
    let read_not_requested = mutated(
        RECEIPT_READ_REQUESTED,
        "<t:IsReadReceiptRequested>true<",
        "<t:IsReadReceiptRequested>false<",
    );
    for (name, fresh) in [
        ("receipt requested", RECEIPT_READ_REQUESTED),
        ("no receipt requested", read_not_requested.as_slice()),
    ] {
        let rig = MoveRig::start().await;

        let (result, mocks) = run_move(&rig, &Reply::ok(fresh), &Reply::ok(MOVE_SUCCESS)).await;

        assert_eq!(result, Ok(moved_id()), "{name}");
        mocks.assert_calls(1, 1).await;
    }
}

#[tokio::test]
async fn meeting_items_stop_move_before_move_item() {
    for (name, fresh) in [
        ("meeting request", GET_ITEM_MEETING_REQUEST),
        ("meeting response", GET_ITEM_MEETING_RESPONSE),
        ("meeting cancellation", GET_ITEM_MEETING_CANCELLATION),
    ] {
        let rig = MoveRig::start().await;

        let (result, mocks) = run_move(&rig, &Reply::ok(fresh), &Reply::ok(MOVE_SUCCESS)).await;

        assert_eq!(
            result,
            Err(MailOperationError::UnsupportedItemKind),
            "{name}"
        );
        mocks.assert_calls(1, 0).await;
        assert_eq!(rig.operations(), ["GetItem"], "{name}");
    }
}

#[tokio::test]
async fn a_rejected_or_invalid_fresh_read_receives_no_move_item() {
    let rejected = mutated(
        RECEIPT_READ_NO_VALUE,
        "ResponseClass=\"Success\">\n          <m:ResponseCode>NoError</m:ResponseCode>",
        "ResponseClass=\"Error\">\n          <m:MessageText>Synthetic rejection</m:MessageText>\n          <m:ResponseCode>ErrorItemNotFound</m:ResponseCode>",
    );
    let wrong_id = mutated(
        RECEIPT_READ_NO_VALUE,
        "Id=\"synthetic-message-id\"",
        "Id=\"another-id\"",
    );
    let missing_change_key = mutated(
        RECEIPT_READ_NO_VALUE,
        " ChangeKey=\"synthetic-change-key\"",
        "",
    );
    for (name, fresh, expected) in [
        ("rejected", rejected, MailOperationError::MessageChanged),
        ("wrong ID", wrong_id, MailOperationError::InvalidResponse),
        (
            "missing change key",
            missing_change_key,
            MailOperationError::InvalidResponse,
        ),
        (
            "malformed",
            b"<not-soap".to_vec(),
            MailOperationError::InvalidResponse,
        ),
    ] {
        let rig = MoveRig::start().await;

        let (result, mocks) = run_move(&rig, &Reply::ok(&fresh), &Reply::ok(MOVE_SUCCESS)).await;

        assert_eq!(result, Err(expected), "{name}");
        mocks.assert_calls(1, 0).await;
    }
}

#[tokio::test]
async fn a_server_below_the_gate_or_with_an_unknown_version_receives_no_move_item() {
    let older = mutated(
        RECEIPT_READ_NO_VALUE,
        "MajorBuildNumber=\"847\"",
        "MajorBuildNumber=\"516\"",
    );
    let incomplete = mutated(RECEIPT_READ_NO_VALUE, " MinorBuildNumber=\"32\"", "");
    let unknown = mutated(
        RECEIPT_READ_NO_VALUE,
        "<h:ServerVersionInfo MajorVersion=\"15\" MinorVersion=\"0\" MajorBuildNumber=\"847\" MinorBuildNumber=\"32\" Version=\"Exchange2013_SP1\" />",
        "",
    );
    for (name, fresh) in [
        ("older build", older),
        ("incomplete build", incomplete),
        ("no version", unknown),
    ] {
        let rig = MoveRig::start().await;

        let (result, mocks) = run_move(&rig, &Reply::ok(&fresh), &Reply::ok(MOVE_SUCCESS)).await;

        assert_eq!(
            result,
            Err(MailOperationError::UnsupportedOperation),
            "{name}"
        );
        mocks.assert_calls(1, 0).await;
    }
}

#[tokio::test]
async fn each_move_response_maps_to_its_outcome_class() {
    let access_denied = mutated(MOVE_REJECTED, ">ErrorItemNotFound<", ">ErrorAccessDenied<");
    let cases: [(&str, Reply, Result<MessageId, MailOperationError>); 12] = [
        ("success", Reply::ok(MOVE_SUCCESS), Ok(moved_id())),
        (
            "item not found",
            Reply::ok(MOVE_REJECTED),
            Err(MailOperationError::MessageChanged),
        ),
        (
            "stale change key",
            Reply::ok(MOVE_STALE_CHANGE_KEY),
            Err(MailOperationError::MessageChanged),
        ),
        (
            "access denied",
            Reply::ok(&access_denied),
            Err(MailOperationError::AccessDenied),
        ),
        (
            "warning",
            Reply::ok(MOVE_WARNING),
            Err(MailOperationError::MoveOutcomeUnknown),
        ),
        (
            "success without ID",
            Reply::ok(MOVE_SUCCESS_WITHOUT_ID),
            Err(MailOperationError::MoveOutcomeUnknown),
        ),
        (
            "two items",
            Reply::ok(MOVE_TWO_ITEMS),
            Err(MailOperationError::MoveOutcomeUnknown),
        ),
        (
            "two messages",
            Reply::ok(MOVE_TWO_MESSAGES),
            Err(MailOperationError::MoveOutcomeUnknown),
        ),
        (
            "incomplete",
            Reply::ok(MOVE_INCOMPLETE),
            Err(MailOperationError::MoveOutcomeUnknown),
        ),
        (
            "malformed",
            Reply::ok(MOVE_MALFORMED),
            Err(MailOperationError::MoveOutcomeUnknown),
        ),
        (
            "HTTP 502",
            Reply::status(502, MOVE_SUCCESS),
            Err(MailOperationError::MoveOutcomeUnknown),
        ),
        (
            "HTTP 500 without a throttle",
            Reply::status(500, b""),
            Err(MailOperationError::MoveOutcomeUnknown),
        ),
    ];
    for (name, move_reply, expected) in cases {
        let rig = MoveRig::start().await;

        let (result, mocks) = run_move(&rig, &Reply::ok(RECEIPT_READ_NO_VALUE), &move_reply).await;

        assert_eq!(result, expected, "{name}");
        mocks.assert_calls(1, 1).await;
    }
}

#[tokio::test]
async fn a_throttled_move_is_unknown_in_every_shape_and_sent_once() {
    let internal_server_error = mutated(
        &mutated(
            UPDATE_INTERNAL_SERVER_ERROR,
            "<m:UpdateItemResponse>",
            "<m:MoveItemResponse>",
        ),
        "</m:UpdateItemResponse>",
        "</m:MoveItemResponse>",
    );
    let internal_server_error = mutated(
        &mutated(
            &internal_server_error,
            "<m:UpdateItemResponseMessage ",
            "<m:MoveItemResponseMessage ",
        ),
        "</m:UpdateItemResponseMessage>",
        "</m:MoveItemResponseMessage>",
    );
    for (name, move_reply) in [
        ("HTTP 500 ServerBusy", Reply::status(500, SERVER_BUSY)),
        ("HTTP 503", Reply::status(503, b"")),
        (
            "HTTP 200 InternalServerError",
            Reply::ok(&internal_server_error),
        ),
    ] {
        let rig = MoveRig::start().await;

        let (result, mocks) = run_move(&rig, &Reply::ok(RECEIPT_READ_NO_VALUE), &move_reply).await;

        assert_eq!(
            result,
            Err(MailOperationError::MoveOutcomeUnknown),
            "{name}"
        );
        mocks.assert_calls(1, 1).await;
        assert_eq!(rig.operations(), ["GetItem", "MoveItem"], "{name}");
    }
}

#[tokio::test]
async fn a_warning_with_standalone_server_busy_keeps_move_unknown_and_sends_once() {
    let warning_move = mutated(
        HTTP_200_WARNING_SERVER_BUSY,
        "UpdateItemResponse",
        "MoveItemResponse",
    );
    let rig = MoveRig::start().await;

    let (result, mocks) = run_move(
        &rig,
        &Reply::ok(RECEIPT_READ_NO_VALUE),
        &Reply::ok(&warning_move),
    )
    .await;

    assert_eq!(result, Err(MailOperationError::MoveOutcomeUnknown));
    mocks.assert_calls(1, 1).await;
    assert_eq!(rig.operations(), ["GetItem", "MoveItem"]);
}

#[tokio::test]
async fn http_401_on_the_move_is_not_dispatched_and_not_resent() {
    let rig = MoveRig::start().await;

    let (result, mocks) = run_move(
        &rig,
        &Reply::ok(RECEIPT_READ_NO_VALUE),
        &Reply::status(401, b""),
    )
    .await;

    assert_eq!(result, Err(MailOperationError::ServiceUnavailable));
    mocks.assert_calls(1, 1).await;
    assert_eq!(rig.operations(), ["GetItem", "MoveItem"]);
}

#[tokio::test]
async fn a_transport_failure_after_the_move_is_dispatched_is_unknown() {
    let rig = MoveRig::start().await;
    let session = authenticated_session(&rig.server, Duration::from_secs(2)).await;
    let mut move_reply = Reply::ok(MOVE_SUCCESS);
    move_reply.delay = Some(Duration::from_secs(10));
    let mocks = rig
        .mock_move(&Reply::ok(RECEIPT_READ_NO_VALUE), &move_reply)
        .await;

    let result = move_message(&session).await;

    assert_eq!(result, Err(MailOperationError::MoveOutcomeUnknown));
    mocks.assert_calls(1, 1).await;
    assert_eq!(rig.operations(), ["GetItem", "MoveItem"]);
}

/// Returns a provider whose signed-in session on `rig` advertises only `actions`, and the
/// signed-in account.
async fn provider_with_actions(
    rig: &MoveRig,
    actions: &[MailAction],
) -> (ExchangeEwsProvider<EmptySettingsStore>, AccountId) {
    let session = authenticated_session(&rig.server, LONG_TIMEOUT).await;
    let account_id = session.profile.id().clone();
    let profile = AccountProfile::try_new(
        account_id.clone(),
        Some("Synthetic account".to_owned()),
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

#[tokio::test]
async fn the_provider_moves_when_the_profile_has_move_or_delete() {
    for actions in [[MailAction::Move], [MailAction::Delete]] {
        let rig = MoveRig::start().await;
        let (provider, account_id) = provider_with_actions(&rig, &actions).await;
        let mocks = rig
            .mock_move(&Reply::ok(RECEIPT_READ_NO_VALUE), &Reply::ok(MOVE_SUCCESS))
            .await;
        let source = FolderReference::new(
            account_id.clone(),
            FolderId::try_from("synthetic-source-folder".to_owned())
                .expect("synthetic folder ID is valid"),
        );
        let destination = FolderReference::new(account_id, synthetic_destination());

        let result = provider
            .move_message(&source, &synthetic_message_id(), &destination)
            .await;

        assert_eq!(result, Ok(moved_id()), "{actions:?}");
        mocks.assert_calls(1, 1).await;
        assert_eq!(rig.bodies("MoveItem"), [expected_move()], "{actions:?}");
    }
}

#[tokio::test]
async fn an_ews_profile_at_the_minimum_build_advertises_delete_and_moves_through_the_port() {
    let rig = MoveRig::start().await;
    let session = authenticated_session(&rig.server, LONG_TIMEOUT).await;
    let settings = ExchangeEwsAccountSettings::new(
        rig.server.url(ENDPOINT_PATH),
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
    let profile = profile_for(&settings, Some(version)).expect("synthetic EWS profile is valid");
    let account_id = profile.id().clone();
    let provider = ExchangeEwsProvider::new(EmptySettingsStore);
    *provider.session.write().await = Some(Arc::new(EwsSession {
        profile,
        transport: session.transport,
    }));
    let mocks = rig
        .mock_move(&Reply::ok(RECEIPT_READ_NO_VALUE), &Reply::ok(MOVE_SUCCESS))
        .await;
    let source = FolderReference::new(
        account_id.clone(),
        FolderId::try_from("synthetic-source-folder".to_owned())
            .expect("synthetic folder ID is valid"),
    );
    let destination = FolderReference::new(account_id.clone(), synthetic_destination());

    let capabilities = provider
        .mail_capabilities(&account_id)
        .await
        .expect("the signed-in account has mail capabilities");
    let result = provider
        .move_message(&source, &synthetic_message_id(), &destination)
        .await;

    assert!(capabilities.supports(MailAction::Move));
    assert!(capabilities.supports(MailAction::Delete));
    assert_eq!(result, Ok(moved_id()));
    mocks.assert_calls(1, 1).await;
}
