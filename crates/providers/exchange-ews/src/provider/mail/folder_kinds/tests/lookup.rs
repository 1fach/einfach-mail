use std::{
    sync::{Arc, Mutex},
    time::Duration,
};

use einfach_mail_application::{MailOperationError, MailProvider};
use einfach_mail_domain::{AccountId, FolderId, FolderReference, MailFolderKind};
use httpmock::{Mock, MockServer};

use crate::provider::{
    ExchangeEwsProvider,
    mail::write_rig::{ENDPOINT_PATH, LONG_TIMEOUT, Reply, authenticated_session},
    tests::EmptySettingsStore,
};

use super::{
    GET_FOLDER_KINDS_ARCHIVE_MISSING, GET_FOLDER_KINDS_DELETED_ITEMS_SCHEMA_VALIDATION,
    GET_FOLDER_KINDS_RESOLVED, MailFolderKindStatus, all_folder_kinds_error_response,
    inbox_absent_response,
};

const SERVER_BUSY: &[u8] = include_bytes!("../../../../fixtures/throttle-http-500-server-busy.xml");

/// A mock Exchange server that answers `GetFolder` and logs each request body.
struct LookupRig {
    server: MockServer,
    bodies: Arc<Mutex<Vec<String>>>,
}

impl LookupRig {
    async fn start() -> Self {
        Self {
            server: MockServer::start_async().await,
            bodies: Arc::new(Mutex::new(Vec::new())),
        }
    }

    /// Answers `GetFolder` on the authenticated connection only.
    async fn mock_get_folder(&self, reply: &Reply) -> Mock<'_> {
        let log = Arc::clone(&self.bodies);
        self.server
            .mock_async(|when, then| {
                when.method("POST")
                    .path(ENDPOINT_PATH)
                    .header_missing("Authorization")
                    .body_includes("<GetFolder ")
                    .is_true(move |request| {
                        log.lock()
                            .expect("request log lock")
                            .push(request.body_string());
                        true
                    });
                reply.respond(then);
            })
            .await
    }

    fn bodies(&self) -> Vec<String> {
        self.bodies.lock().expect("request log lock").clone()
    }

    /// Returns a provider whose signed-in session talks to this server, and its account.
    async fn provider(&self) -> (ExchangeEwsProvider<EmptySettingsStore>, AccountId) {
        let session = authenticated_session(&self.server, LONG_TIMEOUT).await;
        let account_id = session.profile.id().clone();
        let provider = ExchangeEwsProvider::new(EmptySettingsStore);
        *provider.session.write().await = Some(Arc::new(session));
        (provider, account_id)
    }
}

fn folder_in(account: &AccountId, id: &str) -> FolderReference {
    FolderReference::new(
        account.clone(),
        FolderId::try_from(id.to_owned()).expect("synthetic folder ID is valid"),
    )
}

#[tokio::test]
async fn ews_well_known_folder_resolves_deleted_items_and_archive_with_one_get_folder() {
    for (kind, expected) in [
        (MailFolderKind::DeletedItems, "synthetic-deleted-items-id"),
        (MailFolderKind::Archive, "synthetic-archive-id"),
    ] {
        let rig = LookupRig::start().await;
        let (provider, account_id) = rig.provider().await;
        let mock = rig
            .mock_get_folder(&Reply::ok(GET_FOLDER_KINDS_RESOLVED))
            .await;

        let folder = provider.well_known_folder(&account_id, kind).await;

        assert_eq!(
            folder,
            Ok(Some(folder_in(&account_id, expected))),
            "{kind:?}"
        );
        mock.assert_calls_async(1).await;
        let bodies = rig.bodies();
        assert_eq!(bodies.len(), 1, "{kind:?}: one request resolves every kind");
        for distinguished_id in [
            "inbox",
            "deleteditems",
            "drafts",
            "sentitems",
            "junkemail",
            "archive",
        ] {
            assert!(
                bodies[0].contains(&format!("DistinguishedFolderId Id=\"{distinguished_id}\"")),
                "{distinguished_id}: {}",
                bodies[0]
            );
        }
    }
}

#[tokio::test]
async fn ews_folder_kinds_keep_sibling_results_after_a_per_id_error_in_one_batch() {
    let archive_error = String::from_utf8_lossy(GET_FOLDER_KINDS_ARCHIVE_MISSING)
        .replace("ErrorFolderNotFound", "ErrorAccessDenied");
    let rig = LookupRig::start().await;
    let (provider, account_id) = rig.provider().await;
    let mock = rig
        .mock_get_folder(&Reply::ok(archive_error.as_bytes()))
        .await;

    let resolution = provider
        .folder_kinds(&account_id)
        .await
        .expect("one per-ID error leaves a partial resolution");

    assert_eq!(
        resolution.status(MailFolderKind::Archive),
        &MailFolderKindStatus::Unresolved
    );
    assert_eq!(resolution.assignments().count(), 5);
    mock.assert_calls_async(1).await;
    assert_eq!(rig.bodies().len(), 1);
}

#[tokio::test]
async fn ews_folder_kinds_reject_an_absent_inbox_before_returning_sibling_results() {
    for response_code in ["ErrorFolderNotFound", "ErrorSchemaValidation"] {
        let document = inbox_absent_response(response_code);
        let rig = LookupRig::start().await;
        let (provider, account_id) = rig.provider().await;
        let mock = rig.mock_get_folder(&Reply::ok(document.as_bytes())).await;

        assert_eq!(
            provider.folder_kinds(&account_id).await,
            Err(MailOperationError::InvalidResponse),
            "{response_code} cannot return partial assignments"
        );
        mock.assert_calls_async(1).await;
        assert_eq!(rig.bodies().len(), 1, "{response_code}");
    }
}

