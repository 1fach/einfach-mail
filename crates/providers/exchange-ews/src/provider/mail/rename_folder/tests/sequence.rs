use std::{
    sync::{Arc, Mutex},
    time::Duration,
};

use einfach_mail_application::{
    ExchangeEwsAccountSettings, FolderRenameRequest, MailOperationError, MailProvider,
};
use einfach_mail_domain::{AccountId, FolderDisplayName, FolderId, FolderReference, MailAction};
use ews::server_version::ServerVersionInfo;
use httpmock::{Mock, MockServer};

use crate::{
    provider::{
        ExchangeEwsProvider,
        mail::{
            rename_folder_in_session,
            write_rig::{ENDPOINT_PATH, LONG_TIMEOUT, Reply, authenticated_session},
        },
        session::{EwsSession, profile_for},
        tests::EmptySettingsStore,
    },
    wire::ExchangeProductVersion,
};

pub(super) const UPDATE_SUCCESS: &[u8] = br#"<soap:Envelope xmlns:soap="http://schemas.xmlsoap.org/soap/envelope/">
  <soap:Header />
  <soap:Body xmlns:m="http://schemas.microsoft.com/exchange/services/2006/messages"
             xmlns:t="http://schemas.microsoft.com/exchange/services/2006/types">
    <m:UpdateFolderResponse>
      <m:ResponseMessages>
        <m:UpdateFolderResponseMessage ResponseClass="Success">
          <m:ResponseCode>NoError</m:ResponseCode>
          <m:Folders><t:Folder><t:FolderId Id="synthetic-authoritative-folder-id" /></t:Folder></m:Folders>
        </m:UpdateFolderResponseMessage>
      </m:ResponseMessages>
    </m:UpdateFolderResponse>
  </soap:Body>
</soap:Envelope>"#;

const UPDATE_REJECTED: &[u8] =
    br#"<soap:Envelope xmlns:soap="http://schemas.xmlsoap.org/soap/envelope/">
  <soap:Header />
  <soap:Body xmlns:m="http://schemas.microsoft.com/exchange/services/2006/messages"
             xmlns:t="http://schemas.microsoft.com/exchange/services/2006/types">
    <m:UpdateFolderResponse>
      <m:ResponseMessages>
        <m:UpdateFolderResponseMessage ResponseClass="Error">
          <m:MessageText>Synthetic rename refusal</m:MessageText>
          <m:ResponseCode>ErrorFolderExists</m:ResponseCode>
          <m:DescriptiveLinkKey>0</m:DescriptiveLinkKey>
          <m:Folders />
        </m:UpdateFolderResponseMessage>
      </m:ResponseMessages>
    </m:UpdateFolderResponse>
  </soap:Body>
</soap:Envelope>"#;

const SERVER_BUSY: &[u8] = include_bytes!("../../../../fixtures/throttle-http-500-server-busy.xml");
const INTERNAL_SERVER_ERROR: &[u8] =
    include_bytes!("../../../../fixtures/throttle-update-item-http-200-internal-server-error.xml");
const INTERNAL_SERVER_ERROR_WITH_SERVER_BUSY: &[u8] =
    br#"<s:Envelope xmlns:s="http://schemas.xmlsoap.org/soap/envelope/"
 xmlns:m="http://schemas.microsoft.com/exchange/services/2006/messages"
 xmlns:t="http://schemas.microsoft.com/exchange/services/2006/types">
 <s:Body><m:UpdateFolderResponse><m:ResponseMessages>
  <m:UpdateFolderResponseMessage ResponseClass="Error">
   <m:MessageText>Synthetic throttled response</m:MessageText>
   <m:ResponseCode>ErrorInternalServerError</m:ResponseCode>
   <m:MessageXml><t:ResponseCode>ErrorServerBusy</t:ResponseCode></m:MessageXml>
   <m:Folders />
  </m:UpdateFolderResponseMessage>
 </m:ResponseMessages></m:UpdateFolderResponse></s:Body>
</s:Envelope>"#;
const WARNING_WITH_STANDALONE_SERVER_BUSY: &[u8] =
    br#"<s:Envelope xmlns:s="http://schemas.xmlsoap.org/soap/envelope/"
 xmlns:m="http://schemas.microsoft.com/exchange/services/2006/messages"
 xmlns:t="http://schemas.microsoft.com/exchange/services/2006/types">
 <s:Body><m:UpdateFolderResponse><m:ResponseMessages>
  <m:UpdateFolderResponseMessage ResponseClass="Warning">
   <m:MessageText>Synthetic warning response</m:MessageText>
   <m:ResponseCode>ErrorServerBusy</m:ResponseCode>
   <m:Folders />
  </m:UpdateFolderResponseMessage>
 </m:ResponseMessages></m:UpdateFolderResponse></s:Body>
