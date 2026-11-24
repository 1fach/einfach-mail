use einfach_mail_application::MailSendProviderError;
use einfach_mail_domain::{MailSendTarget, PendingMailSend};
use gpui_kit::component::{ColorTokens, Disableable, button::ButtonVariants};
#[cfg(test)]
use gpui_kit::test::TestSupportExt as _;
use gpui_kit::{AnyElement, Context, IntoElement, Role, Window, div, prelude::*};

use super::copy::{
    cache_error_text, draft_error_text, format_system_time, pending_send_copy,
    permission_error_text, send_error_text,
};
use super::recovery::PendingSendCertainty;
use super::{ComposerStatus, MailComposer};
use crate::components::keyboard_focus;

struct ComposerStatusPresentation {
    role: Role,
    text: String,
    action: Option<ComposerStatusAction>,
}

impl ComposerStatusPresentation {
    fn new(role: Role, text: impl Into<String>, action: Option<ComposerStatusAction>) -> Self {
        Self {
            role,
            text: text.into(),
            action,
        }
    }
}

enum ComposerStatusAction {
    ReviewPermission,
    ConfirmDuplicateRisk,
}

fn pending_operation_label(target: &MailSendTarget) -> &'static str {
    match target {
        MailSendTarget::NewMessage { .. } => "New message",
        MailSendTarget::Reply { .. } => "Reply to the source message",
        MailSendTarget::ReplyAll { .. } => "Reply all to the source message",
        MailSendTarget::Forward { .. } => "Forward the source message",
        _ => "Mail operation",
    }
}

fn outcome_unknown_message(pending: Option<&PendingMailSend>) -> String {
    pending
        .filter(|pending| super::recovery::is_draft_operation(pending))
        .map(|pending| pending_send_copy(pending, PendingSendCertainty::Unknown).message)
        .unwrap_or_else(|| {
            "The send outcome is unknown. The app will not resend this message automatically. Check Sent Items."
                .to_owned()
        })
}

fn composer_status_presentation(
    status: ComposerStatus,
    target: &super::ComposerTarget,
    pending: Option<&PendingMailSend>,
) -> Option<ComposerStatusPresentation> {
    Some(match status {
        ComposerStatus::Editing => return None,
        ComposerStatus::InvalidDraft(error) => {
            ComposerStatusPresentation::new(Role::Alert, draft_error_text(error), None)
        }
        ComposerStatus::Sending => {
            ComposerStatusPresentation::new(Role::Status, "Sending message…", None)
        }
        ComposerStatus::Accepted => ComposerStatusPresentation::new(
            Role::Status,
            "Microsoft accepted the message for processing. This does not confirm delivery.",
            None,
        ),
        ComposerStatus::AcceptedNeedsResolution => ComposerStatusPresentation::new(
            Role::Status,
            "Microsoft accepted the message, but the local send marker remains. Clear it before sending another message.",
            None,
        ),
        ComposerStatus::RejectedNeedsResolution(error) => ComposerStatusPresentation::new(
            Role::Alert,
            format!(
                "Microsoft rejected this message, but the local send marker could not be cleared. {}",
                cache_error_text(error)
            ),
            None,
        ),
        ComposerStatus::OutcomeUnknown => {
            ComposerStatusPresentation::new(Role::Alert, outcome_unknown_message(pending), None)
        }
        ComposerStatus::PermissionRequired => ComposerStatusPresentation::new(
            Role::Alert,
            send_error_text(MailSendProviderError::PermissionRequired),
            Some(ComposerStatusAction::ReviewPermission),
        ),
        ComposerStatus::RenewingPermission => ComposerStatusPresentation::new(
            Role::Status,
            "Waiting for Microsoft permission review…",
            None,
        ),
        ComposerStatus::PermissionUpdated => ComposerStatusPresentation::new(
            Role::Status,
            "Permission updated. No message was sent. Press Send to submit this message.",
            None,
        ),
        ComposerStatus::PermissionRenewalFailed(error) => {
            ComposerStatusPresentation::new(Role::Alert, permission_error_text(error), None)
        }
        ComposerStatus::ProviderFailed(error) => provider_failed_presentation(error, target),
        ComposerStatus::ReplySourceUnavailable => reply_source_unavailable_presentation(target),
        ComposerStatus::ResolvedUnknown => ComposerStatusPresentation::new(
            Role::Alert,
            "The unresolved operation was cleared after manual review. This composer will not submit it again.",
            None,
        ),
        ComposerStatus::CacheFailed(error) => {
            ComposerStatusPresentation::new(Role::Alert, cache_error_text(error), None)
        }
        ComposerStatus::CacheUnavailable => ComposerStatusPresentation::new(
            Role::Alert,
            "The local encrypted cache could not confirm send status. Resolve cache access before another send.",
            None,
        ),
        ComposerStatus::DuplicateConfirmation => ComposerStatusPresentation::new(
            Role::Alert,
            "The earlier message may still arrive later. Sending again could create a duplicate.",
            Some(ComposerStatusAction::ConfirmDuplicateRisk),
        ),
    })
}

fn provider_failed_presentation(
    error: MailSendProviderError,
    target: &super::ComposerTarget,
) -> ComposerStatusPresentation {
    let message = if matches!(target, super::ComposerTarget::Forward { .. }) {
        let detail = if matches!(error, MailSendProviderError::OutcomeUnknown) {
            "Microsoft could not confirm the original message."
        } else {
            send_error_text(error)
        };
        format!("Forward could not be prepared. Nothing was sent. {detail}")
    } else {
        send_error_text(error).to_owned()
    };
    let action = matches!(error, MailSendProviderError::PermissionRequired)
        .then_some(ComposerStatusAction::ReviewPermission);
    ComposerStatusPresentation::new(Role::Alert, message, action)
}

