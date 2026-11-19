use super::*;
use crate::test_support::focus_ring::focus_ring_is_painted_around;
use crate::test_support::mail::{FixtureCache, FolderReadActionResponse};
use einfach_mail_application::{
    AccountProviderKind, MailCache, MailOperationError, MailSession, MailWorkflow,
    MarkFolderReadBreakdown, MarkFolderReadCounts, MarkFolderReadReport, MarkFolderReadStatus,
};
use einfach_mail_domain::{FolderId, FolderReference};
use std::sync::atomic::Ordering;

async fn open_folder_read_view(
    cx: &mut TestAppContext,
    response: FolderReadActionResponse,
    capabilities: MailCapabilities,
    provider_kind: AccountProviderKind,
    cached_state: Option<ReadState>,
) -> (
    Entity<MailView>,
    Arc<AtomicUsize>,
    FixtureCache,
    FolderReference,
    MessageId,
    &mut VisualTestContext,
) {
    cx.update(gpui_kit::init);
    let account = synthetic_account_id();
    let (_, cache, message_id) = fixture(account.clone());
    let folder = FolderReference::new(
        account.clone(),
        FolderId::try_from("inbox".to_owned()).expect("synthetic folder ID is valid"),
    );
    if let Some(read_state) = cached_state {
        cache
            .set_message_read_state(&folder, &message_id, read_state)
            .await
            .expect("synthetic cached message read state is writable");
    }
    let profile = mail_profile_with_capabilities(account, capabilities);
    let provider = ReadStateProvider::new(
        ReadStateActionResponse::Confirm,
        Arc::new(Mutex::new(Vec::new())),
    )
    .with_folder_read(response);
    let calls = Arc::clone(&provider.folder_read_calls);
    let workflow: Arc<dyn MailSession> = Arc::new(MailWorkflow::new(
        profile.id().clone(),
        provider,
        cache.clone(),
    ));
    let mut mail_view = None;
    let (_, context) = cx.add_window_view(|window, cx| {
        let view = cx.new(|cx| test_mail_view_with_provider(profile, provider_kind, workflow, cx));
        mail_view = Some(view.clone());
        gpui_kit::base::Root::new(view, window, cx)
    });
    let view = mail_view.expect("folder-read view is retained for assertions");
    wait_for_mail_sync_to_finish(context, &view).await;
    draw_mail_view(context);
    (view, calls, cache, folder, message_id, context)
}

fn folder_read_capability() -> MailCapabilities {
    MailCapabilities::from_actions([MailAction::MarkFolderRead])
}

fn folder_read_items(
    total: usize,
    confirmed: usize,
    failed: usize,
    uncertain: usize,
    not_attempted: usize,
) -> MarkFolderReadReport {
    MarkFolderReadReport::Items(
        MarkFolderReadCounts::try_new(
            total,
            MarkFolderReadBreakdown::new(confirmed, failed, uncertain, not_attempted),
        )
        .expect("synthetic folder-read counts partition the unread set"),
    )
}

fn activate_folder_read_command(context: &mut VisualTestContext) {
    let bounds = context
        .debug_bounds("mail-folder-read")
        .expect("supported profile shows the folder-read command");
    context.simulate_click(bounds.center(), Modifiers::default());
    context.run_until_parked();
    draw_mail_view(context);
}

async fn confirm_folder_read(context: &mut VisualTestContext) {
    wait_for_ui_condition(context, |window, app| window.has_active_dialog(app)).await;
    let confirm = context
        .debug_bounds("mail-folder-read-confirm")
        .expect("confirmation offers Mark all as read");
    context.simulate_click(confirm.center(), Modifiers::default());
    context.run_until_parked();
    draw_mail_view(context);
}

#[gpui_kit::test]
async fn headless_folder_read_command_requires_capability(cx: &mut TestAppContext) {
    let (view, _, _, _, _, context) = open_folder_read_view(
        cx,
        FolderReadActionResponse::Report(MarkFolderReadReport::NoUnread),
        folder_read_capability(),
        AccountProviderKind::MicrosoftGraph,
        Some(ReadState::Read),
    )
    .await;
    assert!(context.debug_bounds("mail-folder-read").is_some());
    assert!(context.cx.update(|app| {
        view.read(app)
            .profile
            .capabilities()
            .mail()
            .supports(MailAction::MarkFolderRead)
    }));

    let (_, _, _, _, _, context) = open_folder_read_view(
        cx,
        FolderReadActionResponse::Report(MarkFolderReadReport::NoUnread),
        MailCapabilities::read_only(),
        AccountProviderKind::MicrosoftGraph,
        None,
    )
    .await;
    assert!(context.debug_bounds("mail-folder-read").is_none());
}