</s:Envelope>"#;

struct RenameFolderRig {
    server: MockServer,
    requests: Arc<Mutex<Vec<String>>>,
}

impl RenameFolderRig {
    async fn start() -> Self {
        Self {
            server: MockServer::start_async().await,
            requests: Arc::new(Mutex::new(Vec::new())),
        }
    }

    async fn mock_rename_folder(&self, reply: &Reply) -> Mock<'_> {
        let requests = Arc::clone(&self.requests);
        self.server
            .mock_async(|when, then| {
                when.method("POST")
                    .path(ENDPOINT_PATH)
                    .header_missing("Authorization")
                    .body_includes("UpdateFolder")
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

fn rename_request(account: AccountId, name: &str) -> FolderRenameRequest {
    FolderRenameRequest::new(
        folder_reference(account, "synthetic-target-folder-id"),
        FolderDisplayName::new(name.to_owned()).expect("synthetic folder name is valid"),
    )
}

fn expected_request() -> String {
    [
        r#"<?xml version="1.0" encoding="utf-8"?>"#,
        r#"<soap:Envelope xmlns:soap="http://schemas.xmlsoap.org/soap/envelope/" "#,
        r#"xmlns:t="http://schemas.microsoft.com/exchange/services/2006/types">"#,
        r#"<soap:Header><t:RequestServerVersion Version="Exchange2013_SP1"/></soap:Header>"#,
        r#"<soap:Body><UpdateFolder xmlns="http://schemas.microsoft.com/exchange/services/2006/messages">"#,
        r#"<FolderChanges><t:FolderChange><t:FolderId Id="synthetic-target-folder-id"/>"#,
        r#"<t:Updates><t:SetFolderField><t:FieldURI FieldURI="folder:DisplayName"/>"#,
        r#"<t:Folder><t:DisplayName>Renamed Projects</t:DisplayName></t:Folder>"#,
        r#"</t:SetFolderField></t:Updates></t:FolderChange></FolderChanges>"#,
        r#"</UpdateFolder></soap:Body></soap:Envelope>"#,
    ]
    .concat()
}

async fn run_rename_folder<'rig>(
    rig: &'rig RenameFolderRig,
    reply: &Reply,
    name: &str,
    timeout: Duration,
) -> (
    Result<FolderReference, MailOperationError>,
    AccountId,
    Mock<'rig>,
) {
    let session = authenticated_session(&rig.server, timeout).await;
    let account_id = session.profile.id().clone();
    let mock = rig.mock_rename_folder(reply).await;
    let result = rename_folder_in_session(&session, rename_request(account_id.clone(), name)).await;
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
                "<m:UpdateFolderResponseMessage ResponseClass=\"Success\">",
                "<m:ResponseCode>NoError</m:ResponseCode><m:Folders />",
                "</m:UpdateFolderResponseMessage></m:ResponseMessages>"
            ),
        )
        .into_bytes()
}

async fn assert_unknown_response_once(response: &[u8], case: &str) {
    let rig = RenameFolderRig::start().await;
    let (result, _, mock) =
        run_rename_folder(&rig, &Reply::ok(response), "Renamed Projects", LONG_TIMEOUT).await;
    assert_eq!(
        result,
        Err(MailOperationError::FolderWriteOutcomeUnknown),
        "{case}",
    );
    mock.assert_calls_async(1).await;
    assert_eq!(rig.request_bodies().len(), 1, "{case}");
}

#[tokio::test]
async fn ews_rename_folder_malformed_dual_parse_is_unknown_after_one_post() {
    assert_unknown_response_once(b"<not-xml", "malformed typed/raw response").await;
}

#[tokio::test]
async fn ews_rename_folder_serializes_exact_update_folder_request() {
    let rig = RenameFolderRig::start().await;
    let (result, account_id, mock) = run_rename_folder(
        &rig,
        &Reply::ok(UPDATE_SUCCESS),
        "Renamed Projects",
        LONG_TIMEOUT,
    )
    .await;

    assert_eq!(
        result,
        Ok(folder_reference(
            account_id,
            "synthetic-authoritative-folder-id",
        )),
    );
    mock.assert_calls_async(1).await;
    assert_eq!(rig.request_bodies(), [expected_request()]);
}

#[tokio::test]
async fn ews_rename_folder_confirms_one_success_with_nonempty_returned_id() {
    let rig = RenameFolderRig::start().await;
    let (result, account_id, mock) = run_rename_folder(
        &rig,
        &Reply::ok(UPDATE_SUCCESS),
        "Renamed Projects",
        LONG_TIMEOUT,
    )
    .await;

    assert_eq!(
        result,
        Ok(folder_reference(
            account_id,
            "synthetic-authoritative-folder-id",
        )),
        "the response ID is authoritative even when it differs from the request ID",
    );
    mock.assert_calls_async(1).await;
    assert_eq!(rig.request_bodies().len(), 1);
}

