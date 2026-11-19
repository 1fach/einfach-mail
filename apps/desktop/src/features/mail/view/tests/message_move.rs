use einfach_mail_domain::MailFolder;

use super::*;

#[gpui_kit::test]
async fn message_move_menu_moves_cached_message_and_opens_destination(cx: &mut TestAppContext) {
    cx.update(gpui_kit::init);
    let account = synthetic_account_id();
    let (profile, cache, message_id) = fixture(account);
    let destination = cache
        .0
        .lock()
        .expect("fixture cache mutex is healthy")
        .folders
        .iter()
        .find(|folder| folder.display_name() == "Archive")
        .expect("fixture cache contains a visible archive folder")
        .reference()
        .clone();
    let calls = Arc::new(AtomicUsize::new(0));
    let provider = message_move_provider(
        &cache,
        MessageMoveActionResponse::Confirm,
        Arc::clone(&calls),
    );
    let workflow = Arc::new(MailWorkflow::new(
        profile.id().clone(),
        provider,
        cache.clone(),
    ));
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
    let move_action = context
        .debug_bounds("message-move")
        .expect("opened message exposes its native move menu");
    assert!(move_action.size.width > px(0.));
    context.cx.update(|cx| {
        view.update(cx, |view, cx| {
            view.apply_message_move_menu_action(
                MessageMoveMenuAction {
                    selected_message_id: message_id.clone(),
                    destination_folder: destination.clone(),
                    destination_label: "Archive".to_owned(),
                },
                cx,
            );
        });
    });

    wait_for_ui_condition(context, |_, app| {
        matches!(
            view.read(app).message_detail_state,
            MessageDetailState::MoveCompleted { .. }
        )
    })
    .await;
    assert_eq!(calls.load(Ordering::Relaxed), 1);
    assert!(context.debug_bounds("message-move-completed").is_some());
    assert!(context.cx.update(|cx| view.read(cx).messages.is_empty()));
    let archived_messages = cache
        .list_messages(&destination)
        .await
        .expect("moved message list is readable");
    assert_eq!(archived_messages.len(), 1);
    assert_eq!(archived_messages[0].id(), &message_id);

    let open_folder = context
        .debug_bounds("open-moved-message-folder")
        .expect("move confirmation offers the destination folder");
    context.simulate_click(open_folder.center(), Modifiers::default());
    wait_for_ui_condition(context, |_, app| {
        let view = view.read(app);
        view.selected_folder.as_ref() == Some(&destination)
            && view
                .messages
                .iter()
                .any(|message| message.id() == &message_id)
    })
    .await;
    assert!(context.cx.update(|cx| {
        let view = view.read(cx);
        view.selected_folder.as_ref() == Some(&destination)
            && view
                .messages
                .iter()
                .any(|message| message.id() == &message_id)
    }));
}

#[gpui_kit::test]
async fn folder_write_sync_requirement_disables_and_blocks_message_move(cx: &mut TestAppContext) {
    cx.update(gpui_kit::init);
    let account = synthetic_account_id();
    let (profile, cache, message_id) = fixture(account.clone());
    let destination = cache
        .0
        .lock()
        .expect("fixture cache mutex is healthy")
        .folders
        .iter()
        .find(|folder| folder.display_name() == "Archive")
        .expect("fixture cache contains a visible archive folder")
        .reference()
        .clone();
    let calls = Arc::new(AtomicUsize::new(0));
    let provider = message_move_provider(
        &cache,
        MessageMoveActionResponse::Confirm,
        Arc::clone(&calls),
    );
    let workflow = Arc::new(MailWorkflow::new(
        profile.id().clone(),
        provider,
        cache.clone(),
    ));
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

    context.cx.update(|cx| {
        view.update(cx, |view, cx| {
            view.selected_folder_write_sync_required = true;
            cx.notify();
        });
    });
    draw_mail_view(context);
    let move_action = context
        .debug_bounds("message-move")
        .expect("opened message still exposes its disabled move action");
    context.simulate_click(move_action.center(), Modifiers::default());
    context.run_until_parked();
    assert!(context.debug_bounds("read-state-reconciliation").is_some());
    assert!(context.cx.update(|cx| {
        let view = view.read(cx);
        !view.mail_write_allowed(MailAction::Move)
            && view
                .prepare_message_move(destination.clone(), "Archive".to_owned())
                .is_none()
    }));
    context.cx.update(|cx| {
        view.update(cx, |view, cx| {
            view.apply_message_move_menu_action(
                MessageMoveMenuAction {
                    selected_message_id: message_id,
                    destination_folder: destination,
                    destination_label: "Archive".to_owned(),
                },
                cx,
            );
        });
    });

    assert_eq!(calls.load(Ordering::Relaxed), 0);
}

