use std::{
    sync::{Arc, Mutex},
    time::Duration,
};

use einfach_mail_application::{
    ExchangeEwsAccountSettings, FolderCreateRequest, MailOperationError, MailProvider,
};
use einfach_mail_domain::{AccountId, FolderDisplayName, FolderId, FolderReference, MailAction};
use ews::server_version::ServerVersionInfo;
use httpmock::{Mock, MockServer};

use crate::{
    provider::{
        ExchangeEwsProvider,
        mail::{
            create_folder_in_session,
            write_rig::{ENDPOINT_PATH, LONG_TIMEOUT, Reply, authenticated_session},
        },
        session::{EwsSession, profile_for},
        tests::EmptySettingsStore,
    },
    wire::ExchangeProductVersion,
};

use super::{
    CREATE_REJECTED, CREATE_ROOT_SUCCESS, CREATE_SUCCESS, parent_folder,
    wrong_messages_namespace_response, wrong_nested_parent_id_namespace_response,
    wrong_types_namespace_response,
};

const SERVER_BUSY: &[u8] = include_bytes!("../../../../fixtures/throttle-http-500-server-busy.xml");
const INTERNAL_SERVER_ERROR: &[u8] =
    include_bytes!("../../../../fixtures/throttle-update-item-http-200-internal-server-error.xml");

struct CreateFolderRig {
    server: MockServer,
    requests: Arc<Mutex<Vec<String>>>,
}

impl CreateFolderRig {
    async fn start() -> Self {
        Self {
            server: MockServer::start_async().await,
            requests: Arc::new(Mutex::new(Vec::new())),
        }
    }

