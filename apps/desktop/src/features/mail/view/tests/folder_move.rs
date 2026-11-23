use super::folder_create::{CreateResponse, CreateSession, MoveGate, MoveQueryGate, MoveResponse};
use super::*;
use einfach_mail_application::FolderMoveRequest;

struct MoveFixture {
    capabilities: MailCapabilities,
    destination_results: Vec<Result<Vec<MailFolder>, MailWorkflowError>>,
    query_gate: Option<MoveQueryGate>,
    move_responses: Vec<MoveResponse>,
    move_gate: Option<MoveGate>,
}

impl MoveFixture {
    fn new(
        capabilities: MailCapabilities,
        destination_results: impl IntoIterator<Item = Result<Vec<MailFolder>, MailWorkflowError>>,
        move_responses: impl IntoIterator<Item = MoveResponse>,
    ) -> Self {
        Self {
            capabilities,
            destination_results: destination_results.into_iter().collect(),
            query_gate: None,
            move_responses: move_responses.into_iter().collect(),
            move_gate: None,
        }
    }

    fn with_query_gate(mut self, gate: MoveQueryGate) -> Self {
        self.query_gate = Some(gate);
        self
    }

    fn with_move_gate(mut self, gate: MoveGate) -> Self {
        self.move_gate = Some(gate);
        self
    }
}

fn folder_reference(account: &AccountId, id: &str) -> FolderReference {
    FolderReference::new(
        account.clone(),
        FolderId::try_from(id.to_owned()).expect("synthetic folder ID is valid"),
    )
}

fn visible_folder(
    reference: &FolderReference,
    parent: Option<FolderReference>,
    name: &str,
) -> MailFolder {
    MailFolder::new(reference.clone(), parent, name.to_owned()).expect("synthetic folder is valid")
}

async fn open_move_fixture(
    cx: &mut TestAppContext,
    move_fixture: MoveFixture,
) -> (
    Entity<MailView>,
    Arc<CreateSession>,
    &mut VisualTestContext,
    FolderReference,
    FolderReference,
) {
    cx.update(gpui_kit::init);
    let account = synthetic_account_id();
    let profile = mail_profile_with_capabilities(account.clone(), move_fixture.capabilities);
    let (_, cache, _) = fixture(account.clone());
    let source = folder_reference(&account, "projects");
    let destination = folder_reference(&account, "archive");
    let folders = {
        let mut cache_state = cache.0.lock().expect("fixture cache mutex is healthy");
        cache_state
            .folders
            .push(visible_folder(&source, None, "Projects"));
        cache_state
            .folders
            .push(visible_folder(&destination, None, "Archive"));
        cache_state.folders.clone()
    };
    let provider = ReadStateProvider::new(
        ReadStateActionResponse::Confirm,
        Arc::new(Mutex::new(Vec::new())),
    )
    .with_folders(folders);
    let delegate: Arc<dyn MailSession> =
        Arc::new(MailWorkflow::new(account.clone(), provider, cache.clone()));
    let session = Arc::new(
        CreateSession::new(
            delegate,
            account,
            &cache,
            [CreateResponse::AccessDenied],
            None,
        )
        .with_move_destinations(move_fixture.destination_results, move_fixture.query_gate)
        .with_move(move_fixture.move_responses, move_fixture.move_gate),
    );
    let workflow: Arc<dyn MailSession> = session.clone();
    let mut mail_view = None;
    let (_, context) = cx.add_window_view(|window, cx| {
        let (root, view) = test_mail_workspace(profile, workflow, window, cx);
        mail_view = Some(view);
        root
    });
    let view = mail_view.expect("folder-move view is retained for assertions");
    wait_for_mail_sync_to_finish(context, &view).await;
    draw_mail_view(context);
    if context.cx.update(|app| {
        view.read(app)
            .profile
            .capabilities()
            .mail()
            .supports(MailAction::MoveFolder)
    }) {
        assert!(
            context
                .cx
                .update(|app| view.read(app).account_write_allowed(MailAction::MoveFolder)),
            "folder Move is available after initial account sync"
        );
    }
    (view, session, context, source, destination)
}

