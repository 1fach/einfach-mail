use std::{sync::Arc, time::Duration};

use reqwest::{
    Client, StatusCode,
    header::{AUTHORIZATION, CONTENT_TYPE, HeaderValue},
    redirect::Policy,
};
use secrecy::SecretString;
use tokio::sync::{mpsc, oneshot};
use url::Url;

use super::{
    EwsCommand, EwsStateWriteError, ReadCommand, WriteCommand,
    pause::Pause,
    soap::{ReceivedResponse, receive_response},
    throttle::{RetryBudget, Throttle},
    tls::{ConnectionIdentity, map_status, ntlm_challenge, ntlm_header, tls_server_end_point},
};
use crate::{
    auth::{NtlmHandshake, decode_challenge},
    error::EwsError,
};

pub(super) struct EwsTransportState {
    pub(super) endpoint: Url,
    pub(super) target_name: String,
    pub(super) username: String,
    pub(super) password: SecretString,
    pub(super) client: Client,
    pub(super) authenticated_connection: Option<ConnectionIdentity>,
    pub(super) pause: Arc<dyn Pause>,
}

enum ReadAttempt {
    Body(Vec<u8>),
    Throttled(Throttle),
}

impl ReadAttempt {
    fn from_ok_body(body: Vec<u8>) -> Self {
        match Throttle::from_response(StatusCode::OK, &body) {
            Some(throttle) => Self::Throttled(throttle),
            None => Self::Body(body),
        }
    }

    fn from_failure(response: &ReceivedResponse) -> Result<Self, EwsError> {
        match Throttle::from_response(response.status, &response.body) {
            Some(throttle) => Ok(Self::Throttled(throttle)),
            None => Err(map_status(response.status)),
        }
    }
}

impl EwsTransportState {
    /// Sends a read, and sends it again after a throttling response.
    ///
    /// Only [`ReadCommand`] reaches this loop. The attempts and the total wait
    /// are bounded by [`RetryBudget`]. Returns `None` when the caller dropped
    /// its reply channel during a wait.
    async fn read_with_back_off(
        &mut self,
        command: &mut ReadCommand,
    ) -> Option<Result<Vec<u8>, EwsError>> {
        let mut budget = RetryBudget::default();
        loop {
            let throttle = match self.post_soap_read(&command.document).await {
                Ok(ReadAttempt::Body(body)) => return Some(Ok(body)),
                Ok(ReadAttempt::Throttled(throttle)) => throttle,
                Err(error) => return Some(Err(error)),
            };
            let Ok(wait) = budget.next_wait(throttle) else {
                return Some(Err(EwsError::Throttled(throttle)));
            };
            let pause = Arc::clone(&self.pause);
            tokio::select! {
                biased;
                () = command.reply.closed() => return None,
                () = pause.pause(wait) => {}
            }
        }
    }

    async fn post_soap_read(&mut self, document: &[u8]) -> Result<ReadAttempt, EwsError> {
        let first = self.send(document, None).await?;
        if first.status == StatusCode::OK {
            if self.authenticated_connection.as_ref() != Some(&first.identity) {
                self.authenticated_connection = None;
                return Err(EwsError::AccessDenied);
            }
            return Ok(ReadAttempt::from_ok_body(first.body));
        }
        if first.status != StatusCode::UNAUTHORIZED {
            return ReadAttempt::from_failure(&first);
        }

        let mut handshake = NtlmHandshake::new(&self.username, &self.password)?;
        let initial_token = handshake.initial_token(&self.target_name)?;
        let initial_header = ntlm_header(&initial_token)?;
        let type_two = self.send(document, Some(initial_header)).await?;
        if type_two.status != StatusCode::UNAUTHORIZED {
            return ReadAttempt::from_failure(&type_two);
        }
        let challenge = ntlm_challenge(&type_two.headers)?;
        let challenge_token = decode_challenge(challenge)?;
        let channel_binding = tls_server_end_point(&type_two.peer_certificate)?;
        let response_token =
            handshake.response_token(&self.target_name, &challenge_token, &channel_binding)?;
        let response_header = ntlm_header(&response_token)?;
        let authenticated = self.send(document, Some(response_header)).await?;
        if authenticated.identity != type_two.identity {
            self.authenticated_connection = None;
            return Err(EwsError::InvalidResponse);
        }
        if authenticated.status != StatusCode::OK {
            let attempt = ReadAttempt::from_failure(&authenticated);
            // A throttle on the final leg may follow a finished handshake, and the retry's
            // first send needs this identity. If the handshake had not finished, the next
            // write gets HTTP 401 and is not dispatched.
            self.authenticated_connection =
                matches!(attempt, Ok(ReadAttempt::Throttled(_))).then_some(authenticated.identity);
            return attempt;
        }

        self.authenticated_connection = Some(authenticated.identity);
        Ok(ReadAttempt::from_ok_body(authenticated.body))
    }

