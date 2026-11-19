use std::time::Duration;

#[derive(Clone, Copy, Debug, Eq, PartialEq)]
pub(super) enum GraphError {
    WorkerStart,
    WorkerClosed,
    Transport,
    InvalidToken,
    AccessTokenRejected,
    AccessDenied,
    RateLimited { retry_after: Option<Duration> },
    MessageUpdateOutcomeUnknown,
    SendRejected,
    SendOutcomeUnknown,
    MessageMoveOutcomeUnknown,
    MessageCopyOutcomeUnknown,
    CalendarEventCreationRejected,
    CalendarEventCreationOutcomeUnknown,
    CalendarEventUpdateOutcomeUnknown,
    CalendarEventDeletionRejected,
    CalendarEventDeletionOutcomeUnknown,
    CalendarEventNotEditable,
    CalendarEventChanged,
    InvalidResponse,
    UnsafeLink,
    InvalidRecord,
    ResponseTooLarge,
    PaginationLimitExceeded,
}
