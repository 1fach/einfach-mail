use std::time::Duration;

use reqwest::StatusCode;

use super::{MAX_ADVISED_BACK_OFF, MAX_TOTAL_WAIT, RetryBudget, Throttle};

const HTTP_500_SERVER_BUSY: &[u8] =
    include_bytes!("../../fixtures/throttle-http-500-server-busy.xml");
const HTTP_200_INTERNAL_SERVER_ERROR: &[u8] =
    include_bytes!("../../fixtures/throttle-http-200-internal-server-error.xml");
const HTTP_200_INTERNAL_SERVER_ERROR_WITH_SERVER_BUSY: &[u8] =
    include_bytes!("../../fixtures/throttle-http-200-internal-server-error-with-server-busy.xml");
const HTTP_200_SERVER_BUSY: &[u8] =
    include_bytes!("../../fixtures/throttle-http-200-server-busy.xml");
const HTTP_200_WARNING_SERVER_BUSY: &[u8] =
    include_bytes!("../../fixtures/throttle-http-200-warning-server-busy.xml");
const HTTP_200_NESTED_SERVER_BUSY: &[u8] =
    include_bytes!("../../fixtures/throttle-http-200-nested-server-busy.xml");
const HTTP_200_FOREIGN_NAMESPACE_RESPONSE_CODE: &[u8] =
    include_bytes!("../../fixtures/throttle-http-200-foreign-namespace-response-code.xml");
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
fn reads_http_200_internal_server_error_with_or_without_inner_server_busy() {
    assert_eq!(
        Throttle::from_response(StatusCode::OK, HTTP_200_INTERNAL_SERVER_ERROR),
        Some(Throttle::advised(Duration::from_millis(2500)))
    );
    assert_eq!(
        Throttle::from_response(
            StatusCode::OK,
            HTTP_200_INTERNAL_SERVER_ERROR_WITH_SERVER_BUSY
        ),
        Some(Throttle::advised(Duration::from_millis(3500)))
    );
}

#[test]
fn standalone_http_200_server_busy_codes_do_not_trigger_throttling() {
    assert_eq!(
        Throttle::from_response(StatusCode::OK, HTTP_200_SERVER_BUSY),
        None,
        "an outer ErrorServerBusy is not the documented HTTP 200 signal"
    );
    assert_eq!(
        Throttle::from_response(StatusCode::OK, HTTP_200_WARNING_SERVER_BUSY),
        None,
        "a Warning with standalone ErrorServerBusy is not the documented HTTP 200 signal"
    );
    assert_eq!(
        Throttle::from_response(StatusCode::OK, HTTP_200_NESTED_SERVER_BUSY),
        None,
        "a nested ErrorServerBusy is not the outer response code"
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
fn a_direct_foreign_namespace_response_code_is_not_a_signal() {
    assert_eq!(
        Throttle::from_response(StatusCode::OK, HTTP_200_FOREIGN_NAMESPACE_RESPONSE_CODE),
        None,
        "the direct response code must use the EWS messages namespace"
    );
}

#[test]
fn an_http_200_error_code_in_a_warning_response_is_not_a_signal() {
    let warning = String::from_utf8(HTTP_200_INTERNAL_SERVER_ERROR.to_vec())
        .expect("synthetic EWS fixture is UTF-8")
        .replace("ResponseClass=\"Error\"", "ResponseClass=\"Warning\"");

    assert_eq!(
        Throttle::from_response(StatusCode::OK, warning.as_bytes()),
        None,
        "the documented code must be in an Error-class response message"
    );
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