#[gpui_kit::test]
async fn headless_folder_read_confirmation_names_folder_and_cancel_sends_no_write(
    cx: &mut TestAppContext,
) {
    let (_, calls, _, _, _, context) = open_folder_read_view(
        cx,
        FolderReadActionResponse::Report(MarkFolderReadReport::NoUnread),
        folder_read_capability(),
        AccountProviderKind::MicrosoftGraph,
        None,
    )
    .await;

    activate_folder_read_command(context);
    wait_for_ui_condition(context, |window, app| window.has_active_dialog(app)).await;
    assert!(context.update(|window, _| {
        window
            .within("dialog")
            .find_by_label("Mark all as read in “Inbox”?")
            .role()
            == Some(Role::Heading)
    }));
    assert!(context.update(|window, _| {
        window
            .within("dialog")
            .find_by_label("All currently unread messages in this folder will be marked as read.")
            .role()
            == Some(Role::Paragraph)
    }));
    assert!(context.debug_bounds("mail-folder-read-cancel").is_some());
    assert!(context.debug_bounds("mail-folder-read-confirm").is_some());
    assert_eq!(calls.load(Ordering::Relaxed), 0);

    let cancel = context
        .debug_bounds("mail-folder-read-cancel")
        .expect("confirmation offers Cancel");
    context.simulate_click(cancel.center(), Modifiers::default());
    context.run_until_parked();
    draw_mail_view(context);
    assert_eq!(calls.load(Ordering::Relaxed), 0);
}

#[gpui_kit::test]
async fn headless_folder_read_confirmation_is_keyboard_reachable_and_cancel_sends_no_write(
    cx: &mut TestAppContext,
) {
    let (view, calls, _, _, _, context) = open_folder_read_view(
        cx,
        FolderReadActionResponse::Report(MarkFolderReadReport::NoUnread),
        folder_read_capability(),
        AccountProviderKind::MicrosoftGraph,
        None,
    )
    .await;
    assert!(context.cx.update(|app| {
        view.read(app)
            .mail_write_allowed(MailAction::MarkFolderRead)
    }));

    context.update(|window, app| window.focus_next(app));
    draw_mail_view(context);
    let mut command_focused = false;
    for _ in 0..80 {
        command_focused =
            context.update(|window, _| window.find("mail-folder-read").focused() == Some(true));
        if command_focused {
            break;
        }
        context.simulate_keystrokes("tab");
        context.run_until_parked();
        draw_mail_view(context);
    }
    assert!(command_focused, "Tab reaches the selected-folder command");
    assert!(focus_ring_is_painted_around(context, "mail-folder-read"));
    context.update(|window, app| window.press("enter", app));
    context.run_until_parked();
    draw_mail_view(context);
    wait_for_ui_condition(context, |window, app| window.has_active_dialog(app)).await;

    let mut cancel_focused = false;
    for _ in 0..6 {
        cancel_focused = context.update(|window, _| {
            window.within("dialog").find_by_label("Cancel").focused() == Some(true)
        });
        if cancel_focused {
            break;
        }
        context.update(|window, app| window.press("tab", app));
    }
    assert!(cancel_focused, "Tab reaches the confirmation Cancel button");
    context.update(|window, app| window.within("dialog").press("space", app));
    context.run_until_parked();
    draw_mail_view(context);
    assert_eq!(calls.load(Ordering::Relaxed), 0);
    assert!(!context.update(|window, app| window.has_active_dialog(app)));
}

#[gpui_kit::test]
async fn headless_folder_read_no_unread_feedback(cx: &mut TestAppContext) {
    let (_, calls, cache, folder, message_id, context) = open_folder_read_view(
        cx,
        FolderReadActionResponse::Report(MarkFolderReadReport::NoUnread),
        folder_read_capability(),
        AccountProviderKind::MicrosoftGraph,
        None,
    )
    .await;
    activate_folder_read_command(context);
    confirm_folder_read(context).await;
    wait_for_ui_condition(context, |window, _| {
        window
            .find("folder-read-feedback")
            .label()
            .is_some_and(|label| label == "This folder has no unread messages.")
    })
    .await;
    assert_eq!(calls.load(Ordering::Relaxed), 1);
    assert_eq!(
        cache
            .message_read_state(&folder, &message_id)
            .await
            .expect("synthetic cached message remains readable"),
        Some(ReadState::Unread),
        "the provider result does not update cached read state"
    );
}

