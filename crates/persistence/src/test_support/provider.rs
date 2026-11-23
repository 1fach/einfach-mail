use std::{
    collections::VecDeque,
    future::{Future, ready},
    sync::{
        Arc, Mutex,
        atomic::{AtomicUsize, Ordering},
    },
};

use einfach_mail_application::{
    CalendarDeltaRequest, CalendarDeltaResponse, CalendarOperationError, CalendarProvider,
    CalendarSyncStrategy, FolderCreateRequest, FolderHierarchySnapshot, FolderMoveRequest,
    FolderRenameRequest, MailOperationError, MailProvider, MailSendProviderError,
    MarkFolderReadReport, MessageDeltaRequest, MessageDeltaResponse,
};
use einfach_mail_domain::{
    AccountId, CalendarCapabilities, CalendarEventCreation, CalendarEventUpdate,
    CalendarOccurrence, CalendarViewReference, FolderId, FolderReference, FollowUpFlagStatus,
    JunkStatus, MailCapabilities, MailDraft, MailFolder, MailFolderKind, MailFolderKindResolution,
    MessageBody, MessageId, ReadState, VersionedCalendarEvent,
};

pub(crate) type PageQueue = VecDeque<Result<MessageDeltaResponse, MailOperationError>>;
pub(crate) type CalendarPageQueue = VecDeque<CalendarDeltaResponse>;
pub(crate) type ProviderGate =
    Arc<Mutex<Option<(smol::channel::Sender<()>, smol::channel::Receiver<()>)>>>;
pub(crate) type ReadStateGate =
    Arc<Mutex<Option<(smol::channel::Sender<()>, smol::channel::Receiver<()>)>>>;
pub(crate) type FollowUpFlagGate =
    Arc<Mutex<Option<(smol::channel::Sender<()>, smol::channel::Receiver<()>)>>>;
pub(crate) type JunkStatusCallLog =
    Arc<Mutex<Vec<(FolderReference, MessageId, JunkStatus, FolderId)>>>;
pub(crate) type JunkStatusProviderCallLog = Arc<Mutex<Vec<&'static str>>>;
pub(crate) type CopyCallLog = Arc<Mutex<Vec<(FolderReference, MessageId, FolderReference)>>>;
pub(crate) type FreshHierarchyGate = Arc<Mutex<Option<HierarchyReadGate>>>;

#[derive(Clone)]
pub(crate) struct HierarchyReadGate {
    pub(crate) request_index_to_block: usize,
    pub(crate) started: smol::channel::Sender<()>,
    pub(crate) release: smol::channel::Receiver<()>,
}

#[derive(Clone, Debug, Eq, PartialEq)]
pub(crate) enum FolderWriteCall {
    Create(AccountId, FolderCreateRequest),
    Rename(AccountId, FolderRenameRequest, FolderReference),
    Move(AccountId, FolderMoveRequest),
}

#[derive(Clone, Copy)]
pub(crate) enum FollowUpFlagResponse {
    Confirm,
    Deny,
    Unknown,
}

#[derive(Clone)]
pub(crate) struct FixtureProvider {
    pub(crate) account_id: AccountId,
    pub(crate) mail_capabilities: MailCapabilities,
    pub(crate) mail_capabilities_gate: ProviderGate,
    pub(crate) folders: Vec<MailFolder>,
    pub(crate) folder_list_gate: Option<(smol::channel::Sender<()>, smol::channel::Receiver<()>)>,
    pub(crate) folder_snapshots: Arc<Mutex<VecDeque<Vec<MailFolder>>>>,
    pub(crate) folder_list_calls: Arc<AtomicUsize>,
    pub(crate) folder_list_failure: Arc<Mutex<Option<MailOperationError>>>,
    pub(crate) fresh_hierarchy_snapshots:
        Arc<Mutex<VecDeque<Result<FolderHierarchySnapshot, MailOperationError>>>>,
    pub(crate) fresh_hierarchy_calls: Arc<AtomicUsize>,
    pub(crate) fresh_hierarchy_gate: FreshHierarchyGate,
    pub(crate) folder_write_calls: Arc<Mutex<Vec<FolderWriteCall>>>,
    pub(crate) folder_write_results:
        Arc<Mutex<VecDeque<Result<FolderReference, MailOperationError>>>>,
    pub(crate) pages: Arc<Mutex<PageQueue>>,
    pub(crate) requests: Arc<Mutex<Vec<MessageDeltaRequest>>>,
    pub(crate) body_result: Result<MessageBody, MailOperationError>,
    pub(crate) body_fetches: Arc<AtomicUsize>,
    pub(crate) read_state_updates: Arc<Mutex<Vec<(MessageId, ReadState)>>>,
    pub(crate) read_state_result: Result<(), MailOperationError>,
    pub(crate) read_state_gate: ReadStateGate,
    pub(crate) mark_folder_read_calls: Arc<Mutex<Vec<FolderReference>>>,
    pub(crate) mark_folder_read_result:
        Arc<Mutex<Result<MarkFolderReadReport, MailOperationError>>>,
    pub(crate) mark_folder_read_gate: ProviderGate,
    pub(crate) send_calls: Arc<AtomicUsize>,
    pub(crate) send_result: Result<(), MailSendProviderError>,
    pub(crate) body_gate: Option<BodyFetchGate>,
    pub(crate) delta_gate: Option<DeltaPageGate>,
    pub(crate) follow_up_flag_updates: Arc<Mutex<Vec<(MessageId, FollowUpFlagStatus)>>>,
    pub(crate) follow_up_flag_gate: FollowUpFlagGate,
    pub(crate) follow_up_flag_response: FollowUpFlagResponse,
    pub(crate) message_moves: Arc<Mutex<Vec<(FolderReference, MessageId, FolderReference)>>>,
    pub(crate) move_result: Arc<Mutex<Result<(), MailOperationError>>>,
    /// The ID a successful move returns. `None` returns the source ID.
    pub(crate) moved_message_id: Arc<Mutex<Option<MessageId>>>,
    pub(crate) move_gate: ProviderGate,
    pub(crate) message_copies: CopyCallLog,
    pub(crate) copy_result: Arc<Mutex<Result<MessageId, MailOperationError>>>,
    pub(crate) copy_gate: ProviderGate,
    pub(crate) junk_status_calls: JunkStatusCallLog,
    pub(crate) junk_status_provider_calls: JunkStatusProviderCallLog,
    pub(crate) inbox_folder_id: FolderId,
    pub(crate) junk_email_folder_id: FolderId,
    pub(crate) archive_folder_id: FolderId,
    pub(crate) deleted_items_folder_id: FolderId,
    pub(crate) well_known_folder_calls: Arc<AtomicUsize>,
    pub(crate) well_known_folder_error: Option<MailOperationError>,
    /// The kinds for which the lookup confirms that the mailbox has no folder.
    pub(crate) absent_well_known_folders: Vec<MailFolderKind>,
    pub(crate) well_known_folder_gate: ProviderGate,
    pub(crate) folder_kinds_result:
        Arc<Mutex<Result<MailFolderKindResolution, MailOperationError>>>,
    pub(crate) folder_kinds_calls: Arc<AtomicUsize>,
    pub(crate) send_gate: ProviderGate,
    pub(crate) calendar_gate: Option<CalendarSyncGate>,
    pub(crate) calendar_pages: Arc<Mutex<CalendarPageQueue>>,
    pub(crate) calendar_delete_result: Result<(), CalendarOperationError>,
    pub(crate) calendar_delete_calls: Arc<AtomicUsize>,
}

