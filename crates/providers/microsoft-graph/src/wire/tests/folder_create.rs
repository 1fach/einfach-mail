use std::sync::Mutex;

use einfach_mail_application::FolderCreateRequest;
use einfach_mail_domain::FolderDisplayName;
use httpmock::HttpMockResponse;

fn folder_create_account_id() -> AccountId {
    AccountId::try_from("synthetic-folder-create-account".to_owned())
        .expect("synthetic account ID is valid")
}

fn folder_create_request(parent_folder_id: Option<&str>) -> FolderCreateRequest {
    let account_id = folder_create_account_id();
    let parent = parent_folder_id.map(|parent_folder_id| {
        FolderReference::new(account_id.clone(), folder_id(parent_folder_id))
    });
    let display_name = FolderDisplayName::new("Projects".to_owned())
        .expect("synthetic folder display name is valid");
    FolderCreateRequest::new(parent, display_name)
}

fn folder_id(provider_folder_id: &str) -> FolderId {
    FolderId::try_from(provider_folder_id.to_owned()).expect("synthetic folder ID is valid")
}

fn folder_reference(provider_folder_id: &str) -> FolderReference {
    FolderReference::new(folder_create_account_id(), folder_id(provider_folder_id))
}

async fn folder_create_fixture(
    parent_folder_id: Option<&str>,
    status: u16,
    response_body: &str,
) -> (Result<FolderReference, GraphError>, bool, Vec<String>) {
    let server = MockServer::start_async().await;
    let request_uris = Arc::new(Mutex::new(Vec::new()));
    let captured_request_uris = Arc::clone(&request_uris);
    let response_body = response_body.to_owned();
    let create = server
        .mock_async(move |when, then| {
            when.method(POST)
                .body(r#"{"displayName":"Projects"}"#)
                .header("content-type", "application/json")
                .header_missing("prefer");
            then.respond_with(move |request| {
                captured_request_uris
                    .lock()
                    .expect("synthetic request URI mutex is not poisoned")
                    .push(request.uri_str().to_owned());
                let mut response = HttpMockResponse::builder()
                    .status(status)
                    .header("content-type", "application/json");
                if status == 429 {
                    response = response.header("Retry-After", "0");
                }
                response.body(response_body.clone()).build()
            });
        })
        .await;
    let (api, _transport) = synthetic_graph_api(&server);
    let folder_create_response = api
        .create_folder(
            &folder_create_account_id(),
            &folder_create_request(parent_folder_id),
            synthetic_access_token(),
        )
        .await;
    let folder_create = folder_create_response.expect("synthetic folder-create request is valid");
    create.assert_calls_async(1).await;
    let request_uris = request_uris
        .lock()
        .expect("synthetic request URI mutex is not poisoned")
        .clone();
    (
        folder_create.outcome,
        folder_create.invalidate_access_token,
        request_uris,
    )
}

async fn assert_folder_create_unknown_without_replay(
    case_name: &str,
    parent_folder_id: Option<&str>,
    status: u16,
    response_body: &str,
) {
    let (outcome, invalidate_access_token, request_uris) =
        folder_create_fixture(parent_folder_id, status, response_body).await;
    assert_eq!(
        outcome,
        Err(GraphError::FolderWriteOutcomeUnknown),
        "{case_name} must remain uncertain"
    );
    assert!(
        !invalidate_access_token,
        "{case_name} does not invalidate the token"
    );
    assert_eq!(request_uris.len(), 1, "{case_name} sends one POST");
}

#[tokio::test]
async fn graph_root_folder_create_uses_exact_request_and_requires_201() {
    let (outcome, invalidate_access_token, request_uris) = folder_create_fixture(
        None,
        201,
        r#"{"id":"synthetic-created-root-id","displayName":"Projects"}"#,
    )
    .await;

    assert_eq!(
        outcome,
        Ok(folder_reference("synthetic-created-root-id"))
    );
    assert!(!invalidate_access_token);
    assert_eq!(request_uris.len(), 1);
    let request_url = Url::parse(&request_uris[0]).expect("synthetic request URL is valid");
    assert_eq!(request_url.path(), "/v1.0/me/mailFolders");
    assert_eq!(request_url.query(), None);
}

#[tokio::test]
async fn graph_root_folder_create_rejects_non_201_statuses_without_replay() {
    assert_folder_create_unknown_without_replay(
        "root HTTP 200 is not confirmed",
        None,
        200,
        r#"{"id":"synthetic-created-root-id","displayName":"Projects"}"#,
    )
    .await;
    assert_folder_create_unknown_without_replay("root HTTP 429 is not replayed", None, 429, "")
        .await;
    assert_folder_create_unknown_without_replay(
        "root HTTP 500 is not confirmed",
        None,
        500,
        "",
    )
    .await;
}

#[tokio::test]
async fn graph_child_folder_create_uses_exact_request_and_accepts_200_or_201() {
    let parent_folder_id = "synthetic-parent/segment";
    for status in [200, 201] {
        let (outcome, invalidate_access_token, request_uris) = folder_create_fixture(
            Some(parent_folder_id),
            status,
            r#"{"id":"synthetic-created-child-id","displayName":"Projects","parentFolderId":"synthetic-parent/segment"}"#,
        )
        .await;

        assert_eq!(
            outcome,
            Ok(folder_reference("synthetic-created-child-id")),
            "child HTTP {status} confirms the exact returned folder"
        );
        assert!(!invalidate_access_token);
        assert_eq!(request_uris.len(), 1);
        let request_url = Url::parse(&request_uris[0]).expect("synthetic request URL is valid");
        assert_eq!(
            request_url.path(),
            "/v1.0/me/mailFolders/synthetic-parent%2Fsegment/childFolders"
        );
        assert_eq!(request_url.query(), None);
    }
}

#[tokio::test]
async fn graph_folder_create_malformed_response_is_uncertain_without_replay() {
    assert_folder_create_unknown_without_replay(
        "root response without id",
        None,
        201,
        r#"{"displayName":"Projects"}"#,
    )
    .await;
    assert_folder_create_unknown_without_replay(
        "root response with empty id",
        None,
        201,
        r#"{"id":"","displayName":"Projects"}"#,
    )
    .await;
    assert_folder_create_unknown_without_replay(
        "root response with wrong name",
        None,
        201,
        r#"{"id":"synthetic-created-root-id","displayName":"Project"}"#,
    )
    .await;
    assert_folder_create_unknown_without_replay(
        "child response without id",
        Some("synthetic-parent-id"),
        200,
        r#"{"displayName":"Projects","parentFolderId":"synthetic-parent-id"}"#,
    )
    .await;
    assert_folder_create_unknown_without_replay(
        "child response without parent",
        Some("synthetic-parent-id"),
        201,
        r#"{"id":"synthetic-created-child-id","displayName":"Projects"}"#,
    )
    .await;
    assert_folder_create_unknown_without_replay(
        "child response with wrong parent",
        Some("synthetic-parent-id"),
        200,
        r#"{"id":"synthetic-created-child-id","displayName":"Projects","parentFolderId":"synthetic-other-parent-id"}"#,
    )
    .await;
    assert_folder_create_unknown_without_replay(
        "malformed JSON response",
        None,
        201,
        "{",
    )
    .await;
    assert_folder_create_unknown_without_replay(
        "root response with non-contract status",
        None,
        202,
        r#"{"id":"synthetic-created-root-id","displayName":"Projects"}"#,
    )
    .await;
    assert_folder_create_unknown_without_replay(
        "child response with non-contract status",
        Some("synthetic-parent-id"),
        202,
        r#"{"id":"synthetic-created-child-id","displayName":"Projects","parentFolderId":"synthetic-parent-id"}"#,
    )
    .await;
}
