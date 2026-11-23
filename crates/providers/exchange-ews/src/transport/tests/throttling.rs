use std::{
    future::Future,
    pin::Pin,
    sync::{Arc, Mutex},
    time::Duration,
};

use base64::{Engine, engine::general_purpose::STANDARD};
use httpmock::{Mock, MockServer};
use tokio::{
    sync::{mpsc, oneshot},
    task::JoinHandle,
};

use super::{synthetic_type_two_challenge, synthetic_worker_state};
use crate::{
    error::EwsError,
    transport::{
        EwsCommand, EwsStateWriteError, EwsWriteError, ReadCommand, Throttle, WriteCommand,
        pause::Pause, worker::run_worker,
    },
};

const SYNC_PAGE: &[u8] = include_bytes!("../../fixtures/sync-folder-items-page.xml");
const HTTP_500_SERVER_BUSY: &[u8] =
    include_bytes!("../../fixtures/throttle-http-500-server-busy.xml");
const HTTP_200_INTERNAL_SERVER_ERROR: &[u8] =
    include_bytes!("../../fixtures/throttle-http-200-internal-server-error.xml");
const HTTP_200_WARNING_SERVER_BUSY: &[u8] =
    include_bytes!("../../fixtures/throttle-http-200-warning-server-busy.xml");
const UPDATE_ITEM_HTTP_200_INTERNAL_SERVER_ERROR: &[u8] =
    include_bytes!("../../fixtures/throttle-update-item-http-200-internal-server-error.xml");
const PRIMING_MARKER: &str = "priming-read";
const REACTION_LIMIT: Duration = Duration::from_secs(3);

type PauseRequest = (Duration, oneshot::Sender<()>);

/// A pause that never sleeps. It records each delay and either returns at once
/// or waits for the test to release it.
enum TestPause {
    Immediate(Mutex<Vec<Duration>>),
    Gated(mpsc::UnboundedSender<PauseRequest>),
}

impl Pause for TestPause {
    fn pause(&self, delay: Duration) -> Pin<Box<dyn Future<Output = ()> + Send + '_>> {
        match self {
            Self::Immediate(delays) => {
                delays
                    .lock()
                    .expect("synthetic pause log is not poisoned")
                    .push(delay);
                Box::pin(std::future::ready(()))
            }
            Self::Gated(requests) => {
                let (release, released) = oneshot::channel();
                requests
                    .send((delay, release))
                    .expect("test receives pause requests");
                Box::pin(async move {
                    let _ = released.await;
                })
            }
        }
    }
}

struct Harness {
    server: MockServer,
    commands: mpsc::Sender<EwsCommand>,
    shutdown: Option<oneshot::Sender<()>>,
    worker: JoinHandle<()>,
    pause: Arc<TestPause>,
}

impl Harness {
    /// Starts a worker whose connection finished the NTLM exchange once, so
    /// later requests reach the server without an authorization header.
    async fn start(pause: TestPause) -> Self {
        let server = MockServer::start_async().await;
        let pause = Arc::new(pause);
        let mut state = synthetic_worker_state(&server.url("/EWS/Exchange.asmx"), None);
        state.pause = pause.clone();
        let (commands, receiver) = mpsc::channel(4);
        let (shutdown, shutdown_receiver) = oneshot::channel();
        let worker = tokio::spawn(run_worker(receiver, shutdown_receiver, state));
        let harness = Self {
            server,
            commands,
            shutdown: Some(shutdown),
            worker,
            pause,
        };
        harness.authenticate().await;
        harness
    }