#[derive(Clone)]
pub(crate) struct BodyFetchGate {
    pub(crate) started: smol::channel::Sender<()>,
    pub(crate) release: smol::channel::Receiver<()>,
}

#[derive(Clone)]
pub(crate) struct DeltaPageGate {
    pub(crate) request_count: Arc<AtomicUsize>,
    pub(crate) request_index_to_block: usize,
    pub(crate) started: smol::channel::Sender<()>,
    pub(crate) release: smol::channel::Receiver<()>,
}

#[derive(Clone)]
pub(crate) struct CalendarSyncGate {
    pub(crate) started: smol::channel::Sender<()>,
    pub(crate) release: smol::channel::Receiver<()>,
}

impl FixtureProvider {
    pub(crate) fn new(
        account_id: AccountId,
        folders: Vec<MailFolder>,
        pages: impl IntoIterator<Item = Result<MessageDeltaResponse, MailOperationError>>,
        body_result: Result<MessageBody, MailOperationError>,
    ) -> Self {
        Self {
            account_id,
            mail_capabilities: MailCapabilities::full_access(),
            mail_capabilities_gate: Arc::new(Mutex::new(None)),
            folders,
            folder_list_gate: None,
            folder_snapshots: Arc::new(Mutex::new(VecDeque::new())),
            folder_list_calls: Arc::new(AtomicUsize::new(0)),
            folder_list_failure: Arc::new(Mutex::new(None)),
            fresh_hierarchy_snapshots: Arc::new(Mutex::new(VecDeque::new())),
            fresh_hierarchy_calls: Arc::new(AtomicUsize::new(0)),
            fresh_hierarchy_gate: Arc::new(Mutex::new(None)),
            folder_write_calls: Arc::new(Mutex::new(Vec::new())),
            folder_write_results: Arc::new(Mutex::new(VecDeque::new())),
            pages: Arc::new(Mutex::new(pages.into_iter().collect())),
            requests: Arc::new(Mutex::new(Vec::new())),
            body_result,
            body_fetches: Arc::new(AtomicUsize::new(0)),
            read_state_updates: Arc::new(Mutex::new(Vec::new())),
            read_state_result: Ok(()),
            read_state_gate: Arc::new(Mutex::new(None)),
            mark_folder_read_calls: Arc::new(Mutex::new(Vec::new())),
            mark_folder_read_result: Arc::new(Mutex::new(Err(
                MailOperationError::UnsupportedOperation,
            ))),
            mark_folder_read_gate: Arc::new(Mutex::new(None)),
            send_calls: Arc::new(AtomicUsize::new(0)),
            send_result: Err(MailSendProviderError::ServiceUnavailable),
            body_gate: None,
            delta_gate: None,
            follow_up_flag_updates: Arc::new(Mutex::new(Vec::new())),
            follow_up_flag_gate: Arc::new(Mutex::new(None)),
            follow_up_flag_response: FollowUpFlagResponse::Confirm,
            message_moves: Arc::new(Mutex::new(Vec::new())),
            move_result: Arc::new(Mutex::new(Ok(()))),
            moved_message_id: Arc::new(Mutex::new(None)),
            move_gate: Arc::new(Mutex::new(None)),
            message_copies: Arc::new(Mutex::new(Vec::new())),
            copy_result: Arc::new(Mutex::new(Ok(MessageId::try_from(
                "synthetic-copy-message-id".to_owned(),
            )
            .expect("synthetic copy message ID is valid")))),
            copy_gate: Arc::new(Mutex::new(None)),
            junk_status_calls: Arc::new(Mutex::new(Vec::new())),
            junk_status_provider_calls: Arc::new(Mutex::new(Vec::new())),
            inbox_folder_id: FolderId::try_from("folder-inbox".to_owned())
                .expect("synthetic Inbox ID is valid"),
            junk_email_folder_id: FolderId::try_from("folder-junk".to_owned())
                .expect("synthetic Junk Email ID is valid"),
            archive_folder_id: FolderId::try_from("folder-archive".to_owned())
                .expect("synthetic Archive ID is valid"),
            deleted_items_folder_id: FolderId::try_from("deleted-items".to_owned())
                .expect("synthetic Deleted Items ID is valid"),
            well_known_folder_calls: Arc::new(AtomicUsize::new(0)),
            well_known_folder_error: None,
            absent_well_known_folders: Vec::new(),
            well_known_folder_gate: Arc::new(Mutex::new(None)),
            folder_kinds_result: Arc::new(Mutex::new(Err(
                MailOperationError::UnsupportedOperation,
            ))),
            folder_kinds_calls: Arc::new(AtomicUsize::new(0)),
            send_gate: Arc::new(Mutex::new(None)),
            calendar_gate: None,
            calendar_pages: Arc::new(Mutex::new(VecDeque::new())),
            calendar_delete_result: Err(CalendarOperationError::ServiceUnavailable),
            calendar_delete_calls: Arc::new(AtomicUsize::new(0)),
        }
    }

