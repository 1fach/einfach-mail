use std::{
    sync::{Arc, Mutex},
    time::Duration,
};

use einfach_mail_application::MailOperationError;
use einfach_mail_domain::{FolderId, MessageId};
use httpmock::{Mock, MockServer};

use crate::provider::mail::{
    copy_item::copy_message_in_session,
    write_rig::{ENDPOINT_PATH, LONG_TIMEOUT, Reply, authenticated_session},
};

use super::{
    COPY_REJECTED, COPY_SUCCESS, copied_message_id, expected_copy_request, mutated,
    source_message_id,
};

const SERVER_BUSY: &[u8] = include_bytes!("../../../../fixtures/throttle-http-500-server-busy.xml");
const INTERNAL_SERVER_ERROR: &[u8] =
    include_bytes!("../../../../fixtures/throttle-update-item-http-200-internal-server-error.xml");

struct CopyRig {
    server: MockServer,
    requests: Arc<Mutex<Vec<String>>>,
}

impl CopyRig {
    async fn start() -> Self {
        Self {
            server: MockServer::start_async().await,
            requests: Arc::new(Mutex::new(Vec::new())),
        }
    }

    async fn mock_copy(&self, reply: &Reply) -> Mock<'_> {
        let requests = Arc::clone(&self.requests);
        self.server
            .mock_async(|when, then| {
                when.method("POST")
                    .path(ENDPOINT_PATH)
                    .header_missing("Authorization")
                    .body_includes("<CopyItem ")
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

fn destination_folder_id() -> FolderId {
    FolderId::try_from("synthetic-destination-folder".to_owned())
        .expect("synthetic destination folder ID is valid")
}

fn copy_throttle_response() -> Vec<u8> {
    mutated(
        INTERNAL_SERVER_ERROR,
        "UpdateItemResponse",
        "CopyItemResponse",
    )
}

async fn run_copy<'rig>(
    rig: &'rig CopyRig,
    reply: &Reply,
    timeout: Duration,
) -> (Result<MessageId, MailOperationError>, Mock<'rig>) {
    let session = authenticated_session(&rig.server, timeout).await;
    let mock = rig.mock_copy(reply).await;
    let result =
        copy_message_in_session(&session, &source_message_id(), &destination_folder_id()).await;
    (result, mock)
}

#[tokio::test]
async fn ews_copy_item_requests_new_ids_for_one_source() {
    let rig = CopyRig::start().await;
    let (result, mock) = run_copy(&rig, &Reply::ok(COPY_SUCCESS), LONG_TIMEOUT).await;
    let bodies = rig.request_bodies();

    assert_eq!(result, Ok(copied_message_id()));
    mock.assert_calls_async(1).await;
    assert_eq!(bodies, [expected_copy_request()]);
    assert_eq!(bodies[0].matches("<t:ItemId ").count(), 1);
    assert!(bodies[0].contains("<ReturnNewItemIds>true</ReturnNewItemIds>"));
}

#[tokio::test]
async fn ews_copy_item_maps_one_matching_error_as_failure() {
    let error_with_item = mutated(
        COPY_REJECTED,
        "<m:Items />",
        "<m:Items><t:Message><t:ItemId Id=\"synthetic-copy-message-id\" /></t:Message></m:Items>",
    );
    let malformed_error = b"<not-xml";
    for (case, response, expected) in [
        (
            "matching rejection",
            COPY_REJECTED,
            Err(MailOperationError::MessageChanged),
        ),
        (
            "rejection with item",
            error_with_item.as_slice(),
            Err(MailOperationError::CopyOutcomeUnknown),
        ),
        (
            "malformed rejection",
            malformed_error.as_slice(),
            Err(MailOperationError::CopyOutcomeUnknown),
        ),
    ] {
        let rig = CopyRig::start().await;
        let (result, mock) = run_copy(&rig, &Reply::ok(response), LONG_TIMEOUT).await;

        assert_eq!(result, expected, "{case}");
        mock.assert_calls_async(1).await;
        assert_eq!(rig.request_bodies().len(), 1, "{case}");
    }
}

#[tokio::test]
async fn ews_copy_item_maps_unconfirmed_dispatch_to_copy_outcome_unknown() {
    let mut timeout_reply = Reply::ok(COPY_SUCCESS);
    timeout_reply.delay = Some(Duration::from_secs(3));
    let throttle_response = copy_throttle_response();
    let cases: [(&str, Reply); 5] = [
        ("HTTP 500 ServerBusy", Reply::status(500, SERVER_BUSY)),
        ("HTTP 503", Reply::status(503, b"")),
        (
            "HTTP 200 InternalServerError",
            Reply::ok(&throttle_response),
        ),
        ("post-dispatch timeout", timeout_reply),
        ("malformed response", Reply::ok(b"<not-xml")),
    ];

    for (case, reply) in cases {
        let rig = CopyRig::start().await;
        let (result, mock) = run_copy(&rig, &reply, Duration::from_secs(1)).await;

        assert_eq!(
            result,
            Err(MailOperationError::CopyOutcomeUnknown),
            "{case}"
        );
        mock.assert_calls_async(1).await;
        assert_eq!(rig.request_bodies().len(), 1, "{case}");
    }
}
