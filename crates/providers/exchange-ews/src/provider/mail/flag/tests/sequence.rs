use std::{
    sync::{Arc, Mutex},
    time::Duration,
};

use base64::{Engine, engine::general_purpose::STANDARD};
use einfach_mail_application::{ExchangeEwsAccountSettings, MailOperationError};
use einfach_mail_domain::{FolderId, FollowUpFlagStatus};
use httpmock::{Mock, MockServer, Then};

use super::{
    FlagWrite, GET_ITEM_ABSENT, GET_ITEM_FLAGGED, GET_ITEM_NOT_FLAGGED, flag_update_request,
    synthetic_message_id,
};
use crate::{
    auth::synthetic_type_two_challenge,
    provider::{
        mail::{flag::update_message_follow_up_flag, message_sync_request},
        session::{EwsSession, profile_for},
    },
    transport::EwsTransport,
};

const UPDATE_ITEM_SUCCESS: &[u8] = include_bytes!("../../../../fixtures/update-item-success.xml");
const UPDATE_ITEM_CONFLICT: &[u8] = include_bytes!("../../../../fixtures/update-item-conflict.xml");
const UPDATE_ITEM_IRRESOLVABLE_CONFLICT: &[u8] =
    include_bytes!("../../../../fixtures/update-item-irresolvable-conflict.xml");
const UPDATE_ITEM_WARNING: &[u8] = include_bytes!("../../../../fixtures/update-item-warning.xml");
const SYNC_PAGE: &[u8] = include_bytes!("../../../../fixtures/sync-folder-items-page.xml");
const SERVER_BUSY: &[u8] = include_bytes!("../../../../fixtures/throttle-http-500-server-busy.xml");
const UPDATE_INTERNAL_SERVER_ERROR: &[u8] =
    include_bytes!("../../../../fixtures/throttle-update-item-http-200-internal-server-error.xml");

const ENDPOINT_PATH: &str = "/EWS/Exchange.asmx";
const LONG_TIMEOUT: Duration = Duration::from_secs(30);

/// One canned HTTP answer from the mock server.
struct Reply {
    status: u16,
    body: Vec<u8>,
    delay: Option<Duration>,
}

impl Reply {
    fn ok(body: &[u8]) -> Self {
        Self::status(200, body)
    }

    fn status(status: u16, body: &[u8]) -> Self {
        Self {
            status,
            body: body.to_vec(),
            delay: None,
        }
    }

    fn respond(&self, then: Then) -> Then {
        let then = then
            .status(self.status)
            .header("Content-Type", "text/xml; charset=utf-8")
            .body(&self.body);
        match self.delay {
            Some(delay) => then.delay(delay),
            None => then,
        }
    }
}

/// A mock Exchange server that answers the three requests of one flag write.
///
/// A `GetItem` before the `UpdateItem` gets the `before` reply and a `GetItem` after it
/// gets the `after` reply, so the order of the three requests is part of what matches.
struct FlagRig {
    server: MockServer,
    update_bodies: Arc<Mutex<Vec<String>>>,
}

struct FlagMocks<'a> {
    before: Mock<'a>,
    update: Mock<'a>,
    after: Mock<'a>,
}

impl FlagMocks<'_> {
    async fn assert_calls(&self, before: usize, update: usize, after: usize) {
        self.before.assert_calls_async(before).await;
        self.update.assert_calls_async(update).await;
        self.after.assert_calls_async(after).await;
    }
}

impl FlagRig {
    async fn start() -> Self {
        Self {
            server: MockServer::start_async().await,
            update_bodies: Arc::new(Mutex::new(Vec::new())),
        }
    }

    /// Returns a session whose connection finished the NTLM exchange, so later requests
    /// reach the server without an authorization header.
    async fn authenticated_session(&self, timeout: Duration) -> EwsSession {
        let settings = ExchangeEwsAccountSettings::new(
            self.server.url(ENDPOINT_PATH),
            "ada@example.test".to_owned(),
            "EXAMPLE\\ada".to_owned(),
        );
        let transport = EwsTransport::for_mock_server(settings.endpoint(), timeout)
            .expect("synthetic EWS transport starts with the mock server CA");
        let profile = profile_for(&settings, None).expect("synthetic EWS profile is valid");
        let session = EwsSession { profile, transport };
        self.mock_handshake().await;
        let folder_id =
            FolderId::try_from("synthetic-folder".to_owned()).expect("synthetic folder ID");
        session
            .transport
            .sequence()
            .await
            .execute_xml_with_size(message_sync_request(&folder_id, None))
            .await
            .expect("synthetic NTLM exchange authenticates the connection");
        session
    }

