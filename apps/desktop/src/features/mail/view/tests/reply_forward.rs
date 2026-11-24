use super::*;
use crate::test_support::focus_ring::focus_ring_is_painted_around;
use einfach_mail_application::{MailSendOutcome, MailSendWorkflowError};
use einfach_mail_domain::{
    AccountId, MailForwardDraft, MailRecipient, MailRecipients, MailReplyAllDraft, MailReplySource,
    MailSendOperationId, MessageId, PendingMailSend, PlainTextBody,
};
use std::time::SystemTime;

async fn open_message_with_actions(
    cx: &mut TestAppContext,
    actions: impl IntoIterator<Item = MailAction>,
) -> (Entity<MailView>, &mut VisualTestContext) {
    cx.update(gpui_kit::init);
    let account = synthetic_account_id();
    let (_, cache, _) = fixture(account.clone());
    let profile = mail_profile_with_capabilities(account, MailCapabilities::from_actions(actions));
    let workflow: Arc<dyn MailSession> = Arc::new(MailWorkflow::new(
        profile.id().clone(),
        OfflineProvider {
            body_fetches: Arc::new(AtomicUsize::new(0)),
        },
        cache,
    ));
    open_reader_with_workflow(cx, profile, workflow).await
}

async fn open_reader_with_workflow(
    cx: &mut TestAppContext,
    profile: AccountProfile,
    workflow: Arc<dyn MailSession>,
) -> (Entity<MailView>, &mut VisualTestContext) {
    cx.update(gpui_kit::init);
    let mut mail_view = None;
    let (_, context) = cx.add_window_view(|window, cx| {
        let (root, view) = test_mail_workspace(profile, workflow, window, cx);
        mail_view = Some(view);
        root
    });
    let view = mail_view.expect("the reader is created with the test window");
    context.simulate_resize(size(px(1280.), px(800.)));
    wait_for_mail_sync_to_finish(context, &view).await;
    open_first_cached_message(context);
    (view, context)
}

fn focus_selector(context: &mut VisualTestContext, selector: &'static str) {
    for _ in 0..32 {
        if context.update(|window, _| window.find(selector).focused()) == Some(true) {
            return;
        }
        context.update(|window, cx| window.focus_next(cx));
        draw_mail_view(context);
    }
    panic!("Tab reaches `{selector}`");
}

fn activate_focused_control(context: &mut VisualTestContext) {
    context.update(|window, cx| {
        window.key_down("enter", false, cx);
        window.key_up("enter", cx);
    });
    context.run_until_parked();
    draw_mail_view(context);
}

fn focus_accessible_label(context: &mut VisualTestContext, label: &str) -> bool {
    context.update(|window, _| {
        window
            .try_find_by_label(label)
            .is_some_and(|element| element.focused() == Some(true))
    })
}

fn workflow_submit_calls(context: &mut VisualTestContext, view: &Entity<MailView>) -> usize {
    context.cx.update(|cx| {
        view.read(cx)
            .composer
            .as_ref()
            .map_or(0, |composer| composer.read(cx).workflow_submit_calls())
    })
}

fn press_escape(context: &mut VisualTestContext) {
    context.update(|window, cx| {
        window.key_down("escape", false, cx);
        window.key_up("escape", cx);
    });
    context.run_until_parked();
    draw_mail_view(context);
}

fn synthetic_reply_source(account_id: AccountId) -> MailReplySource {
    MailReplySource::new(
        FolderReference::new(
            account_id,
            FolderId::try_from("inbox".to_owned()).expect("synthetic Inbox ID is valid"),
        ),
        MessageId::try_from("message-1".to_owned()).expect("synthetic message ID is valid"),
    )
}

fn pending_reply_all(source: MailReplySource) -> PendingMailSend {
    MailReplyAllDraft::new(source, PlainTextBody::new("Synthetic reply".to_owned())).pending_send(
        MailSendOperationId::new(),
        Some("Synthetic subject"),
        SystemTime::UNIX_EPOCH,
    )
}

fn pending_forward(source: MailReplySource) -> PendingMailSend {
    let recipients = MailRecipients::try_new(vec![
        "recipient@example.test"
            .parse::<MailRecipient>()
            .expect("synthetic recipient is a valid bare address"),
    ])
    .expect("forward has one recipient");
    MailForwardDraft::new(
        source,
        recipients,
        PlainTextBody::new("Synthetic forward note".to_owned()),
    )
    .pending_send(
        MailSendOperationId::new(),
        Some("Synthetic subject"),
        SystemTime::UNIX_EPOCH,
    )
}

