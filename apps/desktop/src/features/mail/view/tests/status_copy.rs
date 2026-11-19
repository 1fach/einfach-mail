use super::*;
use crate::features::mail::view::ACCOUNT_SYNC_REQUIRED_MESSAGE;

#[test]
fn sync_activity_matches_mail_status() {
    assert!(SyncStatus::LoadingCache.is_sync_active());
    assert!(SyncStatus::Syncing.is_sync_active());
    assert!(SyncStatus::Rebuilding.is_sync_active());
    assert!(!SyncStatus::Idle.is_sync_active());
    assert!(!SyncStatus::UpToDate.is_sync_active());
    assert!(!SyncStatus::Failed(MailWorkflowError::AccountMismatch).is_sync_active());
}

#[test]
fn active_mail_operation_explains_when_to_retry() {
    assert_eq!(
        mail_error_message(MailWorkflowError::OperationInProgress),
        "Another mail operation is active. Try again shortly."
    );
}

#[test]
fn throttled_mail_service_is_not_reported_as_a_generic_failure() {
    let throttled = MailWorkflowError::Provider(MailOperationError::RateLimited {
        retry_after: Some(std::time::Duration::from_secs(30)),
    });

    assert_eq!(
        mail_error_message(throttled),
        "The mail server asked Einfach Mail to wait. Try again in a few minutes."
    );
}

#[test]
fn unsupported_meeting_item_copy_is_shared_by_all_write_feedback() {
    let refusal = MailWorkflowError::Provider(MailOperationError::UnsupportedItemKind);
    let expected = "Einfach Mail can't change this meeting message on this server yet. Use Outlook or Outlook on the web.";

    assert_eq!(mail_error_message(refusal), expected);
    assert_eq!(
        read_state_failure_message(ReadState::Read, refusal),
        expected
    );
    assert_eq!(
        follow_up_flag_failure_message(FollowUpFlagStatus::Flagged, refusal),
        expected
    );
}

#[test]
fn empty_message_detail_copy_reflects_message_availability() {
    let account = synthetic_account_id();
    let (_, cache, _) = fixture(account);
    let messages = cache
        .0
        .lock()
        .expect("fixture cache mutex is healthy")
        .messages
        .clone();
    let folder = messages
        .first()
        .expect("fixture contains a synthetic message")
        .folder()
        .clone();

    assert_eq!(
        empty_message_detail_copy(&MessageListState::Ready, Some(&folder), &messages),
        "Select a message to read it"
    );
    assert_eq!(
        empty_message_detail_copy(&MessageListState::Ready, Some(&folder), &[]),
        "No message selected"
    );
    assert_eq!(
        empty_message_detail_copy(&MessageListState::Ready, None, &messages),
        "No message selected"
    );
    assert_eq!(
        empty_message_detail_copy(&MessageListState::Loading, Some(&folder), &messages),
        "No message selected"
    );
    assert_eq!(
        empty_message_detail_copy(
            &MessageListState::Failed(MailWorkflowError::Provider(
                MailOperationError::ServiceUnavailable,
            )),
            Some(&folder),
            &messages,
        ),
        "No message selected"
    );
}

#[test]
fn stale_sync_checkpoint_explains_how_to_resume() {
    assert_eq!(
        mail_error_message(MailWorkflowError::Cache(MailCacheError::SyncStateChanged)),
        "Another sync updated this folder. Choose Sync to continue."
    );
}

#[test]
fn follow_up_flag_action_label_matches_cached_state() {
    let message_id =
        MessageId::try_from("synthetic-message".to_owned()).expect("synthetic message ID is valid");
    let pending = FollowUpFlagUpdateStatus::Pending {
        message_id: message_id.clone(),
        requested: FollowUpFlagStatus::Flagged,
    };
    let idle = FollowUpFlagUpdateStatus::Idle;

    assert_eq!(
        pending.action_label(&message_id, Some(FollowUpFlagStatus::Complete)),
        "Updating…"
    );
    assert_eq!(
        idle.action_label(&message_id, Some(FollowUpFlagStatus::Flagged)),
        "Clear flag"
    );
    assert_eq!(
        idle.action_label(&message_id, Some(FollowUpFlagStatus::Complete)),
        "Reopen flag"
    );
    assert_eq!(
        idle.action_label(&message_id, Some(FollowUpFlagStatus::NotFlagged)),
        "Flag"
    );
    assert_eq!(idle.action_label(&message_id, None), "Flag");
}

#[test]
fn account_sync_required_copy_covers_read_state_and_flag() {
    let required = MailWorkflowError::AccountSyncRequired;
    let shown = [
        read_state_failure_message(ReadState::Read, required),
        follow_up_flag_failure_message(FollowUpFlagStatus::Flagged, required),
        mail_error_message(required).to_owned(),
        ACCOUNT_SYNC_REQUIRED_MESSAGE.to_owned(),
    ];

    for message in &shown {
        assert_eq!(message, ACCOUNT_SYNC_REQUIRED_MESSAGE);
        for move_only_action in ["archiving", "moving", "deleting"] {
            assert!(
                !message.contains(move_only_action),
                "{message:?} names {move_only_action}"
            );
        }
        assert!(message.contains("changing messages"));
    }
}

#[test]
fn copy_unknown_outcome_explains_sync_without_recommending_a_retry() {
    let guidance = mail_error_message(MailWorkflowError::Provider(
        MailOperationError::CopyOutcomeUnknown,
    ));

    assert_eq!(
        guidance,
        "The copy may have completed. Sync mail before trying again."
    );
    assert!(guidance.contains("may have completed"));
    assert!(guidance.contains("Sync mail"));
}

#[test]
fn invalid_copy_destination_text_covers_source_and_destination_visibility() {
    let error = MailWorkflowError::InvalidCopyDestination;

    assert_eq!(
        error.to_string(),
        "the source or destination folder is unavailable, or both folders are identical"
    );
    assert_eq!(
        mail_error_message(error),
        "The source or destination folder is unavailable, or both folders are the same. Sync mail and try again."
    );
}