#[gpui_kit::test]
async fn unknown_message_move_shows_sync_recovery_and_keeps_source_cached(cx: &mut TestAppContext) {
    cx.update(gpui_kit::init);
    let account = synthetic_account_id();
    let (profile, cache, message_id) = fixture(account.clone());
    let destination = cache
        .0
        .lock()
        .expect("fixture cache mutex is healthy")
        .folders
        .iter()
        .find(|folder| folder.display_name() == "Archive")
        .expect("fixture cache contains a visible archive folder")
        .reference()
        .clone();
    let calls = Arc::new(AtomicUsize::new(0));
    let provider = message_move_provider(
        &cache,
        MessageMoveActionResponse::Unknown,
        Arc::clone(&calls),
    );
    let workflow = Arc::new(MailWorkflow::new(
        profile.id().clone(),
        provider,
        cache.clone(),
    ));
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
    context.cx.update(|cx| {
        view.update(cx, |view, cx| {
            view.move_selected_message_to(destination.clone(), "Archive".to_owned(), cx);
        });
    });

    wait_for_ui_condition(context, |window, _| {
        test_element_is_visible(window, "mail-write-recovery")
    })
    .await;
    assert_eq!(calls.load(Ordering::Relaxed), 1);
    assert!(context.debug_bounds("mail-write-recovery").is_some());
    assert!(context.debug_bounds("sync-after-mail-write").is_some());
    assert!(context.cx.update(|cx| {
        let view = view.read(cx);
        view.mail_write_recovery_reason.is_some()
            && matches!(view.message_detail_state, MessageDetailState::Opened(_))
    }));
    let source = FolderReference::new(
        account,
        FolderId::try_from("inbox".to_owned()).expect("synthetic folder ID is valid"),
    );
    assert!(
        cache
            .read_message(&source, &message_id)
            .await
            .expect("source cache lookup succeeds")
            .is_some()
    );
}

#[gpui_kit::test]
async fn read_state_and_flag_commands_are_disabled_while_a_move_awaits_sync(
    cx: &mut TestAppContext,
) {
    cx.update(gpui_kit::init);
    let account = synthetic_account_id();
    let (profile, cache, _) = fixture(account);
    let destination = cache
        .0
        .lock()
        .expect("fixture cache mutex is healthy")
        .folders
        .iter()
        .find(|folder| folder.display_name() == "Archive")
        .expect("fixture cache contains a visible archive folder")
        .reference()
        .clone();
    let provider = message_move_provider(
        &cache,
        MessageMoveActionResponse::Unknown,
        Arc::new(AtomicUsize::new(0)),
    );
    let workflow = Arc::new(MailWorkflow::new(
        profile.id().clone(),
        provider,
        cache.clone(),
    ));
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
    let field_writes_allowed = |context: &mut VisualTestContext| {
        context.cx.update(|cx| {
            let view = view.read(cx);
            let folder = view
                .selected_folder
                .clone()
                .expect("a folder is selected while a message is open");
            [MailAction::SetReadState, MailAction::SetFollowUpFlagStatus]
                .map(|action| view.can_update_message_in(&folder, action))
        })
    };
    assert_eq!(field_writes_allowed(context), [true, true]);

    context.cx.update(|cx| {
        view.update(cx, |view, cx| {
            view.move_selected_message_to(destination, "Archive".to_owned(), cx);
        });
    });
    wait_for_ui_condition(context, |window, _| {
        test_element_is_visible(window, "mail-write-recovery")
    })
    .await;

    assert_eq!(field_writes_allowed(context), [false, false]);
}

