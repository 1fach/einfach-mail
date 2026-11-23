use super::*;
use crate::test_support::mail::{
    FixtureCache, ReadStateActionResponse, ReadStateProvider, fixture,
    mail_profile_with_capabilities,
};
use einfach_mail_application::{
    AccountSessionFuture, FolderCreateRequest, FolderMoveRequest, FolderMutationOutcome,
    FollowUpFlagUpdateOutcome, MailCacheError, MailOperationError, MailSendOutcome,
    MailSendResolutionError, MailSendWorkflowError, MailSession, MailSyncReport, MailWorkflowError,
    MarkFolderReadOutcome, MessageCopyOutcome, MessageMoveOutcome, OpenedMessage,
    ReadStateUpdateOutcome, WellKnownFolderMoveOutcome,
};
use einfach_mail_domain::{
    FolderId, FolderReference, JunkStatus, MailDraft, MailFolder, MailFolderKind, MailMessage,
    MailReplyDraft, MailSendOperationId, PendingMailSend, ReadState,
};
use std::{collections::VecDeque, time::SystemTime};

#[derive(Clone, Copy)]
pub(super) enum CreateResponse {
    Confirmed,
    ConfirmedNeedsSync,
    Unknown,
    AccessDenied,
}

pub(super) struct CreateGate {
    started: tokio::sync::oneshot::Sender<()>,
    release: tokio::sync::oneshot::Receiver<()>,
}

#[derive(Clone, Copy)]
pub(super) enum RenameResponse {
    Confirmed,
    ConfirmedNeedsSync,
    Unknown,
    AccessDenied,
}

pub(super) struct RenameGate {
    pub(super) started: tokio::sync::oneshot::Sender<()>,
    pub(super) release: tokio::sync::oneshot::Receiver<()>,
}

#[derive(Clone, Copy)]
pub(super) enum MoveResponse {
    Confirmed,
    ConfirmedNeedsSync,
    Unknown,
    AccessDenied,
}

pub(super) struct MoveGate {
    pub(super) started: tokio::sync::oneshot::Sender<()>,
    pub(super) release: tokio::sync::oneshot::Receiver<()>,
}

pub(super) struct MoveQueryGate {
    pub(super) started: tokio::sync::oneshot::Sender<()>,
    pub(super) release: tokio::sync::oneshot::Receiver<()>,
}

struct CreateSessionState {
    account: AccountId,
    folders: Vec<MailFolder>,
    folder_reads: usize,
    requests: Vec<FolderCreateRequest>,
    responses: VecDeque<CreateResponse>,
    gate: Option<CreateGate>,
    rename_requests: Vec<einfach_mail_application::FolderRenameRequest>,
    rename_responses: VecDeque<RenameResponse>,
    rename_gate: Option<RenameGate>,
    fail_refresh_after_rename: bool,
    fail_next_folder_read: bool,
    move_destinations: Option<VecDeque<Result<Vec<MailFolder>, MailWorkflowError>>>,
    move_destination_reads: usize,
    move_query_gate: Option<MoveQueryGate>,
    move_requests: Vec<FolderMoveRequest>,
    move_responses: VecDeque<MoveResponse>,
    move_gate: Option<MoveGate>,
    fail_next_sync: bool,
}

pub(super) struct CreateSession {
    delegate: Arc<dyn MailSession>,
    state: Arc<Mutex<CreateSessionState>>,
}

impl CreateSession {
    pub(super) fn new(
        delegate: Arc<dyn MailSession>,
        account: AccountId,
        cache: &FixtureCache,
        responses: impl IntoIterator<Item = CreateResponse>,
        gate: Option<CreateGate>,
    ) -> Self {
        let folders = cache
            .0
            .lock()
            .expect("fixture cache mutex is healthy")
            .folders
            .clone();
        Self {
            delegate,
            state: Arc::new(Mutex::new(CreateSessionState {
                account,
                folders,
                folder_reads: 0,
                requests: Vec::new(),
                responses: responses.into_iter().collect(),
                gate,
                rename_requests: Vec::new(),
                rename_responses: VecDeque::new(),
                rename_gate: None,
                fail_refresh_after_rename: false,
                fail_next_folder_read: false,
                move_destinations: None,
                move_destination_reads: 0,
                move_query_gate: None,
                move_requests: Vec::new(),
                move_responses: VecDeque::new(),
                move_gate: None,
                fail_next_sync: false,
            })),
        }
    }

