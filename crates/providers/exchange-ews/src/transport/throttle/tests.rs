use std::time::Duration;

use reqwest::StatusCode;

use super::{MAX_ADVISED_BACK_OFF, MAX_TOTAL_WAIT, RetryBudget, Throttle};

const HTTP_500_SERVER_BUSY: &[u8] =
    include_bytes!("../../fixtures/throttle-http-500-server-busy.xml");
const HTTP_200_INTERNAL_SERVER_ERROR: &[u8] =
    include_bytes!("../../fixtures/throttle-http-200-internal-server-error.xml");
const HTTP_200_SERVER_BUSY: &[u8] =
    include_bytes!("../../fixtures/throttle-http-200-server-busy.xml");
const SYNC_PAGE: &[u8] = include_bytes!("../../fixtures/sync-folder-items-page.xml");
const SYNC_STATE_EXPIRED: &[u8] = include_bytes!("../../fixtures/sync-state-expired.xml");

fn fault_with_back_off(value: &str) -> Vec<u8> {
    format!(
        r#"<s:Envelope xmlns:s="http://schemas.xmlsoap.org/soap/envelope/"><s:Body><s:Fault>
<detail><e:ResponseCode xmlns:e="http://schemas.microsoft.com/exchange/services/2006/errors">ErrorServerBusy</e:ResponseCode>
<t:MessageXml xmlns:t="http://schemas.microsoft.com/exchange/services/2006/types"><t:Value Name="BackOffMilliseconds">{value}</t:Value></t:MessageXml>
</detail></s:Fault></s:Body></s:Envelope>"#
    )
    .into_bytes()
}

fn fault_without_back_off() -> Vec<u8> {
    br#"<s:Envelope xmlns:s="http://schemas.xmlsoap.org/soap/envelope/"><s:Body><s:Fault>
<detail><e:ResponseCode xmlns:e="http://schemas.microsoft.com/exchange/services/2006/errors">ErrorServerBusy</e:ResponseCode></detail>
</s:Fault></s:Body></s:Envelope>"#
        .to_vec()
}

#[test]
fn reads_the_http_500_server_busy_fault_with_its_back_off() {
    assert_eq!(
        Throttle::from_response(StatusCode::INTERNAL_SERVER_ERROR, HTTP_500_SERVER_BUSY),
        Some(Throttle::advised(Duration::from_millis(1500)))
    );
}

#[test]
fn reads_http_503_as_a_throttle_without_a_hint() {
    assert_eq!(
        Throttle::from_response(StatusCode::SERVICE_UNAVAILABLE, b""),
        Some(Throttle::unadvised())
    );
}

#[test]
fn reads_the_http_200_error_responses_with_their_back_off() {
    assert_eq!(
        Throttle::from_response(StatusCode::OK, HTTP_200_INTERNAL_SERVER_ERROR),
        Some(Throttle::advised(Duration::from_millis(2500)))
    );
    assert_eq!(
        Throttle::from_response(StatusCode::OK, HTTP_200_SERVER_BUSY),
        Some(Throttle::advised(Duration::from_millis(3000)))
    );
}

#[test]
fn ignores_responses_that_are_not_throttling() {
    assert_eq!(Throttle::from_response(StatusCode::OK, SYNC_PAGE), None);
    assert_eq!(
        Throttle::from_response(StatusCode::OK, SYNC_STATE_EXPIRED),
        None
    );
    assert_eq!(
        Throttle::from_response(StatusCode::BAD_REQUEST, HTTP_500_SERVER_BUSY),
        None
    );
    assert_eq!(
        Throttle::from_response(
            StatusCode::INTERNAL_SERVER_ERROR,
            HTTP_200_INTERNAL_SERVER_ERROR
        ),
        None,
        "an HTTP 500 counts only when it carries ErrorServerBusy"
    );
    assert_eq!(
        Throttle::from_response(StatusCode::INTERNAL_SERVER_ERROR, b"not xml at all"),
        None
    );
}

#[test]
fn a_code_name_outside_a_response_code_element_is_not_a_signal() {
    let body =
        br#"<m:Item xmlns:m="urn:synthetic"><m:Subject>ErrorServerBusy</m:Subject></m:Item>"#;

    assert_eq!(Throttle::from_response(StatusCode::OK, body), None);
}

#[test]
fn a_missing_back_off_gives_a_throttle_without_a_hint() {
    assert_eq!(
        Throttle::from_response(StatusCode::INTERNAL_SERVER_ERROR, &fault_without_back_off()),
        Some(Throttle::unadvised())
    );
}

#[test]
fn a_malformed_back_off_gives_a_throttle_without_a_hint() {
    for value in ["", "abc", "-5", "+5", "1.5", "5 s", "0x10", "٣"] {
        assert_eq!(
            Throttle::from_response(
                StatusCode::INTERNAL_SERVER_ERROR,
                &fault_with_back_off(value)
            ),
            Some(Throttle::unadvised()),
            "back-off text {value:?}"
        );
    }
}

#[test]
fn a_huge_back_off_is_clamped_to_the_advised_maximum() {
    for value in ["4294967295", "99999999999999999999999999"] {
        assert_eq!(
            Throttle::from_response(
                StatusCode::INTERNAL_SERVER_ERROR,
                &fault_with_back_off(value)
            )
            .and_then(Throttle::retry_after),
            Some(MAX_ADVISED_BACK_OFF),
            "back-off text {value:?}"
        );
    }
}

#[test]
fn a_zero_back_off_is_kept_as_an_advised_interval() {
    assert_eq!(
        Throttle::from_response(StatusCode::INTERNAL_SERVER_ERROR, &fault_with_back_off("0"))
            .and_then(Throttle::retry_after),
        Some(Duration::ZERO)
    );
}

#[test]
fn budget_allows_two_retries_and_then_returns_the_throttle() {
    let throttle = Throttle::advised(Duration::from_secs(1));
    let mut budget = RetryBudget::default();

    assert_eq!(budget.next_wait(throttle), Ok(Duration::from_secs(1)));
    assert_eq!(budget.next_wait(throttle), Ok(Duration::from_secs(1)));
    assert_eq!(budget.next_wait(throttle), Err(throttle));
}

#[test]
fn budget_doubles_the_fallback_wait_when_the_server_gave_no_hint() {
    let throttle = Throttle::unadvised();
    let mut budget = RetryBudget::default();

    assert_eq!(budget.next_wait(throttle), Ok(Duration::from_secs(2)));
    assert_eq!(budget.next_wait(throttle), Ok(Duration::from_secs(4)));
    assert_eq!(budget.next_wait(throttle), Err(throttle));
}

#[test]
fn budget_refuses_a_wait_that_would_pass_the_total_wait_limit() {
    let long = Throttle::advised(MAX_TOTAL_WAIT - Duration::from_secs(5));
    let mut budget = RetryBudget::default();

    assert_eq!(
        budget.next_wait(long),
        Ok(MAX_TOTAL_WAIT - Duration::from_secs(5))
    );
    assert_eq!(budget.next_wait(long), Err(long));
}

#[test]
fn budget_refuses_a_single_wait_longer_than_the_total_wait_limit() {
    let clamped = Throttle::advised(Duration::from_secs(u64::MAX));
    let mut budget = RetryBudget::default();

    assert_eq!(budget.next_wait(clamped), Err(clamped));
    assert_eq!(clamped.retry_after(), Some(MAX_ADVISED_BACK_OFF));
}
