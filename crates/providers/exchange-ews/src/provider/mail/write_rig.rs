//! A mock Exchange server and an authenticated session for mail write tests.

use std::time::Duration;

use base64::{Engine, engine::general_purpose::STANDARD};
use einfach_mail_application::ExchangeEwsAccountSettings;
use einfach_mail_domain::FolderId;
use httpmock::{MockServer, Then};

use super::message_sync_request;
use crate::{
    auth::synthetic_type_two_challenge,
    provider::session::{EwsSession, profile_for},
    transport::EwsTransport,
};

const SYNC_PAGE: &[u8] = include_bytes!("../../fixtures/sync-folder-items-page.xml");

pub(super) const ENDPOINT_PATH: &str = "/EWS/Exchange.asmx";
pub(super) const LONG_TIMEOUT: Duration = Duration::from_secs(30);

/// One canned HTTP answer from the mock server.
pub(super) struct Reply {
    status: u16,
    body: Vec<u8>,
    pub(super) delay: Option<Duration>,
}

impl Reply {
    pub(super) fn ok(body: &[u8]) -> Self {
        Self::status(200, body)
    }

    pub(super) fn status(status: u16, body: &[u8]) -> Self {
        Self {
            status,
            body: body.to_vec(),
            delay: None,
        }
    }

    pub(super) fn respond(&self, then: Then) -> Then {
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

/// Returns a session on `server` whose connection finished the NTLM exchange, so later
/// requests reach the server without an authorization header.
///
/// The profile has no version evidence, so it advertises no mail write.
pub(super) async fn authenticated_session(server: &MockServer, timeout: Duration) -> EwsSession {
    let settings = ExchangeEwsAccountSettings::new(
        server.url(ENDPOINT_PATH),
        "ada@example.test".to_owned(),
        "EXAMPLE\\ada".to_owned(),
    );
    let transport = EwsTransport::for_mock_server(settings.endpoint(), timeout)
        .expect("synthetic EWS transport starts with the mock server CA");
    let profile = profile_for(&settings, None).expect("synthetic EWS profile is valid");
    let session = EwsSession { profile, transport };
    mock_handshake(server).await;
    let folder_id = FolderId::try_from("synthetic-folder".to_owned()).expect("synthetic folder ID");
    session
        .transport
        .sequence()
        .await
        .execute_xml_with_size(message_sync_request(&folder_id, None))
        .await
        .expect("synthetic NTLM exchange authenticates the connection");
    session
}

async fn mock_handshake(server: &MockServer) {
    let challenge = STANDARD.encode(synthetic_type_two_challenge());
    server
        .mock_async(|when, then| {
            when.method("POST")
                .path(ENDPOINT_PATH)
                .body_includes("SyncFolderItems")
                .header_missing("Authorization");
            then.status(401).header("WWW-Authenticate", "NTLM");
        })
        .await;
    server
        .mock_async(|when, then| {
            when.method("POST")
                .path(ENDPOINT_PATH)
                .body_includes("SyncFolderItems")
                .header_matches("Authorization", r"^NTLM TlRMTVNTUAAB");
            then.status(401)
                .header("WWW-Authenticate", format!("NTLM {challenge}"));
        })
        .await;
    server
        .mock_async(|when, then| {
            when.method("POST")
                .path(ENDPOINT_PATH)
                .body_includes("SyncFolderItems")
                .header_matches("Authorization", r"^NTLM TlRMTVNTUAAD");
            then.status(200).body(SYNC_PAGE);
        })
        .await;
}