fn open_move_picker(context: &mut VisualTestContext) {
    let options = context
        .debug_bounds("mail-folder-options:projects")
        .expect("Move capability exposes the Projects folder options");
    context.simulate_click(options.center(), Modifiers::default());
    context.run_until_parked();
    draw_mail_view(context);
    let move_item = context.update(|window, _| window.find_by_label("Move…").bounds());
    context.simulate_click(move_item.center(), Modifiers::default());
    context.run_until_parked();
    draw_mail_view(context);
}

async fn wait_for_move_status(
    context: &mut VisualTestContext,
    view: &Entity<MailView>,
    status: super::super::folder_move::FolderMoveStatus,
) {
    wait_for_ui_condition(context, |_, app| {
        view.read(app).folder_move_status == status
    })
    .await;
    draw_mail_view(context);
}

fn submit_move(context: &mut VisualTestContext) {
    let submit = context
        .debug_bounds("mail-folder-move-submit")
        .expect("Move dialog exposes its submit control");
    context.simulate_click(submit.center(), Modifiers::default());
    context.run_until_parked();
    draw_mail_view(context);
}

fn choose_destination_by_pointer(
    context: &mut VisualTestContext,
    destination: &FolderReference,
    label: &str,
) {
    let option = context.update(|window, _| {
        let dialog = window.within("mail-folder-move-dialog");
        let selector = format!(
            "mail-folder-move-option:{}",
            destination.folder_id().as_str()
        );
        let option = dialog.find(selector);
        assert_eq!(option.label(), Some(label));
        let bounds = option.bounds();
        assert!(bounds.size.height > px(0.));
        bounds
    });
    context.simulate_click(option.center(), Modifiers::default());
    context.run_until_parked();
    draw_mail_view(context);
}

fn assert_move_feedback(
    context: &mut VisualTestContext,
    expected_role: Role,
    expected_message: &str,
) {
    let (role, label) = context.update(|window, _| {
        let feedback = window.find("mail-folder-move-feedback");
        (feedback.role(), feedback.label().map(str::to_owned))
    });
    assert_eq!(role, Some(expected_role));
    assert_eq!(label.as_deref(), Some(expected_message));
}

fn view_state<R>(
    context: &mut VisualTestContext,
    view: &Entity<MailView>,
    read: impl FnOnce(&MailView) -> R,
) -> R {
    context.cx.update(|app| read(view.read(app)))
}

fn ews_supported_mail_capabilities_with_folder_move() -> MailCapabilities {
    MailCapabilities::from_actions([
        MailAction::SetReadState,
        MailAction::SetFollowUpFlagStatus,
        MailAction::Move,
        MailAction::Delete,
        MailAction::SetJunkStatus,
        MailAction::Copy,
        MailAction::CreateFolder,
        MailAction::RenameFolder,
        MailAction::MoveFolder,
    ])
}

#[gpui_kit::test]
async fn folder_move_command_is_hidden_without_its_exact_capability(cx: &mut TestAppContext) {
    let fixture = MoveFixture::new(MailCapabilities::from_actions([]), [], []);
    let (_, session, context, _, _) = open_move_fixture(cx, fixture).await;

    assert!(
        context
            .debug_bounds("mail-folder-options:projects")
            .is_none()
    );
    assert_eq!(session.move_destination_reads(), 0);
    assert!(context.update(|window, app| !window.has_active_dialog(app)));
}

