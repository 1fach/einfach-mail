use std::{
    sync::{Arc, Mutex as SyncMutex, OnceLock, mpsc as sync_mpsc},
    thread::{self, JoinHandle},
};

use ews::OperationResponse;
use secrecy::SecretString;
use tokio::{
    runtime::Builder,
    sync::{Mutex, MutexGuard, mpsc, oneshot},
};
use url::Url;

use self::worker::{EwsTransportState, build_client_builder, run_worker};
use crate::error::EwsError;

mod pause;
mod read_operation;
mod soap;
#[cfg(test)]
mod tests;
mod throttle;
mod tls;
mod worker;

const MAX_REQUEST_BYTES: usize = 1024 * 1024;
const MAX_RESPONSE_BYTES: usize = 8 * 1024 * 1024;
const MAX_SOAP_DEPTH: usize = 128;
const MAX_NTLM_TOKEN_BYTES: usize = 16 * 1024;
const REQUEST_CHANNEL_CAPACITY: usize = 16;
pub(crate) const SOAP_NAMESPACE: &[u8] = b"http://schemas.xmlsoap.org/soap/envelope/";

use self::pause::{Pause, SystemPause};
pub(crate) use self::read_operation::{ReadOperation, ReadRequest};
pub(crate) use self::soap::{parse_soap_response, serialize_soap_request, validate_soap_header};
pub(crate) use self::throttle::Throttle;
#[cfg(test)]
use self::tls::{DigestAlgorithm, digest_for_hash_oid, digest_for_signature_oid, map_status};

pub(crate) struct EwsTransport {
    commands: mpsc::Sender<EwsCommand>,
    request_sequence: Mutex<()>,
    reaper: sync_mpsc::Sender<JoinHandle<()>>,
    shutdown: Option<oneshot::Sender<()>>,
    worker: Option<JoinHandle<()>>,
}

struct WorkerReaper {
    sender: sync_mpsc::Sender<JoinHandle<()>>,
    _thread: JoinHandle<()>,
}

impl WorkerReaper {
    fn start() -> Result<Self, EwsError> {
        let (sender, receiver) = sync_mpsc::channel::<JoinHandle<()>>();
        let worker = thread::Builder::new()
            .name("einfach-mail-ews-reaper".to_owned())
            .spawn(move || {
                while let Ok(worker) = receiver.recv() {
                    let _ = worker.join();
                }
            })
            .map_err(|_| EwsError::ServiceUnavailable)?;
        Ok(Self {
            sender,
            _thread: worker,
        })
    }
}

enum EwsCommand {
    Read(ReadCommand),
    Write(WriteCommand),
}

/// A request that cannot change the mailbox, so the worker may send it again.
struct ReadCommand {
    document: Vec<u8>,
    reply: oneshot::Sender<Result<Vec<u8>, EwsError>>,
}

/// A request that may change the mailbox. The worker sends it at most once.
struct WriteCommand {
    document: Vec<u8>,
    reply: oneshot::Sender<Result<Vec<u8>, EwsStateWriteError>>,
}

/// The outcome of a write whose request is not safe to repeat.
#[derive(Debug)]
pub(crate) enum EwsWriteError {
    NotDispatched(EwsError),
    OutcomeUnknown,
}

/// The outcome of a write that sets an absolute value, such as read state.
///
/// A throttled response is a failure here because repeating the write
/// converges to the same state. The user starts any repeat.
#[derive(Debug)]
pub(crate) enum EwsStateWriteError {
    NotDispatched(EwsError),
    OutcomeUnknown,
    Throttled(Throttle),
}

impl From<EwsStateWriteError> for EwsWriteError {
    /// Treats a throttled response as unknown, because Microsoft does not say
    /// that the server skipped the request (ADR 0068, point 4).
    fn from(error: EwsStateWriteError) -> Self {
        match error {
            EwsStateWriteError::NotDispatched(error) => Self::NotDispatched(error),
            EwsStateWriteError::OutcomeUnknown | EwsStateWriteError::Throttled(_) => {
                Self::OutcomeUnknown
            }
        }
    }
}

pub(crate) struct EwsSoapResponse<M> {
    pub(crate) messages: Vec<ews::ResponseClass<M>>,
    pub(crate) server_version: Option<ews::server_version::ServerVersionInfo>,
}

pub(crate) struct EwsRequestSequence<'a> {
    transport: &'a EwsTransport,
    _guard: MutexGuard<'a, ()>,
}

impl EwsTransport {
    pub(crate) fn new(
        endpoint: &str,
        username: String,
        password: SecretString,
    ) -> Result<Self, EwsError> {
        Self::new_with_client_builder(endpoint, username, password, build_client_builder())
    }

