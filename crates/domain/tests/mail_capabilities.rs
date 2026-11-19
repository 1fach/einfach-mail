//! Tests the public generic mail capability set.

use einfach_mail_domain::{MailAction, MailCapabilities};

#[test]
fn generic_full_access_includes_mark_folder_read() {
    assert!(MailCapabilities::full_access().supports(MailAction::MarkFolderRead));
}
