use std::sync::Arc;

use einfach_mail_application::{FolderMoveRequest, FolderMutationOutcome, MailWorkflowError};
use einfach_mail_domain::{FolderReference, MailAction, MailFolder};
use gpui_kit::component::{
    ActiveTheme as _, Disableable, IndexPath, WindowExt,
    button::ButtonVariants,
    dialog::{Dialog, DialogAction, DialogClose, DialogFooter},
    form::{Field, Form},
    list::{List, ListDelegate, ListEvent, ListItem, ListState},
};
#[cfg(test)]
use gpui_kit::test::TestSupportExt as _;
use gpui_kit::{
    AnyElement, AnyWindowHandle, App, AsyncApp, ClickEvent, Context, Entity, FocusHandle,
    Focusable, IntoElement, Render, Subscription, WeakEntity, Window, div, prelude::*,
};

use crate::components::{InfoBar, keyboard_focus};

use super::folder_change::{
    FOLDER_CHANGE_REFRESH_FAILED_MESSAGE, refreshed_folder_list_after_confirmed_change,
};
use super::{MailView, MailWriteRecoveryReason, mail_error_message};

pub(super) const FOLDER_MOVE_OUTCOME_UNKNOWN_MESSAGE: &str =
    "The folder may have moved. Sync mail before trying again.";
const FOLDER_MOVE_FEEDBACK_ID: &str = "mail-folder-move-feedback";
const FOLDER_MOVE_LOADING_ID: &str = "mail-folder-move-loading";
const FOLDER_MOVE_PENDING_ID: &str = "mail-folder-move-pending";

#[derive(Clone, Copy, Debug, Eq, PartialEq)]
pub(super) enum FolderMoveStatus {
    Idle,
    Loading,
    Ready,
    Empty,
    Failed(&'static str),
    Pending,
    Confirmed,
    StaleHierarchy,
    NeedsSync,
    OutcomeUnknown,
}

#[derive(Clone, Copy)]
pub(super) struct FolderMoveControl {
    pub(super) disabled: bool,
    pub(super) loading: bool,
}

#[derive(Clone)]
struct FolderMoveOption {
    reference: FolderReference,
    title: String,
}

struct FolderMoveOptions(Vec<FolderMoveOption>);

impl ListDelegate for FolderMoveOptions {
    type Item = ListItem;

    fn items_count(&self, _: usize, _: &App) -> usize {
        self.0.len()
    }

    fn render_item(
        &mut self,
        index: IndexPath,
        _: &mut Window,
        _: &mut Context<ListState<Self>>,
    ) -> Option<Self::Item> {
        let option = self.0.get(index.row)?;
        Some(
            ListItem::new(format!(
                "mail-folder-move-option:{}",
                option.reference.folder_id().as_str()
            ))
            .accessibility_label(option.title.clone())
            .child(option.title.clone()),
        )
    }

    fn set_selected_index(
        &mut self,
        _: Option<IndexPath>,
        _: &mut Window,
        _: &mut Context<ListState<Self>>,
    ) {
    }
}

struct FolderMoveDialog {
    mail_view: Entity<MailView>,
    source: FolderReference,
    destinations: Option<Entity<ListState<FolderMoveOptions>>>,
    selected_destination: Option<FolderReference>,
    _destination_subscription: Option<Subscription>,
    _subscription: Subscription,
}

struct FolderMoveQuery {
    source: FolderReference,
    dialog: Entity<FolderMoveDialog>,
    mail_view: WeakEntity<MailView>,
    window: AnyWindowHandle,
    trigger_focus: FocusHandle,
}

impl FolderMoveDialog {
    fn new(mail_view: Entity<MailView>, source: FolderReference, cx: &mut Context<Self>) -> Self {
        let _subscription = cx.observe(&mail_view, |_, _, cx| cx.notify());
        Self {
            mail_view,
            source,
            destinations: None,
            selected_destination: None,
            _destination_subscription: None,
            _subscription,
        }
    }

    fn set_candidates(
        &mut self,
        folders: Vec<MailFolder>,
        window: &mut Window,
        cx: &mut Context<Self>,
    ) {
        let options: Vec<FolderMoveOption> = folders
            .into_iter()
            .map(|folder| FolderMoveOption {
                reference: folder.reference().clone(),
                title: folder.display_name().to_owned(),
            })
            .collect();
        let has_candidates = !options.is_empty();
        let destinations = cx.new(|cx| ListState::new(FolderMoveOptions(options), window, cx));
        self.destinations = Some(destinations.clone());
        self.selected_destination = None;
        self._destination_subscription =
            Some(Self::subscribe_to_destination_selection(&destinations, cx));
        if has_candidates {
            destinations.focus_handle(cx).focus(window, cx);
        }
        cx.notify();
    }

