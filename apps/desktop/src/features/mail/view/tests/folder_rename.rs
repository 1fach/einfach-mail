use super::folder_create::{CreateResponse, CreateSession, RenameGate, RenameResponse};
use super::*;
const PROJECTS_LABEL: &str = "Projects";
const RENAMED_PROJECTS_LABEL: &str = "Renamed Projects";

fn rename_capabilities() -> MailCapabilities {
    MailCapabilities::from_actions([MailAction::RenameFolder])
}

fn projects_folder(account: &AccountId) -> MailFolder {
    MailFolder::new(
        FolderReference::new(
            account.clone(),
            FolderId::try_from("projects".to_owned()).expect("synthetic folder ID is valid"),
        ),
        None,
        PROJECTS_LABEL.to_owned(),
    )
    .expect("synthetic Projects folder is valid")
}

fn projects_reference(account: &AccountId) -> FolderReference {
    projects_folder(account).reference().clone()
}

async fn open_rename_fixture(
    cx: &mut TestAppContext,
    capabilities: MailCapabilities,
    responses: impl IntoIterator<Item = RenameResponse>,
    gate: Option<RenameGate>,
    fail_refresh_after_rename: bool,
) -> (Entity<MailView>, Arc<CreateSession>, &mut VisualTestContext) {
    cx.update(gpui_kit::init);
    let account = synthetic_account_id();
    let profile = mail_profile_with_capabilities(account.clone(), capabilities);
    let (_, cache, _) = fixture(account.clone());
    let project = projects_folder(&account);
    cache
        .0
        .lock()
        .expect("fixture cache mutex is healthy")
        .folders
        .push(project);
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
    let session = Arc::new(
        CreateSession::new(
            delegate,
            account,
            &cache,
            [CreateResponse::AccessDenied],
            None,
        )
        .with_rename(responses, gate, fail_refresh_after_rename),
    );
    let workflow: Arc<dyn MailSession> = session.clone();
    let mut mail_view = None;
    let (_, context) = cx.add_window_view(|window, cx| {
        let (root, view) = test_mail_workspace(profile, workflow, window, cx);
        mail_view = Some(view);
        root
    });
    let view = mail_view.expect("folder-rename view is retained for assertions");
    wait_for_mail_sync_to_finish(context, &view).await;
    draw_mail_view(context);
    if capabilities.supports(MailAction::RenameFolder) {
        let ready = context.cx.update(|app| {
            view.read(app)
                .account_write_allowed(MailAction::RenameFolder)
        });
        assert!(
            ready,
            "folder rename is available after initial account sync"
        );
    }
    (view, session, context)
}

fn open_rename_dialog(context: &mut VisualTestContext) {
    let trigger = context
        .debug_bounds("mail-folder-options:projects")
        .expect("Rename capability exposes the Projects folder command");
    context.simulate_click(trigger.center(), Modifiers::default());
    context.run_until_parked();
    draw_mail_view(context);
    let rename = context.update(|window, _| window.find_by_label("Rename…").bounds());
    context.simulate_click(rename.center(), Modifiers::default());
    context.run_until_parked();
    draw_mail_view(context);
}

fn open_rename_dialog_by_keyboard(context: &mut VisualTestContext) {
    context.update(gpui_kit::Window::focus_next);
    for _ in 0..80 {
        if context.update(|window, _| window.find("mail-folder-options:projects").focused())
            == Some(true)
        {
            break;
        }
        context.simulate_keystrokes("tab");
        context.run_until_parked();
        draw_mail_view(context);
    }
    assert_eq!(
        Some(true),
        context.update(|window, _| window.find("mail-folder-options:projects").focused()),
        "Tab reaches the folder options command"
    );
    context.simulate_keystrokes("enter");
    context.run_until_parked();
    draw_mail_view(context);
    assert!(context.update(|window, _| {
        window
            .find_all_by_role(Role::MenuItem)
            .iter()
            .any(|item| item.label() == Some("Rename…"))
    }));
    context.simulate_keystrokes("down enter");
    context.run_until_parked();
    draw_mail_view(context);
}