    pub(super) fn with_rename(
        self,
        responses: impl IntoIterator<Item = RenameResponse>,
        gate: Option<RenameGate>,
        fail_refresh_after_rename: bool,
    ) -> Self {
        let mut state = self.state.lock().expect("create-session mutex is healthy");
        state.rename_responses = responses.into_iter().collect();
        state.rename_gate = gate;
        state.fail_refresh_after_rename = fail_refresh_after_rename;
        drop(state);
        self
    }

    pub(super) fn rename_requests(&self) -> Vec<einfach_mail_application::FolderRenameRequest> {
        self.state
            .lock()
            .expect("create-session mutex is healthy")
            .rename_requests
            .clone()
    }

    pub(super) fn with_move_destinations(
        self,
        responses: impl IntoIterator<Item = Result<Vec<MailFolder>, MailWorkflowError>>,
        gate: Option<MoveQueryGate>,
    ) -> Self {
        let mut state = self.state.lock().expect("create-session mutex is healthy");
        state.move_destinations = Some(responses.into_iter().collect());
        state.move_query_gate = gate;
        drop(state);
        self
    }

    pub(super) fn with_move(
        self,
        responses: impl IntoIterator<Item = MoveResponse>,
        gate: Option<MoveGate>,
    ) -> Self {
        let mut state = self.state.lock().expect("create-session mutex is healthy");
        state.move_responses = responses.into_iter().collect();
        state.move_gate = gate;
        drop(state);
        self
    }

    pub(super) fn fail_next_sync(&self) {
        self.state
            .lock()
            .expect("create-session mutex is healthy")
            .fail_next_sync = true;
    }

    pub(super) fn move_requests(&self) -> Vec<FolderMoveRequest> {
        self.state
            .lock()
            .expect("create-session mutex is healthy")
            .move_requests
            .clone()
    }

    pub(super) fn move_destination_reads(&self) -> usize {
        self.state
            .lock()
            .expect("create-session mutex is healthy")
            .move_destination_reads
    }

    fn requests(&self) -> Vec<FolderCreateRequest> {
        self.state
            .lock()
            .expect("create-session mutex is healthy")
            .requests
            .clone()
    }

    pub(super) fn folder_reads(&self) -> usize {
        self.state
            .lock()
            .expect("create-session mutex is healthy")
            .folder_reads
    }
}