    fn subscribe_to_destination_selection(
        destinations: &Entity<ListState<FolderMoveOptions>>,
        cx: &mut Context<Self>,
    ) -> Subscription {
        cx.subscribe(
            destinations,
            |dialog, destinations, event: &ListEvent, cx| {
                if let ListEvent::Confirm(index) = event {
                    dialog.selected_destination = destinations
                        .read(cx)
                        .delegate()
                        .0
                        .get(index.row)
                        .map(|option| option.reference.clone());
                    cx.notify();
                }
            },
        )
    }

    fn request(&self) -> Option<FolderMoveRequest> {
        self.selected_destination
            .clone()
            .map(|destination| FolderMoveRequest::new(self.source.clone(), destination))
    }
}

fn folder_move_dialog_builder(
    dialog: Entity<FolderMoveDialog>,
    mail_view: WeakEntity<MailView>,
    trigger_focus: FocusHandle,
) -> impl Fn(Dialog, &mut Window, &mut App) -> Dialog + 'static {
    move |dialog_window, window, cx| {
        let close_focus = trigger_focus.clone();
        let close_view = mail_view.clone();
        dialog_window
            .title("Move folder")
            .child(dialog.clone())
            .footer(folder_move_footer(&dialog, window, cx))
            .on_ok(folder_move_submit_handler(
                mail_view.clone(),
                dialog.clone(),
            ))
            .on_close(move |_, window, cx| {
                close_focus.focus(window, cx);
                let _ = close_view.update(cx, |view, cx| {
                    view.folder_move_dialog_open = false;
                    if view.folder_move_status == FolderMoveStatus::Loading {
                        view.folder_move_status = FolderMoveStatus::Idle;
                        view.folder_move_query_task = None;
                    }
                    cx.notify();
                });
            })
    }
}

fn finish_folder_move_destination_query(
    query: FolderMoveQuery,
    result: Result<Vec<MailFolder>, MailWorkflowError>,
    cx: &mut AsyncApp,
) {
    match result {
        Ok(folders) => install_folder_move_destinations(query, folders, cx),
        Err(error) => finish_folder_move_query_error(query, error, cx),
    }
}

fn install_folder_move_destinations(
    query: FolderMoveQuery,
    folders: Vec<MailFolder>,
    cx: &mut AsyncApp,
) {
    let empty = folders.is_empty();
    if !record_folder_move_query_success(&query.mail_view, empty, cx) {
        return;
    }
    let _ = cx.update_window(query.window, move |_, window, cx| {
        let _ = query.dialog.update(cx, |dialog, cx| {
            dialog.set_candidates(folders, window, cx);
        });
    });
}

fn record_folder_move_query_success(
    mail_view: &WeakEntity<MailView>,
    empty: bool,
    cx: &mut AsyncApp,
) -> bool {
    mail_view
        .update(cx, |view, cx| {
            if !view.folder_move_dialog_open || view.folder_move_status != FolderMoveStatus::Loading
            {
                return false;
            }
            view.folder_move_status = if empty {
                FolderMoveStatus::Empty
            } else {
                FolderMoveStatus::Ready
            };
            view.folder_move_query_task = None;
            cx.notify();
            true
        })
        .is_ok_and(|should_update| should_update)
}

fn finish_folder_move_query_error(
    query: FolderMoveQuery,
    error: MailWorkflowError,
    cx: &mut AsyncApp,
) {
    let stale_hierarchy = matches!(error, MailWorkflowError::FolderHierarchyChanged);
    let message = mail_error_message(error);
    if record_folder_move_query_error(&query.mail_view, stale_hierarchy, message, cx) {
        close_stale_folder_move_picker(query, cx);
    }
}

