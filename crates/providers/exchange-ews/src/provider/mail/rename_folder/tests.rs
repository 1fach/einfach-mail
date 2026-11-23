use super::{RenameConfirmationError, confirm_rename_folder, parse_rename_folder_response};
use einfach_mail_domain::FolderId;

mod sequence;

#[test]
fn ews_rename_folder_confirms_typed_raw_success_fixture() {
    let parsed = parse_rename_folder_response(sequence::UPDATE_SUCCESS)
        .expect("synthetic success response parses in both decoders");

    assert_eq!(
        confirm_rename_folder(parsed),
        Ok(
            FolderId::try_from("synthetic-authoritative-folder-id".to_owned())
                .expect("synthetic folder ID is valid")
        ),
    );
}

#[test]
fn ews_rename_folder_treats_typed_raw_count_disagreement_as_unknown() {
    // Both decoders consume the same response-message elements, so a count mismatch requires
    // diverging their synthetic projections directly; malformed dual parsing is covered in the
    // request-sequence test.
    let mut parsed = parse_rename_folder_response(sequence::UPDATE_SUCCESS)
        .expect("synthetic response parses in both decoders");
    parsed.raw_messages.push(
        parsed
            .raw_messages
            .first()
            .expect("synthetic response has one raw message")
            .clone(),
    );

    assert_ne!(
        parsed.response.messages.len(),
        parsed.raw_messages.len(),
        "synthetic parsed response has one raw-only response message",
    );
    assert_eq!(
        confirm_rename_folder(parsed),
        Err(RenameConfirmationError::Unknown),
    );
}