fn pending_forward_send_dispatched(source: MailReplySource) -> PendingMailSend {
    pending_forward(source)
        .with_created_draft(
            MessageId::try_from("synthetic-draft-id".to_owned())
                .expect("synthetic draft ID is valid"),
        )
        .expect("forward marker accepts a created draft ID")
        .before_draft_send()
        .expect("known draft marker advances before dispatch")
}

fn open_composer(context: &mut VisualTestContext, view: &Entity<MailView>, selector: &'static str) {
    let action = context
        .debug_bounds(selector)
        .expect("capability-gated composer command is visible");
    context.simulate_click(action.center(), Modifiers::default());
    context.run_until_parked();
    draw_mail_view(context);
    assert!(context.update(|_, cx| view.read(cx).composer.is_some()));
}

fn apply_composer_result(
    context: &mut VisualTestContext,
    view: &Entity<MailView>,
    result: Result<MailSendOutcome, MailSendWorkflowError>,
    pending: Result<Option<PendingMailSend>, MailCacheError>,
) {
    context.cx.update(|cx| {
        let composer = view
            .read(cx)
            .composer
            .as_ref()
            .expect("the composer is open")
            .clone();
        composer.update(cx, |composer, cx| {
            composer.apply_test_send_result(result, pending, cx);
        });
    });
    draw_mail_view(context);
}

fn enter_forward_values(context: &mut VisualTestContext) {
    let recipient = context
        .debug_bounds("mail-forward-recipient-input")
        .expect("Forward recipient field is rendered");
    context.simulate_click(recipient.center(), Modifiers::default());
    context.simulate_input("recipient@example.test");
    let body = context
        .debug_bounds("mail-body-input")
        .expect("Forward note field is rendered");
    context.simulate_click(body.center(), Modifiers::default());
    context.simulate_input("Synthetic forward note");
    draw_mail_view(context);
}

fn field_value(context: &mut VisualTestContext, label: &str) -> Option<String> {
    context.update(|window, _| window.find_by_label(label).value().map(str::to_owned))
}

fn alert_labels(context: &mut VisualTestContext) -> Vec<String> {
    context.update(|window, _| {
        window
            .find_all_by_role(Role::Alert)
            .iter()
            .filter_map(|alert| alert.label().map(str::to_owned))
            .collect()
    })
}

#[gpui_kit::test]
async fn reader_reply_all_and_forward_commands_require_capability(cx: &mut TestAppContext) {
    {
        let (_, context) = open_message_with_actions(cx, [MailAction::Reply]).await;
        assert!(context.debug_bounds("message-reply").is_some());
        assert!(context.debug_bounds("message-reply-all").is_none());
        assert!(context.debug_bounds("message-forward").is_none());
    }
    {
        let (_, context) = open_message_with_actions(cx, [MailAction::ReplyAll]).await;
        assert!(context.debug_bounds("message-reply-all").is_some());
        assert!(context.debug_bounds("message-forward").is_none());
        assert!(context.debug_bounds("message-reply").is_none());
    }
    {
        let (_, context) = open_message_with_actions(cx, [MailAction::Forward]).await;
        assert!(context.debug_bounds("message-forward").is_some());
        assert!(context.debug_bounds("message-reply-all").is_none());
        assert!(context.debug_bounds("message-reply").is_none());
    }
}

#[gpui_kit::test]
async fn forward_compose_rejects_invalid_address_before_workflow(cx: &mut TestAppContext) {
    cx.update(gpui_kit::init);
    let account = synthetic_account_id();
    let (_, cache, _) = fixture(account.clone());
    let profile = mail_profile_with_capabilities(
        account,
        MailCapabilities::from_actions([MailAction::Forward]),
    );
    let workflow: Arc<dyn MailSession> = Arc::new(MailWorkflow::new(
        profile.id().clone(),
        OfflineProvider {
            body_fetches: Arc::new(AtomicUsize::new(0)),
        },
        cache,
    ));
    let (view, context) = open_reader_with_workflow(cx, profile, workflow).await;
    let forward = context
        .debug_bounds("message-forward")
        .expect("the cached source exposes the capability-gated Forward command");
    context.simulate_click(forward.center(), Modifiers::default());
    context.run_until_parked();
    draw_mail_view(context);

    let recipient = context
        .debug_bounds("mail-forward-recipient-input")
        .expect("Forward has a native recipient field");
    context.simulate_click(recipient.center(), Modifiers::default());
    context.simulate_input("not an address");
    assert_eq!(
        context.update(|window, _| {
            window
                .find_by_label("Forward recipient")
                .value()
                .map(str::to_owned)
        }),
        Some("not an address".to_owned()),
        "the validation test must submit the entered invalid address"
    );
    let submit = context
        .debug_bounds("mail-send-button")
        .expect("Forward has an explicit submit action");
    let workflow_submit_calls_before = workflow_submit_calls(context, &view);
    context.simulate_click(submit.center(), Modifiers::default());
    context.run_until_parked();
    draw_mail_view(context);

    assert_eq!(
        workflow_submit_calls(context, &view),
        workflow_submit_calls_before
    );
    assert_eq!(workflow_submit_calls_before, 0);
    assert_eq!(
        accessible_alert_count(context, "Enter one valid email address."),
        1
    );
    assert!(context.debug_bounds("mail-pending-send").is_none());
}