#[gpui_kit::test]
async fn folder_move_picker_uses_the_app_candidates_and_moves_the_exact_selection(
    cx: &mut TestAppContext,
) {
    let account = synthetic_account_id();
    let destination = folder_reference(&account, "archive");
    let options = vec![visible_folder(&destination, None, "Archive")];
    let fixture = MoveFixture::new(
        ews_supported_mail_capabilities_with_folder_move(),
        [Ok(options)],
        [MoveResponse::Confirmed],
    );
    let (view, session, context, source, destination) = open_move_fixture(cx, fixture).await;
    let folder_reads_before_move = session.folder_reads();

    open_move_picker(context);
    wait_for_move_status(
        context,
        &view,
        super::super::folder_move::FolderMoveStatus::Ready,
    )
    .await;
    assert_eq!(session.move_destination_reads(), 1);
    wait_for_ui_condition(context, |window, _| {
        window
            .within("mail-folder-move-dialog")
            .try_find_by_label("Archive")
            .is_some()
    })
    .await;
    assert_eq!(
        context.update(|window, _| window.find("mail-folder-move-destinations").focused()),
        Some(true),
        "the destination list receives focus after query completion"
    );
    context.simulate_keystrokes("down enter");
    context.run_until_parked();
    draw_mail_view(context);
    assert_ne!(
        context.update(|window, _| window.find("mail-folder-move-submit").disabled()),
        Some(true),
        "choosing an application candidate enables Move"
    );

    submit_move(context);
    wait_for_move_status(
        context,
        &view,
        super::super::folder_move::FolderMoveStatus::Confirmed,
    )
    .await;
    assert_eq!(
        session.move_requests(),
        [FolderMoveRequest::new(source.clone(), destination.clone())]
    );
    assert_eq!(session.folder_reads(), folder_reads_before_move + 1);
    assert_eq!(
        context.cx.update(|app| {
            view.read(app)
                .folders
                .iter()
                .find(|folder| folder.reference() == &source)
                .and_then(MailFolder::parent)
                .cloned()
        }),
        Some(destination),
        "confirmation refreshes the full folder tree"
    );

    submit_move(context);
    context.run_until_parked();
    draw_mail_view(context);
    wait_for_ui_condition(context, |window, app| !window.has_active_dialog(app)).await;
    wait_for_ui_condition(context, |window, _| {
        window.find("mail-folder-options:projects").focused() == Some(true)
    })
    .await;
    assert_eq!(
        context.update(|window, _| window.find("mail-folder-options:projects").focused()),
        Some(true),
        "closing the Move dialog restores focus to the invoking folder"
    );
}

#[gpui_kit::test]
async fn folder_move_destination_picker_supports_pointer_selection(cx: &mut TestAppContext) {
    let account = synthetic_account_id();
    let destination = folder_reference(&account, "archive");
    let fixture = MoveFixture::new(
        MailCapabilities::from_actions([MailAction::MoveFolder]),
        [Ok(vec![visible_folder(&destination, None, "Archive")])],
        [MoveResponse::Confirmed],
    );
    let (view, session, context, source, destination) = open_move_fixture(cx, fixture).await;

    open_move_picker(context);
    wait_for_move_status(
        context,
        &view,
        super::super::folder_move::FolderMoveStatus::Ready,
    )
    .await;
    assert!(context.update(|window, app| window.has_active_dialog(app)));
    assert!(context.debug_bounds("mail-folder-move-dialog").is_some());
    choose_destination_by_pointer(context, &destination, "Archive");
    submit_move(context);
    wait_for_move_status(
        context,
        &view,
        super::super::folder_move::FolderMoveStatus::Confirmed,
    )
    .await;
    assert_eq!(
        session.move_requests(),
        [FolderMoveRequest::new(source, destination)]
    );
}