    async fn mock_handshake(&self) {
        let challenge = STANDARD.encode(synthetic_type_two_challenge());
        self.server
            .mock_async(|when, then| {
                when.method("POST")
                    .path(ENDPOINT_PATH)
                    .body_includes("SyncFolderItems")
                    .header_missing("Authorization");
                then.status(401).header("WWW-Authenticate", "NTLM");
            })
            .await;
        self.server
            .mock_async(|when, then| {
                when.method("POST")
                    .path(ENDPOINT_PATH)
                    .body_includes("SyncFolderItems")
                    .header_matches("Authorization", r"^NTLM TlRMTVNTUAAB");
                then.status(401)
                    .header("WWW-Authenticate", format!("NTLM {challenge}"));
            })
            .await;
        self.server
            .mock_async(|when, then| {
                when.method("POST")
                    .path(ENDPOINT_PATH)
                    .body_includes("SyncFolderItems")
                    .header_matches("Authorization", r"^NTLM TlRMTVNTUAAD");
                then.status(200).body(SYNC_PAGE);
            })
            .await;
    }

    async fn mock_flag_write(
        &self,
        before_reply: &Reply,
        update_reply: &Reply,
        after_reply: &Reply,
    ) -> FlagMocks<'_> {
        let updated = Arc::clone(&self.update_bodies);
        let not_updated = Arc::clone(&self.update_bodies);
        let recorder = Arc::clone(&self.update_bodies);
        let before = self
            .server
            .mock_async(|when, then| {
                when.method("POST")
                    .path(ENDPOINT_PATH)
                    .body_includes("GetItem")
                    .is_true(move |_| not_updated.lock().expect("recorder lock").is_empty());
                before_reply.respond(then);
            })
            .await;
        let update = self
            .server
            .mock_async(|when, then| {
                when.method("POST")
                    .path(ENDPOINT_PATH)
                    .body_includes("UpdateItem")
                    .is_true(move |request| {
                        recorder
                            .lock()
                            .expect("recorder lock")
                            .push(request.body_string());
                        true
                    });
                update_reply.respond(then);
            })
            .await;
        let after = self
            .server
            .mock_async(|when, then| {
                when.method("POST")
                    .path(ENDPOINT_PATH)
                    .body_includes("GetItem")
                    .is_true(move |_| !updated.lock().expect("recorder lock").is_empty());
                after_reply.respond(then);
            })
            .await;
        FlagMocks {
            before,
            update,
            after,
        }
    }

    fn update_requests(&self) -> Vec<String> {
        self.update_bodies.lock().expect("recorder lock").clone()
    }
}

fn mutated(document: &[u8], from: &str, to: &str) -> Vec<u8> {
    let document = String::from_utf8(document.to_vec()).expect("synthetic fixture is UTF-8");
    assert!(document.contains(from), "{from}");
    document.replace(from, to).into_bytes()
}

async fn write_flag(
    session: &EwsSession,
    requested: FlagWrite,
) -> Result<FollowUpFlagStatus, MailOperationError> {
    update_message_follow_up_flag(session, &synthetic_message_id(), requested).await
}

#[tokio::test]
async fn a_message_already_at_the_requested_status_receives_no_update() {
    for (requested, fresh) in [
        (FlagWrite::Flagged, GET_ITEM_FLAGGED),
        (FlagWrite::NotFlagged, GET_ITEM_NOT_FLAGGED),
        (FlagWrite::NotFlagged, GET_ITEM_ABSENT),
    ] {
        let rig = FlagRig::start().await;
        let session = rig.authenticated_session(LONG_TIMEOUT).await;
        let mocks = rig
            .mock_flag_write(
                &Reply::ok(fresh),
                &Reply::ok(UPDATE_ITEM_SUCCESS),
                &Reply::ok(fresh),
            )
            .await;

        let confirmed = write_flag(&session, requested).await;

        assert_eq!(confirmed, Ok(requested.status()));
        mocks.assert_calls(1, 0, 0).await;
    }
}