fn record_folder_move_query_error(
    mail_view: &WeakEntity<MailView>,
    stale_hierarchy: bool,
    message: &'static str,
    cx: &mut AsyncApp,
) -> bool {
    mail_view
        .update(cx, |view, cx| {
            if !view.folder_move_dialog_open || view.folder_move_status != FolderMoveStatus::Loading
            {
                return false;
            }
            view.folder_move_status = if stale_hierarchy {
                view.folder_move_picker_needs_sync = true;
                FolderMoveStatus::StaleHierarchy
            } else {
                FolderMoveStatus::Failed(message)
            };
            view.folder_move_query_task = None;
            cx.notify();
            stale_hierarchy
        })
        .is_ok_and(|should_close| should_close)
}

fn close_stale_folder_move_picker(query: FolderMoveQuery, cx: &mut AsyncApp) {
    let _ = cx.update_window(query.window, move |_, window, cx| {
        window.close_dialog(cx);
        query.trigger_focus.focus(window, cx);
        let _ = query.mail_view.update(cx, |view, cx| {
            view.folder_move_dialog_open = false;
            cx.notify();
        });
    });
}

impl Render for FolderMoveDialog {
    fn render(&mut self, _window: &mut Window, cx: &mut Context<Self>) -> impl IntoElement {
        let status = self.mail_view.read(cx).folder_move_status;
        div()
            .id("mail-folder-move-dialog")
            .debug_selector(|| "mail-folder-move-dialog".to_owned())
            .w_80()
            .p_4()
            .child(folder_move_form(self.destinations.as_ref(), status, cx))
    }
}

fn folder_move_form(
    destinations: Option<&Entity<ListState<FolderMoveOptions>>>,
    status: FolderMoveStatus,
    cx: &App,
) -> Form {
    let form = Form::new();
    if status == FolderMoveStatus::Ready {
        return match destinations {
            Some(destinations) => form.child(folder_move_destination_field(destinations, cx)),
            None => form.footer(folder_move_feedback(
                FOLDER_MOVE_LOADING_ID,
                "Loading available folders…",
                true,
            )),
        };
    }
    let Some((id, message, pending)) = folder_move_status_feedback(status) else {
        return form;
    };
    form.footer(folder_move_feedback(id, message, pending))
}

fn folder_move_destination_field(
    destinations: &Entity<ListState<FolderMoveOptions>>,
    cx: &App,
) -> Field {
    let focus_handle = destinations.focus_handle(cx).tab_stop(true);
    let viewport = div()
        .id("mail-folder-move-destinations")
        .debug_selector(|| "mail-folder-move-destinations".to_owned());
    #[cfg(test)]
    let viewport = viewport.test_support();
    let viewport = viewport
        .track_focus(&focus_handle)
        .h_64()
        .w_full()
        .rounded(cx.theme().radius)
        .border_1()
        .border_color(cx.theme().border);
    Field::new()
        .label("Destination folder")
        .required(true)
        .child(viewport.child(List::new(destinations).scrollbar_visible(true).size_full()))
}

fn folder_move_feedback(
    id: &'static str,
    message: &'static str,
    pending: bool,
) -> impl IntoElement {
    let feedback = if pending {
        InfoBar::status(id, message)
    } else {
        InfoBar::alert(id, message)
    };
    feedback.accessible_label(message)
}

impl MailView {
    pub(super) fn folder_move_control(&self) -> Option<FolderMoveControl> {
        self.profile
            .capabilities()
            .mail()
            .supports(MailAction::MoveFolder)
            .then(|| {
                let loading = matches!(
                    self.folder_move_status,
                    FolderMoveStatus::Loading | FolderMoveStatus::Pending
                );
                FolderMoveControl {
                    disabled: loading
                        || self.folder_move_picker_needs_sync
                        || !self.account_write_allowed(MailAction::MoveFolder),
                    loading,
                }
            })
    }

    pub(super) fn open_folder_move_picker(
        &mut self,
        source: FolderReference,
        trigger_focus: FocusHandle,
        window: &mut Window,
        cx: &mut Context<Self>,
    ) {
        if self.folder_move_picker_needs_sync || !self.account_write_allowed(MailAction::MoveFolder)
        {
            return;
        }
        self.folder_move_status = FolderMoveStatus::Loading;
        self.folder_move_dialog_open = true;
        let mail_view = cx.entity();
        let dialog = cx.new(|cx| FolderMoveDialog::new(mail_view, source.clone(), cx));
        let query = FolderMoveQuery {
            source,
            dialog: dialog.clone(),
            mail_view: cx.entity().downgrade(),
            window: window.window_handle(),
            trigger_focus: trigger_focus.clone(),
        };
        window.open_dialog(
            cx,
            folder_move_dialog_builder(dialog, query.mail_view.clone(), trigger_focus),
        );
        self.start_folder_move_destination_query(query, cx);
        cx.notify();
    }