impl MailSession for CreateSession {
    fn synchronize_account<'a>(
        &'a self,
        sync_started_at: SystemTime,
        progress_handler: &'a (dyn Fn(MailSyncProgress) + Send + Sync),
    ) -> AccountSessionFuture<'a, Result<MailSyncReport, MailWorkflowError>> {
        let fail_next_sync = {
            let mut state = self.state.lock().expect("create-session mutex is healthy");
            std::mem::take(&mut state.fail_next_sync)
        };
        if fail_next_sync {
            Box::pin(async {
                Err(MailWorkflowError::Provider(
                    MailOperationError::ServiceUnavailable,
                ))
            })
        } else {
            self.delegate
                .synchronize_account(sync_started_at, progress_handler)
        }
    }

    fn list_cached_folders(
        &self,
    ) -> AccountSessionFuture<'_, Result<Vec<MailFolder>, MailWorkflowError>> {
        let result = {
            let mut state = self.state.lock().expect("create-session mutex is healthy");
            state.folder_reads += 1;
            if state.fail_next_folder_read {
                state.fail_next_folder_read = false;
                Err(MailWorkflowError::Provider(
                    MailOperationError::ServiceUnavailable,
                ))
            } else {
                Ok(state.folders.clone())
            }
        };
        Box::pin(async move { result })
    }

    fn list_folder_move_destinations<'a>(
        &'a self,
        source: &'a FolderReference,
    ) -> AccountSessionFuture<'a, Result<Vec<MailFolder>, MailWorkflowError>> {
        let injected = {
            let mut state = self.state.lock().expect("create-session mutex is healthy");
            state.move_destination_reads += 1;
            let gate = state.move_query_gate.take();
            state.move_destinations.as_mut().map(|responses| {
                (
                    gate,
                    responses.pop_front().unwrap_or_else(|| {
                        Err(MailWorkflowError::Provider(
                            MailOperationError::UnsupportedOperation,
                        ))
                    }),
                )
            })
        };
        if let Some((gate, result)) = injected {
            Box::pin(async move {
                if let Some(gate) = gate {
                    gate.started
                        .send(())
                        .expect("folder-move query test waits at its provider gate");
                    gate.release
                        .await
                        .expect("folder-move query test releases its provider gate");
                }
                result
            })
        } else {
            self.delegate.list_folder_move_destinations(source)
        }
    }

    fn list_cached_messages<'a>(
        &'a self,
        folder: &'a FolderReference,
    ) -> AccountSessionFuture<'a, Result<Vec<MailMessage>, MailWorkflowError>> {
        self.delegate.list_cached_messages(folder)
    }

    fn cached_sync_state<'a>(
        &'a self,
        folder: &'a FolderReference,
    ) -> AccountSessionFuture<'a, Result<Option<MailSyncState>, MailWorkflowError>> {
        self.delegate.cached_sync_state(folder)
    }

    fn folder_write_sync_required<'a>(
        &'a self,
        folder: &'a FolderReference,
    ) -> AccountSessionFuture<'a, Result<bool, MailWorkflowError>> {
        self.delegate.folder_write_sync_required(folder)
    }

    fn create_folder<'a>(
        &'a self,
        request: FolderCreateRequest,
    ) -> AccountSessionFuture<'a, Result<FolderMutationOutcome, MailWorkflowError>> {
        let state = Arc::clone(&self.state);
        Box::pin(async move {
            let (gate, response, reference) = {
                let mut state = state.lock().expect("create-session mutex is healthy");
                state.requests.push(request.clone());
                let response = state
                    .responses
                    .pop_front()
                    .unwrap_or(CreateResponse::AccessDenied);
                let reference = FolderReference::new(
                    state.account.clone(),
                    FolderId::try_from(format!("synthetic-folder-{}", state.requests.len()))
                        .expect("synthetic folder ID is valid"),
                );
                (state.gate.take(), response, reference)
            };
            if let Some(gate) = gate {
                gate.started
                    .send(())
                    .expect("folder-create test waits for the pending write");
                gate.release
                    .await
                    .expect("folder-create test releases the pending write");
            }
            match response {
                CreateResponse::Confirmed => {
                    let folder = MailFolder::new(
                        reference.clone(),
                        request.parent().cloned(),
                        request.display_name().as_str().to_owned(),
                    )
                    .expect("synthetic created folder is valid");
                    state
                        .lock()
                        .expect("create-session mutex is healthy")
                        .folders
                        .push(folder);
                    Ok(FolderMutationOutcome::ConfirmedAndSynced(reference))
                }
                CreateResponse::ConfirmedNeedsSync => {
                    Ok(FolderMutationOutcome::ConfirmedNeedsSync(reference))
                }
                CreateResponse::Unknown => Ok(FolderMutationOutcome::OutcomeUnknownNeedsSync),
                CreateResponse::AccessDenied => Err(MailWorkflowError::Provider(
                    MailOperationError::AccessDenied,
                )),
            }
        })
    }

    fn rename_folder<'a>(
        &'a self,
        request: einfach_mail_application::FolderRenameRequest,
    ) -> AccountSessionFuture<'a, Result<FolderMutationOutcome, MailWorkflowError>> {
        let state = Arc::clone(&self.state);
        Box::pin(async move {
            let (gate, response) = {
                let mut state = state.lock().expect("create-session mutex is healthy");
                state.rename_requests.push(request.clone());
                (
                    state.rename_gate.take(),
                    state
                        .rename_responses
                        .pop_front()
                        .unwrap_or(RenameResponse::AccessDenied),
                )
            };
            if let Some(gate) = gate {
                gate.started
                    .send(())
                    .expect("folder-rename test waits for the pending write");
                gate.release
                    .await
                    .expect("folder-rename test releases the pending write");
            }
            match response {
                RenameResponse::Confirmed => {
                    let mut state = state.lock().expect("create-session mutex is healthy");
                    let current = state
                        .folders
                        .iter()
                        .find(|folder| folder.reference() == request.folder())
                        .cloned();
                    if let Some(current) = current {
                        let renamed = MailFolder::new(
                            request.folder().clone(),
                            current.parent().cloned(),
                            request.display_name().as_str().to_owned(),
                        )
                        .expect("synthetic renamed folder is valid")
                        .with_kind(current.kind())
                        .with_unread_count(current.unread_count());
                        if let Some(entry) = state
                            .folders
                            .iter_mut()
                            .find(|folder| folder.reference() == request.folder())
                        {
                            *entry = renamed;
                        }
                    }
                    if state.fail_refresh_after_rename {
                        state.fail_next_folder_read = true;
                    }
                    Ok(FolderMutationOutcome::ConfirmedAndSynced(
                        request.folder().clone(),
                    ))
                }
                RenameResponse::ConfirmedNeedsSync => Ok(
                    FolderMutationOutcome::ConfirmedNeedsSync(request.folder().clone()),
                ),
                RenameResponse::Unknown => Ok(FolderMutationOutcome::OutcomeUnknownNeedsSync),
                RenameResponse::AccessDenied => Err(MailWorkflowError::Provider(
                    MailOperationError::AccessDenied,
                )),
            }
        })
    }

    fn move_folder<'a>(
        &'a self,
        request: FolderMoveRequest,
    ) -> AccountSessionFuture<'a, Result<FolderMutationOutcome, MailWorkflowError>> {
        let state = Arc::clone(&self.state);
        Box::pin(async move {
            let (gate, response) = {
                let mut state = state.lock().expect("create-session mutex is healthy");
                state.move_requests.push(request.clone());
                (
                    state.move_gate.take(),
                    state
                        .move_responses
                        .pop_front()
                        .unwrap_or(MoveResponse::AccessDenied),
                )
            };
            if let Some(gate) = gate {
                gate.started
                    .send(())
                    .expect("folder-move test waits for the pending write");
                gate.release
                    .await
                    .expect("folder-move test releases the pending write");
            }
            match response {
                MoveResponse::Confirmed => {
                    let mut state = state.lock().expect("create-session mutex is healthy");
                    if let Some(current) = state
                        .folders
                        .iter()
                        .find(|folder| folder.reference() == request.folder())
                        .cloned()
                    {
                        let moved = MailFolder::new(
                            request.folder().clone(),
                            Some(request.destination().clone()),
                            current.display_name().to_owned(),
                        )
                        .expect("synthetic moved folder is valid")
                        .with_kind(current.kind())
                        .with_unread_count(current.unread_count());
                        if let Some(folder) = state
                            .folders
                            .iter_mut()
                            .find(|folder| folder.reference() == request.folder())
                        {
                            *folder = moved;
                        }
                    }
                    Ok(FolderMutationOutcome::ConfirmedAndSynced(
                        request.folder().clone(),
                    ))
                }
                MoveResponse::ConfirmedNeedsSync => Ok(FolderMutationOutcome::ConfirmedNeedsSync(
                    request.folder().clone(),
                )),
                MoveResponse::Unknown => Ok(FolderMutationOutcome::OutcomeUnknownNeedsSync),
                MoveResponse::AccessDenied => Err(MailWorkflowError::Provider(
                    MailOperationError::AccessDenied,
                )),
            }
        })
    }

    fn mark_folder_read<'a>(
        &'a self,
        folder: &'a FolderReference,
    ) -> AccountSessionFuture<'a, Result<MarkFolderReadOutcome, MailWorkflowError>> {
        self.delegate.mark_folder_read(folder)
    }

    fn open_message<'a>(
        &'a self,
        folder: &'a FolderReference,
        message_id: &'a MessageId,
    ) -> AccountSessionFuture<'a, Result<OpenedMessage, MailWorkflowError>> {
        self.delegate.open_message(folder, message_id)
    }

    fn set_message_read_state<'a>(
        &'a self,
        folder: &'a FolderReference,
        message_id: &'a MessageId,
        requested: ReadState,
    ) -> AccountSessionFuture<'a, Result<ReadStateUpdateOutcome, MailWorkflowError>> {
        self.delegate
            .set_message_read_state(folder, message_id, requested)
    }

    fn set_message_follow_up_flag_status<'a>(
        &'a self,
        folder: &'a FolderReference,
        message_id: &'a MessageId,
        status: einfach_mail_domain::FollowUpFlagStatus,
    ) -> AccountSessionFuture<'a, Result<FollowUpFlagUpdateOutcome, MailWorkflowError>> {
        self.delegate
            .set_message_follow_up_flag_status(folder, message_id, status)
    }

    fn move_message<'a>(
        &'a self,
        source_folder: &'a FolderReference,
        message_id: &'a MessageId,
        destination_folder: &'a FolderReference,
    ) -> AccountSessionFuture<'a, Result<MessageMoveOutcome, MailWorkflowError>> {
        self.delegate
            .move_message(source_folder, message_id, destination_folder)
    }

    fn copy_message<'a>(
        &'a self,
        source_folder: &'a FolderReference,
        message_id: &'a MessageId,
        destination_folder: &'a FolderReference,
    ) -> AccountSessionFuture<'a, Result<MessageCopyOutcome, MailWorkflowError>> {
        self.delegate
            .copy_message(source_folder, message_id, destination_folder)
    }

    fn move_message_to_well_known_folder<'a>(
        &'a self,
        source_folder: &'a FolderReference,
        message_id: &'a MessageId,
        destination: MailFolderKind,
    ) -> AccountSessionFuture<'a, Result<WellKnownFolderMoveOutcome, MailWorkflowError>> {
        self.delegate
            .move_message_to_well_known_folder(source_folder, message_id, destination)
    }

    fn set_junk_status<'a>(
        &'a self,
        source_folder: &'a FolderReference,
        message_id: &'a MessageId,
        status: JunkStatus,
    ) -> AccountSessionFuture<'a, Result<WellKnownFolderMoveOutcome, MailWorkflowError>> {
        self.delegate
            .set_junk_status(source_folder, message_id, status)
    }

    fn send_message<'a>(
        &'a self,
        draft: MailDraft,
        created_at: SystemTime,
    ) -> AccountSessionFuture<'a, Result<MailSendOutcome, MailSendWorkflowError>> {
        self.delegate.send_message(draft, created_at)
    }

    fn reply_to_message<'a>(
        &'a self,
        draft: MailReplyDraft,
        created_at: SystemTime,
    ) -> AccountSessionFuture<'a, Result<MailSendOutcome, MailSendWorkflowError>> {
        self.delegate.reply_to_message(draft, created_at)
    }

    fn load_pending_send(
        &self,
    ) -> AccountSessionFuture<'_, Result<Option<PendingMailSend>, MailCacheError>> {
        self.delegate.load_pending_send()
    }

    fn resolve_pending_send<'a>(
        &'a self,
        operation_id: MailSendOperationId,
    ) -> AccountSessionFuture<'a, Result<(), MailSendResolutionError>> {
        self.delegate.resolve_pending_send(operation_id)
    }
}