#[tokio::test]
async fn ews_folder_kinds_reject_six_schema_validation_responses_in_one_batch() {
    let document = all_folder_kinds_error_response("ErrorSchemaValidation");
    let rig = LookupRig::start().await;
    let (provider, account_id) = rig.provider().await;
    let mock = rig.mock_get_folder(&Reply::ok(document.as_bytes())).await;

    assert_eq!(
        provider.folder_kinds(&account_id).await,
        Err(MailOperationError::InvalidResponse),
        "schema validation for Inbox invalidates the otherwise empty batch"
    );
    mock.assert_calls_async(1).await;
    assert_eq!(rig.bodies().len(), 1);
}

#[tokio::test]
async fn ews_well_known_folder_reports_a_folder_the_server_confirms_missing_as_absent() {
    let archive_invalid = String::from_utf8_lossy(GET_FOLDER_KINDS_ARCHIVE_MISSING)
        .replace("ErrorFolderNotFound", "ErrorSchemaValidation");
    for (name, document, kind) in [
        (
            "archive not found",
            GET_FOLDER_KINDS_ARCHIVE_MISSING.to_vec(),
            MailFolderKind::Archive,
        ),
        (
            "archive schema validation",
            archive_invalid.into_bytes(),
            MailFolderKind::Archive,
        ),
        (
            "deleted items schema validation",
            GET_FOLDER_KINDS_DELETED_ITEMS_SCHEMA_VALIDATION.to_vec(),
            MailFolderKind::DeletedItems,
        ),
    ] {
        let rig = LookupRig::start().await;
        let (provider, account_id) = rig.provider().await;
        let mock = rig.mock_get_folder(&Reply::ok(&document)).await;

        assert_eq!(
            provider.well_known_folder(&account_id, kind).await,
            Ok(None),
            "{name}"
        );
        mock.assert_calls_async(1).await;
    }
}

#[tokio::test]
async fn ews_well_known_folder_fails_on_every_unconfirmed_answer_and_never_reads_it_as_absent() {
    let throttled_for_good = String::from_utf8_lossy(SERVER_BUSY).replace("1500", "3600000");
    let other_folder_error = String::from_utf8_lossy(GET_FOLDER_KINDS_ARCHIVE_MISSING)
        .replace("ErrorFolderNotFound", "ErrorItemNotFound");
    let access_denied = String::from_utf8_lossy(GET_FOLDER_KINDS_ARCHIVE_MISSING)
        .replace("ErrorFolderNotFound", "ErrorAccessDenied");
    let cases = [
        (
            "HTTP 502",
            Reply::status(502, GET_FOLDER_KINDS_RESOLVED),
            MailOperationError::ServiceUnavailable,
        ),
        (
            "HTTP 500 without a throttle",
            Reply::status(500, b""),
            MailOperationError::ServiceUnavailable,
        ),
        (
            "malformed XML",
            Reply::ok(b"<not-soap"),
            MailOperationError::InvalidResponse,
        ),
        (
            "throttled, back-off past the wait limit",
            Reply::status(500, throttled_for_good.as_bytes()),
            MailOperationError::RateLimited {
                retry_after: Some(Duration::from_secs(300)),
            },
        ),
        (
            "per-folder error other than not found",
            Reply::ok(other_folder_error.as_bytes()),
            MailOperationError::InvalidResponse,
        ),
        (
            "per-folder access denied",
            Reply::ok(access_denied.as_bytes()),
            MailOperationError::AccessDenied,
        ),
        (
            "a response message is missing",
            Reply::ok(&truncated_response()),
            MailOperationError::InvalidResponse,
        ),
    ];
    for (name, reply, expected) in cases {
        let rig = LookupRig::start().await;
        let (provider, account_id) = rig.provider().await;
        rig.mock_get_folder(&reply).await;

        let result = provider
            .well_known_folder(&account_id, MailFolderKind::DeletedItems)
            .await;

        assert_eq!(result, Err(expected), "{name}");
        assert!(
            !matches!(
                result,
                Ok(_) | Err(MailOperationError::UnsupportedOperation)
            ),
            "{name}: neither a found folder, an absent one, nor 'unsupported'"
        );
    }
}

/// The resolved response without its last response message.
fn truncated_response() -> Vec<u8> {
    let resolved = String::from_utf8_lossy(GET_FOLDER_KINDS_RESOLVED);
    let last_message = resolved
        .rfind("        <m:GetFolderResponseMessage")
        .expect("synthetic response has messages");
    let end = resolved
        .find("      </m:ResponseMessages>")
        .expect("synthetic response closes its messages");
    format!("{}{}", &resolved[..last_message], &resolved[end..]).into_bytes()
}

#[tokio::test]
async fn ews_well_known_folder_requires_the_signed_in_account_before_network_access() {
    let signed_out = ExchangeEwsProvider::new(EmptySettingsStore);
    let other_account = AccountId::try_from("synthetic-other-account".to_owned())
        .expect("synthetic account ID is valid");
    assert_eq!(
        signed_out
            .well_known_folder(&other_account, MailFolderKind::DeletedItems)
            .await,
        Err(MailOperationError::SignInRequired)
    );

    let rig = LookupRig::start().await;
    let (provider, _) = rig.provider().await;
    let mock = rig
        .mock_get_folder(&Reply::ok(GET_FOLDER_KINDS_RESOLVED))
        .await;

    assert_eq!(
        provider
            .well_known_folder(&other_account, MailFolderKind::DeletedItems)
            .await,
        Err(MailOperationError::AccountMismatch)
    );
    mock.assert_calls_async(0).await;
}
