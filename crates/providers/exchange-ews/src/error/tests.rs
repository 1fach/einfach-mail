use std::time::Duration;

use einfach_mail_application::{
    AccountOperationError, CalendarOperationError, MailOperationError, MailSendProviderError,
};

use super::EwsError;
use crate::transport::Throttle;

#[test]
fn a_throttled_response_maps_to_rate_limited_with_its_advised_interval() {
    let advised = EwsError::Throttled(Throttle::advised(Duration::from_secs(9)));
    let unadvised = EwsError::Throttled(Throttle::unadvised());

    assert_eq!(
        MailOperationError::from(advised),
        MailOperationError::RateLimited {
            retry_after: Some(Duration::from_secs(9)),
        }
    );
    assert_eq!(
        MailOperationError::from(unadvised),
        MailOperationError::RateLimited { retry_after: None }
    );
    assert_eq!(
        CalendarOperationError::from(advised),
        CalendarOperationError::RateLimited {
            retry_after: Some(Duration::from_secs(9)),
        }
    );
    assert_eq!(
        MailSendProviderError::from(unadvised),
        MailSendProviderError::RateLimited { retry_after: None }
    );
    assert_eq!(
        AccountOperationError::from(advised),
        AccountOperationError::ServiceUnavailable
    );
}

#[test]
fn calendar_errors_preserve_invalid_response_and_resource_limit_categories() {
    assert_eq!(
        CalendarOperationError::from(EwsError::InvalidResponse),
        CalendarOperationError::InvalidResponse
    );
    assert_eq!(
        CalendarOperationError::from(EwsError::ResourceLimitExceeded),
        CalendarOperationError::ResourceLimitExceeded
    );
}

#[test]
fn access_denied_remains_distinct_for_mail_and_calendar_operations() {
    assert_eq!(
        MailOperationError::from(EwsError::AccessDenied),
        MailOperationError::AccessDenied
    );
    assert_eq!(
        CalendarOperationError::from(EwsError::AccessDenied),
        CalendarOperationError::AccessDenied
    );
}
