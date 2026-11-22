use std::{cell::Cell, rc::Rc, sync::Arc};

use einfach_mail_application::{
    FolderCreateRequest, FolderMutationOutcome, MailSession, MailWorkflowError,
};
use einfach_mail_domain::{FolderDisplayName, FolderReference, MailAction, MailFolder};
use gpui_kit::component::{
    Disableable, WindowExt,
    button::ButtonVariants,
    dialog::{DialogAction, DialogClose, DialogFooter},
    form::{Field, Form},
    input::{Input, InputState},
    searchable_list::{SearchableListItem, SearchableVec},
    select::SelectState,
};
use gpui_kit::{
    App, AsyncApp, ClickEvent, Context, Entity, Focusable, IntoElement, Render, Subscription,
    WeakEntity, Window, div, prelude::*,
};

use crate::components::{InfoBar, keyboard_focus};

use super::{MailView, MailWriteRecoveryReason, mail_error_message};

pub(super) const FOLDER_CREATE_REFRESH_FAILED_MESSAGE: &str = "The folder change was accepted, but the folder list could not be refreshed. Sync before changing folders again.";
pub(super) const FOLDER_CREATE_OUTCOME_UNKNOWN_MESSAGE: &str =
    "The folder change may have been applied. Sync mail before trying again.";

#[derive(Clone, Copy, Debug, Eq, PartialEq)]
pub(super) enum FolderCreateStatus {
    Ready,
    Pending,
    Failed(&'static str),
    Confirmed,
    NeedsSync,
    OutcomeUnknown,
}

impl FolderCreateStatus {
    fn should_close_dialog(self) -> bool {
        matches!(
            self,
            Self::Confirmed | Self::NeedsSync | Self::OutcomeUnknown
        )
    }
}

pub(super) struct FolderCreateControl {
    pub(super) label: &'static str,
    pub(super) disabled: bool,
    pub(super) loading: bool,
}

#[derive(Clone)]
struct FolderCreateParentOption {
    parent: Option<FolderReference>,
    title: String,
}

impl SearchableListItem for FolderCreateParentOption {
    type Value = Option<FolderReference>;

    fn title(&self) -> gpui_kit::SharedString {
        self.title.clone().into()
    }

    fn value(&self) -> &Self::Value {
        &self.parent
    }
}

struct FolderCreateDialog {
    mail_view: Entity<MailView>,
    name: Entity<InputState>,
    parent: Entity<SelectState<SearchableVec<FolderCreateParentOption>>>,
    _subscription: Subscription,
}

impl FolderCreateDialog {
    fn new(
        mail_view: Entity<MailView>,
        folders: &[MailFolder],
        window: &mut Window,
        cx: &mut Context<Self>,
    ) -> Self {
        let name = cx.new(|cx| InputState::new(window, cx));
        let parent = Self::new_parent_picker(folders, window, cx);
        let _subscription = cx.observe(&mail_view, |_, _, cx| cx.notify());
        Self {
            mail_view,
            name,
            parent,
            _subscription,
        }
    }

    fn new_parent_picker(
        folders: &[MailFolder],
        window: &mut Window,
        cx: &mut Context<Self>,
    ) -> Entity<SelectState<SearchableVec<FolderCreateParentOption>>> {
        cx.new(|cx| {
            SelectState::new(
                SearchableVec::new(folder_create_parent_options(folders)),
                Some(gpui_kit::component::IndexPath::new(0)),
                window,
                cx,
            )
        })
    }

    fn request(&self, cx: &App) -> Result<FolderCreateRequest, &'static str> {
        Ok(FolderCreateRequest::new(
            self.selected_parent(cx),
            self.display_name(cx)?,
        ))
    }