#[gpui_kit::test]
async fn folder_move_loading_empty_and_error_states_never_expose_submit(cx: &mut TestAppContext) {
    let (query_started, wait_for_query) = tokio::sync::oneshot::channel();
    let (release_query, wait_for_release) = tokio::sync::oneshot::channel();
    let account = synthetic_account_id();
    let destination = folder_reference(&account, "archive");
    let gated_fixture = MoveFixture::new(
        MailCapabilities::from_actions([MailAction::MoveFolder]),
        [Ok(vec![visible_folder(&destination, None, "Archive")])],
        [MoveResponse::Confirmed],
    )
    .with_query_gate(MoveQueryGate {
        started: query_started,
        release: wait_for_release,
    });
    let (view, session, context, _, _) = open_move_fixture(cx, gated_fixture).await;

    open_move_picker(context);
    wait_for_query
        .await
        .expect("query enters its synthetic gate");
    assert_eq!(
        view_state(context, &view, |view| view.folder_move_status),
        super::super::folder_move::FolderMoveStatus::Loading
    );
    assert_eq!(
        context.update(|window, _| window.find("mail-folder-move-submit").disabled()),
        Some(true)
    );
    assert_eq!(session.move_requests().len(), 0);
    release_query
        .send(())
        .expect("Move picker query is still waiting");
    wait_for_move_status(
        context,
        &view,
        super::super::folder_move::FolderMoveStatus::Ready,
    )
    .await;

    let empty_fixture = MoveFixture::new(
        MailCapabilities::from_actions([MailAction::MoveFolder]),
        [Ok(Vec::new())],
        [],
    );
    let (empty_view, empty_session, empty_context, _, _) =
        open_move_fixture(cx, empty_fixture).await;
    open_move_picker(empty_context);
    wait_for_move_status(
        empty_context,
        &empty_view,
        super::super::folder_move::FolderMoveStatus::Empty,
    )
    .await;
    assert_eq!(
        empty_context.update(|window, _| window.find("mail-folder-move-submit").disabled()),
        Some(true)
    );
    assert!(
        empty_context.update(|window, _| window.try_find_by_label("Destination folder").is_none())
    );
    submit_move(empty_context);
    assert_eq!(empty_session.move_requests().len(), 0);

    let error_fixture = MoveFixture::new(
        MailCapabilities::from_actions([MailAction::MoveFolder]),
        [Err(MailWorkflowError::Provider(
            MailOperationError::ServiceUnavailable,
        ))],
        [],
    );
    let (error_view, error_session, error_context, _, _) =
        open_move_fixture(cx, error_fixture).await;
    open_move_picker(error_context);
    wait_for_move_status(
        error_context,
        &error_view,
        super::super::folder_move::FolderMoveStatus::Failed(
            "Couldn't complete this mail request. Check your connection and try again.",
        ),
    )
    .await;
    assert_eq!(
        error_context.update(|window, _| window.find("mail-folder-move-submit").disabled()),
        Some(true)
    );
    assert_eq!(error_session.move_requests().len(), 0);
    assert_move_feedback(
        error_context,
        Role::Alert,
        "Couldn't complete this mail request. Check your connection and try again.",
    );
}