    fn start_folder_move_destination_query(
        &mut self,
        query: FolderMoveQuery,
        cx: &mut Context<Self>,
    ) {
        let workflow = Arc::clone(&self.workflow);
        self.folder_move_query_task = Some(cx.spawn(async move |_, cx: &mut AsyncApp| {
            let result = workflow.list_folder_move_destinations(&query.source).await;
            finish_folder_move_destination_query(query, result, cx);
        }));
    }

    pub(super) fn render_folder_move_feedback(&self) -> Option<AnyElement> {
        if self.folder_move_dialog_open {
            return None;
        }
        let (id, message, pending) = folder_move_status_feedback(self.folder_move_status)?;
        Some(folder_move_feedback(id, message, pending).into_any_element())
    }

    fn submit_folder_move(
        &mut self,
        dialog: &Entity<FolderMoveDialog>,
        cx: &mut Context<Self>,
    ) -> bool {
        if matches!(
            self.folder_move_status,
            FolderMoveStatus::Confirmed
                | FolderMoveStatus::StaleHierarchy
                | FolderMoveStatus::NeedsSync
                | FolderMoveStatus::OutcomeUnknown
        ) {
            return true;
        }
        if self.folder_move_status != FolderMoveStatus::Ready
            || self.folder_move_picker_needs_sync
            || !self.account_write_allowed(MailAction::MoveFolder)
        {
            return false;
        }
        let Some(request) = dialog.read(cx).request() else {
            return false;
        };
        self.start_folder_move(request, cx);
        false
    }

    fn start_folder_move(&mut self, request: FolderMoveRequest, cx: &mut Context<Self>) {
        self.folder_move_status = FolderMoveStatus::Pending;
        let workflow = Arc::clone(&self.workflow);
        self.message_update_task = Some(cx.spawn(async move |this, cx: &mut AsyncApp| {
            let outcome = workflow.move_folder(request).await;
            let refreshed_folders =
                refreshed_folder_list_after_confirmed_change(workflow.as_ref(), &outcome).await;
            let _ = this.update(cx, |view, cx| {
                view.finish_folder_move(outcome, refreshed_folders);
                cx.notify();
            });
        }));
        cx.notify();
    }

    fn finish_folder_move(
        &mut self,
        outcome: Result<FolderMutationOutcome, MailWorkflowError>,
        refreshed_folders: Option<Vec<MailFolder>>,
    ) {
        self.message_update_task = None;
        match outcome {
            Ok(outcome) => self.finish_folder_move_outcome(outcome, refreshed_folders),
            Err(error) => {
                self.folder_move_status = FolderMoveStatus::Failed(mail_error_message(error));
            }
        }
    }

    fn finish_folder_move_outcome(
        &mut self,
        outcome: FolderMutationOutcome,
        refreshed_folders: Option<Vec<MailFolder>>,
    ) {
        match outcome {
            FolderMutationOutcome::ConfirmedAndSynced(_) => {
                self.finish_confirmed_folder_move(refreshed_folders);
            }
            FolderMutationOutcome::ConfirmedNeedsSync(_) => {
                self.require_folder_move_sync(FolderMoveStatus::NeedsSync);
            }
            FolderMutationOutcome::OutcomeUnknownNeedsSync => {
                self.folder_move_status = FolderMoveStatus::OutcomeUnknown;
                self.mail_write_recovery_reason =
                    Some(MailWriteRecoveryReason::FolderMoveOutcomeUnknown);
            }
        }
    }

    fn finish_confirmed_folder_move(&mut self, folders: Option<Vec<MailFolder>>) {
        if let Some(folders) = folders {
            self.apply_refreshed_folders(Some(folders));
            self.folder_move_status = FolderMoveStatus::Confirmed;
        } else {
            self.require_folder_move_sync(FolderMoveStatus::NeedsSync);
        }
    }

    fn require_folder_move_sync(&mut self, status: FolderMoveStatus) {
        self.folder_move_status = status;
        self.mail_write_recovery_reason = Some(MailWriteRecoveryReason::FolderMoveNeedsSync);
    }
}