    async fn authenticate(&self) {
        let challenge = STANDARD.encode(synthetic_type_two_challenge());
        let anonymous = self
            .server
            .mock_async(|when, then| {
                when.method("POST")
                    .path("/EWS/Exchange.asmx")
                    .body_includes(PRIMING_MARKER)
                    .header_missing("Authorization");
                then.status(401).header("WWW-Authenticate", "NTLM");
            })
            .await;
        let negotiate = self
            .server
            .mock_async(|when, then| {
                when.method("POST")
                    .path("/EWS/Exchange.asmx")
                    .body_includes(PRIMING_MARKER)
                    .header_matches("Authorization", r"^NTLM TlRMTVNTUAAB");
                then.status(401)
                    .header("WWW-Authenticate", format!("NTLM {challenge}"));
            })
            .await;
        let authenticate = self
            .server
            .mock_async(|when, then| {
                when.method("POST")
                    .path("/EWS/Exchange.asmx")
                    .body_includes(PRIMING_MARKER)
                    .header_matches("Authorization", r"^NTLM TlRMTVNTUAAD");
                then.status(200).body(SYNC_PAGE);
            })
            .await;

        let primed = self.read(PRIMING_MARKER).await.await;
        assert!(
            matches!(primed, Ok(Ok(_))),
            "synthetic NTLM exchange authenticates the connection"
        );
        anonymous.assert_calls_async(1).await;
        negotiate.assert_calls_async(1).await;
        authenticate.assert_calls_async(1).await;
    }

    async fn read(&self, marker: &str) -> oneshot::Receiver<Result<Vec<u8>, EwsError>> {
        let (reply, receiver) = oneshot::channel();
        self.commands
            .send(EwsCommand::Read(ReadCommand {
                document: marker.as_bytes().to_vec(),
                reply,
            }))
            .await
            .expect("worker accepts a read");
        receiver
    }

    async fn write(&self, marker: &str) -> Result<Vec<u8>, EwsStateWriteError> {
        let (reply, receiver) = oneshot::channel();
        self.commands
            .send(EwsCommand::Write(WriteCommand {
                document: marker.as_bytes().to_vec(),
                reply,
            }))
            .await
            .expect("worker accepts a write");
        receiver.await.expect("worker answers a write")
    }

    fn recorded_delays(&self) -> Vec<Duration> {
        match &*self.pause {
            TestPause::Immediate(delays) => delays
                .lock()
                .expect("synthetic pause log is not poisoned")
                .clone(),
            TestPause::Gated(_) => panic!("a gated pause keeps no log"),
        }
    }

    async fn stop(mut self) {
        if let Some(shutdown) = self.shutdown.take() {
            let _ = shutdown.send(());
        }
        tokio::time::timeout(REACTION_LIMIT, self.worker)
            .await
            .expect("worker stops after shutdown")
            .expect("worker does not panic");
    }
}

async fn mock_response<'a>(
    server: &'a MockServer,
    marker: &str,
    status: u16,
    body: &[u8],
) -> Mock<'a> {
    let marker = marker.to_owned();
    let body = body.to_vec();
    server
        .mock_async(move |when, then| {
            when.method("POST")
                .path("/EWS/Exchange.asmx")
                .body_includes(marker)
                .header_missing("Authorization");
            then.status(status).body(body);
        })
        .await
}

/// The three mocks of one NTLM exchange for a marker. The final leg answers
/// with `final_status` and `final_body`.
struct HandshakeMocks<'a> {
    anonymous: Mock<'a>,
    negotiate: Mock<'a>,
    authenticate: Mock<'a>,
}

impl HandshakeMocks<'_> {
    async fn assert_each_called(&self, calls: usize) {
        self.anonymous.assert_calls_async(calls).await;
        self.negotiate.assert_calls_async(calls).await;
        self.authenticate.assert_calls_async(calls).await;
    }
}