fn replace_rename_name(context: &mut VisualTestContext, value: &str) {
    context.simulate_keystrokes("ctrl-a");
    context.simulate_input(value);
    draw_mail_view(context);
}

fn submit_rename(context: &mut VisualTestContext) {
    let submit = context
        .debug_bounds("mail-folder-rename-submit")
        .expect("rename dialog exposes its submit command");
    context.simulate_click(submit.center(), Modifiers::default());
    context.run_until_parked();
    draw_mail_view(context);
}

async fn wait_for_rename_status(
    context: &mut VisualTestContext,
    view: &Entity<MailView>,
    status: super::super::folder_rename::FolderRenameStatus,
) {
    wait_for_ui_condition(context, |_, app| {
        view.read(app).folder_rename_status == status
    })
    .await;
}

fn rename_input_value(context: &mut VisualTestContext) -> Option<String> {
    context.update(|window, _| {
        window
            .find("mail-folder-rename-name")
            .value()
            .map(str::to_owned)
    })
}

fn assert_folder_rename_feedback(
    context: &mut VisualTestContext,
    expected_role: Role,
    expected_message: &str,
) {
    let (role, label) = context.update(|window, _| {
        let feedback = window.find("mail-folder-rename-feedback");
        (feedback.role(), feedback.label().map(str::to_owned))
    });
    assert_eq!(role, Some(expected_role));
    assert_eq!(label.as_deref(), Some(expected_message));
}

#[gpui_kit::test]
async fn folder_rename_command_is_hidden_without_its_capability(cx: &mut TestAppContext) {
    let (_, _, context) =
        open_rename_fixture(cx, MailCapabilities::from_actions([]), [], None, false).await;
    assert!(
        context
            .debug_bounds("mail-folder-options:projects")
            .is_none(),
        "the folder command is absent without RenameFolder"
    );
    assert!(context.update(|window, _| window.try_find_by_label("Rename…").is_none()));
}

#[gpui_kit::test]
async fn folder_rename_dialog_prefills_the_name_and_moves_focus(cx: &mut TestAppContext) {
    let (_, _, context) = open_rename_fixture(cx, rename_capabilities(), [], None, false).await;
    open_rename_dialog_by_keyboard(context);
    wait_for_ui_condition(context, |window, app| window.has_active_dialog(app)).await;

    assert_eq!(rename_input_value(context).as_deref(), Some(PROJECTS_LABEL));
    assert_eq!(
        context.update(|window, _| window.find("mail-folder-rename-name").focused()),
        Some(true),
        "the prefilled name field receives initial focus"
    );
}

#[gpui_kit::test]
async fn folder_rename_submits_the_exact_target_and_name_then_refreshes_navigation(
    cx: &mut TestAppContext,
) {
    let account = synthetic_account_id();
    let (view, session, context) = open_rename_fixture(
        cx,
        rename_capabilities(),
        [RenameResponse::Confirmed],
        None,
        false,
    )
    .await;
    open_rename_dialog(context);
    wait_for_ui_condition(context, |window, app| window.has_active_dialog(app)).await;
    replace_rename_name(context, RENAMED_PROJECTS_LABEL);
    context.simulate_keystrokes("enter");
    context.run_until_parked();
    draw_mail_view(context);
    wait_for_rename_status(
        context,
        &view,
        super::super::folder_rename::FolderRenameStatus::Confirmed,
    )
    .await;

    let requests = session.rename_requests();
    assert_eq!(requests.len(), 1, "one Rename is sent");
    assert_eq!(requests[0].folder(), &projects_reference(&account));
    assert_eq!(requests[0].display_name().as_str(), RENAMED_PROJECTS_LABEL);
    assert!(
        context.update(|window, _| { window.try_find_by_label(RENAMED_PROJECTS_LABEL).is_some() })
    );
}