#[gpui_kit::test]
async fn reply_all_compose_uses_keyboard_and_focus_path(cx: &mut TestAppContext) {
    let (_, context) = open_message_with_actions(cx, [MailAction::ReplyAll]).await;
    focus_selector(context, "message-reply-all");
    activate_focused_control(context);

    assert!(context.update(|window, cx| window.has_active_sheet(cx)));
    assert!(focus_accessible_label(context, "Plain-text reply to all"));
    press_escape(context);
    assert!(!context.update(|window, cx| window.has_active_sheet(cx)));
    assert!(
        context.update(|window, _| window.find("message-reply-all").focused()) == Some(true),
        "closing the sheet restores focus to Reply all"
    );
}

#[gpui_kit::test]
async fn forward_compose_uses_keyboard_and_focus_path(cx: &mut TestAppContext) {
    let (_, context) = open_message_with_actions(cx, [MailAction::Forward]).await;
    focus_selector(context, "message-forward");
    activate_focused_control(context);

    assert!(focus_accessible_label(context, "Forward recipient"));
    context.update(|window, cx| window.focus_next(cx));
    draw_mail_view(context);
    assert!(focus_accessible_label(context, "Plain-text forward note"));
    context.update(|window, cx| window.focus_next(cx));
    draw_mail_view(context);
    assert!(context.update(|window, _| window.find("mail-send").focused()) == Some(true));
    assert!(focus_ring_is_painted_around(context, "mail-send-button"));
    context.update(|window, cx| window.focus_next(cx));
    draw_mail_view(context);
    assert!(
        focus_accessible_label(context, "Cancel"),
        "Tab moves from submit to the composer cancel action"
    );
    assert!(focus_ring_is_painted_around(context, "mail-compose-cancel"));
    activate_focused_control(context);
    assert!(!context.update(|window, cx| window.has_active_sheet(cx)));
    assert!(context.update(|window, _| window.find("message-forward").focused()) == Some(true));
}

#[gpui_kit::test]
async fn compose_focusable_controls_use_keyboard_focus_constructors(cx: &mut TestAppContext) {
    let (_, context) = open_message_with_actions(cx, [MailAction::Forward]).await;
    focus_selector(context, "message-forward");
    activate_focused_control(context);
    assert!(focus_accessible_label(context, "Forward recipient"));
    assert!(focus_ring_is_painted_around(
        context,
        "mail-forward-recipient-input"
    ));

    context.update(|window, cx| window.focus_next(cx));
    draw_mail_view(context);
    context.update(|window, cx| window.focus_next(cx));
    draw_mail_view(context);
    assert!(focus_ring_is_painted_around(context, "mail-send-button"));
}

#[gpui_kit::test]
async fn uncertain_create_state_has_no_retry_control(cx: &mut TestAppContext) {
    let (view, context) = open_message_with_actions(cx, [MailAction::ReplyAll]).await;
    open_composer(context, &view, "message-reply-all");
    let pending = pending_reply_all(synthetic_reply_source(synthetic_account_id()));
    apply_composer_result(
        context,
        &view,
        Ok(MailSendOutcome::OutcomeUnknown(pending.clone())),
        Ok(Some(pending)),
    );

    assert!(alert_labels(context).iter().any(|message| {
        message.contains("Microsoft may have created a draft")
            && message.contains("Drafts and Sent Items")
    }));
    assert!(context.debug_bounds("mail-pending-send").is_some());
    assert!(context.debug_bounds("mail-send-button").is_none());
    assert!(context.debug_bounds("resolve-pending-mail-send").is_some());
}