fn create_capabilities() -> MailCapabilities {
    MailCapabilities::from_actions([MailAction::CreateFolder])
}

async fn open_create_fixture(
    cx: &mut TestAppContext,
    capabilities: MailCapabilities,
    responses: impl IntoIterator<Item = CreateResponse>,
    gate: Option<CreateGate>,
) -> (Entity<MailView>, Arc<CreateSession>, &mut VisualTestContext) {
    cx.update(gpui_kit::init);
    let account = synthetic_account_id();
    let profile = mail_profile_with_capabilities(account.clone(), capabilities);
    let (_, cache, _) = fixture(account.clone());
    let folders = cache
        .0
        .lock()
        .expect("fixture cache mutex is healthy")
        .folders
        .clone();
    let provider = ReadStateProvider::new(
        ReadStateActionResponse::Confirm,
        Arc::new(Mutex::new(Vec::new())),
    )
    .with_folders(folders);
    let delegate: Arc<dyn MailSession> = Arc::new(MailWorkflow::new(
        profile.id().clone(),
        provider,
        cache.clone(),
    ));
    let session = Arc::new(CreateSession::new(
        delegate, account, &cache, responses, gate,
    ));
    let workflow: Arc<dyn MailSession> = session.clone();
    let mut mail_view = None;
    let (_, context) = cx.add_window_view(|window, cx| {
        let (root, view) = test_mail_workspace(profile, workflow, window, cx);
        mail_view = Some(view);
        root
    });
    let view = mail_view.expect("folder-create view is retained for assertions");
    wait_for_mail_sync_to_finish(context, &view).await;
    draw_mail_view(context);
    if capabilities.supports(MailAction::CreateFolder) {
        let ready = context.cx.update(|app| {
            let view = view.read(app);
            (
                matches!(view.sync_status, SyncStatus::UpToDate),
                view.mail_write_recovery_reason.is_none(),
                view.selected_folder_write_sync_required,
                view.account_write_allowed(MailAction::CreateFolder),
            )
        });
        assert!(
            ready.3,
            "folder creation account preflight state: {ready:?}"
        );
    }
    (view, session, context)
}