#[gpui_kit::test]
async fn folder_rename_disables_duplicate_submission_while_pending(cx: &mut TestAppContext) {
    let (started, wait_started) = tokio::sync::oneshot::channel();
    let (release, wait_release) = tokio::sync::oneshot::channel();
    let gate = Some(RenameGate {
        started,
        release: wait_release,
    });
    let (view, session, context) = open_rename_fixture(
        cx,
        rename_capabilities(),
        [RenameResponse::Confirmed],
        gate,
        false,
    )
    .await;
    open_rename_dialog(context);
    wait_for_ui_condition(context, |window, app| window.has_active_dialog(app)).await;
    replace_rename_name(context, "Synthetic pending rename");
    submit_rename(context);
    wait_started
        .await
        .expect("the test waits until Rename reaches the session");
    assert_eq!(
        context.cx.update(|app| view.read(app).folder_rename_status),
        super::super::folder_rename::FolderRenameStatus::Pending
    );
    assert_eq!(
        context.update(|window, _| window.find("mail-folder-rename-submit").disabled()),
        Some(true),
        "Rename is disabled while the workflow is pending"
    );
    context.simulate_keystrokes("enter");
    context.run_until_parked();
    assert_eq!(session.rename_requests().len(), 1);
    release
        .send(())
        .expect("the test releases the pending Rename");
    wait_for_rename_status(
        context,
        &view,
        super::super::folder_rename::FolderRenameStatus::Confirmed,
    )
    .await;
}

#[gpui_kit::test]
async fn folder_rename_close_keeps_success_feedback_visible_after_pending_dismissal(
    cx: &mut TestAppContext,
) {
    let (started, wait_started) = tokio::sync::oneshot::channel();
    let (release, wait_release) = tokio::sync::oneshot::channel();
    let gate = Some(RenameGate {
        started,
        release: wait_release,
    });
    let (view, session, context) = open_rename_fixture(
        cx,
        rename_capabilities(),
        [RenameResponse::Confirmed],
        gate,
        false,
    )
    .await;
    open_rename_dialog(context);
    wait_for_ui_condition(context, |window, app| window.has_active_dialog(app)).await;
    replace_rename_name(context, "Synthetic close success");
    submit_rename(context);
    wait_started
        .await
        .expect("the test waits until Rename reaches the session");

    let (close_labels, cancel_labels) = context.update(|window, _| {
        let dialog = window.within("dialog");
        (
            dialog.find_all_by_label("Close").len(),
            dialog.find_all_by_label("Cancel").len(),
        )
    });
    assert_eq!(close_labels, 2, "dialog chrome and footer both say Close");
    assert_eq!(
        cancel_labels, 0,
        "pending Rename has no misleading Cancel action"
    );
    let close = context.update(|window, _| {
        window
            .within("dialog")
            .find_all_by_label("Close")
            .last()
            .expect("the pending dialog exposes its footer Close action")
            .bounds()
    });
    context.simulate_click(close.center(), Modifiers::default());
    context.run_until_parked();
    draw_mail_view(context);
    assert!(!context.update(|window, app| window.has_active_dialog(app)));
    assert_folder_rename_feedback(
        context,
        Role::Status,
        "Renaming folder… Closing this dialog will not cancel the request.",
    );

    release
        .send(())
        .expect("the test releases the pending Rename");
    wait_for_rename_status(
        context,
        &view,
        super::super::folder_rename::FolderRenameStatus::Confirmed,
    )
    .await;
    draw_mail_view(context);

    assert!(!context.update(|window, app| window.has_active_dialog(app)));
    assert_folder_rename_feedback(context, Role::Status, "Folder renamed.");
    assert_eq!(session.rename_requests().len(), 1);
}