    fn display_name(&self, cx: &App) -> Result<FolderDisplayName, &'static str> {
        FolderDisplayName::new(self.name.read(cx).value().to_string()).map_err(
            |error| match error {
                einfach_mail_domain::InvalidFolderDisplayName::Empty => "Enter a folder name.",
                einfach_mail_domain::InvalidFolderDisplayName::ControlCharacter => {
                    "Folder names cannot contain control characters."
                }
            },
        )
    }

    fn selected_parent(&self, cx: &App) -> Option<FolderReference> {
        self.parent
            .read(cx)
            .selected_value()
            .cloned()
            .unwrap_or(None)
    }
}

impl Render for FolderCreateDialog {
    fn render(&mut self, window: &mut Window, cx: &mut Context<Self>) -> impl IntoElement {
        let status = self.mail_view.read(cx).folder_create_status;
        let mut form = folder_create_fields(&self.name, &self.parent, status, window);

        if let Some((message, pending)) = folder_create_status_message(status) {
            form = form.footer(folder_create_feedback(message, pending));
        }

        div()
            .id("mail-folder-create-dialog")
            .debug_selector(|| "mail-folder-create-dialog".to_owned())
            .w_80()
            .p_4()
            .child(form)
    }
}

fn folder_create_parent_options(folders: &[MailFolder]) -> Vec<FolderCreateParentOption> {
    std::iter::once(FolderCreateParentOption {
        parent: None,
        title: "Mailbox root".to_owned(),
    })
    .chain(folders.iter().map(|folder| FolderCreateParentOption {
        parent: Some(folder.reference().clone()),
        title: folder.display_name().to_owned(),
    }))
    .collect()
}

fn folder_create_fields(
    name: &Entity<InputState>,
    parent: &Entity<SelectState<SearchableVec<FolderCreateParentOption>>>,
    status: FolderCreateStatus,
    window: &Window,
) -> Form {
    let disabled = matches!(
        status,
        FolderCreateStatus::Pending
            | FolderCreateStatus::Confirmed
            | FolderCreateStatus::NeedsSync
            | FolderCreateStatus::OutcomeUnknown
    );
    Form::new()
        .child(folder_create_name_field(name, disabled))
        .child(folder_create_parent_field(parent, disabled, window))
}

fn folder_create_name_field(name: &Entity<InputState>, disabled: bool) -> Field {
    Field::new().label("Folder name").required(true).child(
        Input::new(name)
            .id("mail-folder-create-name")
            .aria_label("Folder name")
            .disabled(disabled)
            .w_full(),
    )
}

fn folder_create_parent_field(
    parent: &Entity<SelectState<SearchableVec<FolderCreateParentOption>>>,
    disabled: bool,
    window: &Window,
) -> Field {
    Field::new().label("Parent folder").child(
        keyboard_focus::select(parent, window)
            .id("mail-folder-create-parent")
            .placeholder("Mailbox root")
            .accessibility_label("Parent folder")
            .disabled(disabled)
            .w_full(),
    )
}

fn folder_create_feedback(message: &'static str, pending: bool) -> impl IntoElement {
    let feedback = if pending {
        InfoBar::status("mail-folder-create-progress", message)
    } else {
        InfoBar::alert("mail-folder-create-feedback", message)
    };
    feedback.accessible_label(message)
}

impl MailView {
    pub(super) fn folder_create_control(&self) -> Option<FolderCreateControl> {
        self.profile
            .capabilities()
            .mail()
            .supports(MailAction::CreateFolder)
            .then(|| {
                let loading = self.folder_create_status == FolderCreateStatus::Pending;
                FolderCreateControl {
                    label: if loading {
                        "Creating folder…"
                    } else {
                        "New folder…"
                    },
                    disabled: loading || !self.account_write_allowed(MailAction::CreateFolder),
                    loading,
                }
            })
    }

    pub(super) fn open_folder_create_dialog(
        &mut self,
        window: &mut Window,
        cx: &mut Context<Self>,
    ) {
        if !self.account_write_allowed(MailAction::CreateFolder) {
            return;
        }
        self.folder_create_status = FolderCreateStatus::Ready;
        let mail_view = cx.entity();
        let form = cx.new(|cx| FolderCreateDialog::new(mail_view, &self.folders, window, cx));
        self.present_folder_create_dialog(form, window, cx);
        cx.notify();
    }