fn folder_move_status_feedback(
    status: FolderMoveStatus,
) -> Option<(&'static str, &'static str, bool)> {
    match status {
        FolderMoveStatus::Idle | FolderMoveStatus::Ready => None,
        FolderMoveStatus::Loading => {
            Some((FOLDER_MOVE_LOADING_ID, "Loading available folders…", true))
        }
        FolderMoveStatus::Empty => Some((
            FOLDER_MOVE_FEEDBACK_ID,
            "No available destination folders.",
            false,
        )),
        FolderMoveStatus::Failed(message) => Some((FOLDER_MOVE_FEEDBACK_ID, message, false)),
        FolderMoveStatus::Pending => Some((
            FOLDER_MOVE_PENDING_ID,
            "Moving folder… Closing this dialog will not cancel the request.",
            true,
        )),
        FolderMoveStatus::Confirmed => Some((FOLDER_MOVE_FEEDBACK_ID, "Folder moved.", true)),
        FolderMoveStatus::StaleHierarchy => Some((
            FOLDER_MOVE_FEEDBACK_ID,
            mail_error_message(MailWorkflowError::FolderHierarchyChanged),
            false,
        )),
        FolderMoveStatus::NeedsSync => Some((
            FOLDER_MOVE_FEEDBACK_ID,
            FOLDER_CHANGE_REFRESH_FAILED_MESSAGE,
            false,
        )),
        FolderMoveStatus::OutcomeUnknown => Some((
            FOLDER_MOVE_FEEDBACK_ID,
            FOLDER_MOVE_OUTCOME_UNKNOWN_MESSAGE,
            false,
        )),
    }
}

fn folder_move_footer(
    dialog: &Entity<FolderMoveDialog>,
    window: &Window,
    cx: &App,
) -> DialogFooter {
    let view = dialog.read(cx).mail_view.read(cx);
    let status = view.folder_move_status;
    let has_destination = dialog.read(cx).request().is_some();
    let (close_label, action_label) = folder_move_footer_labels(status);
    DialogFooter::new()
        .child(folder_move_close_action(close_label, window))
        .child(folder_move_submit_action(
            action_label,
            status,
            !has_destination,
            window,
        ))
}

fn folder_move_close_action(label: &'static str, window: &Window) -> DialogClose {
    DialogClose::new().trigger(|button| keyboard_focus::keyboard_ring(button.label(label), window))
}

fn folder_move_submit_action(
    label: &'static str,
    status: FolderMoveStatus,
    no_destination: bool,
    window: &Window,
) -> DialogAction {
    let disabled = match status {
        FolderMoveStatus::Ready => no_destination,
        FolderMoveStatus::Confirmed
        | FolderMoveStatus::StaleHierarchy
        | FolderMoveStatus::NeedsSync
        | FolderMoveStatus::OutcomeUnknown => false,
        FolderMoveStatus::Idle
        | FolderMoveStatus::Loading
        | FolderMoveStatus::Empty
        | FolderMoveStatus::Failed(_)
        | FolderMoveStatus::Pending => true,
    };
    DialogAction::new().child(
        keyboard_focus::button("mail-folder-move-submit", window)
            .debug_selector(|| "mail-folder-move-submit".to_owned())
            .label(label)
            .primary()
            .loading(status == FolderMoveStatus::Pending)
            .disabled(disabled),
    )
}

fn folder_move_footer_labels(status: FolderMoveStatus) -> (&'static str, &'static str) {
    match status {
        FolderMoveStatus::Loading => ("Cancel", "Loading…"),
        FolderMoveStatus::Ready | FolderMoveStatus::Failed(_) | FolderMoveStatus::Empty => {
            ("Cancel", "Move")
        }
        FolderMoveStatus::Pending => ("Close", "Moving…"),
        FolderMoveStatus::Confirmed => ("Close", "Done"),
        FolderMoveStatus::StaleHierarchy
        | FolderMoveStatus::NeedsSync
        | FolderMoveStatus::OutcomeUnknown => ("Close", "Close"),
        FolderMoveStatus::Idle => ("Close", "Move"),
    }
}

fn folder_move_submit_handler(
    weak_view: WeakEntity<MailView>,
    dialog: Entity<FolderMoveDialog>,
) -> impl Fn(&ClickEvent, &mut Window, &mut App) -> bool + 'static {
    move |_, _, cx| {
        weak_view
            .upgrade()
            .is_some_and(|view| view.update(cx, |view, cx| view.submit_folder_move(&dialog, cx)))
    }
}
