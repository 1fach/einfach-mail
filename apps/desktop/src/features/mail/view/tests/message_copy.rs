use super::super::message_copy::MessageCopyMenuAction;
use super::*;

const PROJECTS_LABEL: &str = "Projects";
const DELETED_ITEMS_LABEL: &str = "Gelöschte Elemente";
const NO_COPY_DESTINATION_REASON: &str =
    "Copy is unavailable because no other visible folder is available.";
const COPIED_MESSAGE_ID: &str = "synthetic-copy-message-id";

fn copy_capabilities() -> MailCapabilities {
    MailCapabilities::from_actions([MailAction::Copy])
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

fn foreign_folder(account: &AccountId) -> MailFolder {
    MailFolder::new(
        FolderReference::new(
            account.clone(),
            FolderId::try_from("foreign-folder".to_owned())
                .expect("synthetic foreign folder ID is valid"),
        ),
        None,
        "Other account".to_owned(),
    )
    .expect("synthetic foreign folder is valid")
}

async fn open_copy_fixture(
    cx: &mut TestAppContext,
    capabilities: MailCapabilities,
    response: MessageCopyActionResponse,
    include_projects: bool,
) -> (
    Entity<MailView>,
    &mut VisualTestContext,
    MessageId,
    crate::test_support::mail::FixtureCache,
    Arc<AtomicUsize>,
) {
    let profile = mail_profile_with_capabilities(synthetic_account_id(), capabilities);
    open_copy_fixture_with_profile(cx, profile, response, include_projects).await
}

async fn open_copy_fixture_with_profile(
    cx: &mut TestAppContext,
    profile: AccountProfile,
    response: MessageCopyActionResponse,
    include_projects: bool,
) -> (
    Entity<MailView>,
    &mut VisualTestContext,
    MessageId,
    crate::test_support::mail::FixtureCache,
    Arc<AtomicUsize>,
) {
    cx.update(gpui_kit::init);
    let account = profile.id().clone();
    let (_, cache, message_id) = fixture(account.clone());
    if include_projects {
        cache
            .0
            .lock()
            .expect("fixture cache mutex is healthy")
            .folders
            .push(projects_folder(&account));
    }
    let calls = Arc::new(AtomicUsize::new(0));
    let provider = message_copy_provider(&cache, response, Arc::clone(&calls));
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
    (view, context, message_id, cache, calls)
}

fn open_copy_menu(context: &mut VisualTestContext) {
    let trigger = context
        .debug_bounds("message-copy")
        .expect("the cached message reader exposes Copy to");
    context.simulate_click(trigger.center(), Modifiers::default());
    context.run_until_parked();
    draw_mail_view(context);
}

fn menu_labels(context: &mut VisualTestContext) -> Vec<String> {
    context.update(|window, _| {
        window
            .find_all_by_role(Role::MenuItem)
            .iter()
            .filter_map(|item| item.label().map(str::to_owned))
            .collect()
    })
}

fn selected_menu_label(context: &mut VisualTestContext) -> Option<String> {
    context.update(|window, _| {
        window
            .find_all_by_role(Role::MenuItem)
            .into_iter()
            .find(|item| item.selected() == Some(true))
            .and_then(|item| item.label().map(str::to_owned))
    })
}

fn focus_copy_trigger(context: &mut VisualTestContext) {
    for _ in 0..80 {
        if context.update(|window, _| window.find("message-copy").focused()) == Some(true) {
            return;
        }
        context.simulate_keystrokes("tab");
        context.run_until_parked();
        draw_mail_view(context);
    }
    panic!("Tab traversal reaches the Copy trigger");
}

fn open_copy_destination(context: &mut VisualTestContext, destination: &str) {
    open_copy_menu(context);
    let bounds = context.update(|window, _| window.find_by_label(destination).bounds());
    context.simulate_click(bounds.center(), Modifiers::default());
    context.run_until_parked();
    draw_mail_view(context);
}

#[gpui_kit::test]
async fn graph_copy_command_lists_other_visible_account_folders(cx: &mut TestAppContext) {
    let (view, context, message_id, _, calls) = open_copy_fixture(
        cx,
        copy_capabilities(),
        MessageCopyActionResponse::Confirm(
            MessageId::try_from(COPIED_MESSAGE_ID.to_owned())
                .expect("synthetic copied message ID is valid"),
        ),
        true,
    )
    .await;
    let foreign_account = AccountId::try_from("synthetic-foreign-account".to_owned())
        .expect("synthetic foreign account ID is valid");
    let foreign = foreign_folder(&foreign_account);
    context.cx.update(|cx| {
        view.update(cx, |view, cx| {
            view.folders.push(foreign);
            cx.notify();
        });
    });
    draw_mail_view(context);
    assert!(context.cx.update(|cx| {
        let view = view.read(cx);
        let mail = view.profile.capabilities().mail();
        mail.supports(MailAction::Copy)
            && !mail.supports(MailAction::Move)
            && !mail.supports(MailAction::Delete)
            && view.selected_folder.as_ref().is_some_and(|source| {
                view.copy_destinations(source)
                    .iter()
                    .all(|(destination, _)| destination != source)
            })
    }));

    open_copy_menu(context);
    let labels = menu_labels(context);
    assert!(labels.contains(&"Archive".to_owned()));
    assert!(labels.contains(&PROJECTS_LABEL.to_owned()));
    assert!(labels.contains(&DELETED_ITEMS_LABEL.to_owned()));
    assert!(!labels.contains(&"Inbox".to_owned()));
    assert!(!labels.contains(&"Other account".to_owned()));
    assert!(
        context
            .cx
            .update(|cx| view.read(cx).selected_message_id() == Some(&message_id))
    );
    assert_eq!(calls.load(Ordering::Relaxed), 0);
}

#[gpui_kit::test]
async fn headless_copy_picker_explains_when_no_destination_is_available(cx: &mut TestAppContext) {
    let (view, context, message_id, _, _) = open_copy_fixture(
        cx,
        copy_capabilities(),
        MessageCopyActionResponse::Confirm(
            MessageId::try_from(COPIED_MESSAGE_ID.to_owned())
                .expect("synthetic copied message ID is valid"),
        ),
        false,
    )
    .await;
    let (disabled, tooltip) = context.cx.update(|cx| {
        view.update(cx, |view, cx| {
            let source = view
                .selected_folder
                .clone()
                .expect("the synthetic Inbox is selected");
            view.folders.retain(|folder| folder.reference() == &source);
            let command = view.copy_command(&message_id, cx);
            (command.is_disabled(), command.tooltip_text())
        })
    });
    draw_mail_view(context);

    assert!(disabled);
    assert_eq!(tooltip.as_deref(), Some(NO_COPY_DESTINATION_REASON));
    assert!(context.debug_bounds("message-copy").is_some());
    assert!(menu_labels(context).is_empty());
}

#[gpui_kit::test]
async fn graph_copy_command_requires_copy_capability(cx: &mut TestAppContext) {
    let (view, context, _, _, _) = open_copy_fixture(
        cx,
        MailCapabilities::from_actions([MailAction::SetReadState]),
        MessageCopyActionResponse::Confirm(
            MessageId::try_from(COPIED_MESSAGE_ID.to_owned())
                .expect("synthetic copied message ID is valid"),
        ),
        false,
    )
    .await;

    assert!(context.debug_bounds("message-copy").is_none());
    assert!(context.cx.update(|cx| {
        !view
            .read(cx)
            .profile
            .capabilities()
            .mail()
            .supports(MailAction::Copy)
    }));
}

#[gpui_kit::test]
async fn headless_ews_copy_picker_requires_capability(cx: &mut TestAppContext) {
    let account = AccountId::try_from("ews:synthetic-copy-account".to_owned())
        .expect("synthetic EWS account ID is valid");
    {
        let profile = mail_profile_with_capabilities(
            account.clone(),
            MailCapabilities::from_actions([MailAction::SetReadState]),
        );
        let (_, context, _, _, _) = open_copy_fixture_with_profile(
            cx,
            profile,
            MessageCopyActionResponse::Confirm(
                MessageId::try_from(COPIED_MESSAGE_ID.to_owned())
                    .expect("synthetic copied message ID is valid"),
            ),
            true,
        )
        .await;
        let accessible_copy_command = context.update(|window, _| {
            window
                .find_all_by_role(Role::Button)
                .iter()
                .any(|button| button.label() == Some("Copy to…"))
        });

        assert!(context.debug_bounds("message-copy").is_none());
        assert!(!accessible_copy_command);
        assert!(menu_labels(context).is_empty());
    }

    let profile = mail_profile_with_capabilities(account, copy_capabilities());
    let (view, context, _, _, calls) = open_copy_fixture_with_profile(
        cx,
        profile,
        MessageCopyActionResponse::Confirm(
            MessageId::try_from(COPIED_MESSAGE_ID.to_owned())
                .expect("synthetic copied message ID is valid"),
        ),
        true,
    )
    .await;
    let profile_supports_copy = context.cx.update(|cx| {
        view.read(cx)
            .profile
            .capabilities()
            .mail()
            .supports(MailAction::Copy)
    });
    let accessible_copy_command = context.update(|window, _| {
        window
            .find_all_by_role(Role::Button)
            .iter()
            .any(|button| button.label() == Some("Copy to…"))
    });

    assert!(profile_supports_copy);
    assert!(context.debug_bounds("message-copy").is_some());
    assert!(accessible_copy_command);
    open_copy_menu(context);
    let labels = menu_labels(context);
    assert!(labels.contains(&"Archive".to_owned()));
    assert!(labels.contains(&PROJECTS_LABEL.to_owned()));
    assert!(labels.contains(&DELETED_ITEMS_LABEL.to_owned()));
    assert!(!labels.contains(&"Inbox".to_owned()));
    assert!(!labels.contains(&"Other account".to_owned()));
    assert_eq!(calls.load(Ordering::Relaxed), 0);
}

#[gpui_kit::test]
async fn headless_copy_picker_is_keyboard_accessible_and_cancel_sends_no_write(
    cx: &mut TestAppContext,
) {
    let copied_id = MessageId::try_from(COPIED_MESSAGE_ID.to_owned())
        .expect("synthetic copied message ID is valid");
    let (view, context, message_id, cache, calls) = open_copy_fixture(
        cx,
        copy_capabilities(),
        MessageCopyActionResponse::Confirm(copied_id.clone()),
        true,
    )
    .await;

    focus_copy_trigger(context);
    context.simulate_keystrokes("enter");
    context.run_until_parked();
    draw_mail_view(context);
    assert!(menu_labels(context).contains(&PROJECTS_LABEL.to_owned()));
    assert_eq!(
        context.update(|window, _| window.find("popup-menu").focused()),
        Some(true),
        "opening Copy moves focus into its menu"
    );
    context.simulate_keystrokes("down");
    draw_mail_view(context);
    let first_selection = selected_menu_label(context);
    context.simulate_keystrokes("down");
    draw_mail_view(context);
    let next_selection = selected_menu_label(context);
    assert_ne!(
        next_selection, first_selection,
        "Down navigates to another destination"
    );

    context.simulate_keystrokes("escape");
    context.run_until_parked();
    draw_mail_view(context);
    assert!(
        menu_labels(context).is_empty(),
        "Escape dismisses the destination menu"
    );
    assert_eq!(
        calls.load(Ordering::Relaxed),
        0,
        "cancel sends no provider write"
    );
    assert_eq!(
        context.update(|window, _| window.find("message-copy").focused()),
        Some(true),
        "Escape restores focus to the Copy trigger"
    );

    context.simulate_keystrokes("enter");
    context.run_until_parked();
    draw_mail_view(context);
    context.simulate_keystrokes("down down enter");
    context.run_until_parked();
    wait_for_ui_condition(context, |window, _| {
        test_element_is_visible(window, "message-copy-confirmed")
    })
    .await;
    assert_eq!(calls.load(Ordering::Relaxed), 1);
    let projects = FolderReference::new(
        synthetic_account_id(),
        FolderId::try_from("projects".to_owned()).expect("synthetic folder ID is valid"),
    );
    let copied = cache
        .read_message(&projects, &copied_id)
        .await
        .expect("the keyboard-selected destination can be read from cache");
    assert!(
        copied.is_some(),
        "keyboard selection runs the Copy workflow"
    );
    let source = FolderReference::new(
        synthetic_account_id(),
        FolderId::try_from("inbox".to_owned()).expect("synthetic Inbox ID is valid"),
    );
    assert!(context.cx.update(|cx| {
        let view = view.read(cx);
        view.selected_message_id() == Some(&message_id)
            && view.selected_folder.as_ref() == Some(&source)
    }));
}

#[gpui_kit::test]
async fn graph_copy_workflow_caches_confirmed_destination_id(cx: &mut TestAppContext) {
    let copied_id = MessageId::try_from(COPIED_MESSAGE_ID.to_owned())
        .expect("synthetic copied message ID is valid");
    let (view, context, message_id, cache, calls) = open_copy_fixture(
        cx,
        copy_capabilities(),
        MessageCopyActionResponse::Confirm(copied_id.clone()),
        false,
    )
    .await;
    let source = context
        .cx
        .update(|cx| view.read(cx).selected_folder.clone())
        .expect("the synthetic Inbox is selected");
    let destination = cache
        .0
        .lock()
        .expect("fixture cache mutex is healthy")
        .folders
        .iter()
        .find(|folder| folder.display_name() == "Archive")
        .expect("the synthetic Archive is visible")
        .reference()
        .clone();

    open_copy_destination(context, "Archive");
    wait_for_ui_condition(context, |window, _| {
        test_element_is_visible(window, "message-copy-confirmed")
    })
    .await;

    assert_eq!(calls.load(Ordering::Relaxed), 1);
    let destination_messages = cache
        .list_messages(&destination)
        .await
        .expect("the synthetic destination list can be read");
    assert_eq!(destination_messages.len(), 1);
    assert_eq!(destination_messages[0].id(), &copied_id);
    let source_message = cache
        .read_message(&source, &message_id)
        .await
        .expect("the original source cache entry remains readable")
        .expect("copy retains the source message");
    let copied_message = cache
        .read_message(&destination, &copied_id)
        .await
        .expect("the returned destination ID is readable")
        .expect("the copied ID is cached");
    assert_eq!(source_message.0.id(), &message_id);
    assert!(source_message.1.is_some(), "the source body stays cached");
    assert!(copied_message.1.is_some(), "the copied body is cached");
    assert!(context.cx.update(|cx| {
        let view = view.read(cx);
        view.selected_folder.as_ref() == Some(&source)
            && view.selected_message_id() == Some(&message_id)
            && view
                .messages
                .iter()
                .any(|message| message.id() == &message_id)
            && matches!(view.message_detail_state, MessageDetailState::Opened(_))
    }));
}

#[gpui_kit::test]
async fn uncertain_copy_shows_sync_guidance_and_blocks_retry_until_account_sync(
    cx: &mut TestAppContext,
) {
    let (view, context, message_id, _, calls) = open_copy_fixture(
        cx,
        copy_capabilities(),
        MessageCopyActionResponse::Unknown,
        false,
    )
    .await;
    let destination = context.cx.update(|cx| {
        view.read(cx)
            .folders
            .iter()
            .find(|folder| folder.display_name() == "Archive")
            .expect("the synthetic Archive is visible")
            .reference()
            .clone()
    });
    open_copy_destination(context, "Archive");
    wait_for_ui_condition(context, |window, _| {
        test_element_is_visible(window, "mail-write-recovery")
    })
    .await;
    assert_eq!(
        accessible_alert_count(
            context,
            "The copy may have completed. Sync mail before trying again."
        ),
        1,
        "the user sees the uncertain-copy guidance in the recovery alert"
    );
    assert_eq!(calls.load(Ordering::Relaxed), 1);
    assert!(context.cx.update(|cx| {
        matches!(
            view.read(cx).mail_write_recovery_reason,
            Some(MailWriteRecoveryReason::CopyOutcomeUnknown)
        )
    }));
    let command_disabled = context.cx.update(|cx| {
        view.update(cx, |view, cx| {
            view.copy_command(&message_id, cx).is_disabled()
        })
    });
    assert!(
        command_disabled,
        "the uncertain result does not offer Copy retry"
    );

    context.cx.update(|cx| {
        view.update(cx, |view, cx| {
            view.apply_message_copy_menu_action(
                MessageCopyMenuAction {
                    selected_message_id: message_id.clone(),
                    destination_folder: destination,
                    destination_label: "Archive".to_owned(),
                },
                cx,
            );
        });
    });
    context.run_until_parked();
    assert_eq!(calls.load(Ordering::Relaxed), 1);

    context
        .cx
        .update(|cx| view.update(cx, |view, cx| view.refresh(cx)));
    wait_for_mail_sync_to_finish(context, &view).await;
    assert!(context.cx.update(|cx| {
        let view = view.read(cx);
        view.mail_write_recovery_reason.is_none() && view.mail_write_allowed(MailAction::Copy)
    }));
}

#[gpui_kit::test]
async fn write_sync_reconciliation_alerts_explain_copy_is_blocked(cx: &mut TestAppContext) {
    let (view, context, _, _, _) = open_copy_fixture(
        cx,
        copy_capabilities(),
        MessageCopyActionResponse::Confirm(
            MessageId::try_from(COPIED_MESSAGE_ID.to_owned())
                .expect("synthetic copied message ID is valid"),
        ),
        false,
    )
    .await;
    context.cx.update(|cx| {
        view.update(cx, |view, cx| {
            view.selected_folder_write_sync_required = true;
            cx.notify();
        });
    });
    draw_mail_view(context);
    assert_eq!(
        accessible_alert_count(
            context,
            "A message change in this folder needs syncing. Sync mail before changing read state, follow-up flags, copying, moving, archiving, or deleting messages again."
        ),
        1
    );

    context.cx.update(|cx| {
        view.update(cx, |view, cx| {
            view.selected_folder_write_sync_required = false;
            view.sync_status = SyncStatus::Failed(MailWorkflowError::Provider(
                MailOperationError::ServiceUnavailable,
            ));
            cx.notify();
        });
    });
    draw_mail_view(context);
    assert_eq!(
        accessible_alert_count(
            context,
            "Mail sync failed. Retry sync before changing read state, follow-up flags, copying, moving, archiving, or deleting messages."
        ),
        1
    );
}

#[gpui_kit::test]
async fn copy_known_provider_failure_keeps_the_source_open(cx: &mut TestAppContext) {
    let (view, context, message_id, _, calls) = open_copy_fixture(
        cx,
        copy_capabilities(),
        MessageCopyActionResponse::AccessDenied,
        false,
    )
    .await;
    open_copy_destination(context, "Archive");
    wait_for_ui_condition(context, |window, _| {
        test_element_is_visible(window, "message-copy-error")
    })
    .await;

    assert_eq!(calls.load(Ordering::Relaxed), 1);
    assert_eq!(
        accessible_alert_count(
            context,
            "The mail server denied mail access. Review account permissions and try again."
        ),
        1
    );
    assert!(context.cx.update(|cx| {
        let view = view.read(cx);
        view.mail_write_recovery_reason.is_none()
            && view.selected_message_id() == Some(&message_id)
            && matches!(view.message_detail_state, MessageDetailState::Opened(_))
    }));
}

#[gpui_kit::test]
async fn confirmed_copy_with_cache_failure_requests_sync_and_retains_source(
    cx: &mut TestAppContext,
) {
    let (view, context, message_id, cache, calls) = open_copy_fixture(
        cx,
        copy_capabilities(),
        MessageCopyActionResponse::Confirm(
            MessageId::try_from(COPIED_MESSAGE_ID.to_owned())
                .expect("synthetic copied message ID is valid"),
        ),
        false,
    )
    .await;
    cache
        .0
        .lock()
        .expect("fixture cache mutex is healthy")
        .copy_error = Some(MailCacheError::Unavailable);
    open_copy_destination(context, "Archive");
    wait_for_ui_condition(context, |window, _| {
        test_element_is_visible(window, "mail-write-recovery")
    })
    .await;

    assert_eq!(calls.load(Ordering::Relaxed), 1);
    assert_eq!(
        accessible_alert_count(
            context,
            "The copy was confirmed, but the local cache needs synchronization."
        ),
        1
    );
    assert!(context.cx.update(|cx| {
        let view = view.read(cx);
        matches!(
            view.mail_write_recovery_reason,
            Some(MailWriteRecoveryReason::CopyCacheNeedsSync)
        ) && view.selected_message_id() == Some(&message_id)
            && matches!(view.message_detail_state, MessageDetailState::Opened(_))
    }));
}

#[gpui_kit::test]
async fn pending_copy_shows_progress_and_blocks_a_second_write(cx: &mut TestAppContext) {
    let (view, context, message_id, _, calls) = open_copy_fixture(
        cx,
        copy_capabilities(),
        MessageCopyActionResponse::Pending,
        false,
    )
    .await;
    let destination = context.cx.update(|cx| {
        view.read(cx)
            .folders
            .iter()
            .find(|folder| folder.display_name() == "Archive")
            .expect("the synthetic Archive is visible")
            .reference()
            .clone()
    });
    open_copy_destination(context, "Archive");
    wait_for_ui_condition(context, |window, _| {
        test_element_is_visible(window, "message-copy-pending")
    })
    .await;

    assert_eq!(calls.load(Ordering::Relaxed), 1);
    assert!(context.update(|window, _| {
        window
            .find_all_by_role(Role::Status)
            .iter()
            .any(|status| status.label() == Some("Copying to Archive…"))
    }));
    assert!(context.cx.update(|cx| {
        view.update(cx, |view, cx| {
            view.message_copy_pending_for(&message_id)
                && view.copy_command(&message_id, cx).is_disabled()
        })
    }));
    context.cx.update(|cx| {
        view.update(cx, |view, cx| {
            view.apply_message_copy_menu_action(
                MessageCopyMenuAction {
                    selected_message_id: message_id,
                    destination_folder: destination,
                    destination_label: "Archive".to_owned(),
                },
                cx,
            );
        });
    });
    context.run_until_parked();
    assert_eq!(calls.load(Ordering::Relaxed), 1);
}