fn open_create_dialog(context: &mut VisualTestContext) {
    let trigger = context
        .debug_bounds("mail-folder-create")
        .expect("Create folder is offered for the enabled profile");
    context.simulate_click(trigger.center(), Modifiers::default());
    context.run_until_parked();
    draw_mail_view(context);
}

async fn wait_for_create_status(
    context: &mut VisualTestContext,
    view: &Entity<MailView>,
    status: super::super::folder_create::FolderCreateStatus,
) {
    wait_for_ui_condition(context, |_, app| {
        view.read(app).folder_create_status == status
    })
    .await;
}

fn enter_folder_name(context: &mut VisualTestContext, name: &str) {
    assert!(context.update(|window, _| {
        window
            .within("dialog")
            .try_find_by_label("Folder name")
            .is_some()
    }));
    context.simulate_input(name);
    draw_mail_view(context);
}

fn submit_folder_create(context: &mut VisualTestContext) {
    let submit = context
        .debug_bounds("mail-folder-create-submit")
        .expect("dialog exposes the Create action");
    context.simulate_click(submit.center(), Modifiers::default());
    context.run_until_parked();
    draw_mail_view(context);
}

fn focus_create_submit_with_tab(context: &mut VisualTestContext) {
    for _ in 0..6 {
        if context.update(|window, _| window.find("mail-folder-create-submit").focused())
            == Some(true)
        {
            return;
        }
        context.simulate_keystrokes("tab");
        context.run_until_parked();
        draw_mail_view(context);
    }
    panic!("Tab traversal reaches the Create folder action");
}

