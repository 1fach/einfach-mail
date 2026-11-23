use einfach_mail_application::FolderMoveRequest;

fn folder_move_account_id() -> AccountId {
    AccountId::try_from("synthetic-folder-move-account".to_owned())
        .expect("synthetic account ID is valid")
}

fn folder_move_reference(folder_id: &str) -> FolderReference {
    FolderReference::new(
        folder_move_account_id(),
        FolderId::try_from(folder_id.to_owned()).expect("synthetic folder ID is valid"),
    )
}

fn folder_move_request() -> FolderMoveRequest {
    FolderMoveRequest::new(
        folder_move_reference("synthetic-source/segment"),
        folder_move_reference("synthetic-destination-id"),
    )
}

async fn folder_move_fixture(
    status: u16,
    response_body: &str,
) -> (Result<FolderReference, GraphError>, bool, Vec<String>) {
    let server = MockServer::start_async().await;
    let request_uris = Arc::new(Mutex::new(Vec::new()));
    let captured_request_uris = Arc::clone(&request_uris);
    let response_body = response_body.to_owned();
    let move_folder = server
        .mock_async(move |when, then| {
            when.method(POST)
                .body(r#"{"destinationId":"synthetic-destination-id"}"#)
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
    let folder_move = api
        .move_folder(
            &folder_move_account_id(),
            &folder_move_request(),
            synthetic_access_token(),
        )
        .await
        .expect("synthetic folder-move path is valid");
    move_folder.assert_calls_async(1).await;
    let request_uris = request_uris
        .lock()
        .expect("synthetic request URI mutex is not poisoned")
        .clone();
    (
        folder_move.outcome,
        folder_move.invalidate_access_token,
        request_uris,
    )
}

async fn assert_folder_move_unknown_without_replay(status: u16, response_body: &str) {
    let (outcome, invalidate_access_token, request_uris) =
        folder_move_fixture(status, response_body).await;
    assert_eq!(
        outcome,
        Err(GraphError::FolderWriteOutcomeUnknown),
        "HTTP {status} or an incomplete response remains uncertain"
    );
    assert!(
        !invalidate_access_token,
        "non-authentication ambiguity does not invalidate the access token"
    );
    assert_eq!(request_uris.len(), 1, "Move sends only one POST");
}

#[tokio::test]
async fn graph_folder_move_uses_exact_request_and_returns_server_identity() {
    let (outcome, invalidate_access_token, request_uris) = folder_move_fixture(
        200,
        r#"{"id":"synthetic-moved-folder-id","parentFolderId":"synthetic-destination-id"}"#,
    )
    .await;

    assert_eq!(
        outcome,
        Ok(folder_move_reference("synthetic-moved-folder-id")),
        "the server-returned folder ID remains authoritative"
    );
    assert!(!invalidate_access_token);
    assert_eq!(request_uris.len(), 1, "Move sends one POST");
    let request_url = Url::parse(&request_uris[0]).expect("synthetic request URL is valid");
    assert_eq!(
        request_url.path(),
        "/v1.0/me/mailFolders/synthetic-source%2Fsegment/move"
    );
    assert_eq!(request_url.query(), None);
}

#[tokio::test]
async fn graph_folder_move_rejects_invalid_confirmations_without_replay() {
    for response_body in [
        r#"{"parentFolderId":"synthetic-destination-id"}"#,
        r#"{"id":"","parentFolderId":"synthetic-destination-id"}"#,
        r#"{"id":"synthetic-moved-folder-id","parentFolderId":""}"#,
        r#"{"id":"synthetic-moved-folder-id","parentFolderId":"synthetic-other-id"}"#,
        r#"{"id":7,"parentFolderId":"synthetic-destination-id"}"#,
        r#"{"id":"synthetic-moved-folder-id","parentFolderId":7}"#,
        "{",
    ] {
        assert_folder_move_unknown_without_replay(200, response_body).await;
    }

    let valid_response =
        r#"{"id":"synthetic-moved-folder-id","parentFolderId":"synthetic-destination-id"}"#;
    for status in [201, 429, 500] {
        assert_folder_move_unknown_without_replay(status, valid_response).await;
    }
}

#[tokio::test]
async fn graph_folder_move_auth_errors_preserve_unknown_and_signal_token_invalidation() {
    for status in [401, 403] {
        let (outcome, invalidate_access_token, request_uris) =
            folder_move_fixture(status, "").await;
        assert_eq!(
            outcome,
            Err(GraphError::FolderWriteOutcomeUnknown),
            "dispatched HTTP {status} does not confirm Move"
        );
        assert!(
            invalidate_access_token,
            "dispatched HTTP {status} invalidates the matching session token"
        );
        assert_eq!(request_uris.len(), 1, "HTTP {status} sends one POST");
    }
}