#[tokio::test]
async fn ews_rename_folder_maps_one_matching_error() {
    let rig = RenameFolderRig::start().await;
    let (result, _, mock) = run_rename_folder(
        &rig,
        &Reply::ok(UPDATE_REJECTED),
        "Renamed Projects",
        LONG_TIMEOUT,
    )
    .await;

    assert_eq!(result, Err(MailOperationError::InvalidResponse));
    mock.assert_calls_async(1).await;
    assert_eq!(rig.request_bodies().len(), 1);
}

#[tokio::test]
async fn ews_rename_folder_treats_ambiguous_responses_as_unknown_without_replay() {
    let warning = mutated(
        UPDATE_SUCCESS,
        "ResponseClass=\"Success\"",
        "ResponseClass=\"Warning\"",
    );
    let missing_response = mutated(
        UPDATE_SUCCESS,
        "<m:UpdateFolderResponseMessage ResponseClass=\"Success\">",
        "",
    );
    let missing_folder = mutated(
        UPDATE_SUCCESS,
        "<m:Folders><t:Folder><t:FolderId Id=\"synthetic-authoritative-folder-id\" /></t:Folder></m:Folders>",
        "<m:Folders />",
    );
    let extra_folder = mutated(
        UPDATE_SUCCESS,
        "</m:Folders>",
        "<t:Folder><t:FolderId Id=\"synthetic-extra-folder-id\" /></t:Folder></m:Folders>",
    );
    let extra_id = mutated(
        UPDATE_SUCCESS,
        "<t:FolderId Id=\"synthetic-authoritative-folder-id\" />",
        concat!(
            "<t:FolderId Id=\"synthetic-authoritative-folder-id\" />",
            "<t:FolderId Id=\"synthetic-extra-folder-id\" />"
        ),
    );
    let malformed = b"<not-xml".as_slice();
    let multiple_responses = append_success_response(UPDATE_SUCCESS);

    for (case, response) in [
        ("warning", warning.as_slice()),
        ("missing response", missing_response.as_slice()),
        ("multiple responses", multiple_responses.as_slice()),
        ("missing folder", missing_folder.as_slice()),
        ("extra folder", extra_folder.as_slice()),
        ("extra folder ID", extra_id.as_slice()),
        ("malformed response", malformed),
    ] {
        assert_unknown_response_once(response, case).await;
    }
}

#[tokio::test]
async fn ews_rename_folder_warning_with_standalone_server_busy_is_unknown_without_replay() {
    let rig = RenameFolderRig::start().await;
    let (result, _, mock) = run_rename_folder(
        &rig,
        &Reply::ok(WARNING_WITH_STANDALONE_SERVER_BUSY),
        "Renamed Projects",
        LONG_TIMEOUT,
    )
    .await;

    assert_eq!(
        result,
        Err(MailOperationError::FolderWriteOutcomeUnknown),
        "a warning with standalone ErrorServerBusy leaves the dispatched Rename uncertain",
    );
    mock.assert_calls_async(1).await;
    assert_eq!(rig.request_bodies(), [expected_request()]);
}

#[tokio::test]
async fn ews_rename_folder_success_requires_nonempty_returned_id() {
    let missing_id = mutated(
        UPDATE_SUCCESS,
        "<t:FolderId Id=\"synthetic-authoritative-folder-id\" />",
        "",
    );
    let empty_id = mutated(UPDATE_SUCCESS, "synthetic-authoritative-folder-id", "");

    for (case, response) in [
        ("missing returned folder ID", missing_id.as_slice()),
        ("empty returned folder ID", empty_id.as_slice()),
    ] {
        assert_unknown_response_once(response, case).await;
    }
}

#[tokio::test]
async fn ews_rename_folder_throttles_are_failed_once_without_replay() {
    let with_busy = Reply::ok(INTERNAL_SERVER_ERROR_WITH_SERVER_BUSY);
    let cases: [(&str, Reply); 4] = [
        ("HTTP 500 ErrorServerBusy", Reply::status(500, SERVER_BUSY)),
        ("HTTP 503", Reply::status(503, b"")),
        (
            "HTTP 200 ErrorInternalServerError without inner ErrorServerBusy",
            Reply::ok(INTERNAL_SERVER_ERROR),
        ),
        (
            "HTTP 200 ErrorInternalServerError with inner ErrorServerBusy",
            with_busy,
        ),
    ];

    for (case, reply) in cases {
        let rig = RenameFolderRig::start().await;
        let (result, _, mock) =
            run_rename_folder(&rig, &reply, "Renamed Projects", LONG_TIMEOUT).await;

        assert!(
            matches!(result, Err(MailOperationError::RateLimited { .. })),
            "{case}: {result:?}",
        );
        mock.assert_calls_async(1).await;
        assert_eq!(rig.request_bodies().len(), 1, "{case}");
    }
}

