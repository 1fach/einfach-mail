use super::*;

fn assign_selected_folder_kind(
    context: &mut VisualTestContext,
    view: &Entity<MailView>,
    kind: Option<MailFolderKind>,
) {
    context.cx.update(|cx| {
        view.update(cx, |view, _| {
            let reference = view
                .selected_folder
                .clone()
                .expect("synthetic message has a selected source folder");
            let label = match kind {
                Some(MailFolderKind::Inbox) => "Inbox",
                Some(MailFolderKind::SentItems) => "Sent Items",
                Some(MailFolderKind::Drafts) => "Drafts",
                Some(MailFolderKind::Archive) => "Archive",
                Some(MailFolderKind::DeletedItems) => "Deleted Items",
                Some(MailFolderKind::JunkEmail) => "Junk Email",
                None => "Unresolved folder",
            };
            view.folders = vec![
                MailFolder::new(reference, None, label.to_owned())
                    .expect("synthetic source folder is valid")
                    .with_kind(kind),
            ];
        });
    });
}

fn assert_ews_junk_status_command(
    context: &mut VisualTestContext,
    view: &Entity<MailView>,
    kind: Option<MailFolderKind>,
    expected_label: Option<&str>,
) {
    assign_selected_folder_kind(context, view, kind);
    draw_mail_view(context);
    let mark_as_junk_visible =
        context.update(|window, _| window.try_find_by_label("Mark as junk").is_some());
    let not_junk_visible =
        context.update(|window, _| window.try_find_by_label("Not junk").is_some());
    let command_visible = match expected_label {
        Some("Mark as junk") => mark_as_junk_visible && !not_junk_visible,
        Some("Not junk") => not_junk_visible && !mark_as_junk_visible,
        None => !mark_as_junk_visible && !not_junk_visible,
        Some(label) => panic!("unexpected junk status command label: {label}"),
    };
    assert_eq!(
        context.debug_bounds("message-junk-status").is_some(),
        expected_label.is_some(),
        "EWS junk command availability matches {kind:?} and {expected_label:?}"
    );
    assert!(
        command_visible,
        "EWS junk command label matches {kind:?} and {expected_label:?}"
    );
}

#[gpui_kit::test]
async fn reader_junk_status_commands_require_resolved_eligible_source(cx: &mut TestAppContext) {
    cx.update(gpui_kit::init);
    let account = synthetic_account_id();
    let profile = mail_profile_with_capabilities(
        account.clone(),
        MailCapabilities::from_actions([MailAction::SetJunkStatus]),
    );
    let (_, cache, _) = fixture(account.clone());
    let workflow = Arc::new(MailWorkflow::new(
        profile.id().clone(),
        OfflineProvider {
            body_fetches: Arc::new(AtomicUsize::new(0)),
        },
        cache,
    ));
    let (view, context) = cx.add_window_view(|_, cx| test_mail_view(profile, workflow, cx));

    wait_for_mail_sync_to_finish(context, &view).await;
    open_first_cached_message(context);

    assign_selected_folder_kind(context, &view, Some(MailFolderKind::Inbox));
    draw_mail_view(context);
    assert!(context.debug_bounds("message-junk-status").is_some());
    assert!(context.update(|window, _| window.try_find_by_label("Mark as junk").is_some()));

    assign_selected_folder_kind(context, &view, Some(MailFolderKind::JunkEmail));
    draw_mail_view(context);
    assert!(context.debug_bounds("message-junk-status").is_some());
    assert!(context.update(|window, _| window.try_find_by_label("Not junk").is_some()));

    for kind in [
        None,
        Some(MailFolderKind::Drafts),
        Some(MailFolderKind::SentItems),
    ] {
        assign_selected_folder_kind(context, &view, kind);
        draw_mail_view(context);
        assert!(
            context.debug_bounds("message-junk-status").is_none(),
            "junk status is hidden for {kind:?}"
        );
    }

    context.cx.update(|cx| {
        view.update(cx, |view, _| {
            view.profile = mail_profile_with_capabilities(account, MailCapabilities::read_only());
        });
    });
    draw_mail_view(context);
    assert!(context.debug_bounds("message-junk-status").is_none());
}

#[gpui_kit::test]
async fn headless_ews_junk_status_commands_require_the_capability(cx: &mut TestAppContext) {
    cx.update(gpui_kit::init);
    let account = synthetic_account_id();
    let profile = mail_profile_with_capabilities(
        account.clone(),
        MailCapabilities::from_actions([MailAction::SetJunkStatus]),
    );
    let (_, cache, _) = fixture(account.clone());
    let workflow = Arc::new(MailWorkflow::new(
        profile.id().clone(),
        OfflineProvider {
            body_fetches: Arc::new(AtomicUsize::new(0)),
        },
        cache,
    ));
    let (view, context) = cx.add_window_view(|_, cx| {
        test_mail_view_with_provider(
            profile,
            einfach_mail_application::AccountProviderKind::ExchangeEws,
            workflow,
            cx,
        )
    });

    wait_for_mail_sync_to_finish(context, &view).await;
    open_first_cached_message(context);

    for (kind, expected_label) in [
        (Some(MailFolderKind::Inbox), Some("Mark as junk")),
        (Some(MailFolderKind::JunkEmail), Some("Not junk")),
        (None, None),
        (Some(MailFolderKind::Drafts), None),
        (Some(MailFolderKind::SentItems), None),
    ] {
        assert_ews_junk_status_command(context, &view, kind, expected_label);
    }

    context.cx.update(|cx| {
        view.update(cx, |view, _| {
            view.profile = mail_profile_with_capabilities(
                account,
                MailCapabilities::from_actions([MailAction::SetReadState]),
            );
        });
    });
    for kind in [Some(MailFolderKind::Inbox), Some(MailFolderKind::JunkEmail)] {
        assert_ews_junk_status_command(context, &view, kind, None);
    }
}

#[test]
fn junk_status_command_explains_provider_behavior() {
    let graph = super::super::junk_status::junk_status_explanation(
        einfach_mail_application::AccountProviderKind::MicrosoftGraph,
        einfach_mail_domain::JunkStatus::Junk,
    );
    assert!(graph.contains("Junk Email"));
    assert!(graph.contains("no sender report"));
    assert!(graph.contains("passive server-side learning"));

    let ews = super::super::junk_status::junk_status_explanation(
        einfach_mail_application::AccountProviderKind::ExchangeEws,
        einfach_mail_domain::JunkStatus::NotJunk,
    );
    assert!(ews.contains("Inbox"));
    assert!(ews.contains("removes its sender"));
    assert!(ews.contains("Blocked Senders List"));
}
