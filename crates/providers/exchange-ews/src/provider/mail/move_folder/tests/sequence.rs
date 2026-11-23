use std::{
    sync::{Arc, Mutex},
    time::Duration,
};

use einfach_mail_application::{
    ExchangeEwsAccountSettings, FolderMoveRequest, MailOperationError, MailProvider,
};
use einfach_mail_domain::{AccountId, FolderId, FolderReference, MailAction};
use httpmock::{Mock, MockServer};

use crate::{
    provider::{
        ExchangeEwsProvider,
        mail::{
            move_folder_in_session,
            write_rig::{ENDPOINT_PATH, LONG_TIMEOUT, Reply, authenticated_session},
        },
        session::{EwsSession, profile_for},
        tests::EmptySettingsStore,
    },
    wire::ExchangeProductVersion,
};

pub(super) const MOVE_SUCCESS: &[u8] = br#"<soap:Envelope xmlns:soap="http://schemas.xmlsoap.org/soap/envelope/">
  <soap:Header />
  <soap:Body xmlns:m="http://schemas.microsoft.com/exchange/services/2006/messages"
             xmlns:t="http://schemas.microsoft.com/exchange/services/2006/types">
    <m:MoveFolderResponse>
      <m:ResponseMessages>
        <m:MoveFolderResponseMessage ResponseClass="Success">
          <m:ResponseCode>NoError</m:ResponseCode>
          <m:Folders><t:Folder><t:FolderId Id="synthetic-returned-folder-id" /></t:Folder></m:Folders>
        </m:MoveFolderResponseMessage>
      </m:ResponseMessages>
    </m:MoveFolderResponse>
  </soap:Body>
</soap:Envelope>"#;

const MOVE_REJECTED: &[u8] =
    br#"<soap:Envelope xmlns:soap="http://schemas.xmlsoap.org/soap/envelope/">
  <soap:Header />
  <soap:Body xmlns:m="http://schemas.microsoft.com/exchange/services/2006/messages"
             xmlns:t="http://schemas.microsoft.com/exchange/services/2006/types">
    <m:MoveFolderResponse>
      <m:ResponseMessages>
        <m:MoveFolderResponseMessage ResponseClass="Error">
          <m:MessageText>Synthetic move refusal</m:MessageText>
          <m:ResponseCode>ErrorMoveDistinguishedFolder</m:ResponseCode>
          <m:DescriptiveLinkKey>0</m:DescriptiveLinkKey>
          <m:Folders />
        </m:MoveFolderResponseMessage>
      </m:ResponseMessages>
    </m:MoveFolderResponse>
  </soap:Body>
</soap:Envelope>"#;

const WARNING_WITH_SERVER_BUSY: &[u8] =
    br#"<soap:Envelope xmlns:soap="http://schemas.xmlsoap.org/soap/envelope/">
  <soap:Header />
  <soap:Body xmlns:m="http://schemas.microsoft.com/exchange/services/2006/messages"
             xmlns:t="http://schemas.microsoft.com/exchange/services/2006/types">
    <m:MoveFolderResponse>
      <m:ResponseMessages>
        <m:MoveFolderResponseMessage ResponseClass="Warning">
          <m:MessageText>Synthetic warning response</m:MessageText>
          <m:ResponseCode>ErrorServerBusy</m:ResponseCode>
          <m:Folders />
        </m:MoveFolderResponseMessage>
      </m:ResponseMessages>
    </m:MoveFolderResponse>
  </soap:Body>
</soap:Envelope>"#;

const HTTP_200_INTERNAL_SERVER_ERROR: &[u8] =
    br#"<soap:Envelope xmlns:soap="http://schemas.xmlsoap.org/soap/envelope/">
  <soap:Header />
  <soap:Body xmlns:m="http://schemas.microsoft.com/exchange/services/2006/messages"
             xmlns:t="http://schemas.microsoft.com/exchange/services/2006/types">
    <m:MoveFolderResponse>
      <m:ResponseMessages>
        <m:MoveFolderResponseMessage ResponseClass="Error">
          <m:MessageText>Synthetic throttled response</m:MessageText>
          <m:ResponseCode>ErrorInternalServerError</m:ResponseCode>
          <m:Folders />
        </m:MoveFolderResponseMessage>
      </m:ResponseMessages>
    </m:MoveFolderResponse>
  </soap:Body>
</soap:Envelope>"#;

