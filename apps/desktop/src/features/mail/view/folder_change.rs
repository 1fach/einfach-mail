use einfach_mail_application::{FolderMutationOutcome, MailSession, MailWorkflowError};
use einfach_mail_domain::MailFolder;

pub(super) const FOLDER_CHANGE_REFRESH_FAILED_MESSAGE: &str = "The folder change was accepted, but the folder list could not be refreshed. Sync before changing folders again.";

pub(super) async fn refreshed_folder_list_after_confirmed_change(
    workflow: &dyn MailSession,
    outcome: &Result<FolderMutationOutcome, MailWorkflowError>,
) -> Option<Vec<MailFolder>> {
    match outcome {
        Ok(FolderMutationOutcome::ConfirmedAndSynced(_)) => {
            workflow.list_cached_folders().await.ok()
        }
        Ok(FolderMutationOutcome::ConfirmedNeedsSync(_))
        | Ok(FolderMutationOutcome::OutcomeUnknownNeedsSync)
        | Err(_) => None,
    }
}