#[tokio::test]
async fn ews_rename_folder_dispatch_loss_is_unknown_without_replay() {
    let rig = RenameFolderRig::start().await;
    let mut delayed = Reply::ok(UPDATE_SUCCESS);
    delayed.delay = Some(Duration::from_secs(3));
    let (result, _, mock) =
        run_rename_folder(&rig, &delayed, "Renamed Projects", Duration::from_secs(1)).await;

    assert_eq!(result, Err(MailOperationError::FolderWriteOutcomeUnknown));
    mock.assert_calls_async(1).await;
    assert_eq!(rig.request_bodies().len(), 1);
}

fn supported_version() -> ExchangeProductVersion {
    ExchangeProductVersion::from_server_version_info(&ServerVersionInfo {
        major_version: Some("15".to_owned()),
        minor_version: Some("0".to_owned()),
        major_build_number: Some("847".to_owned()),
        minor_build_number: Some("32".to_owned()),
        version: Some("Exchange2013_SP1".to_owned()),
    })
    .expect("synthetic Exchange product version parses")
}

#[tokio::test]
async fn ews_rename_folder_is_refused_without_capability_before_request() {
    let rig = RenameFolderRig::start().await;
    let authenticated = authenticated_session(&rig.server, LONG_TIMEOUT).await;
    let settings = ExchangeEwsAccountSettings::new(
        rig.server.url(ENDPOINT_PATH),
        "synthetic-user@example.test".to_owned(),
        "EXAMPLE\\synthetic-user".to_owned(),
    );
    let profile = profile_for(&settings, Some(supported_version()))
        .expect("synthetic supported EWS profile is valid");
    let account_id = profile.id().clone();
    let provider = ExchangeEwsProvider::new(EmptySettingsStore);
    *provider.session.write().await = Some(Arc::new(EwsSession {
        profile,
        transport: authenticated.transport,
    }));
    let mock = rig.mock_rename_folder(&Reply::status(503, b"")).await;

    assert!(
        !provider
            .mail_capabilities(&account_id)
            .await
            .expect("EWS capabilities are available")
            .supports(MailAction::RenameFolder),
    );
    assert_eq!(
        provider
            .rename_folder(
                &account_id,
                rename_request(account_id.clone(), "Renamed Projects"),
                folder_reference(account_id.clone(), "synthetic-parent-folder-id"),
            )
            .await,
        Err(MailOperationError::UnsupportedOperation),
    );
    mock.assert_calls_async(0).await;
    assert!(rig.request_bodies().is_empty());
}

#[tokio::test]
async fn ews_rename_folder_rejects_foreign_account_context_before_request() {
    let rig = RenameFolderRig::start().await;
    let authenticated = authenticated_session(&rig.server, LONG_TIMEOUT).await;
    let settings = ExchangeEwsAccountSettings::new(
        rig.server.url(ENDPOINT_PATH),
        "synthetic-user@example.test".to_owned(),
        "EXAMPLE\\synthetic-user".to_owned(),
    );
    let profile = profile_for(&settings, Some(supported_version()))
        .expect("synthetic supported EWS profile is valid");
    let account_id = profile.id().clone();
    let provider = ExchangeEwsProvider::new(EmptySettingsStore);
    *provider.session.write().await = Some(Arc::new(EwsSession {
        profile,
        transport: authenticated.transport,
    }));
    let mock = rig.mock_rename_folder(&Reply::status(503, b"")).await;
    let other_account = AccountId::try_from("synthetic-other-account".to_owned())
        .expect("synthetic account ID is valid");

    assert_eq!(
        provider
            .rename_folder(
                &account_id,
                rename_request(other_account.clone(), "Renamed Projects"),
                folder_reference(account_id.clone(), "synthetic-parent-folder-id"),
            )
            .await,
        Err(MailOperationError::AccountMismatch),
    );
    assert_eq!(
        provider
            .rename_folder(
                &account_id,
                rename_request(account_id.clone(), "Renamed Projects"),
                folder_reference(other_account, "synthetic-parent-folder-id"),
            )
            .await,
        Err(MailOperationError::AccountMismatch),
    );
    mock.assert_calls_async(0).await;
    assert!(rig.request_bodies().is_empty());
}
