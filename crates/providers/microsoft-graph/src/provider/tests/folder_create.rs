use huskarl::token::AccessToken;

use einfach_mail_application::FolderCreateRequest;
use einfach_mail_domain::FolderDisplayName;

#[derive(Clone, Copy, Debug)]
enum FolderCreateParent {
    Root,
    Child,
}

impl FolderCreateParent {
    fn path(self) -> &'static str {
        match self {
            Self::Root => "/v1.0/me/mailFolders",
            Self::Child => "/v1.0/me/mailFolders/synthetic-parent-id/childFolders",
        }
    }

    fn reference(self, account_id: &AccountId) -> Option<FolderReference> {
        match self {
            Self::Root => None,
            Self::Child => Some(FolderReference::new(
                account_id.clone(),
                FolderId::try_from("synthetic-parent-id".to_owned())
                    .expect("synthetic parent folder ID is valid"),
            )),
        }
    }
}

fn folder_create_request(
    account_id: &AccountId,
    parent: FolderCreateParent,
) -> FolderCreateRequest {
    FolderCreateRequest::new(
        parent.reference(account_id),
        FolderDisplayName::new("Projects".to_owned())
            .expect("synthetic folder display name is valid"),
    )
}

async fn folder_create_provider(
    server: &MockServer,
) -> (MicrosoftGraphProvider, AccountId, Arc<AccessToken>) {
    let (browser_sender, _browser_receiver) = mpsc::unbounded_channel();
    let provider = synthetic_provider(
        server,
        browser_sender,
        Arc::new(MemoryRefreshTokenStore::new(None)),
    );
    let account_id = AccountId::try_from("synthetic-folder-create-account".to_owned())
        .expect("synthetic account ID is valid");
    let request_token = access_token(&uuid::Uuid::new_v4().to_string());
    *provider.config.session.lock().await = Some(ProviderSession {
        account_id: account_id.clone(),
        access_token: Some(Arc::clone(&request_token)),
    });
    (provider, account_id, request_token)
}

async fn assert_create_auth_error_is_unknown_and_invalidates_token(
    parent: FolderCreateParent,
    status: u16,
) {
    let server = MockServer::start_async().await;
    let expected_path = parent.path();
    let create = server
        .mock_async(move |when, then| {
            when.method(POST)
                .path(expected_path)
                .body(r#"{"displayName":"Projects"}"#)
                .header("content-type", "application/json")
                .header_missing("prefer");
            then.status(status);
        })
        .await;
    let (provider, account_id, request_token) = folder_create_provider(&server).await;
    let current_token = provider.config.session.lock().await;
    assert!(
        current_token
            .as_ref()
            .and_then(|session| session.access_token.as_ref())
            .is_some_and(|token| Arc::ptr_eq(token, &request_token)),
        "the request starts with the current session token"
    );
    drop(current_token);

    let folder_create_outcome = provider
        .create_folder(&account_id, folder_create_request(&account_id, parent))
        .await;

    assert_eq!(
        folder_create_outcome,
        Err(MailOperationError::FolderWriteOutcomeUnknown),
        "dispatched HTTP {status} keeps the folder outcome unknown for {parent:?}"
    );
    create.assert_calls_async(1).await;
    let session = provider.config.session.lock().await;
    assert!(
        session
            .as_ref()
            .is_some_and(|session| session.account_id == account_id && session.access_token.is_none()),
        "dispatched HTTP {status} clears the matching current token for {parent:?}"
    );
}

#[tokio::test]
async fn graph_create_auth_errors_preserve_unknown_outcome_and_invalidate_token() {
    assert_create_auth_error_is_unknown_and_invalidates_token(FolderCreateParent::Root, 401).await;
    assert_create_auth_error_is_unknown_and_invalidates_token(FolderCreateParent::Root, 403).await;
    assert_create_auth_error_is_unknown_and_invalidates_token(FolderCreateParent::Child, 401).await;
    assert_create_auth_error_is_unknown_and_invalidates_token(FolderCreateParent::Child, 403).await;
}