#[gpui_kit::test]
async fn stale_folder_labels_close_and_gate_only_the_move_picker_until_full_sync(
    cx: &mut TestAppContext,
) {
    let account = synthetic_account_id();
    let destination = folder_reference(&account, "archive");
    let capabilities =
        MailCapabilities::from_actions([MailAction::MoveFolder, MailAction::CreateFolder]);
    let fixture = MoveFixture::new(
        capabilities,
        [
            Err(MailWorkflowError::FolderHierarchyChanged),
            Ok(vec![visible_folder(&destination, None, "Archive")]),
        ],
        [],
    );
    let (view, session, context, _, _) = open_move_fixture(cx, fixture).await;

    open_move_picker(context);
    wait_for_move_status(
        context,
        &view,
        super::super::folder_move::FolderMoveStatus::StaleHierarchy,
    )
    .await;
    assert!(context.update(|window, app| !window.has_active_dialog(app)));
    wait_for_ui_condition(context, |_, app| !view.read(app).folder_move_dialog_open).await;
    assert!(!view_state(context, &view, |view| view.folder_move_dialog_open));
    assert_eq!(
        view_state(context, &view, |view| view.folder_move_status),
        super::super::folder_move::FolderMoveStatus::StaleHierarchy
    );
    assert_eq!(session.move_requests().len(), 0);
    assert!(view_state(context, &view, |view| view.folder_move_picker_needs_sync));
    assert!(view_state(context, &view, |view| view
        .folder_move_control()
        .unwrap()
        .disabled));
    assert_eq!(session.move_destination_reads(), 1);
    draw_mail_view(context);
    assert_move_feedback(
        context,
        Role::Alert,
        "The destination folder is unavailable. Sync mail and try again.",
    );
    assert_eq!(
        context.update(|window, _| window.find("mail-folder-options:projects").focused()),
        Some(true),
        "automatic stale-query close restores focus to the invoking folder"
    );
    assert!(view_state(context, &view, |view| view
        .mail_write_recovery_reason
        .is_none()));
    assert!(!view_state(context, &view, |view| view
        .folder_create_control()
        .unwrap()
        .disabled));

    session.fail_next_sync();
    let sync = context
        .debug_bounds("sync-mail")
        .expect("account sync remains available after a picker-only stale label");
    context.simulate_click(sync.center(), Modifiers::default());
    context.run_until_parked();
    wait_for_ui_condition(context, |_, app| {
        matches!(view.read(app).sync_status, SyncStatus::Failed(_))
    })
    .await;
    assert!(view_state(context, &view, |view| view.folder_move_picker_needs_sync));
    assert!(view_state(context, &view, |view| view
        .folder_create_control()
        .unwrap()
        .disabled));
    assert!(view_state(context, &view, |view| view
        .mail_write_recovery_reason
        .is_none()));

    let sync = context
        .debug_bounds("sync-mail")
        .expect("the account can retry a failed full sync");
    context.simulate_click(sync.center(), Modifiers::default());
    context.run_until_parked();
    wait_for_ui_condition(context, |_, app| {
        matches!(view.read(app).sync_status, SyncStatus::UpToDate)
    })
    .await;
    assert!(!view_state(context, &view, |view| view.folder_move_picker_needs_sync));
    assert!(!view_state(context, &view, |view| view
        .folder_create_control()
        .unwrap()
        .disabled));
    assert_eq!(session.move_destination_reads(), 1);

    open_move_picker(context);
    wait_for_move_status(
        context,
        &view,
        super::super::folder_move::FolderMoveStatus::Ready,
    )
    .await;
    assert_eq!(session.move_destination_reads(), 2);
}

#[gpui_kit::test]
async fn folder_move_pending_submit_cannot_duplicate_and_unknown_outcome_is_not_replayed(
    cx: &mut TestAppContext,
) {
    let account = synthetic_account_id();
    let destination = folder_reference(&account, "archive");
    let (move_started, wait_for_move) = tokio::sync::oneshot::channel();
    let (release_move, wait_for_release) = tokio::sync::oneshot::channel();
    let fixture = MoveFixture::new(
        MailCapabilities::from_actions([MailAction::MoveFolder]),
        [Ok(vec![visible_folder(&destination, None, "Archive")])],
        [MoveResponse::Unknown],
    )
    .with_move_gate(MoveGate {
        started: move_started,
        release: wait_for_release,
    });
    let (view, session, context, source, destination) = open_move_fixture(cx, fixture).await;

    open_move_picker(context);
    wait_for_move_status(
        context,
        &view,
        super::super::folder_move::FolderMoveStatus::Ready,
    )
    .await;
    choose_destination_by_pointer(context, &destination, "Archive");
    submit_move(context);
    wait_for_move
        .await
        .expect("folder move reaches its provider gate");
    assert_eq!(
        view_state(context, &view, |view| view.folder_move_status),
        super::super::folder_move::FolderMoveStatus::Pending
    );
    assert_eq!(session.move_requests().len(), 1);
    assert_eq!(
        context.update(|window, _| window.find("mail-folder-move-submit").disabled()),
        Some(true)
    );
    submit_move(context);
    assert_eq!(session.move_requests().len(), 1);
    release_move
        .send(())
        .expect("folder move is still waiting at its provider gate");
    wait_for_move_status(
        context,
        &view,
        super::super::folder_move::FolderMoveStatus::OutcomeUnknown,
    )
    .await;
    assert_eq!(
        session.move_requests(),
        [FolderMoveRequest::new(source, destination)]
    );
    assert!(view_state(context, &view, |view| matches!(
        view.mail_write_recovery_reason,
        Some(MailWriteRecoveryReason::FolderMoveOutcomeUnknown)
    )));
    assert_eq!(
        context.update(|window, _| {
            window
                .find("mail-folder-move-feedback")
                .label()
                .map(str::to_owned)
        }),
        Some("The folder may have moved. Sync mail before trying again.".to_owned())
    );
}

