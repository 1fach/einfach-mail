use super::{FolderReadItemOutcome, folder_read_batch_outcomes};

#[test]
fn graph_folder_read_batch_outcomes_correlate_by_request_id() {
    let request_ids = vec!["1".to_owned(), "2".to_owned(), "3".to_owned()];
    let response = br#"{"responses":[{"id":"3","status":503,"body":{}},{"id":"1","status":200,"body":{"isRead":true}},{"id":"2","status":429,"body":{}}]}"#;

    let outcomes = folder_read_batch_outcomes(response, &request_ids)
        .expect("synthetic response set matches each unique request ID");

    assert_eq!(
        outcomes,
        [
            ("1".to_owned(), FolderReadItemOutcome::Confirmed),
            ("2".to_owned(), FolderReadItemOutcome::Failed),
            ("3".to_owned(), FolderReadItemOutcome::Uncertain),
        ]
    );
}