    pub(crate) fn with_calendar_pages(
        mut self,
        pages: impl IntoIterator<Item = CalendarDeltaResponse>,
    ) -> Self {
        self.calendar_pages = Arc::new(Mutex::new(pages.into_iter().collect()));
        self
    }

    pub(crate) fn with_calendar_delete_result(
        mut self,
        result: Result<(), CalendarOperationError>,
    ) -> Self {
        self.calendar_delete_result = result;
        self
    }

    pub(crate) fn hold_next_submission(
        &self,
    ) -> (smol::channel::Receiver<()>, smol::channel::Sender<()>) {
        let (started_tx, started_rx) = smol::channel::bounded(1);
        let (release_tx, release_rx) = smol::channel::bounded(1);
        *self
            .send_gate
            .lock()
            .expect("synthetic send gate mutex is healthy") = Some((started_tx, release_rx));
        (started_rx, release_tx)
    }

    pub(crate) fn hold_next_message_move(
        &self,
    ) -> (smol::channel::Receiver<()>, smol::channel::Sender<()>) {
        let (started_tx, started_rx) = smol::channel::bounded(1);
        let (release_tx, release_rx) = smol::channel::bounded(1);
        *self
            .move_gate
            .lock()
            .expect("synthetic move gate mutex is healthy") = Some((started_tx, release_rx));
        (started_rx, release_tx)
    }

    pub(crate) fn hold_fresh_hierarchy_call(
        &self,
        request_index_to_block: usize,
    ) -> (smol::channel::Receiver<()>, smol::channel::Sender<()>) {
        let (started_tx, started_rx) = smol::channel::bounded(1);
        let (release_tx, release_rx) = smol::channel::bounded(1);
        *self
            .fresh_hierarchy_gate
            .lock()
            .expect("synthetic hierarchy-read gate mutex is healthy") = Some(HierarchyReadGate {
            request_index_to_block,
            started: started_tx,
            release: release_rx,
        });
        (started_rx, release_tx)
    }

    pub(crate) fn hold_next_mail_capabilities(
        &self,
    ) -> (smol::channel::Receiver<()>, smol::channel::Sender<()>) {
        let (started_tx, started_rx) = smol::channel::bounded(1);
        let (release_tx, release_rx) = smol::channel::bounded(1);
        *self
            .mail_capabilities_gate
            .lock()
            .expect("synthetic mail-capability gate mutex is healthy") =
            Some((started_tx, release_rx));
        (started_rx, release_tx)
    }

    pub(crate) fn hold_next_message_copy(
        &self,
    ) -> (smol::channel::Receiver<()>, smol::channel::Sender<()>) {
        let (started_tx, started_rx) = smol::channel::bounded(1);
        let (release_tx, release_rx) = smol::channel::bounded(1);
        *self
            .copy_gate
            .lock()
            .expect("synthetic copy gate mutex is healthy") = Some((started_tx, release_rx));
        (started_rx, release_tx)
    }

    pub(crate) fn hold_next_well_known_folder_lookup(
        &self,
    ) -> (smol::channel::Receiver<()>, smol::channel::Sender<()>) {
        let (started_tx, started_rx) = smol::channel::bounded(1);
        let (release_tx, release_rx) = smol::channel::bounded(1);
        *self
            .well_known_folder_gate
            .lock()
            .expect("synthetic folder lookup gate mutex is healthy") =
            Some((started_tx, release_rx));
        (started_rx, release_tx)
    }