#[gpui_kit::test]
async fn definite_folder_move_failure_stays_safe_and_does_not_require_recovery(
    cx: &mut TestAppContext,
) {
    let account = synthetic_account_id();
    let destination = folder_reference(&account, "archive");
    let fixture = MoveFixture::new(
        MailCapabilities::from_actions([MailAction::MoveFolder]),
        [Ok(vec![visible_folder(&destination, None, "Archive")])],
        [MoveResponse::AccessDenied],
    );
    let (view, session, context, source, destination) = open_move_fixture(cx, fixture).await;

    open_move_picker(context);
    wait_for_move_status(
        context,
        &view,
        super::super::folder_move::FolderMoveStatus::Ready,
    )
    .await;
    choose_destination_by_pointer(context, &destination, "Archive");
    submit_move(context);
    wait_for_move_status(
        context,
        &view,
        super::super::folder_move::FolderMoveStatus::Failed(
            "The mail server denied mail access. Review account permissions and try again.",
        ),
    )
    .await;
    assert_eq!(
        session.move_requests(),
        [FolderMoveRequest::new(source, destination)]
    );
    assert!(view_state(context, &view, |view| view
        .mail_write_recovery_reason
        .is_none()));
    assert_move_feedback(
        context,
        Role::Alert,
        "The mail server denied mail access. Review account permissions and try again.",
    );
}

#[gpui_kit::test]
async fn confirmed_folder_move_needing_sync_blocks_account_writes(cx: &mut TestAppContext) {
    let account = synthetic_account_id();
    let destination = folder_reference(&account, "archive");
    let capabilities =
        MailCapabilities::from_actions([MailAction::MoveFolder, MailAction::CreateFolder]);
    let fixture = MoveFixture::new(
        capabilities,
        [Ok(vec![visible_folder(&destination, None, "Archive")])],
        [MoveResponse::ConfirmedNeedsSync],
    );
    let (view, _, context, _, destination) = open_move_fixture(cx, fixture).await;

    open_move_picker(context);
    wait_for_move_status(
        context,
        &view,
        super::super::folder_move::FolderMoveStatus::Ready,
    )
    .await;
    choose_destination_by_pointer(context, &destination, "Archive");
    submit_move(context);
    wait_for_move_status(
        context,
        &view,
        super::super::folder_move::FolderMoveStatus::NeedsSync,
    )
    .await;

    assert!(!view_state(context, &view, |view| view
        .account_write_allowed(MailAction::CreateFolder)));
    assert!(view_state(context, &view, |view| matches!(
        view.mail_write_recovery_reason,
        Some(MailWriteRecoveryReason::FolderMoveNeedsSync)
    )));
    assert_move_feedback(
        context,
        Role::Alert,
        super::super::folder_change::FOLDER_CHANGE_REFRESH_FAILED_MESSAGE,
    );
}