    async fn mock_create_folder(&self, reply: &Reply) -> Mock<'_> {
        let requests = Arc::clone(&self.requests);
        self.server
            .mock_async(|when, then| {
                when.method("POST")
                    .path(ENDPOINT_PATH)
                    .header_missing("Authorization")
                    .body_includes("CreateFolder")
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

fn display_name(value: &str) -> FolderDisplayName {
    FolderDisplayName::new(value.to_owned()).expect("synthetic folder name is valid")
}

fn create_request(parent: Option<FolderReference>, name: &str) -> FolderCreateRequest {
    FolderCreateRequest::new(parent, display_name(name))
}

fn folder_id(value: &str) -> FolderId {
    FolderId::try_from(value.to_owned()).expect("synthetic folder ID is non-empty")
}

fn expected_root_request() -> String {
    [
        r#"<?xml version="1.0" encoding="utf-8"?>"#,
        r#"<soap:Envelope xmlns:soap="http://schemas.xmlsoap.org/soap/envelope/" "#,
        r#"xmlns:t="http://schemas.microsoft.com/exchange/services/2006/types">"#,
        r#"<soap:Header><t:RequestServerVersion Version="Exchange2013_SP1"/></soap:Header>"#,
        r#"<soap:Body><CreateFolder xmlns="http://schemas.microsoft.com/exchange/services/2006/messages">"#,
        r#"<ParentFolderId><t:DistinguishedFolderId Id="msgfolderroot"></t:DistinguishedFolderId></ParentFolderId>"#,
        r#"<Folders><t:Folder><t:FolderClass>IPF.Note</t:FolderClass><t:DisplayName>Projects</t:DisplayName></t:Folder></Folders>"#,
        r#"</CreateFolder></soap:Body></soap:Envelope>"#,
    ]
    .concat()
}

fn expected_child_request() -> String {
    [
        r#"<?xml version="1.0" encoding="utf-8"?>"#,
        r#"<soap:Envelope xmlns:soap="http://schemas.xmlsoap.org/soap/envelope/" "#,
        r#"xmlns:t="http://schemas.microsoft.com/exchange/services/2006/types">"#,
        r#"<soap:Header><t:RequestServerVersion Version="Exchange2013_SP1"/></soap:Header>"#,
        r#"<soap:Body><CreateFolder xmlns="http://schemas.microsoft.com/exchange/services/2006/messages">"#,
        r#"<ParentFolderId><t:FolderId Id="synthetic-parent-folder-id"/></ParentFolderId>"#,
        r#"<Folders><t:Folder><t:FolderClass>IPF.Note</t:FolderClass><t:DisplayName>Subfolder</t:DisplayName></t:Folder></Folders>"#,
        r#"</CreateFolder></soap:Body></soap:Envelope>"#,
    ]
    .concat()
}

async fn run_create_folder<'rig>(
    rig: &'rig CreateFolderRig,
    reply: &Reply,
    request: FolderCreateRequest,
    timeout: Duration,
) -> (
    Result<FolderReference, MailOperationError>,
    AccountId,
    Mock<'rig>,
) {
    let session = authenticated_session(&rig.server, timeout).await;
    let account_id = session.profile.id().clone();
    let mock = rig.mock_create_folder(reply).await;
    let result = create_folder_in_session(&session, request).await;
    (result, account_id, mock)
}

async fn assert_unknown_create_folder_response_once(
    response: &[u8],
    request: FolderCreateRequest,
    case: &str,
) {
    let rig = CreateFolderRig::start().await;
    let (result, _, mock) =
        run_create_folder(&rig, &Reply::ok(response), request, LONG_TIMEOUT).await;

    assert_eq!(
        result,
        Err(MailOperationError::FolderWriteOutcomeUnknown),
        "{case}",
    );
    mock.assert_calls_async(1).await;
    assert_eq!(rig.request_bodies().len(), 1, "{case}");
}

#[tokio::test]
async fn ews_create_folder_root_request_uses_msgfolderroot_and_confirms_id() {
    let rig = CreateFolderRig::start().await;
    let (result, account_id, mock) = run_create_folder(
        &rig,
        &Reply::ok(CREATE_ROOT_SUCCESS),
        create_request(None, "Projects"),
        LONG_TIMEOUT,
    )
    .await;

    assert_eq!(
        result,
        Ok(FolderReference::new(
            account_id,
            folder_id("synthetic-created-folder-id"),
        )),
    );
    mock.assert_calls_async(1).await;
    assert_eq!(rig.request_bodies(), [expected_root_request()]);
}

#[tokio::test]
async fn ews_create_folder_child_request_uses_parent_id_and_confirms_matching_response() {
    let rig = CreateFolderRig::start().await;
    let (result, account_id, mock) = run_create_folder(
        &rig,
        &Reply::ok(CREATE_SUCCESS),
        create_request(Some(parent_folder()), "Subfolder"),
        LONG_TIMEOUT,
    )
    .await;

    assert_eq!(
        result,
        Ok(FolderReference::new(
            account_id,
            folder_id("synthetic-created-folder-id"),
        )),
    );
    mock.assert_calls_async(1).await;
    assert_eq!(rig.request_bodies(), [expected_child_request()]);
}

#[tokio::test]
async fn ews_create_folder_maps_a_matching_explicit_error_to_a_known_failure() {
    let rig = CreateFolderRig::start().await;
    let (result, _, mock) = run_create_folder(
        &rig,
        &Reply::ok(CREATE_REJECTED),
        create_request(None, "Projects"),
        LONG_TIMEOUT,
    )
    .await;

    assert_eq!(result, Err(MailOperationError::InvalidResponse));
    mock.assert_calls_async(1).await;
    assert_eq!(rig.request_bodies().len(), 1);
}

#[tokio::test]
async fn ews_create_folder_keeps_ambiguous_responses_unknown_without_replay() {
    let warning = String::from_utf8(CREATE_ROOT_SUCCESS.to_vec())
        .expect("synthetic response is UTF-8")
        .replace("ResponseClass=\"Success\"", "ResponseClass=\"Warning\"")
        .into_bytes();
    let empty_id = String::from_utf8(CREATE_ROOT_SUCCESS.to_vec())
        .expect("synthetic response is UTF-8")
        .replace("synthetic-created-folder-id", "")
        .into_bytes();
    let malformed = b"<not-xml".as_slice();
    for (case, response) in [
        ("warning", warning.as_slice()),
        ("empty ID", empty_id.as_slice()),
        ("malformed response", malformed),
    ] {
        let rig = CreateFolderRig::start().await;
        let (result, _, mock) = run_create_folder(
            &rig,
            &Reply::ok(response),
            create_request(None, "Projects"),
            LONG_TIMEOUT,
        )
        .await;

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
async fn ews_create_folder_wrong_namespaces_are_unknown_after_one_post() {
    for (case, response) in [
        (
            "wrong messages namespace",
            wrong_messages_namespace_response(),
        ),
        ("wrong types namespace", wrong_types_namespace_response()),
    ] {
        assert_unknown_create_folder_response_once(
            &response,
            create_request(None, "Projects"),
            case,
        )
        .await;
    }
}

#[tokio::test]
async fn ews_create_folder_wrong_nested_parent_id_namespace_is_unknown_after_one_post() {
    let response = wrong_nested_parent_id_namespace_response();
    assert_unknown_create_folder_response_once(
        &response,
        create_request(Some(parent_folder()), "Subfolder"),
        "wrong nested ParentFolderId namespace",
    )
    .await;
}

#[tokio::test]
async fn ews_create_folder_transport_uncertainty_and_throttles_are_unknown_once() {
    let mut timeout_reply = Reply::ok(CREATE_ROOT_SUCCESS);
    timeout_reply.delay = Some(Duration::from_secs(3));
    let cases: [(&str, Reply, Duration); 4] = [
        (
            "HTTP 500 ServerBusy",
            Reply::status(500, SERVER_BUSY),
            LONG_TIMEOUT,
        ),
        ("HTTP 503", Reply::status(503, b""), LONG_TIMEOUT),
        (
            "HTTP 200 InternalServerError",
            Reply::ok(INTERNAL_SERVER_ERROR),
            LONG_TIMEOUT,
        ),
        (
            "post-dispatch timeout",
            timeout_reply,
            Duration::from_secs(1),
        ),
    ];

    for (case, reply, timeout) in cases {
        let rig = CreateFolderRig::start().await;
        let (result, _, mock) =
            run_create_folder(&rig, &reply, create_request(None, "Projects"), timeout).await;

        assert_eq!(
            result,
            Err(MailOperationError::FolderWriteOutcomeUnknown),
            "{case}",
        );
        mock.assert_calls_async(1).await;
        assert_eq!(rig.request_bodies().len(), 1, "{case}");
    }
}

fn product_version(build: (&str, &str)) -> ExchangeProductVersion {
    ExchangeProductVersion::from_server_version_info(&ServerVersionInfo {
        major_version: Some("15".to_owned()),
        minor_version: Some("0".to_owned()),
        major_build_number: Some(build.0.to_owned()),
        minor_build_number: Some(build.1.to_owned()),
        version: Some("Exchange2013_SP1".to_owned()),
    })
    .expect("synthetic Exchange product version parses")
}

#[tokio::test]
async fn ews_create_folder_capability_stays_off_and_refuses_before_soap() {
    for (case, version) in [
        ("unknown build", None),
        ("below minimum", Some(product_version(("847", "31")))),
        (
            "earlier Exchange 2013 build",
            Some(product_version(("516", "32"))),
        ),
    ] {
        let rig = CreateFolderRig::start().await;
        let authenticated = authenticated_session(&rig.server, LONG_TIMEOUT).await;
        let settings = ExchangeEwsAccountSettings::new(
            rig.server.url(ENDPOINT_PATH),
            "synthetic-user@example.test".to_owned(),
            "EXAMPLE\\synthetic-user".to_owned(),
        );
        let profile = profile_for(&settings, version).expect("synthetic profile is valid");
        let account_id = profile.id().clone();
        let provider = ExchangeEwsProvider::new(EmptySettingsStore);
        *provider.session.write().await = Some(Arc::new(EwsSession {
            profile,
            transport: authenticated.transport,
        }));
        let mock = rig
            .mock_create_folder(&Reply::status(500, SERVER_BUSY))
            .await;

        assert!(
            !provider
                .mail_capabilities(&account_id)
                .await
                .expect("EWS capabilities are available")
                .supports(MailAction::CreateFolder),
            "CreateFolder stays off for {case}",
        );
        assert_eq!(
            provider
                .create_folder(&account_id, create_request(None, "Projects"))
                .await,
            Err(MailOperationError::UnsupportedOperation),
            "{case}",
        );
        mock.assert_calls_async(0).await;
        assert!(rig.request_bodies().is_empty(), "{case}");
    }
}

#[tokio::test]
async fn ews_create_folder_supported_profile_sends_one_post_and_confirms_scoped_folder_id() {
    let rig = CreateFolderRig::start().await;
    let authenticated = authenticated_session(&rig.server, LONG_TIMEOUT).await;
    let settings = ExchangeEwsAccountSettings::new(
        rig.server.url(ENDPOINT_PATH),
        "synthetic-user@example.test".to_owned(),
        "EXAMPLE\\synthetic-user".to_owned(),
    );
    let profile = profile_for(&settings, Some(product_version(("847", "32"))))
        .expect("synthetic supported EWS profile is valid");
    let account_id = profile.id().clone();
    let provider = ExchangeEwsProvider::new(EmptySettingsStore);
    *provider.session.write().await = Some(Arc::new(EwsSession {
        profile,
        transport: authenticated.transport,
    }));
    let mock = rig
        .mock_create_folder(&Reply::ok(CREATE_ROOT_SUCCESS))
        .await;

    assert!(
        provider
            .mail_capabilities(&account_id)
            .await
            .expect("EWS capabilities are available")
            .supports(MailAction::CreateFolder)
    );
    assert_eq!(
        provider
            .create_folder(&account_id, create_request(None, "Projects"))
            .await,
        Ok(FolderReference::new(
            account_id,
            folder_id("synthetic-created-folder-id"),
        )),
    );
    mock.assert_calls_async(1).await;
    assert_eq!(rig.request_bodies(), [expected_root_request()]);
}

#[tokio::test]
async fn ews_create_folder_rejects_account_mismatch_before_soap() {
    let rig = CreateFolderRig::start().await;
    let authenticated = authenticated_session(&rig.server, LONG_TIMEOUT).await;
    let settings = ExchangeEwsAccountSettings::new(
        rig.server.url(ENDPOINT_PATH),
        "synthetic-user@example.test".to_owned(),
        "EXAMPLE\\synthetic-user".to_owned(),
    );
    let profile = profile_for(&settings, Some(product_version(("847", "32"))))
        .expect("synthetic profile is valid");
    let account_id = profile.id().clone();
    let provider = ExchangeEwsProvider::new(EmptySettingsStore);
    *provider.session.write().await = Some(Arc::new(EwsSession {
        profile,
        transport: authenticated.transport,
    }));
    let mock = rig
        .mock_create_folder(&Reply::status(500, SERVER_BUSY))
        .await;
    let foreign_parent = FolderReference::new(
        AccountId::try_from("synthetic-other-account".to_owned())
            .expect("synthetic account ID is valid"),
        folder_id("synthetic-parent-folder-id"),
    );

    assert_eq!(
        provider
            .create_folder(
                &account_id,
                create_request(Some(foreign_parent), "Projects")
            )
            .await,
        Err(MailOperationError::AccountMismatch),
    );
    let other_account = AccountId::try_from("synthetic-other-account".to_owned())
        .expect("synthetic account ID is valid");
    assert_eq!(
        provider
            .create_folder(&other_account, create_request(None, "Projects"))
            .await,
        Err(MailOperationError::AccountMismatch),
    );
    mock.assert_calls_async(0).await;
    assert!(rig.request_bodies().is_empty());
}