    pub(crate) fn hold_next_read_state(
        &self,
    ) -> (smol::channel::Receiver<()>, smol::channel::Sender<()>) {
        let (started_tx, started_rx) = smol::channel::bounded(1);
        let (release_tx, release_rx) = smol::channel::bounded(1);
        *self
            .read_state_gate
            .lock()
            .expect("synthetic read-state gate mutex is healthy") = Some((started_tx, release_rx));
        (started_rx, release_tx)
    }

    pub(crate) fn hold_next_mark_folder_read(
        &self,
    ) -> (smol::channel::Receiver<()>, smol::channel::Sender<()>) {
        let (started_tx, started_rx) = smol::channel::bounded(1);
        let (release_tx, release_rx) = smol::channel::bounded(1);
        *self
            .mark_folder_read_gate
            .lock()
            .expect("synthetic folder read gate mutex is healthy") = Some((started_tx, release_rx));
        (started_rx, release_tx)
    }

    pub(crate) fn hold_next_follow_up_flag(
        &self,
    ) -> (smol::channel::Receiver<()>, smol::channel::Sender<()>) {
        let (started_tx, started_rx) = smol::channel::bounded(1);
        let (release_tx, release_rx) = smol::channel::bounded(1);
        *self
            .follow_up_flag_gate
            .lock()
            .expect("synthetic flag gate mutex is healthy") = Some((started_tx, release_rx));
        (started_rx, release_tx)
    }

    pub(crate) fn with_mail_capabilities(mut self, capabilities: MailCapabilities) -> Self {
        self.mail_capabilities = capabilities;
        self
    }

    pub(crate) fn with_mark_folder_read_result(
        mut self,
        result: Result<MarkFolderReadReport, MailOperationError>,
    ) -> Self {
        self.mark_folder_read_result = Arc::new(Mutex::new(result));
        self
    }

    pub(crate) fn with_copy_result(
        mut self,
        result: Result<MessageId, MailOperationError>,
    ) -> Self {
        self.copy_result = Arc::new(Mutex::new(result));
        self
    }

    pub(crate) fn with_well_known_folder_error(mut self, error: MailOperationError) -> Self {
        self.well_known_folder_error = Some(error);
        self
    }

    pub(crate) fn with_absent_well_known_folder(mut self, kind: MailFolderKind) -> Self {
        self.absent_well_known_folders.push(kind);
        self
    }

    pub(crate) fn with_send_result(mut self, result: Result<(), MailSendProviderError>) -> Self {
        self.send_result = result;
        self
    }

    pub(crate) fn with_folder_kinds_result(
        mut self,
        result: Result<MailFolderKindResolution, MailOperationError>,
    ) -> Self {
        self.folder_kinds_result = Arc::new(Mutex::new(result));
        self
    }
}

