use super::{MoveConfirmationError, confirm_move_folder, parse_move_folder_response};
use einfach_mail_domain::FolderId;

mod sequence;

#[test]
fn ews_move_folder_confirms_typed_raw_success_fixture() {
    let parsed = parse_move_folder_response(sequence::MOVE_SUCCESS)
        .expect("synthetic success response parses in both decoders");

    assert_eq!(
        confirm_move_folder(parsed),
        Ok(
            FolderId::try_from("synthetic-returned-folder-id".to_owned())
                .expect("synthetic folder ID is valid")
        ),
    );
}

#[test]
fn ews_move_folder_typed_raw_count_disagreement_is_unknown() {
    let mut parsed = parse_move_folder_response(sequence::MOVE_SUCCESS)
        .expect("synthetic response parses in both decoders");
    parsed.raw_messages.push(parsed.raw_messages[0].clone());

    assert_eq!(
        confirm_move_folder(parsed),
        Err(MoveConfirmationError::Unknown),
    );
}
