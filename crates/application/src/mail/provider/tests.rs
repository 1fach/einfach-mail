use super::{MailOperationError, MailSendProviderError};

#[test]
fn unknown_move_and_update_outcomes_stay_unknown_for_a_send() {
    for error in [
        MailOperationError::MessageUpdateOutcomeUnknown,
        MailOperationError::MoveOutcomeUnknown,
    ] {
        assert_eq!(
            MailSendProviderError::from(error),
            MailSendProviderError::OutcomeUnknown
        );
    }
}