impl MailProvider for FixtureProvider {
    fn mail_capabilities(
        &self,
        account_id: &AccountId,
    ) -> impl Future<Output = Result<MailCapabilities, MailOperationError>> + Send + '_ {
        let calls = Arc::clone(&self.junk_status_provider_calls);
        let gate = self
            .mail_capabilities_gate
            .lock()
            .expect("synthetic mail-capability gate mutex is healthy")
            .take();
        let account_matches = account_id == &self.account_id;
        let capabilities = self.mail_capabilities;
        async move {
            calls
                .lock()
                .expect("synthetic provider call log mutex is healthy")
                .push("mail_capabilities");
            if let Some((started, release)) = gate {
                started
                    .send(())
                    .await
                    .map_err(|_| MailOperationError::ServiceUnavailable)?;
                release
                    .recv()
                    .await
                    .map_err(|_| MailOperationError::ServiceUnavailable)?;
            }
            if account_matches {
                Ok(capabilities)
            } else {
                Err(MailOperationError::AccountMismatch)
            }
        }
    }

    fn list_folders(
        &self,
        account_id: &AccountId,
    ) -> impl Future<Output = Result<Vec<MailFolder>, MailOperationError>> + Send + '_ {
        let folders = self.folders.clone();
        let snapshots = Arc::clone(&self.folder_snapshots);
        let calls = Arc::clone(&self.folder_list_calls);
        let failure = Arc::clone(&self.folder_list_failure);
        let matches_account = account_id == &self.account_id;
        let folder_list_gate = self.folder_list_gate.clone();
        async move {
            if matches_account {
                if let Some((started, release)) = folder_list_gate {
                    started
                        .send(())
                        .await
                        .map_err(|_| MailOperationError::ServiceUnavailable)?;
                    release
                        .recv()
                        .await
                        .map_err(|_| MailOperationError::ServiceUnavailable)?;
                }
                calls.fetch_add(1, Ordering::Relaxed);
                if let Some(error) = failure
                    .lock()
                    .expect("synthetic folder-list failure mutex is healthy")
                    .take()
                {
                    return Err(error);
                }
                Ok(snapshots
                    .lock()
                    .expect("synthetic folder snapshot mutex is not poisoned")
                    .pop_front()
                    .unwrap_or(folders))
            } else {
                Err(MailOperationError::AccountMismatch)
            }
        }
    }

    fn fresh_folder_hierarchy(
        &self,
        account_id: &AccountId,
    ) -> impl Future<Output = Result<FolderHierarchySnapshot, MailOperationError>> + Send + '_ {
        let matches_account = account_id == &self.account_id;
        let calls = Arc::clone(&self.fresh_hierarchy_calls);
        let snapshots = Arc::clone(&self.fresh_hierarchy_snapshots);
        let gate = Arc::clone(&self.fresh_hierarchy_gate);
        async move {
            if !matches_account {
                return Err(MailOperationError::AccountMismatch);
            }
            let request_index = calls.fetch_add(1, Ordering::Relaxed);
            let gate = {
                let mut gate = gate
                    .lock()
                    .expect("synthetic hierarchy-read gate mutex is healthy");
                if gate
                    .as_ref()
                    .is_some_and(|gate| gate.request_index_to_block == request_index)
                {
                    gate.take()
                } else {
                    None
                }
            };
            if let Some(gate) = gate {
                gate.started
                    .send(())
                    .await
                    .map_err(|_| MailOperationError::ServiceUnavailable)?;
                gate.release
                    .recv()
                    .await
                    .map_err(|_| MailOperationError::ServiceUnavailable)?;
            }
            snapshots
                .lock()
                .expect("synthetic hierarchy snapshot mutex is healthy")
                .pop_front()
                .unwrap_or(Err(MailOperationError::ServiceUnavailable))
        }
    }

    fn create_folder(
        &self,
        account_id: &AccountId,
        request: FolderCreateRequest,
    ) -> impl Future<Output = Result<FolderReference, MailOperationError>> + Send + '_ {
        let matches_account = account_id == &self.account_id
            && request
                .parent()
                .is_none_or(|parent| parent.account_id() == &self.account_id);
        let account_id = account_id.clone();
        let calls = Arc::clone(&self.folder_write_calls);
        let results = Arc::clone(&self.folder_write_results);
        async move {
            if !matches_account {
                return Err(MailOperationError::AccountMismatch);
            }
            calls
                .lock()
                .expect("synthetic folder-write log mutex is healthy")
                .push(FolderWriteCall::Create(account_id, request));
            results
                .lock()
                .expect("synthetic folder-write result mutex is healthy")
                .pop_front()
                .unwrap_or(Err(MailOperationError::ServiceUnavailable))
        }
    }

    fn rename_folder(
        &self,
        account_id: &AccountId,
        request: FolderRenameRequest,
        expected_parent: FolderReference,
    ) -> impl Future<Output = Result<FolderReference, MailOperationError>> + Send + '_ {
        let matches_account = account_id == &self.account_id
            && request.folder().account_id() == &self.account_id
            && expected_parent.account_id() == &self.account_id;
        let account_id = account_id.clone();
        let calls = Arc::clone(&self.folder_write_calls);
        let results = Arc::clone(&self.folder_write_results);
        async move {
            if !matches_account {
                return Err(MailOperationError::AccountMismatch);
            }
            calls
                .lock()
                .expect("synthetic folder-write log mutex is healthy")
                .push(FolderWriteCall::Rename(
                    account_id,
                    request,
                    expected_parent,
                ));
            results
                .lock()
                .expect("synthetic folder-write result mutex is healthy")
                .pop_front()
                .unwrap_or(Err(MailOperationError::ServiceUnavailable))
        }
    }

    fn move_folder(
        &self,
        account_id: &AccountId,
        request: FolderMoveRequest,
    ) -> impl Future<Output = Result<FolderReference, MailOperationError>> + Send + '_ {
        let matches_account = account_id == &self.account_id
            && request.folder().account_id() == &self.account_id
            && request.destination().account_id() == &self.account_id;
        let account_id = account_id.clone();
        let calls = Arc::clone(&self.folder_write_calls);
        let results = Arc::clone(&self.folder_write_results);
        async move {
            if !matches_account {
                return Err(MailOperationError::AccountMismatch);
            }
            calls
                .lock()
                .expect("synthetic folder-write log mutex is healthy")
                .push(FolderWriteCall::Move(account_id, request));
            results
                .lock()
                .expect("synthetic folder-write result mutex is healthy")
                .pop_front()
                .unwrap_or(Err(MailOperationError::ServiceUnavailable))
        }
    }

    fn message_delta_page(
        &self,
        folder: &FolderReference,
        request: MessageDeltaRequest,
    ) -> impl Future<Output = Result<MessageDeltaResponse, MailOperationError>> + Send + '_ {
        let account_id = folder.account_id().clone();
        let expected_account = self.account_id.clone();
        let pages = Arc::clone(&self.pages);
        let requests = Arc::clone(&self.requests);
        let delta_gate = self.delta_gate.clone();
        async move {
            if account_id != expected_account {
                return Err(MailOperationError::AccountMismatch);
            }
            requests
                .lock()
                .expect("synthetic request log mutex is not poisoned")
                .push(request);
            if let Some(gate) = delta_gate
                && gate.request_count.fetch_add(1, Ordering::Relaxed) == gate.request_index_to_block
            {
                gate.started
                    .send(())
                    .await
                    .map_err(|_| MailOperationError::ServiceUnavailable)?;
                gate.release
                    .recv()
                    .await
                    .map_err(|_| MailOperationError::ServiceUnavailable)?;
            }
            pages
                .lock()
                .expect("synthetic delta page mutex is not poisoned")
                .pop_front()
                .unwrap_or(Err(MailOperationError::ServiceUnavailable))
        }
    }

    async fn fetch_message_body<'a>(
        &'a self,
        folder: &'a FolderReference,
        _message_id: &'a MessageId,
    ) -> Result<MessageBody, MailOperationError> {
        if folder.account_id() != &self.account_id {
            return Err(MailOperationError::AccountMismatch);
        }
        self.body_fetches.fetch_add(1, Ordering::Relaxed);
        if let Some(gate) = &self.body_gate {
            gate.started
                .send(())
                .await
                .map_err(|_| MailOperationError::ServiceUnavailable)?;
            gate.release
                .recv()
                .await
                .map_err(|_| MailOperationError::ServiceUnavailable)?;
        }
        self.body_result.clone()
    }

    fn set_message_read_state(
        &self,
        folder: &FolderReference,
        message_id: &MessageId,
        requested: ReadState,
    ) -> impl Future<Output = Result<ReadState, MailOperationError>> + Send + '_ {
        let matches_account = folder.account_id() == &self.account_id;
        let read_state_gate = if matches_account {
            self.read_state_gate
                .lock()
                .expect("fixture read-state gate mutex is healthy")
                .take()
        } else {
            None
        };
        let updates = Arc::clone(&self.read_state_updates);
        let response = self.read_state_result;
        let message_id = message_id.clone();
        async move {
            if !matches_account {
                return Err(MailOperationError::AccountMismatch);
            }
            if let Some((started, release)) = read_state_gate {
                started
                    .send(())
                    .await
                    .map_err(|_| MailOperationError::ServiceUnavailable)?;
                release
                    .recv()
                    .await
                    .map_err(|_| MailOperationError::ServiceUnavailable)?;
            }
            updates
                .lock()
                .expect("synthetic read-state log mutex is healthy")
                .push((message_id, requested));
            response?;
            Ok(requested)
        }
    }

    fn mark_folder_read(
        &self,
        folder: &FolderReference,
    ) -> impl Future<Output = Result<MarkFolderReadReport, MailOperationError>> + Send + '_ {
        let matches_account = folder.account_id() == &self.account_id;
        let folder = folder.clone();
        let calls = Arc::clone(&self.mark_folder_read_calls);
        let result = Arc::clone(&self.mark_folder_read_result);
        let gate = if matches_account {
            self.mark_folder_read_gate
                .lock()
                .expect("synthetic folder read gate mutex is healthy")
                .take()
        } else {
            None
        };
        async move {
            if !matches_account {
                return Err(MailOperationError::AccountMismatch);
            }
            calls
                .lock()
                .expect("synthetic folder read call log mutex is healthy")
                .push(folder);
            if let Some((started, release)) = gate {
                started
                    .send(())
                    .await
                    .map_err(|_| MailOperationError::ServiceUnavailable)?;
                release
                    .recv()
                    .await
                    .map_err(|_| MailOperationError::ServiceUnavailable)?;
            }
            *result
                .lock()
                .expect("synthetic folder read result mutex is healthy")
        }
    }

    fn set_message_follow_up_flag_status(
        &self,
        folder: &FolderReference,
        message_id: &MessageId,
        status: FollowUpFlagStatus,
    ) -> impl Future<Output = Result<FollowUpFlagStatus, MailOperationError>> + Send + '_ {
        let matches_account = folder.account_id() == &self.account_id;
        let message_id = message_id.clone();
        let updates = Arc::clone(&self.follow_up_flag_updates);
        let gate = Arc::clone(&self.follow_up_flag_gate);
        let response = self.follow_up_flag_response;
        async move {
            if !matches_account {
                return Err(MailOperationError::AccountMismatch);
            }
            let gate = gate
                .lock()
                .expect("fixture flag gate mutex is healthy")
                .take();
            if let Some((started, release)) = gate {
                started
                    .send(())
                    .await
                    .map_err(|_| MailOperationError::ServiceUnavailable)?;
                release
                    .recv()
                    .await
                    .map_err(|_| MailOperationError::ServiceUnavailable)?;
            }
            updates
                .lock()
                .expect("fixture flag update log mutex is healthy")
                .push((message_id, status));
            match response {
                FollowUpFlagResponse::Confirm => Ok(status),
                FollowUpFlagResponse::Deny => Err(MailOperationError::AccessDenied),
                FollowUpFlagResponse::Unknown => {
                    Err(MailOperationError::MessageUpdateOutcomeUnknown)
                }
            }
        }
    }

    fn move_message(
        &self,
        source_folder: &FolderReference,
        message_id: &MessageId,
        destination_folder: &FolderReference,
    ) -> impl Future<Output = Result<MessageId, MailOperationError>> + Send + '_ {
        let account_matches = source_folder.account_id() == &self.account_id
            && destination_folder.account_id() == &self.account_id;
        let request = (
            source_folder.clone(),
            message_id.clone(),
            destination_folder.clone(),
        );
        let message_moves = Arc::clone(&self.message_moves);
        let result = Arc::clone(&self.move_result);
        let moved_message_id = Arc::clone(&self.moved_message_id);
        let source_message_id = message_id.clone();
        let gate = Arc::clone(&self.move_gate);
        async move {
            if !account_matches {
                return Err(MailOperationError::AccountMismatch);
            }
            message_moves
                .lock()
                .expect("synthetic message-move log mutex is not poisoned")
                .push(request);
            let gate = gate
                .lock()
                .expect("synthetic move gate mutex is healthy")
                .take();
            if let Some((started, release)) = gate {
                started
                    .send(())
                    .await
                    .map_err(|_| MailOperationError::ServiceUnavailable)?;
                release
                    .recv()
                    .await
                    .map_err(|_| MailOperationError::ServiceUnavailable)?;
            }
            let confirmed = *result
                .lock()
                .expect("synthetic message-move result mutex is not poisoned");
            confirmed?;
            let override_id = moved_message_id
                .lock()
                .expect("synthetic moved-ID mutex is not poisoned")
                .clone();
            Ok(override_id.unwrap_or(source_message_id))
        }
    }

    fn copy_message(
        &self,
        source_folder: &FolderReference,
        message_id: &MessageId,
        destination_folder: &FolderReference,
    ) -> impl Future<Output = Result<MessageId, MailOperationError>> + Send + '_ {
        let account_matches = source_folder.account_id() == &self.account_id
            && destination_folder.account_id() == &self.account_id;
        let request = (
            source_folder.clone(),
            message_id.clone(),
            destination_folder.clone(),
        );
        let calls = Arc::clone(&self.message_copies);
        let result = Arc::clone(&self.copy_result);
        let gate = self
            .copy_gate
            .lock()
            .expect("synthetic copy gate mutex is healthy")
            .take();
        async move {
            if !account_matches {
                return Err(MailOperationError::AccountMismatch);
            }
            calls
                .lock()
                .expect("synthetic copy call log mutex is healthy")
                .push(request);
            if let Some((started, release)) = gate {
                started
                    .send(())
                    .await
                    .map_err(|_| MailOperationError::ServiceUnavailable)?;
                release
                    .recv()
                    .await
                    .map_err(|_| MailOperationError::ServiceUnavailable)?;
            }
            result
                .lock()
                .expect("synthetic copy result mutex is healthy")
                .clone()
        }
    }

    fn set_junk_status(
        &self,
        source_folder: &FolderReference,
        message_id: &MessageId,
        status: JunkStatus,
        destination_folder_id: &FolderId,
    ) -> impl Future<Output = Result<MessageId, MailOperationError>> + Send + '_ {
        let account_matches = source_folder.account_id() == &self.account_id;
        let request = (
            source_folder.clone(),
            message_id.clone(),
            status,
            destination_folder_id.clone(),
        );
        let calls = Arc::clone(&self.junk_status_calls);
        let provider_calls = Arc::clone(&self.junk_status_provider_calls);
        let moved_message_id = Arc::clone(&self.moved_message_id);
        let source_message_id = message_id.clone();
        async move {
            if !account_matches {
                return Err(MailOperationError::AccountMismatch);
            }
            provider_calls
                .lock()
                .expect("synthetic junk-status provider call log mutex is not poisoned")
                .push("set_junk_status");
            calls
                .lock()
                .expect("synthetic junk-status log mutex is not poisoned")
                .push(request);
            Ok(moved_message_id
                .lock()
                .expect("synthetic moved-ID mutex is not poisoned")
                .clone()
                .unwrap_or(source_message_id))
        }
    }

    fn well_known_folder(
        &self,
        account_id: &AccountId,
        folder: MailFolderKind,
    ) -> impl Future<Output = Result<Option<FolderReference>, MailOperationError>> + Send + '_ {
        let account_matches = account_id == &self.account_id;
        let folder_id = match folder {
            _ if self.absent_well_known_folders.contains(&folder) => None,
            MailFolderKind::Inbox => Some(self.inbox_folder_id.clone()),
            MailFolderKind::JunkEmail => Some(self.junk_email_folder_id.clone()),
            MailFolderKind::Archive => Some(self.archive_folder_id.clone()),
            MailFolderKind::DeletedItems => Some(self.deleted_items_folder_id.clone()),
            _ => None,
        };
        let folder_reference =
            folder_id.map(|folder_id| FolderReference::new(account_id.clone(), folder_id));
        let calls = Arc::clone(&self.well_known_folder_calls);
        let provider_calls = Arc::clone(&self.junk_status_provider_calls);
        let lookup_error = self.well_known_folder_error;
        let gate = Arc::clone(&self.well_known_folder_gate);
        async move {
            if !account_matches {
                return Err(MailOperationError::AccountMismatch);
            }
            provider_calls
                .lock()
                .expect("synthetic junk-status provider call log mutex is not poisoned")
                .push("well_known_folder");
            calls.fetch_add(1, Ordering::Relaxed);
            let gate = gate
                .lock()
                .expect("synthetic folder lookup gate mutex is healthy")
                .take();
            if let Some((started, release)) = gate {
                started
                    .send(())
                    .await
                    .map_err(|_| MailOperationError::ServiceUnavailable)?;
                release
                    .recv()
                    .await
                    .map_err(|_| MailOperationError::ServiceUnavailable)?;
            }
            match lookup_error {
                Some(error) => Err(error),
                None => Ok(folder_reference),
            }
        }
    }

    fn folder_kinds(
        &self,
        account_id: &AccountId,
    ) -> impl Future<Output = Result<MailFolderKindResolution, MailOperationError>> + Send + '_
    {
        let account_matches = account_id == &self.account_id;
        let calls = Arc::clone(&self.folder_kinds_calls);
        let result = Arc::clone(&self.folder_kinds_result);
        async move {
            if !account_matches {
                return Err(MailOperationError::AccountMismatch);
            }
            calls.fetch_add(1, Ordering::Relaxed);
            result
                .lock()
                .expect("synthetic folder-kind result mutex is not poisoned")
                .clone()
        }
    }

    fn send_mail(
        &self,
        account_id: &AccountId,
        _draft: MailDraft,
    ) -> impl Future<Output = Result<(), MailSendProviderError>> + Send + '_ {
        let matches_account = account_id == &self.account_id;
        let calls = Arc::clone(&self.send_calls);
        let gate = Arc::clone(&self.send_gate);
        let result = self.send_result;
        async move {
            if !matches_account {
                return Err(MailSendProviderError::AccountMismatch);
            }
            calls.fetch_add(1, Ordering::Relaxed);
            let gate = gate
                .lock()
                .expect("synthetic send gate mutex is healthy")
                .take();
            if let Some((started, release)) = gate {
                started
                    .send(())
                    .await
                    .map_err(|_| MailSendProviderError::ServiceUnavailable)?;
                release
                    .recv()
                    .await
                    .map_err(|_| MailSendProviderError::ServiceUnavailable)?;
            }
            result
        }
    }

    fn reply_to_message(
        &self,
        account_id: &AccountId,
        draft: einfach_mail_domain::MailReplyDraft,
    ) -> impl Future<Output = Result<(), MailSendProviderError>> + Send + '_ {
        let matches_account =
            account_id == &self.account_id && draft.source().account_id() == &self.account_id;
        let calls = Arc::clone(&self.send_calls);
        let gate = Arc::clone(&self.send_gate);
        let result = self.send_result;
        async move {
            if !matches_account {
                return Err(MailSendProviderError::AccountMismatch);
            }
            calls.fetch_add(1, Ordering::Relaxed);
            let gate = gate
                .lock()
                .expect("synthetic send gate mutex is healthy")
                .take();
            if let Some((started, release)) = gate {
                started
                    .send(())
                    .await
                    .map_err(|_| MailSendProviderError::ServiceUnavailable)?;
                release
                    .recv()
                    .await
                    .map_err(|_| MailSendProviderError::ServiceUnavailable)?;
            }
            result
        }
    }
}