async fn mock_handshake<'a>(
    server: &'a MockServer,
    marker: &str,
    final_status: u16,
    final_body: &[u8],
) -> HandshakeMocks<'a> {
    let challenge = STANDARD.encode(synthetic_type_two_challenge());
    let anonymous = server
        .mock_async(|when, then| {
            when.method("POST")
                .path("/EWS/Exchange.asmx")
                .body_includes(marker)
                .header_missing("Authorization");
            then.status(401).header("WWW-Authenticate", "NTLM");
        })
        .await;
    let negotiate = server
        .mock_async(|when, then| {
            when.method("POST")
                .path("/EWS/Exchange.asmx")
                .body_includes(marker)
                .header_matches("Authorization", r"^NTLM TlRMTVNTUAAB");
            then.status(401)
                .header("WWW-Authenticate", format!("NTLM {challenge}"));
        })
        .await;
    let authenticate = server
        .mock_async(|when, then| {
            when.method("POST")
                .path("/EWS/Exchange.asmx")
                .body_includes(marker)
                .header_matches("Authorization", r"^NTLM TlRMTVNTUAAD");
            then.status(final_status).body(final_body);
        })
        .await;
    HandshakeMocks {
        anonymous,
        negotiate,
        authenticate,
    }
}

async fn next_pause(
    pauses: &mut mpsc::UnboundedReceiver<PauseRequest>,
) -> (Duration, oneshot::Sender<()>) {
    tokio::time::timeout(REACTION_LIMIT, pauses.recv())
        .await
        .expect("worker pauses after the throttled response")
        .expect("pause request arrives")
}

fn immediate() -> TestPause {
    TestPause::Immediate(Mutex::new(Vec::new()))
}

fn server_busy_fault(back_off: &str) -> Vec<u8> {
    String::from_utf8(HTTP_500_SERVER_BUSY.to_vec())
        .expect("synthetic fixture is UTF-8")
        .replace(">1500<", &format!(">{back_off}<"))
        .into_bytes()
}

fn throttle_error(result: Result<Vec<u8>, EwsError>) -> Throttle {
    match result {
        Err(EwsError::Throttled(throttle)) => throttle,
        other => panic!("expected a throttled read, got {other:?}"),
    }
}

async fn answer(
    receiver: oneshot::Receiver<Result<Vec<u8>, EwsError>>,
) -> Result<Vec<u8>, EwsError> {
    tokio::time::timeout(REACTION_LIMIT, receiver)
        .await
        .expect("worker answers within the limit")
        .expect("worker keeps the reply channel")
}

#[tokio::test]
async fn each_throttling_shape_waits_the_advised_interval_then_succeeds() {
    let shapes: [(&str, u16, &[u8], Duration); 3] = [
        (
            "http-500",
            500,
            HTTP_500_SERVER_BUSY,
            Duration::from_millis(1500),
        ),
        ("http-503", 503, b"", Duration::from_secs(2)),
        (
            "http-200",
            200,
            HTTP_200_INTERNAL_SERVER_ERROR,
            Duration::from_millis(2500),
        ),
    ];
    for (marker, status, body, expected_wait) in shapes {
        let (requests, mut pauses) = mpsc::unbounded_channel();
        let harness = Harness::start(TestPause::Gated(requests)).await;
        let throttled = mock_response(&harness.server, marker, status, body).await;

        let reply = harness.read(marker).await;
        let (delay, release) = tokio::time::timeout(REACTION_LIMIT, pauses.recv())
            .await
            .expect("worker pauses after the throttled response")
            .expect("pause request arrives");
        assert_eq!(delay, expected_wait, "shape {marker}");
        throttled.assert_calls_async(1).await;
        throttled.delete_async().await;
        let success = mock_response(&harness.server, marker, 200, SYNC_PAGE).await;
        release.send(()).expect("worker waits for the release");

        assert_eq!(answer(reply).await.expect("read succeeds"), SYNC_PAGE);
        success.assert_calls_async(1).await;
        harness.stop().await;
    }
}