    fn present_folder_create_dialog(
        &mut self,
        form: Entity<FolderCreateDialog>,
        window: &mut Window,
        cx: &mut Context<Self>,
    ) {
        let focus_name = form.read(cx).name.clone();
        let first_render = Rc::new(Cell::new(true));
        let weak_view = cx.entity().downgrade();
        let form_for_submit = form.clone();
        window.open_dialog(cx, move |dialog, window, cx| {
            focus_folder_create_name_once(&first_render, &focus_name, window, cx);
            dialog
                .title("Create folder")
                .child(form_for_submit.clone())
                .footer(folder_create_footer(&form, window, cx))
                .on_ok(folder_create_submit_handler(
                    weak_view.clone(),
                    form_for_submit.clone(),
                ))
        });
    }

    fn submit_folder_create(
        &mut self,
        form: &Entity<FolderCreateDialog>,
        cx: &mut Context<Self>,
    ) -> bool {
        if self.folder_create_status.should_close_dialog() {
            return true;
        }
        if self.folder_create_status == FolderCreateStatus::Pending
            || !self.account_write_allowed(MailAction::CreateFolder)
        {
            return false;
        }
        self.submit_folder_create_form(form, cx)
    }

    fn submit_folder_create_form(
        &mut self,
        form: &Entity<FolderCreateDialog>,
        cx: &mut Context<Self>,
    ) -> bool {
        let request = match form.read(cx).request(cx) {
            Ok(request) => request,
            Err(message) => {
                self.folder_create_status = FolderCreateStatus::Failed(message);
                cx.notify();
                return false;
            }
        };
        self.start_folder_create(request, cx);
        false
    }

    fn start_folder_create(&mut self, request: FolderCreateRequest, cx: &mut Context<Self>) {
        self.folder_create_status = FolderCreateStatus::Pending;
        let workflow = Arc::clone(&self.workflow);
        self.message_update_task = Some(cx.spawn(async move |this, cx: &mut AsyncApp| {
            let create_outcome = workflow.create_folder(request).await;
            let refreshed_folders = refreshed_folder_list(workflow.as_ref(), &create_outcome).await;
            let _ = this.update(cx, |view, cx| {
                view.finish_folder_create(create_outcome, refreshed_folders);
                cx.notify();
            });
        }));
        cx.notify();
    }

    fn finish_folder_create(
        &mut self,
        create_outcome: Result<FolderMutationOutcome, MailWorkflowError>,
        refreshed_folders: Option<Vec<MailFolder>>,
    ) {
        self.message_update_task = None;
        match create_outcome {
            Ok(FolderMutationOutcome::ConfirmedAndSynced(_)) => {
                self.finish_confirmed_folder_create(refreshed_folders)
            }
            Ok(FolderMutationOutcome::ConfirmedNeedsSync(_)) => {
                self.mark_folder_create_needs_sync()
            }
            Ok(FolderMutationOutcome::OutcomeUnknownNeedsSync) => {
                self.mark_folder_create_outcome_unknown()
            }
            Err(error) => {
                self.folder_create_status = FolderCreateStatus::Failed(mail_error_message(error))
            }
        }
    }

    fn finish_confirmed_folder_create(&mut self, refreshed_folders: Option<Vec<MailFolder>>) {
        if let Some(folders) = refreshed_folders {
            self.apply_refreshed_folders(Some(folders));
            self.folder_create_status = FolderCreateStatus::Confirmed;
        } else {
            self.require_folder_create_sync(
                FolderCreateStatus::NeedsSync,
                MailWriteRecoveryReason::FolderCreateNeedsSync,
            );
        }
    }

    fn require_folder_create_sync(
        &mut self,
        status: FolderCreateStatus,
        reason: MailWriteRecoveryReason,
    ) {
        self.folder_create_status = status;
        self.mail_write_recovery_reason = Some(reason);
    }