#[gpui_kit::test]
async fn folder_navigation_offers_create_only_for_create_folder_capability(
    cx: &mut TestAppContext,
) {
    let (_, _, context) = open_create_fixture(cx, MailCapabilities::read_only(), [], None).await;
    assert!(context.debug_bounds("mail-folder-create").is_none());

    let (view, _, context) = open_create_fixture(cx, create_capabilities(), [], None).await;
    assert!(context.debug_bounds("mail-folder-create").is_some());
    for selector in [
        "mail-folder-rename",
        "mail-folder-move",
        "mail-folder-delete",
        "mail-folder-empty",
    ] {
        assert!(context.debug_bounds(selector).is_none());
    }
    context.cx.update(|cx| {
        view.update(cx, |view, _| {
            view.sync_status = SyncStatus::Failed(MailWorkflowError::AccountSyncRequired);
        });
    });
    draw_mail_view(context);
    assert_eq!(
        context.update(|window, _| window.find("mail-folder-create").disabled()),
        Some(true),
        "folder creation stays disabled until account sync is safe"
    );
    open_create_dialog(context);
    assert!(!context.update(|window, app| window.has_active_dialog(app)));
}

#[gpui_kit::test]
async fn create_folder_dialog_submits_root_and_selected_parent(cx: &mut TestAppContext) {
    let (view, session, context) = open_create_fixture(
        cx,
        create_capabilities(),
        [CreateResponse::Confirmed, CreateResponse::Confirmed],
        None,
    )
    .await;
    open_create_dialog(context);
    wait_for_ui_condition(context, |window, app| window.has_active_dialog(app)).await;
    assert_eq!(
        context.update(|window, _| window.find("mail-folder-create-name").focused()),
        Some(true),
        "the folder-name input receives initial focus"
    );
    enter_folder_name(context, "Synthetic root folder");
    submit_folder_create(context);
    wait_for_create_status(
        context,
        &view,
        super::super::folder_create::FolderCreateStatus::Confirmed,
    )
    .await;
    assert_eq!(session.requests()[0].parent(), None);
    assert_eq!(
        session.requests()[0].display_name().as_str(),
        "Synthetic root folder"
    );

    let close = context
        .debug_bounds("mail-folder-create-submit")
        .expect("completed create offers Done");
    context.simulate_click(close.center(), Modifiers::default());
    context.run_until_parked();
    draw_mail_view(context);
    open_create_dialog(context);
    wait_for_ui_condition(context, |window, app| window.has_active_dialog(app)).await;
    enter_folder_name(context, "Synthetic child folder");
    context.simulate_keystrokes("tab");
    assert_eq!(
        context.update(|window, _| window.find("mail-folder-create-parent").focused()),
        Some(true),
        "Tab reaches the parent picker"
    );
    context.simulate_keystrokes("enter");
    context.run_until_parked();
    draw_mail_view(context);
    context.simulate_keystrokes("down down enter");
    context.run_until_parked();
    draw_mail_view(context);
    focus_create_submit_with_tab(context);
    context.simulate_keystrokes("enter");
    context.run_until_parked();
    draw_mail_view(context);
    wait_for_create_status(
        context,
        &view,
        super::super::folder_create::FolderCreateStatus::Confirmed,
    )
    .await;
    let requests = session.requests();
    let archive = requests[1]
        .parent()
        .expect("selected parent remains an exact folder reference");
    assert_eq!(archive.folder_id().as_str(), "archive");
    assert_eq!(
        requests[1].display_name().as_str(),
        "Synthetic child folder"
    );
}