#[gpui_kit::test]
async fn confirmed_message_move_with_cache_failure_requests_sync(cx: &mut TestAppContext) {
    cx.update(gpui_kit::init);
    let account = synthetic_account_id();
    let (profile, cache, message_id) = fixture(account.clone());
    let destination = cache
        .0
        .lock()
        .expect("fixture cache mutex is healthy")
        .folders
        .iter()
        .find(|folder| folder.display_name() == "Archive")
        .expect("fixture cache contains a visible archive folder")
        .reference()
        .clone();
    cache
        .0
        .lock()
        .expect("fixture cache mutex is healthy")
        .move_error = Some(MailCacheError::Unavailable);
    let calls = Arc::new(AtomicUsize::new(0));
    let provider = message_move_provider(
        &cache,
        MessageMoveActionResponse::Confirm,
        Arc::clone(&calls),
    );
    let workflow = Arc::new(MailWorkflow::new(
        profile.id().clone(),
        provider,
        cache.clone(),
    ));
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
    context.cx.update(|cx| {
        view.update(cx, |view, cx| {
            view.move_selected_message_to(destination.clone(), "Archive".to_owned(), cx);
        });
    });

    wait_for_ui_condition(context, |window, _| {
        test_element_is_visible(window, "mail-write-recovery")
    })
    .await;
    assert_eq!(calls.load(Ordering::Relaxed), 1);
    assert!(context.debug_bounds("mail-write-recovery").is_some());
    assert!(context.cx.update(|cx| {
        let view = view.read(cx);
        matches!(view.message_detail_state, MessageDetailState::Empty)
            && matches!(
                view.mail_write_recovery_reason,
                Some(MailWriteRecoveryReason::MoveCacheNeedsSync)
            )
    }));
    let source = FolderReference::new(
        account,
        FolderId::try_from("inbox".to_owned()).expect("synthetic folder ID is valid"),
    );
    assert!(
        cache
            .read_message(&source, &message_id)
            .await
            .expect("source cache lookup succeeds")
            .is_some()
    );
}

const DELETED_ITEMS_LABEL: &str = "Gelöschte Elemente";
const KINDLESS_FOLDER_LABEL: &str = "Projects";

fn kindless_folder(account: &AccountId) -> MailFolder {
    MailFolder::new(
        FolderReference::new(
            account.clone(),
            FolderId::try_from("projects".to_owned()).expect("synthetic folder ID is valid"),
        ),
        None,
        KINDLESS_FOLDER_LABEL.to_owned(),
    )
    .expect("synthetic kindless folder is valid")
}

fn actions(actions: impl IntoIterator<Item = MailAction>) -> MailCapabilities {
    MailCapabilities::from_actions(actions)
}

/// Opens the first cached message in an account that has `capabilities`.
///
/// The cache holds Inbox, Archive, and a kindless Projects folder, and `keep_folder` selects which
/// of them stay. The provider adds a Deleted Items folder with its kind.
async fn open_message_with_capabilities(
    cx: &mut TestAppContext,
    capabilities: MailCapabilities,
    keep_folder: impl Fn(&MailFolder) -> bool,
) -> (Entity<MailView>, &mut VisualTestContext, MessageId) {
    cx.update(gpui_kit::init);
    let account = synthetic_account_id();
    let (_, cache, message_id) = fixture(account.clone());
    {
        let mut data = cache.0.lock().expect("fixture cache mutex is healthy");
        data.folders.push(kindless_folder(&account));
        data.folders.retain(|folder| keep_folder(folder));
    }
    let profile = mail_profile_with_capabilities(account, capabilities);
    let provider = message_move_provider(
        &cache,
        MessageMoveActionResponse::Confirm,
        Arc::new(AtomicUsize::new(0)),
    );
    let workflow = Arc::new(MailWorkflow::new(
        profile.id().clone(),
        provider,
        cache.clone(),
    ));
    let mut mail_view = None;
    let (_, context) = cx.add_window_view(|window, cx| {
        let view = cx.new(|cx| test_mail_view(profile, workflow, cx));
        mail_view = Some(view.clone());
        gpui_kit::base::Root::new(view, window, cx)
    });
    let view = mail_view.expect("mail view is created with the test window");
    wait_for_mail_sync_to_finish(context, &view).await;
    open_first_cached_message(context);
    (view, context, message_id)
}