#[tokio::test]
async fn a_warning_with_standalone_server_busy_is_not_retried_for_a_read() {
    let harness = Harness::start(immediate()).await;
    let warning = mock_response(
        &harness.server,
        "warning-server-busy",
        200,
        HTTP_200_WARNING_SERVER_BUSY,
    )
    .await;

    let result = answer(harness.read("warning-server-busy").await).await;

    warning.assert_calls_async(1).await;
    assert_eq!(result, Ok(HTTP_200_WARNING_SERVER_BUSY.to_vec()));
    assert!(harness.recorded_delays().is_empty());
    harness.stop().await;
}

#[tokio::test]
async fn attempts_are_exhausted_after_three_sends_and_surface_the_throttle() {
    let harness = Harness::start(immediate()).await;
    let throttled = mock_response(&harness.server, "exhaust", 500, HTTP_500_SERVER_BUSY).await;

    let result = answer(harness.read("exhaust").await).await;

    throttled.assert_calls_async(3).await;
    assert_eq!(
        harness.recorded_delays(),
        vec![Duration::from_millis(1500); 2]
    );
    assert_eq!(
        throttle_error(result).retry_after(),
        Some(Duration::from_millis(1500))
    );
    harness.stop().await;
}

#[tokio::test]
async fn total_wait_cap_stops_the_retries_before_the_attempt_limit() {
    let harness = Harness::start(immediate()).await;
    let throttled = mock_response(
        &harness.server,
        "total-wait",
        500,
        &server_busy_fault("20000"),
    )
    .await;

    let result = answer(harness.read("total-wait").await).await;

    throttled.assert_calls_async(2).await;
    assert_eq!(harness.recorded_delays(), vec![Duration::from_secs(20)]);
    assert_eq!(
        throttle_error(result).retry_after(),
        Some(Duration::from_secs(20))
    );
    harness.stop().await;
}

#[tokio::test]
async fn malformed_back_off_uses_the_doubling_fallback_and_carries_no_hint() {
    let harness = Harness::start(immediate()).await;
    let throttled = mock_response(
        &harness.server,
        "malformed",
        500,
        &server_busy_fault("soon"),
    )
    .await;

    let result = answer(harness.read("malformed").await).await;

    throttled.assert_calls_async(3).await;
    assert_eq!(
        harness.recorded_delays(),
        vec![Duration::from_secs(2), Duration::from_secs(4)]
    );
    assert_eq!(throttle_error(result).retry_after(), None);
    harness.stop().await;
}

#[tokio::test]
async fn huge_back_off_is_clamped_and_never_waited_out() {
    let harness = Harness::start(immediate()).await;
    let throttled = mock_response(
        &harness.server,
        "huge",
        500,
        &server_busy_fault("4294967295"),
    )
    .await;

    let result = answer(harness.read("huge").await).await;

    throttled.assert_calls_async(1).await;
    assert!(harness.recorded_delays().is_empty());
    assert_eq!(
        throttle_error(result).retry_after(),
        Some(Duration::from_secs(300))
    );
    harness.stop().await;
}

#[tokio::test]
async fn a_new_handshake_inside_a_retry_stays_within_the_attempt_budget() {
    let (requests, mut pauses) = mpsc::unbounded_channel();
    let harness = Harness::start(TestPause::Gated(requests)).await;
    let throttled = mock_response(&harness.server, "rehandshake", 500, HTTP_500_SERVER_BUSY).await;

    let reply = harness.read("rehandshake").await;
    let (_, release) = next_pause(&mut pauses).await;
    throttled.assert_calls_async(1).await;
    throttled.delete_async().await;
    let handshake = mock_handshake(&harness.server, "rehandshake", 500, HTTP_500_SERVER_BUSY).await;
    release.send(()).expect("worker waits for the release");

    let (_, release) = next_pause(&mut pauses).await;
    handshake.assert_each_called(1).await;
    release.send(()).expect("worker waits for the release");

    let throttle = throttle_error(answer(reply).await);
    assert_eq!(throttle.retry_after(), Some(Duration::from_millis(1500)));
    handshake.assert_each_called(2).await;
    harness.stop().await;
}