#[gpui_kit::test]
async fn create_folder_pending_state_blocks_duplicate_submission(cx: &mut TestAppContext) {
    let (started, wait_started) = tokio::sync::oneshot::channel();
    let (release, wait_release) = tokio::sync::oneshot::channel();
    let (view, session, context) = open_create_fixture(
        cx,
        create_capabilities(),
        [CreateResponse::Confirmed],
        Some(CreateGate {
            started,
            release: wait_release,
        }),
    )
    .await;
    open_create_dialog(context);
    wait_for_ui_condition(context, |window, app| window.has_active_dialog(app)).await;
    enter_folder_name(context, "Synthetic pending folder");
    submit_folder_create(context);
    wait_started
        .await
        .expect("the test waits until the workflow receives Create");
    assert_eq!(
        context.cx.update(|app| view.read(app).folder_create_status),
        super::super::folder_create::FolderCreateStatus::Pending
    );
    assert_eq!(
        context.update(|window, _| window.find("mail-folder-create-submit").disabled()),
        Some(true),
        "Create is disabled while the workflow is pending"
    );
    submit_folder_create(context);
    assert_eq!(session.requests().len(), 1);
    release
        .send(())
        .expect("pending Create is released by the test");
    wait_for_create_status(
        context,
        &view,
        super::super::folder_create::FolderCreateStatus::Confirmed,
    )
    .await;
}

#[gpui_kit::test]
async fn confirmed_folder_create_refreshes_navigation(cx: &mut TestAppContext) {
    let (view, _, context) =
        open_create_fixture(cx, create_capabilities(), [CreateResponse::Confirmed], None).await;
    open_create_dialog(context);
    wait_for_ui_condition(context, |window, app| window.has_active_dialog(app)).await;
    enter_folder_name(context, "Synthetic visible folder");
    submit_folder_create(context);
    wait_for_create_status(
        context,
        &view,
        super::super::folder_create::FolderCreateStatus::Confirmed,
    )
    .await;
    draw_mail_view(context);
    assert!(context.update(|window, _| {
        window
            .try_find_by_label("Synthetic visible folder")
            .is_some()
    }));
    assert!(context.update(|window, _| window.try_find_by_label("Folder created.").is_some()));
}