#[gpui_kit::test]
async fn uncertain_send_state_names_draft_and_sent_items_recovery(cx: &mut TestAppContext) {
    let (view, context) = open_message_with_actions(cx, [MailAction::Forward]).await;
    open_composer(context, &view, "message-forward");
    let pending = pending_forward_send_dispatched(synthetic_reply_source(synthetic_account_id()));
    apply_composer_result(
        context,
        &view,
        Ok(MailSendOutcome::OutcomeUnknown(pending.clone())),
        Ok(Some(pending)),
    );

    let alerts = alert_labels(context);
    assert!(alerts.iter().any(|message| {
        message.contains("Sending may have succeeded") && message.contains("Drafts and Sent Items")
    }));
    assert!(
        alerts
            .iter()
            .all(|message| !message.to_ascii_lowercase().contains("delivered")),
        "uncertain send feedback must not claim delivery"
    );
    assert!(
        alerts
            .iter()
            .all(|message| !message.contains("synthetic-draft-id"))
    );
    assert!(context.debug_bounds("mail-pending-send").is_some());
    assert!(context.debug_bounds("mail-send-button").is_none());
    assert!(context.debug_bounds("resolve-pending-mail-send").is_some());
}

#[gpui_kit::test]
async fn composer_keeps_input_after_definitive_rejection(cx: &mut TestAppContext) {
    let (view, context) = open_message_with_actions(cx, [MailAction::Forward]).await;
    open_composer(context, &view, "message-forward");
    enter_forward_values(context);

    apply_composer_result(
        context,
        &view,
        Err(MailSendWorkflowError::Provider(
            MailSendProviderError::Rejected,
        )),
        Ok(None),
    );

    assert_eq!(
        field_value(context, "Forward recipient").as_deref(),
        Some("recipient@example.test")
    );
    assert_eq!(
        field_value(context, "Plain-text forward note").as_deref(),
        Some("Synthetic forward note")
    );
    assert!(
        alert_labels(context)
            .iter()
            .any(|message| message.contains("explicitly rejected this message"))
    );
    assert!(context.debug_bounds("mail-send-button").is_some());
    assert!(context.debug_bounds("mail-pending-send").is_none());
}

#[gpui_kit::test]
async fn forward_source_preflight_error_keeps_compose_input_and_says_nothing_was_sent(
    cx: &mut TestAppContext,
) {
    let (view, context) = open_message_with_actions(cx, [MailAction::Forward]).await;
    open_composer(context, &view, "message-forward");
    enter_forward_values(context);

    apply_composer_result(
        context,
        &view,
        Err(MailSendWorkflowError::ReplySourceNotCached),
        Ok(None),
    );

    assert_eq!(
        field_value(context, "Forward recipient").as_deref(),
        Some("recipient@example.test")
    );
    assert_eq!(
        field_value(context, "Plain-text forward note").as_deref(),
        Some("Synthetic forward note")
    );
    assert!(alert_labels(context).iter().any(|message| {
        message.contains("Forward could not be prepared") && message.contains("Nothing was sent")
    }));
    assert!(context.debug_bounds("mail-pending-send").is_none());
}

#[gpui_kit::test]
async fn pending_marker_after_restart_explains_manual_recovery(cx: &mut TestAppContext) {
    let (view, context) = open_message_with_actions(cx, [MailAction::Send]).await;
    let pending = pending_forward(synthetic_reply_source(synthetic_account_id()));
    context
        .cx
        .update(|cx| view.update(cx, |view, _| view.pending_send = Ok(Some(pending))));

    open_composer(context, &view, "new-mail-message");

    let alerts = alert_labels(context);
    assert!(alerts.iter().any(|message| {
        message.starts_with("Forward the source message")
            && message.contains("Microsoft may have created a draft")
            && message.contains("Drafts and Sent Items")
    }));
    assert!(context.debug_bounds("mail-pending-send").is_some());
    assert!(context.debug_bounds("mail-send-button").is_none());
    assert!(
        field_value(context, "Recipient")
            .as_deref()
            .is_none_or(str::is_empty)
    );
    let visible_values = context.update(|window, _| {
        window
            .elements()
            .into_iter()
            .filter_map(|element| element.value().map(str::to_owned))
            .collect::<Vec<_>>()
    });
    assert!(visible_values.iter().all(|value| {
        !value.contains("Synthetic forward note")
            && !value.contains("recipient@example.test")
            && !value.contains("synthetic-draft-id")
    }));
    for unavailable_detail in [
        "Synthetic forward note",
        "recipient@example.test",
        "synthetic-draft-id",
    ] {
        assert!(
            context.update(|window, _| { window.try_find_by_label(unavailable_detail).is_none() })
        );
    }
}
