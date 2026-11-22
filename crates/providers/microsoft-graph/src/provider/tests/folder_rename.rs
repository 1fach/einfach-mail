use httpmock::Method::PATCH;
use einfach_mail_application::FolderRenameRequest;

fn folder_rename_request(account_id: &AccountId) -> FolderRenameRequest {
    let folder = FolderReference::new(
        account_id.clone(),
        FolderId::try_from("synthetic-folder-id".to_owned())
            .expect("synthetic folder ID is valid"),
    );
    FolderRenameRequest::new(
        folder,
        FolderDisplayName::new("Projects".to_owned())
            .expect("synthetic folder display name is valid"),
    )
}

#[tokio::test]
async fn graph_rename_folder_is_refused_when_capability_is_absent() {
    let server = MockServer::start_async().await;
    let unexpected_rename = server
        .mock_async(|when, then| {
            when.method(PATCH)
                .path("/v1.0/me/mailFolders/synthetic-folder-id")
                .body(r#"{"displayName":"Projects"}"#)
                .header("content-type", "application/json")
                .header_missing("prefer");
            then.status(200)
                .header("content-type", "application/json")
                .body(
                    r#"{"id":"synthetic-renamed-folder-id","displayName":"Projects","parentFolderId":"synthetic-parent-id"}"#,
                );
        })
        .await;
    let (browser_sender, _browser_receiver) = mpsc::unbounded_channel();
    let provider = synthetic_provider(
        &server,
        browser_sender,
        Arc::new(MemoryRefreshTokenStore::new(None)),
    );
    let account_id =
        AccountId::try_from("synthetic-account".to_owned()).expect("synthetic account ID is valid");
    *provider.config.session.lock().await = Some(ProviderSession {
        account_id: account_id.clone(),
        access_token: Some(access_token(&uuid::Uuid::new_v4().to_string())),
    });
    let expected_parent = FolderReference::new(
        account_id.clone(),
        FolderId::try_from("synthetic-parent-id".to_owned())
            .expect("synthetic parent folder ID is valid"),
    );

    let outcome = provider
        .rename_folder(
            &account_id,
            folder_rename_request(&account_id),
            expected_parent,
        )
        .await;

    assert_eq!(
        outcome,
        Err(MailOperationError::UnsupportedOperation),
        "Graph Rename stays unavailable while its action is absent"
    );
    unexpected_rename.assert_calls_async(0).await;
}