#[gpui_kit::test]
async fn folder_create_sync_failure_explains_refresh_before_retry(cx: &mut TestAppContext) {
    let (view, session, context) = open_create_fixture(
        cx,
        create_capabilities(),
        [CreateResponse::ConfirmedNeedsSync],
        None,
    )
    .await;
    let folder_reads_before_create = session.folder_reads();
    open_create_dialog(context);
    wait_for_ui_condition(context, |window, app| window.has_active_dialog(app)).await;
    enter_folder_name(context, "Synthetic uncertain cache folder");
    submit_folder_create(context);
    wait_for_create_status(
        context,
        &view,
        super::super::folder_create::FolderCreateStatus::NeedsSync,
    )
    .await;
    assert!(context.update(|window, _| {
        window
            .within("dialog")
            .try_find_by_label(super::super::folder_change::FOLDER_CHANGE_REFRESH_FAILED_MESSAGE)
            .is_some()
    }));
    assert_eq!(session.requests().len(), 1);
    assert_eq!(session.folder_reads(), folder_reads_before_create);
}

#[gpui_kit::test]
async fn unknown_folder_create_requires_sync_without_claiming_success(cx: &mut TestAppContext) {
    let (view, session, context) =
        open_create_fixture(cx, create_capabilities(), [CreateResponse::Unknown], None).await;
    open_create_dialog(context);
    wait_for_ui_condition(context, |window, app| window.has_active_dialog(app)).await;
    enter_folder_name(context, "Synthetic unknown folder");
    submit_folder_create(context);
    wait_for_create_status(
        context,
        &view,
        super::super::folder_create::FolderCreateStatus::OutcomeUnknown,
    )
    .await;
    assert!(context.update(|window, _| {
        window
            .within("dialog")
            .try_find_by_label(super::super::folder_create::FOLDER_CREATE_OUTCOME_UNKNOWN_MESSAGE)
            .is_some()
    }));
    assert!(context.update(|window, _| {
        window
            .within("dialog")
            .try_find_by_label("Folder created.")
            .is_none()
    }));
    assert_eq!(session.requests().len(), 1);
}

#[gpui_kit::test]
async fn folder_create_failure_preserves_name_and_shows_safe_feedback(cx: &mut TestAppContext) {
    let (view, session, context) = open_create_fixture(
        cx,
        create_capabilities(),
        [CreateResponse::AccessDenied, CreateResponse::Confirmed],
        None,
    )
    .await;
    open_create_dialog(context);
    wait_for_ui_condition(context, |window, app| window.has_active_dialog(app)).await;
    enter_folder_name(context, "Synthetic retry name");
    submit_folder_create(context);
    wait_for_create_status(
        context,
        &view,
        super::super::folder_create::FolderCreateStatus::Failed(
            "The mail server denied mail access. Review account permissions and try again.",
        ),
    )
    .await;
    assert!(context.update(|window, _| {
        window
            .try_find_by_label(
                "The mail server denied mail access. Review account permissions and try again.",
            )
            .is_some()
    }));
    assert!(context.update(|window, _| {
        window
            .try_find_by_label("synthetic provider detail")
            .is_none()
    }));
    submit_folder_create(context);
    wait_for_create_status(
        context,
        &view,
        super::super::folder_create::FolderCreateStatus::Confirmed,
    )
    .await;
    assert_eq!(session.requests().len(), 2);
    assert_eq!(
        session.requests()[1].display_name().as_str(),
        "Synthetic retry name"
    );
}

#[gpui_kit::test]
async fn folder_create_dialog_escape_restores_focus(cx: &mut TestAppContext) {
    let (_, _, context) = open_create_fixture(cx, create_capabilities(), [], None).await;
    open_create_dialog(context);
    wait_for_ui_condition(context, |window, app| window.has_active_dialog(app)).await;
    assert_eq!(
        context.update(|window, _| window.find("mail-folder-create-name").focused()),
        Some(true),
        "the name field receives initial focus"
    );
    context.simulate_keystrokes("escape");
    context.run_until_parked();
    draw_mail_view(context);
    assert!(!context.update(|window, app| window.has_active_dialog(app)));
    assert_eq!(
        context.update(|window, _| window.find("mail-folder-create").focused()),
        Some(true),
        "Escape returns focus to the folder-create command"
    );
}