#[tokio::test]
async fn a_throttle_on_a_handshake_leg_is_retried_and_the_retry_authenticates() {
    let (requests, mut pauses) = mpsc::unbounded_channel();
    let harness = Harness::start(TestPause::Gated(requests)).await;
    let anonymous = mock_response(&harness.server, "handshake-leg", 401, b"").await;
    let busy_negotiate = harness
        .server
        .mock_async(|when, then| {
            when.method("POST")
                .path("/EWS/Exchange.asmx")
                .body_includes("handshake-leg")
                .header_matches("Authorization", r"^NTLM TlRMTVNTUAAB");
            then.status(503);
        })
        .await;

    let reply = harness.read("handshake-leg").await;
    let (delay, release) = next_pause(&mut pauses).await;
    assert_eq!(delay, Duration::from_secs(2));
    busy_negotiate.assert_calls_async(1).await;
    busy_negotiate.delete_async().await;
    anonymous.delete_async().await;
    let handshake = mock_handshake(&harness.server, "handshake-leg", 200, SYNC_PAGE).await;
    release.send(()).expect("worker waits for the release");

    assert_eq!(answer(reply).await.expect("retry succeeds"), SYNC_PAGE);
    handshake.assert_each_called(1).await;
    harness.stop().await;
}

#[tokio::test]
async fn a_zero_advised_wait_gives_three_immediate_sends_and_then_stops() {
    let harness = Harness::start(immediate()).await;
    let throttled = mock_response(&harness.server, "zero-wait", 500, &server_busy_fault("0")).await;

    let result = answer(harness.read("zero-wait").await).await;

    throttled.assert_calls_async(3).await;
    assert_eq!(harness.recorded_delays(), vec![Duration::ZERO; 2]);
    assert_eq!(throttle_error(result).retry_after(), Some(Duration::ZERO));
    harness.stop().await;
}

#[tokio::test]
async fn a_retry_after_a_throttled_final_handshake_leg_reuses_the_authenticated_connection() {
    let (requests, mut pauses) = mpsc::unbounded_channel();
    let harness = Harness::start(TestPause::Gated(requests)).await;
    let handshake = mock_handshake(&harness.server, "final-leg", 500, HTTP_500_SERVER_BUSY).await;

    let reply = harness.read("final-leg").await;
    let (_, release) = next_pause(&mut pauses).await;
    handshake.assert_each_called(1).await;
    handshake.anonymous.delete_async().await;
    let authenticated = mock_response(&harness.server, "final-leg", 200, SYNC_PAGE).await;
    release.send(()).expect("worker waits for the release");

    assert_eq!(answer(reply).await.expect("retry succeeds"), SYNC_PAGE);
    authenticated.assert_calls_async(1).await;
    harness.stop().await;
}

#[tokio::test]
async fn a_write_after_an_unfinished_handshake_is_not_dispatched() {
    let harness = Harness::start(immediate()).await;
    let handshake = mock_handshake(&harness.server, "unfinished", 503, b"").await;
    let result = answer(harness.read("unfinished").await).await;
    assert!(matches!(result, Err(EwsError::Throttled(_))));
    handshake.assert_each_called(3).await;
    let unauthorized_write = mock_response(&harness.server, "late-write", 401, b"").await;

    let write = harness.write("late-write").await;

    assert!(matches!(
        write,
        Err(EwsStateWriteError::NotDispatched(
            EwsError::ServiceUnavailable
        ))
    ));
    unauthorized_write.assert_calls_async(1).await;
    let second = harness.write("late-write").await;
    assert!(matches!(
        second,
        Err(EwsStateWriteError::NotDispatched(
            EwsError::ServiceUnavailable
        ))
    ));
    unauthorized_write.assert_calls_async(1).await;
    harness.stop().await;
}