impl CalendarProvider for FixtureProvider {
    fn calendar_capabilities(
        &self,
    ) -> impl Future<Output = Result<CalendarCapabilities, CalendarOperationError>> + Send + '_
    {
        ready(Ok(CalendarCapabilities::full_access()))
    }

    fn calendar_sync_strategy(
        &self,
    ) -> impl Future<Output = Result<CalendarSyncStrategy, CalendarOperationError>> + Send + '_
    {
        ready(Ok(CalendarSyncStrategy::Delta))
    }

    fn load_versioned_event(
        &self,
        _: &CalendarOccurrence,
    ) -> impl Future<Output = Result<VersionedCalendarEvent, CalendarOperationError>> + Send + '_
    {
        ready(Err(CalendarOperationError::ServiceUnavailable))
    }

    fn create_event(
        &self,
        _: &CalendarEventCreation,
    ) -> impl Future<Output = Result<CalendarOccurrence, CalendarOperationError>> + Send + '_ {
        ready(Err(CalendarOperationError::ServiceUnavailable))
    }

    fn recover_event_creation(
        &self,
        _: &CalendarEventCreation,
    ) -> impl Future<Output = Result<CalendarOccurrence, CalendarOperationError>> + Send + '_ {
        ready(Err(CalendarOperationError::ServiceUnavailable))
    }

    fn update_event(
        &self,
        _: &CalendarEventUpdate,
    ) -> impl Future<Output = Result<CalendarOccurrence, CalendarOperationError>> + Send + '_ {
        ready(Err(CalendarOperationError::ServiceUnavailable))
    }

    fn delete_event(
        &self,
        _: &VersionedCalendarEvent,
    ) -> impl Future<Output = Result<(), CalendarOperationError>> + Send + '_ {
        let result = self.calendar_delete_result;
        let calls = Arc::clone(&self.calendar_delete_calls);
        async move {
            calls.fetch_add(1, Ordering::Relaxed);
            result
        }
    }

    fn calendar_delta_page(
        &self,
        view: &CalendarViewReference,
        _request: CalendarDeltaRequest,
    ) -> impl Future<Output = Result<CalendarDeltaResponse, CalendarOperationError>> + Send + '_
    {
        let matches_account = view.account_id() == &self.account_id;
        let gate = self.calendar_gate.clone();
        let pages = Arc::clone(&self.calendar_pages);
        async move {
            if !matches_account {
                return Err(CalendarOperationError::AccountMismatch);
            }
            if let Some(gate) = gate {
                gate.started
                    .send(())
                    .await
                    .map_err(|_| CalendarOperationError::ServiceUnavailable)?;
                gate.release
                    .recv()
                    .await
                    .map_err(|_| CalendarOperationError::ServiceUnavailable)?;
            }
            pages
                .lock()
                .expect("synthetic calendar page mutex is not poisoned")
                .pop_front()
                .ok_or(CalendarOperationError::ServiceUnavailable)
        }
    }
}