#[gpui_kit::test]
async fn folder_rename_failure_remains_visible_after_pending_dialog_dismissal(
    cx: &mut TestAppContext,
) {
    let (started, wait_started) = tokio::sync::oneshot::channel();
    let (release, wait_release) = tokio::sync::oneshot::channel();
    let gate = Some(RenameGate {
        started,
        release: wait_release,
    });
    let (view, session, context) = open_rename_fixture(
        cx,
        rename_capabilities(),
        [RenameResponse::AccessDenied],
        gate,
        false,
    )
    .await;
    open_rename_dialog(context);
    wait_for_ui_condition(context, |window, app| window.has_active_dialog(app)).await;
    submit_rename(context);
    wait_started
        .await
        .expect("the test waits until Rename reaches the session");

    let close = context.update(|window, _| {
        window
            .within("dialog")
            .find_all_by_label("Close")
            .last()
            .expect("the pending dialog exposes its footer Close action")
            .bounds()
    });
    context.simulate_click(close.center(), Modifiers::default());
    context.run_until_parked();
    draw_mail_view(context);
    assert!(!context.update(|window, app| window.has_active_dialog(app)));

    release
        .send(())
        .expect("the test releases the pending Rename");
    wait_for_rename_status(
        context,
        &view,
        super::super::folder_rename::FolderRenameStatus::Failed(
            "The mail server denied mail access. Review account permissions and try again.",
        ),
    )
    .await;
    draw_mail_view(context);

    assert!(!context.update(|window, app| window.has_active_dialog(app)));
    assert_folder_rename_feedback(
        context,
        Role::Alert,
        "The mail server denied mail access. Review account permissions and try again.",
    );
    assert!(context.update(|window, _| {
        window
            .try_find_by_label("synthetic provider detail")
            .is_none()
    }));
    assert_eq!(session.rename_requests().len(), 1);
}

#[gpui_kit::test]
async fn folder_rename_unknown_outcome_remains_visible_after_pending_escape_dismissal(
    cx: &mut TestAppContext,
) {
    let (started, wait_started) = tokio::sync::oneshot::channel();
    let (release, wait_release) = tokio::sync::oneshot::channel();
    let gate = Some(RenameGate {
        started,
        release: wait_release,
    });
    let (view, session, context) = open_rename_fixture(
        cx,
        rename_capabilities(),
        [RenameResponse::Unknown],
        gate,
        false,
    )
    .await;
    open_rename_dialog(context);
    wait_for_ui_condition(context, |window, app| window.has_active_dialog(app)).await;
    submit_rename(context);
    wait_started
        .await
        .expect("the test waits until Rename reaches the session");

    context.simulate_keystrokes("escape");
    context.run_until_parked();
    draw_mail_view(context);
    assert!(!context.update(|window, app| window.has_active_dialog(app)));
    assert_eq!(
        context.update(|window, _| window.find("mail-folder-options:projects").focused()),
        Some(true),
        "Escape restores focus while the Rename continues"
    );

    release
        .send(())
        .expect("the test releases the pending Rename");
    wait_for_rename_status(
        context,
        &view,
        super::super::folder_rename::FolderRenameStatus::OutcomeUnknown,
    )
    .await;
    draw_mail_view(context);

    assert!(!context.update(|window, app| window.has_active_dialog(app)));
    assert_folder_rename_feedback(
        context,
        Role::Alert,
        super::super::folder_rename::FOLDER_RENAME_OUTCOME_UNKNOWN_MESSAGE,
    );
    assert_eq!(session.rename_requests().len(), 1);
}

#[gpui_kit::test]
async fn folder_rename_failure_is_safe_and_preserves_the_entered_name(cx: &mut TestAppContext) {
    let (view, session, context) = open_rename_fixture(
        cx,
        rename_capabilities(),
        [RenameResponse::AccessDenied],
        None,
        false,
    )
    .await;
    open_rename_dialog(context);
    wait_for_ui_condition(context, |window, app| window.has_active_dialog(app)).await;
    replace_rename_name(context, "Synthetic retry name");
    submit_rename(context);
    wait_for_rename_status(
        context,
        &view,
        super::super::folder_rename::FolderRenameStatus::Failed(
            "The mail server denied mail access. Review account permissions and try again.",
        ),
    )
    .await;

    assert_eq!(
        rename_input_value(context).as_deref(),
        Some("Synthetic retry name")
    );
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
    assert_eq!(session.rename_requests().len(), 1);
}