#[tokio::test]
async fn sets_the_flag_after_a_fresh_read_and_confirms_it_with_a_read_back() {
    for (requested, status, before, after) in [
        (
            FlagWrite::Flagged,
            "Flagged",
            GET_ITEM_NOT_FLAGGED,
            GET_ITEM_FLAGGED,
        ),
        (
            FlagWrite::NotFlagged,
            "NotFlagged",
            GET_ITEM_FLAGGED,
            GET_ITEM_NOT_FLAGGED,
        ),
        (
            FlagWrite::Flagged,
            "Flagged",
            GET_ITEM_ABSENT,
            GET_ITEM_FLAGGED,
        ),
    ] {
        let rig = FlagRig::start().await;
        let session = rig.authenticated_session(LONG_TIMEOUT).await;
        let mocks = rig
            .mock_flag_write(
                &Reply::ok(before),
                &Reply::ok(UPDATE_ITEM_SUCCESS),
                &Reply::ok(after),
            )
            .await;

        let confirmed = write_flag(&session, requested).await;

        assert_eq!(confirmed, Ok(requested.status()), "{status}");
        mocks.assert_calls(1, 1, 1).await;
        let requests = rig.update_requests();
        assert_eq!(requests.len(), 1, "{status}");
        assert_eq!(requests[0], flag_update_request(requested));
        assert!(requests[0].contains(&format!("<t:FlagStatus>{status}</t:FlagStatus>")));
    }
}

#[tokio::test]
async fn a_read_back_with_another_status_is_an_unknown_outcome() {
    let complete = mutated(GET_ITEM_FLAGGED, ">Flagged<", ">Complete<");
    for (name, after) in [
        ("unchanged", GET_ITEM_NOT_FLAGGED.to_vec()),
        ("no flag element", GET_ITEM_ABSENT.to_vec()),
        ("complete", complete),
    ] {
        let rig = FlagRig::start().await;
        let session = rig.authenticated_session(LONG_TIMEOUT).await;
        let mocks = rig
            .mock_flag_write(
                &Reply::ok(GET_ITEM_NOT_FLAGGED),
                &Reply::ok(UPDATE_ITEM_SUCCESS),
                &Reply::ok(&after),
            )
            .await;

        let result = write_flag(&session, FlagWrite::Flagged).await;

        assert_eq!(
            result,
            Err(MailOperationError::MessageUpdateOutcomeUnknown),
            "{name}"
        );
        mocks.assert_calls(1, 1, 1).await;
    }
}

#[tokio::test]
async fn a_failed_read_back_after_dispatch_is_an_unknown_outcome() {
    let server_busy_now = mutated(SERVER_BUSY, ">1500<", ">0<");
    let wrong_id = mutated(
        GET_ITEM_FLAGGED,
        "Id=\"synthetic-message-id\"",
        "Id=\"another-id\"",
    );
    let missing_change_key = mutated(GET_ITEM_FLAGGED, " ChangeKey=\"synthetic-change-key\"", "");
    let rejected = mutated(
        GET_ITEM_FLAGGED,
        "ResponseClass=\"Success\">\n          <m:ResponseCode>NoError</m:ResponseCode>",
        "ResponseClass=\"Error\">\n          <m:ResponseCode>ErrorItemNotFound</m:ResponseCode>",
    );
    let cases = [
        ("malformed", Reply::ok(b"<not-soap")),
        ("HTTP 500", Reply::status(500, b"")),
        ("wrong ID", Reply::ok(&wrong_id)),
        ("missing change key", Reply::ok(&missing_change_key)),
        ("rejected", Reply::ok(&rejected)),
        ("throttled", Reply::status(500, &server_busy_now)),
    ];
    for (name, after) in cases {
        let rig = FlagRig::start().await;
        let session = rig.authenticated_session(LONG_TIMEOUT).await;
        let mocks = rig
            .mock_flag_write(
                &Reply::ok(GET_ITEM_NOT_FLAGGED),
                &Reply::ok(UPDATE_ITEM_SUCCESS),
                &after,
            )
            .await;

        let result = write_flag(&session, FlagWrite::Flagged).await;

        assert_eq!(
            result,
            Err(MailOperationError::MessageUpdateOutcomeUnknown),
            "{name}"
        );
        assert_eq!(rig.update_requests().len(), 1, "{name}");
        mocks.update.assert_calls_async(1).await;
    }
}

