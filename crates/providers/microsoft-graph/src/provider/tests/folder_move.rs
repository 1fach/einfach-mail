use einfach_mail_application::FolderMoveRequest;

fn folder_move_request(
    folder_account_id: &AccountId,
    destination_account_id: &AccountId,
) -> FolderMoveRequest {
    FolderMoveRequest::new(
        FolderReference::new(
            folder_account_id.clone(),
            FolderId::try_from("synthetic-source-folder".to_owned())
                .expect("synthetic source folder ID is valid"),
        ),
        FolderReference::new(
            destination_account_id.clone(),
            FolderId::try_from("synthetic-destination-folder".to_owned())
                .expect("synthetic destination folder ID is valid"),
        ),
    )
}

fn synthetic_account(account_id: &str) -> AccountId {
    AccountId::try_from(account_id.to_owned()).expect("synthetic account ID is valid")
}

fn synthetic_provider_without_session(server: &MockServer) -> MicrosoftGraphProvider {
    let (browser_sender, _browser_receiver) = mpsc::unbounded_channel();
    synthetic_provider(
        server,
        browser_sender,
        Arc::new(MemoryRefreshTokenStore::new(None)),
    )
}

#[tokio::test]
async fn graph_move_folder_is_refused_when_capability_is_absent() {
    let server = MockServer::start_async().await;
    let unexpected_move = server
        .mock_async(|when, then| {
            when.method(POST)
                .path("/v1.0/me/mailFolders/synthetic-source-folder/move")
                .body(r#"{"destinationId":"synthetic-destination-folder"}"#);
            then.status(200)
                .header("content-type", "application/json")
                .body(
                    r#"{"id":"synthetic-moved-folder","parentFolderId":"synthetic-destination-folder"}"#,
                );
        })
        .await;
    let provider = synthetic_provider_without_session(&server);
    let account_id = synthetic_account("synthetic-folder-move-account");
    let request = folder_move_request(&account_id, &account_id);
    *provider.config.session.lock().await = Some(ProviderSession {
        account_id: account_id.clone(),
        access_token: Some(access_token(&uuid::Uuid::new_v4().to_string())),
    });

    let outcome = provider.move_folder(&account_id, request).await;

    assert_eq!(
        outcome,
        Err(MailOperationError::UnsupportedOperation),
        "Graph MoveFolder stays unavailable while its action is absent"
    );
    unexpected_move.assert_calls_async(0).await;
}

#[tokio::test]
async fn graph_move_folder_rejects_account_mismatch_without_request() {
    let server = MockServer::start_async().await;
    let unexpected_move = server
        .mock_async(|when, then| {
            when.method(POST)
                .path("/v1.0/me/mailFolders/synthetic-source-folder/move");
            then.status(200);
        })
        .await;
    let provider = synthetic_provider_without_session(&server);
    let session_account = synthetic_account("synthetic-session-account");
    let foreign_account = synthetic_account("synthetic-other-account");

    for request in [
        folder_move_request(&foreign_account, &session_account),
        folder_move_request(&session_account, &foreign_account),
    ] {
        assert_eq!(
            provider.move_folder(&session_account, request).await,
            Err(MailOperationError::AccountMismatch),
            "source and destination must belong to the requested account"
        );
    }

    unexpected_move.assert_calls_async(0).await;
}

async fn assert_move_auth_error_invalidates_token(status: u16) {
    let server = MockServer::start_async().await;
    let move_folder = server
        .mock_async(move |when, then| {
            when.method(POST)
                .path("/v1.0/me/mailFolders/synthetic-source-folder/move")
                .body(r#"{"destinationId":"synthetic-destination-folder"}"#)
                .header("content-type", "application/json")
                .header_missing("prefer");
            then.status(status);
        })
        .await;
    let provider = synthetic_provider_without_session(&server);
    let account_id = synthetic_account("synthetic-folder-move-account");
    let request_token = access_token(&uuid::Uuid::new_v4().to_string());
    *provider.config.session.lock().await = Some(ProviderSession {
        account_id: account_id.clone(),
        access_token: Some(Arc::clone(&request_token)),
    });

    let outcome = super::mail::move_graph_folder_with_config(
        &provider.config,
        &account_id,
        &folder_move_request(&account_id, &account_id),
    )
    .await;

    assert_eq!(
        outcome,
        Err(MailOperationError::FolderWriteOutcomeUnknown),
        "dispatched HTTP {status} leaves the Move outcome unknown"
    );
    move_folder.assert_calls_async(1).await;
    let session = provider.config.session.lock().await;
    assert!(
        session
            .as_ref()
            .is_some_and(|session| session.account_id == account_id && session.access_token.is_none()),
        "dispatched HTTP {status} invalidates the matching current token"
    );
}

#[tokio::test]
async fn graph_move_auth_errors_preserve_unknown_outcome_and_invalidate_token() {
    assert_move_auth_error_invalidates_token(401).await;
    assert_move_auth_error_invalidates_token(403).await;
}