const HTTP_200_INTERNAL_SERVER_ERROR_WITH_SERVER_BUSY: &[u8] =
    br#"<soap:Envelope xmlns:soap="http://schemas.xmlsoap.org/soap/envelope/">
  <soap:Header />
  <soap:Body xmlns:m="http://schemas.microsoft.com/exchange/services/2006/messages"
             xmlns:t="http://schemas.microsoft.com/exchange/services/2006/types">
    <m:MoveFolderResponse>
      <m:ResponseMessages>
        <m:MoveFolderResponseMessage ResponseClass="Error">
          <m:MessageText>Synthetic throttled response</m:MessageText>
          <m:ResponseCode>ErrorInternalServerError</m:ResponseCode>
          <m:MessageXml><t:ResponseCode>ErrorServerBusy</t:ResponseCode></m:MessageXml>
          <m:Folders />
        </m:MoveFolderResponseMessage>
      </m:ResponseMessages>
    </m:MoveFolderResponse>
  </soap:Body>
</soap:Envelope>"#;

struct MoveFolderRig {
    server: MockServer,
    requests: Arc<Mutex<Vec<String>>>,
}

impl MoveFolderRig {
    async fn start() -> Self {
        Self {
            server: MockServer::start_async().await,
            requests: Arc::new(Mutex::new(Vec::new())),
        }
    }

    async fn mock_move_folder(&self, reply: &Reply) -> Mock<'_> {
        let requests = Arc::clone(&self.requests);
        self.server
            .mock_async(|when, then| {
                when.method("POST")
                    .path(ENDPOINT_PATH)
                    .header_missing("Authorization")
                    .body_includes("MoveFolder")
                    .is_true(move |request| {
                        requests
                            .lock()
                            .expect("synthetic request log lock")
                            .push(request.body_string());
                        true
                    });
                reply.respond(then);
            })
            .await
    }

    fn request_bodies(&self) -> Vec<String> {
        self.requests
            .lock()
            .expect("synthetic request log lock")
            .clone()
    }
}

fn folder_id(value: &str) -> FolderId {
    FolderId::try_from(value.to_owned()).expect("synthetic folder ID is non-empty")
}

fn folder_reference(account: AccountId, id: &str) -> FolderReference {
    FolderReference::new(account, folder_id(id))
}

fn move_request(account: AccountId) -> FolderMoveRequest {
    FolderMoveRequest::new(
        folder_reference(account.clone(), "synthetic-source-folder-id"),
        folder_reference(account, "synthetic-destination-folder-id"),
    )
}

fn expected_request() -> String {
    [
        r#"<?xml version="1.0" encoding="utf-8"?>"#,
        r#"<soap:Envelope xmlns:soap="http://schemas.xmlsoap.org/soap/envelope/" "#,
        r#"xmlns:t="http://schemas.microsoft.com/exchange/services/2006/types">"#,
        r#"<soap:Header><t:RequestServerVersion Version="Exchange2013_SP1"/></soap:Header>"#,
        r#"<soap:Body><MoveFolder xmlns="http://schemas.microsoft.com/exchange/services/2006/messages">"#,
        r#"<ToFolderId><t:FolderId Id="synthetic-destination-folder-id"/></ToFolderId>"#,
        r#"<FolderIds><t:FolderId Id="synthetic-source-folder-id"/></FolderIds>"#,
        r#"</MoveFolder></soap:Body></soap:Envelope>"#,
    ]
    .concat()
}

async fn run_move_folder<'rig>(
    rig: &'rig MoveFolderRig,
    reply: &Reply,
    timeout: Duration,
) -> (
    Result<FolderReference, MailOperationError>,
    AccountId,
    Mock<'rig>,
) {
    let session = authenticated_session(&rig.server, timeout).await;
    let account_id = session.profile.id().clone();
    let mock = rig.mock_move_folder(reply).await;
    let result = move_folder_in_session(&session, move_request(account_id.clone())).await;
    (result, account_id, mock)
}

fn mutated(document: &[u8], needle: &str, replacement: &str) -> Vec<u8> {
    let document = String::from_utf8(document.to_vec()).expect("synthetic response is UTF-8");
    assert!(document.contains(needle), "response contains {needle}");
    document.replace(needle, replacement).into_bytes()
}

fn append_success_response(document: &[u8]) -> Vec<u8> {
    let document = String::from_utf8(document.to_vec()).expect("synthetic response is UTF-8");
    document
        .replace(
            "</m:ResponseMessages>",
            concat!(
                "<m:MoveFolderResponseMessage ResponseClass=\"Success\">",
                "<m:ResponseCode>NoError</m:ResponseCode><m:Folders />",
                "</m:MoveFolderResponseMessage></m:ResponseMessages>"
            ),
        )
        .into_bytes()
}