#[tokio::test]
async fn a_transport_failure_after_the_flag_update_is_dispatched_is_unknown() {
    let rig = FlagRig::start().await;
    let session = rig.authenticated_session(Duration::from_secs(2)).await;
    let mut update = Reply::ok(UPDATE_ITEM_SUCCESS);
    update.delay = Some(Duration::from_secs(10));
    let mocks = rig
        .mock_flag_write(
            &Reply::ok(GET_ITEM_NOT_FLAGGED),
            &update,
            &Reply::ok(GET_ITEM_FLAGGED),
        )
        .await;

    let result = write_flag(&session, FlagWrite::Flagged).await;

    assert_eq!(result, Err(MailOperationError::MessageUpdateOutcomeUnknown));
    mocks.assert_calls(1, 1, 0).await;
}

#[tokio::test]
async fn a_flag_conflict_is_rejected_and_a_warning_is_unknown() {
    let success = String::from_utf8(UPDATE_ITEM_SUCCESS.to_vec()).expect("synthetic fixture");
    let message_block = |document: &str| -> String {
        let start = document
            .find("<m:UpdateItemResponseMessage")
            .expect("response message starts");
        let end = document
            .find("</m:UpdateItemResponseMessage>")
            .expect("response message ends")
            + "</m:UpdateItemResponseMessage>".len();
        document[start..end].to_owned()
    };
    let extra_message = success.replace(
        &message_block(&success),
        &format!("{0}{0}", message_block(&success)),
    );
    let item = "<t:Message>\n              <t:ItemId Id=\"synthetic-message-id\" ChangeKey=\"synthetic-change-key\" />\n            </t:Message>";
    let extra_item = success.replace(item, &format!("{item}{item}"));
    let incomplete = &success[..success.len() / 2];
    let cases: [(&str, Vec<u8>, MailOperationError); 9] = [
        (
            "conflict",
            UPDATE_ITEM_CONFLICT.to_vec(),
            MailOperationError::InvalidResponse,
        ),
        (
            "irresolvable conflict",
            UPDATE_ITEM_IRRESOLVABLE_CONFLICT.to_vec(),
            MailOperationError::InvalidResponse,
        ),
        (
            "warning",
            UPDATE_ITEM_WARNING.to_vec(),
            MailOperationError::MessageUpdateOutcomeUnknown,
        ),
        (
            "mismatched ID",
            mutated(
                UPDATE_ITEM_SUCCESS,
                "Id=\"synthetic-message-id\"",
                "Id=\"another-id\"",
            ),
            MailOperationError::MessageUpdateOutcomeUnknown,
        ),
        (
            "extra message",
            extra_message.into_bytes(),
            MailOperationError::MessageUpdateOutcomeUnknown,
        ),
        (
            "extra item",
            extra_item.into_bytes(),
            MailOperationError::MessageUpdateOutcomeUnknown,
        ),
        (
            "incomplete",
            incomplete.as_bytes().to_vec(),
            MailOperationError::MessageUpdateOutcomeUnknown,
        ),
        (
            "malformed",
            b"<not-soap".to_vec(),
            MailOperationError::MessageUpdateOutcomeUnknown,
        ),
        (
            "another HTTP status",
            Vec::new(),
            MailOperationError::MessageUpdateOutcomeUnknown,
        ),
    ];
    for (name, body, expected) in cases {
        let rig = FlagRig::start().await;
        let session = rig.authenticated_session(LONG_TIMEOUT).await;
        let reply = if name == "another HTTP status" {
            Reply::status(502, &body)
        } else {
            Reply::ok(&body)
        };
        let mocks = rig
            .mock_flag_write(
                &Reply::ok(GET_ITEM_NOT_FLAGGED),
                &reply,
                &Reply::ok(GET_ITEM_FLAGGED),
            )
            .await;

        let result = write_flag(&session, FlagWrite::Flagged).await;

        assert_eq!(result, Err(expected), "{name}");
        mocks.assert_calls(1, 1, 0).await;
    }
}