#[gpui_kit::test]
async fn folder_rename_escape_restores_focus_to_its_folder_command(cx: &mut TestAppContext) {
    let (_, _, context) = open_rename_fixture(cx, rename_capabilities(), [], None, false).await;
    open_rename_dialog(context);
    wait_for_ui_condition(context, |window, app| window.has_active_dialog(app)).await;
    context.simulate_keystrokes("escape");
    context.run_until_parked();
    draw_mail_view(context);

    assert!(!context.update(|window, app| window.has_active_dialog(app)));
    assert_eq!(
        context.update(|window, _| window.find("mail-folder-options:projects").focused()),
        Some(true),
        "Escape returns focus to the invoking folder command"
    );
}

#[gpui_kit::test]
async fn folder_rename_refresh_failure_requires_sync_with_exact_feedback(cx: &mut TestAppContext) {
    let (view, session, context) = open_rename_fixture(
        cx,
        rename_capabilities(),
        [RenameResponse::Confirmed],
        None,
        true,
    )
    .await;
    open_rename_dialog(context);
    wait_for_ui_condition(context, |window, app| window.has_active_dialog(app)).await;
    replace_rename_name(context, "Synthetic refresh failure");
    submit_rename(context);
    wait_for_rename_status(
        context,
        &view,
        super::super::folder_rename::FolderRenameStatus::NeedsSync,
    )
    .await;

    assert!(context.update(|window, _| {
        window
            .within("dialog")
            .try_find_by_label(super::super::folder_change::FOLDER_CHANGE_REFRESH_FAILED_MESSAGE)
            .is_some()
    }));
    assert_eq!(session.rename_requests().len(), 1);
    assert!(context.cx.update(|app| matches!(
        view.read(app).mail_write_recovery_reason,
        Some(MailWriteRecoveryReason::FolderRenameNeedsSync)
    )));
}

#[gpui_kit::test]
async fn confirmed_folder_rename_needing_sync_blocks_further_writes(cx: &mut TestAppContext) {
    let (view, session, context) = open_rename_fixture(
        cx,
        rename_capabilities(),
        [RenameResponse::ConfirmedNeedsSync],
        None,
        false,
    )
    .await;
    open_rename_dialog(context);
    wait_for_ui_condition(context, |window, app| window.has_active_dialog(app)).await;
    replace_rename_name(context, "Synthetic cache recovery");
    submit_rename(context);
    wait_for_rename_status(
        context,
        &view,
        super::super::folder_rename::FolderRenameStatus::NeedsSync,
    )
    .await;

    assert!(context.update(|window, _| {
        window
            .within("dialog")
            .try_find_by_label(super::super::folder_change::FOLDER_CHANGE_REFRESH_FAILED_MESSAGE)
            .is_some()
    }));
    assert_eq!(session.rename_requests().len(), 1);
    assert!(context.cx.update(|app| matches!(
        view.read(app).mail_write_recovery_reason,
        Some(MailWriteRecoveryReason::FolderRenameNeedsSync)
    )));
}

#[gpui_kit::test]
async fn folder_rename_unknown_outcome_requires_sync_without_retry(cx: &mut TestAppContext) {
    let (view, session, context) = open_rename_fixture(
        cx,
        rename_capabilities(),
        [RenameResponse::Unknown],
        None,
        false,
    )
    .await;
    open_rename_dialog(context);
    wait_for_ui_condition(context, |window, app| window.has_active_dialog(app)).await;
    replace_rename_name(context, "Synthetic uncertain rename");
    submit_rename(context);
    wait_for_rename_status(
        context,
        &view,
        super::super::folder_rename::FolderRenameStatus::OutcomeUnknown,
    )
    .await;

    assert!(context.update(|window, _| {
        window
            .within("dialog")
            .try_find_by_label(super::super::folder_rename::FOLDER_RENAME_OUTCOME_UNKNOWN_MESSAGE)
            .is_some()
    }));
    assert_eq!(session.rename_requests().len(), 1);
    assert!(context.cx.update(|app| matches!(
        view.read(app).mail_write_recovery_reason,
        Some(MailWriteRecoveryReason::FolderRenameOutcomeUnknown)
    )));
}