async fn assert_unknown_response_once(response: &[u8], case: &str) {
    let rig = MoveFolderRig::start().await;
    let (result, _, mock) = run_move_folder(&rig, &Reply::ok(response), LONG_TIMEOUT).await;
    assert_eq!(
        result,
        Err(MailOperationError::FolderWriteOutcomeUnknown),
        "{case}",
    );
    mock.assert_calls_async(1).await;
    assert_eq!(rig.request_bodies().len(), 1, "{case}");
}

#[tokio::test]
async fn ews_move_folder_serializes_exact_source_and_destination_ids() {
    let rig = MoveFolderRig::start().await;
    let (result, _, mock) = run_move_folder(&rig, &Reply::ok(MOVE_SUCCESS), LONG_TIMEOUT).await;

    assert!(result.is_ok(), "the synthetic move response confirms");
    mock.assert_calls_async(1).await;
    let requests = rig.request_bodies();
    let [request] = requests.as_slice() else {
        panic!("one MoveFolder POST was dispatched");
    };
    assert_eq!(request, &expected_request());
    assert_eq!(request.matches("<FolderIds>").count(), 1);
    assert_eq!(request.matches("<t:FolderId").count(), 2);
    assert!(!request.contains("ChangeKey"));
}

#[tokio::test]
async fn ews_move_folder_success_returns_authoritative_changed_id() {
    let rig = MoveFolderRig::start().await;
    let (result, account_id, mock) =
        run_move_folder(&rig, &Reply::ok(MOVE_SUCCESS), LONG_TIMEOUT).await;

    assert_eq!(
        result,
        Ok(folder_reference(account_id, "synthetic-returned-folder-id")),
    );
    mock.assert_calls_async(1).await;
    assert_eq!(rig.request_bodies().len(), 1);
}

#[tokio::test]
async fn ews_move_folder_matching_error_is_a_definite_refusal() {
    let rig = MoveFolderRig::start().await;
    let (result, _, mock) = run_move_folder(&rig, &Reply::ok(MOVE_REJECTED), LONG_TIMEOUT).await;

    assert_eq!(result, Err(MailOperationError::InvalidResponse));
    mock.assert_calls_async(1).await;
    assert_eq!(rig.request_bodies().len(), 1);
}

#[tokio::test]
async fn ews_move_folder_warning_is_unknown() {
    for (case, response) in [
        ("warning", MOVE_SUCCESS),
        (
            "warning with standalone ErrorServerBusy",
            WARNING_WITH_SERVER_BUSY,
        ),
    ] {
        let warning = if case == "warning" {
            mutated(
                MOVE_SUCCESS,
                "ResponseClass=\"Success\"",
                "ResponseClass=\"Warning\"",
            )
        } else {
            response.to_vec()
        };
        assert_unknown_response_once(&warning, case).await;
    }
}

#[tokio::test]
async fn ews_move_folder_missing_or_extra_response_or_folder_is_unknown() {
    let missing_response = mutated(
        MOVE_SUCCESS,
        "<m:MoveFolderResponseMessage ResponseClass=\"Success\">",
        "",
    );
    let missing_response = mutated(&missing_response, "</m:MoveFolderResponseMessage>", "");
    let multiple_responses = append_success_response(MOVE_SUCCESS);
    let missing_folder = mutated(
        MOVE_SUCCESS,
        "<m:Folders><t:Folder><t:FolderId Id=\"synthetic-returned-folder-id\" /></t:Folder></m:Folders>",
        "<m:Folders />",
    );
    let extra_folder = mutated(
        MOVE_SUCCESS,
        "</m:Folders>",
        "<t:Folder><t:FolderId Id=\"synthetic-extra-folder-id\" /></t:Folder></m:Folders>",
    );

    for (case, response) in [
        ("missing response", missing_response.as_slice()),
        ("multiple responses", multiple_responses.as_slice()),
        ("missing folder", missing_folder.as_slice()),
        ("extra folder", extra_folder.as_slice()),
    ] {
        assert_unknown_response_once(response, case).await;
    }
}

#[tokio::test]
async fn ews_move_folder_missing_or_empty_returned_id_is_unknown() {
    let missing_id = mutated(
        MOVE_SUCCESS,
        "<t:FolderId Id=\"synthetic-returned-folder-id\" />",
        "",
    );
    let empty_id = mutated(MOVE_SUCCESS, "synthetic-returned-folder-id", "");

    for (case, response) in [
        ("missing returned folder ID", missing_id.as_slice()),
        ("empty returned folder ID", empty_id.as_slice()),
    ] {
        assert_unknown_response_once(response, case).await;
    }
}

#[tokio::test]
async fn ews_move_folder_malformed_response_is_unknown() {
    assert_unknown_response_once(b"<not-xml", "malformed response").await;
}