    /// Starts a transport that trusts the HTTP mock server's test CA.
    ///
    /// A request that gets no response within `timeout` fails as a send error.
    #[cfg(test)]
    pub(crate) fn for_mock_server(
        endpoint: &str,
        timeout: std::time::Duration,
    ) -> Result<Self, EwsError> {
        let certificate =
            reqwest::Certificate::from_pem(httpmock::server::DEFAULT_CA_CERTIFICATE.as_bytes())
                .map_err(|_| EwsError::ServiceUnavailable)?;
        let client_builder = build_client_builder()
            .no_proxy()
            .add_root_certificate(certificate)
            .timeout(timeout);
        Self::new_with_client_builder(
            endpoint,
            "EXAMPLE\\ada".to_owned(),
            SecretString::from("synthetic-only"),
            client_builder,
        )
    }

    fn new_with_client_builder(
        endpoint: &str,
        username: String,
        password: SecretString,
        client_builder: reqwest::ClientBuilder,
    ) -> Result<Self, EwsError> {
        Self::launch(
            endpoint,
            username,
            password,
            client_builder,
            Arc::new(SystemPause),
        )
    }

    fn launch(
        endpoint: &str,
        username: String,
        password: SecretString,
        client_builder: reqwest::ClientBuilder,
        pause: Arc<dyn Pause>,
    ) -> Result<Self, EwsError> {
        let endpoint = parse_endpoint(endpoint)?;
        let target_name = endpoint
            .host_str()
            .filter(|host| !host.is_empty())
            .ok_or(EwsError::InvalidConnectionDetails)?
            .to_owned();
        let reaper = worker_reaper_sender()?;

        let (commands, command_receiver) = mpsc::channel(REQUEST_CHANNEL_CAPACITY);
        let (shutdown, shutdown_receiver) = oneshot::channel();
        let (ready_sender, ready_receiver) = sync_mpsc::sync_channel(1);
        let worker = thread::Builder::new()
            .name("einfach-mail-ews-transport".to_owned())
            .spawn(move || {
                let runtime = match Builder::new_current_thread().enable_all().build() {
                    Ok(runtime) => runtime,
                    Err(_) => {
                        let _ = ready_sender.send(Err(EwsError::ServiceUnavailable));
                        return;
                    }
                };
                let client = match client_builder.build() {
                    Ok(client) => client,
                    Err(_) => {
                        let _ = ready_sender.send(Err(EwsError::ServiceUnavailable));
                        return;
                    }
                };
                let state = EwsTransportState {
                    endpoint,
                    target_name,
                    username,
                    password,
                    client,
                    authenticated_connection: None,
                    pause,
                };
                if ready_sender.send(Ok(())).is_err() {
                    return;
                }
                runtime.block_on(run_worker(command_receiver, shutdown_receiver, state));
            })
            .map_err(|_| EwsError::ServiceUnavailable)?;

        match ready_receiver.recv() {
            Ok(Ok(())) => Ok(Self {
                commands,
                request_sequence: Mutex::new(()),
                reaper,
                shutdown: Some(shutdown),
                worker: Some(worker),
            }),
            Ok(Err(error)) => {
                let _ = worker.join();
                Err(error)
            }
            Err(_) => {
                let _ = worker.join();
                Err(EwsError::ServiceUnavailable)
            }
        }
    }

    pub(crate) async fn sequence(&self) -> EwsRequestSequence<'_> {
        let guard = self.request_sequence.lock().await;
        EwsRequestSequence {
            transport: self,
            _guard: guard,
        }
    }

    pub(crate) async fn execute<O>(
        &self,
        operation: O,
    ) -> Result<EwsSoapResponse<<O::Response as OperationResponse>::Message>, EwsError>
    where
        O: ReadOperation,
    {
        self.sequence().await.execute(operation).await
    }

    pub(crate) async fn execute_with_size<O>(
        &self,
        operation: O,
    ) -> Result<
        (
            EwsSoapResponse<<O::Response as OperationResponse>::Message>,
            usize,
        ),
        EwsError,
    >
    where
        O: ReadOperation,
    {
        self.sequence().await.execute_with_size(operation).await
    }

    pub(crate) async fn execute_xml_with_size<O>(
        &self,
        operation: O,
    ) -> Result<(Vec<u8>, usize), EwsError>
    where
        O: ReadOperation,
    {
        self.sequence().await.execute_xml_with_size(operation).await
    }
}

