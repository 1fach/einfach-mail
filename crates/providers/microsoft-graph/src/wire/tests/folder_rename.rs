use einfach_mail_application::FolderRenameRequest;

fn folder_rename_account_id() -> AccountId {
    AccountId::try_from("synthetic-folder-rename-account".to_owned())
        .expect("synthetic account ID is valid")
}

fn folder_rename_folder_reference(provider_folder_id: &str) -> FolderReference {
    FolderReference::new(
        folder_rename_account_id(),
        FolderId::try_from(provider_folder_id.to_owned()).expect("synthetic folder ID is valid"),
    )
}

fn folder_rename_request() -> FolderRenameRequest {
    FolderRenameRequest::new(
        folder_rename_folder_reference("synthetic-source/segment"),
        FolderDisplayName::new("Projects".to_owned())
            .expect("synthetic folder display name is valid"),
    )
}

async fn folder_rename_fixture(
    status: u16,
    response_body: &str,
) -> (Result<FolderReference, GraphError>, bool, Vec<String>) {
    let server = MockServer::start_async().await;
    let request_uris = Arc::new(Mutex::new(Vec::new()));
    let captured_request_uris = Arc::clone(&request_uris);
    let response_body = response_body.to_owned();
    let rename = server
        .mock_async(move |when, then| {
            when.method(PATCH)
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
    let folder_rename = api
        .rename_folder(
            &folder_rename_account_id(),
            &folder_rename_request(),
            &folder_rename_folder_reference("synthetic-parent-id"),
            synthetic_access_token(),
        )
        .await
        .expect("synthetic folder-rename path is valid");
    rename.assert_calls_async(1).await;
    let request_uris = request_uris
        .lock()
        .expect("synthetic request URI mutex is not poisoned")
        .clone();
    (
        folder_rename.outcome,
        folder_rename.invalidate_access_token,
        request_uris,
    )
}

#[tokio::test]
async fn graph_folder_rename_uses_exact_request_and_returns_server_identity() {
    let (outcome, invalidate_access_token, request_uris) = folder_rename_fixture(
        200,
        r#"{"id":"synthetic-renamed-folder-id","displayName":"Projects","parentFolderId":"synthetic-parent-id"}"#,
    )
    .await;

    assert_eq!(
        outcome,
        Ok(folder_rename_folder_reference("synthetic-renamed-folder-id")),
        "the server-returned folder ID remains authoritative"
    );
    assert!(!invalidate_access_token);
    assert_eq!(request_uris.len(), 1, "Rename sends one PATCH");
    let request_url = Url::parse(&request_uris[0]).expect("synthetic request URL is valid");
    assert_eq!(
        request_url.path(),
        "/v1.0/me/mailFolders/synthetic-source%2Fsegment"
    );
    assert_eq!(request_url.query(), None);
}

#[tokio::test]
async fn graph_folder_rename_rejects_invalid_confirmations_without_replay() {
    let valid_response = r#"{"id":"synthetic-renamed-folder-id","displayName":"Projects","parentFolderId":"synthetic-parent-id"}"#;
    let cases = [
        (
            "missing parent",
            200,
            r#"{"id":"synthetic-renamed-folder-id","displayName":"Projects"}"#,
        ),
        (
            "malformed parent",
            200,
            r#"{"id":"synthetic-renamed-folder-id","displayName":"Projects","parentFolderId":7}"#,
        ),
        (
            "empty parent",
            200,
            r#"{"id":"synthetic-renamed-folder-id","displayName":"Projects","parentFolderId":""}"#,
        ),
        (
            "mismatched parent",
            200,
            r#"{"id":"synthetic-renamed-folder-id","displayName":"Projects","parentFolderId":"synthetic-other-parent-id"}"#,
        ),
        (
            "missing ID",
            200,
            r#"{"displayName":"Projects","parentFolderId":"synthetic-parent-id"}"#,
        ),
        (
            "empty ID",
            200,
            r#"{"id":"","displayName":"Projects","parentFolderId":"synthetic-parent-id"}"#,
        ),
        (
            "wrong display name",
            200,
            r#"{"id":"synthetic-renamed-folder-id","displayName":"Project","parentFolderId":"synthetic-parent-id"}"#,
        ),
        ("malformed JSON", 200, "{"),
        ("HTTP 201", 201, valid_response),
        ("HTTP 429", 429, valid_response),
        ("HTTP 500", 500, valid_response),
    ];

    for (case_name, status, response_body) in cases {
        let (outcome, invalidate_access_token, request_uris) =
            folder_rename_fixture(status, response_body).await;
        assert_eq!(
            outcome,
            Err(GraphError::FolderWriteOutcomeUnknown),
            "{case_name} must remain uncertain"
        );
        assert!(
            !invalidate_access_token,
            "{case_name} does not invalidate the access token"
        );
        assert_eq!(
            request_uris.len(),
            1,
            "{case_name} must not replay the PATCH"
        );
    }
}

#[tokio::test]
async fn graph_folder_rename_auth_errors_preserve_unknown_and_signal_token_invalidation() {
    for status in [401, 403] {
        let (outcome, invalidate_access_token, request_uris) =
            folder_rename_fixture(status, "").await;
        assert_eq!(
            outcome,
            Err(GraphError::FolderWriteOutcomeUnknown),
            "dispatched HTTP {status} does not confirm Rename"
        );
        assert!(
            invalidate_access_token,
            "dispatched HTTP {status} invalidates the matching session token"
        );
        assert_eq!(request_uris.len(), 1, "HTTP {status} sends one PATCH");
    }
}
