use einfach_mail_application::MailOperationError;
use einfach_mail_domain::{MessageId, ReadState};
use httpmock::{Mock, MockServer};

use crate::provider::mail::{
    update_message_read_state,
    write_rig::{ENDPOINT_PATH, LONG_TIMEOUT, Reply, authenticated_session},
};

use super::{
    GET_ITEM_MEETING_CANCELLATION, GET_ITEM_MEETING_REQUEST, GET_ITEM_MEETING_RESPONSE,
    GET_ITEM_VERSIONED,
};

const UPDATE_ITEM_SUCCESS: &[u8] = include_bytes!("../../../../fixtures/update-item-success.xml");
const HTTP_200_WARNING_SERVER_BUSY: &[u8] =
    include_bytes!("../../../../fixtures/throttle-http-200-warning-server-busy.xml");
const SYNTHETIC_MESSAGE_ID: &str = "synthetic-message-id";

struct ReadStateRig {
    server: MockServer,
}

struct ReadStateMocks<'a> {
    get_item: Mock<'a>,
    update_item: Mock<'a>,
}

impl ReadStateMocks<'_> {
    async fn assert_calls(&self, get_item: usize, update_item: usize) {
        self.get_item.assert_calls_async(get_item).await;
        self.update_item.assert_calls_async(update_item).await;
    }
}

impl ReadStateRig {
    async fn start() -> Self {
        Self {
            server: MockServer::start_async().await,
        }
    }

    async fn mock_read_state_write(
        &self,
        read_reply: &Reply,
        update_reply: &Reply,
    ) -> ReadStateMocks<'_> {
        let get_item = self
            .server
            .mock_async(|when, then| {
                when.method("POST")
                    .path(ENDPOINT_PATH)
                    .body_includes("<GetItem ");
                read_reply.respond(then);
            })
            .await;
        let update_item = self
            .server
            .mock_async(|when, then| {
                when.method("POST")
                    .path(ENDPOINT_PATH)
                    .body_includes("<UpdateItem ");
                update_reply.respond(then);
            })
            .await;
        ReadStateMocks {
            get_item,
            update_item,
        }
    }
}

fn synthetic_message_id() -> MessageId {
    MessageId::try_from(SYNTHETIC_MESSAGE_ID.to_owned()).expect("synthetic message ID is valid")
}

#[tokio::test]
async fn meeting_items_stop_read_state_before_update() {
    for (name, fixture) in [
        ("meeting request", GET_ITEM_MEETING_REQUEST),
        ("meeting response", GET_ITEM_MEETING_RESPONSE),
        ("meeting cancellation", GET_ITEM_MEETING_CANCELLATION),
    ] {
        let rig = ReadStateRig::start().await;
        let session = authenticated_session(&rig.server, LONG_TIMEOUT).await;
        let mocks = rig
            .mock_read_state_write(&Reply::ok(fixture), &Reply::ok(UPDATE_ITEM_SUCCESS))
            .await;

        let result =
            update_message_read_state(&session, &synthetic_message_id(), ReadState::Read).await;

        assert_eq!(
            result,
            Err(MailOperationError::UnsupportedItemKind),
            "{name}"
        );
        mocks.assert_calls(1, 0).await;
    }
}

#[tokio::test]
async fn a_warning_with_standalone_server_busy_is_an_unknown_read_state_outcome_once() {
    let rig = ReadStateRig::start().await;
    let session = authenticated_session(&rig.server, LONG_TIMEOUT).await;
    let mocks = rig
        .mock_read_state_write(
            &Reply::ok(GET_ITEM_VERSIONED),
            &Reply::ok(HTTP_200_WARNING_SERVER_BUSY),
        )
        .await;

    let result =
        update_message_read_state(&session, &synthetic_message_id(), ReadState::Read).await;

    assert_eq!(
        result,
        Err(MailOperationError::MessageUpdateOutcomeUnknown),
        "HTTP 200 Warning with standalone ErrorServerBusy must not become RateLimited"
    );
    mocks.assert_calls(1, 1).await;
}