fn reply_source_unavailable_presentation(
    target: &super::ComposerTarget,
) -> ComposerStatusPresentation {
    let message = match target {
        super::ComposerTarget::Reply { .. } => {
            "The original message is no longer in the local cache. Reopen it before replying."
        }
        super::ComposerTarget::ReplyAll { .. } => {
            "The original message is no longer in the local cache. Reply all could not be prepared."
        }
        super::ComposerTarget::Forward { .. } => {
            "Forward could not be prepared. Nothing was sent. The original message is no longer in the local cache."
        }
        super::ComposerTarget::NewMessage => {
            "The original message is no longer in the local cache."
        }
    };
    ComposerStatusPresentation::new(Role::Alert, message, None)
}

impl MailComposer {
    pub(super) fn render_pending(
        &self,
        colors: &ColorTokens,
        window: &Window,
        cx: &mut Context<Self>,
    ) -> AnyElement {
        let Some(marker) = self.pending_send.marker() else {
            return div().into_any_element();
        };
        let pending = &marker.pending;
        let copy = pending_send_copy(pending, marker.certainty);
        let mut pending_view = div()
            .id("mail-pending-send")
            .debug_selector(|| "mail-pending-send".to_owned())
            .role(Role::Alert)
            .aria_label(format!(
                "{}. {}",
                pending_operation_label(pending.target()),
                copy.message
            ))
            .flex()
            .flex_col()
            .gap_2()
            .p_3()
            .bg(colors.muted)
            .text_color(colors.foreground)
            .child(copy.message);
        pending_view = match pending.target() {
            MailSendTarget::NewMessage { recipient, subject } => pending_view
                .child(format!("To: {}", recipient.as_str()))
                .child(format!("Subject: {}", subject.as_str())),
            MailSendTarget::Reply { subject, .. } => {
                let pending_view = pending_view.child("Reply to the source message");
                if let Some(subject) = subject {
                    pending_view.child(format!("Original subject: {subject}"))
                } else {
                    pending_view.child("Original message has no subject")
                }
            }
            MailSendTarget::ReplyAll { subject, .. } => pending_view
                .child("Reply all to the source message")
                .children(subject.as_deref().map(|subject| {
                    div()
                        .text_sm()
                        .child(format!("Original subject: {subject}"))
                })),
            MailSendTarget::Forward { subject, .. } => pending_view
                .child("Forward the source message")
                .children(subject.as_deref().map(|subject| {
                    div()
                        .text_sm()
                        .child(format!("Original subject: {subject}"))
                })),
            _ => pending_view,
        };
        let pending_view = pending_view
            .child(format!(
                "Started: {}",
                format_system_time(pending.created_at())
            ))
            .child(
                keyboard_focus::button("resolve-pending-mail-send", window)
                    .debug_selector(|| "resolve-pending-mail-send".to_owned())
                    .ghost()
                    .label(copy.button_label)
                    .disabled(self.task.is_some())
                    .on_click(cx.listener(|composer, _, _, cx| composer.resolve_pending(cx))),
            );
        #[cfg(test)]
        let pending_view = pending_view.test_support();
        pending_view.into_any_element()
    }

    pub(super) fn render_status(
        &self,
        colors: &ColorTokens,
        window: &Window,
        cx: &mut Context<Self>,
    ) -> Option<AnyElement> {
        let presentation =
            composer_status_presentation(self.status, &self.target, self.pending_send.pending())?;
        let mut children = vec![presentation.text.clone().into_any_element()];
        match presentation.action {
            Some(ComposerStatusAction::ReviewPermission) => {
                children.push(" The request is limited to sending as the signed-in account. Microsoft may show a consent screen in your system browser; approval grants permission but does not send this message. Return here and press Send to submit it.".into_any_element());
                children.push(self.permission_review_button(window, cx));
            }
            Some(ComposerStatusAction::ConfirmDuplicateRisk) => {
                children.push(self.duplicate_confirmation_button(window, cx));
            }
            None => {}
        }
        let feedback = div()
            .id("mail-composer-status")
            .debug_selector(|| "mail-composer-status".to_owned())
            .role(presentation.role)
            .aria_label(presentation.text.clone())
            .text_sm()
            .text_color(if presentation.role == Role::Alert {
                colors.destructive
            } else {
                colors.muted_foreground
            })
            .children(children);
        #[cfg(test)]
        let feedback = feedback.test_support();
        Some(feedback.into_any_element())
    }

    fn permission_review_button(&self, window: &Window, cx: &mut Context<Self>) -> AnyElement {
        keyboard_focus::button("review-send-permission", window)
            .ghost()
            .debug_selector(|| "review-send-permission".to_owned())
            .label("Review Microsoft send permission…")
            .disabled(self.task.is_some() || self.pending_send.pending().is_some())
            .on_click(cx.listener(|composer, _, _, cx| composer.request_permission(cx)))
            .into_any_element()
    }

    fn duplicate_confirmation_button(&self, window: &Window, cx: &mut Context<Self>) -> AnyElement {
        keyboard_focus::button("confirm-duplicate-risk", window)
            .debug_selector(|| "confirm-duplicate-risk".to_owned())
            .label("Allow another send")
            .disabled(self.task.is_some())
            .on_click(cx.listener(|composer, _, _, cx| composer.confirm_duplicate_risk(cx)))
            .into_any_element()
    }
}
