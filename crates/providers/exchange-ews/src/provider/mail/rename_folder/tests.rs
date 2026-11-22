use super::{RenameConfirmationError, confirm_rename_folder, parse_rename_folder_response};

mod sequence;

#[test]
fn ews_rename_folder_rejects_typed_raw_count_disagreement() {
    let mut parsed = parse_rename_folder_response(sequence::UPDATE_SUCCESS)
        .expect("synthetic response parses in both decoders");
    parsed.raw_messages.push(
        parsed
            .raw_messages
            .first()
            .expect("synthetic response has one raw message")
            .clone(),
    );

    assert_eq!(
        confirm_rename_folder(parsed),
        Err(RenameConfirmationError::Unknown),
    );
}