fn open_move_menu(context: &mut VisualTestContext) {
    let trigger = context
        .debug_bounds("message-move")
        .expect("opened message exposes its native move menu");
    context.simulate_click(trigger.center(), Modifiers::default());
    context.run_until_parked();
    draw_mail_view(context);
}

fn menu_lists(context: &mut VisualTestContext, label: &str) -> bool {
    context.update(|window, _| window.try_find_by_label(label).is_some())
}

#[gpui_kit::test]
async fn move_menu_omits_deleted_items_without_the_delete_action(cx: &mut TestAppContext) {
    let (_, context, _) = open_message_with_capabilities(
        cx,
        actions([MailAction::SetReadState, MailAction::Move]),
        |_| true,
    )
    .await;

    open_move_menu(context);

    assert!(menu_lists(context, KINDLESS_FOLDER_LABEL));
    assert!(!menu_lists(context, DELETED_ITEMS_LABEL));
}

#[gpui_kit::test]
async fn move_menu_lists_every_folder_with_move_and_delete(cx: &mut TestAppContext) {
    let (_, context, _) =
        open_message_with_capabilities(cx, MailCapabilities::full_access(), |_| true).await;

    open_move_menu(context);

    assert!(menu_lists(context, KINDLESS_FOLDER_LABEL));
    assert!(menu_lists(context, DELETED_ITEMS_LABEL));
}

#[gpui_kit::test]
async fn move_menu_is_disabled_when_no_destination_remains(cx: &mut TestAppContext) {
    let only_inbox = |folder: &MailFolder| folder.display_name() == "Inbox";
    let (view, context, message_id) =
        open_message_with_capabilities(cx, actions([MailAction::Move]), only_inbox).await;

    assert!(context.cx.update(|cx| {
        view.update(cx, |view, cx| {
            view.selected_folder
                .as_ref()
                .is_some_and(|source| view.move_destinations(source).is_empty())
                && view.move_command(&message_id, cx).is_disabled()
        })
    }));
    open_move_menu(context);
    assert!(!menu_lists(context, DELETED_ITEMS_LABEL));
}

#[gpui_kit::test]
async fn prepare_message_move_checks_the_destination_action(cx: &mut TestAppContext) {
    let (view, _, _) = open_message_with_capabilities(
        cx,
        actions([MailAction::SetReadState, MailAction::Move]),
        |_| true,
    )
    .await;
    let reference_of = |view: &MailView, label: &str| {
        view.folders
            .iter()
            .find(|folder| folder.display_name() == label)
            .unwrap_or_else(|| panic!("fixture cache lists {label}"))
            .reference()
            .clone()
    };

    cx.update(|cx| {
        let view = view.read(cx);
        let deleted_items = reference_of(view, DELETED_ITEMS_LABEL);
        assert!(
            view.prepare_message_move(deleted_items, DELETED_ITEMS_LABEL.to_owned())
                .is_none(),
            "Move alone cannot reach Deleted Items"
        );
        for label in ["Archive", KINDLESS_FOLDER_LABEL] {
            let destination = reference_of(view, label);
            assert!(
                view.prepare_message_move(destination, label.to_owned())
                    .is_some(),
                "{label} needs only Move"
            );
        }
    });
}

/// The mail actions that an EWS profile advertises after unit U8: everything but delete.
fn ews_actions_while_delete_is_off() -> MailCapabilities {
    actions([
        MailAction::SetReadState,
        MailAction::SetFollowUpFlagStatus,
        MailAction::Move,
    ])
}

fn ews_actions_with_delete_enabled() -> MailCapabilities {
    actions([
        MailAction::SetReadState,
        MailAction::SetFollowUpFlagStatus,
        MailAction::Move,
        MailAction::Delete,
    ])
}

#[gpui_kit::test]
async fn an_ews_profile_with_delete_shows_delete_and_deleted_items_in_the_move_menu(
    cx: &mut TestAppContext,
) {
    let (_, context, _) =
        open_message_with_capabilities(cx, ews_actions_with_delete_enabled(), |_| true).await;

    assert!(context.debug_bounds("message-delete").is_some());
    open_move_menu(context);
    assert!(menu_lists(context, DELETED_ITEMS_LABEL));
}