#[tokio::test]
async fn a_throttled_write_is_sent_once_in_every_shape() {
    let shapes: [(&str, u16, &[u8]); 3] = [
        ("write-500", 500, HTTP_500_SERVER_BUSY),
        ("write-503", 503, b""),
        ("write-200", 200, UPDATE_ITEM_HTTP_200_INTERNAL_SERVER_ERROR),
    ];
    for (marker, status, body) in shapes {
        let harness = Harness::start(immediate()).await;
        let throttled = mock_response(&harness.server, marker, status, body).await;

        let result = harness.write(marker).await;

        throttled.assert_calls_async(1).await;
        assert!(harness.recorded_delays().is_empty(), "shape {marker}");
        let Err(error) = result else {
            panic!("a throttled write is not a success");
        };
        assert!(matches!(error, EwsStateWriteError::Throttled(_)));
        assert!(
            matches!(EwsWriteError::from(error), EwsWriteError::OutcomeUnknown),
            "a write that is not idempotent stays uncertain in shape {marker}"
        );
        harness.stop().await;
    }
}

#[tokio::test]
async fn a_throttled_state_write_reports_the_throttle_and_keeps_the_connection() {
    let harness = Harness::start(immediate()).await;
    let throttled = mock_response(
        &harness.server,
        "state-write",
        500,
        &server_busy_fault("7000"),
    )
    .await;
    let follow_up = mock_response(&harness.server, "follow-up-write", 200, SYNC_PAGE).await;

    let result = harness.write("state-write").await;

    throttled.assert_calls_async(1).await;
    let Err(EwsStateWriteError::Throttled(throttle)) = result else {
        panic!("a throttled state write fails with the throttle");
    };
    assert_eq!(throttle.retry_after(), Some(Duration::from_secs(7)));
    assert_eq!(
        harness
            .write("follow-up-write")
            .await
            .expect("the authenticated connection still accepts a write"),
        SYNC_PAGE
    );
    follow_up.assert_calls_async(1).await;
    harness.stop().await;
}

#[tokio::test]
async fn dropping_the_caller_cancels_the_wait_and_frees_the_worker() {
    let (requests, mut pauses) = mpsc::unbounded_channel();
    let harness = Harness::start(TestPause::Gated(requests)).await;
    let throttled = mock_response(&harness.server, "abandoned", 500, HTTP_500_SERVER_BUSY).await;
    let next = mock_response(&harness.server, "served-next", 200, SYNC_PAGE).await;

    let reply = harness.read("abandoned").await;
    let (_delay, _release) = tokio::time::timeout(REACTION_LIMIT, pauses.recv())
        .await
        .expect("worker pauses after the throttled response")
        .expect("pause request arrives");
    drop(reply);

    let served = answer(harness.read("served-next").await).await;

    assert_eq!(served.expect("worker serves the next read"), SYNC_PAGE);
    throttled.assert_calls_async(1).await;
    next.assert_calls_async(1).await;
    harness.stop().await;
}

#[tokio::test]
async fn shutdown_during_the_wait_stops_the_worker_without_another_send() {
    let (requests, mut pauses) = mpsc::unbounded_channel();
    let mut harness = Harness::start(TestPause::Gated(requests)).await;
    let throttled = mock_response(&harness.server, "shutdown", 500, HTTP_500_SERVER_BUSY).await;

    let reply = harness.read("shutdown").await;
    let (_delay, _release) = tokio::time::timeout(REACTION_LIMIT, pauses.recv())
        .await
        .expect("worker pauses after the throttled response")
        .expect("pause request arrives");
    harness
        .shutdown
        .take()
        .expect("worker has not been stopped")
        .send(())
        .expect("worker receives shutdown");
    let result = answer(reply).await;
    tokio::time::timeout(REACTION_LIMIT, harness.worker)
        .await
        .expect("worker stops while a wait is pending")
        .expect("worker does not panic");

    assert!(matches!(result, Err(EwsError::ServiceUnavailable)));
    throttled.assert_calls_async(1).await;
}