    async fn post_soap_write(&mut self, document: &[u8]) -> Result<Vec<u8>, EwsStateWriteError> {
        let Some(authenticated_connection) = self.authenticated_connection.clone() else {
            return Err(EwsStateWriteError::NotDispatched(
                EwsError::ServiceUnavailable,
            ));
        };
        let response = self
            .send(document, None)
            .await
            .map_err(|_| EwsStateWriteError::OutcomeUnknown)?;
        if response.status == StatusCode::UNAUTHORIZED {
            self.authenticated_connection = None;
            return Err(EwsStateWriteError::NotDispatched(
                EwsError::ServiceUnavailable,
            ));
        }
        if response.identity != authenticated_connection {
            self.authenticated_connection = None;
            return Err(EwsStateWriteError::OutcomeUnknown);
        }
        if let Some(throttle) = Throttle::from_response(response.status, &response.body) {
            return Err(EwsStateWriteError::Throttled(throttle));
        }
        if response.status != StatusCode::OK {
            self.authenticated_connection = None;
            return Err(EwsStateWriteError::OutcomeUnknown);
        }
        Ok(response.body)
    }

    async fn send(
        &self,
        document: &[u8],
        authorization: Option<HeaderValue>,
    ) -> Result<ReceivedResponse, EwsError> {
        let mut request = self
            .client
            .post(self.endpoint.clone())
            .header(CONTENT_TYPE, "text/xml; charset=utf-8")
            .body(document.to_vec());
        if let Some(authorization) = authorization {
            request = request.header(AUTHORIZATION, authorization);
        }
        let response = request
            .send()
            .await
            .map_err(|_| EwsError::ServiceUnavailable)?;
        receive_response(response).await
    }
}

pub(super) async fn run_worker(
    mut commands: mpsc::Receiver<EwsCommand>,
    mut shutdown: oneshot::Receiver<()>,
    mut state: EwsTransportState,
) {
    loop {
        tokio::select! {
            biased;
            _ = &mut shutdown => {
                fail_queued_commands(&mut commands);
                break;
            }
            command = commands.recv() => {
                let Some(command) = command else {
                    break;
                };
                let keep_running = match command {
                    EwsCommand::Read(read) => serve_read(&mut state, read, &mut shutdown).await,
                    EwsCommand::Write(write) => serve_write(&mut state, write, &mut shutdown).await,
                };
                if !keep_running {
                    fail_queued_commands(&mut commands);
                    break;
                }
            }
        }
    }
}

/// Runs one read and returns `false` when shutdown interrupted it.
async fn serve_read(
    state: &mut EwsTransportState,
    mut read: ReadCommand,
    shutdown: &mut oneshot::Receiver<()>,
) -> bool {
    let (result, keep_running) = tokio::select! {
        biased;
        _ = &mut *shutdown => (Some(Err(EwsError::ServiceUnavailable)), false),
        result = state.read_with_back_off(&mut read) => (result, true),
    };
    if let Some(result) = result {
        let _ = read.reply.send(result);
    }
    keep_running
}

/// Runs one write and returns `false` when shutdown interrupted it.
async fn serve_write(
    state: &mut EwsTransportState,
    write: WriteCommand,
    shutdown: &mut oneshot::Receiver<()>,
) -> bool {
    let (result, keep_running) = tokio::select! {
        biased;
        _ = &mut *shutdown => (Err(EwsStateWriteError::OutcomeUnknown), false),
        result = state.post_soap_write(&write.document) => (result, true),
    };
    let _ = write.reply.send(result);
    keep_running
}

fn fail_queued_commands(commands: &mut mpsc::Receiver<EwsCommand>) {
    while let Ok(command) = commands.try_recv() {
        match command {
            EwsCommand::Read(read) => {
                let _ = read.reply.send(Err(EwsError::ServiceUnavailable));
            }
            EwsCommand::Write(write) => {
                let _ = write.reply.send(Err(EwsStateWriteError::NotDispatched(
                    EwsError::ServiceUnavailable,
                )));
            }
        }
    }
}

pub(super) fn build_client_builder() -> reqwest::ClientBuilder {
    Client::builder()
        .connect_timeout(Duration::from_secs(10))
        .timeout(Duration::from_secs(35))
        .pool_idle_timeout(Duration::from_secs(60))
        .pool_max_idle_per_host(1)
        .http1_only()
        .redirect(Policy::none())
        .retry(reqwest::retry::never())
        .tls_info(true)
}