impl EwsRequestSequence<'_> {
    pub(crate) async fn execute<O>(
        &self,
        operation: O,
    ) -> Result<EwsSoapResponse<<O::Response as OperationResponse>::Message>, EwsError>
    where
        O: ReadOperation,
    {
        self.execute_with_size(operation)
            .await
            .map(|(response, _)| response)
    }

    pub(crate) async fn execute_with_size<O>(
        &self,
        operation: O,
    ) -> Result<
        (
            EwsSoapResponse<<O::Response as OperationResponse>::Message>,
            usize,
        ),
        EwsError,
    >
    where
        O: ReadOperation,
    {
        let document = ReadRequest::new(operation)?;
        let response = self.read_request(document.as_bytes()).await?;
        let response_size = response.len();
        Ok((parse_soap_response::<O>(&response)?, response_size))
    }

    pub(crate) async fn execute_xml_with_size<O>(
        &self,
        operation: O,
    ) -> Result<(Vec<u8>, usize), EwsError>
    where
        O: ReadOperation,
    {
        let document = ReadRequest::new(operation)?;
        let response = self.execute_xml_read(&document).await?;
        let response_size = response.len();
        Ok((response, response_size))
    }

    pub(crate) async fn execute_xml_read(
        &self,
        request: &ReadRequest,
    ) -> Result<Vec<u8>, EwsError> {
        self.read_request(request.as_bytes()).await
    }

    /// Sends one write that is not idempotent, at most once.
    pub(crate) async fn execute_xml_write(
        &self,
        document: &[u8],
    ) -> Result<Vec<u8>, EwsWriteError> {
        self.write_request(document)
            .await
            .map_err(EwsWriteError::from)
    }

    /// Sends one write that sets an absolute state, at most once.
    pub(crate) async fn execute_xml_state_write(
        &self,
        document: &[u8],
    ) -> Result<Vec<u8>, EwsStateWriteError> {
        self.write_request(document).await
    }

    async fn read_request(&self, document: &[u8]) -> Result<Vec<u8>, EwsError> {
        if document.is_empty() || document.len() > MAX_REQUEST_BYTES {
            return Err(EwsError::ResourceLimitExceeded);
        }
        let (reply, receiver) = oneshot::channel();
        self.transport
            .commands
            .send(EwsCommand::Read(ReadCommand {
                document: document.to_vec(),
                reply,
            }))
            .await
            .map_err(|_| EwsError::ServiceUnavailable)?;
        receiver.await.map_err(|_| EwsError::ServiceUnavailable)?
    }

    async fn write_request(&self, document: &[u8]) -> Result<Vec<u8>, EwsStateWriteError> {
        if document.is_empty() || document.len() > MAX_REQUEST_BYTES {
            return Err(EwsStateWriteError::NotDispatched(
                EwsError::ResourceLimitExceeded,
            ));
        }
        let (reply, receiver) = oneshot::channel();
        self.transport
            .commands
            .send(EwsCommand::Write(WriteCommand {
                document: document.to_vec(),
                reply,
            }))
            .await
            .map_err(|_| EwsStateWriteError::NotDispatched(EwsError::ServiceUnavailable))?;
        receiver
            .await
            .map_err(|_| EwsStateWriteError::OutcomeUnknown)?
    }
}

impl Drop for EwsTransport {
    fn drop(&mut self) {
        if let Some(shutdown) = self.shutdown.take() {
            let _ = shutdown.send(());
        }
        if let Some(worker) = self.worker.take()
            && let Err(error) = self.reaper.send(worker)
        {
            let _ = error.0.join();
        }
    }
}

/// Returns the process-wide reaper sender, starting its thread on first use.
fn worker_reaper_sender() -> Result<sync_mpsc::Sender<JoinHandle<()>>, EwsError> {
    static WORKER_REAPER: OnceLock<SyncMutex<Option<WorkerReaper>>> = OnceLock::new();

    let mut reaper = WORKER_REAPER
        .get_or_init(|| SyncMutex::new(None))
        .lock()
        .map_err(|_| EwsError::ServiceUnavailable)?;
    if let Some(reaper) = reaper.as_ref() {
        return Ok(reaper.sender.clone());
    }

    let reaper_worker = WorkerReaper::start()?;
    let sender = reaper_worker.sender.clone();
    *reaper = Some(reaper_worker);
    Ok(sender)
}

pub(crate) fn parse_endpoint(endpoint: &str) -> Result<Url, EwsError> {
    if endpoint.is_empty() || endpoint.len() > 2 * 1024 || endpoint.chars().any(char::is_control) {
        return Err(EwsError::InvalidConnectionDetails);
    }
    let parsed = Url::parse(endpoint).map_err(|_| EwsError::InvalidConnectionDetails)?;
    if parsed.scheme() != "https"
        || parsed.host_str().is_none()
        || !parsed.username().is_empty()
        || parsed.password().is_some()
        || parsed.query().is_some()
        || parsed.fragment().is_some()
        || parsed.port() == Some(0)
    {
        return Err(EwsError::InvalidConnectionDetails);
    }
    Ok(parsed)
}