#[tokio::test]
async fn a_throttled_flag_write_is_a_known_failure() {
    let internal_server_error = UPDATE_INTERNAL_SERVER_ERROR;
    let cases = [
        (
            "HTTP 500 ServerBusy",
            Reply::status(500, SERVER_BUSY),
            Some(1500),
        ),
        ("HTTP 503", Reply::status(503, b""), None),
        (
            "HTTP 200 InternalServerError",
            Reply::ok(internal_server_error),
            None,
        ),
    ];
    for (name, update, advised_milliseconds) in cases {
        let rig = FlagRig::start().await;
        let session = rig.authenticated_session(LONG_TIMEOUT).await;
        let mocks = rig
            .mock_flag_write(
                &Reply::ok(GET_ITEM_NOT_FLAGGED),
                &update,
                &Reply::ok(GET_ITEM_FLAGGED),
            )
            .await;

        let result = write_flag(&session, FlagWrite::Flagged).await;

        assert_eq!(
            result,
            Err(MailOperationError::RateLimited {
                retry_after: advised_milliseconds.map(Duration::from_millis),
            }),
            "{name}"
        );
        mocks.assert_calls(1, 1, 0).await;
    }
}

#[tokio::test]
async fn http_401_on_the_flag_update_is_not_dispatched_and_not_resent() {
    let rig = FlagRig::start().await;
    let session = rig.authenticated_session(LONG_TIMEOUT).await;
    let mocks = rig
        .mock_flag_write(
            &Reply::ok(GET_ITEM_NOT_FLAGGED),
            &Reply::status(401, b""),
            &Reply::ok(GET_ITEM_FLAGGED),
        )
        .await;

    let result = write_flag(&session, FlagWrite::Flagged).await;

    assert_eq!(result, Err(MailOperationError::ServiceUnavailable));
    mocks.assert_calls(1, 1, 0).await;
}

#[tokio::test]
async fn a_server_below_the_gate_or_with_an_unknown_version_receives_no_flag_update() {
    let older = mutated(
        GET_ITEM_NOT_FLAGGED,
        "MajorBuildNumber=\"847\"",
        "MajorBuildNumber=\"516\"",
    );
    let incomplete = mutated(GET_ITEM_NOT_FLAGGED, " MinorBuildNumber=\"32\"", "");
    let unknown = mutated(
        GET_ITEM_NOT_FLAGGED,
        "<h:ServerVersionInfo MajorVersion=\"15\" MinorVersion=\"0\" MajorBuildNumber=\"847\" MinorBuildNumber=\"32\" Version=\"Exchange2013_SP1\" />",
        "",
    );
    for (name, fresh) in [
        ("older build", older),
        ("incomplete build", incomplete),
        ("no version", unknown),
    ] {
        let rig = FlagRig::start().await;
        let session = rig.authenticated_session(LONG_TIMEOUT).await;
        let mocks = rig
            .mock_flag_write(
                &Reply::ok(&fresh),
                &Reply::ok(UPDATE_ITEM_SUCCESS),
                &Reply::ok(GET_ITEM_FLAGGED),
            )
            .await;

        let result = write_flag(&session, FlagWrite::Flagged).await;

        assert_eq!(
            result,
            Err(MailOperationError::UnsupportedOperation),
            "{name}"
        );
        mocks.assert_calls(1, 0, 0).await;
    }
}

#[tokio::test]
async fn a_rejected_or_invalid_fresh_read_receives_no_flag_update() {
    let rejected = mutated(
        GET_ITEM_NOT_FLAGGED,
        "ResponseClass=\"Success\">\n          <m:ResponseCode>NoError</m:ResponseCode>",
        "ResponseClass=\"Error\">\n          <m:ResponseCode>ErrorItemNotFound</m:ResponseCode>",
    );
    let wrong_id = mutated(
        GET_ITEM_NOT_FLAGGED,
        "Id=\"synthetic-message-id\"",
        "Id=\"another-id\"",
    );
    for (name, fresh) in [
        ("rejected", Reply::ok(&rejected)),
        ("wrong ID", Reply::ok(&wrong_id)),
        ("malformed", Reply::ok(b"<not-soap")),
    ] {
        let rig = FlagRig::start().await;
        let session = rig.authenticated_session(LONG_TIMEOUT).await;
        let mocks = rig
            .mock_flag_write(
                &fresh,
                &Reply::ok(UPDATE_ITEM_SUCCESS),
                &Reply::ok(GET_ITEM_FLAGGED),
            )
            .await;

        let result = write_flag(&session, FlagWrite::Flagged).await;

        assert_eq!(result, Err(MailOperationError::InvalidResponse), "{name}");
        mocks.assert_calls(1, 0, 0).await;
    }
}