#[gpui_kit::test]
async fn an_account_with_move_but_not_delete_moves_one_message_then_archives_another(
    cx: &mut TestAppContext,
) {
    cx.update(gpui_kit::init);
    let account = synthetic_account_id();
    let (_, cache, _) = fixture(account.clone());
    let message_ids = append_synthetic_messages(&cache, 2);
    let projects = kindless_folder(&account);
    cache
        .0
        .lock()
        .expect("fixture cache mutex is healthy")
        .folders
        .push(projects.clone());
    let profile =
        mail_profile_with_capabilities(account.clone(), ews_actions_while_delete_is_off());
    let calls = Arc::new(AtomicUsize::new(0));
    let provider = message_move_provider(
        &cache,
        MessageMoveActionResponse::Confirm,
        Arc::clone(&calls),
    );
    let workflow = Arc::new(MailWorkflow::new(
        profile.id().clone(),
        provider,
        cache.clone(),
    ));
    let mut mail_view = None;
    let (_, context) = cx.add_window_view(|window, cx| {
        let view = cx.new(|cx| test_mail_view(profile, workflow, cx));
        mail_view = Some(view.clone());
        gpui_kit::base::Root::new(view, window, cx)
    });
    let view = mail_view.expect("mail view is created with the test window");
    wait_for_mail_sync_to_finish(context, &view).await;

    open_cached_message_row(context, "message-row-message-1").await;
    assert!(context.debug_bounds("message-move").is_some());
    assert!(context.debug_bounds("message-archive").is_some());
    assert!(
        context.debug_bounds("message-delete").is_none(),
        "Delete stays hidden while the account cannot delete"
    );
    open_move_menu(context);
    assert!(menu_lists(context, KINDLESS_FOLDER_LABEL));
    assert!(!menu_lists(context, DELETED_ITEMS_LABEL));
    context.cx.update(|cx| {
        view.update(cx, |view, cx| {
            view.apply_message_move_menu_action(
                MessageMoveMenuAction {
                    selected_message_id: message_ids[0].clone(),
                    destination_folder: projects.reference().clone(),
                    destination_label: KINDLESS_FOLDER_LABEL.to_owned(),
                },
                cx,
            );
        });
    });
    wait_for_ui_condition(context, |_, app| {
        matches!(
            view.read(app).message_detail_state,
            MessageDetailState::MoveCompleted { .. }
        )
    })
    .await;

    assert_eq!(calls.load(Ordering::Relaxed), 1);
    assert!(context.cx.update(|cx| {
        let listed: Vec<_> = view.read(cx).messages.iter().map(MailMessage::id).collect();
        listed == [&message_ids[1]]
    }));
    let projects_messages = cache
        .list_messages(projects.reference())
        .await
        .expect("Projects list is readable");
    assert_eq!(
        projects_messages
            .iter()
            .map(MailMessage::id)
            .collect::<Vec<_>>(),
        [&message_ids[0]]
    );

    open_cached_message_row(context, "message-row-message-2").await;
    let archive = context
        .debug_bounds("message-archive")
        .expect("the second message offers Archive");
    context.simulate_click(archive.center(), Modifiers::default());
    wait_for_ui_condition(context, |window, _| {
        test_element_is_visible(window, "message-move-completed")
    })
    .await;

    assert_eq!(calls.load(Ordering::Relaxed), 2);
    assert!(context.cx.update(|cx| view.read(cx).messages.is_empty()));
    let archive_reference = FolderReference::new(
        account,
        FolderId::try_from("archive".to_owned()).expect("synthetic Archive ID is valid"),
    );
    assert_eq!(
        cache
            .list_messages(&archive_reference)
            .await
            .expect("Archive list is readable")
            .iter()
            .map(MailMessage::id)
            .collect::<Vec<_>>(),
        [&message_ids[1]]
    );
}

/// Clicks the list row with the debug selector `row` and waits until its actions are shown.
async fn open_cached_message_row(context: &mut VisualTestContext, row: &'static str) {
    let row = context
        .debug_bounds(row)
        .expect("message row is visible in the cached list");
    context.simulate_click(row.center(), Modifiers::default());
    wait_for_ui_condition(context, |window, _| {
        test_element_is_visible(window, "message-actions")
    })
    .await;
    draw_mail_view(context);
}
