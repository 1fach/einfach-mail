use einfach_mail_domain::MailFolder;

use super::message_actions::open_first_message_in_cache;
use super::*;
use crate::test_support::mail::FixtureCache;

fn move_and_delete() -> MailCapabilities {
    MailCapabilities::from_actions([MailAction::Move, MailAction::Delete])
}

fn clear_archive_kind(cache: &FixtureCache) {
    let mut data = cache.0.lock().expect("fixture cache mutex is healthy");
    data.folders = data
        .folders
        .drain(..)
        .map(|folder| folder.with_kind(None))
        .collect();
}

fn folders_with_archive_kind(view: &MailView, kind: Option<MailFolderKind>) -> Vec<MailFolder> {
    view.folders
        .iter()
        .cloned()
        .map(|folder| {
            if folder.display_name() == "Archive" {
                folder.with_kind(kind)
            } else {
                folder
            }
        })
        .collect()
}

#[gpui_kit::test]
async fn archive_command_is_shown_when_a_folder_has_the_archive_kind(cx: &mut TestAppContext) {
    let (view, context) = open_first_message_in_cache(cx, move_and_delete(), |_| {}).await;

    assert!(context.debug_bounds("message-archive").is_some());
    assert!(context.cx.update(|app| {
        view.read(app)
            .well_known_folder_offered(MailFolderKind::Archive)
    }));
}

#[gpui_kit::test]
async fn archive_command_is_hidden_without_a_visible_archive_folder(cx: &mut TestAppContext) {
    let (view, context) =
        open_first_message_in_cache(cx, move_and_delete(), clear_archive_kind).await;

    assert!(context.debug_bounds("message-archive").is_none());
    assert!(context.debug_bounds("message-move").is_some());
    assert!(context.cx.update(|app| {
        let destinations = view.read(app).move_destinations(
            view.read(app)
                .selected_folder
                .as_ref()
                .expect("a folder is selected"),
        );
        destinations.iter().any(|(_, label)| label == "Archive")
    }));
}

#[gpui_kit::test]
async fn archive_command_is_hidden_when_the_account_cannot_move(cx: &mut TestAppContext) {
    let (_, context) = open_first_message_in_cache(
        cx,
        MailCapabilities::from_actions([MailAction::SetReadState, MailAction::Delete]),
        |_| {},
    )
    .await;

    assert!(context.debug_bounds("message-archive").is_none());
    assert!(context.debug_bounds("message-move").is_none());
}

#[gpui_kit::test]
async fn archive_command_follows_a_folder_refresh(cx: &mut TestAppContext) {
    let (view, context) =
        open_first_message_in_cache(cx, move_and_delete(), clear_archive_kind).await;
    assert!(context.debug_bounds("message-archive").is_none());

    context.update(|_, app| {
        view.update(app, |mail_view, cx| {
            let folders = folders_with_archive_kind(mail_view, Some(MailFolderKind::Archive));
            mail_view.apply_refreshed_folders(Some(folders));
            cx.notify();
        });
    });
    draw_mail_view(context);
    assert!(context.debug_bounds("message-archive").is_some());

    context.update(|_, app| {
        view.update(app, |mail_view, cx| {
            let folders = folders_with_archive_kind(mail_view, None);
            mail_view.apply_refreshed_folders(Some(folders));
            cx.notify();
        });
    });
    draw_mail_view(context);
    assert!(context.debug_bounds("message-archive").is_none());
}

#[gpui_kit::test]
async fn archive_does_nothing_when_the_command_is_hidden(cx: &mut TestAppContext) {
    cx.update(gpui_kit::init);
    let (profile, cache, _) = fixture(synthetic_account_id());
    clear_archive_kind(&cache);
    let calls = Arc::new(AtomicUsize::new(0));
    let provider = message_move_provider(
        &cache,
        MessageMoveActionResponse::Confirm,
        Arc::clone(&calls),
    );
    let workflow = Arc::new(MailWorkflow::new(profile.id().clone(), provider, cache));
    let mut mail_view = None;
    let (_, context) = cx.add_window_view(|window, cx| {
        let view = cx.new(|cx| test_mail_view(profile, workflow, cx));
        mail_view = Some(view.clone());
        gpui_kit::base::Root::new(view, window, cx)
    });
    let view = mail_view.expect("mail view is created with the test window");
    wait_for_mail_sync_to_finish(context, &view).await;
    let row = context
        .debug_bounds("message-row-message-1")
        .expect("source message is visible in the cached inbox");
    context.simulate_click(row.center(), Modifiers::default());
    wait_for_ui_condition(context, |window, _| {
        test_element_is_visible(window, "message-actions")
    })
    .await;

    context.update(|_, app| {
        view.update(app, |mail_view, cx| {
            mail_view.start_well_known_folder_action(MailFolderKind::Archive, cx);
        });
    });
    assert!(context.cx.update(|app| {
        matches!(
            view.read(app).well_known_folder_action_status,
            WellKnownFolderActionStatus::Idle
        )
    }));
    assert_eq!(calls.load(Ordering::Relaxed), 0);

    context.update(|_, app| {
        view.update(app, |mail_view, cx| {
            let folders = folders_with_archive_kind(mail_view, Some(MailFolderKind::Archive));
            mail_view.apply_refreshed_folders(Some(folders));
            mail_view.start_well_known_folder_action(MailFolderKind::Archive, cx);
        });
    });
    assert!(context.cx.update(|app| {
        !matches!(
            view.read(app).well_known_folder_action_status,
            WellKnownFolderActionStatus::Idle
        )
    }));
}

#[gpui_kit::test]
async fn delete_command_does_not_depend_on_a_folder_kind(cx: &mut TestAppContext) {
    let (view, context) =
        open_first_message_in_cache(cx, move_and_delete(), clear_archive_kind).await;

    assert!(context.debug_bounds("message-delete").is_some());
    assert!(context.debug_bounds("message-move").is_some());
    assert!(context.cx.update(|app| {
        view.read(app)
            .well_known_folder_offered(MailFolderKind::DeletedItems)
    }));
}