#[tokio::test]
async fn ews_move_folder_throttle_shapes_are_unknown_without_replay() {
    let server_busy = include_bytes!("../../../../fixtures/throttle-http-500-server-busy.xml");
    let cases: [(&str, Reply); 4] = [
        ("HTTP 500 ErrorServerBusy", Reply::status(500, server_busy)),
        ("HTTP 503", Reply::status(503, b"")),
        (
            "HTTP 200 ErrorInternalServerError without inner ErrorServerBusy",
            Reply::ok(HTTP_200_INTERNAL_SERVER_ERROR),
        ),
        (
            "HTTP 200 ErrorInternalServerError with inner ErrorServerBusy",
            Reply::ok(HTTP_200_INTERNAL_SERVER_ERROR_WITH_SERVER_BUSY),
        ),
    ];

    for (case, reply) in cases {
        let rig = MoveFolderRig::start().await;
        let (result, _, mock) = run_move_folder(&rig, &reply, LONG_TIMEOUT).await;

        assert_eq!(
            result,
            Err(MailOperationError::FolderWriteOutcomeUnknown),
            "{case}",
        );
        mock.assert_calls_async(1).await;
        assert_eq!(rig.request_bodies().len(), 1, "{case}");
    }
}

#[tokio::test]
async fn ews_move_folder_connection_close_is_unknown_without_replay() {
    let rig = MoveFolderRig::start().await;
    let mut delayed = Reply::ok(MOVE_SUCCESS);
    delayed.delay = Some(Duration::from_secs(3));
    let (result, _, mock) = run_move_folder(&rig, &delayed, Duration::from_secs(1)).await;

    assert_eq!(result, Err(MailOperationError::FolderWriteOutcomeUnknown));
    mock.assert_calls_async(1).await;
    assert_eq!(rig.request_bodies().len(), 1);
}

fn supported_version() -> ExchangeProductVersion {
    ExchangeProductVersion::from_server_version_info(&ews::server_version::ServerVersionInfo {
        major_version: Some("15".to_owned()),
        minor_version: Some("0".to_owned()),
        major_build_number: Some("847".to_owned()),
        minor_build_number: Some("32".to_owned()),
        version: Some("Exchange2013_SP1".to_owned()),
    })
    .expect("synthetic Exchange product version parses")
}

async fn provider_with_server_version(
    rig: &MoveFolderRig,
    server_version: Option<ExchangeProductVersion>,
) -> (ExchangeEwsProvider<EmptySettingsStore>, AccountId) {
    let authenticated = authenticated_session(&rig.server, LONG_TIMEOUT).await;
    let settings = ExchangeEwsAccountSettings::new(
        rig.server.url(ENDPOINT_PATH),
        "ada@example.test".to_owned(),
        "EXAMPLE\\ada".to_owned(),
    );
    let profile = profile_for(&settings, server_version).expect("synthetic EWS profile is valid");
    let account_id = profile.id().clone();
    let provider = ExchangeEwsProvider::new(EmptySettingsStore);
    *provider.session.write().await = Some(Arc::new(EwsSession {
        profile,
        transport: authenticated.transport,
    }));
    (provider, account_id)
}

#[tokio::test]
async fn ews_move_folder_refuses_before_dispatch_without_capability() {
    let rig = MoveFolderRig::start().await;
    let (provider, account_id) = provider_with_server_version(&rig, None).await;
    let mock = rig.mock_move_folder(&Reply::status(503, b"")).await;

    assert!(
        !provider
            .mail_capabilities(&account_id)
            .await
            .expect("EWS capabilities are available")
            .supports(MailAction::MoveFolder),
    );
    assert_eq!(
        provider
            .move_folder(&account_id, move_request(account_id.clone()))
            .await,
        Err(MailOperationError::UnsupportedOperation),
    );
    mock.assert_calls_async(0).await;
    assert!(rig.request_bodies().is_empty());
}

#[tokio::test]
async fn ews_move_folder_rejects_foreign_account_context_before_request() {
    let rig = MoveFolderRig::start().await;
    let (provider, account_id) =
        provider_with_server_version(&rig, Some(supported_version())).await;
    let mock = rig.mock_move_folder(&Reply::status(503, b"")).await;
    let other_account = AccountId::try_from("synthetic-other-account".to_owned())
        .expect("synthetic account ID is valid");
    let request = FolderMoveRequest::new(
        folder_reference(other_account, "synthetic-source-folder-id"),
        folder_reference(account_id.clone(), "synthetic-destination-folder-id"),
    );

    assert_eq!(
        provider.move_folder(&account_id, request).await,
        Err(MailOperationError::AccountMismatch),
    );
    mock.assert_calls_async(0).await;
    assert!(rig.request_bodies().is_empty());
}