#[gpui_kit::test]
async fn headless_folder_read_pending_feedback(cx: &mut TestAppContext) {
    let (_, calls, _, _, _, context) = open_folder_read_view(
        cx,
        FolderReadActionResponse::Pending,
        folder_read_capability(),
        AccountProviderKind::MicrosoftGraph,
        None,
    )
    .await;
    activate_folder_read_command(context);
    confirm_folder_read(context).await;
    wait_for_ui_condition(context, |window, _| {
        window
            .find("folder-read-feedback")
            .label()
            .is_some_and(|label| label == "Marking all currently unread messages in Inbox as read…")
    })
    .await;
    assert_eq!(calls.load(Ordering::Relaxed), 1);
    let command_bounds = context
        .debug_bounds("mail-folder-read")
        .expect("pending command stays visible");
    context.simulate_click(command_bounds.center(), Modifiers::default());
    context.run_until_parked();
    draw_mail_view(context);
    let second_confirmation = context.debug_bounds("mail-folder-read-confirm");
    if let Some(bounds) = second_confirmation {
        context.simulate_click(bounds.center(), Modifiers::default());
        context.run_until_parked();
        draw_mail_view(context);
    }
    assert!(
        second_confirmation.is_none(),
        "a pending folder-read action cannot open a second confirmation"
    );
    assert_eq!(calls.load(Ordering::Relaxed), 1);
}

#[gpui_kit::test]
async fn headless_folder_read_feedback_covers_confirmed_failed_partial_and_receipt_refusal(
    cx: &mut TestAppContext,
) {
    let cases = [
        (
            FolderReadActionResponse::Report(folder_read_items(2, 2, 0, 0, 0)),
            "The server confirmed the request for Inbox. Sync this folder to update cached unread counts.",
            true,
        ),
        (
            FolderReadActionResponse::Report(folder_read_items(2, 0, 2, 0, 0)),
            "Each attempted request failed and no message was confirmed. Total: 2; confirmed: 0; failed: 2; uncertain: 0; not attempted: 0.",
            false,
        ),
        (
            FolderReadActionResponse::Report(folder_read_items(3, 1, 1, 0, 1)),
            "Some messages in Inbox may have changed. Total: 3; confirmed: 1; failed: 1; uncertain: 0; not attempted: 1. Sync this folder before trying again.",
            true,
        ),
        (
            FolderReadActionResponse::Error(MailOperationError::ReadReceiptRisk),
            "Nothing changed. At least one unread message requested a read receipt or its receipt setting could not be verified.",
            false,
        ),
    ];
    for (response, expected_feedback, sync_required) in cases {
        let (view, calls, _, _, _, context) = open_folder_read_view(
            cx,
            response,
            folder_read_capability(),
            AccountProviderKind::MicrosoftGraph,
            None,
        )
        .await;
        activate_folder_read_command(context);
        confirm_folder_read(context).await;
        wait_for_ui_condition(context, |window, _| {
            window
                .find("folder-read-feedback")
                .label()
                .is_some_and(|label| label == expected_feedback)
        })
        .await;
        assert_eq!(calls.load(Ordering::Relaxed), 1);
        assert_eq!(
            context
                .cx
                .update(|app| { view.read(app).selected_folder_write_sync_required }),
            sync_required,
            "feedback agrees with the workflow reconciliation marker"
        );
    }
}

#[gpui_kit::test]
async fn headless_folder_read_ews_error_feedback(cx: &mut TestAppContext) {
    let (view, calls, _, _, _, context) = open_folder_read_view(
        cx,
        FolderReadActionResponse::Report(MarkFolderReadReport::FolderLevel(
            MarkFolderReadStatus::Failed,
        )),
        folder_read_capability(),
        AccountProviderKind::ExchangeEws,
        None,
    )
    .await;
    activate_folder_read_command(context);
    confirm_folder_read(context).await;
    let expected = "The server reported a failure for Inbox. Some messages may have changed. Sync this folder before trying again.";
    wait_for_ui_condition(context, |window, _| {
        window
            .find("folder-read-feedback")
            .label()
            .is_some_and(|label| label == expected)
    })
    .await;
    assert_eq!(calls.load(Ordering::Relaxed), 1);
    assert!(
        context
            .cx
            .update(|app| view.read(app).selected_folder_write_sync_required)
    );
}

#[gpui_kit::test]
async fn headless_folder_read_pre_dispatch_failure_feedback(cx: &mut TestAppContext) {
    let (view, calls, _, _, _, context) = open_folder_read_view(
        cx,
        FolderReadActionResponse::Error(MailOperationError::ServiceUnavailable),
        folder_read_capability(),
        AccountProviderKind::MicrosoftGraph,
        None,
    )
    .await;
    activate_folder_read_command(context);
    confirm_folder_read(context).await;
    let expected = "The unread messages in Inbox could not be read. Nothing changed through this action, and you can retry without syncing.";
    wait_for_ui_condition(context, |window, _| {
        window
            .find("folder-read-feedback")
            .label()
            .is_some_and(|label| label == expected)
    })
    .await;
    assert_eq!(calls.load(Ordering::Relaxed), 1);
    assert!(
        !context
            .cx
            .update(|app| view.read(app).selected_folder_write_sync_required)
    );
}