    fn mark_folder_create_needs_sync(&mut self) {
        self.require_folder_create_sync(
            FolderCreateStatus::NeedsSync,
            MailWriteRecoveryReason::FolderCreateNeedsSync,
        );
    }

    fn mark_folder_create_outcome_unknown(&mut self) {
        self.require_folder_create_sync(
            FolderCreateStatus::OutcomeUnknown,
            MailWriteRecoveryReason::FolderCreateOutcomeUnknown,
        );
    }
}

fn folder_create_footer(
    form: &Entity<FolderCreateDialog>,
    window: &Window,
    cx: &App,
) -> DialogFooter {
    let status = form.read(cx).mail_view.read(cx).folder_create_status;
    let (close_label, action_label) = folder_create_footer_labels(status);
    DialogFooter::new()
        .child(folder_create_close_action(close_label, window))
        .child(folder_create_submit_action(action_label, status, window))
}

fn folder_create_close_action(label: &'static str, window: &Window) -> DialogClose {
    DialogClose::new().trigger(|button| keyboard_focus::keyboard_ring(button.label(label), window))
}

fn folder_create_submit_action(
    label: &'static str,
    status: FolderCreateStatus,
    window: &Window,
) -> DialogAction {
    DialogAction::new().child(
        keyboard_focus::button("mail-folder-create-submit", window)
            .debug_selector(|| "mail-folder-create-submit".to_owned())
            .label(label)
            .primary()
            .loading(status == FolderCreateStatus::Pending)
            .disabled(status == FolderCreateStatus::Pending),
    )
}

fn focus_folder_create_name_once(
    first_render: &Cell<bool>,
    name: &Entity<InputState>,
    window: &mut Window,
    cx: &mut App,
) {
    if first_render.replace(false) {
        name.focus_handle(cx).focus(window, cx);
    }
}

fn folder_create_submit_handler(
    weak_view: WeakEntity<MailView>,
    form: Entity<FolderCreateDialog>,
) -> impl Fn(&ClickEvent, &mut Window, &mut App) -> bool + 'static {
    move |_, _, cx| {
        weak_view
            .upgrade()
            .is_some_and(|view| view.update(cx, |view, cx| view.submit_folder_create(&form, cx)))
    }
}

async fn refreshed_folder_list(
    workflow: &dyn MailSession,
    create_outcome: &Result<FolderMutationOutcome, MailWorkflowError>,
) -> Option<Vec<MailFolder>> {
    match create_outcome {
        Ok(FolderMutationOutcome::ConfirmedAndSynced(_)) => {
            workflow.list_cached_folders().await.ok()
        }
        Ok(FolderMutationOutcome::ConfirmedNeedsSync(_))
        | Ok(FolderMutationOutcome::OutcomeUnknownNeedsSync)
        | Err(_) => None,
    }
}

fn folder_create_footer_labels(status: FolderCreateStatus) -> (&'static str, &'static str) {
    match status {
        FolderCreateStatus::Pending => ("Cancel", "Creating…"),
        FolderCreateStatus::Confirmed => ("Close", "Done"),
        FolderCreateStatus::NeedsSync | FolderCreateStatus::OutcomeUnknown => ("Close", "Close"),
        FolderCreateStatus::Ready | FolderCreateStatus::Failed(_) => ("Cancel", "Create"),
    }
}

fn folder_create_status_message(status: FolderCreateStatus) -> Option<(&'static str, bool)> {
    match status {
        FolderCreateStatus::Ready => None,
        FolderCreateStatus::Pending => Some(("Creating folder…", true)),
        FolderCreateStatus::Failed(message) => Some((message, false)),
        FolderCreateStatus::Confirmed => Some(("Folder created.", true)),
        FolderCreateStatus::NeedsSync => Some((FOLDER_CREATE_REFRESH_FAILED_MESSAGE, false)),
        FolderCreateStatus::OutcomeUnknown => Some((FOLDER_CREATE_OUTCOME_UNKNOWN_MESSAGE, false)),
    }
}
